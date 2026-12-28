package strategy

import (
	"fmt"
	"math"
	"time"
)

// TrailParams tunes the trailing-stop breakout strategy. See DefaultTrail.
type TrailParams struct {
	LookbackBars      int     // a breakout clears the highest high (or lowest low) of this many candles
	ATRPeriod         int     // volatility yardstick
	BreakoutBufferATR float64 // close must clear the level by this much
	LimitOffsetATR    float64 // limit sits this far back from the breakout close
	ValidBars         int     // candles the limit order stays open
	TrailATR          float64 // stop sits this far from the best close since entry
	TrailLatest       bool    // measure the stop from the latest close instead of the best one: looser when volatility falls

	PullbackAverage int     // if set, not a breakout: wait with a limit at this moving average, with the bigger trend
	StopATR         float64 // pullback: stop this far beyond the limit
	TrendAverage    int     // pullback: the bigger trend is price against this many candles four times as long

	ExitLowBars   int     // if set, the stop follows the lowest low (short: highest high) of this many candles instead of TrailATR
	EntryHours    [2]int  // new entries only on candles closing after [0]:00 and up to [1]:00 UTC; equal = any time
	Trendline     bool    // break the falling line through the last two swing highs instead of the range; long only
	MarketEntry   bool    // enter at the breakout close; LimitOffsetATR and ValidBars are unused
	Shorts        bool    // also trade breakdowns
	RegimeDays    int     // trade only on this side of the average of this many daily closes; 0 = off
	MinEfficiency float64 // skip choppy markets; 0 = off
}

// EfficiencyBars is the stretch the chop filter looks at.
const EfficiencyBars = 20

// choppyBelow is the efficiency shown on screen as a choppy market.
const choppyBelow = 0.3

// DefaultTrail returns the standard settings.
func DefaultTrail() TrailParams {
	return TrailParams{LookbackBars: 20, ATRPeriod: 14, BreakoutBufferATR: 0.1, LimitOffsetATR: 0.5, ValidBars: 5, TrailATR: 3}
}

// WarmupBars is how many candles are needed before the strategy can signal.
func (p TrailParams) WarmupBars() int {
	return max(max(p.LookbackBars, p.ATRPeriod), EfficiencyBars) + 1
}

// TrailSignal is an entry plan. There is no target: the trailing stop ends the trade.
type TrailSignal struct {
	Side   string
	Limit  float64 // the entry price
	Stop   float64
	Reason string
}

// TrailScan is the strategy's read of the latest closed candle.
type TrailScan struct {
	ATR        float64
	High, Low  float64 // the next candle breaks out by closing beyond these
	Regime     string  // "long", "short", or "" while there is too little history
	Efficiency float64
	Choppy     bool
	Signal     *TrailSignal
	Skipped    string // why a breakout was ignored, if it was
}

// ScanTrailBreakout checks whether the latest closed candle closed beyond the range of the
// candles before it. The filters exist to avoid false breaks: a close is needed rather than
// a wick, in the direction of the longer trend, and not in a choppy market.
func ScanTrailBreakout(bars []Bar, p TrailParams) TrailScan {
	if p.PullbackAverage > 0 {
		return scanPullback(bars, p)
	}
	var scan TrailScan
	n := len(bars)
	if n < p.WarmupBars() {
		return scan
	}
	scan.ATR = BarsATR(bars, n-1, p.ATRPeriod)
	if scan.ATR <= 0 {
		return scan
	}
	buffer := p.BreakoutBufferATR * scan.ATR
	nextHigh, nextLow := barRange(bars[n-p.LookbackBars:])
	scan.High, scan.Low = nextHigh+buffer, nextLow-buffer
	scan.Efficiency = Efficiency(bars, EfficiencyBars)
	scan.Choppy = scan.Efficiency < choppyBelow
	if p.RegimeDays > 0 {
		scan.Regime = Regime(bars, p.RegimeDays)
	}

	if p.Trendline {
		// The level to close above next candle; 0 while there is no falling line above price.
		scan.High, scan.Low = 0, 0
		if t, ok := FallingLine(bars); ok && bars[n-1].Close <= t.At(n-1)+buffer {
			scan.High = t.At(n) + buffer
		}
	}

	high, low := barRange(bars[n-1-p.LookbackBars : n-1])
	last := bars[n-1]
	side, d, reason := "", 1.0, ""
	switch {
	case p.Trendline:
		if !BrokeFallingLine(bars, buffer) {
			return scan
		}
		side, reason = "long", "broke the falling trendline"
	case last.Close > high+buffer:
		side, reason = "long", fmt.Sprintf("broke the %d-candle high", p.LookbackBars)
	case p.Shorts && last.Close < low-buffer:
		side, d, reason = "short", -1.0, fmt.Sprintf("broke the %d-candle low", p.LookbackBars)
	default:
		return scan
	}
	switch {
	case p.RegimeDays > 0 && scan.Regime == "":
		scan.Skipped = fmt.Sprintf("trade skipped: needs %d days of history", p.RegimeDays)
		return scan
	case p.RegimeDays > 0 && scan.Regime != side:
		scan.Skipped = "trade skipped: against the longer trend"
		return scan
	case scan.Efficiency < p.MinEfficiency:
		scan.Skipped = "trade skipped: choppy market"
		return scan
	}
	entry := last.Close
	if !p.MarketEntry {
		entry -= d * p.LimitOffsetATR * scan.ATR
	}
	stop := entry - d*p.TrailATR*scan.ATR
	if entry <= 0 || stop <= 0 {
		return scan
	}
	scan.Signal = &TrailSignal{Side: side, Limit: entry, Stop: stop, Reason: reason}
	return scan
}

func barRange(bars []Bar) (high, low float64) {
	high, low = bars[0].High, bars[0].Low
	for _, b := range bars {
		high, low = max64(high, b.High), math.Min(low, b.Low)
	}
	return high, low
}

// Efficiency measures how straight the last n candles' move was: 1 is a straight line, and
// near 0 means a lot of movement that went nowhere.
func Efficiency(bars []Bar, n int) float64 {
	if len(bars) <= n {
		return 0
	}
	path := 0.0
	for i := len(bars) - n; i < len(bars); i++ {
		path += math.Abs(bars[i].Close - bars[i-1].Close)
	}
	if path == 0 {
		return 0
	}
	return math.Abs(bars[len(bars)-1].Close-bars[len(bars)-1-n].Close) / path
}

// Regime compares the last finished UTC day's close with the average of the last n daily
// closes: "long" above it, "short" below, "" if the candles don't go back far enough.
func Regime(bars []Bar, n int) string {
	if len(bars) == 0 {
		return ""
	}
	average, latest, ok := DailyAverage(bars, n)
	switch {
	case !ok:
		return ""
	case latest > average:
		return "long"
	}
	return "short"
}

// DailyAverage is the average of the last n finished UTC days' closes, with the newest of
// them. It returns false if the candles don't go back far enough.
func DailyAverage(bars []Bar, n int) (average, latest float64, ok bool) {
	if len(bars) == 0 || n <= 0 {
		return 0, 0, false
	}
	day := func(b Bar) int64 { return b.Time.Unix() / 86400 }
	today := day(bars[len(bars)-1])
	sum, count := 0.0, 0
	for i := len(bars) - 2; i >= 0 && count < n; i-- {
		if d := day(bars[i]); d == today || d == day(bars[i+1]) {
			continue // not a day's last candle
		}
		if count == 0 {
			latest = bars[i].Close
		}
		sum += bars[i].Close
		count++
	}
	if count < n {
		return 0, 0, false
	}
	return sum / float64(n), latest, true
}

func max64(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// ExitLevel is where a candle-low exit puts the stop: the lowest low of the last n candles
// for a long, the highest high for a short. It returns false with fewer than n candles.
func ExitLevel(bars []Bar, n int, short bool) (float64, bool) {
	if n <= 0 || len(bars) < n {
		return 0, false
	}
	high, low := barRange(bars[len(bars)-n:])
	if short {
		return high, true
	}
	return low, true
}

// InEntryHours says whether a candle closing at this time may open a new trade.
func (p TrailParams) InEntryHours(closed time.Time) bool {
	from, to := p.EntryHours[0]*3600, p.EntryHours[1]*3600
	if from == to {
		return true
	}
	s := int(closed.Unix() % 86400)
	if from < to {
		return s > from && s <= to
	}
	return s > from || s <= to // a window running past midnight
}
