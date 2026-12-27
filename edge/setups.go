package edge

import "math"

// Candidate is a possible trade, entered at the close of the latest candle.
type Candidate struct {
	I     int
	Kind  int     // see KindNames
	Side  int     // +1 long, -1 short
	Level float64 // where the idea is wrong
}

// KindNames describes each kind of setup.
var KindNames = []string{
	"forced selling exhausting", "forced selling continuing", "short squeeze exhausting", "short squeeze continuing",
	"breakout retest", "big wick on volume", "sweep and reclaim", "change of character", "sweep then change of character",
}

// forced replays the hunt for sharp, heavy moves and reports entries on candle last.
// side is +1 after a move down (longs forced out), -1 after a move up.
func forced(s *series, side, mode, last int) []Candidate {
	var out []Candidate
	b, d := s.b, float64(side)
	for i := 2100; i < last; {
		if !(-d*s.z(i) >= 2.5 && s.relVolume(i) >= 2.5) {
			i++
			continue
		}
		hi, lo := s.extremes(i, 12)
		ext := lo
		if side < 0 {
			ext = hi
		}
		extend := func(j int) {
			if side > 0 {
				ext = math.Min(ext, b[j].L)
			} else {
				ext = math.Max(ext, b[j].H)
			}
		}
		j := i + 1
		for ; j < min(i+25, last+1); j++ {
			if mode == 0 { // exhaustion: price turns back through the last three candles
				extend(j)
				h3, l3 := s.extremes(j-1, 3)
				turn := h3
				if side < 0 {
					turn = l3
				}
				if d*(b[j].C-turn) > 0 {
					if j == last {
						out = append(out, Candidate{j, 1 - side, side, ext})
					}
					break
				}
			} else if j-i >= 4 { // continuation: after a pause, a close beyond the extreme
				if d*(ext-b[j].C) > 0 {
					ph, pl := s.extremes(j, j-i)
					level := ph
					if side < 0 {
						level = pl
					}
					if j == last {
						out = append(out, Candidate{j, 2 - side, -side, level})
					}
					break
				}
			} else {
				extend(j)
			}
		}
		i = j + 1
	}
	return out
}

type candle struct{ o, h, l, c, v float64 }

// quarterHours builds 15-minute candles, mirrored when side is -1 so that the same
// long-only rules find shorts. It reports false unless the last candle just completed one.
func quarterHours(b []Bar, side int) ([]candle, bool) {
	var out []candle
	key := int64(-1)
	for _, x := range b {
		c := candle{x.O, x.H, x.L, x.C, x.V}
		if side < 0 {
			c = candle{-x.O, -x.L, -x.H, -x.C, x.V}
		}
		if k := (x.T - barSec) / 900; k != key {
			key = k
			out = append(out, c)
			continue
		}
		q := &out[len(out)-1]
		q.h, q.l, q.c, q.v = math.Max(q.h, c.h), math.Min(q.l, c.l), c.c, q.v+c.v
	}
	return out, len(b) > 0 && b[len(b)-1].T%900 == 0
}

// patterns runs the chart rules on 15-minute candles and returns those firing on the last.
// The retest and sweep-then-change rules need a positive level, so they find longs only:
// their short versions were never tested.
func patterns(c []candle) (kinds []int, levels []float64) {
	var atr, lvl1, lvl4 float64
	lvlI, lvl4I := -999, -999
	var sh, sl [4]float64
	n := len(c)
	lowest := func(from, to int) float64 {
		m := math.Inf(1)
		for _, x := range c[from:to] {
			m = math.Min(m, x.l)
		}
		return m
	}
	highest := func(from, to int) float64 {
		m := math.Inf(-1)
		for _, x := range c[from:to] {
			m = math.Max(m, x.h)
		}
		return m
	}
	push := func(a *[4]float64, v float64) { a[0], a[1], a[2], a[3] = a[1], a[2], a[3], v }
	for i := 1; i < n; i++ {
		x, prev := c[i], c[i-1].c
		tr := math.Max(x.h-x.l, math.Max(math.Abs(x.h-prev), math.Abs(x.l-prev)))
		if i == 1 {
			atr = tr
		} else {
			atr += (tr - atr) / 14
		}
		if i < 110 {
			continue
		}
		av := 0.0
		for _, y := range c[i-20 : i] {
			av += y.v / 20
		}
		j := i - 3
		if c[j].h == highest(j-3, i+1) {
			push(&sh, c[j].h)
		}
		if c[j].l == lowest(j-3, i+1) {
			push(&sl, c[j].l)
		}
		rng := x.h - x.l
		hammer := rng >= 1.2*atr && math.Min(x.o, x.c)-x.l >= 0.6*rng
		fire := func(kind int, level float64) {
			if i == n-1 {
				kinds, levels = append(kinds, kind), append(levels, level)
			}
		}
		wickStop := x.l - 0.1*atr

		// Breakout, then the retest.
		top := highest(i-48, i)
		switch {
		case lvl1 > 0 && i-lvlI <= 12 && x.l <= lvl1:
			fire(4, lvl1-atr)
			lvl1 = 0
		case x.c > top && prev <= top && x.v >= 1.5*av:
			lvl1, lvlI = top, i
		case i-lvlI > 12:
			lvl1 = 0
		}
		if hammer && x.l <= lowest(i-48, i) && x.v >= 1.5*av {
			fire(5, wickStop)
		}
		if hammer && x.l < sl[3] && x.c > sl[3] && x.l <= lowest(i-24, i) {
			fire(6, wickStop)
		}
		if sh[3] < sh[2] && sl[3] < sl[2] && x.c > sh[3] && prev <= sh[3] {
			fire(7, wickStop)
		}
		// A sweeping wick, then a change of character.
		if hammer && x.l < sl[3] && x.l <= lowest(i-24, i) {
			lvl4, lvl4I = x.l, i
		}
		if lvl4 > 0 && x.l < lvl4 {
			lvl4 = 0
		}
		if lvl4 > 0 && i-lvl4I <= 24 && i > lvl4I && sh[3] != 0 && x.c > sh[3] && prev <= sh[3] {
			fire(8, lvl4)
			lvl4 = 0
		}
	}
	return kinds, levels
}

// candidates are the setups that trigger on the latest candle.
func candidates(s *series) []Candidate {
	last := len(s.b) - 1
	var out []Candidate
	for _, side := range []int{1, -1} {
		for _, mode := range []int{0, 1} {
			out = append(out, forced(s, side, mode, last)...)
		}
	}
	for _, side := range []int{1, -1} {
		c, complete := quarterHours(s.b, side)
		if !complete {
			continue
		}
		kinds, levels := patterns(c)
		for k := range kinds {
			out = append(out, Candidate{last, kinds[k], side, float64(side) * levels[k]})
		}
	}
	return out
}
