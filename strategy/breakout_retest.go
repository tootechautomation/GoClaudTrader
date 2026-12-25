package strategy

import (
	"fmt"
	"math"

	"trendtraderv2025/m/v2/predict"
)

// BreakoutRetestParams tunes the swing strategy. See DefaultBreakoutRetest.
type BreakoutRetestParams struct {
	PivotLeft, PivotRight int     // candles either side that define a swing high or low
	ATRPeriod             int     // volatility yardstick
	VolumePeriod          int     // candles in the average for the volume check
	BreakoutBufferATR     float64 // close must clear the level by this much
	MinVolumeRatio        float64 // breakout candle volume vs average; 0 turns the check off
	RetestWindowBars      int     // candles the limit order stays open waiting for the retest
	LimitOffsetATR        float64 // limit sits this far on the breakout side of the level
	StopBufferATR         float64 // stop sits this far on the far side of the level
	MinRR, MaxRR          float64 // reward:risk limits for the target
}

// DefaultBreakoutRetest returns the standard settings.
func DefaultBreakoutRetest() BreakoutRetestParams {
	return BreakoutRetestParams{
		PivotLeft: 5, PivotRight: 3, ATRPeriod: 14, VolumePeriod: 20,
		BreakoutBufferATR: 0.1, MinVolumeRatio: 1.2, RetestWindowBars: 12,
		LimitOffsetATR: 0.1, StopBufferATR: 1.0, MinRR: 2, MaxRR: 5,
	}
}

// WarmupBars is how many candles are needed before the strategy can signal.
func (p BreakoutRetestParams) WarmupBars() int {
	return max(p.PivotLeft+p.PivotRight+p.RetestWindowBars, max(p.ATRPeriod, p.VolumePeriod)) + 10
}

// BreakoutSignal is a complete limit-order plan, known before any fill.
type BreakoutSignal struct {
	Side   string
	Level  float64 // the swing level that was broken
	Limit  float64 // where to place the order
	Levels Levels
	Reason string
}

// BreakoutScan is the strategy's read of the latest closed candle.
type BreakoutScan struct {
	ATR     float64
	Trend   string          // direction of the breakout on this candle, or ""
	Signal  *BreakoutSignal // set if this candle broke out and the plan has enough room
	Skipped string          // why a breakout gave no order, if it did
}

type swingPoint struct {
	i     int
	price float64
}

// ScanBreakoutRetest checks whether the latest closed candle is a breakout and, if so,
// plans a limit order to catch the retest.
//
//  1. Level: a swing high (for longs) or swing low (for shorts) no candle has closed
//     beyond since it formed.
//  2. Breakout: a candle closes beyond the level by a margin, on above-average volume.
//  3. Order: a limit just on the breakout side of the level, with the stop on the far
//     side. Everything is fixed now, so the order can be placed and left to work.
//
// The function reads only the candles it is given, and a swing point is used only
// once the candles confirming it have closed, so it can't depend on later prices.
func ScanBreakoutRetest(bars []Bar, p BreakoutRetestParams) BreakoutScan {
	var scan BreakoutScan
	n := len(bars)
	if n < p.WarmupBars() {
		return scan
	}
	scan.ATR = BarsATR(bars, n-1, p.ATRPeriod)
	if scan.ATR <= 0 {
		return scan
	}
	highs, lows := swingPoints(bars, p.PivotLeft, p.PivotRight)
	for _, side := range []string{"long", "short"} {
		points := highs
		if side == "short" {
			points = lows
		}
		if level, ok := brokenLevel(bars, points, n-1, side, p); ok {
			scan.Trend = side
			planBreakoutOrder(&scan, points, side, level, p)
			return scan
		}
	}
	return scan
}

// planBreakoutOrder sets the limit, stop and target for a breakout.
func planBreakoutOrder(scan *BreakoutScan, points []swingPoint, side string, level float64, p BreakoutRetestParams) {
	d := dirSign(side)
	limit := level + d*p.LimitOffsetATR*scan.ATR
	stop := level - d*p.StopBufferATR*scan.ATR
	risk := (limit - stop) * d
	if risk <= 0 || stop <= 0 {
		scan.Skipped = "no valid stop"
		return
	}

	// Target: the next swing level in the way, which needs to leave enough room. In
	// open space with nothing beyond, aim for MaxRR.
	barrier := math.Inf(1)
	for _, pt := range points {
		if dist := (pt.price - limit) * d; dist > 0 && dist < barrier {
			barrier = dist
		}
	}
	rr := p.MaxRR
	if !math.IsInf(barrier, 1) {
		rr = barrier / risk
		if rr < p.MinRR {
			scan.Skipped = fmt.Sprintf("next swing level leaves only 1:%.2f", rr)
			return
		}
		rr = math.Min(rr, p.MaxRR)
	}
	target := limit + d*rr*risk
	if target <= 0 {
		scan.Skipped = "no valid target"
		return
	}
	word := "above resistance"
	if side == "short" {
		word = "below support"
	}
	scan.Signal = &BreakoutSignal{
		Side: side, Level: level, Limit: limit,
		Levels: Levels{Stop: stop, Target: target, RiskReward: rr},
		Reason: fmt.Sprintf("broke %s %s; limit waits for the retest", word, compactPrice(level)),
	}
}

// brokenLevel returns the level broken by candle b on the given side, if any. When a
// candle clears several levels at once, the furthest one is the level to retest.
func brokenLevel(bars []Bar, points []swingPoint, b int, side string, p BreakoutRetestParams) (float64, bool) {
	d := dirSign(side)
	atr := BarsATR(bars, b, p.ATRPeriod)
	if atr <= 0 || bars[b].Close == bars[b].Open || (bars[b].Close-bars[b].Open)*d < 0 {
		return 0, false
	}
	if !volumeOK(bars, b, p) {
		return 0, false
	}
	found, best := false, 0.0
	for _, pt := range points {
		if pt.i+p.PivotRight >= b { // not yet confirmed when the breakout happened
			continue
		}
		if (bars[b].Close-pt.price)*d < p.BreakoutBufferATR*atr {
			continue
		}
		intact := true
		for i := pt.i + 1; i < b; i++ {
			if (bars[i].Close-pt.price)*d > 0 {
				intact = false
				break
			}
		}
		if intact && (!found || (pt.price-best)*d > 0) {
			found, best = true, pt.price
		}
	}
	return best, found
}

func volumeOK(bars []Bar, b int, p BreakoutRetestParams) bool {
	if p.MinVolumeRatio <= 0 {
		return true
	}
	start := b - p.VolumePeriod
	if start < 0 {
		return false
	}
	sum := 0.0
	for _, c := range bars[start:b] {
		sum += c.Volume
	}
	avg := sum / float64(p.VolumePeriod)
	return avg > 0 && bars[b].Volume >= p.MinVolumeRatio*avg
}

// swingPoints finds swing highs and lows, in bar order.
func swingPoints(bars []Bar, left, right int) (highs, lows []swingPoint) {
	for i := left; i < len(bars)-right; i++ {
		isHigh, isLow := true, true
		for j := i - left; j <= i+right && (isHigh || isLow); j++ {
			if j == i {
				continue
			}
			if bars[j].High >= bars[i].High {
				isHigh = false
			}
			if bars[j].Low <= bars[i].Low {
				isLow = false
			}
		}
		if isHigh {
			highs = append(highs, swingPoint{i, bars[i].High})
		}
		if isLow {
			lows = append(lows, swingPoint{i, bars[i].Low})
		}
	}
	return highs, lows
}

// BarsATR returns the ATR as of candle i, or 0 if there is not enough data.
func BarsATR(bars []Bar, i, period int) float64 {
	if i < period {
		return 0
	}
	sum := 0.0
	for j := i - period + 1; j <= i; j++ {
		sum += predict.TrueRange(bars[j-1].Close, predict.Bar{High: bars[j].High, Low: bars[j].Low})
	}
	return sum / float64(period)
}

func compactPrice(p float64) string {
	switch {
	case p >= 100:
		return fmt.Sprintf("%.2f", p)
	case p >= 1:
		return fmt.Sprintf("%.4f", p)
	}
	return fmt.Sprintf("%.6f", p)
}
