// Package planner follows the long-term holdings rule on a paper account and says what to
// buy or sell once a day. It cannot place orders.
package planner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/strategy"
)

const (
	checkEvery = time.Hour
	retryAfter = 5 * time.Minute
)

// Closes returns a symbol's finished daily closes, oldest first, and the day the newest
// one covers (UTC).
type Closes func(ctx context.Context, symbol string) ([]float64, time.Time, error)

// State is the paper account, saved after every day's decision.
type State struct {
	LastDay string             `json:"lastDay"` // newest daily candle already acted on
	Cash    float64            `json:"cash"`
	Units   map[string]float64 `json:"units"`
	Price   map[string]float64 `json:"price"` // closes on LastDay
	Peak    float64            `json:"peak"`
}

// Equity is what the account was worth at the last closes.
func (s State) Equity() float64 {
	v := s.Cash
	for sym, u := range s.Units {
		v += u * s.Price[sym]
	}
	return v
}

// Order is one suggested trade.
type Order struct {
	Symbol string
	Buy    bool
	Amount float64 // dollars on the paper account
	Price  float64
	Target float64 // share of the account to hold afterwards
}

// Tracker runs the rule once per finished day.
type Tracker struct {
	cfg     config.PlanConfig
	symbols []string
	path    string
	closes  Closes
	now     func() time.Time
	Notify  func(text string) // may be nil

	mu     sync.Mutex
	status string
}

// New returns a tracker that keeps its record in journalDir.
func New(cfg config.PlanConfig, symbols []string, journalDir string, closes Closes) *Tracker {
	return &Tracker{cfg: cfg.WithDefaults(), symbols: symbols, path: filepath.Join(journalDir, "plan_paper.json"),
		closes: closes, now: time.Now, status: "waiting for the first check"}
}

// Load reads the paper account; a missing file is a new account.
func (t *Tracker) Load() (State, error) {
	s := State{Cash: t.cfg.Equity, Peak: t.cfg.Equity, Units: map[string]float64{}, Price: map[string]float64{}}
	raw, err := os.ReadFile(t.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("%s is unreadable: %w", t.path, err)
	}
	if s.Units == nil {
		s.Units = map[string]float64{}
	}
	if s.Price == nil {
		s.Price = map[string]float64{}
	}
	return s, nil
}

// save replaces the file in one step, so a crash can't leave half a record.
func (t *Tracker) save(s State) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(t.path), 0o755); err != nil {
		return err
	}
	tmp := t.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, t.path)
}

// Check acts on the newest finished day, once. It returns the message sent, or "" if that
// day was already handled. Nothing is traded unless every symbol has that day's close.
func (t *Tracker) Check(ctx context.Context) (string, error) {
	// The record is read each time, so a second copy of the app doesn't repeat a day.
	s, err := t.Load()
	if err != nil {
		return "", err
	}
	yesterday := t.now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	if s.LastDay >= yesterday {
		return "", nil
	}
	price, weight := map[string]float64{}, map[string]float64{}
	for _, sym := range t.symbols {
		closes, day, err := t.closes(ctx, sym)
		if err != nil {
			return "", fmt.Errorf("%s: %w", sym, err)
		}
		if got := day.UTC().Format("2006-01-02"); got != yesterday {
			return "", fmt.Errorf("%s: newest daily candle is %s, waiting for %s", sym, got, yesterday)
		}
		h, ok := strategy.HoldWeight(closes, len(t.symbols))
		if !ok {
			return "", fmt.Errorf("%s: needs %d days of history, has %d", sym, strategy.HoldDays, len(closes))
		}
		price[sym], weight[sym] = closes[len(closes)-1], h.Weight
	}
	for sym, u := range s.Units {
		if _, ok := price[sym]; u > 0 && !ok {
			return "", fmt.Errorf("%s is held on paper but is no longer in monitor.symbols; add it back until it is sold", sym)
		}
	}
	s.Price = price
	orders, stopped := Rebalance(&s, weight, t.cfg)
	s.LastDay = yesterday
	if err := t.save(s); err != nil {
		return "", fmt.Errorf("can't save the record: %w", err)
	}
	text := message(s, orders, stopped, t.cfg)
	if t.Notify != nil && (len(orders) > 0 || stopped || t.cfg.DailySummary) {
		t.Notify(text)
	}
	return text, nil
}

// Rebalance trades the paper account toward the target weights, sells first. It never
// borrows. At the loss limit it keeps selling but stops buying, and reports that.
func Rebalance(s *State, weight map[string]float64, cfg config.PlanConfig) (orders []Order, stopped bool) {
	equity := s.Equity()
	s.Peak = math.Max(s.Peak, equity)
	stopped = equity <= s.Peak*(1-cfg.MaxDrawdownPct/100)
	fee := cfg.FeePct / 100
	symbols := make([]string, 0, len(weight))
	for sym := range weight {
		symbols = append(symbols, sym)
	}
	sort.Strings(symbols)
	for _, buying := range []bool{false, true} {
		for _, sym := range symbols {
			p := s.Price[sym]
			if p <= 0 || equity <= 0 {
				continue
			}
			held := s.Units[sym] * p
			diff := weight[sym]*equity - held
			exit := weight[sym] == 0 && held > 0
			if (diff > 0) != buying || diff == 0 || (!exit && math.Abs(diff)/equity <= cfg.BandPct/100) {
				continue
			}
			amount := math.Abs(diff)
			if buying {
				if stopped {
					continue
				}
				amount = math.Min(amount, s.Cash/(1+fee))
				if amount < 1 {
					continue
				}
				s.Units[sym] += amount / p
				s.Cash -= amount * (1 + fee)
			} else {
				s.Cash += amount * (1 - fee)
				s.Units[sym] -= amount / p
				if exit {
					delete(s.Units, sym)
				}
			}
			orders = append(orders, Order{Symbol: sym, Buy: buying, Amount: amount, Price: p, Target: weight[sym]})
		}
	}
	return orders, stopped
}

func message(s State, orders []Order, stopped bool, cfg config.PlanConfig) string {
	// The first line is what a phone notification shows, so it carries the orders.
	var short, long []string
	for _, o := range orders {
		side := "SELL"
		if o.Buy {
			side = "BUY"
		}
		short = append(short, fmt.Sprintf("%s %s $%.0f", side, strings.TrimSuffix(o.Symbol, "/USD"), o.Amount))
		long = append(long, fmt.Sprintf("%s %s $%.0f near %.6g (hold %.1f%% of the account)", side, o.Symbol, o.Amount, o.Price, o.Target*100))
	}
	var b strings.Builder
	switch {
	case stopped:
		b.WriteString("🛑 LOSS LIMIT · ")
	case len(orders) > 0:
		b.WriteString("🔔 ")
	}
	if len(orders) == 0 {
		b.WriteString("PLAN: no trades today\n")
	} else {
		fmt.Fprintf(&b, "PLAN: %s\n\n%s\n", strings.Join(short, ", "), strings.Join(long, "\n"))
	}
	fmt.Fprintf(&b, "Spot plan (paper), daily close %s UTC\n", s.LastDay)
	invested := 0.0
	if e := s.Equity(); e > 0 {
		invested = (e - s.Cash) / e * 100
	}
	fmt.Fprintf(&b, "Paper account $%.0f: %.0f%% in coins, %.0f%% cash", s.Equity(), invested, 100-invested)
	if stopped {
		fmt.Fprintf(&b, "\nLOSS LIMIT: %.0f%% or more below the peak. No more buys. Stop and review.", cfg.MaxDrawdownPct)
	}
	return b.String()
}

// Run checks until ctx is cancelled.
func (t *Tracker) Run(ctx context.Context) {
	for {
		text, err := t.Check(ctx)
		wait := checkEvery
		t.mu.Lock()
		switch {
		case err != nil:
			t.status, wait = "waiting: "+err.Error(), retryAfter
		case text != "":
			t.status = strings.ReplaceAll(text, "\n", " · ")
		}
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// Lines describes the plan for the dashboard.
func (t *Tracker) Lines() []string {
	s, err := t.Load()
	t.mu.Lock()
	defer t.mu.Unlock()
	if err != nil {
		return []string{" ! plan: " + err.Error()}
	}
	line := fmt.Sprintf(" PLAN paper $%.0f · cash $%.0f · last close acted on %s", s.Equity(), s.Cash, s.LastDay)
	if strings.HasPrefix(t.status, "waiting") {
		line += " · " + t.status
	}
	return []string{line}
}
