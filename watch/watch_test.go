package watch

import (
	"testing"
	"time"

	"trendtraderv2025/m/v2/read"
	"trendtraderv2025/m/v2/strategy"
)

var start = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// flat is n candles going nowhere, with a range of 2.
func flat(n int, size time.Duration, end time.Time) []strategy.Bar {
	out := make([]strategy.Bar, n)
	for i := range out {
		out[i] = strategy.Bar{Time: end.Add(time.Duration(i-n) * size), Open: 100, High: 101, Low: 99, Close: 100, Volume: 10}
	}
	return out
}

func TestScanSeesASharpFall(t *testing.T) {
	now := start.Add(1000 * 15 * time.Minute)
	quarter := flat(600, 15*time.Minute, now)
	minute := flat(60, time.Minute, now)
	if s := Scan(minute, quarter); len(s) != 0 {
		t.Fatalf("a quiet market: %+v", s)
	}
	last := &minute[len(minute)-1]
	last.Low, last.Close = 95, 95.2
	s := Scan(minute, quarter)
	if len(s) == 0 || s[0].Kind != Sharp || s[0].Dir != -1 {
		t.Fatalf("want a sharp fall: %+v", s)
	}
}

func TestWarningsAreSentOnlyWhenTheyMatterAndOnce(t *testing.T) {
	w, err := New(t.TempDir(), []string{"BTC/USD"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	sent := 0
	w.Notify = func(string) { sent++ }
	down := Signal{Kind: Sharp, Dir: -1, Text: "-3%"}
	w.record("BTC/USD", down, 100, "") // nothing held
	w.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	w.Positions = func() []Position { return []Position{{ID: 7, Symbol: "BTC/USD", Side: "long"}} }
	w.record("BTC/USD", down, 100, "")
	w.record("BTC/USD", down, 99, "") // the same again
	events, err := Load(w.path)
	if err != nil || sent != 1 || len(events) != 2 || !events[1].Against || events[1].Idea != 7 {
		t.Fatalf("sent %d, events %+v, %v", sent, events, err)
	}
}

func TestAReadIsRecordedOnceAndSentOnlyWhileFresh(t *testing.T) {
	w, err := New(t.TempDir(), []string{"BTC/USD"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	sent := 0
	w.Notify = func(string) { sent++ }
	r := read.Read{Name: read.Sweep, Dir: 1, Stop: 90, Why: "w"}
	s := State{Symbol: "BTC/USD", Frame: "1h", Closed: time.Now().Add(-time.Minute), Price: 100}
	w.recordRead(s, r)
	w.recordRead(s, r)
	s.Closed = time.Now().Add(-time.Hour) // found late, as after a restart
	w.recordRead(s, r)
	events, err := Load(w.path)
	if err != nil || sent != 1 || len(events) != 2 {
		t.Fatalf("sent %d, events %+v, %v", sent, events, err)
	}
}
