package edge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	reward   = 3.0 // target, in multiples of the risk
	holdBars = day // give up after a day
	keepBars = 16000
	gateDays = 90 // before real money
	gateN    = 150
)

// The coins the model learnt on, in its numbering. Bitcoin is also read for the others.
var coins = []string{"BTC", "ETH", "SOL", "DOGE", "BNB", "ZEC"}

// Trade is one paper trade.
type Trade struct {
	ID      int     `json:"id"`
	Coin    string  `json:"coin"`
	Kind    int     `json:"kind"`
	Side    int     `json:"side"`
	Time    int64   `json:"time"`
	Entry   float64 `json:"entry"`
	Stop    float64 `json:"stop"`
	Target  float64 `json:"target"`
	Score   float64 `json:"score"`     // the model's
	Points  int     `json:"checklist"` // out of 100
	Met     []bool  `json:"met"`       // the checklist, line by line
	Alerted bool    `json:"alerted"`
	Seen    int64   `json:"seen"` // the last candle looked at
	Closed  int64   `json:"closed,omitempty"`
	R       float64 `json:"r"` // result after costs, in multiples of the risk
	Unknown bool    `json:"unknown,omitempty"`
}

// Options are the tracker's settings.
type Options struct {
	CostPct float64 // round-trip fees and slippage
	Path    string
	BaseURL string
}

// Tracker scores setups as candles close and follows the paper trades.
type Tracker struct {
	Notify func(string)

	opts  Options
	model *Model
	api   *okx
	bars  map[string][]Bar
	done  map[string]int64 // the last candle scored, by coin

	mu     sync.Mutex
	trades []Trade
	status string
}

// Path is where the paper trades are kept.
func Path(journalDir string) string { return filepath.Join(journalDir, "paper_score.json") }

// Load reads the paper trades. A missing file means there are none.
func Load(path string) ([]Trade, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Trade
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

// New makes a tracker.
func New(opts Options) (*Tracker, error) {
	m, err := LoadModel()
	if err != nil {
		return nil, err
	}
	trades, err := Load(opts.Path)
	return &Tracker{opts: opts, model: m, api: newOKX(opts.BaseURL), trades: trades, bars: map[string][]Bar{}, done: map[string]int64{},
		status: "loading 50 days of candles", Notify: func(string) {}}, err
}

// Run checks for newly closed candles until ctx ends.
func (t *Tracker) Run(ctx context.Context) {
	for {
		var failed error
		for _, coin := range coins {
			if err := t.check(ctx, coin); err != nil {
				failed = fmt.Errorf("%s: %w", coin, err)
			}
			if ctx.Err() != nil {
				return
			}
		}
		t.mu.Lock()
		t.status = ""
		if failed != nil {
			t.status = failed.Error()
		}
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second): // no requests until the next candle closes
		}
	}
}

func (t *Tracker) check(ctx context.Context, coin string) error {
	// Nothing new can have closed yet: don't ask.
	if last := t.done[coin]; last != 0 && time.Now().Unix() < last+barSec+2 {
		return nil
	}
	bars, err := t.api.update(ctx, coin, t.bars[coin], keepBars)
	if err != nil {
		return err
	}
	t.bars[coin] = bars
	if len(bars) == 0 {
		return fmt.Errorf("no candles")
	}
	if err := t.follow(coin, bars); err != nil {
		return err
	}
	last := bars[len(bars)-1]
	age := time.Now().Unix() - last.T
	if len(bars) < need || last.T == t.done[coin] {
		if len(bars) < need {
			return fmt.Errorf("only %d candles of %d", len(bars), need)
		}
		return nil
	}
	if last.OI <= 0 && age < 4*60 {
		return nil // give the open interest a moment to arrive
	}
	btc := t.bars["BTC"]
	if len(btc) == 0 || btc[len(btc)-1].T < last.T {
		return nil
	}
	t.done[coin] = last.T
	if age > 2*barSec {
		return nil // too late to act on
	}
	s := newSeries(bars)
	found := candidates(s)
	if len(found) == 0 {
		return nil
	}
	p, err := t.api.crowding(ctx, coin)
	if err != nil {
		return err
	}
	b := newSeries(btc)
	for _, c := range found {
		x := features(s, b, c, slices.Index(coins, coin))
		if err := t.open(coin, c, last, t.model.Score(x), checklist(s, c, p)); err != nil {
			return err
		}
	}
	return nil
}

// open records a setup the model rates highly enough, and alerts the best of them.
func (t *Tracker) open(coin string, c Candidate, bar Bar, score float64, items []Item) error {
	if score < t.model.RecordCut {
		return nil
	}
	t.mu.Lock()
	id := 1
	for _, x := range t.trades {
		id = max(id, x.ID+1)
		if x.Closed == 0 && !x.Unknown && x.Coin == coin && x.Side == c.Side && x.Kind == c.Kind {
			t.mu.Unlock()
			return nil // already in this one
		}
	}
	d := float64(c.Side)
	risk := math.Max(math.Abs(bar.C-c.Level), bar.C*minRisk)
	tr := Trade{ID: id, Coin: coin, Kind: c.Kind, Side: c.Side, Time: bar.T, Seen: bar.T, Entry: bar.C,
		Stop: bar.C - d*risk, Target: bar.C + d*reward*risk, Score: score, Alerted: score >= t.model.AlertCut}
	for _, it := range items {
		tr.Met = append(tr.Met, it.Met)
		if it.Met {
			tr.Points += it.Points
		}
	}
	t.trades = append(t.trades, tr)
	err := t.save()
	t.mu.Unlock()
	if tr.Alerted {
		t.Notify(alertText(tr, items, t.model))
	}
	return err
}

func alertText(tr Trade, items []Item, m *Model) string {
	side, mark := "LONG", "🟢"
	if tr.Side < 0 {
		side, mark = "SHORT", "🔴"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s PAPER %s %s #%d · %s\n", mark, side, tr.Coin, tr.ID, KindNames[tr.Kind])
	fmt.Fprintf(&b, "Entry %s · wrong at %s · target %s (%.0f:1)\n", price(tr.Entry), price(tr.Stop), price(tr.Target), reward)
	fmt.Fprintf(&b, "Model %+.2f (alerts from %+.2f) · checklist %d/100\n", tr.Score, m.AlertCut, tr.Points)
	for _, it := range items {
		box := "✗"
		if it.Met {
			box = "✓"
		}
		fmt.Fprintf(&b, "%s %s\n", box, it.Name)
	}
	fmt.Fprintf(&b, "Paper only, not proven. Took it? go run . paper took %d", tr.ID)
	return b.String()
}

func price(p float64) string {
	if p < 10 {
		return strconv.FormatFloat(p, 'f', 5, 64)
	}
	return strconv.FormatFloat(p, 'f', 2, 64)
}

// follow closes this coin's trades that reached their stop, target or time.
func (t *Tracker) follow(coin string, bars []Bar) error {
	t.mu.Lock()
	var msgs []string
	changed := false
	for i := range t.trades {
		tr := &t.trades[i]
		if tr.Coin != coin || tr.Closed != 0 || tr.Unknown {
			continue
		}
		if bars[0].T > tr.Seen+barSec { // off too long to know what happened
			tr.Unknown, changed = true, true
			continue
		}
		d := float64(tr.Side)
		for _, b := range bars {
			if b.T <= tr.Seen {
				continue
			}
			tr.Seen, changed = b.T, true
			worst, best := b.L, b.H
			if tr.Side < 0 {
				worst, best = b.H, b.L
			}
			out := 0.0
			switch {
			case d*(worst-tr.Stop) <= 0:
				out = tr.Stop
				if d*(b.O-tr.Stop) < 0 {
					out = b.O // gapped past it
				}
			case d*(best-tr.Target) >= 0:
				out = tr.Target
			case b.T-tr.Time >= holdBars*barSec:
				out = b.C
			default:
				continue
			}
			tr.Closed = b.T
			tr.R = (d*(out-tr.Entry) - t.opts.CostPct/100*tr.Entry) / math.Abs(tr.Entry-tr.Stop)
			if tr.Alerted {
				msgs = append(msgs, fmt.Sprintf("PAPER %s #%d closed at %s: %+.2fR", tr.Coin, tr.ID, price(out), tr.R))
			}
			break
		}
	}
	var err error
	if changed {
		err = t.save()
	}
	t.mu.Unlock()
	for _, m := range msgs {
		t.Notify(m)
	}
	return err
}

func (t *Tracker) save() error {
	data, err := json.MarshalIndent(t.trades, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(t.opts.Path), 0o755); err != nil {
		return err
	}
	tmp := t.opts.Path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, t.opts.Path)
}

// Lines are what the dashboard shows.
func (t *Tracker) Lines() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.status != "" {
		return []string{"Paper score: " + t.status}
	}
	n, open, sum := 0, 0, 0.0
	for _, x := range t.trades {
		switch {
		case !x.Alerted || x.Unknown:
		case x.Closed == 0:
			open++
		default:
			n, sum = n+1, sum+x.R
		}
	}
	return []string{fmt.Sprintf("Paper score: %d open · %d closed, %+.1fR in all", open, n, sum)}
}

// The trades you took are kept in their own file, so marking one never collides with the
// running app rewriting its record.
func takenPath(path string) string { return strings.TrimSuffix(path, ".json") + "_taken.txt" }

// readTaken is the trade numbers marked as taken. A missing or unreadable file means none.
func readTaken(path string) map[int]bool {
	data, _ := os.ReadFile(takenPath(path))
	taken := map[int]bool{}
	for _, f := range strings.Fields(string(data)) {
		if id, err := strconv.Atoi(f); err == nil {
			taken[id] = true
		}
	}
	return taken
}

// MarkTaken records that you took a trade.
func MarkTaken(path string, id int) error {
	trades, err := Load(path)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(trades, func(x Trade) bool { return x.ID == id }) {
		return fmt.Errorf("there is no paper trade #%d", id)
	}
	f, err := os.OpenFile(takenPath(path), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, id)
	return errors.Join(err, f.Close())
}

// Report lists recent alerts, compares groups and says how far off real money is.
func Report(out io.Writer, path string, now time.Time) error {
	trades, err := Load(path)
	if err != nil {
		return err
	}
	taken := readTaken(path)
	if len(trades) == 0 {
		fmt.Fprintln(out, "No paper trades yet.")
		return nil
	}
	var alerts []Trade
	for _, x := range trades {
		if x.Alerted {
			alerts = append(alerts, x)
		}
	}
	fmt.Fprintln(out, "Latest alerts\n  #  time (local)  coin  side   setup                          list  result  took")
	for _, x := range alerts[max(len(alerts)-15, 0):] {
		side, result, mine := "long", "open", ""
		if x.Side < 0 {
			side = "short"
		}
		if x.Unknown {
			result = "unknown"
		} else if x.Closed != 0 {
			result = fmt.Sprintf("%+.2fR", x.R)
		}
		if taken[x.ID] {
			mine = "yes"
		}
		fmt.Fprintf(out, "%3d  %s  %-4s  %-5s  %-30s %3d  %6s  %s\n", x.ID, time.Unix(x.Time, 0).Format("Jan 02 15:04"), x.Coin, side, KindNames[x.Kind], x.Points, result, mine)
	}
	fmt.Fprintln(out, "\nClosed trades, in R (multiples of the amount risked), after costs")
	for _, g := range []struct {
		name string
		in   func(Trade) bool
	}{
		{"Alerted", func(x Trade) bool { return x.Alerted }},
		{"  you took", func(x Trade) bool { return x.Alerted && taken[x.ID] }},
		{"  you skipped", func(x Trade) bool { return x.Alerted && !taken[x.ID] }},
		{"Recorded, no alert", func(x Trade) bool { return !x.Alerted }},
		{"Checklist 85+", func(x Trade) bool { return x.Points >= 85 }},
		{"Checklist under 70", func(x Trade) bool { return x.Points < 70 }},
	} {
		n, won, sum, peak, fall := 0, 0, 0.0, 0.0, 0.0
		for _, x := range trades {
			if x.Closed == 0 || x.Unknown || !g.in(x) {
				continue
			}
			n, sum = n+1, sum+x.R
			if x.R > 0 {
				won++
			}
			peak = math.Max(peak, sum)
			fall = math.Max(fall, peak-sum)
		}
		if n == 0 {
			fmt.Fprintf(out, "  %-20s none yet\n", g.name)
			continue
		}
		fmt.Fprintf(out, "  %-20s %4d  average %+.2fR  total %+.1fR  winners %d%%  largest fall %.1fR\n", g.name, n, sum/float64(n), sum, won*100/n, fall)
	}
	n, sum := 0, 0.0
	for _, x := range alerts {
		if x.Closed != 0 && !x.Unknown {
			n, sum = n+1, sum+x.R
		}
	}
	days := int(now.Sub(time.Unix(trades[0].Time, 0)).Hours() / 24)
	verdict := "not yet"
	if days >= gateDays && n >= gateN && sum > 0 {
		verdict = "met: check the largest fall is one you could live with"
	}
	fmt.Fprintf(out, "\nBefore real money: %d/%d days, %d/%d alerted trades, total %+.1fR (needs to be above 0): %s\n", days, gateDays, n, gateN, sum, verdict)
	return nil
}
