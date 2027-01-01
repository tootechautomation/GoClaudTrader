// Package shadow records what other ways of taking profit would have done with the bot's own
// trades, so they can be judged on live data. It only records: no order, stop or balance is
// ever changed by it.
package shadow

import (
	"math"
	"sort"
	"time"

	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"
	"trendtraderv2025/m/v2/trend"
)

// Rule is one way of selling part of a winning trade. Every rule sells half.
type Rule struct {
	Key, Name string
	Reject    bool    // sell only when a candle reaches the channel edge and closes back inside
	Mid       bool    // buy back at the middle of the channel rather than its other edge
	AtR       float64 // sell once at this many times the risk, using no channel
}

// Rules are what is tracked, each against holding the whole trade.
var Rules = []Rule{
	{Key: "channel", Name: "half at channel edge, buy back at the other"},
	{Key: "reject", Name: "half on channel rejection, buy back mid", Reject: true, Mid: true},
	{Key: "6r", Name: "half at +6R", AtR: 6},
}

const (
	frac     = 0.5
	minR     = 1.0 // channel sales only from a trade at least this far ahead
	lookback = 600 // candles the channel is found in
	minBars  = 100
	scale    = "medium"
	span     = 4 * time.Hour
)

// Fill is one hypothetical sale or buy-back.
type Fill struct {
	At    time.Time `json:"at"`
	Price float64   `json:"price"`
	Buy   bool      `json:"buyBack,omitempty"` // buying the half back (selling again, for a short)
}

// Outcome is a rule's result on one trade.
type Outcome struct {
	Diff  float64 `json:"diff"` // dollars more (or less) than holding the whole trade
	Fills []Fill  `json:"fills,omitempty"`
}

type level struct {
	upper, lower float64
	ok           bool
}

// levels finds the channel as it stood when candle k opened, from the candles before it.
type levels map[int64]level

func (l levels) at(bars []strategy.Bar, k int) level {
	key := bars[k].Time.Unix()
	v, ok := l[key]
	if !ok {
		for _, c := range trend.Find(bars[max(0, k-lookback):k], 1, span) {
			if c.Scale == scale && c.Parallel {
				v = level{c.Upper.To.Price, c.Lower.To.Price, true}
			}
		}
		l[key] = v
	}
	return v
}

// replay applies a rule to a filled trade over its finished 4h candles. price is where the
// trade is valued: the newest price while it is open. An open trade's Diff is what it would
// be if everything closed there; fee is one side's cost as a fraction.
func replay(r Rule, i monitor.Idea, bars []strategy.Bar, l levels, price, fee float64) Outcome {
	var out Outcome
	dir := 1.0
	if i.Side == "short" {
		dir = -1
	}
	size, risk := frac*i.Size, i.RiskAmount()
	if i.Status == monitor.StatusClosed {
		price = i.Entry * (1 + dir*i.ResultPct/100) // the exit, net of costs
	}
	sold, soldAt := false, 0.0
	k := sort.Search(len(bars), func(k int) bool { return bars[k].Time.After(i.FilledAt) })
	for ; k < len(bars); k++ {
		bar := bars[k]
		if i.Status == monitor.StatusClosed && bar.Time.Add(span).After(i.ClosedAt) {
			break
		}
		best, worst := bar.High, bar.Low
		if dir < 0 {
			best, worst = bar.Low, bar.High
		}
		sell := 0.0
		switch {
		case r.AtR > 0:
			if target := i.Entry + dir*r.AtR*risk; len(out.Fills) == 0 && (best-target)*dir >= 0 {
				sell = target
			}
		case k > minBars:
			v := l.at(bars, k)
			if !v.ok {
				continue
			}
			edge, other := v.upper, v.lower
			if dir < 0 {
				edge, other = v.lower, v.upper
			}
			if !sold {
				if (best-edge)*dir < 0 {
					continue
				}
				at, hit := edge, true
				if (bar.Open-edge)*dir > 0 {
					at = bar.Open
				}
				if r.Reject {
					at, hit = bar.Close, (edge-bar.Close)*dir > 0
				}
				if hit && (at-i.Entry)*dir >= minR*risk {
					sell = at
				}
			} else {
				target := other
				if r.Mid {
					target = (edge + other) / 2
				}
				if (worst-target)*dir <= 0 && (soldAt-target)*dir > 0 {
					out.Diff += size * ((soldAt-target)*dir - target*2*fee)
					out.Fills = append(out.Fills, Fill{At: bar.Time, Price: target, Buy: true})
					sold = false
				}
			}
		}
		if sell != 0 {
			sold, soldAt = true, sell
			out.Fills = append(out.Fills, Fill{At: bar.Time, Price: sell})
		}
	}
	if sold {
		out.Diff += size * (soldAt - price) * dir
	}
	if math.IsNaN(out.Diff) || math.IsInf(out.Diff, 0) {
		out.Diff = 0
	}
	return out
}
