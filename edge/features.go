package edge

import (
	"math"
	"time"
)

const minRisk = 0.003 // a stop closer than this would be all fees

// features describes a setup to the model, in the order it was trained with. coin is the
// coin's number in training; btc is Bitcoin's series.
func features(s, btc *series, c Candidate, coin int) []float64 {
	i, x := c.I, s.b[c.I]
	side := float64(c.Side)
	b := len(btc.b) - 1
	for b > 0 && btc.b[b].T > x.T {
		b--
	}
	hi, lo := s.extremes(i, day)
	rng := math.Max(x.H-x.L, 1e-12)
	wick := (math.Min(x.O, x.C) - x.L) / rng
	pos := (x.C - lo) / math.Max(hi-lo, 1e-12)
	if c.Side < 0 {
		wick = (x.H - math.Max(x.O, x.C)) / rng
		pos = (hi - x.C) / math.Max(hi-lo, 1e-12)
	}
	when := time.Unix(x.T, 0).UTC()
	weekday := (int(when.Weekday()) + 6) % 7 // Monday is 0
	after := 0.0
	if when.Hour() < 13 || when.Hour() >= 21 || weekday >= 5 {
		after = 1
	}
	taker := func(n int) float64 { return window(s.buy, i, n) / math.Max(window(s.v, i, n), 1e-9) }
	risk := math.Max(math.Abs(x.C-c.Level), x.C*minRisk) / x.C
	return []float64{float64(c.Kind), side, float64(coin), side * s.z(i), s.relVolume(i), s.oiChange(i, 12), s.oiChange(i, day),
		side * (taker(12) - 0.5), side * (taker(48) - 0.5), side * s.ago(i, 12), side * s.ago(i, 48), side * s.ago(i, day), side * s.ago(i, week), side * s.ago(i, 50*day),
		side * btc.ago(b, 12), side * btc.ago(b, day), wick, pos, (hi - lo) / x.C, window(s.rng, i, 168) / 168 / x.C,
		float64(when.Hour()), float64(weekday), after, risk}
}

// Item is one line of the A+ checklist.
type Item struct {
	Name   string
	Points int
	Met    bool
}

// positioning is how crowded the market is.
type positioning struct {
	Funding   float64 // the current rate
	LongShort float64 // accounts long for each account short
}

// checklist scores a setup line by line. It explains a setup; the model chooses it.
func checklist(s *series, c Candidate, p positioning) []Item {
	i, x := c.I, s.b[c.I]
	side := float64(c.Side)
	higher := side*(x.C-s.mean(i, 4*day)) > 0 && side*(x.C-s.mean(i, 20*day)) > 0
	priorHi, priorLo := s.extremes(i-24, day)
	recentHi, recentLo := s.extremes(i, 24)
	swept := recentLo < priorLo && x.C > priorLo
	broke := x.C > priorHi
	if c.Side < 0 {
		swept, broke = recentHi > priorHi && x.C < priorHi, x.C < priorLo
	}
	oi := s.oiChange(i, 12)
	oiOK := (broke && oi > 0) || (!broke && oi < 0) // a breakout wants new money, a sweep wants a flush
	volume := s.relVolume(i) >= 1.5 && side*window(s.delta, i, 12) > 0
	crowd := side*p.Funding <= 0.0001 && p.LongShort > 0 && ((c.Side > 0 && p.LongShort < 2) || (c.Side < 0 && p.LongShort > 1))
	dist := math.Abs(x.C-c.Level) / x.C
	return []Item{
		{"Higher-timeframe alignment", 20, higher},
		{"Liquidity sweep or breakout", 20, swept || broke},
		{"Open interest confirmation", 10, oiOK},
		{"Volume and CVD confirmation", 15, volume},
		{"Funding and positioning", 10, crowd},
		{"Clear entry and invalidation", 10, dist >= minRisk && dist <= 0.02},
		{"Reward-to-risk 2.5 or better", 15, true}, // every target is set at 3:1
	}
}
