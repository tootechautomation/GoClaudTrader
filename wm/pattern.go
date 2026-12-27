// Package wm watches for W (double bottom) formations and follows whether they carry
// into higher timeframes. It only sends messages: it places no orders and opens no trades.
package wm

import (
	"math"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

const (
	swing    = 3   // a low counts when nothing within this many candles each side is lower
	warmup   = 100 // candles before the ATR and RSI are trusted
	minApart = 5   // candles between the two lows
	maxApart = 60
)

// W is a double bottom as it becomes known, three candles after its second low.
type W struct {
	Index       int
	Time        time.Time // when the confirming candle closed
	Price       float64
	Base        float64 // the lower of the two lows
	Neckline    float64 // the high between them
	ATR         float64 // at the second low
	VolumeRatio float64 // busiest candle at the second low against the 20 before it
	Divergence  bool    // RSI higher at the second low than at the first
	DropPct     float64 // fall from the recent high into the second low
	AboveEMA    bool    // closed above the 9-candle average
}

// readings are the indicator series for one set of candles.
type readings struct {
	atr, rsi, ema []float64
}

func read(bars []strategy.Bar) readings {
	n := len(bars)
	r := readings{atr: make([]float64, n), rsi: make([]float64, n), ema: make([]float64, n)}
	up, down := 0.0, 0.0
	for i, b := range bars {
		if i == 0 {
			r.atr[0], r.ema[0], r.rsi[0] = b.High-b.Low, b.Close, 50
			continue
		}
		prev := bars[i-1].Close
		tr := math.Max(b.High-b.Low, math.Max(math.Abs(b.High-prev), math.Abs(b.Low-prev)))
		r.atr[i] = r.atr[i-1] + (tr-r.atr[i-1])/14
		up += (math.Max(b.Close-prev, 0) - up) / 14
		down += (math.Max(prev-b.Close, 0) - down) / 14
		r.rsi[i] = 100 - 100/(1+up/math.Max(down, 1e-12))
		r.ema[i] = r.ema[i-1] + (b.Close-r.ema[i-1])*2/10
	}
	return r
}

func isLow(bars []strategy.Bar, j int) bool {
	if j < swing || j+swing >= len(bars) {
		return false
	}
	for k := j - swing; k <= j+swing; k++ {
		if bars[k].Low < bars[j].Low {
			return false
		}
	}
	return true
}

// find returns every W in the candles, oldest first.
func find(bars []strategy.Bar, interval time.Duration) []W {
	r := read(bars)
	var lows []int
	var out []W
	for i := swing * 2; i < len(bars); i++ {
		j := i - swing
		if !isLow(bars[:i+1], j) {
			continue
		}
		lows = append(lows, j)
		if i < warmup {
			continue
		}
		// The three lows before this one are candidates for the first leg.
		for _, p := range lows[max(len(lows)-4, 0) : len(lows)-1] {
			if j-p < minApart || j-p > maxApart || math.Abs(bars[j].Low-bars[p].Low) > r.atr[j] {
				continue
			}
			neck, floor := bars[p].High, bars[p].Low
			for _, b := range bars[p : j+1] {
				neck, floor = math.Max(neck, b.High), math.Min(floor, b.Low)
			}
			base := math.Min(bars[p].Low, bars[j].Low)
			if neck-math.Max(bars[p].Low, bars[j].Low) < 2.5*r.atr[j] || floor < base {
				continue
			}
			if bars[i].Close < neck {
				high := bars[j].High
				for _, b := range bars[max(j-48, 0) : j+1] {
					high = math.Max(high, b.High)
				}
				avg := 0.0
				for _, b := range bars[j-20 : j] {
					avg += b.Volume / 20
				}
				busiest := math.Max(bars[j-1].Volume, math.Max(bars[j].Volume, bars[j+1].Volume))
				w := W{Index: i, Time: bars[i].Time.Add(interval), Price: bars[i].Close, Base: base, Neckline: neck,
					ATR: r.atr[j], Divergence: r.rsi[j] > r.rsi[p]+2, DropPct: (high - bars[j].Low) / bars[j].Low * 100,
					AboveEMA: bars[i].Close > r.ema[i]}
				if avg > 0 {
					w.VolumeRatio = busiest / avg
				}
				out = append(out, w)
			}
			break
		}
	}
	return out
}

// building reports whether price at base is turning at an earlier low on the higher chart,
// after a real bounce from it: a bottom in the making. Only candles closed by at are used.
func building(bars []strategy.Bar, interval time.Duration, base float64, at time.Time) bool {
	k := len(bars) - 1
	for k >= 0 && bars[k].Time.Add(interval).After(at) {
		k--
	}
	if k < 14 {
		return false
	}
	atr := 0.0
	for _, b := range bars[k-13 : k+1] {
		atr += (b.High - b.Low) / 14
	}
	for p := k - 8; p > max(k-60, swing); p-- {
		low := bars[p].Low
		if !isLow(bars[:k+1], p) || math.Abs(base-low) > atr {
			continue
		}
		high, floor := low, math.Inf(1)
		for _, b := range bars[p : k+1] {
			high = math.Max(high, b.High)
		}
		for _, b := range bars[p+1 : k+1] {
			floor = math.Min(floor, b.Low)
		}
		if high-low >= 2.5*atr && floor >= low-0.5*atr {
			return true
		}
	}
	return false
}
