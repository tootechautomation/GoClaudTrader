package market

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

// Kalshi reads perpetual-futures candles from Kalshi's public API (no API key). Kalshi
// has 1m and 1h candles; other sizes are combined from those. Its daily candles start at
// midnight New York time, so daily candles are combined from hours to match the rest.
type Kalshi struct {
	base     string
	interval time.Duration
	poll     time.Duration
	history  int // candles to load at the start
	client   *http.Client
	now      func() time.Time
	cursor   candleCursor

	mu   sync.Mutex
	size map[string]float64
}

// kalshiMaxCandles is a little under the 5000 allowed in one response.
const kalshiMaxCandles = 4900

// NewKalshi returns a feed of 1m or 1h candles.
func NewKalshi(base string, interval, poll time.Duration, history int, client *http.Client) (*Kalshi, error) {
	if interval != time.Minute && interval != time.Hour {
		return nil, fmt.Errorf("kalshi does not offer %v candles directly (use 1m or 1h)", interval)
	}
	return &Kalshi{base: strings.TrimRight(base, "/"), interval: interval, poll: poll, history: min(history, kalshiMaxCandles),
		client: client, now: time.Now, size: map[string]float64{}}, nil
}

func (k *Kalshi) Name() string             { return "Kalshi perps" }
func (k *Kalshi) Simulated() bool          { return false }
func (k *Kalshi) Interval() time.Duration  { return k.interval }
func (k *Kalshi) PollEvery() time.Duration { return k.poll }

// kalshiTicker converts "BTC/USD" to "KXBTCPERP".
func kalshiTicker(symbol string) string {
	base, _, _ := strings.Cut(strings.ToUpper(symbol), "/")
	return "KX" + base + "PERP"
}

func (k *Kalshi) json(ctx context.Context, path string, out any) error {
	resp, err := get(ctx, k.client, k.base+path)
	if err != nil {
		return err
	}
	defer drainClose(resp.Body)
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("bad response: %w", err)
	}
	return nil
}

// contractSize is how much of the coin one contract covers. Prices are quoted per contract.
func (k *Kalshi) contractSize(ctx context.Context, ticker string) (float64, error) {
	k.mu.Lock()
	size := k.size[ticker]
	k.mu.Unlock()
	if size > 0 {
		return size, nil
	}
	var body struct {
		Market struct {
			ContractSize json.RawMessage `json:"contract_size"`
		} `json:"market"`
	}
	if err := k.json(ctx, "/margin/markets/"+url.PathEscape(ticker), &body); err != nil {
		return 0, err
	}
	size, err := rawFloat(body.Market.ContractSize)
	if err != nil || size <= 0 {
		return 0, fmt.Errorf("kalshi: no contract size for %s", ticker)
	}
	k.mu.Lock()
	k.size[ticker] = size
	k.mu.Unlock()
	return size, nil
}

type kalshiOHLC struct {
	Open, High, Low, Close json.RawMessage
}

func (o kalshiOHLC) values() (v [4]float64, ok bool) {
	for i, raw := range []json.RawMessage{o.Open, o.High, o.Low, o.Close} {
		f, err := rawFloat(raw)
		if err != nil || f <= 0 {
			return v, false
		}
		v[i] = f
	}
	return v, true
}

// Fetch returns recent candles for symbol, priced per coin.
func (k *Kalshi) Fetch(ctx context.Context, symbol string) (Snapshot, error) {
	ticker := kalshiTicker(symbol)
	size, err := k.contractSize(ctx, ticker)
	if err != nil {
		return Snapshot{}, err
	}
	now := k.now()
	start := now.Add(-time.Duration(k.history) * k.interval)
	last, incremental := k.cursor.get(symbol)
	if incremental && last.After(start) {
		start = last
	}
	q := url.Values{
		"period_interval": {strconv.Itoa(int(k.interval.Minutes()))},
		"start_ts":        {strconv.FormatInt(start.Unix(), 10)},
		"end_ts":          {strconv.FormatInt(now.Add(k.interval).Unix(), 10)}, // include the candle in progress
	}
	var body struct {
		Candles []struct {
			End    int64           `json:"end_period_ts"`
			Price  kalshiOHLC      `json:"price"`
			Bid    kalshiOHLC      `json:"bid"`
			Ask    kalshiOHLC      `json:"ask"`
			Volume json.RawMessage `json:"volume"`
		} `json:"candlesticks"`
	}
	if err := k.json(ctx, "/margin/markets/"+url.PathEscape(ticker)+"/candlesticks?"+q.Encode(), &body); err != nil {
		return Snapshot{}, err
	}
	var bars []strategy.Bar
	for _, c := range body.Candles {
		v, ok := c.Price.values()
		if !ok { // nothing traded: use the middle of the quotes
			b, okB := c.Bid.values()
			a, okA := c.Ask.values()
			if !okA || !okB {
				continue
			}
			for i := range v {
				v[i] = (a[i] + b[i]) / 2
			}
		}
		vol, _ := rawFloat(c.Volume)
		bars = append(bars, strategy.Bar{Time: time.Unix(c.End, 0).Add(-k.interval),
			Open: v[0] / size, High: v[1] / size, Low: v[2] / size, Close: v[3] / size, Volume: vol * size})
	}
	snap, err := buildSnapshot(bars, k.interval, now, incremental)
	if err == nil {
		k.cursor.advance(symbol, snap)
	}
	return snap, err
}
