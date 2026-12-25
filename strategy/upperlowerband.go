package strategy

// Return the most recent upper/lower band values if available
func LastUpperBand(bars []Bar) float64 {
	if len(bars) == 0 {
		return 0
	}
	last := bars[len(bars)-1]
	return last.High // or replace with your actual upper band series
}

func LastLowerBand(bars []Bar) float64 {
	if len(bars) == 0 {
		return 0
	}
	last := bars[len(bars)-1]
	return last.Low // or replace with your actual lower band series
}
