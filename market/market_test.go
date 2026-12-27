package market

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/strategy"
)

func server(t *testing.T, status int, body string, check func(*http.Request)) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if check != nil {
			check(r)
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s
}

func TestKrakenParsesDocumentedResponse(t *testing.T) {
	now := time.Unix(1700000125, 0)
	body := `{"error":[],"result":{"XXBTZUSD":[
		[1700000000,"100.0","101.0","99.0","100.5","100.2","3.5",10],
		[1700000060,"100.5","102.0","100.0","101.5","101.0","4.5",12],
		[1700000120,"101.5","101.9","101.0","101.2","101.3","0.5",2]
	],"last":1700000060}}`
	s := server(t, 200, body, func(r *http.Request) {
		if r.URL.Path != "/0/public/OHLC" || r.URL.Query().Get("pair") != "XBTUSD" || r.URL.Query().Get("interval") != "1" {
			t.Errorf("unexpected request: %s", r.URL)
		}
	})
	k, err := NewKraken(s.URL, time.Minute, time.Second, s.Client())
	if err != nil {
		t.Fatal(err)
	}
	k.now = func() time.Time { return now }
	snap, err := k.Fetch(context.Background(), "BTC/USD")
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Closed) != 2 || snap.Closed[1].Close != 101.5 || snap.Closed[1].Volume != 4.5 {
		t.Errorf("closed = %+v", snap.Closed)
	}
	if snap.Forming == nil || snap.Forming.Close != 101.2 || snap.Last != 101.2 {
		t.Errorf("the newest candle should be treated as still forming: %+v", snap)
	}
}

func TestKrakenErrors(t *testing.T) {
	for name, tt := range map[string]struct {
		status int
		body   string
		want   string
	}{
		"api error":  {200, `{"error":["EQuery:Unknown asset pair"]}`, "Unknown asset pair"},
		"http error": {503, `down`, "503"},
		"not json":   {200, `<html>`, "bad response"},
		"no rows":    {200, `{"error":[],"result":{"XXBTZUSD":[],"last":1}}`, "no usable"},
	} {
		t.Run(name, func(t *testing.T) {
			s := server(t, tt.status, tt.body, nil)
			k, _ := NewKraken(s.URL, time.Minute, time.Second, s.Client())
			_, err := k.Fetch(context.Background(), "BTC/USD")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func TestKrakenRejectsUnsupportedInterval(t *testing.T) {
	if _, err := NewKraken("http://x", 7*time.Minute, time.Second, http.DefaultClient); err == nil {
		t.Fatal("expected an error")
	}
}

func TestKrakenPair(t *testing.T) {
	for in, want := range map[string]string{"BTC/USD": "XBTUSD", "eth/usd": "ETHUSD", "SOL/USDT": "SOLUSDT"} {
		if got := krakenPair(in); got != want {
			t.Errorf("%s: got %s", in, got)
		}
	}
}

func TestWeexLayouts(t *testing.T) {
	for name, body := range map[string]string{
		"envelope arrays, newest first": `{"code":"00000","msg":"success","data":[
			["1700000120000","101.5","101.9","101.0","101.2","0.5","50"],
			["1700000060000","100.5","102.0","100.0","101.5","4.5","450"],
			["1700000000000","100.0","101.0","99.0","100.5","3.5","350"]]}`,
		"bare arrays": `[
			["1700000000000","100.0","101.0","99.0","100.5","3.5","350"],
			["1700000060000","100.5","102.0","100.0","101.5","4.5","450"],
			["1700000120000","101.5","101.9","101.0","101.2","0.5","50"]]`,
		"objects": `{"code":200,"data":[
			{"ts":"1700000000000","open":"100.0","high":"101.0","low":"99.0","close":"100.5","baseVol":"3.5"},
			{"ts":1700000060000,"open":100.5,"high":102.0,"low":100.0,"close":101.5,"baseVol":4.5},
			{"ts":"1700000120000","open":"101.5","high":"101.9","low":"101.0","close":"101.2","baseVol":"0.5"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			s := server(t, 200, body, func(r *http.Request) {
				if r.URL.Query().Get("symbol") != "BTCUSDT" || r.URL.Query().Get("interval") != "1m" {
					t.Errorf("unexpected request: %s", r.URL)
				}
			})
			w, err := NewWeex(s.URL, time.Minute, time.Second, s.Client())
			if err != nil {
				t.Fatal(err)
			}
			w.now = func() time.Time { return time.Unix(1700000125, 0) }
			snap, err := w.Fetch(context.Background(), "BTC/USD")
			if err != nil {
				t.Fatal(err)
			}
			if len(snap.Closed) != 2 || !snap.Closed[0].Time.Before(snap.Closed[1].Time) || snap.Closed[1].Close != 101.5 {
				t.Errorf("closed = %+v", snap.Closed)
			}
			if snap.Forming == nil || snap.Last != 101.2 {
				t.Errorf("forming = %+v", snap.Forming)
			}
		})
	}
}

func TestWeexAPIError(t *testing.T) {
	s := server(t, 200, `{"code":"40034","msg":"symbol not found"}`, nil)
	w, _ := NewWeex(s.URL, time.Minute, time.Second, s.Client())
	if _, err := w.Fetch(context.Background(), "NOPE/USD"); err == nil || !strings.Contains(err.Error(), "symbol not found") {
		t.Fatalf("err = %v", err)
	}
}

func TestBadCandlesAreDropped(t *testing.T) {
	s := server(t, 200, `{"error":[],"result":{"X":[
		[1700000000,"0","0","0","0","0","0",0],
		[1700000060,"100","99","101","100","100","1",1],
		[1700000120,"100","101","99","100","100","1",1]],"last":1}}`, nil)
	k, _ := NewKraken(s.URL, time.Minute, time.Second, s.Client())
	k.now = func() time.Time { return time.Unix(1700001000, 0) }
	snap, err := k.Fetch(context.Background(), "BTC/USD")
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Closed) != 1 {
		t.Errorf("zero-price and high<low candles should be dropped: %+v", snap.Closed)
	}
}

func TestSimulatedCandlesAreValid(t *testing.T) {
	s := NewSimulated([]string{"BTC/USD", "NEW/USD"}, 5*time.Second, time.Now())
	if !s.Simulated() {
		t.Fatal("the test feed must identify itself as simulated")
	}
	snap, err := s.Fetch(context.Background(), "BTC/USD")
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Closed) < 290 {
		t.Fatalf("expected warm history, got %d bars", len(snap.Closed))
	}
	for i, b := range snap.Closed {
		if b.High < b.Low || b.High < b.Open || b.High < b.Close || b.Low > b.Open || b.Low > b.Close || b.Low <= 0 {
			t.Fatalf("bad candle %d: %+v", i, b)
		}
		if i > 0 && !b.Time.After(snap.Closed[i-1].Time) {
			t.Fatalf("candles out of order at %d", i)
		}
	}
	if _, err := s.Fetch(context.Background(), "OTHER/USD"); err == nil {
		t.Error("unknown symbol should be an error")
	}
}

func TestKrakenAsksOnlyForNewCandlesAfterFirstPoll(t *testing.T) {
	var queries []string
	body := `{"error":[],"result":{"XXBTZUSD":[[1700000000,"100","101","99","100.5","100","1",1]],"last":1}}`
	s := server(t, 200, body, func(r *http.Request) { queries = append(queries, r.URL.Query().Get("since")) })
	k, _ := NewKraken(s.URL, time.Minute, time.Second, s.Client())
	k.now = func() time.Time { return time.Unix(1700000125, 0) }
	for range 2 {
		if _, err := k.Fetch(context.Background(), "BTC/USD"); err != nil {
			t.Fatal(err)
		}
	}
	if queries[0] != "" || queries[1] != "1700000000" {
		t.Errorf("since values = %q", queries)
	}
}

func TestKrakenEmptyIncrementalPollIsNotAnError(t *testing.T) {
	body := `{"error":[],"result":{"XXBTZUSD":[[1700000000,"100","101","99","100.5","100","1",1]],"last":1}}`
	empty := `{"error":[],"result":{"XXBTZUSD":[],"last":1}}`
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Write([]byte(body))
			return
		}
		w.Write([]byte(empty))
	}))
	defer srv.Close()
	k, _ := NewKraken(srv.URL, time.Minute, time.Second, srv.Client())
	k.now = func() time.Time { return time.Unix(1700000125, 0) }
	k.Fetch(context.Background(), "BTC/USD")
	snap, err := k.Fetch(context.Background(), "BTC/USD")
	if err != nil || len(snap.Closed) != 0 {
		t.Fatalf("a quiet market must not look like a feed failure: %v %+v", err, snap)
	}
}

func TestCandleStaysFormingDuringGrace(t *testing.T) {
	end := time.Unix(1700000060, 0)
	bars := func() []strategy.Bar {
		return []strategy.Bar{{Time: time.Unix(1700000000, 0), Open: 1, High: 1, Low: 1, Close: 1}}
	}
	if s, _ := buildSnapshot(bars(), time.Minute, end.Add(CloseGrace-time.Millisecond), false); s.Forming == nil {
		t.Error("should still be forming inside the grace period")
	}
	if s, _ := buildSnapshot(bars(), time.Minute, end.Add(CloseGrace), false); len(s.Closed) != 1 {
		t.Error("should be closed once the grace period ends")
	}
}

func TestNetworkErrorsAreShort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()
	client := &http.Client{Timeout: 30 * time.Millisecond}
	k, _ := NewKraken(srv.URL, time.Minute, time.Second, client)
	_, err := k.Fetch(context.Background(), "BTC/USD")
	if err == nil || err.Error() != "request timed out" {
		t.Fatalf("err = %v", err)
	}
}

func TestResampledMatchesBaseCandles(t *testing.T) {
	s := NewSimulated([]string{"BTC/USD"}, time.Second, time.Now())
	hourly := s.Resampled(12)
	if !hourly.Simulated() || hourly.Interval() != 12*time.Second {
		t.Fatalf("interval = %v", hourly.Interval())
	}
	snap, err := hourly.Fetch(context.Background(), "BTC/USD")
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Closed) < 500 || snap.Forming == nil {
		t.Fatalf("closed=%d forming=%v", len(snap.Closed), snap.Forming)
	}
	for i, b := range snap.Closed {
		if b.High < b.Low || b.High < b.Open || b.High < b.Close || b.Low > b.Open || b.Low > b.Close {
			t.Fatalf("bad candle %d: %+v", i, b)
		}
		if i > 0 {
			if !b.Time.After(snap.Closed[i-1].Time) {
				t.Fatalf("out of order at %d", i)
			}
			if d := b.Time.Sub(snap.Closed[i-1].Time); d != 12*time.Second {
				t.Fatalf("spacing %v at %d", d, i)
			}
		}
	}
	base, _ := s.Fetch(context.Background(), "BTC/USD")
	if math.Abs(base.Last-snap.Last)/snap.Last > 0.02 {
		t.Errorf("timeframes should share one market: %v vs %v", base.Last, snap.Last)
	}
}

func TestLimiterSpacesRequestsAcrossFeeds(t *testing.T) {
	var mu sync.Mutex
	var times []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		times = append(times, time.Now())
		mu.Unlock()
		w.Write([]byte(`{"error":[],"result":{"X":[[1700000000,"100","101","99","100.5","100","1",1]],"last":1}}`))
	}))
	defer srv.Close()
	const gap = 40 * time.Millisecond
	client := &http.Client{Transport: &limitedTransport{base: http.DefaultTransport, gap: gap}}
	a, _ := NewKraken(srv.URL, time.Hour, time.Second, client)
	b, _ := NewKraken(srv.URL, 4*time.Hour, time.Second, client)
	var wg sync.WaitGroup
	for range 3 {
		for _, f := range []*Kraken{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				f.Fetch(context.Background(), "BTC/USD")
			}()
		}
	}
	wg.Wait()
	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })
	if total := times[len(times)-1].Sub(times[0]); total < 5*gap-10*time.Millisecond {
		t.Errorf("6 requests took only %v with a %v gap", total, gap)
	}
}

func TestNewBuildsTrailFeedsOnlyWhenEnabled(t *testing.T) {
	m := config.MonitorConfig{Source: "kraken"}.WithDefaults()
	set, err := New(m)
	if err != nil || set.Price == nil || len(set.Trail) != 0 {
		t.Fatalf("disabled: %v %+v", err, set)
	}
	m.Trail.Enabled, m.Trail.Timeframes, m.Trail.LineTimeframes = true, []string{"1h", "4h"}, []string{"4h"}
	set, err = New(m)
	if err != nil || set.Trail["1h"] == nil || set.Trail["4h"] == nil || set.Line["4h"] == nil {
		t.Fatalf("enabled: %v %+v", err, set)
	}
	if set.Trail["1h"].Interval() != time.Hour || set.Trail["4h"].Interval() != 4*time.Hour {
		t.Errorf("intervals: %v %v", set.Trail["1h"].Interval(), set.Trail["4h"].Interval())
	}
	m.Trail.Timeframes = []string{"7m"}
	if _, err := New(m); err == nil {
		t.Error("an unsupported timeframe should be an error")
	}
}

func TestEveryTimeframeIsAvailable(t *testing.T) {
	for _, source := range []string{"test", "kraken", "weex", "okx", "kalshi"} {
		m := config.MonitorConfig{Source: source, Symbols: []string{"BTC/USD"}}.WithDefaults()
		m.TestBarSeconds = 1
		set, err := New(m)
		if err != nil {
			t.Fatal(err)
		}
		for _, tf := range Timeframes {
			want, ok := TimeframeDuration(tf)
			if !ok {
				t.Fatalf("%s has no duration", tf)
			}
			feed, err := set.Build(tf, time.Second)
			if source != "test" && source != "kraken" && tf == "5s" {
				if err == nil {
					t.Error("5s should say it's unavailable")
				}
				continue
			}
			if err != nil {
				t.Errorf("%s %s: %v", source, tf, err)
				continue
			}
			if source != "test" && feed.Interval() != want {
				t.Errorf("%s %s: interval %v", source, tf, feed.Interval())
			}
		}
	}
}

func TestSimulatedTimeframesAreAllValid(t *testing.T) {
	s := NewSimulated([]string{"BTC/USD"}, time.Second, time.Now())
	for _, tf := range Timeframes {
		snap, err := s.ForTimeframe(tf).Fetch(context.Background(), "BTC/USD")
		if err != nil {
			t.Fatal(err)
		}
		if len(snap.Closed) < 100 || len(snap.Closed) > 700 {
			t.Errorf("%s: %d candles", tf, len(snap.Closed))
		}
		for _, b := range snap.Closed {
			if b.High < b.Low || b.High < b.Close || b.Low > b.Open {
				t.Fatalf("%s: bad candle %+v", tf, b)
			}
		}
	}
}

func TestCombinedMakesEightHourCandlesFromFourHour(t *testing.T) {
	day := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	bar := func(h int, o, hi, lo, c float64) strategy.Bar {
		return strategy.Bar{Time: day.Add(time.Duration(h) * time.Hour), Open: o, High: hi, Low: lo, Close: c, Volume: 1}
	}
	base := &scriptFeed{interval: 4 * time.Hour, snaps: []Snapshot{
		// History starts mid-candle: the 04:00 candle is only half of a 00:00-08:00 candle.
		{Closed: []strategy.Bar{bar(4, 1, 2, 1, 2), bar(8, 10, 12, 9, 11), bar(12, 11, 15, 10, 14), bar(16, 14, 14, 13, 13)}, Forming: ptr(bar(20, 13, 13.5, 12, 12.5)), Last: 12.5},
		// Later polls only deliver what's new.
		{Closed: []strategy.Bar{bar(20, 13, 13.5, 11, 12)}, Forming: ptr(bar(24, 12, 13, 12, 13)), Last: 13},
	}}
	c := NewCombined(base, 8*time.Hour)
	c.now = func() time.Time { return day.Add(21 * time.Hour) }
	snap, err := c.Fetch(context.Background(), "X")
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Closed) != 1 {
		t.Fatalf("the partial first candle should be dropped: %+v", snap.Closed)
	}
	b := snap.Closed[0]
	if !b.Time.Equal(day.Add(8*time.Hour)) || b.Open != 10 || b.High != 15 || b.Low != 9 || b.Close != 14 || b.Volume != 2 {
		t.Errorf("combined candle = %+v", b)
	}
	if snap.Forming == nil || snap.Forming.Open != 14 || snap.Forming.Close != 12.5 || snap.Forming.Low != 12 {
		t.Errorf("forming = %+v", snap.Forming)
	}
	c.now = func() time.Time { return day.Add(25 * time.Hour) }
	snap, err = c.Fetch(context.Background(), "X")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(snap.Closed); n != 2 || snap.Closed[1].Close != 12 || snap.Closed[1].Low != 11 {
		t.Errorf("closed = %+v", snap.Closed)
	}
}

type scriptFeed struct {
	interval time.Duration
	snaps    []Snapshot
}

func (s *scriptFeed) Name() string             { return "Script" }
func (s *scriptFeed) Simulated() bool          { return false }
func (s *scriptFeed) Interval() time.Duration  { return s.interval }
func (s *scriptFeed) PollEvery() time.Duration { return time.Second }
func (s *scriptFeed) Fetch(context.Context, string) (Snapshot, error) {
	out := s.snaps[0]
	s.snaps = s.snaps[1:]
	return out, nil
}

func ptr(b strategy.Bar) *strategy.Bar { return &b }

func TestKrakenTradesBuildsCandles(t *testing.T) {
	start := int64(1700000000)
	var sinces []string
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sinces = append(sinces, r.URL.Query().Get("since"))
		if r.URL.Path != "/0/public/Trades" || r.URL.Query().Get("pair") != "XBTUSD" {
			t.Errorf("request: %s", r.URL)
		}
		calls++
		if calls == 1 {
			w.Write([]byte(`{"error":[],"result":{"XXBTZUSD":[
				["100.0","1.0",1700000000.10,"b","l","",1],
				["102.0","2.0",1700000002.00,"s","m","",2],
				["99.0","1.0",1700000004.90,"b","m","",3],
				["101.0","1.0",1700000006.00,"b","m","",4]
			],"last":"1700000006000000000"}}`))
			return
		}
		w.Write([]byte(`{"error":[],"result":{"XXBTZUSD":[["103.0","1.0",1700000007.00,"b","m","",5]],"last":"1700000007000000000"}}`))
	}))
	defer srv.Close()
	f := NewKrakenTrades(srv.URL, 5*time.Second, time.Second, srv.Client())
	f.now = func() time.Time { return time.Unix(start+8, 0) }
	snap, err := f.Fetch(context.Background(), "BTC/USD")
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Closed) != 1 {
		t.Fatalf("closed = %+v", snap.Closed)
	}
	b := snap.Closed[0]
	if b.Open != 100 || b.High != 102 || b.Low != 99 || b.Close != 99 || b.Volume != 4 {
		t.Errorf("candle = %+v", b)
	}
	if snap.Forming == nil || snap.Forming.Close != 101 || snap.Last != 101 {
		t.Errorf("forming = %+v last=%v", snap.Forming, snap.Last)
	}
	snap, err = f.Fetch(context.Background(), "BTC/USD")
	if err != nil {
		t.Fatal(err)
	}
	if sinces[1] != "1700000006000000000" {
		t.Errorf("should continue from the last trade: %v", sinces)
	}
	if snap.Forming == nil || snap.Forming.High != 103 || snap.Forming.Low != 101 || snap.Last != 103 {
		t.Errorf("the new trade should extend the candle: %+v", snap.Forming)
	}
}

func TestSimulatedPriceStaysNearItsLevel(t *testing.T) {
	s := NewSimulated([]string{"BTC/USD"}, time.Second, time.Now())
	snap, err := s.Fetch(context.Background(), "BTC/USD")
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(snap.Last/65000-1) > 0.05 {
		t.Errorf("last = %v", snap.Last)
	}
}

func TestSimulatedDailyCandlesAreBelievable(t *testing.T) {
	s := NewSimulated([]string{"BTC/USD"}, 5*time.Second, time.Now())
	snap, err := s.ForTimeframe("1d").Fetch(context.Background(), "BTC/USD")
	if err != nil {
		t.Fatal(err)
	}
	sum := 0.0
	for _, b := range snap.Closed {
		sum += (b.High - b.Low) / b.Close
	}
	if avg := sum / float64(len(snap.Closed)); avg > 0.15 {
		t.Errorf("average daily range is %.0f%%, which makes trailing stops meaningless", avg*100)
	}
}
