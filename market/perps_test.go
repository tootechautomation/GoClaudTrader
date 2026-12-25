package market

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOKXPagesBackThenAsksOnlyForNew(t *testing.T) {
	const start = 1700000040
	newest := int64(start + 699*60) // 700 candles exist
	var limits []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("instId") != "BTC-USDT-SWAP" || q.Get("bar") != "1m" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		limits = append(limits, q.Get("limit"))
		var limit int
		fmt.Sscan(q.Get("limit"), &limit)
		from := newest
		if a := q.Get("after"); a != "" {
			var ms int64
			fmt.Sscan(a, &ms)
			from = ms/1000 - 60
		}
		var rows []string
		for ts := from; ts >= start && len(rows) < limit; ts -= 60 {
			rows = append(rows, fmt.Sprintf(`["%d","100","101","99","100","9","2.5","250","1"]`, ts*1000))
		}
		fmt.Fprintf(w, `{"code":"0","msg":"","data":[%s]}`, strings.Join(rows, ","))
	}))
	defer s.Close()
	o, err := NewOKX(s.URL, time.Minute, time.Second, s.Client())
	if err != nil {
		t.Fatal(err)
	}
	o.now = func() time.Time { return time.Unix(newest+65, 0) }
	snap, err := o.Fetch(context.Background(), "BTC/USD")
	if err != nil || len(snap.Closed) != 700 || snap.Closed[0].Volume != 2.5 {
		t.Fatalf("got %d candles, err %v", len(snap.Closed), err)
	}
	if _, err := o.Fetch(context.Background(), "BTC/USD"); err != nil || len(limits) != 4 || limits[3] != "4" {
		t.Errorf("limits %v, err %v", limits, err)
	}
}

func TestOKXError(t *testing.T) {
	s := server(t, 200, `{"code":"51001","msg":"Instrument ID does not exist","data":[]}`, nil)
	o, _ := NewOKX(s.URL, time.Minute, time.Second, s.Client())
	if _, err := o.Fetch(context.Background(), "NOPE/USD"); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("err = %v", err)
	}
}

func TestKalshiPricesPerCoin(t *testing.T) {
	quote := func(p string) string { return fmt.Sprintf(`{"open":%s,"high":%s,"low":%s,"close":%s}`, p, p, p, p) }
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/margin/markets/KXBTCPERP":
			fmt.Fprint(w, `{"market":{"contract_size":"0.0001"}}`)
		case "/margin/markets/KXBTCPERP/candlesticks":
			fmt.Fprintf(w, `{"candlesticks":[
				{"end_period_ts":1700002800,"price":%s,"bid":%s,"ask":%s,"volume":"20000"},
				{"end_period_ts":1700006400,"price":%s,"bid":%s,"ask":%s,"volume":"0"}]}`,
				quote(`"5.0"`), quote(`"4.9"`), quote(`"5.1"`), quote(`null`), quote(`"5.0"`), quote(`"5.2"`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	k, err := NewKalshi(s.URL, time.Hour, time.Second, 100, s.Client())
	if err != nil {
		t.Fatal(err)
	}
	k.now = func() time.Time { return time.Unix(1700006500, 0) }
	snap, err := k.Fetch(context.Background(), "BTC/USD")
	if err != nil || len(snap.Closed) != 2 {
		t.Fatalf("got %+v, err %v", snap, err)
	}
	near := func(a, b float64) bool { return a-b < 1e-6 && b-a < 1e-6 }
	a, b := snap.Closed[0], snap.Closed[1]
	if a.Time.Unix() != 1699999200 || !near(a.Close, 50000) || !near(a.Volume, 2) {
		t.Errorf("first candle: %+v", a)
	}
	if !near(b.Close, 51000) { // no trades: the middle of the quotes
		t.Errorf("quiet candle: %+v", b)
	}
}
