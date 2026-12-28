// Package read describes what a market is doing from measured facts: a base forming or
// breaking, a sweep or liquidation flush, a volume climax turning, a fake-out, a move
// stretched beyond what is usual. The history test and the bot run this same code.
package read

import (
	"fmt"
	"math"
	"slices"

	"trendtraderv2025/m/v2/strategy"
)

// Window is how many candles a read looks back over, and Need how many it must have.
const (
	Window = 240
	Need   = 200
)

// Read names.
const (
	Flush   = "liquidation flush"
	Sweep   = "sweep and reclaim"
	Base    = "base building"
	Breakup = "base breakout"
	Climax  = "climax turn"
	Fakeout = "fake-out"
	Stretch = "stretched move turning"
)

// Read is one thing seen at the latest close.
type Read struct {
	Name string
	Dir  int     // +1 up, -1 down, 0 no direction yet
	Stop float64 // the price that shows the read was wrong; 0 when Dir is 0
	Why  string  // the measurements behind it
}

// Facts are the measurements the reads are made from.
type Facts struct {
	Usual   float64 // average candle range
	Volume  float64 // latest candle's volume against the median
	Move    float64 // change over 24 candles, percent
	Extreme float64 // share of 24-candle moves in the window smaller than this one
	Tight   float64 // last 24 candles' range against the usual 24-candle range
	Trend   int     // side of the window's average the price is on
	High    float64 // highest of the 48 candles before the latest three
	Low     float64
}

func median(v []float64) float64 {
	s := slices.Clone(v)
	slices.Sort(s)
	return s[len(s)/2]
}

func extremes(b []strategy.Bar) (high, low float64) {
	high, low = b[0].High, b[0].Low
	for _, x := range b[1:] {
		high, low = math.Max(high, x.High), math.Min(low, x.Low)
	}
	return
}

// Assess reads closed candles, oldest first. oi4 is the change in open interest over
// about the last four hours, percent; NaN when unknown.
func Assess(bars []strategy.Bar, oi4 float64) (Facts, []Read) {
	var f Facts
	if len(bars) < Need {
		return f, nil
	}
	b := bars[max(0, len(bars)-Window):]
	n := len(b)
	last := b[n-1]

	volumes := make([]float64, 0, n)
	sum, avg := 0.0, 0.0
	for i := 1; i < n; i++ {
		p := b[i-1].Close
		sum += math.Max(b[i].High-b[i].Low, math.Max(math.Abs(b[i].High-p), math.Abs(b[i].Low-p)))
	}
	for _, x := range b {
		volumes = append(volumes, x.Volume)
		avg += x.Close / float64(n)
	}
	f.Usual = sum / float64(n-1)
	vol := median(volumes)
	if f.Usual <= 0 || vol <= 0 {
		return f, nil
	}
	f.Volume = last.Volume / vol
	f.Trend = -1
	if last.Close > avg {
		f.Trend = 1
	}

	var moves, spans []float64
	for i := 24; i < n; i++ {
		moves = append(moves, math.Abs(b[i].Close/b[i-24].Close-1))
		h, l := extremes(b[i-23 : i+1])
		spans = append(spans, h-l)
	}
	move := last.Close/b[n-25].Close - 1
	f.Move = move * 100
	for _, m := range moves {
		if m < math.Abs(move) {
			f.Extreme += 1 / float64(len(moves))
		}
	}
	f.High, f.Low = extremes(b[n-51 : n-3])

	var out []Read
	add := func(name string, dir int, stop float64, why string, args ...any) {
		out = append(out, Read{name, dir, stop, fmt.Sprintf(why, args...)})
	}

	// A base: the range before this candle much tighter than usual.
	baseHigh, baseLow := extremes(b[n-25 : n-1])
	f.Tight = (baseHigh - baseLow) / median(spans)
	if f.Tight <= 0.6 {
		switch {
		case last.Close > baseHigh && f.Volume >= 1.5:
			add(Breakup, 1, (baseHigh+baseLow)/2, "closed above a 24-candle base (%.0f%% of usual range) on %.1fx volume", f.Tight*100, f.Volume)
		case last.Close < baseLow && f.Volume >= 1.5:
			add(Breakup, -1, (baseHigh+baseLow)/2, "closed below a 24-candle base (%.0f%% of usual range) on %.1fx volume", f.Tight*100, f.Volume)
		case last.Close <= baseHigh && last.Close >= baseLow:
			add(Base, 0, 0, "24-candle range %.0f%% of usual, between %.6g and %.6g", f.Tight*100, baseLow, baseHigh)
		}
	}

	recentHigh, recentLow := extremes(b[n-3:])
	loud := 0.0
	for _, x := range b[n-3:] {
		loud = math.Max(loud, x.Volume/vol)
	}
	// A sweep: through a prior extreme and straight back, on heavy volume. With positions
	// being closed out at the same time it is a liquidation flush.
	sweep := func(dir int, level, stop float64) {
		name, why := Sweep, fmt.Sprintf("ran the stops past %.6g and closed back, on %.1fx volume", level, loud)
		if oi4 <= -1.5 {
			name, why = Flush, why+fmt.Sprintf(", open interest %+.1f%%", oi4)
		}
		add(name, dir, stop, "%s", why)
	}
	if loud >= 2 {
		if recentLow < f.Low && last.Close > f.Low {
			sweep(1, f.Low, recentLow-0.25*f.Usual)
		}
		if recentHigh > f.High && last.Close < f.High {
			sweep(-1, f.High, recentHigh+0.25*f.Usual)
		}
	}

	// A climax: a very large candle on very heavy volume a few candles ago, no new extreme
	// since, and price now back past the middle of it.
	for k := n - 6; k <= n-3; k++ {
		c := b[k]
		if c.Volume < 3*vol || c.High-c.Low < 2.5*f.Usual {
			continue
		}
		h, l := extremes(b[k+1:])
		mid := (c.High + c.Low) / 2
		if c.Close < c.Open && l >= c.Low && last.Close > mid && b[n-2].Close <= mid {
			add(Climax, 1, c.Low-0.25*f.Usual, "a %.0fx volume sell candle did not make a new low and is half recovered", c.Volume/vol)
			break
		}
		if c.Close > c.Open && h <= c.High && last.Close < mid && b[n-2].Close >= mid {
			add(Climax, -1, c.High+0.25*f.Usual, "a %.0fx volume buy candle did not make a new high and is half given back", c.Volume/vol)
			break
		}
	}

	// A fake-out: closed beyond the 48-candle extreme recently, and has now come back in.
	priorHigh, priorLow := extremes(b[n-55 : n-7])
	for k := n - 7; k < n-1; k++ {
		if b[k].Close > priorHigh && b[n-2].Close >= priorHigh && last.Close < priorHigh {
			h, _ := extremes(b[n-7:])
			add(Fakeout, -1, h+0.25*f.Usual, "broke above %.6g and fell back inside", priorHigh)
			break
		}
		if b[k].Close < priorLow && b[n-2].Close <= priorLow && last.Close > priorLow {
			_, l := extremes(b[n-7:])
			add(Fakeout, 1, l-0.25*f.Usual, "broke below %.6g and came back inside", priorLow)
			break
		}
	}

	// A stretched move: bigger than almost any in the window, with the latest candle turning.
	if f.Extreme >= 0.95 {
		h, l := extremes(b[n-6:])
		if move < 0 && last.Close > last.Open && last.Close > b[n-2].High {
			add(Stretch, 1, l-0.25*f.Usual, "down %.1f%% in 24 candles, more than %.0f%% of moves, and turning up", -f.Move, f.Extreme*100)
		}
		if move > 0 && last.Close < last.Open && last.Close < b[n-2].Low {
			add(Stretch, -1, h+0.25*f.Usual, "up %.1f%% in 24 candles, more than %.0f%% of moves, and turning down", f.Move, f.Extreme*100)
		}
	}
	return f, out
}
