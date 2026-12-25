package market

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

// KrakenTrades builds very short candles from Kraken's public trades, since Kraken has no
// candles under one minute. A period with no trades has no candle.
// https://docs.kraken.com/api/docs/rest-api/get-recent-trades
type KrakenTrades struct {
	base     string
	interval time.Duration
	poll     time.Duration
	client   *http.Client
	now      func() time.Time

	mu     sync.Mutex
	since  map[string]string
	candle map[string][]strategy.Bar
	last   map[string]float64
}

const krakenTradesKeep = 600

// NewKrakenTrades returns a feed of candles of the given size made from trades.
func NewKrakenTrades(base string, interval, poll time.Duration, client *http.Client) *KrakenTrades {
	return &KrakenTrades{
		base: strings.TrimRight(base, "/"), interval: interval, poll: poll, client: client, now: time.Now,
		since: map[string]string{}, candle: map[string][]strategy.Bar{}, last: map[string]float64{},
	}
}

func (k *KrakenTrades) Name() string             { return "Kraken" }
func (k *KrakenTrades) Simulated() bool          { return false }
func (k *KrakenTrades) Interval() time.Duration  { return k.interval }
func (k *KrakenTrades) PollEvery() time.Duration { return k.poll }

// Fetch adds any new trades to the candles and returns them.
func (k *KrakenTrades) Fetch(ctx context.Context, symbol string) (Snapshot, error) {
	k.mu.Lock()
	since := k.since[symbol]
	k.mu.Unlock()
	q := url.Values{"pair": {krakenPair(symbol)}}
	if since != "" {
		q.Set("since", since)
	}
	resp, err := get(ctx, k.client, k.base+"/0/public/Trades?"+q.Encode())
	if err != nil {
		return Snapshot{}, err
	}
	defer drainClose(resp.Body)

	var body struct {
		Error  []string                   `json:"error"`
		Result map[string]json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return Snapshot{}, fmt.Errorf("bad response: %w", err)
	}
	if len(body.Error) > 0 {
		return Snapshot{}, fmt.Errorf("kraken: %s", strings.Join(body.Error, "; "))
	}

	k.mu.Lock()
	defer k.mu.Unlock()
	for key, raw := range body.Result {
		if key == "last" {
			var cursor string
			if json.Unmarshal(raw, &cursor) == nil && cursor != "" {
				k.since[symbol] = cursor
			}
			continue
		}
		var rows [][]json.RawMessage
		if err := json.Unmarshal(raw, &rows); err != nil {
			return Snapshot{}, fmt.Errorf("bad trade data: %w", err)
		}
		for _, r := range rows { // [price, volume, time, ...]
			if len(r) < 3 {
				continue
			}
			price, err1 := rawFloat(r[0])
			vol, err2 := rawFloat(r[1])
			ts, err3 := rawFloat(r[2])
			if err1 != nil || err2 != nil || err3 != nil || price <= 0 {
				continue
			}
			k.addTrade(symbol, time.UnixMilli(int64(ts*1000)), price, vol)
		}
	}
	return k.snapshot(symbol), nil
}

func (k *KrakenTrades) addTrade(symbol string, at time.Time, price, vol float64) {
	bucket := at.Truncate(k.interval)
	bars := k.candle[symbol]
	if n := len(bars); n > 0 && !bucket.After(bars[n-1].Time) {
		if bucket.Equal(bars[n-1].Time) {
			c := &bars[n-1]
			c.High, c.Low = math.Max(c.High, price), math.Min(c.Low, price)
			c.Close = price
			c.Volume += vol
			k.last[symbol] = price
		}
		return // an older trade than the current candle: it can't change a finished one
	}
	bars = append(bars, strategy.Bar{Time: bucket, Open: price, High: price, Low: price, Close: price, Volume: vol})
	if len(bars) > krakenTradesKeep {
		bars = bars[len(bars)-krakenTradesKeep:]
	}
	k.candle[symbol] = bars
	k.last[symbol] = price
}

func (k *KrakenTrades) snapshot(symbol string) Snapshot {
	snap := Snapshot{Last: k.last[symbol]}
	now := k.now()
	for _, b := range k.candle[symbol] {
		if b.Time.Add(k.interval + CloseGrace).After(now) {
			forming := b
			snap.Forming = &forming
			continue
		}
		snap.Closed = append(snap.Closed, b)
	}
	return snap
}
