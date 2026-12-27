package edge

// Paper shorts when an 8-hour candle breaks its support line. The app trades nothing else
// short; see README.md for what testing showed.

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
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

// LineTrade is one paper short.
type LineTrade struct {
	ID      int     `json:"id"`
	Coin    string  `json:"coin"`
	Time    int64   `json:"time"` // when the breaking candle closed
	Entry   float64 `json:"entry"`
	Stop    float64 `json:"stop"`
	Target  float64 `json:"target"`
	Seen    int64   `json:"seen"`
	Closed  int64   `json:"closed,omitempty"`
	R       float64 `json:"r"`
	Unknown bool    `json:"unknown,omitempty"`
}

// LineTracker watches for support breaks and keeps the longer-term lines.
type LineTracker struct {
	Notify func(string)

	opts Options
	api  *okx
	bars map[string][]hlc
	done map[string]int64 // close time of the last 8h candle checked

	mu     sync.Mutex
	guides map[string][]strategy.Guide
	trades []LineTrade
	status string
}

// LinePath is where the paper shorts are kept.
func LinePath(journalDir string) string { return filepath.Join(journalDir, "paper_lines.json") }

// LoadLines reads the paper shorts. A missing file means there are none.
func LoadLines(path string) ([]LineTrade, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []LineTrade
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

func saveLines(path string, trades []LineTrade) error {
	data, err := json.MarshalIndent(trades, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", data, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// NewLines makes a line tracker.
func NewLines(opts Options) (*LineTracker, error) {
	trades, err := LoadLines(opts.Path)
	return &LineTracker{opts: opts, api: newOKX(opts.BaseURL), trades: trades, bars: map[string][]hlc{}, done: map[string]int64{},
		guides: map[string][]strategy.Guide{}, status: "loading 500 days of candles", Notify: func(string) {}}, err
}

// Run checks for newly closed candles until ctx ends.
func (t *LineTracker) Run(ctx context.Context) {
	for {
		var failed error
		for _, coin := range coins {
			if err := t.check(ctx, coin, time.Now().Unix()); err != nil {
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
		case <-time.After(5 * time.Second): // no requests until the next 4h candle closes
		}
	}
}

func (t *LineTracker) check(ctx context.Context, coin string, now int64) error {
	have := t.bars[coin]
	since := now - lineBars*h4
	if n := len(have); n > 0 {
		if now < have[n-1].T+2*h4+2 {
			return nil // nothing new has closed
		}
		since = have[n-1].T - h4
	}
	inst := coin + "-USDT-SWAP"
	raw, err := t.api.rows(ctx, "/api/v5/market/candles?bar=4H&limit=300&instId="+inst,
		"/api/v5/market/history-candles?bar=4H&limit=300&instId="+inst, "after", since)
	if err != nil {
		return err
	}
	bars := mergeLines(have, raw)
	if len(bars) == 0 {
		return fmt.Errorf("no candles")
	}
	t.bars[coin] = bars
	return t.apply(coin, bars, now)
}

// mergeLines adds finished candles (time, open, high, low, close, ..., done).
func mergeLines(bars []hlc, rows [][]string) []hlc {
	byTime := map[int64]hlc{}
	for _, b := range bars {
		byTime[b.T] = b
	}
	for _, r := range rows {
		if len(r) >= 9 && r[8] == "1" {
			byTime[millis(r[0])] = hlc{millis(r[0]), num(r[1]), num(r[2]), num(r[3]), num(r[4])}
		}
	}
	out := make([]hlc, 0, len(byTime))
	for _, b := range byTime {
		out = append(out, b)
	}
	slices.SortFunc(out, func(a, b hlc) int { return int(a.T - b.T) })
	return out[max(len(out)-lineBars, 0):]
}

// apply follows the open shorts, redraws the lines and looks for a new break.
func (t *LineTracker) apply(coin string, bars []hlc, now int64) error {
	lines := guides(bars)
	eight := group(bars, h8, 0)
	t.mu.Lock()
	t.guides[coin] = lines
	msgs, changed := t.follow(coin, bars)
	open := false
	id := 1
	for _, x := range t.trades {
		id = max(id, x.ID+1)
		open = open || x.Coin == coin && x.Closed == 0 && !x.Unknown
	}
	if n := len(eight); n > 0 {
		closed := eight[n-1].T + h8
		fresh := closed != t.done[coin] && now-closed < 30*60 // later than that is too late to act on
		t.done[coin] = closed
		if risk, broke := supportBreak(eight); broke && fresh && !open && !t.recorded(coin, closed) {
			e := eight[n-1].C
			tr := LineTrade{ID: id, Coin: coin, Time: closed, Seen: closed, Entry: e, Stop: e + risk, Target: e - reward*risk}
			t.trades, changed = append(t.trades, tr), true
			msgs = append(msgs, lineAlert(tr, lines, now))
		}
	}
	var err error
	if changed {
		err = saveLines(t.opts.Path, t.trades)
	}
	t.mu.Unlock()
	for _, m := range msgs {
		t.Notify(m)
	}
	return err
}

func (t *LineTracker) recorded(coin string, at int64) bool {
	for _, x := range t.trades {
		if x.Coin == coin && x.Time == at {
			return true
		}
	}
	return false
}

// follow closes this coin's shorts that reached their stop, target or time. A candle that
// reached both counts as stopped.
func (t *LineTracker) follow(coin string, bars []hlc) (msgs []string, changed bool) {
	for i := range t.trades {
		tr := &t.trades[i]
		if tr.Coin != coin || tr.Closed != 0 || tr.Unknown {
			continue
		}
		if bars[0].T > tr.Seen {
			tr.Unknown, changed = true, true
			continue
		}
		for _, b := range bars {
			if b.T < tr.Seen {
				continue
			}
			tr.Seen, changed = b.T+h4, true
			out := 0.0
			switch {
			case b.H >= tr.Stop:
				out = math.Max(tr.Stop, b.O)
			case b.L <= tr.Target:
				out = tr.Target
			case b.T+h4-tr.Time >= lineHold*h8:
				out = b.C
			default:
				continue
			}
			tr.Closed = b.T + h4
			tr.R = (tr.Entry - out - t.opts.CostPct/100*tr.Entry) / (tr.Stop - tr.Entry)
			msgs = append(msgs, fmt.Sprintf("PAPER SHORT %s #L%d closed at %s: %+.2fR", tr.Coin, tr.ID, price(out), tr.R))
			break
		}
	}
	return msgs, changed
}

func lineAlert(tr LineTrade, lines []strategy.Guide, now int64) string {
	var b strings.Builder
	fmt.Fprintf(&b, "🔴 PAPER SHORT %s #L%d · 8h support line broke\n", tr.Coin, tr.ID)
	fmt.Fprintf(&b, "Entry %s · stop %s · target %s (%.0f:1) · out after 10 days\n", price(tr.Entry), price(tr.Stop), price(tr.Target), reward)
	for _, g := range lines {
		if g.Span == "8h" {
			continue
		}
		p := g.At(time.Unix(now, 0))
		where := "above"
		if p < tr.Entry {
			where = "below"
		}
		name := map[string]string{"D": "Daily", "W": "Weekly"}[g.Span] + " support line"
		if g.Resistance {
			name = map[string]string{"D": "Daily", "W": "Weekly"}[g.Span] + " resistance line"
		}
		fmt.Fprintf(&b, "%s %s, %.1f%% %s\n", name, price(p), math.Abs(p/tr.Entry-1)*100, where)
	}
	fmt.Fprintf(&b, "Paper only. Took it? go run . paper took L%d", tr.ID)
	return b.String()
}

// Guides are the longer-term lines for a symbol such as "ETH/USD".
func (t *LineTracker) Guides(symbol string) []strategy.Guide {
	coin, _, _ := strings.Cut(symbol, "/")
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.guides[coin]
}

// Lines are what the dashboard shows.
func (t *LineTracker) Lines() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.status != "" {
		return []string{"Line shorts: " + t.status}
	}
	n, open, sum := 0, 0, 0.0
	for _, x := range t.trades {
		switch {
		case x.Unknown:
		case x.Closed == 0:
			open++
		default:
			n, sum = n+1, sum+x.R
		}
	}
	return []string{fmt.Sprintf("Line shorts (paper): %d open, %d closed, %+.1fR · go run . paper", open, n, sum)}
}

// MarkLineTaken records that a paper short was taken for real.
func MarkLineTaken(path string, id int) error {
	trades, err := LoadLines(path)
	if err != nil {
		return err
	}
	for i := range trades {
		if trades[i].ID == id {
			// Kept in its own file, which the running app does not rewrite.
			f, err := os.OpenFile(takenPath(path), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = fmt.Fprintln(f, id)
			return err
		}
	}
	return fmt.Errorf("there is no paper short #L%d", id)
}

// ReportLines prints the paper shorts and their results.
func ReportLines(w io.Writer, path string) error {
	trades, err := LoadLines(path)
	if err != nil {
		return err
	}
	if len(trades) == 0 {
		fmt.Fprintln(w, "No paper shorts yet.")
		return nil
	}
	taken := readTaken(path)
	n, sum, nt, st := 0, 0.0, 0, 0.0
	for _, x := range trades {
		state := "open"
		switch {
		case x.Unknown:
			state = "unknown (app was off)"
		case x.Closed != 0:
			state = fmt.Sprintf("%+.2fR", x.R)
			n, sum = n+1, sum+x.R
			if taken[x.ID] {
				nt, st = nt+1, st+x.R
			}
		}
		if taken[x.ID] {
			state += "  (taken)"
		}
		fmt.Fprintf(w, "#L%-3d %s %-4s short %s  %s\n", x.ID, time.Unix(x.Time, 0).Format("01-02 15:04"), x.Coin, price(x.Entry), state)
	}
	fmt.Fprintf(w, "Line shorts closed: %d, total %+.1fR · the ones you took: %d, %+.1fR\n", n, sum, nt, st)
	return nil
}
