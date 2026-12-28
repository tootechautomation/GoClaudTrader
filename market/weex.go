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

// Weex reads perpetual-futures candles from WEEX's public market-data endpoint (no API key).
// The base URL is configurable (monitor.weexBaseUrl), and the parser accepts both
// the array and object candle layouts WEEX has used, with or without an envelope.
type Weex struct {
	base     string
	interval time.Duration
	poll     time.Duration
	period   string
	client   *http.Client
	now      func() time.Time
	cursor   candleCursor
}

const weexMaxCandles = 1000

var weexPeriods = map[int]string{1: "1m", 5: "5m", 15: "15m", 30: "30m", 60: "1h", 240: "4h", 1440: "1d"}

// NewWeex validates the candle interval and returns a WEEX feed.
func NewWeex(base string, interval, poll time.Duration, client *http.Client) (*Weex, error) {
	period, ok := weexPeriods[int(interval.Minutes())]
	if !ok {
		return nil, fmt.Errorf("weex does not offer %v candles (use 1, 5, 15, 30, 60, 240 or 1440 minutes)", interval)
	}
	return &Weex{base: strings.TrimRight(base, "/"), interval: interval, poll: poll, period: period, client: client, now: time.Now}, nil
}

func (w *Weex) Name() string             { return "WEEX perps" }
func (w *Weex) Simulated() bool          { return false }
func (w *Weex) Interval() time.Duration  { return w.interval }
func (w *Weex) PollEvery() time.Duration { return w.poll }

// weexSymbol converts "BTC/USD" or "BTC/USDT" to "BTCUSDT". WEEX quotes in USDT.
func weexSymbol(symbol string) string {
	s := strings.ToUpper(strings.ReplaceAll(symbol, "/", ""))
	if strings.HasSuffix(s, "USD") {
		s += "T"
	}
	return s
}

// Fetch returns recent candles for symbol.
func (w *Weex) Fetch(ctx context.Context, symbol string) (Snapshot, error) {
	// The first poll loads history; later polls ask only for what's new, plus a margin.
	limit := weexMaxCandles
	last, incremental := w.cursor.get(symbol)
	if incremental {
		limit = min(int(w.now().Sub(last)/w.interval)+3, weexMaxCandles)
	}
	q := url.Values{"symbol": {weexSymbol(symbol)}, "interval": {w.period}, "limit": {strconv.Itoa(limit)}}
	resp, err := get(ctx, w.client, w.base+"/capi/v3/market/klines?"+q.Encode())
	if err != nil {
		return Snapshot{}, err
	}
	defer drainClose(resp.Body)

	var raw json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return Snapshot{}, fmt.Errorf("bad response: %w", err)
	}
	bars, err := parseWeexBody(raw)
	if err != nil {
		return Snapshot{}, err
	}
	if !incremental && w.interval == time.Hour {
		if bars, err = w.older(ctx, symbol, bars, weexHourHistory); err != nil {
			return Snapshot{}, err
		}
	}
	snap, err := buildSnapshot(bars, w.interval, w.now(), incremental)
	if err == nil {
		w.cursor.advance(symbol, snap)
	}
	return snap, err
}

// The 50-day average on 1h candles needs 1200, more than one request returns.
const weexHourHistory, weexPage = 1400, 100

// older adds earlier candles, a page at a time, until there are want of them or no more.
func (w *Weex) older(ctx context.Context, symbol string, bars []strategy.Bar, want int) ([]strategy.Bar, error) {
	for len(bars) > 0 && len(bars) < want {
		first := bars[0].Time
		for _, b := range bars {
			if b.Time.Before(first) {
				first = b.Time
			}
		}
		end := first.Add(-time.Millisecond)
		q := url.Values{"symbol": {weexSymbol(symbol)}, "interval": {w.period}, "limit": {strconv.Itoa(weexPage)},
			"startTime": {strconv.FormatInt(end.Add(-weexPage*w.interval).UnixMilli(), 10)}, "endTime": {strconv.FormatInt(end.UnixMilli(), 10)}}
		resp, err := get(ctx, w.client, w.base+"/capi/v3/market/historyKlines?"+q.Encode())
		if err != nil {
			return nil, err
		}
		var raw json.RawMessage
		err = json.NewDecoder(resp.Body).Decode(&raw)
		drainClose(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("bad response: %w", err)
		}
		page, err := parseWeexBody(raw)
		if err != nil {
			return nil, err
		}
		added := 0
		for _, b := range page {
			if b.Time.Before(first) {
				bars = append(bars, b)
				added++
			}
		}
		if added == 0 {
			break
		}
	}
	return bars, nil
}

func parseWeexBody(raw json.RawMessage) ([]strategy.Bar, error) {
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "{") {
		var env struct {
			Code json.RawMessage `json:"code"`
			Msg  string          `json:"msg"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			return nil, fmt.Errorf("bad response: %w", err)
		}
		code := strings.Trim(string(env.Code), `" `)
		if code != "" && code != "00000" && code != "0" && code != "200" {
			return nil, fmt.Errorf("weex error %s: %s", code, env.Msg)
		}
		raw = env.Data
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("bad candle data: %w", err)
	}
	bars := make([]strategy.Bar, 0, len(rows))
	for _, row := range rows {
		if b, ok := parseWeexRow(row); ok {
			bars = append(bars, b)
		}
	}
	return bars, nil
}

func parseWeexRow(row json.RawMessage) (strategy.Bar, bool) {
	var cols []json.RawMessage
	if json.Unmarshal(row, &cols) == nil {
		if len(cols) < 6 {
			return strategy.Bar{}, false
		}
		return weexBar(cols[0], cols[1], cols[2], cols[3], cols[4], cols[5])
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(row, &obj) != nil {
		return strategy.Bar{}, false
	}
	pick := func(keys ...string) json.RawMessage {
		for _, k := range keys {
			if v, ok := obj[k]; ok {
				return v
			}
		}
		return nil
	}
	return weexBar(pick("ts", "time", "timestamp"), pick("open"), pick("high"), pick("low"), pick("close"), pick("baseVol", "volume", "vol"))
}

func weexBar(ts, o, h, l, c, v json.RawMessage) (strategy.Bar, bool) {
	ms, err := strconv.ParseInt(strings.Trim(string(ts), `" `), 10, 64)
	if err != nil {
		return strategy.Bar{}, false
	}
	vals := [4]float64{}
	for i, raw := range []json.RawMessage{o, h, l, c} {
		if vals[i], err = rawFloat(raw); err != nil {
			return strategy.Bar{}, false
		}
	}
	vol, _ := rawFloat(v) // volume is informational; a missing value is not fatal
	return strategy.Bar{Time: time.UnixMilli(ms), Open: vals[0], High: vals[1], Low: vals[2], Close: vals[3], Volume: vol}, true
}
