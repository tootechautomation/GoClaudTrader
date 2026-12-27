package strategy

// SwingSpan is how many candles on each side a swing high or low must beat.
const SwingSpan = 5

// lineReach is how far back a trendline's earlier point may be for the breakout to use it.
const lineReach = 100

// Trendline joins the last two swing highs, or the last two swing lows.
type Trendline struct {
	From         int     // index of the earlier swing point
	Price, Slope float64 // its price, and the change per candle
}

// At is the line's price at a candle.
func (t Trendline) At(i int) float64 { return t.Price + t.Slope*float64(i-t.From) }

// lineSwings lists the candles that are swing highs, or lows, newest first. A swing point
// only counts once SwingSpan candles have followed it.
func lineSwings(bars []Bar, high bool) []int {
	at := func(i int) float64 {
		if high {
			return bars[i].High
		}
		return -bars[i].Low
	}
	var found []int
	for i := len(bars) - 1 - SwingSpan; i >= SwingSpan; i-- {
		swing := true
		for j := i - SwingSpan; j <= i+SwingSpan; j++ {
			// a tie goes to the earlier candle, so a flat top counts once
			if j != i && (at(j) > at(i) || j < i && at(j) == at(i)) {
				swing = false
				break
			}
		}
		if swing {
			found = append(found, i)
		}
	}
	return found
}

func join(bars []Bar, high bool, a, b int) Trendline {
	from, to := bars[a].Low, bars[b].Low
	if high {
		from, to = bars[a].High, bars[b].High
	}
	return Trendline{From: a, Price: from, Slope: (to - from) / float64(b-a)}
}

// SwingLine joins the last two swing highs, or lows, known at the last candle. It returns
// false if there aren't two, or the earlier one is further back than lineReach.
func SwingLine(bars []Bar, high bool) (Trendline, bool) {
	p := lineSwings(bars, high)
	if len(p) < 2 || len(bars)-1-p[1] > lineReach {
		return Trendline{}, false
	}
	return join(bars, high, p[1], p[0]), true
}

// SupportLine joins the newest two swing lows that no candle has closed under since the
// first of them. It returns false when price has broken every such line.
func SupportLine(bars []Bar) (Trendline, bool) {
	p := lineSwings(bars, false)
	for n := 0; n < len(p); n++ {
		for _, a := range p[n+1:] {
			if len(bars)-1-a > lineReach {
				break
			}
			t, held := join(bars, false, a, p[n]), true
			for i := a; i < len(bars) && held; i++ {
				held = bars[i].Close >= t.At(i)
			}
			if held {
				return t, true
			}
		}
	}
	return Trendline{}, false
}

// FallingLine is the line through the last two swing highs, if it slopes down and is recent
// enough to trade.
func FallingLine(bars []Bar) (Trendline, bool) {
	t, ok := SwingLine(bars, true)
	if !ok || t.Slope >= 0 {
		return Trendline{}, false
	}
	return t, true
}

// BrokeFallingLine reports whether the last candle is the first to close above the falling
// line, by more than buffer.
func BrokeFallingLine(bars []Bar, buffer float64) bool {
	n := len(bars)
	t, ok := FallingLine(bars)
	return ok && n > 1 && bars[n-1].Close > t.At(n-1)+buffer && bars[n-2].Close <= t.At(n-2)+buffer
}
