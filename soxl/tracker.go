package soxl

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/config"
)

const (
	decideBefore = 5 * time.Minute  // leaves time to place the order before the close
	decideAfter  = 30 * time.Minute // still accepted this long after, at the closing price
	freshWithin  = 20 * time.Minute // the price must be from this close to the session's end
	quietPoll    = 15 * time.Minute
	activePoll   = time.Minute
)

// Tracker runs the strategy on paper, once a day, just before the close.
type Tracker struct {
	cfg      config.SOXLConfig
	refBase  string
	path     string
	client   *http.Client
	now      func() time.Time
	OnChange func(line string) // told of each new order; may be nil

	mu    sync.Mutex
	acct  *Account
	quote Quote
	plan  Plan
	ready bool
	ref   float64
	err   string
}

// Open loads the paper record.
func Open(cfg config.SOXLConfig, journalDir, weexBase string) (*Tracker, error) {
	t := &Tracker{cfg: cfg, refBase: weexBase, path: filepath.Join(journalDir, "soxl_paper.jsonl"),
		client: &http.Client{Timeout: 15 * time.Second}, now: time.Now, acct: NewAccount(cfg.Equity)}
	f, err := os.Open(t.path)
	if errors.Is(err, fs.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for line := 1; sc.Scan(); line++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var e Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("%s line %d is unreadable: %w", t.path, line, err)
		}
		t.acct.Apply(e)
	}
	return t, sc.Err()
}

func (t *Tracker) record(e Entry) error {
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(t.path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(t.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	t.acct.Apply(e) // only once it's saved, so the two can't disagree
	return nil
}

// Run checks prices until ctx is cancelled.
func (t *Tracker) Run(ctx context.Context) {
	for {
		wait := t.Check(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// Refresh updates prices for display, without deciding or recording anything.
func (t *Tracker) Refresh(ctx context.Context) { t.check(ctx, false) }

// Check refreshes prices, makes the day's decision if it's due, and returns how long to wait.
func (t *Tracker) Check(ctx context.Context) time.Duration { return t.check(ctx, true) }

func (t *Tracker) check(ctx context.Context, act bool) time.Duration {
	q, err := FetchQuote(ctx, t.client, t.cfg.BaseURL, time.Now().AddDate(-2, 0, 0))
	now := t.now()
	open := err == nil && !now.Before(q.SessionOpen) && now.Before(q.SessionEnd)
	ref := 0.0
	if err == nil && !open {
		ref, _ = FetchReference(ctx, t.client, t.refBase) // only for display, so a failure is fine
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if err != nil {
		t.err = err.Error()
		return activePoll
	}
	t.err, t.quote, t.ref = "", q, ref
	if ratio, ok := t.acct.SplitSince(q.Days); ok && act {
		last := *t.acct.Last
		e := Entry{Time: now, Date: last.Date, Action: "split", Price: last.Price / ratio, Shares: t.acct.Shares * ratio, Cash: t.acct.Cash}
		e.Equity = e.Cash + e.Shares*e.Price
		if err := t.record(e); err != nil {
			t.err = "can't save the record: " + err.Error()
			return activePoll
		}
	}
	t.plan, t.ready = MakePlan(q.Days, t.cfg)
	if !t.ready {
		t.err = fmt.Sprintf("needs %d days of prices, has %d", t.cfg.AverageDays, len(q.Days))
		return quietPoll
	}

	if !act {
		return 0
	}
	due := q.SessionEnd.Add(-decideBefore)
	date := NYDate(q.SessionEnd)
	switch {
	case t.acct.Last != nil && t.acct.Last.Date >= date:
		return quietPoll
	case now.Before(due):
		return min(quietPoll, max(due.Sub(now), time.Second))
	case now.After(q.SessionEnd.Add(decideAfter)):
		return quietPoll // missed today; the next decision catches up
	case q.Days[len(q.Days)-1].Date != date || q.PriceAt.Before(q.SessionEnd.Add(-freshWithin)):
		return activePoll // no price for today yet, or too old to act on
	}
	e := t.acct.Decide(now, date, t.plan, t.cfg)
	if err := t.record(e); err != nil {
		t.err = "can't save the record: " + err.Error()
		return activePoll
	}
	if e.Action != "none" && t.OnChange != nil {
		t.OnChange(orderText(e))
	}
	return quietPoll
}

func orderText(e Entry) string {
	mark := "🔴"
	if strings.EqualFold(e.Action, "buy") {
		mark = "🟢"
	}
	return fmt.Sprintf("%s %s SOXL %.0f @ %.2f\n🎯 Hold %.0f%% of account\n📖 Paper order", mark, strings.ToUpper(e.Action), e.Traded, e.Price, e.Target*100)
}

// Brief is the price and holding in a few words.
func (t *Tracker) Brief() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.quote.Price == 0 {
		return ""
	}
	return fmt.Sprintf("SOXL %.2f, %.0f sh", t.quote.Price, t.acct.Shares)
}

// Lines describes the strategy for the dashboard.
func (t *Tracker) Lines() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.quote.Price == 0 {
		if t.err != "" {
			return []string{" SOXL " + t.err + ", retrying"}
		}
		return []string{" SOXL loading prices"}
	}
	price := t.quote.Price
	side := "below"
	if price > t.plan.Average {
		side = "above"
	}
	line := fmt.Sprintf(" SOXL %.2f, %s its %d-day average %.2f · paper $%.0f · holding %.0f shares (%.0f%%) · target %.0f%% · drawdown %.1f%%",
		price, side, t.cfg.AverageDays, t.plan.Average, t.acct.Equity(price), t.acct.Shares, t.acct.Shares*price/t.acct.Equity(price)*100, t.plan.Target*100, t.acct.DrawdownPct(price))
	if t.ref > 0 {
		line += fmt.Sprintf(" · after hours %.2f (%+.1f%%, WEEX)", t.ref, (t.ref/price-1)*100)
	}
	lines := []string{line}
	if o := t.acct.LastOrder; o != nil && t.now().Sub(o.Time) < 24*time.Hour {
		lines = append(lines, " "+orderText(*o))
	}
	if t.err != "" {
		lines = append(lines, " ! SOXL: "+t.err)
	}
	return lines
}

// PrintStatus shows the account and compares it with holding SOXL over the same time.
func (t *Tracker) PrintStatus() {
	for _, l := range t.Lines() {
		fmt.Println(l)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.quote.Price == 0 {
		return
	}
	fmt.Printf("\n20-day volatility %.0f%% a year. The app decides 5 minutes before each close, so it has to be running then.\n", t.plan.Volatility*100)
	first := t.acct.First
	if first == nil {
		fmt.Println("No decisions recorded yet.")
		return
	}
	fmt.Printf("Since %s: strategy %+.1f%%", first.Date, (t.acct.Equity(t.quote.Price)/t.cfg.Equity-1)*100)
	for _, d := range t.quote.Days {
		if d.Date == first.Date {
			fmt.Printf(", holding SOXL %+.1f%%", (t.quote.Price/d.Close-1)*100)
		}
	}
	fmt.Println()
}

// Backtest replays the same decisions over all available history.
func Backtest(ctx context.Context, cfg config.SOXLConfig) error {
	q, err := FetchQuote(ctx, &http.Client{Timeout: 30 * time.Second}, cfg.BaseURL, time.Date(2010, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		return err
	}
	fmt.Printf("SOXL daily trend, %d-day average, %.0f%% volatility target, %.2f%% cost per trade\n", cfg.AverageDays, cfg.TargetVolPct, cfg.CostPct)
	fmt.Printf("%-12s %10s %10s %8s %10s %10s\n", "PERIOD", "STRATEGY", "DRAWDOWN", "ORDERS", "HOLDING", "DRAWDOWN")
	for _, p := range [][2]string{{"2010", "2015"}, {"2016", "2020"}, {"2021", "2023"}, {"2024", "2025"}, {"2026", "2026"}, {"2016", "9999"}} {
		r := Replay(q.Days, cfg, p[0], p[1])
		label := p[0] + "-" + p[1]
		if p[1] == "9999" {
			label = p[0] + " on"
		}
		if r.Days > 0 {
			fmt.Printf("%-12s %10s %9.0f%% %8d %10s %9.0f%%\n", label, fmt.Sprintf("x%.2f", r.Growth), r.Drawdown, r.Orders, fmt.Sprintf("x%.2f", r.Hold), r.HoldDrawdown)
		}
	}
	fmt.Println("Settings were chosen on this same history, so expect less. Dividends are left out.")
	return nil
}

// Result is a replay's outcome.
type Result struct {
	Days, Orders       int
	Growth, Drawdown   float64
	Hold, HoldDrawdown float64
}

// Replay runs the strategy over the days in the years from..to.
func Replay(days []Day, cfg config.SOXLConfig, from, to string) Result {
	const start = 1e6 // large, so whole shares don't distort small prices
	a := NewAccount(start)
	var r Result
	first, holdPeak := 0.0, 0.0
	for i, d := range days {
		if d.Date[:4] < from || d.Date[:4] > to {
			continue
		}
		p, ok := MakePlan(days[:i+1], cfg)
		if !ok {
			continue
		}
		e := a.Decide(time.Time{}, d.Date, p, cfg)
		if e.Action != "none" {
			r.Orders++
		}
		a.Apply(e)
		r.Drawdown = max(r.Drawdown, a.DrawdownPct(d.Close))
		if first == 0 {
			first = d.Close
		}
		holdPeak = max(holdPeak, d.Close)
		r.HoldDrawdown = max(r.HoldDrawdown, (1-d.Close/holdPeak)*100)
		r.Days++
		r.Growth, r.Hold = a.Equity(d.Close)/start, d.Close/first
	}
	return r
}
