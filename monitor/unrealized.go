package monitor

// Unrealized is what the filled positions would make if all were closed at the last price.
type Unrealized struct {
	Positions int
	Unpriced  int     // positions left out for want of a price
	Gross     float64 // dollars, before costs
	Net       float64 // dollars, after entry and exit fees and slippage
}

// Unrealized adds up the running positions. Limit orders still waiting have made nothing.
// Funding is not counted, as it isn't in finished results either.
func (v View) Unrealized() Unrealized {
	var u Unrealized
	for _, s := range v.Symbols {
		if s.Open == nil || s.Open.Status != StatusOpen {
			continue
		}
		u.Positions++
		if s.Last <= 0 {
			u.Unpriced++
			continue
		}
		i := *s.Open
		pct := i.PctAt(s.Last)
		u.Gross += i.Notional * pct / 100
		u.Net += i.Notional * (pct - i.RoundTripPct(v.Fees)) / 100
	}
	return u
}
