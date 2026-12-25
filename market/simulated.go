package market

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

const (
	simHistoryBars = 60000 // enough for a long chart after combining into 1d candles
	simKeepBars    = 70000
	simMaxCandles  = 600  // most candles returned by one Fetch
	simDriftShare  = 0.04 // trend per step, as a share of volatility; larger makes 1d candles absurdly wide
	simSubSteps    = 10   // price moves per candle
)

// Simulated invents market data so the whole monitor can run with no internet.
// Its prices are NOT real. Candles are sped up: one "candle" lasts barDur.
type Simulated struct {
	mu     sync.Mutex
	barDur time.Duration
	series map[string]*simSeries
}

type simSeries struct {
	rng      *rand.Rand
	price    float64
	drift    float64 // per sub-step
	vol      float64 // per sub-step
	regime   int     // sub-steps until the next regime change
	volLevel float64 // trading activity in the current regime
	closed   []strategy.Bar
	forming  strategy.Bar
	step     int
	nextStep time.Time
	stepDur  time.Duration
}

// NewSimulated creates a feed for the symbols, with back-dated history ending at now.
func NewSimulated(symbols []string, barDur time.Duration, now time.Time) *Simulated {
	s := &Simulated{barDur: barDur, series: map[string]*simSeries{}}
	for _, sym := range symbols {
		h := fnv.New64a()
		h.Write([]byte(sym))
		seed := now.UnixNano() ^ int64(h.Sum64())
		ss := &simSeries{rng: rand.New(rand.NewSource(seed)), price: simStartPrice(sym), stepDur: barDur / simSubSteps}
		start := now.Add(-time.Duration(simHistoryBars) * barDur).Truncate(barDur)
		ss.forming = strategy.Bar{Time: start, Open: ss.price, High: ss.price, Low: ss.price, Close: ss.price}
		ss.nextStep = start.Add(ss.stepDur)
		ss.advance(now, barDur)
		ss.rescale(simStartPrice(sym))
		s.series[sym] = ss
	}
	return s
}

// rescale moves the whole history so the latest price is at the given level. A long
// random walk can drift anywhere, and test prices should stay recognisable.
func (ss *simSeries) rescale(to float64) {
	k := to / ss.price
	adjust := func(b *strategy.Bar) {
		b.Open, b.High, b.Low, b.Close = b.Open*k, b.High*k, b.Low*k, b.Close*k
	}
	for i := range ss.closed {
		adjust(&ss.closed[i])
	}
	adjust(&ss.forming)
	ss.price = to
}

func simStartPrice(symbol string) float64 {
	switch strings.ToUpper(strings.SplitN(symbol, "/", 2)[0]) {
	case "BTC", "XBT":
		return 65000
	case "ETH":
		return 3200
	case "SOL":
		return 150
	case "XRP":
		return 0.55
	case "DOGE":
		return 0.12
	}
	return 100
}

func (s *Simulated) Name() string             { return "Test data" }
func (s *Simulated) Simulated() bool          { return true }
func (s *Simulated) Interval() time.Duration  { return s.barDur }
func (s *Simulated) PollEvery() time.Duration { return 250 * time.Millisecond }

// Fetch moves the simulation up to the current time and returns it.
func (s *Simulated) Fetch(_ context.Context, symbol string) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, ok := s.series[symbol]
	if !ok {
		return Snapshot{}, fmt.Errorf("unknown test symbol %q", symbol)
	}
	ss.advance(time.Now(), s.barDur)
	forming := ss.forming
	closed := ss.closed[max(0, len(ss.closed)-simMaxCandles):]
	return Snapshot{Closed: append([]strategy.Bar(nil), closed...), Forming: &forming, Last: ss.price}, nil
}

// simCandles is how many base test candles make up each timeframe. Test data is sped up
// so that long timeframes still move: only 5s runs at its true speed. The base
// candle is testBarSeconds long, 5 seconds unless changed.
var simCandles = map[string]int{"5s": 1, "1m": 2, "5m": 4, "15m": 6, "1h": 12, "4h": 48, "8h": 96, "12h": 144, "1d": 288}

// ForTimeframe returns a feed of these prices in the given timeframe's candles.
func (s *Simulated) ForTimeframe(tf string) Feed { return s.Resampled(simCandles[tf]) }

// Resampled returns a feed of the same simulated prices in larger candles, each made
// of the given number of base candles. Every timeframe sees one consistent market.
func (s *Simulated) Resampled(candles int) Feed {
	return &resampledSim{sim: s, candles: max(candles, 1)}
}

type resampledSim struct {
	sim     *Simulated
	candles int
}

func (r *resampledSim) Name() string            { return r.sim.Name() }
func (r *resampledSim) Simulated() bool         { return true }
func (r *resampledSim) Interval() time.Duration { return r.sim.barDur * time.Duration(r.candles) }
func (r *resampledSim) PollEvery() time.Duration {
	if r.candles == 1 {
		return r.sim.PollEvery()
	}
	return time.Second
}

func (r *resampledSim) Fetch(_ context.Context, symbol string) (Snapshot, error) {
	r.sim.mu.Lock()
	defer r.sim.mu.Unlock()
	ss, ok := r.sim.series[symbol]
	if !ok {
		return Snapshot{}, fmt.Errorf("unknown test symbol %q", symbol)
	}
	ss.advance(time.Now(), r.sim.barDur)
	size := r.Interval()
	var out []strategy.Bar
	add := func(b strategy.Bar) {
		bucket := b.Time.Truncate(size)
		if n := len(out); n > 0 && out[n-1].Time.Equal(bucket) {
			c := &out[n-1]
			c.High, c.Low = math.Max(c.High, b.High), math.Min(c.Low, b.Low)
			c.Close = b.Close
			c.Volume += b.Volume
			return
		}
		b.Time = bucket
		out = append(out, b)
	}
	// Only as much history as will be returned, from the start of a whole candle.
	start := max(0, len(ss.closed)-(simMaxCandles+1)*r.candles)
	for start > 0 && start < len(ss.closed) && !ss.closed[start].Time.Truncate(size).Equal(ss.closed[start].Time) {
		start++
	}
	for _, b := range ss.closed[start:] {
		add(b)
	}
	add(ss.forming)
	forming := out[len(out)-1]
	return Snapshot{Closed: out[:len(out)-1], Forming: &forming, Last: ss.price}, nil
}

func (ss *simSeries) advance(now time.Time, barDur time.Duration) {
	for !ss.nextStep.After(now) {
		ss.tick()
		ss.step++
		if ss.step == simSubSteps {
			ss.closed = append(ss.closed, ss.forming)
			if len(ss.closed) > simKeepBars {
				ss.closed = ss.closed[len(ss.closed)-simKeepBars:]
			}
			ss.step = 0
			ss.forming = strategy.Bar{Time: ss.forming.Time.Add(barDur), Open: ss.price, High: ss.price, Low: ss.price, Close: ss.price}
		}
		ss.nextStep = ss.nextStep.Add(ss.stepDur)
	}
}

// tick moves the price one sub-step, alternating between trending and quiet regimes.
func (ss *simSeries) tick() {
	if ss.regime <= 0 {
		ss.regime = (15 + ss.rng.Intn(45)) * simSubSteps
		ss.vol = 0.00025 + ss.rng.Float64()*0.00035
		ss.volLevel = 0.5 + ss.rng.Float64()*1.5
		switch ss.rng.Intn(3) {
		case 0:
			ss.drift = ss.vol * simDriftShare
		case 1:
			ss.drift = -ss.vol * simDriftShare
		default:
			ss.drift = 0
		}
	}
	ss.regime--
	ss.price *= math.Exp(ss.drift + ss.vol*ss.rng.NormFloat64())
	if ss.price > ss.forming.High {
		ss.forming.High = ss.price
	}
	if ss.price < ss.forming.Low {
		ss.forming.Low = ss.price
	}
	ss.forming.Close = ss.price
	ss.forming.Volume += ss.volLevel * (1 + ss.rng.Float64()*10)
}
