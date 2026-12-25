package strategy

import (
	"math"

	"trendtraderv2025/m/v2/predict"
)

// ChopThreshold is the band-width/ATR ratio below which the strategy stands aside.
const ChopThreshold = 1.2

func (p Params) predictConfig() predict.PredictConfig {
	return predict.PredictConfig{
		Horizon:      p.Horizon,
		RegLookback:  p.RegLookback,
		ATRPeriod:    p.ATRPeriod,
		EMAFast:      p.EMAFast,
		EMASlow:      p.EMASlow,
		ClampATR:     p.ClampATR,
		PivotLeft:    p.PivotLeft,
		PivotRight:   p.PivotRight,
		BandTouchATR: p.BandTouchATR,
	}
}

// Decide holds the strategy's entry and reversal rules. Given the current
// position and the next-bar forecast it returns the position to move to and why,
// or to == "" when nothing should change. ReverseAtTrend and the live monitor
// both use it, so a backtest and a posted trade idea follow the same rules.
func Decide(pos string, pred predict.CandlePrediction, upper, lower, mid, midConf float64) (to, why string) {
	switch pos {
	case "flat":
		switch {
		case pred.NearBand == "lower" && pred.Bias == "long" && pred.Confidence >= 0.5:
			return "long", "enter lower-band rebound"
		case pred.NearBand == "upper" && pred.Bias == "short" && pred.Confidence >= 0.5:
			return "short", "enter upper-band rebound"
		case pred.NearBand == "mid" && pred.Confidence >= midConf && pred.Bias == "long":
			return "long", "enter midline cross up"
		case pred.NearBand == "mid" && pred.Confidence >= midConf && pred.Bias == "short":
			return "short", "enter midline cross down"
		}
	case "long":
		switch {
		case pred.NextClose >= upper:
			return "short", "reverse upper-band breach"
		case pred.NextClose < mid && pred.Bias == "short" && pred.Confidence >= midConf*0.9:
			return "short", "reverse midline bearish"
		}
	case "short":
		switch {
		case pred.NextClose <= lower:
			return "long", "reverse lower-band breach"
		case pred.NextClose > mid && pred.Bias == "long" && pred.Confidence >= midConf*0.9:
			return "long", "reverse midline bullish (relaxed)"
		}
	}
	return "", ""
}

// Evaluation is the strategy's read of the market at the latest closed bar.
type Evaluation struct {
	Bias       string  // "long", "short" or "neutral"
	Confidence float64 // 0..1
	NearBand   string
	Upper      float64
	Lower      float64
	Mid        float64
	ATR        float64
	ChopIndex  float64
	Choppy     bool   // true when ChopIndex is below ChopThreshold: no action is taken
	To         string // position to move to; "" means no change
	Why        string
}

// Evaluate runs the forecast, chop filter and decision rules on the closed bars.
// It returns false if there is not yet enough data to form a view.
func Evaluate(bars []Bar, p Params, pos string) (Evaluation, bool) {
	if len(bars) < 60 {
		return Evaluation{}, false
	}
	series := toPredictBars(bars)
	mf, err := predict.PredictN(series, p.predictConfig(), pos)
	if err != nil || len(mf.Preds) == 0 {
		return Evaluation{}, false
	}
	pred, ch := mf.Preds[0], mf.Channels[0]
	nextX := float64(len(series))
	ev := Evaluation{
		Bias:       pred.Bias,
		Confidence: pred.Confidence,
		NearBand:   pred.NearBand,
		Upper:      ch.Upper.At(nextX),
		Lower:      ch.Lower.At(nextX),
		Mid:        ch.Mid.At(nextX),
		ATR:        ComputeATR(series, p.ATRPeriod),
	}
	ev.ChopIndex = computeChopIndex(ev.Upper, ev.Lower, ev.ATR)
	ev.Choppy = ev.ChopIndex < ChopThreshold
	if !ev.Choppy {
		ev.To, ev.Why = Decide(pos, pred, ev.Upper, ev.Lower, ev.Mid, p.MidlineFlipConfidence)
	}
	return ev, true
}

// Levels is a complete trade plan around an entry price.
type Levels struct {
	Stop       float64
	Target     float64
	RiskReward float64 // reward divided by risk
}

// StopMultiplier returns the volatility-adaptive ATR multiple for the stop,
// ranking current ATR against the last 100 bars via DynamicATRStop.
func StopMultiplier(bars []Bar, atrPeriod int, atr, baseMult float64) float64 {
	const window = 100
	series := toPredictBars(bars)
	start := len(series) - window
	if start < 1 {
		start = 1
	}
	atrs := make([]float64, 0, window)
	for j := start; j < len(series); j++ {
		lo := j - atrPeriod - 1
		if lo < 0 {
			lo = 0
		}
		if v := ComputeATR(series[lo:j], atrPeriod); v > 0 {
			atrs = append(atrs, v)
		}
	}
	return DynamicATRStop(atr, atrs, baseMult, 1.8, 4.0)
}

// PlanLevels turns a signal into stop and target prices.
//
// Stop:   entry -/+ stopDistance (an ATR multiple from StopMultiplier).
// Target: the opposite side of the trend channel, which is where the strategy
// expects price to go, limited so that reward/risk stays in [minRR, maxRR].
//
// It returns false if the levels would be meaningless (no volatility, or a stop
// at or below zero).
func PlanLevels(side string, entry, stopDistance, upper, lower, minRR, maxRR float64) (Levels, bool) {
	if stopDistance <= 0 || entry <= 0 || math.IsNaN(stopDistance) {
		return Levels{}, false
	}
	var reward float64
	switch side {
	case "long":
		reward = upper - entry
	case "short":
		reward = entry - lower
	default:
		return Levels{}, false
	}
	rr := reward / stopDistance
	if math.IsNaN(rr) || rr < minRR {
		rr = minRR
	}
	if rr > maxRR {
		rr = maxRR
	}
	d := dirSign(side)
	l := Levels{
		Stop:       entry - d*stopDistance,
		Target:     entry + d*rr*stopDistance,
		RiskReward: rr,
	}
	if l.Stop <= 0 || l.Target <= 0 {
		return Levels{}, false
	}
	return l, true
}
