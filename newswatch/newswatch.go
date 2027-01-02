// Package newswatch records what acting on war news would have done. A headline reporting
// an escalation starts a watch; if Bitcoin then rolls over while it is on, the bot's open
// longs are noted at that price, to compare holding them with halving them, closing them,
// or closing them and shorting. It only records: no order, stop or balance is changed.
package newswatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"
)

// The rule being recorded. These are first guesses; they have not been tested.
const (
	lasts     = 48 * time.Hour // a watch ends this long after its last escalation headline
	breakBars = 12             // confirmed by a 1h BTC close below the low of this many hours before it
	shortStop = 2.0            // the recorded short's first stop and trail, in 4h ranges, as the bot's
	shortBack = 6.0
	atrBars   = 14

	bar      = time.Hour
	btc      = "BTC/USD"
	keepBars = 3000
	keepText = 12            // headlines kept with each watch
	recent   = 3 * time.Hour // older confirmations, found after a restart, send no message
	every    = 2 * time.Minute
)

// Headline is one escalation headline.
type Headline struct {
	At    time.Time `json:"at"`
	Title string    `json:"title"`
}

// Long is a long that was open when a watch was confirmed. The dollar figures are against
// holding it: positive means acting did better. Halving is half of Close.
type Long struct {
	ID     int     `json:"id"`
	Symbol string  `json:"symbol"`
	Price  float64 `json:"price"` // at the confirmation
	Close  float64 `json:"close"` // closing it then
	Short  float64 `json:"short"` // what a short opened then made on top
	Done   bool    `json:"done"`  // the trade and the short have both ended

	Closed    bool `json:"closed"`
	ShortDone bool `json:"shortDone"`
}

// Skip is a long filled while a watch was on, against not taking it at all.
type Skip struct {
	ID     int     `json:"id"`
	Symbol string  `json:"symbol"`
	Diff   float64 `json:"diff"` // dollars better for skipping it; half size is half of this
	Done   bool    `json:"done"`
}

// Alert is one watch, from its first headline until it lapses.
type Alert struct {
	Start     time.Time  `json:"start"`
	Expires   time.Time  `json:"expires"`
	Headlines []Headline `json:"headlines"`
	Count     int        `json:"count"` // escalation headlines seen
	Confirmed time.Time  `json:"confirmed,omitzero"`
	BTC       float64    `json:"btcAtConfirm,omitempty"`
	Longs     []Long     `json:"longs,omitempty"`
	Skips     []Skip     `json:"skips,omitempty"`
}

// Path is where the record is kept.
func Path(journalDir string) string { return filepath.Join(journalDir, "newswatch.json") }

// Watch keeps the record.
type Watch struct {
	Notify func(string) // may be nil

	path  string
	feed  market.Feed // 1h candles
	ideas func() []monitor.Idea
	fee   float64 // one side's cost, as a fraction
	now   func() time.Time
	bars  map[string][]strategy.Bar // only update touches these

	mu      sync.Mutex
	alerts  []Alert
	problem string
}

// Open reads the record. fee is one side's cost in percent.
func Open(journalDir string, feed market.Feed, ideas func() []monitor.Idea, feePct float64) (*Watch, error) {
	alerts, err := load(Path(journalDir))
	return &Watch{path: Path(journalDir), feed: feed, ideas: ideas, fee: feePct / 100, now: time.Now,
		bars: map[string][]strategy.Bar{}, alerts: alerts}, err
}

func load(path string) ([]Alert, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Alert
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

// save writes the record; the caller holds the lock.
func (w *Watch) save() error {
	b, err := json.MarshalIndent(w.alerts, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(w.path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(w.path+".tmp", b, 0o644); err != nil {
		return err
	}
	return os.Rename(w.path+".tmp", w.path)
}

func (w *Watch) send(text string) {
	if w.Notify != nil {
		w.Notify(text)
	}
}

// Headline starts or extends a watch if the story reports an escalation.
func (w *Watch) Headline(title string) {
	if !Escalation(title) {
		return
	}
	now := w.now()
	w.mu.Lock()
	for _, a := range w.alerts {
		if slices.ContainsFunc(a.Headlines, func(h Headline) bool { return h.Title == title }) {
			w.mu.Unlock()
			return // already counted, before a restart
		}
	}
	n := len(w.alerts)
	started := n == 0 || now.After(w.alerts[n-1].Expires)
	if started {
		w.alerts = append(w.alerts, Alert{Start: now})
		n++
	}
	a := &w.alerts[n-1]
	a.Expires, a.Count = now.Add(lasts), a.Count+1
	a.Headlines = append(a.Headlines, Headline{now, title})
	if extra := len(a.Headlines) - keepText; extra > 0 {
		a.Headlines = slices.Delete(a.Headlines, 1, 1+extra) // keep the one that started it
	}
	if err := w.save(); err != nil {
		w.problem = err.Error()
	}
	w.mu.Unlock()
	if started {
		w.send("🌐 News watch on (record only, nothing is changed)\n" + title)
	}
}

// Run updates the record until ctx ends.
func (w *Watch) Run(ctx context.Context) {
	for {
		err := w.update(ctx)
		if err != nil && ctx.Err() == nil {
			w.mu.Lock()
			w.problem = err.Error()
			w.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// fetch brings symbol's finished 1h candles up to date.
func (w *Watch) fetch(ctx context.Context, symbol string) error {
	ctx, done := context.WithTimeout(ctx, time.Minute)
	defer done()
	snap, err := w.feed.Fetch(ctx, symbol)
	if err != nil {
		return fmt.Errorf("%s: %w", symbol, err)
	}
	have := w.bars[symbol]
	for _, b := range snap.Closed {
		if n := len(have); n == 0 || b.Time.After(have[n-1].Time) {
			have = append(have, b)
		}
	}
	w.bars[symbol] = have[max(len(have)-keepBars, 0):]
	return nil
}

// trades are the bot's own filled trades.
func (w *Watch) trades() []monitor.Idea {
	return slices.DeleteFunc(slices.Clone(w.ideas()), func(i monitor.Idea) bool {
		return i.Test || !i.Trailing() || !i.WasFilled() || i.Size <= 0 || i.FilledAt.IsZero()
	})
}

// update confirms watches and brings the unfinished figures up to date.
func (w *Watch) update(ctx context.Context) error {
	w.mu.Lock()
	alerts := slices.Clone(w.alerts)
	w.mu.Unlock()
	trades, now := w.trades(), w.now()
	fetched := map[string]error{}
	get := func(symbol string) bool {
		err, ok := fetched[symbol]
		if !ok {
			err = w.fetch(ctx, symbol)
			fetched[symbol] = err
		}
		return err == nil
	}
	var messages []string
	for n := range alerts {
		a := &alerts[n]
		a.Longs, a.Skips = slices.Clone(a.Longs), slices.Clone(a.Skips)
		// A day past expiry, so a late candle can still confirm it.
		if a.Confirmed.IsZero() && now.Before(a.Expires.Add(24*time.Hour)) && get(btc) {
			if at, price, ok := rolledOver(w.bars[btc], a.Start, a.Expires); ok {
				a.Confirmed, a.BTC = at, price
				if now.Sub(at) < recent {
					var held []string
					for _, i := range trades {
						if i.Side == "long" && openAt(i, at) {
							held = append(held, fmt.Sprintf("#%d %s", i.ID, i.Symbol))
						}
					}
					messages = append(messages, fmt.Sprintf("🌐 News watch: BTC rolled over at %.6g\nRecording as if longs were cut: %s\nNothing was changed.",
						price, cmpOr(strings.Join(held, ", "), "none open")))
				}
			}
		}
		for _, i := range trades {
			if i.Side != "long" {
				continue
			}
			if !i.FilledAt.Before(a.Start) && !i.FilledAt.After(a.Expires) {
				k := slices.IndexFunc(a.Skips, func(s Skip) bool { return s.ID == i.ID })
				if (k < 0 || !a.Skips[k].Done) && get(i.Symbol) {
					if s, ok := w.skip(i); ok {
						if k < 0 {
							a.Skips = append(a.Skips, s)
						} else {
							a.Skips[k] = s
						}
					}
				}
			}
			if !a.Confirmed.IsZero() && openAt(i, a.Confirmed) {
				k := slices.IndexFunc(a.Longs, func(l Long) bool { return l.ID == i.ID })
				if (k < 0 || !a.Longs[k].Done) && get(i.Symbol) {
					if l, ok := cut(i, a.Confirmed, w.bars[i.Symbol], w.fee); ok {
						if k < 0 {
							a.Longs = append(a.Longs, l)
						} else {
							a.Longs[k] = l
						}
					}
				}
			}
		}
	}
	w.mu.Lock()
	// A headline may have arrived meanwhile: keep its changes, take only the figures.
	for n, a := range alerts {
		x := &w.alerts[n]
		x.Confirmed, x.BTC, x.Longs, x.Skips = a.Confirmed, a.BTC, a.Longs, a.Skips
	}
	var err error
	if len(alerts) > 0 {
		err = w.save()
	}
	w.problem = ""
	w.mu.Unlock()
	for _, m := range messages {
		w.send(m)
	}
	for _, e := range fetched {
		err = errors.Join(err, e)
	}
	return err
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// rolledOver is the first 1h close during the watch below the low of the hours before it.
func rolledOver(bars []strategy.Bar, start, expires time.Time) (time.Time, float64, bool) {
	for k := breakBars; k < len(bars); k++ {
		end := bars[k].Time.Add(bar)
		if !end.After(start) || end.After(expires) {
			continue
		}
		low := math.Inf(1)
		for _, b := range bars[k-breakBars : k] {
			low = math.Min(low, b.Low)
		}
		if bars[k].Close < low {
			return end, bars[k].Close, true
		}
	}
	return time.Time{}, 0, false
}

func openAt(i monitor.Idea, t time.Time) bool {
	return !i.FilledAt.After(t) && (i.Status == monitor.StatusOpen || i.ClosedAt.After(t))
}

// skip is what not taking a long would have saved.
func (w *Watch) skip(i monitor.Idea) (Skip, bool) {
	s := Skip{ID: i.ID, Symbol: i.Symbol, Done: i.Status == monitor.StatusClosed}
	if s.Done {
		s.Diff = -i.Notional * i.ResultPct / 100
		return s, true
	}
	bars := w.bars[i.Symbol]
	if len(bars) == 0 {
		return s, false
	}
	s.Diff = -i.Size * (bars[len(bars)-1].Close - i.Entry)
	return s, true
}

// cut compares holding a long with closing it at t, and with shorting it from there.
func cut(i monitor.Idea, t time.Time, bars []strategy.Bar, fee float64) (Long, bool) {
	l := Long{ID: i.ID, Symbol: i.Symbol, Closed: i.Status == monitor.StatusClosed}
	k, _ := slices.BinarySearchFunc(bars, t, func(b strategy.Bar, t time.Time) int { return b.Time.Compare(t) })
	// bars[k-1] is the last candle to finish by t.
	if k == 0 || t.Sub(bars[k-1].Time) > 3*bar {
		return l, false
	}
	l.Price = bars[k-1].Close
	last := bars[len(bars)-1].Close
	exit := last
	if l.Closed {
		exit = i.Exit
	}
	l.Close = i.Size * (l.Price - exit) // either way the long pays one exit fee
	atr, ok := fourHourRange(bars[:k])
	if !ok {
		return l, false
	}
	stop, low, cover := l.Price+shortStop*atr, l.Price, last
	for _, b := range bars[k:] {
		if b.High >= stop {
			cover, l.ShortDone = math.Max(stop, b.Open), true
			break
		}
		low = math.Min(low, b.Low)
		if b.Time.Add(bar).Unix()%int64(4*time.Hour/time.Second) == 0 {
			stop = math.Min(stop, low+shortBack*atr)
		}
	}
	l.Short = i.Size * (l.Price - cover - (l.Price+cover)*fee)
	l.Done = l.Closed && l.ShortDone
	return l, true
}

// fourHourRange is the average true range of the last finished 4h candles, built from 1h ones.
func fourHourRange(hours []strategy.Bar) (float64, bool) {
	var four []strategy.Bar
	for _, b := range hours[max(len(hours)-4*(atrBars+3), 0):] {
		at := b.Time.Truncate(4 * time.Hour)
		if n := len(four); n > 0 && four[n-1].Time.Equal(at) {
			x := &four[n-1]
			x.High, x.Low, x.Close = math.Max(x.High, b.High), math.Min(x.Low, b.Low), b.Close
			continue
		}
		four = append(four, strategy.Bar{Time: at, High: b.High, Low: b.Low, Close: b.Close})
	}
	if len(hours) > 0 && hours[len(hours)-1].Time.Add(bar).Truncate(4*time.Hour) != hours[len(hours)-1].Time.Add(bar) {
		four = four[:len(four)-1] // still forming
	}
	if len(four) <= atrBars {
		return 0, false
	}
	sum := 0.0
	for k := len(four) - atrBars; k < len(four); k++ {
		c := four[k-1].Close
		sum += math.Max(four[k].High, c) - math.Min(four[k].Low, c)
	}
	return sum / atrBars, true
}
