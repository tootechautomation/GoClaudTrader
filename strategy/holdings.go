package strategy

import "math"

// Settings for long-term holdings. Several look-back periods are averaged so that no single
// one decides, and a calmer coin is given more room than a wild one.
var holdLookbacks = []int{14, 28, 56, 112}

const (
	holdVolDays   = 30
	holdTargetVol = 0.30 // yearly volatility each holding is scaled toward
	holdScale     = 1.5
)

// HoldDays is how many daily closes HoldWeight needs.
const HoldDays = 113

// Holding is the suggested long-term position in one coin.
type Holding struct {
	Momentum   float64 // -1 to 1: the share of look-back periods that are up, less those down
	Volatility float64 // yearly
	Weight     float64 // share of the long-term account, 0 or more
}

// HoldWeight works out a coin's share of a long-only account spread over n coins, from its
// daily closes, oldest first. It returns false with too little history.
func HoldWeight(closes []float64, n int) (Holding, bool) {
	last := len(closes) - 1
	if len(closes) < HoldDays || n <= 0 {
		return Holding{}, false
	}
	var h Holding
	for _, l := range holdLookbacks {
		if closes[last] > closes[last-l] {
			h.Momentum++
		} else {
			h.Momentum--
		}
	}
	h.Momentum /= float64(len(holdLookbacks))
	sum := 0.0
	for i := last - holdVolDays + 1; i <= last; i++ {
		r := math.Log(closes[i] / closes[i-1])
		sum += r * r
	}
	h.Volatility = math.Sqrt(sum / holdVolDays * 365)
	if h.Volatility > 0 && h.Momentum > 0 {
		h.Weight = math.Min(1, h.Momentum*holdTargetVol/h.Volatility) * holdScale / float64(n)
	}
	return h, true
}
