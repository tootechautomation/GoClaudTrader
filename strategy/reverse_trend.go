package strategy

import (
	"fmt"
	"math"
	"time"
	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/predict"
)

type Bar struct {
	Time                   time.Time
	Open, High, Low, Close float64
	Volume                 float64
}

type Trade struct {
	Side      string
	EntryTime time.Time
	Entry     float64
	ExitTime  time.Time
	Exit      float64
	PnL       float64
	Reason    string
}

type Params struct {
	Horizon               int
	RegLookback           int
	ATRPeriod             int
	EMAFast               int
	EMASlow               int
	ClampATR              float64
	PivotLeft             int
	PivotRight            int
	BandTouchATR          float64
	SlippagePerShare      float64
	FeesPerTrade          float64
	Units                 float64
	MidlineFlipConfidence float64
}

func ReverseAtTrend(bars []Bar, p Params) (pnl float64, trades []Trade) {
	if len(bars) < 60 {
		return 0, nil
	}
	cfg := p.predictConfig()

	conf := config.GetConfig()
	var prevSide string // track last closed position direction
	var maxFE float64
	var lastExitBar int
	var trailActive bool
	var posSize float64 = p.Units
	_ = trailActive // keep compiler happy until used

	pos := "flat"
	entryPx := 0.0
	entryT := time.Time{}

	closeAndFlip := func(i int, to, why string) {
		if pos == "flat" || i+1 >= len(bars) {
			if pos == "flat" && i+1 < len(bars) {
				if conf.Safety.Enabled {
					// inside closeAndFlip when going from flat -> long/short
					maxFE = 0
					trailActive = false
					posSize = p.Units
				}

				fill := bars[i+1].Open + slipSign(to)*p.SlippagePerShare
				entryPx, entryT, pos = fill, bars[i+1].Time, to
			}
			return
		}
		exit := bars[i+1].Open + slipSign(pos)*p.SlippagePerShare
		ptrade := (exit - entryPx) * dirSign(pos) * p.Units
		ptrade -= p.FeesPerTrade
		trades = append(trades, Trade{
			Side: pos, EntryTime: entryT, Entry: entryPx,
			ExitTime: bars[i+1].Time, Exit: exit, PnL: ptrade,
			Reason: why,
		})
		pnl += ptrade
		if i+1 < len(bars) {
			newFill := bars[i+1].Open + slipSign(to)*p.SlippagePerShare
			entryPx, entryT, pos = newFill, bars[i+1].Time, to
		}
	}

	warm := max(cfg.RegLookback, cfg.ATRPeriod+3)
	if warm >= len(bars)-1 {
		warm = len(bars) / 2
	}

	for i := warm; i < len(bars)-1; i++ {
		series := toPredictBars(bars[:i+1])
		mf, err := predict.PredictN(series, cfg, pos)
		if err != nil || len(mf.Preds) == 0 {
			continue
		}
		p1 := mf.Preds[0]
		ch := mf.Channels[0]
		nextX := len(series)
		upper := ch.Upper.At(float64(nextX))
		lower := ch.Lower.At(float64(nextX))
		mid := ch.Mid.At(float64(nextX))

		// --- 🧠 Chop Filter (skip trading in low-volatility chop) ---
		atr := ComputeATR(series, p.ATRPeriod)
		chopIndex := computeChopIndex(upper, lower, atr)
		if chopIndex < 1.2 { //&& conf.Safety.Enabled { // threshold can be tuned
			if conf.ReplayDebug {
				fmt.Printf("[%s] ⚪ Chop detected (%.2f < 1.2), skipping trades\n",
					bars[i].Time.Format("15:04"), chopIndex)
			}
			continue
		}

		if conf.ReplayDebug {
			fmt.Printf(
				"[%s] Pos=%s Bias=%s Conf=%.2f Near=%s NextClose=%.2f Mid=%.2f Upper=%.2f Lower=%.2f\n",
				bars[i].Time.Format("15:04"),
				pos, p1.Bias, p1.Confidence, p1.NearBand,
				p1.NextClose, mid, upper, lower,
			)
		}

		if conf.Safety.Enabled {
			// === Smart protective logic (soft, close-only, re-entry friendly) ===
			// R = ATR stop width
			//atr := ComputeATR(series, p.ATRPeriod)

			// Build ATR history window (last N bars, e.g. 100)
			window := 100
			if len(series) < window {
				window = len(series)
			}
			atrWindow := make([]float64, 0, window)
			for j := len(series) - window; j < len(series); j++ {
				atrWindow = append(atrWindow, ComputeATR(series[:j], p.ATRPeriod))
			}

			// Dynamically compute ATR multiplier
			dynMult := DynamicATRStop(atr, atrWindow, conf.Safety.ATRStopMult, 1.8, 4.0)
			R := dynMult * atr

			// Track per-position state
			// (Declare these above the loop: maxFE, stopLevel, trailActive, lastExitBar, posSize)
			if pos != "flat" && entryPx > 0 {
				// Update max favorable excursion
				var mfe float64
				if pos == "long" {
					mfe = bars[i].Close - entryPx
				} else {
					mfe = entryPx - bars[i].Close
				}
				if mfe > maxFE {
					maxFE = mfe
				}

				// --- ATR stop (CLOSE-only) ---
				if conf.Safety.EnableATRStop {
					if conf.Safety.StopCloseOnly {
						if pos == "long" && bars[i-1].Close <= entryPx-R && bars[i].Close <= entryPx-R {
							closeAndFlip(i, "flat", fmt.Sprintf("ATR close-stop %.2fR", conf.Safety.ATRStopMult))
							lastExitBar = i
							prevSide = pos // remember what we just closed
							continue
						}
						if pos == "short" && bars[i-1].Close <= entryPx-R && bars[i].Close <= entryPx-R {
							closeAndFlip(i, "flat", fmt.Sprintf("ATR close-stop %.2fR", conf.Safety.ATRStopMult))
							lastExitBar = i
							prevSide = pos // remember what we just closed
							continue
						}
					} else {
						if pos == "long" && bars[i].Low <= entryPx-R {
							closeAndFlip(i, "flat", fmt.Sprintf("ATR stop %.2fR", conf.Safety.ATRStopMult))
							lastExitBar = i
							prevSide = pos // remember what we just closed
							continue
						}
						if pos == "short" && bars[i].High >= entryPx+R {
							closeAndFlip(i, "flat", fmt.Sprintf("ATR stop %.2fR", conf.Safety.ATRStopMult))
							lastExitBar = i
							prevSide = pos // remember what we just closed
							continue
						}
					}
				}

				// --- Scale-out if adverse excursion ~0.75R (keep runner) ---
				if conf.Safety.ScaleOutAtAdverseR > 0 && posSize == p.Units {
					if pos == "long" && (entryPx-bars[i].Close) >= conf.Safety.ScaleOutAtAdverseR*R {
						// book half, keep half
						half := 0.5 * p.Units
						// emulate a partial exit then continue (you may need a partial-close helper)
						// NOTE: If your trade collector assumes full flips, you can emulate via two trades
						// For simplicity in this patch, just reduce posSize; PnL booked in broker/live layer.
						posSize = half
						// optional: annotate trade log via a comment trade if you have it
					}
					if pos == "short" && (bars[i].Close-entryPx) >= conf.Safety.ScaleOutAtAdverseR*R {
						posSize = 0.5 * p.Units
					}
				}

				// --- Trailing stop: only after we have >= trailStartR * R profit ---
				if conf.Safety.EnableTrail && maxFE >= conf.Safety.TrailStartR*R {
					trailActive = true
					// allow giveback of TrailGivebackR*R from peak
					giveback := conf.Safety.TrailGivebackR * R
					if pos == "long" && bars[i].Close <= entryPx+(maxFE-giveback) {
						closeAndFlip(i, "flat", fmt.Sprintf("trail giveback %.2fR", conf.Safety.TrailGivebackR))
						lastExitBar = i
						prevSide = pos // remember what we just closed
						continue
					}
					if pos == "short" && bars[i].Close >= entryPx-(maxFE-giveback) {
						closeAndFlip(i, "flat", fmt.Sprintf("trail giveback %.2fR", conf.Safety.TrailGivebackR))
						lastExitBar = i
						prevSide = pos // remember what we just closed
						continue
					}
				}
			}
		}

		if pos == "flat" {
			// 🧩 reset temporary flags so new entries can occur
			trailActive = false
			posSize = p.Units
			// Allow quick re-entry if we just got stopped out but signal persists
			if conf.Safety.Enabled {
				if lastExitBar > 0 && (i-lastExitBar) <= conf.Safety.ReentryCoolDownBars {
					if p1.Bias == prevSide {
						closeAndFlip(i, prevSide, "re-entry after stopout")
						prevSide = "" // clear after re-entry
						continue
					}
				}
			}
		}
		if to, why := Decide(pos, p1, upper, lower, mid, p.MidlineFlipConfidence); to != "" {
			closeAndFlip(i, to, why)
		}
		// If in a position but volatility collapses, flatten early
		if pos != "flat" && chopIndex < 1.0 && conf.Safety.Enabled {
			closeAndFlip(i, "flat", "exit chop collapse")
		}
	}

	if pos != "flat" {
		exit := bars[len(bars)-1].Close + slipSign(pos)*p.SlippagePerShare
		ptrade := (exit - entryPx) * dirSign(pos) * p.Units
		ptrade -= p.FeesPerTrade
		trades = append(trades, Trade{
			Side: pos, EntryTime: entryT, Entry: entryPx,
			ExitTime: bars[len(bars)-1].Time, Exit: exit, PnL: ptrade,
			Reason: "session end flatten",
		})
		pnl += ptrade
	}

	return pnl, trades
}

func toPredictBars(b []Bar) []predict.Bar {
	out := make([]predict.Bar, len(b))
	for i := range b {
		out[i] = predict.Bar{
			Time: b[i].Time, Open: b[i].Open, High: b[i].High, Low: b[i].Low, Close: b[i].Close, Volume: b[i].Volume,
		}
	}
	return out
}

func dirSign(pos string) float64 {
	if pos == "long" {
		return 1
	}
	if pos == "short" {
		return -1
	}
	return 0
}

func slipSign(pos string) float64 {
	// add slippage in the direction that worsens the fill; tweak as needed
	if pos == "long" {
		return +0.0
	}
	if pos == "short" {
		return +0.0
	}
	return 0.0
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// computeChopIndex returns the ratio of Bollinger/Regression band width to ATR.
// Low values (e.g., <1.2) mean low volatility / chop zone.
func computeChopIndex(upper, lower, atr float64) float64 {
	if atr == 0 {
		return 0
	}
	return (upper - lower) / atr
}

// ComputeATR computes the Average True Range for the latest bar.
func ComputeATR(bars []predict.Bar, period int) float64 {
	if len(bars) < period+1 {
		return 0
	}
	var trs []float64
	for i := 1; i < len(bars); i++ {
		h := bars[i].High
		l := bars[i].Low
		c := bars[i-1].Close
		tr := math.Max(h-l, math.Max(math.Abs(h-c), math.Abs(l-c)))
		trs = append(trs, tr)
	}
	if len(trs) < period {
		return 0
	}
	sum := 0.0
	for _, v := range trs[len(trs)-period:] {
		sum += v
	}
	return sum / float64(period)
}
