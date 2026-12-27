// Package strategy holds the breakout rules, trendlines and the reference readings.
package strategy

import (
	"math"
	"time"
)

type Bar struct {
	Time                   time.Time
	Open, High, Low, Close float64
	Volume                 float64
}

// Evaluation is what a strategy shows about the latest closed candle.
type Evaluation struct {
	Bias   string // "long", "short" or ""
	ATR    float64
	Choppy bool // a lot of movement that went nowhere
}

// BarsATR returns the ATR as of candle i, or 0 if there is not enough data.
func BarsATR(bars []Bar, i, period int) float64 {
	if i < period {
		return 0
	}
	sum := 0.0
	for j := i - period + 1; j <= i; j++ {
		prev := bars[j-1].Close
		sum += math.Max(bars[j].High-bars[j].Low, math.Max(math.Abs(bars[j].High-prev), math.Abs(bars[j].Low-prev)))
	}
	return sum / float64(period)
}
