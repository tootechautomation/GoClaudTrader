package strategy

import "time"

// Guide is a longer-term trendline, drawn on every chart timeframe.
type Guide struct {
	Name       string // e.g. "D res" for daily resistance
	Resistance bool
	Span       string                  // "8h", "D" or "W"
	At         func(time.Time) float64 // the line's price at a time
}
