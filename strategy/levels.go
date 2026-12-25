package strategy

import "time"

// DayLevels are the prices short-term traders watch. They are for reference: trading
// around them lost money after fees when tested, so no strategy here acts on them.
type DayLevels struct {
	PrevHigh, PrevLow float64   // the last finished UTC day
	OpenHigh, OpenLow float64   // the first 30 minutes of the latest New York stock session
	OpenDay           time.Time // the day of that session
	Sweep             string    // set when price broke yesterday's range today and closed back inside
}

// ComputeDayLevels reads the levels from closed candles of 15 minutes or less.
func ComputeDayLevels(bars []Bar) DayLevels {
	var l DayLevels
	if len(bars) == 0 {
		return l
	}
	day := func(t time.Time) int64 { return t.Unix() / 86400 }
	last := bars[len(bars)-1]
	today := day(last.Time)
	var high, low float64
	for _, b := range bars {
		switch day(b.Time) {
		case today - 1:
			if l.PrevHigh == 0 {
				l.PrevHigh, l.PrevLow = b.High, b.Low
			}
			l.PrevHigh, l.PrevLow = max64(l.PrevHigh, b.High), min(l.PrevLow, b.Low)
		case today:
			if high == 0 {
				high, low = b.High, b.Low
			}
			high, low = max64(high, b.High), min(low, b.Low)
		}
		if ny, err := time.LoadLocation("America/New_York"); err == nil {
			t := b.Time.In(ny)
			mins := t.Hour()*60 + t.Minute() - (9*60 + 30)
			if t.Weekday() == time.Saturday || t.Weekday() == time.Sunday || mins < 0 || mins >= 30 {
				continue
			}
			if d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, ny); !d.Equal(l.OpenDay) {
				l.OpenDay, l.OpenHigh, l.OpenLow = d, b.High, b.Low
			}
			l.OpenHigh, l.OpenLow = max64(l.OpenHigh, b.High), min(l.OpenLow, b.Low)
		}
	}
	if l.PrevHigh > 0 && last.Close < l.PrevHigh && last.Close > l.PrevLow {
		switch {
		case high > l.PrevHigh && low < l.PrevLow:
			l.Sweep = "both sides of yesterday's range broke and failed"
		case high > l.PrevHigh:
			l.Sweep = "break above yesterday's high failed"
		case low < l.PrevLow:
			l.Sweep = "break below yesterday's low failed"
		}
	}
	return l
}
