package monitor

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"trendtraderv2025/m/v2/config"
)

// Sweep is profit the user has moved out of the trading account.
type Sweep struct {
	Time   time.Time `json:"time"`
	Amount float64   `json:"amount"`
	Note   string    `json:"note,omitempty"`
}

// SweepPath is where a source's sweeps are recorded.
func SweepPath(dir, source string) string {
	return filepath.Join(dir, strings.ToLower(source)+"_sweeps.jsonl")
}

// ResumePath is where a source's restarts after a drawdown cut-off are recorded. Each is a
// Sweep with no amount.
func ResumePath(dir, source string) string {
	return filepath.Join(dir, strings.ToLower(source)+"_resumes.jsonl")
}

// LoadSweeps reads the recorded sweeps; none is not an error.
func LoadSweeps(path string) ([]Sweep, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Sweep
	sc := bufio.NewScanner(f)
	for line := 1; sc.Scan(); line++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var s Sweep
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			return nil, fmt.Errorf("%s line %d is unreadable: %w", path, line, err)
		}
		out = append(out, s)
	}
	return out, sc.Err()
}

// AddSweep records a transfer the user has made.
func AddSweep(path string, s Sweep) error {
	line, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	return errors.Join(err, f.Close())
}

// Profit is the result in dollars of a finished idea at its suggested size.
func (i Idea) Profit() float64 {
	if i.Status != StatusClosed {
		return 0
	}
	return i.Notional * i.ResultPct / 100
}

// Capital is the state of the trading account.
type Capital struct {
	Start       float64 // the set amount of trading capital
	Profit      float64 // from finished trades
	Swept       float64 // already moved out
	Balance     float64
	DrawdownPct float64 // how far finished trades have taken the balance below its best
	Stopped     bool    // the drawdown limit was reached, and trading hasn't been resumed since

	Compound bool // size trades from the whole balance, profit included

	recordsBad bool
}

// ComputeCapital works out the account from finished trades, sweeps and resumes. Once the
// drawdown limit is reached the account stays stopped, even if open trades then recover, until
// a resume is recorded. Resuming measures drawdown afresh from that point.
func ComputeCapital(a config.AccountConfig, ideas []Idea, sweeps, resumes []Sweep) Capital {
	c := Capital{Start: a.Equity}
	type event struct {
		at     time.Time
		amount float64
		kind   int
	}
	const trade, sweep, resume = 0, 1, 2
	var events []event
	for _, i := range ideas {
		if i.Profit() != 0 {
			events = append(events, event{i.ClosedAt, i.Profit(), trade})
		}
	}
	for _, s := range sweeps {
		events = append(events, event{s.Time, s.Amount, sweep})
	}
	for _, r := range resumes {
		events = append(events, event{r.Time, 0, resume})
	}
	sort.SliceStable(events, func(x, y int) bool { return events[x].at.Before(events[y].at) })

	c.Balance = c.Start
	peak := c.Balance
	for _, e := range events {
		switch e.kind {
		case trade:
			c.Profit += e.amount
			c.Balance += e.amount
			peak = math.Max(peak, c.Balance)
		case sweep: // moving profit out is not a loss
			c.Swept += e.amount
			c.Balance -= e.amount
			peak -= e.amount
		case resume:
			peak, c.Stopped = c.Balance, false
		}
		c.DrawdownPct = 0
		if peak > 0 {
			c.DrawdownPct = math.Max(0, (peak-c.Balance)/peak*100)
		}
		if a.MaxDrawdownPct > 0 && c.DrawdownPct >= a.MaxDrawdownPct {
			c.Stopped = true
		}
	}
	return c
}

// Excess is the balance above the set capital.
func (c Capital) Excess() float64 { return math.Max(0, c.Balance-c.Start) }

// Sizing is the equity new trades are sized from. After losses, trades shrink with the
// balance. Profit is included only when compounding; otherwise it's waiting to be swept.
func (c Capital) Sizing() float64 {
	if c.Compound {
		return math.Max(0, c.Balance)
	}
	return math.Max(0, math.Min(c.Start, c.Balance))
}
