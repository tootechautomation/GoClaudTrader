package newswatch

import (
	"context"
	"math"
	"testing"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/strategy"
)

func TestEscalationHeadlines(t *testing.T) {
	for title, want := range map[string]bool{
		"Iran 'locked and loaded', FM warns, as Trump reportedly weighs major US strikes": true,
		"US-Israel Strikes on Iran Wipe Out Bitcoin’s New Year Recovery":                  true,
		"U.S. strikes Cuba, bitcoin and gold still slide":                                 true,
		"Cubans tell of anxiety and fears over what could follow US strikes":              false,
		"Al Jazeera cameraman killed in drone strike on hotel in Sudan":                   false,
		"Russia launches missile strikes on Kyiv":                                         false,
		"Finland's president tells BBC how Putin apologised for downed Russian missile":   false,
		"Tell us about the auto workers who strike":                                       false,
	} {
		if got := Escalation(title); got != want {
			t.Errorf("Escalation(%q) = %v", title, got)
		}
	}
}

type feed map[string][]strategy.Bar

func (f feed) Interval() time.Duration  { return bar }
func (f feed) PollEvery() time.Duration { return time.Minute }
func (f feed) Name() string             { return "test" }
func (f feed) Simulated() bool          { return true }

func (f feed) Fetch(_ context.Context, symbol string) (market.Snapshot, error) {
	return market.Snapshot{Closed: f[symbol]}, nil
}

func TestRecordsACutWithoutTouchingTheTrade(t *testing.T) {
	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	var bars []strategy.Bar
	for k := range 130 {
		c := 100.0
		if k >= 100 {
			c = 100 - 2*float64(k-99) // falls 2 an hour from hour 100
		}
		bars = append(bars, strategy.Bar{Time: start.Add(time.Duration(k) * bar), Open: c, High: c + 1, Low: c - 1, Close: c})
	}
	long := monitor.Idea{ID: 7, Symbol: btc, Side: "long", Status: monitor.StatusOpen, InitialStop: 60,
		Entry: 90, Size: 2, Notional: 180, FilledAt: start.Add(50 * bar)}
	dir := t.TempDir()
	now := start.Add(96 * bar)
	w, err := Open(dir, feed{btc: bars}, func() []monitor.Idea { return []monitor.Idea{long} }, 0)
	if err != nil {
		t.Fatal(err)
	}
	w.now = func() time.Time { return now }
	var sent []string
	w.Notify = func(s string) { sent = append(sent, s) }
	w.Headline("Bitcoin ETF inflows rise")
	w.Headline("US strikes on Iran")
	now = start.Add(102 * bar)
	if err := w.update(context.Background()); err != nil {
		t.Fatal(err)
	}
	w.now = func() time.Time { return start.Add(130 * bar) }
	if err := w.update(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := w.alerts[0]
	// Hour 100 closes at 98, below the low of 99 set by the hours before it.
	if !a.Confirmed.Equal(start.Add(101*bar)) || a.BTC != 98 || len(a.Longs) != 1 {
		t.Fatalf("alert = %+v", a)
	}
	l := a.Longs[0]
	// Last close 40: closing at 98 saved 2 x 58, and the short from 98 made the same.
	if math.Abs(l.Close-116) > 1e-9 || math.Abs(l.Short-116) > 1e-9 || l.Done {
		t.Errorf("long = %+v", l)
	}
	if len(sent) != 2 {
		t.Errorf("messages = %q", sent)
	}
	again, err := load(Path(dir))
	if err != nil || len(again) != 1 || again[0].Count != 1 {
		t.Errorf("saved = %+v, %v", again, err)
	}
}
