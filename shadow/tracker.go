package shadow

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
	"sync"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"
)

// Trade is what has been recorded for one of the bot's trades.
type Trade struct {
	ID       int                `json:"id"`
	Symbol   string             `json:"symbol"`
	Side     string             `json:"side"`
	FilledAt time.Time          `json:"filledAt"`
	Closed   bool               `json:"closed"`
	Earlier  bool               `json:"fromHistory,omitempty"` // filled before tracking began
	Hold     float64            `json:"hold"`                  // dollars holding the whole trade; so far, if open
	Rules    map[string]Outcome `json:"rules"`
}

type record struct {
	Since  time.Time `json:"since"`
	Trades []Trade   `json:"trades"`
}

// Path is where the record is kept.
func Path(journalDir string) string { return filepath.Join(journalDir, "shadow.json") }

// Tracker follows the bot's trades.
type Tracker struct {
	path  string
	feed  market.Feed // 4h candles
	ideas func() []monitor.Idea
	fee   float64
	now   func() time.Time

	bars   map[string][]strategy.Bar
	levels map[string]levels

	mu      sync.Mutex
	rec     record
	problem string
}

// Open reads the record, starting one if there is none. fee is one side's cost in percent.
func Open(journalDir string, feed market.Feed, ideas func() []monitor.Idea, feePct float64) (*Tracker, error) {
	rec, err := load(Path(journalDir))
	t := &Tracker{path: Path(journalDir), feed: feed, ideas: ideas, fee: feePct / 100, now: time.Now,
		rec: rec, bars: map[string][]strategy.Bar{}, levels: map[string]levels{}}
	if t.rec.Since.IsZero() {
		t.rec.Since = t.now()
	}
	return t, err
}

func load(path string) (record, error) {
	var rec record
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return rec, nil
	}
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		return rec, fmt.Errorf("%s: %w", path, err)
	}
	return rec, nil
}

// Run updates the record until ctx ends.
func (t *Tracker) Run(ctx context.Context) {
	for {
		err := t.update(ctx)
		t.mu.Lock()
		t.problem = ""
		if err != nil && ctx.Err() == nil {
			t.problem = err.Error()
		}
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Minute):
		}
	}
}

// update works out every unfinished trade again from its candles. A finished trade is
// written once and then left alone.
func (t *Tracker) update(ctx context.Context) error {
	t.mu.Lock()
	rec := record{Since: t.rec.Since, Trades: slices.Clone(t.rec.Trades)}
	t.mu.Unlock()
	at := map[int]int{}
	for n, x := range rec.Trades {
		at[x.ID] = n
	}
	fetched := map[string]float64{} // newest price
	var failed error
	for _, i := range t.ideas() {
		if i.Test || !i.Trailing() || !i.WasFilled() || i.Size <= 0 || i.FilledAt.IsZero() {
			continue
		}
		n, known := at[i.ID]
		if known && rec.Trades[n].Closed {
			continue
		}
		price, ok := fetched[i.Symbol]
		if !ok {
			var err error
			if price, err = t.fetch(ctx, i.Symbol); err != nil {
				failed = fmt.Errorf("%s: %w", i.Symbol, err)
				continue
			}
			fetched[i.Symbol] = price
		}
		bars := t.bars[i.Symbol]
		if len(bars) == 0 || bars[0].Time.After(i.FilledAt) {
			continue // the candles no longer reach back to the fill
		}
		x := Trade{ID: i.ID, Symbol: i.Symbol, Side: i.Side, FilledAt: i.FilledAt,
			Closed: i.Status == monitor.StatusClosed, Earlier: i.FilledAt.Before(rec.Since), Rules: map[string]Outcome{}}
		// A closing candle that hasn't arrived yet would be missed for good.
		if x.Closed && bars[len(bars)-1].Time.Add(2*span).Before(i.ClosedAt) {
			continue
		}
		if x.Closed {
			x.Hold = i.Notional * i.ResultPct / 100
		} else {
			dir := 1.0
			if i.Side == "short" {
				dir = -1
			}
			x.Hold = i.Size * (price - i.Entry) * dir
		}
		if t.levels[i.Symbol] == nil {
			t.levels[i.Symbol] = levels{}
		}
		for _, r := range Rules {
			x.Rules[r.Key] = replay(r, i, bars, t.levels[i.Symbol], price, t.fee)
		}
		if known {
			rec.Trades[n] = x
		} else {
			rec.Trades = append(rec.Trades, x)
		}
	}
	sort.Slice(rec.Trades, func(a, b int) bool { return rec.Trades[a].ID < rec.Trades[b].ID })
	t.mu.Lock()
	t.rec = rec
	t.mu.Unlock()
	return errors.Join(failed, save(t.path, rec))
}

// fetch adds the newly finished candles for symbol and returns the newest price.
func (t *Tracker) fetch(ctx context.Context, symbol string) (float64, error) {
	ctx, done := context.WithTimeout(ctx, time.Minute)
	defer done()
	snap, err := t.feed.Fetch(ctx, symbol)
	if err != nil {
		return 0, err
	}
	have := t.bars[symbol]
	for _, b := range snap.Closed {
		if n := len(have); n == 0 || b.Time.After(have[n-1].Time) {
			have = append(have, b)
		}
	}
	// Enough for the channel, and for a trade held for months.
	t.bars[symbol] = have[max(len(have)-3000, 0):]
	switch {
	case snap.Last > 0:
		return snap.Last, nil
	case snap.Forming != nil:
		return snap.Forming.Close, nil
	case len(have) > 0:
		return have[len(have)-1].Close, nil
	}
	return 0, errors.New("no candles")
}

func save(path string, rec record) error {
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", b, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// Lines is the summary shown in the app.
func (t *Tracker) Lines() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := summary(t.rec)
	if t.problem != "" {
		out = append(out, "⚠ "+t.problem)
	}
	return out
}

func summary(rec record) []string {
	if len(rec.Trades) == 0 {
		return []string{"Record only, nothing is traded. No filled trades yet."}
	}
	out := []string{fmt.Sprintf("Record only, nothing is traded. Since %s; difference from holding:", rec.Since.Format("Jan 2"))}
	for _, group := range []struct {
		name    string
		earlier bool
	}{{"trades filled since then", false}, {"older trades, worked out from history", true}} {
		var closed, open int
		var hold, holdOpen float64
		for _, x := range rec.Trades {
			switch {
			case x.Earlier != group.earlier:
			case x.Closed:
				closed, hold = closed+1, hold+x.Hold
			default:
				open, holdOpen = open+1, holdOpen+x.Hold
			}
		}
		if closed+open == 0 {
			continue
		}
		out = append(out, fmt.Sprintf("%s: %d closed (holding %+.0f$), %d open (holding %+.0f$)", group.name, closed, hold, open, holdOpen))
		for _, r := range Rules {
			var done, running float64
			sales := 0
			for _, x := range rec.Trades {
				if x.Earlier != group.earlier {
					continue
				}
				o := x.Rules[r.Key]
				for _, f := range o.Fills {
					if !f.Buy {
						sales++
					}
				}
				if x.Closed {
					done += o.Diff
				} else {
					running += o.Diff
				}
			}
			out = append(out, fmt.Sprintf("  %s: closed %+.0f$ · open %+.0f$ · %d sales", r.Name, done, running, sales))
		}
	}
	return out
}

// Report prints the record trade by trade.
func Report(out io.Writer, path string) error {
	rec, err := load(path)
	if err != nil {
		return err
	}
	for _, line := range summary(rec) {
		fmt.Fprintln(out, line)
	}
	for _, x := range rec.Trades {
		state := "open"
		if x.Closed {
			state = "closed"
		}
		fmt.Fprintf(out, "\n#%d %s %s, %s, holding %+.2f$\n", x.ID, x.Symbol, x.Side, state, x.Hold)
		for _, r := range Rules {
			o := x.Rules[r.Key]
			fmt.Fprintf(out, "  %-8s %+9.2f$", r.Key, o.Diff)
			for _, f := range o.Fills {
				what := "sold"
				if f.Buy != (x.Side == "short") {
					what = "bought"
				}
				fmt.Fprintf(out, "  %s %.6g (%s)", what, f.Price, f.At.UTC().Format("Jan 2 15:04"))
			}
			fmt.Fprintln(out)
		}
	}
	return nil
}
