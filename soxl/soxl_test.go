package soxl

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"trendtraderv2025/m/v2/config"
)

func cfg() config.SOXLConfig {
	return config.SOXLConfig{Equity: 10000, AverageDays: 30, TargetVolPct: 40, BandPct: 10, CostPct: 0.05}
}

// path makes n days that drift by step, with an alternating wiggle.
func path(n int, step, wiggle float64) []Day {
	p, out := 100.0, []Day{}
	for i := 0; i < n; i++ {
		w := wiggle
		if i%2 == 1 {
			w = -wiggle
		}
		p *= 1 + step + w
		out = append(out, Day{Date: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format(time.DateOnly), Close: p})
	}
	return out
}

func TestMakePlan(t *testing.T) {
	calm, _ := MakePlan(path(60, .005, .001), cfg())
	wild, _ := MakePlan(path(60, .005, .05), cfg())
	down, _ := MakePlan(path(60, -.005, .001), cfg())
	if calm.Target != 1 || wild.Target <= 0 || wild.Target >= .6 || down.Target != 0 {
		t.Errorf("targets: calm %v, wild %v, down %v", calm.Target, wild.Target, down.Target)
	}
	if math.Abs(wild.Target*wild.Volatility-.4) > 1e-9 {
		t.Errorf("wild should be sized to 40%%: %+v", wild)
	}
	if _, ok := MakePlan(path(29, .005, .001), cfg()); ok {
		t.Error("too little history was accepted")
	}
}

func TestDecide(t *testing.T) {
	a := NewAccount(10000)
	step := func(target, price float64) Entry {
		e := a.Decide(time.Now(), "2026-01-02", Plan{Price: price, Target: target}, cfg())
		a.Apply(e)
		if a.Cash < 0 || math.Abs(e.Equity-a.Equity(price)) > 1e-9 {
			t.Fatalf("bad books: %+v", e)
		}
		return e
	}
	if e := step(.5, 40); e.Action != "buy" || e.Traded != 124 || math.Abs(e.Cost-2.48) > 1e-9 {
		t.Errorf("%+v", e)
	}
	if e := step(.55, 40); e.Action != "none" { // within the 10-point band
		t.Errorf("%+v", e)
	}
	if e := step(1, 40); e.Action != "buy" {
		t.Errorf("%+v", e)
	}
	if e := step(0, 38); e.Action != "sell" || a.Shares != 0 {
		t.Errorf("%+v", e)
	}
	a.Shares, a.Cash = 1, 100000
	if e := step(0, 40); e.Action != "sell" { // a small holding is still sold when the target is zero
		t.Errorf("%+v", e)
	}
}

// server plays Yahoo and WEEX for a session ending at end.
func server(t *testing.T, days []Day, end, priceAt time.Time) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "klines") {
			fmt.Fprint(w, `[[2000,"0","0","0","44.0"],[1000,"0","0","0","43.0"]]`)
			return
		}
		var ts, cl []string
		for _, d := range days {
			at, _ := time.ParseInLocation(time.DateOnly, d.Date, newYork)
			ts, cl = append(ts, fmt.Sprint(at.Add(9*time.Hour+30*time.Minute).Unix())), append(cl, fmt.Sprint(d.Close))
		}
		fmt.Fprintf(w, `{"chart":{"error":null,"result":[{"meta":{"dataGranularity":"1d","regularMarketPrice":%v,"regularMarketTime":%d,"currentTradingPeriod":{"regular":{"start":%d,"end":%d}}},
			"timestamp":[%s,1],"indicators":{"quote":[{"close":[%s,null]}]}}]}}`,
			days[len(days)-1].Close, priceAt.Unix(), end.Add(-390*time.Minute).Unix(), end.Unix(), strings.Join(ts, ","), strings.Join(cl, ","))
	}))
	t.Cleanup(s.Close)
	return s
}

func TestDecidesOnceNearTheClose(t *testing.T) {
	days := path(60, .005, .001)
	last := days[len(days)-1].Date
	at := func(h, m int) time.Time {
		d, _ := time.ParseInLocation(time.DateOnly, last, newYork)
		return d.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute)
	}
	c := cfg()
	dir := t.TempDir()
	end := at(16, 0)
	open := func(now, priceAt time.Time) *Tracker {
		s := server(t, days, end, priceAt)
		c.BaseURL = s.URL
		tr, err := Open(c, dir, s.URL)
		if err != nil {
			t.Fatal(err)
		}
		tr.now = func() time.Time { return now }
		return tr
	}

	tr := open(at(15, 50), at(15, 50))
	if wait := tr.Check(context.Background()); tr.acct.Last != nil || wait != 5*time.Minute {
		t.Errorf("early: decided %v, wait %v", tr.acct.Last, wait)
	}
	tr = open(at(15, 55), at(15, 30)) // the price is 30 minutes old by the close
	if tr.Check(context.Background()); tr.acct.Last != nil {
		t.Error("acted on an old price")
	}
	orders := 0
	tr = open(at(15, 55), at(15, 55))
	tr.OnChange = func(string) { orders++ }
	tr.Check(context.Background())
	tr.Check(context.Background())
	if orders != 1 || tr.acct.Shares == 0 {
		t.Errorf("orders %d, shares %v", orders, tr.acct.Shares)
	}
	held := tr.acct.Shares

	tr = open(at(16, 10), at(16, 0)) // restarted: remembers, and doesn't decide again
	tr.Check(context.Background())
	if b, _ := os.ReadFile(tr.path); tr.acct.Shares != held || strings.Count(string(b), "\n") != 1 {
		t.Errorf("after a restart: shares %v, record %s", tr.acct.Shares, b)
	}
	if text := strings.Join(tr.Lines(), "\n"); !strings.Contains(text, "after hours 44.00") || !strings.Contains(text, "BUY") {
		t.Error(text)
	}

	for i := range days { // a 10-for-1 split restates every price
		days[i].Close /= 10
	}
	tr = open(at(16, 20), at(16, 0))
	tr.Check(context.Background())
	tr.Check(context.Background())
	if math.Abs(tr.acct.Shares-held*10) > 1e-6 || math.Abs(tr.acct.DrawdownPct(tr.quote.Price)) > 1 {
		t.Errorf("split: shares %v, want %v", tr.acct.Shares, held*10)
	}
	tr = open(at(16, 25), at(16, 0))
	tr.Check(context.Background())
	if math.Abs(tr.acct.Shares-held*10) > 1e-6 {
		t.Errorf("the split was counted again after a restart: %v", tr.acct.Shares)
	}
}

func TestRejectsPricesThatAreNotDaily(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"chart":{"result":[{"meta":{"dataGranularity":"1mo","regularMarketPrice":5},"timestamp":[1],"indicators":{"quote":[{"close":[5]}]}}]}}`)
	}))
	defer s.Close()
	if _, err := FetchQuote(context.Background(), s.Client(), s.URL, time.Now()); err == nil || !strings.Contains(err.Error(), "not daily") {
		t.Errorf("err = %v", err)
	}
}
