package utils

import (
	"fmt"
)

// ATR-based dynamic stop
func CalcATRStop(entry, atr, mult float64, side string) float64 {
	stop := atr * mult
	if side == "long" {
		return entry - stop
	}
	return entry + stop
}

// Trailing stop to protect profits
func CalcTrailingStop(entry, maxGain float64, pct float64, side string) float64 {
	if side == "long" {
		return entry + (maxGain * (1 - pct))
	}
	return entry - (maxGain * (1 - pct))
}

// Session drawdown guard
func CheckSessionDrawdown(current, start, maxLoss float64) (bool, string) {
	if maxLoss == 0 { // no limit configured
		return false, ""
	}

	// 🔒 New protection — ignore negative loss values if feature disabled
	if maxLoss >= 0 {
		return false, ""
	}

	pnl := current - start
	if pnl <= maxLoss {
		msg := fmt.Sprintf("daily loss limit hit (%.2f ≤ %.2f)", pnl, maxLoss)
		return true, msg
	}
	return false, ""
}
