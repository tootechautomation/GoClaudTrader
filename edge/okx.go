package edge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"
)

// okx reads OKX's public market data. No key or account is needed.
type okx struct {
	base   string
	client *http.Client
	gap    time.Duration // between requests, to stay inside the limits
	last   time.Time
}

func newOKX(base string) *okx {
	return &okx{base: base, client: &http.Client{Timeout: 15 * time.Second}, gap: 250 * time.Millisecond}
}

func (o *okx) get(ctx context.Context, path string, out any) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Until(o.last.Add(o.gap))):
	}
	o.last = time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "GoTrendTrader-Monitor/1.0")
	resp, err := o.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body := struct {
		Code, Msg string
		Data      json.RawMessage
	}{}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return fmt.Errorf("OKX: bad response (%s)", resp.Status)
	}
	if body.Code != "0" {
		return fmt.Errorf("OKX: %s %s", body.Code, body.Msg)
	}
	return json.Unmarshal(body.Data, out)
}

func num(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }

func millis(s string) int64 { v, _ := strconv.ParseInt(s, 10, 64); return v / 1000 }

// rows fetches lists of strings, the first being a time in milliseconds, going back page by
// page (param asks for rows before a time) until the oldest is before since.
func (o *okx) rows(ctx context.Context, first, older, param string, since int64) ([][]string, error) {
	var all [][]string
	path := first
	for {
		var page [][]string
		if err := o.get(ctx, path, &page); err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		all = append(all, page...)
		oldest := page[len(page)-1][0]
		if millis(oldest) <= since || (len(all) > len(page) && all[len(all)-len(page)-1][0] == oldest) {
			break
		}
		path = older + "&" + param + "=" + oldest
	}
	return all, nil
}

// update brings a coin's candles up to now, loading history the first time and after a gap.
func (o *okx) update(ctx context.Context, coin string, bars []Bar, keep int) ([]Bar, error) {
	now := time.Now().Unix()
	since := now - int64(keep)*barSec
	if n := len(bars); n > 0 {
		since = bars[n-1].T - 20*barSec // re-read a little: the derivatives figures can arrive late
	}
	inst := coin + "-USDT-SWAP"
	candlePath := "/api/v5/market/candles?bar=5m&limit=300&instId=" + inst
	raw, err := o.rows(ctx, candlePath, "/api/v5/market/history-candles?bar=5m&limit=300&instId="+inst, "after", since)
	if err != nil {
		return bars, err
	}
	// Open interest and taker volume are only needed for the last day or so.
	recent := max(since, now-2*day*barSec)
	oiPath := "/api/v5/rubik/stat/contracts/open-interest-history?period=5m&limit=100&instId=" + inst
	oiRows, err := o.rows(ctx, oiPath, oiPath, "end", recent)
	if err != nil {
		return bars, err
	}
	takerPath := "/api/v5/rubik/stat/taker-volume-contract?period=5m&limit=100&instId=" + inst
	takerRows, err := o.rows(ctx, takerPath, takerPath, "end", max(since, now-day*barSec/2))
	if err != nil {
		return bars, err
	}
	return merge(bars, raw, oiRows, takerRows, keep), nil
}

// merge adds finished candles (time, open, high, low, close, contracts, coins, ..., done)
// and fills in open interest (time, contracts) and the share bought (time, sold, bought).
func merge(bars []Bar, candles, oi, taker [][]string, keep int) []Bar {
	byTime := map[int64]Bar{}
	for _, b := range bars {
		byTime[b.T] = b
	}
	for _, r := range candles {
		if len(r) < 9 || r[8] != "1" {
			continue
		}
		t := millis(r[0]) + barSec
		b, seen := byTime[t]
		if !seen {
			b.Buy = num(r[6]) / 2 // until the real figure is known
		}
		b.T, b.O, b.H, b.L, b.C = t, num(r[1]), num(r[2]), num(r[3]), num(r[4])
		if v := num(r[6]); v != b.V {
			if b.V > 0 {
				b.Buy *= v / b.V
			}
			b.V = v
		}
		byTime[t] = b
	}
	for _, r := range oi {
		if b, ok := byTime[millis(r[0])+barSec]; ok && len(r) > 1 {
			b.OI = num(r[1])
			byTime[b.T] = b
		}
	}
	for _, r := range taker {
		if len(r) < 3 {
			continue
		}
		sold, bought := num(r[1]), num(r[2])
		if b, ok := byTime[millis(r[0])+barSec]; ok && sold+bought > 0 {
			b.Buy = b.V * bought / (sold + bought)
			byTime[b.T] = b
		}
	}
	out := make([]Bar, 0, len(byTime))
	for _, b := range byTime {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].T < out[j].T })
	return out[max(len(out)-keep, 0):]
}

// crowding reads the funding rate and the ratio of accounts long to short.
func (o *okx) crowding(ctx context.Context, coin string) (positioning, error) {
	var p positioning
	var funding []struct{ FundingRate string }
	inst := coin + "-USDT-SWAP"
	if err := o.get(ctx, "/api/v5/public/funding-rate?instId="+inst, &funding); err != nil {
		return p, err
	}
	var ratio [][]string
	if err := o.get(ctx, "/api/v5/rubik/stat/contracts/long-short-account-ratio-contract?period=5m&limit=1&instId="+inst, &ratio); err != nil {
		return p, err
	}
	if len(funding) > 0 {
		p.Funding = num(funding[0].FundingRate)
	}
	if len(ratio) > 0 && len(ratio[0]) > 1 {
		p.LongShort = num(ratio[0][1])
	}
	return p, nil
}
