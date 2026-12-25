package strategy

// DynamicATRStop calculates a volatility-adaptive ATR stop multiplier.
// It widens the stop during volatile regimes and tightens it when quiet.
//
// Inputs:
//
//	currentATR = latest ATR value
//	atrWindow  = slice of recent ATR values (e.g., past 100 bars)
//	baseMult   = your normal ATR multiple (e.g., 2.0)
//	minMult    = tightest allowed multiple (e.g., 1.8)
//	maxMult    = widest allowed multiple (e.g., 4.0)
//
// Output: adjusted multiplier (float64)
func DynamicATRStop(currentATR float64, atrWindow []float64, baseMult, minMult, maxMult float64) float64 {
	if len(atrWindow) == 0 || currentATR <= 0 {
		return baseMult
	}

	// --- compute percentile rank of current ATR within recent window ---
	less := 0
	for _, a := range atrWindow {
		if a <= currentATR {
			less++
		}
	}
	rank := float64(less) / float64(len(atrWindow)) // 0.0–1.0

	// --- adjust multiplier based on volatility rank ---
	// e.g., quiet market (rank=0.1) → near minMult
	//       volatile (rank=0.9)     → near maxMult
	scale := minMult + (maxMult-minMult)*rank

	// blend with baseMult for smoother transitions
	alpha := 0.5 // 0.0=use baseMult, 1.0=use pure adaptive
	adj := baseMult*(1-alpha) + scale*alpha

	if adj < minMult {
		adj = minMult
	}
	if adj > maxMult {
		adj = maxMult
	}
	return adj
}
