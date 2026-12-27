package edge

import "math"

const (
	barSec = 300 // the setups are read from 5-minute candles
	day    = 288
	week   = 7 * day
	need   = 15000 // candles needed before a setup can be scored: the 50-day change and more
)

// Bar is one 5-minute candle with what the derivatives market did during it.
type Bar struct {
	T          int64 // when it closed, unix seconds
	O, H, L, C float64
	V          float64
	Buy        float64 // volume bought at market, in the same units as V
	OI         float64 // open interest at the close; 0 = unknown
}

// series holds running sums so that any window can be averaged at once.
type series struct {
	b             []Bar
	v, delta, rng []float64 // cumulative: volume, buys minus sells, high-low
	buy           []float64
	sq            []float64 // cumulative squared one-hour returns
}

func newSeries(b []Bar) *series {
	n := len(b) + 1
	s := &series{b: b, v: make([]float64, n), delta: make([]float64, n), rng: make([]float64, n), buy: make([]float64, n), sq: make([]float64, n)}
	for i, x := range b {
		r := s.ago(i, 12)
		if math.IsNaN(r) {
			r = 0
		}
		s.v[i+1] = s.v[i] + x.V
		s.buy[i+1] = s.buy[i] + x.Buy
		s.delta[i+1] = s.delta[i] + 2*x.Buy - x.V
		s.rng[i+1] = s.rng[i] + x.H - x.L
		s.sq[i+1] = s.sq[i] + r*r
	}
	return s
}

// ago is the change in close over n candles, 0 if there aren't enough.
func (s *series) ago(i, n int) float64 {
	if i < n {
		return 0
	}
	return s.b[i].C/s.b[i-n].C - 1
}

func window(cum []float64, i, n int) float64 {
	if i+1 < n {
		return math.NaN()
	}
	return cum[i+1] - cum[i+1-n]
}

// z is the last hour's move against what an hour normally does, over the week before.
func (s *series) z(i int) float64 {
	if i < week {
		return 0
	}
	sd := math.Sqrt((s.sq[i] - s.sq[i-week]) / week)
	if sd == 0 {
		return 0
	}
	return s.ago(i, 12) / sd
}

// relVolume is the last hour's volume against an average hour of the week before.
func (s *series) relVolume(i int) float64 {
	if i < week {
		return 0
	}
	usual := (s.v[i] - s.v[i-week]) / week * 12
	if usual == 0 {
		return 0
	}
	return window(s.v, i, 12) / usual
}

func (s *series) oiChange(i, n int) float64 {
	if i < n || s.b[i].OI <= 0 || s.b[i-n].OI <= 0 {
		return math.NaN()
	}
	return s.b[i].OI/s.b[i-n].OI - 1
}

// extremes are the highest high and lowest low of the n candles ending at i.
func (s *series) extremes(i, n int) (hi, lo float64) {
	hi, lo = math.Inf(-1), math.Inf(1)
	for _, x := range s.b[max(i-n+1, 0) : i+1] {
		hi, lo = math.Max(hi, x.H), math.Min(lo, x.L)
	}
	return hi, lo
}

func (s *series) mean(i, n int) float64 {
	sum := 0.0
	for _, x := range s.b[max(i-n+1, 0) : i+1] {
		sum += x.C
	}
	return sum / float64(min(n, i+1))
}
