package strategy

import (
	"fmt"
	"math"
	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/predict"
)

// BufferOpts controls how aggressive the pre-trigger is.
type BufferOpts struct {
	Enabled         bool    // gate on/off
	MinBars         int     // minimum bars before using buffer
	MinChopIndex    float64 // same concept you use: (bandWidth / ATR)
	ConfidenceRelax float64 // how much to relax midline confidence for PRE bar (e.g. 0.05)
	MarginATR       float64 // how close current price must be to band/midline in ATR units (e.g. 0.25)
	CheckReversals  bool    // also allow previous-bar reversal logic (upper/lower breach)
	CloseOnly       bool    // only consider previous CLOSED bar (we do; this stays here for clarity)
}

// BufferedPreTrigger attempts an early flip using the PREVIOUS candle that already met the
// normal ReverseAtTrend entry/reversal conditions. It returns (side, reason, ok).
//
// side:   "long" | "short" (target position) when ok = true
// reason: taggable reason string with "[buffer]" markers
// ok:     true if a buffered action is suggested
func BufferedPreTrigger(bars []Bar, p Params, currentPos string, opts BufferOpts) (string, string, bool) {
	if !opts.Enabled {
		return "", "", false
	}
	if len(bars) < opts.MinBars {
		return "", "", false
	}
	n := len(bars)
	if n < 2 {
		return "", "", false
	}

	cfg := p.predictConfig()
	conf := config.GetConfig()

	prevSeries := toPredictBars(bars[:n-1]) // up to prev closed bar
	mfPrev, errPrev := predict.PredictN(prevSeries, cfg, currentPos)
	if errPrev != nil || len(mfPrev.Preds) == 0 {
		return "", "", false
	}
	pPrev := mfPrev.Preds[0]
	chPrev := mfPrev.Channels[0]
	nextXPrev := float64(len(prevSeries))
	upperPrev := chPrev.Upper.At(nextXPrev)
	lowerPrev := chPrev.Lower.At(nextXPrev)
	midPrev := chPrev.Mid.At(nextXPrev)

	atrPrev := ComputeATR(prevSeries, p.ATRPeriod)
	chopIdxPrev := computeChopIndex(upperPrev, lowerPrev, atrPrev)

	// allow slightly choppy conditions early
	if chopIdxPrev < opts.MinChopIndex*0.8 {
		if conf.ReplayDebug {
			fmt.Printf("[%s] [buffer] skip: chop %.2f < %.2f\n",
				bars[n-2].Time.Format("15:04"), chopIdxPrev, opts.MinChopIndex*0.8)
		}
		return "", "", false
	}

	prevEntryLong := (pPrev.NearBand == "lower" && pPrev.Bias == "long" && pPrev.Confidence >= 0.45) ||
		(pPrev.NearBand == "mid" && pPrev.Bias == "long" && pPrev.Confidence >= (p.MidlineFlipConfidence-opts.ConfidenceRelax*1.5))

	prevEntryShort := (pPrev.NearBand == "upper" && pPrev.Bias == "short" && pPrev.Confidence >= 0.45) ||
		(pPrev.NearBand == "mid" && pPrev.Bias == "short" && pPrev.Confidence >= (p.MidlineFlipConfidence-opts.ConfidenceRelax*1.5))

	prevReverseShort := (pPrev.NextClose >= upperPrev) ||
		(pPrev.NextClose < midPrev && pPrev.Bias == "short" && pPrev.Confidence >= (p.MidlineFlipConfidence*0.8))

	prevReverseLong := (pPrev.NextClose <= lowerPrev) ||
		(pPrev.NextClose > midPrev && pPrev.Bias == "long" && pPrev.Confidence >= (p.MidlineFlipConfidence*0.8))

	curClose := bars[n-1].Close
	marginOK := func(target float64) bool {
		if atrPrev == 0 {
			return true
		}
		distATR := math.Abs(curClose-target) / atrPrev
		return distATR <= opts.MarginATR*1.5 // allow 50% wider margin
	}

	switch currentPos {
	case "flat", "":
		if prevEntryLong && marginOK(midPrev) {
			return "long", "[buffer] prev-candle early long", true
		}
		if prevEntryShort && marginOK(midPrev) {
			return "short", "[buffer] prev-candle early short", true
		}
	case "long":
		if opts.CheckReversals && prevReverseShort && marginOK(midPrev) {
			return "short", "[buffer] prev-candle early reversal→short", true
		}
	case "short":
		if opts.CheckReversals && prevReverseLong && marginOK(midPrev) {
			return "long", "[buffer] prev-candle early reversal→long", true
		}
	}

	return "", "", false
}
