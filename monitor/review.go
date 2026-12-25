package monitor

import (
	"math"
	"sort"
	"time"
)

// What the Trail strategy did in testing, per trade, after Kalshi fees and before funding.
// The review compares live results with these.
const (
	TestedAvgR = 0.213
	TestedSDR  = 2.18
)

// minReviewTrades is the fewest finished trades that can say anything about the strategy.
const minReviewTrades = 30

// Review compares finished trades with what testing led us to expect.
type Review struct {
	Stats
	Profit      float64
	MaxDrawdown float64 // in R, from the best running total
	Low, High   float64 // total R that 9 in 10 runs of this many trades should fall between
	Verdict     string
}

// ByMarket splits the finished Trail trades by the market state they opened in, to check
// that the risk levels are earning their place.
func ByMarket(ideas []Idea) map[string]Stats {
	groups := map[string][]Idea{}
	for _, i := range OfStrategy(ideas, StrategyTrail) {
		if i.Status == StatusClosed && i.Market != "" {
			groups[i.Market] = append(groups[i.Market], i)
		}
	}
	out := map[string]Stats{}
	for k, g := range groups {
		out[k] = ComputeStats(g)
	}
	return out
}

// ByCoin splits the finished Trail trades by symbol.
func ByCoin(ideas []Idea) map[string][]Idea {
	out := map[string][]Idea{}
	for _, i := range OfStrategy(ideas, StrategyTrail) {
		if i.Status == StatusClosed {
			out[i.Symbol] = append(out[i.Symbol], i)
		}
	}
	return out
}

// ReviewTrail reviews the Trail trades closed since the given time.
func ReviewTrail(ideas []Idea, since time.Time) Review {
	var closed []Idea
	for _, i := range OfStrategy(ideas, StrategyTrail) {
		if i.Status == StatusClosed && !i.ClosedAt.Before(since) {
			closed = append(closed, i)
		}
	}
	sort.SliceStable(closed, func(a, b int) bool { return closed[a].ClosedAt.Before(closed[b].ClosedAt) })
	r := Review{Stats: ComputeStats(closed)}
	total, peak := 0.0, 0.0
	for _, i := range closed {
		r.Profit += i.Profit()
		total += i.ResultR
		peak = math.Max(peak, total)
		r.MaxDrawdown = math.Max(r.MaxDrawdown, peak-total)
	}
	n := float64(r.Trades)
	spread := 1.645 * TestedSDR * math.Sqrt(n)
	r.Low, r.High = n*TestedAvgR-spread, n*TestedAvgR+spread
	switch {
	case r.Trades == 0:
		r.Verdict = "No finished trades yet."
	case r.Trades < minReviewTrades:
		r.Verdict = "Too few trades to judge. Keep the settings as they are."
	case total < r.Low:
		r.Verdict = "Worse than testing suggests it should be. Stop adding real money and re-test before going on."
	case total > r.High:
		r.Verdict = "Better than expected. Don't raise risk because of it: that is often luck."
	default:
		r.Verdict = "In line with testing. Keep the settings as they are."
	}
	return r
}
