package edge

// Trendlines through the last two swing highs, or lows, on the 8-hour, daily and weekly
// candles. They are straight on a log price scale. This follows research/score/lines.py.

import (
	"math"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

const (
	h4         = 4 * 3600
	h8         = 8 * 3600
	d1         = 24 * 3600
	w1         = 7 * d1
	monday     = 4 * d1 // 1970-01-05, the first Monday
	lineBars   = 3000   // 4h candles kept: 500 days
	lineMin    = 31     // candles before a line or a break counts
	breakATR   = 0.1    // a close this far through the line breaks it
	stopATR    = 1.5
	lineHold   = 30 // 8h candles
	lineATRLen = 14
)

// hlc is one candle; T is when it opened, in unix seconds.
type hlc struct {
	T          int64
	O, H, L, C float64
}

// group builds longer candles from 4h ones, leaving out a newest candle that isn't finished.
func group(bars []hlc, size, offset int64) []hlc {
	var out []hlc
	for _, b := range bars {
		start := (b.T-offset)/size*size + offset
		if n := len(out); n > 0 && out[n-1].T == start {
			c := &out[n-1]
			c.H, c.L, c.C = math.Max(c.H, b.H), math.Min(c.L, b.L), b.C
			continue
		}
		out = append(out, hlc{start, b.O, b.H, b.L, b.C})
	}
	if n := len(out); n > 0 && bars[len(bars)-1].T+h4 < out[n-1].T+size {
		out = out[:n-1]
	}
	return out
}

// line is a trendline through two swing points.
type line struct {
	t          int64 // when the later point's candle opened
	log, slope float64
	size       int64
}

func (l line) at(t int64) float64 {
	return math.Exp(l.log + l.slope*float64(t-l.t)/float64(l.size))
}

// swingLine joins the last two swing highs (or lows) that k later candles had confirmed
// within c. A swing high is at least as high as the k candles on each side.
func swingLine(c []hlc, k int, high bool, size int64) (line, bool) {
	v := func(i int) float64 {
		if high {
			return c[i].H
		}
		return -c[i].L
	}
	var found []int
	for i := len(c) - 1 - k; i >= k && len(found) < 2; i-- {
		swing := true
		for j := i - k; j <= i+k && swing; j++ {
			swing = v(j) <= v(i)
		}
		if swing {
			found = append(found, i)
		}
	}
	if len(found) < 2 {
		return line{}, false
	}
	b, a := found[0], found[1]
	lb, la := math.Log(math.Abs(v(b))), math.Log(math.Abs(v(a)))
	return line{c[b].T, lb, (lb - la) / float64(b-a), size}, true
}

func meanRange(c []hlc) float64 {
	sum := 0.0
	for i := len(c) - lineATRLen; i < len(c); i++ {
		sum += math.Max(c[i].H-c[i].L, math.Max(math.Abs(c[i].H-c[i-1].C), math.Abs(c[i].L-c[i-1].C)))
	}
	return sum / lineATRLen
}

// supportBreak reports whether the last 8h candle is the one that closed down through the
// support line, and if so the risk to take above the close.
func supportBreak(c []hlc) (risk float64, broke bool) {
	n := len(c)
	if n < lineMin {
		return 0, false
	}
	l, ok := swingLine(c[:n-1], 4, false, h8)
	if !ok {
		return 0, false
	}
	at, atr := l.at(c[n-1].T), meanRange(c)
	if !(at-c[n-1].C > breakATR*atr && c[n-2].C >= at) {
		return 0, false
	}
	return math.Max(stopATR*atr, c[n-1].C*minRisk), true
}

// guides are the lines in force for the candle now forming.
func guides(bars []hlc) []strategy.Guide {
	var out []strategy.Guide
	add := func(name, span string, c []hlc, k int, size int64, high bool) {
		if len(c) < lineMin-1 {
			return
		}
		l, ok := swingLine(c, k, high, size)
		if !ok {
			return
		}
		side := " sup"
		if high {
			side = " res"
		}
		out = append(out, strategy.Guide{Name: name + side, Span: span, Resistance: high,
			At: func(t time.Time) float64 { return l.at(t.Unix()) }})
	}
	eight, day1, week := group(bars, h8, 0), group(bars, d1, 0), group(bars, w1, monday)
	add("8h", "8h", eight, 4, h8, false)
	for _, high := range []bool{true, false} {
		add("D", "D", day1, 4, d1, high)
		add("W", "W", week, 2, w1, high)
	}
	return out
}
