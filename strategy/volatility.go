package strategy

import "math"

const (
	volShortDays = 30
	volLongDays  = 90
	calmBelow    = 0.85
	wildAbove    = 1.15
)

// VolatilityDays is how many daily closes VolatilityState needs.
const VolatilityDays = volLongDays + 1

// VolatilityState compares the last 30 days' daily moves with the last 90 days': "calm" when
// they are clearly smaller, "wild" when clearly larger, "normal" between. It returns ""
// with too little history. Breakouts did better when the market had been calming down.
func VolatilityState(closes []float64) (state string, ratio float64) {
	if len(closes) < VolatilityDays {
		return "", 0
	}
	size := func(n int) float64 {
		sum := 0.0
		for i := len(closes) - n; i < len(closes); i++ {
			r := math.Log(closes[i] / closes[i-1])
			sum += r * r
		}
		return math.Sqrt(sum / float64(n))
	}
	long := size(volLongDays)
	if long == 0 {
		return "normal", 1
	}
	ratio = size(volShortDays) / long
	switch {
	case ratio < calmBelow:
		return "calm", ratio
	case ratio > wildAbove:
		return "wild", ratio
	}
	return "normal", ratio
}
