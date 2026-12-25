package strategy

import "testing"

func TestReadTimeframe(t *testing.T) {
	up, ok := ReadTimeframe(days(30, 100, 1))
	if !ok || up.Trend != "long" || up.RSI < 60 {
		t.Errorf("rising: %+v", up)
	}
	down, _ := ReadTimeframe(days(30, 200, -1))
	if down.Trend != "short" || down.RSI > 40 {
		t.Errorf("falling: %+v", down)
	}
	flat, _ := ReadTimeframe(days(30, 100, 0))
	if flat.RSI != 50 {
		t.Errorf("flat: %+v", flat)
	}
	if _, ok := ReadTimeframe(days(5, 100, 1)); ok {
		t.Error("too little history was accepted")
	}
}
