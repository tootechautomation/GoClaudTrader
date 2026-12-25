package strategy

import "fmt"

// TestPriceSensitivity runs the same strategy logic with small ±Δ offsets
// and reports if a signal changes (useful for robustness validation).
func TestPriceSensitivity(bars []Bar, params Params, delta float64) {
	if len(bars) < 60 {
		return
	}
	baseBars := append([]Bar(nil), bars...)
	last := len(baseBars) - 1

	// create clones
	up := append([]Bar(nil), baseBars...)
	down := append([]Bar(nil), baseBars...)

	up[last].Close += delta
	down[last].Close -= delta

	_, baseTrades := ReverseAtTrend(baseBars, params)
	_, upTrades := ReverseAtTrend(up, params)
	_, downTrades := ReverseAtTrend(down, params)

	baseSide, upSide, downSide := "flat", "flat", "flat"
	if len(baseTrades) > 0 {
		baseSide = baseTrades[len(baseTrades)-1].Side
	}
	if len(upTrades) > 0 {
		upSide = upTrades[len(upTrades)-1].Side
	}
	if len(downTrades) > 0 {
		downSide = downTrades[len(downTrades)-1].Side
	}

	if baseSide != upSide || baseSide != downSide {
		fmt.Printf("⚠️ Sensitivity: base=%s up=%.2f→%s down=%.2f→%s\n",
			baseSide,
			baseBars[last].Close+delta, upSide,
			baseBars[last].Close-delta, downSide,
		)
	}
}
