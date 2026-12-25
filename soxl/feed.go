package soxl

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // New York time must work on any computer
)

// Quote is SOXL's daily history and the state of the current session.
type Quote struct {
	Days                    []Day // the last may be today's, still in progress
	Price                   float64
	PriceAt                 time.Time
	SessionOpen, SessionEnd time.Time // the end is earlier on half days
}

var newYork = func() *time.Location {
	l, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err)
	}
	return l
}()

// NYDate is the New York calendar date of t.
func NYDate(t time.Time) string { return t.In(newYork).Format(time.DateOnly) }

func getJSON(ctx context.Context, client *http.Client, link string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; GoTrendTrader)")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("no connection to %s", req.URL.Host)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return fmt.Errorf("%s returned HTTP %d", req.URL.Host, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// FetchQuote reads daily prices from Yahoo Finance's public chart data. It is free and needs no
// key, but it's unofficial and could change without notice. since is the oldest day wanted.
func FetchQuote(ctx context.Context, client *http.Client, base string, since time.Time) (Quote, error) {
	var body struct {
		Chart struct {
			Error  *struct{ Description string }
			Result []struct {
				Meta struct {
					Granularity   string  `json:"dataGranularity"`
					Price         float64 `json:"regularMarketPrice"`
					At            int64   `json:"regularMarketTime"`
					TradingPeriod struct {
						Regular struct{ Start, End int64 }
					} `json:"currentTradingPeriod"`
				}
				Timestamp  []int64
				Indicators struct {
					Quote []struct{ Close []*float64 }
				}
			}
		}
	}
	// Exact dates, because a long named range such as "max" is answered with monthly prices.
	q := url.Values{"interval": {"1d"}, "period1": {strconv.FormatInt(since.Unix(), 10)}, "period2": {strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 10)}}
	if err := getJSON(ctx, client, strings.TrimRight(base, "/")+"/v8/finance/chart/SOXL?"+q.Encode(), &body); err != nil {
		return Quote{}, err
	}
	if body.Chart.Error != nil {
		return Quote{}, fmt.Errorf("price feed: %s", body.Chart.Error.Description)
	}
	if len(body.Chart.Result) == 0 || len(body.Chart.Result[0].Indicators.Quote) == 0 {
		return Quote{}, fmt.Errorf("price feed: empty response")
	}
	r := body.Chart.Result[0]
	if r.Meta.Granularity != "1d" {
		return Quote{}, fmt.Errorf("price feed: sent %q prices, not daily ones", r.Meta.Granularity)
	}
	out := Quote{Price: r.Meta.Price, PriceAt: time.Unix(r.Meta.At, 0),
		SessionOpen: time.Unix(r.Meta.TradingPeriod.Regular.Start, 0), SessionEnd: time.Unix(r.Meta.TradingPeriod.Regular.End, 0)}
	closes := r.Indicators.Quote[0].Close
	for i, t := range r.Timestamp {
		if i >= len(closes) || closes[i] == nil || *closes[i] <= 0 {
			continue
		}
		d := Day{Date: NYDate(time.Unix(t, 0)), Close: *closes[i]}
		if n := len(out.Days); n > 0 && out.Days[n-1].Date == d.Date {
			out.Days[n-1] = d
			continue
		}
		out.Days = append(out.Days, d)
	}
	if out.Price <= 0 || len(out.Days) == 0 {
		return Quote{}, fmt.Errorf("price feed: no usable prices")
	}
	return out, nil
}

// FetchReference reads the price of WEEX's round-the-clock SOXL contract, to show where SOXL
// may open while the stock market is closed. It is public data and needs no key. It never
// affects a decision.
func FetchReference(ctx context.Context, client *http.Client, base string) (float64, error) {
	var rows [][]json.RawMessage
	if err := getJSON(ctx, client, strings.TrimRight(base, "/")+"/capi/v3/market/klines?symbol=SOXLUSDT&interval=1m&limit=2", &rows); err != nil {
		return 0, err
	}
	newest, price := int64(0), 0.0
	for _, r := range rows {
		if len(r) < 5 {
			continue
		}
		t, err1 := strconv.ParseInt(strings.Trim(string(r[0]), `"`), 10, 64)
		p, err2 := strconv.ParseFloat(strings.Trim(string(r[4]), `"`), 64)
		if err1 == nil && err2 == nil && t > newest && p > 0 {
			newest, price = t, p
		}
	}
	if price == 0 {
		return 0, fmt.Errorf("no reference price")
	}
	return price, nil
}
