package monitor

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/strategy"
)

// fakeFeed hangs on one symbol and can fail on demand.
type fakeFeed struct {
	hang  string
	calls atomic.Int64
}

func (f *fakeFeed) Name() string             { return "Fake" }
func (f *fakeFeed) Simulated() bool          { return false }
func (f *fakeFeed) Interval() time.Duration  { return time.Hour }
func (f *fakeFeed) PollEvery() time.Duration { return 20 * time.Millisecond }
func (f *fakeFeed) Fetch(ctx context.Context, sym string) (market.Snapshot, error) {
	if sym == f.hang {
		<-ctx.Done()
		return market.Snapshot{}, ctx.Err()
	}
	f.calls.Add(1)
	return market.Snapshot{Last: 100, Closed: []strategy.Bar{{Time: t0, Open: 100, High: 100, Low: 100, Close: 100}}}, nil
}

func newTestMonitor(t *testing.T, feed market.Feed, symbols ...string) *Monitor {
	t.Helper()
	j, err := OpenJournal(t.TempDir(), "kraken")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.Monitor = config.MonitorConfig{Source: "kraken", Symbols: symbols}.WithDefaults()
	return New(cfg, market.Set{Trend: feed}, j)
}

func TestHungSymbolDoesNotDelayOthers(t *testing.T) {
	m := newTestMonitor(t, &fakeFeed{hang: "BAD/USD"}, "BAD/USD", "BTC/USD")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()

	start := time.Now()
	select {
	case <-m.Updates():
	case <-time.After(3 * time.Second):
		t.Fatal("a hung symbol blocked the healthy one")
	}
	if waited := time.Since(start); waited > 2*time.Second {
		t.Errorf("healthy symbol took %v", waited)
	}
	for _, s := range m.View().Symbols {
		if s.Symbol == "BTC/USD" && s.Last != 100 {
			t.Errorf("BTC/USD has no data: %+v", s)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop promptly on cancel")
	}
}

func TestEventsChannelClosesCleanlyAfterRun(t *testing.T) {
	m := newTestMonitor(t, &fakeFeed{}, "BTC/USD")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	m.Run(ctx)
	if _, ok := <-m.Events(); ok {
		t.Error("events should be closed when Run returns")
	}
}

func TestPollIntervalStaysWithinPublicAPILimits(t *testing.T) {
	if got := PollInterval(&fakeFeed{}, 5); got != 5*time.Second {
		t.Errorf("5 symbols should poll every 5s at most, got %v", got)
	}
}

func TestNextDelay(t *testing.T) {
	at := time.Date(2026, 1, 1, 12, 0, 30, 0, time.UTC)
	// Backs off on failure, up to the cap.
	for failures, want := range map[int]time.Duration{1: 10 * time.Second, 2: 20 * time.Second, 3: 40 * time.Second, 4: time.Minute, 20: time.Minute} {
		if got := nextDelay(at, 5*time.Second, time.Minute, failures, 0); got != want {
			t.Errorf("failures=%d: got %v, want %v", failures, got, want)
		}
	}
	// Healthy and mid-candle: the normal poll.
	if got := nextDelay(at, 5*time.Second, time.Minute, 0, 0); got != 5*time.Second {
		t.Errorf("mid-candle: got %v", got)
	}
	// Just before a close: wake right after it, not a full poll later.
	soon := at.Add(28 * time.Second)
	if got := nextDelay(soon, 5*time.Second, time.Minute, 0, 0); got != 4*time.Second {
		t.Errorf("before close: got %v", got)
	}
	// Moments after the candle ended but inside the grace period: wait only for the grace.
	justAfter := time.Date(2026, 1, 1, 12, 1, 1, 0, time.UTC)
	if got := nextDelay(justAfter, 5*time.Second, time.Minute, 0, 0); got != time.Second {
		t.Errorf("inside grace: got %v", got)
	}
}

func TestIdeasSliceIsStableAcrossUpdates(t *testing.T) {
	j, _ := OpenJournal(t.TempDir(), "kraken")
	for n := range 3 {
		i := *openLong()
		i.ID = n + 1
		if err := j.Record(Event{Type: EventOpen, Idea: i}); err != nil {
			t.Fatal(err)
		}
	}
	before := j.Ideas()
	snapshot := fmt.Sprint(before)
	i := before[0]
	i.close(t0, 104, ExitTarget, "")
	if err := j.Record(Event{Type: EventClose, Idea: i}); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(before) != snapshot {
		t.Error("a slice already handed out must not change underneath its reader")
	}
	if j.Ideas()[0].Status != StatusClosed {
		t.Error("new reads should see the update")
	}
}
