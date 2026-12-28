package bench

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The history the test runs on: Binance perpetual futures, public files. The dates are
// fixed so that every run, before and after a change, sees the same prices.
var (
	From = time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	To   = time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
)

const archive = "https://data.binance.vision/data/futures/um"

// Bar is a 15m candle; T is its open time in Unix seconds, B the volume bought at market.
type Bar struct {
	T                int64
	O, H, L, C, V, B float64
}

// Met is open interest and positioning at a time.
type Met struct {
	T                      int64
	OI, TopRatio, AllRatio float64
}

// Fund is a funding payment.
type Fund struct {
	T int64
	R float64
}

// Coin is one coin's history.
type Coin struct {
	Bars []Bar
	Met  []Met
	Fund []Fund
}

var client = &http.Client{Timeout: time.Minute}

// get fetches a public file; a missing one is nil with no error.
func get(ctx context.Context, link string) ([]byte, error) {
	var last error
	for attempt := range 4 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err == nil {
			body, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			switch {
			case resp.StatusCode == http.StatusNotFound:
				return nil, nil
			case resp.StatusCode == http.StatusOK && readErr == nil:
				return body, nil
			}
			err = fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		last = err
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * time.Second):
		}
	}
	return nil, fmt.Errorf("%s: %w", link, last)
}

// tables downloads zipped CSV files, a few at a time, and returns their rows in order.
func tables(ctx context.Context, links []string) ([][]string, error) {
	parts := make([][][]string, len(links))
	errs := make([]error, len(links))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 12)
	for i, link := range links {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			raw, err := get(ctx, link)
			if err != nil || raw == nil {
				errs[i] = err
				return
			}
			z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
			if err != nil || len(z.File) == 0 {
				errs[i] = fmt.Errorf("%s: not a zip file", link)
				return
			}
			f, err := z.File[0].Open()
			if err != nil {
				errs[i] = err
				return
			}
			defer f.Close()
			text, err := io.ReadAll(f)
			if err != nil {
				errs[i] = err
				return
			}
			for _, line := range strings.Split(strings.TrimSpace(string(text)), "\n") {
				parts[i] = append(parts[i], strings.Split(strings.TrimSpace(line), ","))
			}
		}()
	}
	wg.Wait()
	var out [][]string
	for i, p := range parts {
		if errs[i] != nil {
			return nil, errs[i]
		}
		out = append(out, p...)
	}
	return out, nil
}

func number(s string) float64 {
	v, _ := strconv.ParseFloat(strings.Trim(s, `"`), 64)
	return v
}

func download(ctx context.Context, coin string) (Coin, error) {
	var out Coin
	s := coin + "USDT"
	var klines, funding, metrics []string
	lastMonth := time.Date(To.Year(), To.Month(), 1, 0, 0, 0, 0, time.UTC)
	for m := From; m.Before(lastMonth); m = m.AddDate(0, 1, 0) {
		klines = append(klines, fmt.Sprintf("%s/monthly/klines/%s/15m/%s-15m-%s.zip", archive, s, s, m.Format("2006-01")))
		funding = append(funding, fmt.Sprintf("%s/monthly/fundingRate/%s/%s-fundingRate-%s.zip", archive, s, s, m.Format("2006-01")))
	}
	for d := lastMonth; d.Before(To); d = d.AddDate(0, 0, 1) {
		klines = append(klines, fmt.Sprintf("%s/daily/klines/%s/15m/%s-15m-%s.zip", archive, s, s, d.Format("2006-01-02")))
	}
	for d := From; d.Before(To); d = d.AddDate(0, 0, 1) {
		metrics = append(metrics, fmt.Sprintf("%s/daily/metrics/%s/%s-metrics-%s.zip", archive, s, s, d.Format("2006-01-02")))
	}
	rows, err := tables(ctx, klines)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		t, err := strconv.ParseInt(r[0], 10, 64)
		if err != nil || len(r) < 10 {
			continue // a header line
		}
		if t > 1e14 {
			t /= 1000 // some files use microseconds
		}
		out.Bars = append(out.Bars, Bar{t / 1000, number(r[1]), number(r[2]), number(r[3]), number(r[4]), number(r[5]), number(r[9])})
	}
	if rows, err = tables(ctx, funding); err != nil {
		return out, err
	}
	for _, r := range rows {
		if t, err := strconv.ParseInt(r[0], 10, 64); err == nil {
			out.Fund = append(out.Fund, Fund{t / 1000, number(r[len(r)-1])})
		}
	}
	if rows, err = tables(ctx, metrics); err != nil {
		return out, err
	}
	for _, r := range rows {
		t, err := time.Parse("2006-01-02 15:04:05", strings.Trim(r[0], `"`))
		if err != nil || len(r) < 7 {
			continue
		}
		out.Met = append(out.Met, Met{t.Unix(), number(r[2]), number(r[5]), number(r[6])})
	}
	if len(out.Bars) == 0 {
		return out, fmt.Errorf("no history for %s", coin)
	}
	return out, nil
}

// cached reads a value from dir, or makes it and keeps it there.
func cached[T any](dir, name string, make func() (T, error)) (T, error) {
	var out T
	path := filepath.Join(dir, name+".gob")
	if f, err := os.Open(path); err == nil {
		defer f.Close()
		if err := gob.NewDecoder(f).Decode(&out); err != nil {
			return out, fmt.Errorf("%s is damaged, delete it: %w", path, err)
		}
		return out, nil
	}
	out, err := make()
	if err != nil {
		return out, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return out, err
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(out); err != nil {
		return out, err
	}
	if err := os.WriteFile(path+".tmp", buf.Bytes(), 0o644); err != nil {
		return out, err
	}
	return out, os.Rename(path+".tmp", path)
}

// greed is the fear and greed index by day since 1970.
func greed(ctx context.Context) (map[int64]float64, error) {
	raw, err := get(ctx, "https://api.alternative.me/fng/?limit=0")
	if err != nil {
		return nil, err
	}
	var body struct {
		Data []struct{ Value, Timestamp string }
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("fear and greed: %w", err)
	}
	out := map[int64]float64{}
	for _, d := range body.Data {
		out[int64(number(d.Timestamp))/86400] = number(d.Value)
	}
	return out, nil
}
