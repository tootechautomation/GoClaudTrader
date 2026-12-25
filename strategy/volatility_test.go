package strategy

import "testing"

func TestVolatilityState(t *testing.T) {
	series := func(early, late float64) []float64 {
		c := []float64{100}
		for i := 1; i <= 90; i++ {
			move := early
			if i > 60 {
				move = late
			}
			if i%2 == 0 {
				move = -move
			}
			c = append(c, c[i-1]*(1+move))
		}
		return c
	}
	for _, x := range []struct {
		early, late float64
		want        string
	}{{.03, .01, "calm"}, {.02, .02, "normal"}, {.01, .04, "wild"}, {0, 0, "normal"}} {
		if got, r := VolatilityState(series(x.early, x.late)); got != x.want {
			t.Errorf("%v then %v: %q (%.2f), want %q", x.early, x.late, got, r, x.want)
		}
	}
	if got, _ := VolatilityState(series(.02, .02)[1:]); got != "" {
		t.Errorf("too little history: %q", got)
	}
}
