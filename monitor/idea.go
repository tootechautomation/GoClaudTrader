// Package monitor watches market data, applies the strategy, and records trade
// ideas with their outcomes. It only reports: it has no way to place an order.
package monitor

import (
	"math"
	"time"
	"trendtraderv2025/m/v2/judge"

	"trendtraderv2025/m/v2/config"
)

// Status of a trade idea.
const (
	StatusPending = "pending" // limit order posted, not filled yet
	StatusOpen    = "open"    // filled and running
	StatusClosed  = "closed"
	StatusMissed  = "missed" // limit order never filled: expired or cancelled; not a trade
	StatusVoid    = "void"   // outcome unknowable; left out of statistics
)

// How a trade idea ended.
const (
	ExitTarget   = "target"
	ExitStop     = "stop"
	ExitReversal = "reversal"
	ExitVoid     = "void"
	ExitMissed   = "missed"
)

// Strategy names.
const (
	StrategyTrend = "trend"
	StrategySwing = "swing"
	StrategyTrail = "trail"
	StrategyLine  = "line" // the trendline breakout, managed like Trail
	// StrategyPullback waits with a limit at a moving average, moved at every candle.
	StrategyPullback = "pullback"
)

// Idea is one potential trade: what to do, where to get out, and how it turned out.
// All results are hypothetical; nothing here was executed.
type Idea struct {
	ID         int       `json:"id"`
	Symbol     string    `json:"symbol"`
	Side       string    `json:"side"` // "long" or "short"
	Source     string    `json:"source"`
	Strategy   string    `json:"strategy,omitempty"`  // a Strategy constant; old journals also hold trend and swing
	Timeframe  string    `json:"timeframe,omitempty"` // candle size label, e.g. "4h"
	Test       bool      `json:"test"`                // made from simulated prices
	Status     string    `json:"status"`
	OpenedAt   time.Time `json:"openedAt"`
	SignalBar  time.Time `json:"signalBar"` // open time of the candle that produced the signal
	Entry      float64   `json:"entry"`
	Stop       float64   `json:"stop"`
	Target     float64   `json:"target"`
	RiskReward float64   `json:"riskReward"`
	Confidence float64   `json:"confidence"`
	Reason     string    `json:"reason"`

	// Limit-order details. Entry is the limit until filled, then the actual fill price.
	Limit     float64   `json:"limit,omitempty"`
	ValidBars int       `json:"validBars,omitempty"` // candles the order stays open
	ExpiresAt time.Time `json:"expiresAt,omitzero"`
	FilledAt  time.Time `json:"filledAt,omitzero"`
	FillBar   time.Time `json:"fillBar,omitzero"` // open time of the candle it filled in

	// A pullback order moved partway through a candle: what that candle had already traded,
	// which can't fill or stop the order at its new level.
	MovedBar  time.Time `json:"movedBar,omitzero"` // open time of that candle
	MovedHigh float64   `json:"movedHigh,omitempty"`
	MovedLow  float64   `json:"movedLow,omitempty"`

	// Trailing stop details. Target is 0: the stop ends the trade. Stop moves, so R
	// is measured from InitialStop.
	InitialStop float64   `json:"initialStop,omitempty"`
	Peak        float64   `json:"peak,omitempty"`    // highest close since the fill
	TrailBar    time.Time `json:"trailBar,omitzero"` // last candle applied to the stop
	StopMovedAt time.Time `json:"stopMovedAt,omitzero"`

	// Judgement is what the market looked like when the order was last sized.
	Judgement *judge.Verdict `json:"judgement,omitempty"`

	ClosedAt   time.Time `json:"closedAt,omitzero"`
	Exit       float64   `json:"exit,omitempty"`
	ExitKind   string    `json:"exitKind,omitempty"`
	ExitReason string    `json:"exitReason,omitempty"`
	ResultR    float64   `json:"resultR,omitempty"`   // result in multiples of the risk, after CostPct
	ResultPct  float64   `json:"resultPct,omitempty"` // result as a percent of entry, after CostPct
	CostPct    float64   `json:"costPct,omitempty"`   // fees and slippage taken off, as a percent of entry

	// Suggested position, from the account settings.
	Size     float64 `json:"size,omitempty"`     // in coins
	Notional float64 `json:"notional,omitempty"` // in dollars
	RiskPct  float64 `json:"riskPct,omitempty"`  // share of the account at risk
	Market   string  `json:"market,omitempty"`   // "calm", "normal" or "wild" when it opened
}

// RoundTripPct is the cost of the finished trade as a percent of its entry. Limit entries and
// targets pay the maker rate; market entries, stops and reversals pay taker plus slippage.
func (i Idea) RoundTripPct(f config.FeeConfig) float64 {
	taker := f.TakerPct + f.SlippagePct
	cost := f.MakerPct
	if i.Limit == 0 {
		cost = taker
	}
	if i.ExitKind == ExitTarget {
		return cost + f.MakerPct
	}
	return cost + taker
}

// setSize works out a position that loses riskPct of equity at the stop, within the
// leverage limit.
func (i *Idea) setSize(a config.AccountConfig) {
	if a.Equity <= 0 || i.RiskAmount() <= 0 || i.Entry <= 0 {
		return
	}
	largest := a.Equity * a.MaxLeverage
	if a.CapPerSlot && a.MaxOpenTrades > 0 {
		largest /= float64(a.MaxOpenTrades) // so a full set of trades never adds up to more than the limit
	}
	i.Size = math.Min(a.Equity*a.RiskPct/100/i.RiskAmount(), largest/i.Entry)
	i.Notional = i.Size * i.Entry
	i.RiskPct = a.RiskPct
}

// StrategyName returns the strategy, treating ideas saved before there was a choice as trend.
func (i Idea) StrategyName() string {
	if i.Strategy == "" {
		return StrategyTrend
	}
	return i.Strategy
}

// StrategyLabel returns a strategy's display name.
func StrategyLabel(strategy string) string {
	switch strategy {
	case StrategySwing:
		return "Swing"
	case StrategyTrail:
		return "Trail"
	case StrategyLine:
		return "Line"
	case StrategyPullback:
		return "Pullback"
	}
	return "Trend"
}

// Trailing reports whether the idea ends by trailing stop rather than a fixed target.
func (i Idea) Trailing() bool { return i.InitialStop != 0 }

// Setup labels the strategy and timeframe for display, e.g. "Swing 4h".
func (i Idea) Setup() string {
	name := StrategyLabel(i.StrategyName())
	if i.Timeframe == "" {
		return name
	}
	return name + " " + i.Timeframe
}

func (i Idea) direction() float64 {
	if i.Side == "short" {
		return -1
	}
	return 1
}

// RiskAmount is the price distance from entry to the original stop.
func (i Idea) RiskAmount() float64 {
	if i.Trailing() {
		return math.Abs(i.Entry - i.InitialStop)
	}
	return math.Abs(i.Entry - i.Stop)
}

// RAt returns the result, in R, of exiting at price.
func (i Idea) RAt(price float64) float64 {
	if i.RiskAmount() == 0 {
		return 0
	}
	return (price - i.Entry) * i.direction() / i.RiskAmount()
}

// PctAt returns the percent result of exiting at price.
func (i Idea) PctAt(price float64) float64 {
	if i.Entry == 0 {
		return 0
	}
	return (price - i.Entry) * i.direction() / i.Entry * 100
}

func (i *Idea) close(at time.Time, price float64, kind, reason string) {
	i.Status = StatusClosed
	i.ClosedAt = at
	i.Exit = price
	i.ExitKind = kind
	i.ExitReason = reason
	i.ResultR = i.RAt(price)
	i.ResultPct = i.PctAt(price)
}

func (i *Idea) miss(at time.Time, reason string) {
	i.Status = StatusMissed
	i.ClosedAt = at
	i.ExitKind = ExitMissed
	i.ExitReason = reason
}

// fill records the execution. R:R is worked out again because a gap can fill an
// order at a better price than its limit.
func (i *Idea) fill(at time.Time, bar time.Time, price float64) {
	i.Status = StatusOpen
	i.Entry = price
	i.FilledAt = at
	i.FillBar = bar
	if i.Trailing() {
		i.Peak = price
		return
	}
	if risk := i.RiskAmount(); risk > 0 {
		i.RiskReward = (i.Target - price) * i.direction() / risk
	}
}

// EntryBar returns the candle the position began in, for ideas with or without a limit order.
func (i Idea) EntryBar() time.Time {
	if !i.FillBar.IsZero() {
		return i.FillBar
	}
	return i.SignalBar
}

// WasFilled reports whether the idea became a real position.
func (i Idea) WasFilled() bool {
	return i.Status == StatusOpen || i.Status == StatusClosed
}

func (i *Idea) void(at time.Time, reason string) {
	i.Status = StatusVoid
	i.ClosedAt = at
	i.ExitKind = ExitVoid
	i.ExitReason = reason
}

// EventType says what happened to an idea.
type EventType string

// Event kinds.
const (
	EventOpen  EventType = "open"  // idea posted: a limit order, or a position without one
	EventFill  EventType = "fill"  // limit order filled
	EventStop  EventType = "stop"  // trailing stop moved: the user should move theirs
	EventClose EventType = "close" // position exited, order not filled, or idea voided
	EventMove  EventType = "move"  // a waiting limit order moved with its average; saved, not announced
)

// Event is a change to a trade idea.
type Event struct {
	Type EventType `json:"event"`
	Idea Idea      `json:"idea"`
}

// Stats summarises finished ideas. Voided ideas are not counted.
type Stats struct {
	Trades, Wins, Losses int
	TotalR               float64
	AvgWinR, AvgLossR    float64
	BestR, WorstR        float64
}

// WinRate returns the percentage of winning ideas.
func (s Stats) WinRate() float64 {
	if s.Trades == 0 {
		return 0
	}
	return float64(s.Wins) / float64(s.Trades) * 100
}

// AvgR returns the average result per idea in R.
func (s Stats) AvgR() float64 {
	if s.Trades == 0 {
		return 0
	}
	return s.TotalR / float64(s.Trades)
}

// OfStrategy returns the ideas belonging to one strategy.
func OfStrategy(ideas []Idea, name string) []Idea {
	var out []Idea
	for _, i := range ideas {
		if i.StrategyName() == name {
			out = append(out, i)
		}
	}
	return out
}

// ComputeStats totals the closed ideas in the list.
func ComputeStats(ideas []Idea) Stats {
	var s Stats
	var winSum, lossSum float64
	for _, i := range ideas {
		if i.Status != StatusClosed {
			continue
		}
		if s.Trades == 0 || i.ResultR > s.BestR {
			s.BestR = i.ResultR
		}
		if s.Trades == 0 || i.ResultR < s.WorstR {
			s.WorstR = i.ResultR
		}
		s.Trades++
		s.TotalR += i.ResultR
		if i.ResultR > 0 {
			s.Wins++
			winSum += i.ResultR
		} else {
			s.Losses++
			lossSum += i.ResultR
		}
	}
	if s.Wins > 0 {
		s.AvgWinR = winSum / float64(s.Wins)
	}
	if s.Losses > 0 {
		s.AvgLossR = lossSum / float64(s.Losses)
	}
	return s
}
