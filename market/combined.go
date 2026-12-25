package market

import (
	"context"
	"math"
	"sync"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

// Combined builds larger candles from a feed's smaller ones, for timeframes an exchange
// doesn't offer. Candles line up with UTC day boundaries.
type Combined struct {
	base Feed
	size time.Duration
	now  func() time.Time

	mu   sync.Mutex
	kept map[string][]strategy.Bar
}

// NewCombined returns a feed of candles of the given size, made from base.
func NewCombined(base Feed, size time.Duration) *Combined {
	return &Combined{base: base, size: size, now: time.Now, kept: map[string][]strategy.Bar{}}
}

func (c *Combined) Name() string             { return c.base.Name() }
func (c *Combined) Simulated() bool          { return c.base.Simulated() }
func (c *Combined) Interval() time.Duration  { return c.size }
func (c *Combined) PollEvery() time.Duration { return c.base.PollEvery() }

// Fetch returns combined candles for symbol. The base feed may deliver only its
// newest candles, so the ones already seen are kept here.
func (c *Combined) Fetch(ctx context.Context, symbol string) (Snapshot, error) {
	snap, err := c.base.Fetch(ctx, symbol)
	if err != nil {
		return Snapshot{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	kept := c.kept[symbol]
	for _, b := range snap.Closed {
		if n := len(kept); n == 0 || b.Time.After(kept[n-1].Time) {
			kept = append(kept, b)
		}
	}
	c.kept[symbol] = kept

	input := kept
	if snap.Forming != nil {
		input = append(append([]strategy.Bar(nil), kept...), *snap.Forming)
	}
	var out []strategy.Bar
	for _, b := range input {
		bucket := b.Time.Truncate(c.size)
		if n := len(out); n > 0 && out[n-1].Time.Equal(bucket) {
			last := &out[n-1]
			last.High, last.Low = math.Max(last.High, b.High), math.Min(last.Low, b.Low)
			last.Close = b.Close
			last.Volume += b.Volume
			continue
		}
		// History can begin partway through a candle, which would be misleading to show.
		if len(out) == 0 && !b.Time.Equal(bucket) {
			continue
		}
		b.Time = bucket
		out = append(out, b)
	}
	result := Snapshot{Last: snap.Last}
	now := c.now()
	for i := range out {
		if out[i].Time.Add(c.size + CloseGrace).After(now) {
			forming := out[i]
			result.Forming = &forming
			continue
		}
		result.Closed = append(result.Closed, out[i])
	}
	return result, nil
}
