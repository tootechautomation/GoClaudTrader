package watch

// The fast book: paper trades on 15m candles after a big move, long and short. It is kept
// apart from the account, its limits and its results. Testing on 16 coins, 2021-2026, had
// each of these rules losing a little after fees (see README.md); it is here to be watched.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

// The fast rules.
const (
	FastReversal = "reversal" // back over the 20 average after a big move the other way
	FastMomentum = "momentum" // a new 24h extreme on heavy volume
	FastDip      = "dip"      // a limit at the 1h average after a big move, joining it
)

var fastRules = []string{FastReversal, FastMomentum, FastDip}

const (
	bigMove     = 3.0 // in average hourly ranges, from the 24h high or low
	fastDay     = 96  // 15m candles
	fastFresh   = 32  // candles a big move stays worth trading
	fastNeed    = 200 // candles of history
	fastLong    = 48 * time.Hour
	fastDollars = 1000.0 // in each trade
	minRisk     = 0.004  // stops closer than this are mostly fees
	maxRisk     = 0.08
)

// FastCosts are the fees, as percents: limit orders, and stops and market orders.
type FastCosts struct{ MakerPct, TakerPct float64 }

// FastTrade is one paper trade, or a limit order waiting to become one.
type FastTrade struct {
	Symbol  string    `json:"symbol"`
	Rule    string    `json:"rule"`
	Side    int       `json:"side"` // 1 long, -1 short
	Entry   float64   `json:"entry"`
	Stop    float64   `json:"stop"`
	Risk    float64   `json:"risk"` // entry to first stop
	Waiting bool      `json:"waiting,omitempty"`
	Opened  time.Time `json:"opened"`
	Seen    time.Time `json:"seen"` // prices before this are done with
	Best    float64   `json:"best,omitempty"`
	Half    bool      `json:"half,omitempty"` // half taken at 1R
	Closed  time.Time `json:"closed,omitzero"`
	Exit    float64   `json:"exit,omitempty"`
	Result  float64   `json:"result,omitempty"` // dollars after fees
	R       float64   `json:"r,omitempty"`
	Gained  float64   `json:"gained,omitempty"` // fraction of entry booked so far, after fees
}

type book struct {
	path   string
	costs  FastCosts
	trades []FastTrade
	read   map[string]time.Time // newest 15m candle already looked at, by symbol
}

// FastPath is where the fast trades are kept.
func FastPath(journalDir string) string { return filepath.Join(journalDir, "fast.json") }

func loadFast(path string) ([]FastTrade, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []FastTrade
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

// UseFast turns the fast book on.
func (w *Watcher) UseFast(journalDir string, costs FastCosts) error {
	path := FastPath(journalDir)
	trades, err := loadFast(path)
	if err != nil {
		return err
	}
	w.fast = &book{path: path, costs: costs, trades: trades, read: map[string]time.Time{}}
	return nil
}

func (b *book) save() error {
	raw, err := json.MarshalIndent(b.trades, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(b.path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(b.path+".tmp", raw, 0o644); err != nil {
		return err
	}
	return os.Rename(b.path+".tmp", b.path)
}

// fastSignal is an entry a rule asks for, at the close of the newest candle.
type fastSignal struct {
	Rule    string
	Side    int
	Entry   float64
	Stop    float64
	Waiting bool      // rest a limit at Entry
	Since   time.Time // the move it comes from
}

// fastScan reads closed 15m candles, both ways: a short is a long with prices upside down.
func fastScan(q []strategy.Bar) []fastSignal {
	if len(q) < fastNeed {
		return nil
	}
	var out []fastSignal
	for _, side := range []int{1, -1} {
		b := q
		if side < 0 {
			b = slices.Clone(q)
			for i, x := range b {
				b[i].Open, b[i].High, b[i].Low, b[i].Close = -x.Open, -x.Low, -x.High, -x.Close
			}
		}
		for _, s := range fastLongs(b) {
			risk := (s.Entry - s.Stop) / math.Abs(s.Entry)
			if risk < minRisk || risk > maxRisk {
				continue
			}
			s.Side, s.Entry, s.Stop = side, math.Abs(s.Entry), math.Abs(s.Stop)
			out = append(out, s)
		}
	}
	return out
}

func fastLongs(b []strategy.Bar) []fastSignal {
	n := len(b)
	last := n - 1
	hours := group(b, time.Hour)
	if end := b[last].Time.Add(window); !end.Truncate(time.Hour).Equal(end) {
		hours = hours[:len(hours)-1] // still forming
	}
	if len(hours) < 20 {
		return nil
	}
	atr1h := strategy.BarsATR(hours, len(hours)-1, 14)
	atr15 := strategy.BarsATR(b, last, 14)
	if atr1h <= 0 || atr15 <= 0 {
		return nil
	}
	extremes := func(i int) (high, low float64) { // of the day ending at candle i
		high, low = b[i].High, b[i].Low
		for _, x := range b[max(0, i-fastDay+1):i] {
			high, low = math.Max(high, x.High), math.Min(low, x.Low)
		}
		return
	}
	// The newest bottom of a big drop, and the newest top of a big jump.
	bottom, top := -1, -1
	for i := last; i >= last-fastFresh && i >= fastDay; i-- {
		high, low := extremes(i)
		if bottom < 0 && b[i].Low <= low && (high-b[i].Low)/atr1h >= bigMove {
			bottom = i
		}
		if top < 0 && b[i].High >= high && (b[i].High-low)/atr1h >= bigMove {
			top = i
		}
	}
	var out []fastSignal
	x := b[last]
	// Reversal: the first close back over the 20 average since the bottom.
	if bottom >= 0 && bottom < last && x.Close > average(b, 20) && b[last-1].Close <= average(b[:last], 20) {
		out = append(out, fastSignal{Rule: FastReversal, Entry: x.Close, Stop: b[bottom].Low - 0.1*atr15, Since: b[bottom].Time})
	}
	// Momentum: this candle broke to a new day's high on twice the usual volume.
	if top == last {
		volume := 0.0
		for _, y := range b[last-20 : last] {
			volume += y.Volume / 20
		}
		before, _ := extremes(last - 1)
		earlier, _ := extremes(last - 2)
		if x.Volume >= 2*volume && x.Close > before && b[last-1].Close <= earlier {
			out = append(out, fastSignal{Rule: FastMomentum, Entry: x.Close, Stop: x.Close - 1.5*atr1h, Since: x.Time})
		}
	}
	// Dip: price is above the 1h average after a big jump; wait for it there.
	if top >= 0 {
		if level := average(hours, 5); x.Close > level {
			out = append(out, fastSignal{Rule: FastDip, Entry: level, Stop: level - atr1h, Waiting: true, Since: b[top].Time})
		}
	}
	return out
}

// signals looks at a newly closed 15m candle: it trails the open trades and takes new ones.
// The caller holds the lock.
func (b *book) signals(sym string, q []strategy.Bar, now time.Time) (notes []string) {
	n := len(q)
	if n < fastNeed || !q[n-1].Time.After(b.read[sym]) {
		return nil
	}
	b.read[sym] = q[n-1].Time
	closed := q[n-1].Time.Add(window)
	atr := strategy.BarsATR(q, n-1, 14)
	for i := range b.trades {
		t := &b.trades[i]
		if t.Symbol != sym || !t.Closed.IsZero() || t.Waiting || closed.Before(t.Opened) {
			continue
		}
		d := float64(t.Side)
		if d*(q[n-1].Close-t.Best) > 0 {
			t.Best = q[n-1].Close
		}
		if stop := t.Best - d*3*atr; t.Half && d*(stop-t.Stop) > 0 {
			t.Stop = stop
		}
	}
	// Orders are worked out afresh at each candle.
	b.trades = slices.DeleteFunc(b.trades, func(t FastTrade) bool { return t.Symbol == sym && t.Waiting })
	if now.Sub(closed) > 5*time.Minute {
		return nil // too old to act on, as after a restart
	}
	for _, s := range fastScan(q) {
		busy := slices.ContainsFunc(b.trades, func(t FastTrade) bool {
			if t.Symbol != sym || t.Rule != s.Rule {
				return false
			}
			// One open trade a rule, and one dip order a jump.
			return t.Closed.IsZero() && (!t.Waiting || t.Side == s.Side) || s.Rule == FastDip && t.Side == s.Side && t.Opened.After(s.Since)
		})
		if busy {
			continue
		}
		t := FastTrade{Symbol: sym, Rule: s.Rule, Side: s.Side, Entry: s.Entry, Stop: s.Stop, Risk: math.Abs(s.Entry - s.Stop),
			Waiting: s.Waiting, Opened: closed, Seen: closed, Best: s.Entry}
		if !t.Waiting {
			t.Gained = -b.costs.TakerPct / 100
			notes = append(notes, t.entryNote())
		}
		b.trades = append(b.trades, t)
	}
	return notes
}

// price applies candles to a symbol's trades: fills, stops, the half taken at 1R and the
// two-day limit. Within a candle the stop is taken to come first. The caller holds the lock.
func (b *book) price(sym string, bars []strategy.Bar, size time.Duration) (notes []string, changed bool) {
	for i := range b.trades {
		t := &b.trades[i]
		if t.Symbol != sym || !t.Closed.IsZero() {
			continue
		}
		d := float64(t.Side)
		for _, x := range bars {
			if x.Time.Before(t.Seen.Truncate(size)) || x.Time.Add(size).Before(t.Seen) {
				continue
			}
			worst, best := x.Low, x.High
			if t.Side < 0 {
				worst, best = x.High, x.Low
			}
			filled := false
			if t.Waiting {
				if d*(worst-t.Entry) > -t.Entry*0.0002 {
					continue
				}
				t.Waiting, t.Opened, t.Gained, filled, changed = false, x.Time, -b.costs.MakerPct/100, true, true
				t.Seen = x.Time.Add(size) // its high may have come before the fill
				notes = append(notes, t.entryNote())
			}
			left := 1.0
			if t.Half {
				left = 0.5
			}
			if d*(worst-t.Stop) <= 0 {
				out := t.Stop
				if !filled && d*(x.Open-t.Stop) < 0 && !x.Time.Before(t.Seen) {
					out = x.Open // opened past the stop
				}
				notes, changed = append(notes, b.close(t, out, left, x.Time)), true
				break
			}
			if goal := t.Entry + d*t.Risk; !t.Half && !filled && d*(best-goal) >= 0 {
				t.Gained += 0.5 * (t.Risk - goal*b.costs.TakerPct/100) / t.Entry
				t.Half, changed = true, true
				t.Seen = x.Time.Add(size) // so its low isn't held against the raised stop
				if d*(t.Entry-t.Stop) > 0 {
					t.Stop = t.Entry
				}
			} else if x.Time.Sub(t.Opened) >= fastLong {
				notes, changed = append(notes, b.close(t, x.Close, left, x.Time)), true
				break
			}
		}
		if n := len(bars); n > 0 && t.Closed.IsZero() && bars[n-1].Time.After(t.Seen) {
			t.Seen = bars[n-1].Time
		}
	}
	return notes, changed
}

func (b *book) close(t *FastTrade, at, part float64, when time.Time) string {
	t.Gained += part * (float64(t.Side)*(at-t.Entry) - at*b.costs.TakerPct/100) / t.Entry
	t.Exit, t.Closed = at, when
	t.Result, t.R = t.Gained*fastDollars, t.Gained*t.Entry/t.Risk
	coin, _, _ := strings.Cut(t.Symbol, "/")
	return fmt.Sprintf("⚡ FAST %s %s %s closed at %.6g: %+.2f$ (%+.2fR) · paper", coin, t.sideName(), t.Rule, at, t.Result, t.R)
}

func (t FastTrade) sideName() string {
	if t.Side > 0 {
		return "long"
	}
	return "short"
}

func (t FastTrade) entryNote() string {
	coin, _, _ := strings.Cut(t.Symbol, "/")
	return fmt.Sprintf("⚡ FAST %s %s %s at %.6g\nStop %.6g · half off at %.6g, the rest trails · $%.0f paper",
		coin, t.sideName(), t.Rule, t.Entry, t.Stop, t.Entry+float64(t.Side)*t.Risk, fastDollars)
}

// trade runs the fast book on a symbol's latest candles.
func (w *Watcher) trade(sym string, quarter, minute []strategy.Bar) {
	if w.fast == nil || len(minute) == 0 {
		return
	}
	now := w.now()
	w.mu.Lock()
	b := w.fast
	// First the time the minute candles don't reach back to, as after a restart.
	before := slices.IndexFunc(quarter, func(x strategy.Bar) bool { return !x.Time.Add(window).Before(minute[0].Time) })
	if before < 0 {
		before = len(quarter)
	}
	old, changed1 := b.price(sym, quarter[:before], window)
	notes, changed2 := b.price(sym, minute, time.Minute)
	count := len(b.trades)
	fresh := b.signals(sym, quarter, now)
	notes = append(append(old, notes...), fresh...)
	if changed1 || changed2 || len(fresh) > 0 || len(b.trades) != count {
		if err := b.save(); err != nil {
			w.problem = err.Error()
		}
	}
	w.mu.Unlock()
	for _, n := range notes {
		w.Notify(n)
	}
}

// fastLines is the fast book's part of the dashboard, and a few words for the main
// page; the caller holds the lock.
func (w *Watcher) fastLines() ([]string, string) {
	if w.fast == nil {
		return nil, ""
	}
	day := w.now().Add(-24 * time.Hour)
	var held []string
	open, waiting, closed, total := 0, 0, 0, 0.0
	for _, t := range w.fast.trades {
		coin, _, _ := strings.Cut(t.Symbol, "/")
		switch {
		case !t.Closed.IsZero():
			if t.Closed.After(day) {
				closed++
				total += t.Result
			}
		case t.Waiting:
			waiting++
			held = append(held, fmt.Sprintf("⚡ %s %s limit %.6g · stop %.6g", coin, t.sideName(), t.Entry, t.Stop))
		default:
			open++
			held = append(held, fmt.Sprintf("⚡ %s %s %s from %.6g · stop %.6g", coin, t.sideName(), t.Rule, t.Entry, t.Stop))
		}
	}
	head := fmt.Sprintf("Fast book (paper, apart from the account): %d open, %d waiting · last 24h %d closed %+.2f$ · go run . fast", open, waiting, closed, total)
	brief := fmt.Sprintf("fast %d open, %+.0f$ 24h", open, total)
	return append([]string{head}, held[max(len(held)-6, 0):]...), brief
}

// FastReport says how each fast rule has done.
func FastReport(out io.Writer, path string) error {
	trades, err := loadFast(path)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Fast book: paper trades of $%.0f, results after fees.\n\n%-10s %7s %6s %10s %9s %6s\n", fastDollars, "rule", "closed", "wins", "total", "average", "open")
	for _, rule := range fastRules {
		n, wins, open, total, r := 0, 0, 0, 0.0, 0.0
		for _, t := range trades {
			switch {
			case t.Rule != rule || t.Waiting:
			case t.Closed.IsZero():
				open++
			default:
				n++
				total += t.Result
				r += t.R
				if t.Result > 0 {
					wins++
				}
			}
		}
		rate, avg := "-", "-"
		if n > 0 {
			rate, avg = fmt.Sprintf("%.0f%%", 100*float64(wins)/float64(n)), fmt.Sprintf("%+.2fR", r/float64(n))
		}
		fmt.Fprintf(out, "%-10s %7d %6s %+9.2f$ %9s %6d\n", rule, n, rate, total, avg, open)
	}
	fmt.Fprintln(out, "\nTesting had all three losing about 0.1R a trade. Judge them on a few hundred trades, not a few.")
	return nil
}
