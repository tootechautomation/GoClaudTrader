// Package soxl paper trades one daily strategy on SOXL, separately from the crypto monitor.
// It reports orders; it can't place them.
package soxl

import (
	"math"
	"time"

	"trendtraderv2025/m/v2/config"
)

// Day is one regular session's close, adjusted for splits.
type Day struct {
	Date  string // YYYY-MM-DD, New York
	Close float64
}

const volDays = 20

// Plan is the strategy's read of the market.
type Plan struct {
	Price, Average float64
	Volatility     float64 // yearly
	Target         float64 // share of the account to hold, 0 to 1
}

// MakePlan works out how much to hold. The last day is the current one. Above the long average
// it holds enough for the target volatility, never more than the account; below, nothing. It
// returns false with too little history.
func MakePlan(days []Day, c config.SOXLConfig) (Plan, bool) {
	n := len(days)
	if n < c.AverageDays || n <= volDays {
		return Plan{}, false
	}
	p := Plan{Price: days[n-1].Close}
	for _, d := range days[n-c.AverageDays:] {
		p.Average += d.Close / float64(c.AverageDays)
	}
	sum := 0.0
	for i := n - volDays; i < n; i++ {
		r := math.Log(days[i].Close / days[i-1].Close)
		sum += r * r
	}
	p.Volatility = math.Sqrt(sum / volDays * 252)
	if p.Price > p.Average && p.Volatility > 0 {
		p.Target = math.Min(1, c.TargetVolPct/100/p.Volatility)
	}
	return p, true
}

// Entry is one line of the paper record: a daily decision, or a share split.
type Entry struct {
	Time   time.Time `json:"time"`
	Date   string    `json:"date"`
	Action string    `json:"action"` // "buy", "sell", "none" or "split"
	Traded float64   `json:"traded"` // shares bought or sold
	Price  float64   `json:"price"`
	Cost   float64   `json:"cost"`
	Target float64   `json:"target"`
	Shares float64   `json:"shares"` // after the trade
	Cash   float64   `json:"cash"`
	Equity float64   `json:"equity"`
}

// Account is the paper account.
type Account struct {
	Shares, Cash float64
	Peak         float64
	Last         *Entry // newest decision
	First        *Entry
	LastOrder    *Entry
}

// NewAccount returns an account holding only cash.
func NewAccount(equity float64) *Account { return &Account{Cash: equity, Peak: equity} }

// Equity is the account's value at a price.
func (a *Account) Equity(price float64) float64 { return a.Cash + a.Shares*price }

// DrawdownPct is how far the value at price is below the best daily value.
func (a *Account) DrawdownPct(price float64) float64 {
	peak := math.Max(a.Peak, a.Equity(price))
	return (peak - a.Equity(price)) / peak * 100
}

// Apply updates the account from a recorded entry.
func (a *Account) Apply(e Entry) {
	a.Shares, a.Cash = e.Shares, e.Cash
	if e.Action == "split" {
		if a.Last != nil { // so the split is counted once
			last := *a.Last
			last.Price = e.Price
			a.Last = &last
		}
		return
	}
	a.Peak = math.Max(a.Peak, e.Equity)
	a.Last = &e
	if a.First == nil {
		a.First = &e
	}
	if e.Action != "none" {
		a.LastOrder = &e
	}
}

// Decide makes the day's decision at the plan's price. It leaves small differences alone,
// except that it always sells out fully when the target is zero.
func (a *Account) Decide(now time.Time, date string, p Plan, c config.SOXLConfig) Entry {
	equity := a.Equity(p.Price)
	e := Entry{Time: now, Date: date, Action: "none", Price: p.Price, Target: p.Target, Shares: a.Shares, Cash: a.Cash}
	held := a.Shares * p.Price / equity
	if math.Abs(p.Target-held) > c.BandPct/100 || (p.Target == 0 && a.Shares > 0) {
		rate := c.CostPct / 100
		want := math.Floor(p.Target * equity / (p.Price * (1 + rate))) // whole shares, leaving room for the cost
		if trade := want - a.Shares; trade != 0 {
			e.Action, e.Traded = "buy", math.Abs(trade)
			if trade < 0 {
				e.Action = "sell"
			}
			e.Cost = e.Traded * p.Price * rate
			e.Shares, e.Cash = want, a.Cash-trade*p.Price-e.Cost
		}
	}
	e.Equity = e.Cash + e.Shares*p.Price
	return e
}

// SplitSince reports a split between the last decision and now. Prices from the feed are
// restated after a split, so the last decision's price stops matching that day's close.
func (a *Account) SplitSince(days []Day) (ratio float64, ok bool) {
	if a.Last == nil || a.Shares == 0 {
		return 0, false
	}
	for _, d := range days {
		if d.Date == a.Last.Date && d.Close > 0 {
			// One day's drift into the close is small; a split is at least 1.5 to 1.
			r := a.Last.Price / d.Close
			return r, r > 1.4 || r < 1/1.4
		}
	}
	return 0, false
}
