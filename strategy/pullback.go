package strategy

import (
	"fmt"
	"time"
)

// scanPullback places a limit order at a moving average, in the direction of the bigger
// trend, to be filled if price comes back to it: a buy under the price in a rising market,
// a sale over it in a falling one. The order belongs to the next candle only, so the engine
// works it out again at every close.
// Between closes it is worked out again with RepricePullback.
func scanPullback(bars []Bar, p TrailParams) TrailScan {
	if len(bars) < p.PullbackAverage || p.PullbackAverage <= 0 {
		return TrailScan{}
	}
	closes := make([]float64, p.PullbackAverage)
	for i, b := range bars[len(bars)-p.PullbackAverage:] {
		closes[i] = b.Close
	}
	return pullbackAt(bars, p, closes)
}

// RepricePullback works the order out partway through a candle: the price now stands in
// for that candle's close, in place of the oldest close in the average. The trend and the
// stop's distance still come from finished candles only.
func RepricePullback(bars []Bar, price float64, p TrailParams) TrailScan {
	n := p.PullbackAverage
	if n <= 0 || len(bars) < n || price <= 0 {
		return TrailScan{}
	}
	closes := make([]float64, 0, n)
	for _, b := range bars[len(bars)-n+1:] {
		closes = append(closes, b.Close)
	}
	return pullbackAt(bars, p, append(closes, price))
}

// pullbackAt places the order at the average of closes, the last of which is price now.
func pullbackAt(bars []Bar, p TrailParams, closes []float64) TrailScan {
	var scan TrailScan
	n := len(bars)
	if n < p.WarmupBars() || n < p.PullbackAverage {
		return scan
	}
	scan.ATR = BarsATR(bars, n-1, p.ATRPeriod)
	if scan.ATR <= 0 {
		return scan
	}
	scan.Efficiency = Efficiency(bars, EfficiencyBars)
	scan.Choppy = scan.Efficiency < choppyBelow
	scan.Regime = bigTrend(bars, p.TrendAverage)
	if scan.Regime == "" {
		scan.Skipped = "needs more history to read the bigger trend"
		return scan
	}
	level := 0.0
	for _, c := range closes {
		level += c
	}
	level /= float64(p.PullbackAverage)

	d, side := 1.0, "long"
	if scan.Regime == "short" {
		d, side = -1, "short"
	}
	last := closes[len(closes)-1]
	switch {
	case side == "short" && !p.Shorts:
		scan.Skipped = "standing aside: the bigger trend is down and shorts are off"
		return scan
	case d*(last-level) <= 0:
		// Price is already through the average, so there is no pullback left to wait for.
		scan.Skipped = fmt.Sprintf("waiting for a close back %s the %d-candle average", map[float64]string{1: "above", -1: "below"}[d], p.PullbackAverage)
		return scan
	}
	stop := level - d*p.StopATR*scan.ATR
	if stop <= 0 {
		return scan
	}
	trend := "up"
	if d < 0 {
		trend = "down"
	}
	scan.Signal = &TrailSignal{Side: side, Limit: level, Stop: stop,
		Reason: fmt.Sprintf("trend %s, limit at the %d average", trend, p.PullbackAverage)}
	return scan
}

// trendBlock is how many candles make one of the bigger candles the trend is read from.
const trendBlock = 4

// bigTrend compares the latest finished candle four times this size with the average of
// the last n: "long" above it, "short" below, "" without enough history.
func bigTrend(bars []Bar, n int) string {
	if len(bars) < 2 || n <= 0 {
		return ""
	}
	// The candle size is the smallest spacing among the latest ones, so a gap can't mislead.
	step := bars[len(bars)-1].Time.Sub(bars[len(bars)-2].Time)
	for i := max(len(bars)-10, 1); i < len(bars); i++ {
		step = min(step, bars[i].Time.Sub(bars[i-1].Time))
	}
	big := step * trendBlock
	if big < time.Second {
		return ""
	}
	sum, latest, count := 0.0, 0.0, 0
	end := bars[len(bars)-1].Time.Add(step)
	for i := len(bars) - 1; i >= 0 && count < n; i-- {
		block := bars[i].Time.Unix() / int64(big/time.Second)
		if i == len(bars)-1 {
			if end.Unix()/int64(big/time.Second) == block {
				continue // still forming
			}
		} else if block == bars[i+1].Time.Unix()/int64(big/time.Second) {
			continue // not the block's last candle
		}
		if i < len(bars)-1 || end.Unix()%int64(big/time.Second) == 0 {
			if count == 0 {
				latest = bars[i].Close
			}
			sum += bars[i].Close
			count++
		}
	}
	switch {
	case count < n:
		return ""
	case latest > sum/float64(n):
		return "long"
	}
	return "short"
}
