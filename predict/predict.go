package predict

import (
	"math"
	"strings"
	"time"
)

/* ===============================
   Core Types
   =============================== */

type Bar struct {
	Time                   time.Time
	Open, High, Low, Close float64
	Volume                 float64
}

type Line struct{ M, B float64 }    // y = Mx + B
func (l Line) At(x float64) float64 { return l.M*x + l.B }

type Channel struct {
	Upper, Mid, Lower Line
	Strength          float64
	Note              string
}

type CandlePrediction struct {
	IdxAhead   int
	NextOpen   float64
	NextHigh   float64
	NextLow    float64
	NextClose  float64
	Bias       string
	Confidence float64
	NearBand   string // "upper", "lower", "mid", "none"
}

type ReversePlan struct {
	From    string
	To      string
	Why     string
	AtPrice float64
}

type PredictConfig struct {
	Horizon      int
	RegLookback  int
	ATRPeriod    int
	EMAFast      int
	EMASlow      int
	ClampATR     float64
	PivotLeft    int
	PivotRight   int
	BandTouchATR float64
}

/* ===============================
   Utility & Indicators
   =============================== */

func ema(vals []float64, period int) float64 {
	if len(vals) == 0 || period <= 1 {
		return math.NaN()
	}
	k := 2.0 / (float64(period) + 1)
	out := vals[0]
	for i := 1; i < len(vals); i++ {
		out = vals[i]*k + out*(1-k)
	}
	return out
}

func linReg(y []float64) (a, b float64) {
	n := float64(len(y))
	if n == 0 {
		return math.NaN(), math.NaN()
	}
	var sx, sy, sxx, sxy float64
	for i := 0; i < len(y); i++ {
		x := float64(i)
		sx += x
		sy += y[i]
		sxx += x * x
		sxy += x * y[i]
	}
	den := n*sxx - sx*sx
	if den == 0 {
		return y[0], 0
	}
	b = (n*sxy - sx*sy) / den
	a = (sy - b*sx) / n
	return
}

func trueRange(prevClose float64, b Bar) float64 {
	return math.Max(b.High-b.Low, math.Max(math.Abs(b.High-prevClose), math.Abs(b.Low-prevClose)))
}

func atr(bars []Bar, period int) float64 {
	if len(bars) < period+1 {
		return math.NaN()
	}
	trs := make([]float64, 0, period)
	for i := len(bars) - period; i < len(bars); i++ {
		trs = append(trs, trueRange(bars[i-1].Close, bars[i]))
	}
	return ema(trs, period)
}

func clamp(x, lo, hi float64) float64 {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

/* ===============================
   Pivot-based Trend Channel
   =============================== */

type pivot struct {
	X int
	Y float64
}

func lastPivotsHighLow(bars []Bar, left, right int) (highs, lows []pivot) {
	n := len(bars)
	isHigh := func(i int) bool {
		for j := i - left; j <= i+right; j++ {
			if j < 0 || j >= n {
				continue
			}
			if bars[j].High > bars[i].High {
				return false
			}
		}
		return true
	}
	isLow := func(i int) bool {
		for j := i - left; j <= i+right; j++ {
			if j < 0 || j >= n {
				continue
			}
			if bars[j].Low < bars[i].Low {
				return false
			}
		}
		return true
	}
	for i := n - 1 - right; i >= left; i-- {
		if isHigh(i) {
			highs = append(highs, pivot{X: i, Y: bars[i].High})
		}
		if isLow(i) {
			lows = append(lows, pivot{X: i, Y: bars[i].Low})
		}
		if len(highs) >= 4 && len(lows) >= 4 {
			break
		}
	}
	return
}

func lineFromTwo(p1, p2 pivot) Line {
	if p2.X == p1.X {
		return Line{0, p1.Y}
	}
	m := (p2.Y - p1.Y) / float64(p2.X-p1.X)
	b := p1.Y - m*float64(p1.X)
	return Line{M: m, B: b}
}

func fitChannel(bars []Bar, cfg PredictConfig) Channel {
	hs, ls := lastPivotsHighLow(bars, cfg.PivotLeft, cfg.PivotRight)
	var up, lo Line
	var strength float64
	note := "pivot+reg"

	if len(hs) >= 2 && len(ls) >= 2 {
		up = lineFromTwo(hs[1], hs[0])
		lo = lineFromTwo(ls[1], ls[0])
		par := 1.0 - math.Min(abs(up.M-lo.M)/math.Max(1e-6, abs(up.M)+abs(lo.M)), 1.0)
		strength = 0.4 + 0.6*par
	} else {
		win := cfg.RegLookback
		if win > len(bars) {
			win = len(bars)
		}
		start := len(bars) - win
		highs := make([]float64, win)
		lows := make([]float64, win)
		for i := 0; i < win; i++ {
			highs[i] = bars[start+i].High
			lows[i] = bars[start+i].Low
		}
		ah, mh := linReg(highs)
		al, ml := linReg(lows)
		up = Line{M: mh, B: ah}
		lo = Line{M: ml, B: al}
		strength = 0.5
		note = "regression"
	}

	mid := Line{M: (up.M + lo.M) / 2, B: (up.B + lo.B) / 2}
	return Channel{Upper: up, Lower: lo, Mid: mid, Strength: strength, Note: note}
}

/* ===============================
   One-Step & Multi-Step Forecasts
   =============================== */

func oneStepPredict(bars []Bar, cfg PredictConfig) CandlePrediction {
	win := cfg.RegLookback
	if win > len(bars) {
		win = len(bars)
	}
	start := len(bars) - win
	closes := make([]float64, win)
	highs := make([]float64, win)
	lows := make([]float64, win)
	for i := 0; i < win; i++ {
		closes[i] = bars[start+i].Close
		highs[i] = bars[start+i].High
		lows[i] = bars[start+i].Low
	}

	a, slope := linReg(closes)
	ch := fitChannel(bars, cfg)
	vol := atr(bars, cfg.ATRPeriod)
	last := bars[len(bars)-1]
	open := last.Close
	nextProj := a + slope*float64(len(closes))
	nextX := len(bars)
	chHigh := ch.Upper.At(float64(nextX))
	chLow := ch.Lower.At(float64(nextX))

	if !math.IsNaN(vol) && cfg.ClampATR > 0 {
		mid := (chHigh + chLow) / 2
		half := math.Min((chHigh-chLow)/2, cfg.ClampATR*vol*0.5)
		chHigh = mid + half
		chLow = mid - half
	}

	closeGuess := clamp(nextProj, chLow, chHigh)
	cFast := ema(closes, cfg.EMAFast)
	cSlow := ema(closes, cfg.EMASlow)
	bias := "neutral"
	if !math.IsNaN(cFast) && !math.IsNaN(cSlow) {
		if cFast > cSlow {
			bias = "long"
		}
		if cFast < cSlow {
			bias = "short"
		}
	}
	rng := 0.8
	if !math.IsNaN(vol) {
		rng *= vol
	}
	low := clamp(closeGuess-rng/2, chLow, closeGuess)
	high := clamp(closeGuess+rng/2, closeGuess, chHigh)

	near := "none"
	if abs(closeGuess-chHigh) <= cfg.BandTouchATR*vol {
		near = "upper"
	}
	if abs(closeGuess-chLow) <= cfg.BandTouchATR*vol {
		near = "lower"
	}
	if near == "none" {
		mid := ch.Mid.At(float64(nextX))
		if abs(closeGuess-mid) <= 0.25*cfg.BandTouchATR*vol {
			near = "mid"
		}
	}
	conf := confidenceFromSignals(bias, slope, vol, last, ch.Strength)
	return CandlePrediction{
		IdxAhead: 1, NextOpen: open, NextHigh: high, NextLow: low, NextClose: closeGuess,
		Bias: bias, Confidence: conf, NearBand: near,
	}
}

type MultiForecast struct {
	Preds    []CandlePrediction
	Channels []Channel
	Plan     []ReversePlan
}

func PredictN(bars []Bar, cfg PredictConfig, currentPos string) (MultiForecast, error) {
	if cfg.Horizon <= 0 {
		cfg.Horizon = 5
	}
	series := append([]Bar{}, bars...)
	out := MultiForecast{Preds: make([]CandlePrediction, 0, cfg.Horizon)}
	chans := make([]Channel, 0, cfg.Horizon)
	pos := normalize(currentPos)
	plans := []ReversePlan{}

	for step := 1; step <= cfg.Horizon; step++ {
		ch := fitChannel(series, cfg)
		chans = append(chans, ch)
		p := oneStepPredict(series, cfg)
		p.IdxAhead = step
		out.Preds = append(out.Preds, p)

		nextX := len(series)
		upper := ch.Upper.At(float64(nextX))
		lower := ch.Lower.At(float64(nextX))
		mid := ch.Mid.At(float64(nextX))
		want := pos
		reason := ""
		price := p.NextClose

		switch pos {
		case "flat":
			if p.NearBand == "lower" && p.Bias == "long" {
				want = "long"
				reason = "rebound lower band"
			}
			if p.NearBand == "upper" && p.Bias == "short" {
				want = "short"
				reason = "rebound upper band"
			}
			if p.NearBand == "mid" {
				if p.Bias == "long" {
					want = "long"
					reason = "midline cross up"
				}
				if p.Bias == "short" {
					want = "short"
					reason = "midline cross down"
				}
			}
		case "long":
			if price >= upper {
				want = "short"
				reason = "upper band breach"
			}
			if price < mid && p.Bias == "short" && p.Confidence >= 0.55 {
				want = "short"
				reason = "midline loss bearish"
			}
		case "short":
			if price <= lower {
				want = "long"
				reason = "lower band breach"
			}
			if price > mid && p.Bias == "long" && p.Confidence >= 0.55 {
				want = "long"
				reason = "midline loss bullish"
			}
		}
		if want != pos {
			plans = append(plans, ReversePlan{From: pos, To: want, Why: reason, AtPrice: price})
			pos = want
		}

		series = append(series, Bar{
			Time: series[len(series)-1].Time.Add(time.Minute),
			Open: p.NextOpen, High: p.NextHigh, Low: p.NextLow, Close: p.NextClose,
			Volume: series[len(series)-1].Volume,
		})
	}

	out.Channels = chans
	out.Plan = plans
	return out, nil
}

/* ===============================
   Helpers
   =============================== */

func confidenceFromSignals(bias string, slope, atrVal float64, last Bar, chStrength float64) float64 {
	if math.IsNaN(atrVal) || atrVal == 0 {
		return 0.35
	}
	sgn := 0.0
	if bias == "long" {
		sgn = 1
	} else if bias == "short" {
		sgn = -1
	}
	dir := sgn * math.Copysign(1, slope)
	agree := 0.5 * (dir + 1)
	nSlope := math.Min(abs(slope)/(atrVal*0.5), 1.0)
	body := abs(last.Close-last.Open) / math.Max(1e-6, last.High-last.Low)
	conf := 0.2*agree + 0.45*nSlope + 0.35*math.Min(body, 1.0)
	conf = math.Min(0.9, math.Max(0.15, conf*(0.7+0.3*chStrength)))
	return conf
}

func normalize(s string) string {
	switch strings.ToLower(s) {
	case "long":
		return "long"
	case "short":
		return "short"
	default:
		return "flat"
	}
}

// TrueRange is the exported true-range calculation.
func TrueRange(prevClose float64, b Bar) float64 { return trueRange(prevClose, b) }
