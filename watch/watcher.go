package watch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"
)

const (
	pollEvery = 10 * time.Second // each round over the symbols
	quiet     = time.Hour        // the same warning on a symbol isn't repeated within this
	keepEvent = 4000
)

// Position is an order or position the watcher should care about.
type Position struct {
	ID      int
	Symbol  string
	Side    string // "long" or "short"
	Waiting bool   // not filled yet
}

// Event is one warning, with what price did afterwards.
type Event struct {
	At      time.Time `json:"at"`
	Symbol  string    `json:"symbol"`
	Kind    string    `json:"kind"`
	Dir     int       `json:"dir"`
	Text    string    `json:"text"`
	Price   float64   `json:"price"`
	Idea    int       `json:"idea,omitempty"`    // the trade it concerned
	Against bool      `json:"against,omitempty"` // it pointed against an open position
	After1h float64   `json:"after1h,omitempty"` // price later; 0 = not known yet
	After4h float64   `json:"after4h,omitempty"`
}

// Watcher follows the symbols.
type Watcher struct {
	Notify    func(string)
	Positions func() []Position
	Always    []string // symbols to report on even with nothing open, such as "SOXL/USD"

	path          string
	symbols       []string
	minute, fifth market.Feed // 1m and 15m candles
	now           func() time.Time

	mu      sync.Mutex
	events  []Event
	m1, m15 map[string][]strategy.Bar
	problem string

	frames  []frame // for the market read; none = off
	oi      func(symbol string) float64
	candles map[string][]strategy.Bar // by symbol and frame
	states  map[string]State

	fast *book // the fast paper trades; nil = off
}

// Path is where the warnings are kept.
func Path(journalDir string) string { return filepath.Join(journalDir, "watch.json") }

// Load reads the recorded warnings; none is not an error.
func Load(path string) ([]Event, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Event
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

// New makes a watcher. The feeds are its own: one of 1m candles and one of 15m.
func New(journalDir string, symbols []string, minute, quarter market.Feed) (*Watcher, error) {
	events, err := Load(Path(journalDir))
	return &Watcher{path: Path(journalDir), symbols: symbols, minute: minute, fifth: quarter, events: events, now: time.Now,
		m1: map[string][]strategy.Bar{}, m15: map[string][]strategy.Bar{}, candles: map[string][]strategy.Bar{}, states: map[string]State{}, Notify: func(string) {}, Positions: func() []Position { return nil }}, err
}

// Run follows the symbols until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	for {
		problem := ""
		for _, sym := range w.symbols {
			if err := w.poll(ctx, sym); err != nil && ctx.Err() == nil {
				problem = sym + ": " + err.Error()
			}
			c, done := context.WithTimeout(ctx, time.Minute)
			if err := w.reads(c, sym); err != nil && ctx.Err() == nil {
				problem = sym + ": " + err.Error()
			}
			done()
		}
		w.mu.Lock()
		w.problem = problem
		w.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(pollEvery):
		}
	}
}

// keep adds newly closed candles and returns them with the one still forming.
func keep(have []strategy.Bar, snap market.Snapshot, limit int) (closed, all []strategy.Bar) {
	for _, b := range snap.Closed {
		if n := len(have); n == 0 || b.Time.After(have[n-1].Time) {
			have = append(have, b)
		}
	}
	have = have[max(len(have)-limit, 0):]
	all = have
	if snap.Forming != nil {
		all = append(slices.Clip(have), *snap.Forming)
	}
	return have, all
}

func (w *Watcher) poll(ctx context.Context, sym string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	q := w.m15[sym]
	if n := len(q); n == 0 || w.now().Sub(q[n-1].Time) >= 2*window+2*time.Second {
		snap, err := w.fifth.Fetch(ctx, sym)
		if err != nil {
			return err
		}
		q, _ = keep(q, snap, 1000)
		w.m15[sym] = q
	}
	snap, err := w.minute.Fetch(ctx, sym)
	if err != nil {
		return err
	}
	closed, all := keep(w.m1[sym], snap, 120)
	w.m1[sym] = closed
	if len(all) == 0 || w.now().Sub(all[len(all)-1].Time) > 5*time.Minute {
		return nil // stale
	}
	price := all[len(all)-1].Close
	w.settle(sym, q)
	w.trade(sym, q, all)
	for _, s := range Scan(all, q) {
		w.record(sym, s, price, Levels(q, price))
	}
	return nil
}

// record saves a warning unless the same one was made lately, and sends it if it matters:
// it points against an open position, or the symbol is one always reported.
func (w *Watcher) record(sym string, s Signal, price float64, levels string) {
	held := w.Positions()
	now := w.now()
	w.mu.Lock()
	for i := len(w.events) - 1; i >= 0; i-- {
		e := w.events[i]
		if now.Sub(e.At) < quiet && e.Symbol == sym && e.Kind == s.Kind && e.Dir == s.Dir && (s.Kind != News || e.Text == s.Text) {
			w.mu.Unlock()
			return
		}
	}
	ev := Event{At: now, Symbol: sym, Kind: s.Kind, Dir: s.Dir, Text: s.Text, Price: price}
	ev.Idea, ev.Against = concerns(held, sym, s.Dir)
	w.add(ev)
	w.mu.Unlock()
	if s.Kind == News || !ev.Against && !slices.Contains(w.Always, sym) {
		return // news has its own alert
	}
	coin, _, _ := strings.Cut(sym, "/")
	arrow := map[int]string{1: "⬆️", -1: "⬇️"}[s.Dir]
	text := fmt.Sprintf("👀 %s %s %s\n%s\nPrice %.6g", coin, arrow, s.Kind, s.Text, price)
	if levels != "" {
		text += "\n" + levels
	}
	if ev.Against {
		text += fmt.Sprintf("\n⚠️ Against your #%d. Its stop is unchanged.", ev.Idea)
	}
	w.Notify(text)
}

// concerns is the trade on a symbol a direction bears on, and whether it points against
// an open position.
func concerns(held []Position, sym string, dir int) (idea int, against bool) {
	for _, p := range held {
		if p.Symbol != sym {
			continue
		}
		if idea == 0 || !p.Waiting {
			idea, against = p.ID, !p.Waiting && dir != 0 && (p.Side == "long") != (dir > 0)
		}
	}
	return
}

// add keeps an event; the caller holds the lock.
func (w *Watcher) add(ev Event) {
	w.events = append(w.events, ev)
	w.events = w.events[max(len(w.events)-keepEvent, 0):]
	if err := w.save(); err != nil {
		w.problem = err.Error()
	}
}

// Headline records a news story against a symbol, to see later what price did.
func (w *Watcher) Headline(sym, title string) {
	w.mu.Lock()
	m := w.m1[sym]
	price := 0.0
	if n := len(m); n > 0 {
		price = m[n-1].Close
	}
	w.mu.Unlock()
	if price > 0 {
		w.record(sym, Signal{Kind: News, Text: title}, price, "")
	}
}

// settle fills in what price did after a symbol's warnings.
func (w *Watcher) settle(sym string, quarter []strategy.Bar) {
	w.mu.Lock()
	defer w.mu.Unlock()
	// at is the close of the first 15m candle ending at or after t.
	at := func(t time.Time) float64 {
		i := sort.Search(len(quarter), func(i int) bool { return !quarter[i].Time.Add(window).Before(t) })
		if i == len(quarter) || quarter[i].Time.Sub(t) > time.Hour {
			return 0
		}
		return quarter[i].Close
	}
	changed := false
	for i := range w.events {
		e := &w.events[i]
		if e.Symbol != sym {
			continue
		}
		if e.After1h == 0 {
			e.After1h = at(e.At.Add(time.Hour))
			changed = changed || e.After1h != 0
		}
		if e.After4h == 0 {
			e.After4h = at(e.At.Add(4 * time.Hour))
			changed = changed || e.After4h != 0
		}
	}
	if changed {
		if err := w.save(); err != nil {
			w.problem = err.Error()
		}
	}
}

func (w *Watcher) save() error {
	raw, err := json.MarshalIndent(w.events, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(w.path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(w.path+".tmp", raw, 0o644); err != nil {
		return err
	}
	return os.Rename(w.path+".tmp", w.path)
}

// Sections is the watcher's part of the dashboard: its warnings and market reads on
// the signals page, and the fast book with the other books.
func (w *Watcher) Sections() []monitor.Section {
	w.mu.Lock()
	defer w.mu.Unlock()
	head := fmt.Sprintf("Watch: %d symbols, checked every 20 seconds or so · go run . watch", len(w.symbols))
	if w.problem != "" {
		head += " · " + w.problem
	}
	warnings := monitor.Section{Page: monitor.PageSignals, Title: "WARNINGS", Lines: []string{head}}
	for i := len(w.events) - 1; i >= 0 && len(warnings.Lines) < 9; i-- {
		e := w.events[i]
		if e.Kind == News || w.now().Sub(e.At) > 4*time.Hour {
			continue
		}
		coin, _, _ := strings.Cut(e.Symbol, "/")
		warnings.Lines = append(warnings.Lines, fmt.Sprintf("👀 %s %s %s: %s", e.At.UTC().Format("15:04"), coin, e.Kind, e.Text))
		if warnings.Brief == "" {
			warnings.Brief = fmt.Sprintf("👀 %s %s %s", e.At.UTC().Format("15:04"), coin, e.Kind)
		}
	}
	out := []monitor.Section{warnings, {Page: monitor.PageSignals, Title: "MARKET READ", Lines: w.readLines()}}
	if lines, brief := w.fastLines(); len(lines) > 0 {
		out = append(out, monitor.Section{Page: monitor.PageBooks, Title: "FAST BOOK", Lines: lines, Brief: brief})
	}
	return out
}

// Report says how often price went the way each kind of warning pointed.
func Report(out io.Writer, path string) error {
	events, err := Load(path)
	if err != nil {
		return err
	}
	if len(events) == 0 {
		fmt.Fprintln(out, "No warnings recorded yet.")
		return nil
	}
	fmt.Fprintf(out, "%d warnings and reads since %s. Move in the warning's direction afterwards (for headlines, price change):\n\n", len(events), events[0].At.Format("01-02"))
	fmt.Fprintf(out, "%-26s %6s %16s %16s\n", "", "count", "after 1h", "after 4h")
	kinds := []string{Sharp, Wick, Bounce, Volume, News}
	for _, e := range events { // and the market reads
		if !slices.Contains(kinds, e.Kind) {
			kinds = append(kinds, e.Kind)
		}
	}
	for _, kind := range kinds {
		count := 0
		var sum, went, n [2]float64
		for _, e := range events {
			if e.Kind != kind || e.Price <= 0 {
				continue
			}
			count++
			dir := float64(e.Dir)
			if dir == 0 {
				dir = 1
			}
			for i, later := range []float64{e.After1h, e.After4h} {
				if later > 0 {
					m := dir * (later/e.Price - 1) * 100
					sum[i] += m
					n[i]++
					if m > 0 {
						went[i]++
					}
				}
			}
		}
		cell := func(i int) string {
			if n[i] == 0 {
				return "-"
			}
			return fmt.Sprintf("%+.2f%% (%.0f%%)", sum[i]/n[i], went[i]/n[i]*100)
		}
		if count > 0 {
			fmt.Fprintf(out, "%-26s %6d %16s %16s\n", kind, count, cell(0), cell(1))
		}
	}
	fmt.Fprintln(out, "\nIn brackets: how often price went that way. About 50% means the warning told you nothing.")
	return nil
}
