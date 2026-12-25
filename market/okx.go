package market

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"trendtraderv2025/m/v2/strategy"
)

// OKX reads perpetual-futures candles from OKX's public market-data endpoint (no API key).
type OKX struct {
	base     string
	interval time.Duration
	poll     time.Duration
	bar      string
	client   *http.Client
	now      func() time.Time
	cursor   candleCursor
}

const (
	okxPage  = 300 // most candles in one response
	okxPages = 3   // pages loaded at the start
)

// Daily candles use OKX's UTC version; its plain "1D" starts at 16:00 UTC.
var okxBars = map[int]string{1: "1m", 5: "5m", 15: "15m", 60: "1H", 240: "4H", 1440: "1Dutc"}

// NewOKX validates the candle interval and returns an OKX feed.
func NewOKX(base string, interval, poll time.Duration, client *http.Client) (*OKX, error) {
	bar, ok := okxBars[int(interval.Minutes())]
	if !ok {
		return nil, fmt.Errorf("okx does not offer %v candles here (use 1, 5, 15, 60, 240 or 1440 minutes)", interval)
	}
	return &OKX{base: strings.TrimRight(base, "/"), interval: interval, poll: poll, bar: bar, client: client, now: time.Now}, nil
}

func (o *OKX) Name() string             { return "OKX perps" }
func (o *OKX) Simulated() bool          { return false }
func (o *OKX) Interval() time.Duration  { return o.interval }
func (o *OKX) PollEvery() time.Duration { return o.poll }

// okxSymbol converts "BTC/USD" to "BTC-USDT-SWAP".
func okxSymbol(symbol string) string {
	base, _, _ := strings.Cut(strings.ToUpper(symbol), "/")
	return base + "-USDT-SWAP"
}

// Fetch returns recent candles for symbol.
func (o *OKX) Fetch(ctx context.Context, symbol string) (Snapshot, error) {
	limit, pages := okxPage, okxPages
	last, incremental := o.cursor.get(symbol)
	if incremental {
		need := int(o.now().Sub(last)/o.interval) + 3
		limit, pages = min(need, okxPage), min((need-1)/okxPage+1, okxPages)
	}
	var bars []strategy.Bar
	after := ""
	for range pages {
		page, err := o.page(ctx, symbol, limit, after)
		if err != nil {
			return Snapshot{}, err
		}
		bars = append(bars, page...)
		if len(page) < limit {
			break
		}
		oldest := page[0].Time
		for _, b := range page {
			if b.Time.Before(oldest) {
				oldest = b.Time
			}
		}
		after = strconv.FormatInt(oldest.UnixMilli(), 10) // the next page is older than this
	}
	snap, err := buildSnapshot(bars, o.interval, o.now(), incremental)
	if err == nil {
		o.cursor.advance(symbol, snap)
	}
	return snap, err
}

func (o *OKX) page(ctx context.Context, symbol string, limit int, after string) ([]strategy.Bar, error) {
	q := url.Values{"instId": {okxSymbol(symbol)}, "bar": {o.bar}, "limit": {strconv.Itoa(limit)}}
	if after != "" {
		q.Set("after", after)
	}
	resp, err := get(ctx, o.client, o.base+"/api/v5/market/candles?"+q.Encode())
	if err != nil {
		return nil, err
	}
	defer drainClose(resp.Body)
	var body struct {
		Code string              `json:"code"`
		Msg  string              `json:"msg"`
		Data [][]json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("bad response: %w", err)
	}
	if body.Code != "0" {
		return nil, fmt.Errorf("okx error %s: %s", body.Code, body.Msg)
	}
	var bars []strategy.Bar
	for _, c := range body.Data { // [ms, open, high, low, close, contracts, coins, quote, confirmed]
		if len(c) < 7 {
			continue
		}
		if b, ok := weexBar(c[0], c[1], c[2], c[3], c[4], c[6]); ok {
			bars = append(bars, b)
		}
	}
	return bars, nil
}
