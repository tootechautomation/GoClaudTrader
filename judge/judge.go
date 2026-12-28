// Package judge weighs an order against what the market is doing: how stretched the move
// is, who is buying and selling, how the crowd is positioned, sentiment and headlines. It
// reports its reasons and how large the order should be. See README.md for what testing
// showed, and for which readings change the size and which are only recorded.
package judge

import (
	"fmt"
	"math"
	"strings"

	"trendtraderv2025/m/v2/strategy"
)

// Readings are the live figures that candles alone don't give. NaN means unknown.
type Readings struct {
	Funding float64 // rate per funding period, e.g. 0.0001
	Crowd   float64 // share of accounts that are long, minus one half
	Taker4h float64 // share of volume bought at market minus one half, in percent
	Taker24 float64
	OI24h   float64 // change in open contracts over a day, percent
	Greed   float64 // fear & greed index, 0 to 100
	OI4h    float64 // change in open contracts over four hours, percent
}

// Unknown is a set of readings with nothing in it.
func Unknown() Readings {
	n := math.NaN()
	return Readings{n, n, n, n, n, n, n}
}

// Headline is a news item that bears on an order.
type Headline struct {
	Title   string
	Adverse bool // the kind of news that has hurt prices: a hack, a ban, a lawsuit
}

// Verdict is the judgement on one order.
type Verdict struct {
	Warnings []string           `json:"warnings,omitempty"` // the reasons against it
	News     []string           `json:"news,omitempty"`
	Data     map[string]float64 `json:"data,omitempty"` // every reading, kept to learn from
	Size     float64            `json:"size"`           // multiple of the usual size
	Known    int                `json:"known"`          // how many of the tested readings were available
}

// Tested is the number of readings that can raise a warning.
const Tested = 12

const (
	manyWarnings = 4
	sizeClean    = 1.5 // no warnings, with everything known
	sizeWarned   = 0.5 // manyWarnings or more, or adverse news against a buy
)

// Judge weighs an order on side ("long" or "short") from the coin's and Bitcoin's closed 4h
// candles. The limits are the top or bottom fifth of each reading on 2021-23 trades.
func Judge(side string, bars, btc []strategy.Bar, r Readings, news []Headline) Verdict {
	d := 1.0
	if side == "short" {
		d = -1
	}
	v := Verdict{Data: map[string]float64{}, Size: 1}
	// check records a reading, and warns when it is at or beyond the limit.
	check := func(key string, x, limit float64, below bool, why string) {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return
		}
		v.Known++
		v.Data[key] = math.Round(x*10000) / 10000
		if below && x <= limit || !below && x >= limit {
			v.Warnings = append(v.Warnings, fmt.Sprintf(why, math.Abs(x)))
		}
	}
	word := func(long, short string) string {
		if d < 0 {
			return short
		}
		return long
	}

	check("move30d", d*change(bars, 180), 28.1, false, "already "+word("up", "down")+" %.0f%% in 30 days")
	check("vs50day", d*fromAverage(bars), 21.4, false, "%.0f%% "+word("over", "under")+" the 50-day average")
	check("btc7d", d*change(btc, 42), 9.18, false, "Bitcoin already "+word("up", "down")+" %.0f%% in a week")
	check("btcVs50day", d*fromAverage(btc), 17.9, false, "Bitcoin %.0f%% "+word("over", "under")+" its 50-day average")
	atr, usual := atrShare(bars, len(bars)-1), 0.0
	for i := len(bars) - 171; i < len(bars); i += 10 {
		usual += atrShare(bars, i) / 18
	}
	check("atrPct", atr*100, 3.35, false, "wild: 4h candles span %.1f%%")
	check("atrVsUsual", atr/usual, 1.21, false, "swings %.1fx their usual size")
	check("volumeVsUsual", volume(bars, 6)/(volume(bars, 180)/30), 1.25, false, "volume %.1fx usual")
	check("taker4h", d*r.Taker4h, -1.51, true, "market "+word("selling", "buying")+" hard, 4h (%.1f pts)")
	check("taker24h", d*r.Taker24, -1.04, true, "market "+word("selling", "buying")+" all day (%.1f pts)")
	check("crowd", d*r.Crowd, 0.0896, false, "crowd already leans "+word("long", "short")+" (%.2f)")
	check("funding", d*r.Funding*10000, 1, false, "funding is expensive to hold (%.1f bp)")
	check("greed", d*(r.Greed-50), 26, false, word("buying into greed", "selling into fear")+" (%.0f from neutral)")

	// Recorded to learn from. Testing didn't show these choosing better trades.
	note := func(key string, x float64) {
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			v.Data[key] = math.Round(x*10000) / 10000
		}
	}
	note("move4h", change(bars, 1))
	note("move24h", change(bars, 6))
	note("move7d", change(bars, 42))
	note("oi24h", r.OI24h)
	note("greedIndex", r.Greed)
	if n := len(bars); n > 0 {
		b := bars[n-1]
		if rng := b.High - b.Low; rng > 0 {
			note("upperWick", (b.High-math.Max(b.Open, b.Close))/rng)
			note("lowerWick", (math.Min(b.Open, b.Close)-b.Low)/rng)
		}
	}

	adverse := false
	for _, h := range news {
		v.News = append(v.News, h.Title)
		adverse = adverse || h.Adverse
	}
	switch {
	case len(v.Warnings) >= manyWarnings:
		v.Size = sizeWarned
	case adverse && side == "long":
		v.Size = sizeWarned
	case len(v.Warnings) == 0 && v.Known == Tested:
		v.Size = sizeClean
	}
	return v
}

// RecordOnly keeps the warnings but leaves the order at its usual size.
func (v Verdict) RecordOnly() Verdict {
	v.Size = 1
	return v
}

// Summary is the judgement in a line.
func (v Verdict) Summary() string {
	s := fmt.Sprintf("%.3gx size, %d of %d warnings", v.Size, len(v.Warnings), v.Known)
	if len(v.Warnings) > 0 {
		s += ": " + strings.Join(v.Warnings, "; ")
	}
	return s
}

// change is the percent move in close over n candles, NaN without enough of them.
func change(bars []strategy.Bar, n int) float64 {
	i := len(bars) - 1
	if i < n || bars[i-n].Close == 0 {
		return math.NaN()
	}
	return (bars[i].Close/bars[i-n].Close - 1) * 100
}

// fromAverage is how far the latest close is from the average of 50 daily closes, percent.
func fromAverage(bars []strategy.Bar) float64 {
	avg, _, ok := strategy.DailyAverage(bars, 50)
	if !ok {
		return math.NaN()
	}
	return (bars[len(bars)-1].Close/avg - 1) * 100
}

// atrShare is the average range at candle i as a share of its close.
func atrShare(bars []strategy.Bar, i int) float64 {
	if i < 14 {
		return math.NaN()
	}
	return strategy.BarsATR(bars, i, 14) / bars[i].Close
}

// volume totals the latest n candles, NaN without them.
func volume(bars []strategy.Bar, n int) float64 {
	if len(bars) < n {
		return math.NaN()
	}
	sum := 0.0
	for _, b := range bars[len(bars)-n:] {
		sum += b.Volume
	}
	return sum
}
