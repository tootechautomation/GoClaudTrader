package trend

import (
	"math"
	"math/rand"
	"testing"
	"time"
)

var t0 = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

// risingChannel: price oscillates between two rising parallel lines.
func risingChannel(n int, seed int64) []Bar {
	r := rand.New(rand.NewSource(seed))
	var bars []Bar
	prev := 100.0
	for i := 0; i < n; i++ {
		mid := 100 + 0.05*float64(i)
		c := mid + 3*math.Sin(float64(i)/9) + 0.2*r.NormFloat64()
		o := prev
		hi, lo := math.Max(o, c)+0.3*r.Float64(), math.Min(o, c)-0.3*r.Float64()
		bars = append(bars, Bar{Time: t0.Add(time.Duration(i) * time.Hour), Open: o, High: hi, Low: lo, Close: c})
		prev = c
	}
	return bars
}

func at(l Line, t time.Time) float64 {
	f := float64(t.Sub(l.From.Time)) / float64(l.To.Time.Sub(l.From.Time))
	return l.From.Price + f*(l.To.Price-l.From.Price)
}

func TestFindsRisingChannelAndNoCloseBreaksIt(t *testing.T) {
	bars := risingChannel(600, 1)
	chs := Find(bars, 10, time.Hour)
	if len(chs) == 0 || len(chs) > 3 {
		t.Fatalf("want 1–3 channels, got %d", len(chs))
	}
	seen := map[string]bool{}
	for _, c := range chs {
		if seen[c.Scale] {
			t.Fatalf("scale %s twice", c.Scale)
		}
		seen[c.Scale] = true
		if c.Touches < 2 || len(c.Anchors) != c.Touches {
			t.Fatalf("%s: touches %d anchors %d", c.Scale, c.Touches, len(c.Anchors))
		}
		atr := meanRange(bars)
		for _, b := range bars {
			if b.Time.Before(c.Lower.From.Time) {
				continue
			}
			lo, hi := at(c.Lower, b.Time), at(c.Upper, b.Time)
			if b.Close < lo-atr || b.Close > hi+atr {
				t.Fatalf("%s channel: close %.2f outside [%.2f, %.2f] at %v", c.Scale, b.Close, lo, hi, b.Time)
			}
		}
		if !c.Upper.To.Time.After(bars[len(bars)-1].Time) {
			t.Fatalf("%s: not projected past the last bar", c.Scale)
		}
	}
	if chs[0].Scale != "major" || chs[0].Dir != "up" {
		t.Fatalf("major channel should rise: %+v", chs[0])
	}
	if chs[0].Bars < 300 {
		t.Fatalf("major channel should reach far back, spans %d bars", chs[0].Bars)
	}
}

func TestFallingChannel(t *testing.T) {
	bars := risingChannel(600, 2)
	for i := range bars { // mirror prices: a falling channel
		b := &bars[i]
		b.Open, b.Close, b.High, b.Low = 300-b.Open, 300-b.Close, 300-b.Low, 300-b.High
	}
	chs := Find(bars, 10, time.Hour)
	if len(chs) == 0 || chs[0].Dir != "down" {
		t.Fatalf("want a falling major channel, got %+v", chs)
	}
}

func TestTooLittleData(t *testing.T) {
	if chs := Find(risingChannel(20, 3), 5, time.Hour); chs != nil {
		t.Fatalf("no channels expected, got %d", len(chs))
	}
}

// A sideways range touched on both sides is a (flat) channel.
func TestFlatRangeIsAChannel(t *testing.T) {
	var bars []Bar
	prev := 100.0
	for i := 0; i < 600; i++ {
		c := 100 + 4*math.Sin(float64(i)/7)
		o := prev
		bars = append(bars, Bar{Time: t0.Add(time.Duration(i) * time.Hour), Open: o, High: math.Max(o, c) + 0.2, Low: math.Min(o, c) - 0.2, Close: c})
		prev = c
	}
	chs := Find(bars, 5, time.Hour)
	if len(chs) == 0 || chs[0].Dir != "flat" || !chs[0].Parallel {
		t.Fatalf("want a flat, confirmed channel, got %+v", chs)
	}
}
