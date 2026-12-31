package web

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"
)

func TestServesWhatTheMonitorHolds(t *testing.T) {
	bar := strategy.Bar{Time: time.Now().Add(-48 * time.Hour), Open: 100, High: 101, Low: 99, Close: 100}
	open := monitor.Idea{ID: 1, Symbol: "ETH/USD", Side: "long", Status: monitor.StatusOpen,
		Entry: 100, Stop: 90, InitialStop: 90, Notional: 1000}
	s := &server{view: func() monitor.View {
		return monitor.View{Symbols: []monitor.SymbolView{{Symbol: "ETH/USD", Timeframe: "4h", Interval: 4 * time.Hour,
			Last: 110, Bars: []strategy.Bar{bar}, Open: &open}}}
	}}
	get := func(host, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = host
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		return w
	}

	var st state
	if err := json.Unmarshal(get("127.0.0.1:8787", "/api/state").Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Positions) != 1 || st.Positions[0].PnL != 100 || st.Positions[0].AtStop != -100 || math.Abs(st.Markets[0].Change-10) > 1e-9 {
		t.Errorf("state = %+v", st)
	}
	var c picture
	if err := json.Unmarshal(get("localhost:8787", "/api/candles?symbol=ETH/USD&tf=4h").Body.Bytes(), &c); err != nil || len(c.Rows) != 1 {
		t.Errorf("chart = %+v, %v", c, err)
	}
	if code := get("localhost", "/api/candles?symbol=ETH/USD&tf=3y").Code; code != http.StatusNotFound {
		t.Errorf("an unknown timeframe got %d", code)
	}
	if code := get("evil.example", "/api/state").Code; code != http.StatusForbidden {
		t.Errorf("a foreign host name got %d", code)
	}
	if code := get("127.0.0.1", "/").Code; code != http.StatusOK {
		t.Errorf("the page got %d", code)
	}
}
