// Package trend finds trend lines and price channels automatically.
//
// A trend line is drawn through swing pivots — lows for support, highs for
// resistance — using either the wicks (high/low) or the bodies (open/close),
// whichever fits better. A line is only valid if no candle CLOSED through it
// from its first anchor to the latest bar, so every line is still intact now.
// The channel's other side is the parallel line through the most extreme
// opposite price over the same span.
//
// Three scales are searched: major (the whole history), medium and short.
// Each returns at most one channel, and a smaller-scale channel that merely
// duplicates a larger one is dropped — so at most 3 channels are returned.
package trend

import (
	"math"
	"sort"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

// Bar is a candle.
type Bar = strategy.Bar

// Point is a time/price coordinate.
type Point struct {
	Time  time.Time `json:"time"`
	Price float64   `json:"price"`
}

// Line is a straight segment.
type Line struct {
	From Point `json:"from"`
	To   Point `json:"to"`
}

// Channel is a trend line plus its parallel.
type Channel struct {
	Scale      string  `json:"scale"`  // major | medium | short
	Dir        string  `json:"dir"`    // up | down | flat
	Source     string  `json:"source"` // wicks (high/low) or bodies (open/close)
	Base       string  `json:"base"`   // support or resistance: the side drawn through the touch points
	Lower      Line    `json:"lower"`
	Upper      Line    `json:"upper"`
	Anchors    []Point `json:"anchors"`    // touch points on the base line
	Touches    int     `json:"touches"`    // touches of the base line
	OppTouches int     `json:"oppTouches"` // touches of the parallel line
	Parallel   bool    `json:"parallel"`   // the parallel side is confirmed (≥ 2 touches): a channel, not just a trend line
	Bars       int     `json:"bars"`       // how far back the channel reaches
	SlopePct   float64 `json:"slopePct"`   // % per bar
	WidthPct   float64 `json:"widthPct"`   // channel height, % of price
	Position   float64 `json:"position"`   // last close: 0 = lower line, 1 = upper line
	score      float64
	off        float64   // signed offset of the parallel line from the base line
	base       []float64 // base line value per bar (for de-duplication)
}

type scale struct {
	name     string
	strength int     // pivot strength (bars on each side)
	window   float64 // share of the history searched
	maxBars  int     // cap on the window (0 = none)
	minSpan  int     // a channel must reach back at least this far
	tolATR   float64 // touch tolerance in ATR
}

var scales = []scale{
	{name: "major", strength: 12, window: 1, minSpan: 120, tolATR: 0.6},
	{name: "medium", strength: 6, window: 0.45, maxBars: 400, minSpan: 50, tolATR: 0.45},
	{name: "short", strength: 3, window: 0.15, maxBars: 120, minSpan: 18, tolATR: 0.3},
}

// Find returns up to 3 channels (major, medium, short) for bars. Lines are
// projected `project` bars past the last candle (each barDur long).
func Find(bars []Bar, project int, barDur time.Duration) []Channel {
	n := len(bars)
	if n < 40 {
		return nil
	}
	atr := meanRange(bars)
	if atr <= 0 {
		return nil
	}
	var out []Channel
	for _, sc := range scales {
		w := int(math.Round(sc.window * float64(n)))
		if sc.maxBars > 0 && w > sc.maxBars {
			w = sc.maxBars
		}
		minSpan := sc.minSpan
		if w < minSpan*3/2 {
			if sc.name != "major" {
				continue // not enough history for this scale
			}
			minSpan = w / 2
		}
		start := n - w
		var best *Channel
		for _, src := range []string{"wicks", "bodies"} {
			lo, hi := series(bars, src)
			for _, side := range []string{"support", "resistance"} {
				for _, c := range candidates(bars, lo, hi, src, side, start, sc, minSpan, atr) {
					c := c
					if duplicate(c, out, atr*sc.tolATR*2) {
						continue
					}
					if best == nil || c.score > best.score {
						best = &c
					}
				}
			}
		}
		if best != nil {
			best.Scale = sc.name
			finish(best, bars, project, barDur)
			out = append(out, *best)
		}
	}
	for i := range out {
		out[i].base = nil
	}
	return out
}

// series returns the low / high values used for the lines.
func series(bars []Bar, src string) (lo, hi []float64) {
	lo, hi = make([]float64, len(bars)), make([]float64, len(bars))
	for i, b := range bars {
		if src == "bodies" {
			lo[i], hi[i] = math.Min(b.Open, b.Close), math.Max(b.Open, b.Close)
		} else {
			lo[i], hi[i] = b.Low, b.High
		}
	}
	return
}

func meanRange(bars []Bar) float64 {
	sum, n := 0.0, 0
	for i := max(1, len(bars)-200); i < len(bars); i++ {
		b, p := bars[i], bars[i-1]
		sum += math.Max(b.High-b.Low, math.Max(math.Abs(b.High-p.Close), math.Abs(b.Low-p.Close)))
		n++
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

// pivots returns indexes in [from, to) that are the lowest (or highest) value
// within k bars on each side. The last k bars can't be confirmed pivots.
func pivots(v []float64, from, k int, low bool) []int {
	var out []int
	for i := max(from, k); i < len(v)-k; i++ {
		ok := true
		for j := i - k; j <= i+k && ok; j++ {
			if j == i {
				continue
			}
			if (low && v[j] < v[i]) || (!low && v[j] > v[i]) {
				ok = false
			}
		}
		if ok {
			out = append(out, i)
		}
	}
	return out
}

// candidates evaluates every pivot pair on one side as a trend line.
func candidates(bars []Bar, lo, hi []float64, src, side string, start int, sc scale, minSpan int, atr float64) []Channel {
	n := len(bars)
	low := side == "support"
	v, opp := lo, hi
	if !low {
		v, opp = hi, lo
	}
	tol := sc.tolATR * atr
	anchors := pivots(v, start, sc.strength, low)
	touchPts := pivots(v, start, 2, low)  // finer pivots count as touches
	oppPts := pivots(opp, start, 2, !low) // touches of the parallel line
	sign := 1.0                           // support: price must stay above the line
	if !low {
		sign = -1
	}
	var out []Channel
	for ai := 0; ai < len(anchors); ai++ {
		a := anchors[ai]
		if n-1-a < minSpan {
			break
		}
		for bi := ai + 1; bi < len(anchors); bi++ {
			b := anchors[bi]
			if b-a < max(3, sc.strength) {
				continue
			}
			m := (v[b] - v[a]) / float64(b-a)
			line := func(x int) float64 { return v[a] + m*float64(x-a) }
			// No close through the line from the first anchor to now; wicks may poke through a little.
			valid, pierces := true, 0
			for x := a; x < n && valid; x++ {
				if (bars[x].Close-line(x))*sign < -tol {
					valid = false
				} else if (v[x]-line(x))*sign < -tol {
					pierces++
				}
			}
			if !valid || pierces > 2 {
				continue
			}
			touches, lastTouch := 0, a
			var pts []int
			for _, p := range touchPts {
				if p >= a && math.Abs(v[p]-line(p)) <= tol {
					if len(pts) > 0 && p-pts[len(pts)-1] < 3 {
						continue // one touch per swing
					}
					touches++
					pts = append(pts, p)
					lastTouch = p
				}
			}
			if touches < 2 {
				continue
			}
			// Parallel line: contains every candle BODY on the other side (wicks
			// may poke through, as on a hand-drawn channel).
			off := 0.0
			for x := a; x < n; x++ {
				body := math.Max(bars[x].Open, bars[x].Close)
				if !low {
					body = math.Min(bars[x].Open, bars[x].Close)
				}
				if d := (body - line(x)) * sign; d > off {
					off = d
				}
			}
			if off < 2*atr {
				continue // too narrow to be a channel
			}
			oppTouches := 0
			for _, p := range oppPts {
				if p >= a && math.Abs(opp[p]-(line(p)+sign*off)) <= tol*1.5 {
					oppTouches++
				}
			}
			span := n - 1 - a
			window := float64(n - start)
			recency := 1 - float64(n-1-lastTouch)/window // 1 = touched just now
			// Range of the span: a "channel" wider than 60% of it is just a crash or rally
			// inside two lines, so only the trend line is kept.
			rangeHi, rangeLo := bars[a].High, bars[a].Low
			for x := a; x < n; x++ {
				rangeHi, rangeLo = math.Max(rangeHi, bars[x].High), math.Min(rangeLo, bars[x].Low)
			}
			rng := math.Max(rangeHi-rangeLo, atr)
			parallel := oppTouches >= 3 || (oppTouches == 2 && off <= 0.6*rng)
			// Lines price is still interacting with matter most.
			prox := 1 - math.Min(1, math.Abs(bars[n-1].Close-line(n-1))/rng)
			score := 3*float64(touches) + 1.5*float64(min(oppTouches, 4)) + 2*float64(span)/window + 2*recency + 4*prox - 0.5*float64(pierces)
			if parallel {
				score += 2
			}
			c := Channel{Source: src, Base: side, Touches: touches, OppTouches: oppTouches, Bars: span, score: score, Parallel: parallel}
			c.base = make([]float64, n)
			for x := range c.base {
				c.base[x] = line(x)
			}
			for _, p := range pts {
				c.Anchors = append(c.Anchors, Point{Time: bars[p].Time, Price: line(p)})
			}
			c.SlopePct = m / bars[n-1].Close * 100
			c.WidthPct = off / bars[n-1].Close * 100
			c.off = sign * off
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].score > out[j].score })
	if len(out) > 25 {
		out = out[:25]
	}
	return out
}

// duplicate reports whether c nearly coincides with a channel already chosen.
func duplicate(c Channel, chosen []Channel, tol float64) bool {
	for _, o := range chosen {
		n := len(c.base)
		if len(o.base) != n || n == 0 {
			continue
		}
		if math.Abs(c.base[n-1]-o.base[n-1]) <= tol && math.Abs(c.SlopePct-o.SlopePct) <= 0.2*math.Abs(o.SlopePct)+1e-6 {
			return true
		}
		// Same anchors (e.g. the short channel reusing the major line's last swing).
		if len(c.Anchors) > 0 && len(o.Anchors) > 0 && c.Anchors[0].Time.Equal(o.Anchors[0].Time) && c.Base == o.Base {
			return true
		}
	}
	return false
}

// finish fills the drawable lines, direction and the position of the last close.
func finish(c *Channel, bars []Bar, project int, barDur time.Duration) {
	n := len(bars)
	off := c.off
	a := n - 1 - c.Bars
	endT := bars[n-1].Time.Add(time.Duration(project) * barDur)
	slope := c.base[n-1] - c.base[n-2]
	end := c.base[n-1] + slope*float64(project)
	baseLine := Line{From: Point{bars[a].Time, c.base[a]}, To: Point{endT, end}}
	parLine := Line{From: Point{bars[a].Time, c.base[a] + off}, To: Point{endT, end + off}}
	if off > 0 {
		c.Lower, c.Upper = baseLine, parLine
	} else {
		c.Lower, c.Upper = parLine, baseLine
	}
	loNow, hiNow := c.base[n-1], c.base[n-1]+off
	if hiNow < loNow {
		loNow, hiNow = hiNow, loNow
	}
	c.Position = 0.5
	if hiNow > loNow {
		c.Position = (bars[n-1].Close - loNow) / (hiNow - loNow)
	}
	width := math.Abs(off)
	switch move := slope * float64(c.Bars); {
	case math.Abs(move) < 0.25*width:
		c.Dir = "flat"
	case move > 0:
		c.Dir = "up"
	default:
		c.Dir = "down"
	}
}
