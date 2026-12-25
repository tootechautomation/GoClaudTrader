package strategy

import "math"

// Reading is a quick look at one timeframe, for the alignment view. It is information only:
// entries based on these indicators lost money after fees on every timeframe tested.
type Reading struct {
	Trend string  // "long" or "short": the 20-candle EMA against the 50-candle EMA
	RSI   float64 // 14 candles
	MACD  string  // "long" or "short": the 12/26 MACD against its 9-candle signal
}

const readingBars = 60 // fewer than this and the averages haven't settled

// ReadTimeframe summarises closed candles. It returns false with too little history.
func ReadTimeframe(bars []Bar) (Reading, bool) {
	if len(bars) < readingBars {
		return Reading{}, false
	}
	ema20, ema50 := bars[0].Close, bars[0].Close
	ema12, ema26, signal := bars[0].Close, bars[0].Close, 0.0
	gain, loss, macd := 0.0, 0.0, 0.0
	step := func(avg *float64, v float64, n int) { *avg += (v - *avg) * 2 / float64(n+1) }
	for i := 1; i < len(bars); i++ {
		c := bars[i].Close
		step(&ema20, c, 20)
		step(&ema50, c, 50)
		step(&ema12, c, 12)
		step(&ema26, c, 26)
		macd = ema12 - ema26
		step(&signal, macd, 9)
		d := c - bars[i-1].Close
		gain += (math.Max(d, 0) - gain) / 14
		loss += (math.Max(-d, 0) - loss) / 14
	}
	side := func(up bool) string {
		if up {
			return "long"
		}
		return "short"
	}
	r := Reading{Trend: side(ema20 > ema50), MACD: side(macd > signal), RSI: 50}
	if gain+loss > 0 {
		r.RSI = 100 * gain / (gain + loss)
	}
	return r, true
}
