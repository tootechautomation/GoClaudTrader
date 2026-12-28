// Package watch follows prices between candle closes. It warns of sharp moves, long wicks,
// failed bounces and heavy volume, and records what price did next, so the warnings can be
// judged. It never changes an order or a position: see README.md for what testing showed.
package watch

import (
	"fmt"
	"math"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

// The kinds of warning.
const (
	Sharp  = "sharp move"
	Wick   = "long wick"
	Bounce = "failed at average"
	Volume = "heavy volume"
	News   = "headline"
)

const window = 15 * time.Minute

// Signal is something price just did.
type Signal struct {
	Kind string
	Dir  int // the way it points: 1 up, -1 down
	Text string
}

// group builds longer candles from shorter ones.
func group(bars []strategy.Bar, size time.Duration) []strategy.Bar {
	var out []strategy.Bar
	for _, b := range bars {
		at := b.Time.Truncate(size)
		if n := len(out); n > 0 && out[n-1].Time.Equal(at) {
			c := &out[n-1]
			c.High, c.Low = math.Max(c.High, b.High), math.Min(c.Low, b.Low)
			c.Close, c.Volume = b.Close, c.Volume+b.Volume
			continue
		}
		b.Time = at
		out = append(out, b)
	}
	return out
}

func average(bars []strategy.Bar, n int) float64 {
	sum := 0.0
	for _, b := range bars[len(bars)-n:] {
		sum += b.Close
	}
	return sum / float64(n)
}

// Scan reads the last 15 minutes of 1m candles (the newest may still be forming) against
// the closed 15m candles before them. Sizes are measured in the average 4h range.
func Scan(minute, quarter []strategy.Bar) []Signal {
	if len(minute) < 30 || len(quarter) < 400 {
		return nil
	}
	four := group(quarter, 4*time.Hour)
	four = four[:len(four)-1] // the last may be part-built
	if len(four) < 16 {
		return nil
	}
	atr := strategy.BarsATR(four, len(four)-1, 14)
	now := minute[len(minute)-1]
	from := now.Time.Add(-window + time.Minute)
	var w strategy.Bar
	started := false
	for _, b := range minute {
		if b.Time.Before(from) {
			continue
		}
		if !started {
			w, started = b, true
			continue
		}
		w.High, w.Low = math.Max(w.High, b.High), math.Min(w.Low, b.Low)
		w.Close, w.Volume = b.Close, w.Volume+b.Volume
	}
	if !started || atr <= 0 {
		return nil
	}
	var out []Signal
	add := func(kind string, dir int, format string, a ...any) {
		out = append(out, Signal{kind, dir, fmt.Sprintf(format, a...)})
	}
	way := func(x float64) int {
		if x < 0 {
			return -1
		}
		return 1
	}
	move := w.Close - w.Open
	pct := move / w.Open * 100
	if math.Abs(move) >= 0.75*atr {
		add(Sharp, way(move), "%+.1f%% in 15 minutes", pct)
	}
	if rng := w.High - w.Low; rng >= 0.75*atr {
		if (math.Min(w.Open, w.Close)-w.Low)/rng >= 0.6 {
			add(Wick, 1, "bounced off %.6g", w.Low)
		}
		if (w.High-math.Max(w.Open, w.Close))/rng >= 0.6 {
			add(Wick, -1, "pushed back from %.6g", w.High)
		}
	}
	// A bounce into a falling hourly average that fails, or the same upside down.
	hours := group(quarter, time.Hour)
	hours = hours[:len(hours)-1]
	if len(hours) >= 50 {
		for _, n := range []int{5, 20, 50} {
			ma, slow := average(hours, n), average(hours, 50)
			last := hours[len(hours)-1].Close
			switch {
			case last < ma && last < slow && w.Open < ma && w.High >= ma && w.Close < ma-0.1*atr:
				add(Bounce, -1, "rejected at the 1h %d average %.6g", n, ma)
			case last > ma && last > slow && w.Open > ma && w.Low <= ma && w.Close > ma+0.1*atr:
				add(Bounce, 1, "held at the 1h %d average %.6g", n, ma)
			default:
				continue
			}
			break // one level is enough
		}
	}
	usual := 0.0
	for _, b := range quarter[len(quarter)-96:] {
		usual += b.Volume / 96
	}
	if usual > 0 && w.Volume >= 3*usual && math.Abs(move) >= 0.35*atr {
		add(Volume, way(move), "%.0fx usual volume, %+.1f%%", w.Volume/usual, pct)
	}
	return out
}

// Levels are the hourly averages around a price, where it might turn.
func Levels(quarter []strategy.Bar, price float64) string {
	hours := group(quarter, time.Hour)
	if len(hours) < 51 {
		return ""
	}
	hours = hours[:len(hours)-1]
	above, below := math.Inf(1), math.Inf(-1)
	for _, n := range []int{5, 20, 50} {
		if ma := average(hours, n); ma > price {
			above = math.Min(above, ma)
		} else {
			below = math.Max(below, ma)
		}
	}
	text := ""
	if !math.IsInf(above, 1) {
		text = fmt.Sprintf("1h average above %.6g", above)
	}
	if !math.IsInf(below, -1) {
		if text != "" {
			text += ", "
		}
		text += fmt.Sprintf("below %.6g", below)
	}
	return text
}
