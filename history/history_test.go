package history

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/strategy"
)

var t0 = time.Date(2026, 12, 23, 23, 58, 0, 0, time.UTC)

func bars(start time.Time, n int, price float64) []strategy.Bar {
	out := make([]strategy.Bar, n)
	for i := range out {
		out[i] = strategy.Bar{Time: start.Add(time.Duration(i) * time.Minute), Open: price, High: price + 1, Low: price - 1, Close: price, Volume: 2.5}
	}
	return out
}

func TestMergeAcrossDaysAndReload(t *testing.T) {
	s := Store{Root: t.TempDir()}
	if err := s.Merge("kraken", "BTC/USD", "1m", bars(t0, 4, 100)); err != nil {
		t.Fatal(err)
	}
	// Overlaps the last two candles: those are replaced, not duplicated.
	if err := s.Merge("kraken", "BTC/USD", "1m", bars(t0.Add(2*time.Minute), 4, 200)); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load("kraken", "BTC/USD", "1m")
	if err != nil || len(got) != 6 {
		t.Fatalf("got %d candles, err %v; want 6", len(got), err)
	}
	for i, b := range got {
		want := 100.0
		if i >= 2 {
			want = 200
		}
		if !b.Time.Equal(t0.Add(time.Duration(i)*time.Minute)) || b.Close != want || b.Volume != 2.5 {
			t.Errorf("candle %d = %+v", i, b)
		}
	}
	files, _, _ := s.Files()
	if len(files) != 2 {
		t.Errorf("got %d day files, want 2", len(files))
	}
}

func TestDamagedFileIsKeptAside(t *testing.T) {
	s := Store{Root: t.TempDir()}
	dir, _ := s.seriesDir("kraken", "BTC/USD", "1m")
	path := filepath.Join(dir, "2026-12-23.json.gz")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(path, []byte("junk"), 0o644)
	if err := s.Merge("kraken", "BTC/USD", "1m", bars(t0, 1, 100)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path + ".damaged"); string(b) != "junk" {
		t.Error("damaged file was not kept")
	}
	if got, err := s.Load("kraken", "BTC/USD", "1m"); err != nil || len(got) != 1 {
		t.Errorf("got %d candles, err %v", len(got), err)
	}
}

func TestRejectsUnsafeSymbol(t *testing.T) {
	s := Store{Root: t.TempDir()}
	for _, sym := range []string{"../X", "..", "", "A\\B"} {
		if err := s.Merge("kraken", sym, "1m", bars(t0, 1, 1)); err == nil {
			t.Errorf("symbol %q was accepted", sym)
		}
	}
}

func fill(t *testing.T, s Store, tf string, days int) {
	t.Helper()
	for d := 0; d < days; d++ {
		if err := s.Merge("kraken", "BTC/USD", tf, bars(t0.AddDate(0, 0, -d), 1, 100)); err != nil {
			t.Fatal(err)
		}
	}
}

func count(s Store, tf string) (n int) {
	files, _, _ := s.Files()
	for _, f := range files {
		if f.Timeframe == tf {
			n++
		}
	}
	return n
}

func TestPruneByAgeKeepsLongCandles(t *testing.T) {
	s := Store{Root: t.TempDir(), RetentionDays: 5}
	fill(t, s, "1m", 10)
	fill(t, s, "1h", 10)
	if _, _, err := s.Prune(t0); err != nil {
		t.Fatal(err)
	}
	if m, h := count(s, "1m"), count(s, "1h"); m != 5 || h != 10 {
		t.Errorf("kept %d 1m and %d 1h days, want 5 and 10", m, h)
	}
}

func TestPruneBySize(t *testing.T) {
	s := Store{Root: t.TempDir()}
	fill(t, s, "1m", 10)
	fill(t, s, "1h", 10)
	other := filepath.Join(s.Root, "notes.txt")
	os.WriteFile(other, []byte("mine"), 0o644)
	_, total, _ := s.Files()

	s.MaxBytes = total * 3 / 4
	_, left, err := s.Prune(t0)
	if err != nil || left > s.MaxBytes {
		t.Fatalf("left %d of %d, err %v", left, s.MaxBytes, err)
	}
	if count(s, "1h") != 10 || count(s, "1m") >= 10 {
		t.Errorf("1m files should go first: 1m %d, 1h %d", count(s, "1m"), count(s, "1h"))
	}
	got, _ := s.Load("kraken", "BTC/USD", "1m")
	if len(got) == 0 || !got[len(got)-1].Time.Equal(t0) {
		t.Error("the newest day should be kept")
	}

	s.MaxBytes = 1 // impossible: only the newest day of each series may remain
	if _, _, err := s.Prune(t0); err != nil {
		t.Fatal(err)
	}
	if count(s, "1m") != 1 || count(s, "1h") != 1 {
		t.Errorf("1m %d, 1h %d; want 1 each", count(s, "1m"), count(s, "1h"))
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("a file the recorder didn't make was deleted")
	}
}

type fakeFeed struct {
	market.Feed
	snaps []market.Snapshot
}

func (f *fakeFeed) Fetch(context.Context, string) (market.Snapshot, error) {
	if len(f.snaps) == 0 {
		return market.Snapshot{}, errors.New("offline")
	}
	s := f.snaps[0]
	f.snaps = f.snaps[1:]
	return s, nil
}

func TestFailedSaveIsRetried(t *testing.T) {
	root := filepath.Join(t.TempDir(), "rec")
	os.WriteFile(root, nil, 0o644) // a file where the folder should be: saving fails
	feed := &fakeFeed{snaps: []market.Snapshot{{Closed: bars(t0, 2, 100)}, {Closed: bars(t0.Add(2*time.Minute), 1, 100)}}}
	r := &Recorder{store: Store{Root: root}, source: "kraken", series: []*series{{symbol: "BTC/USD", tf: "1m", feed: feed}}}
	r.Save(context.Background())
	if len(r.Warnings()) == 0 {
		t.Error("no warning after a failed save")
	}
	os.Remove(root)
	r.Save(context.Background())
	if len(r.Warnings()) != 0 {
		t.Errorf("unexpected warnings: %v", r.Warnings())
	}
	if got, _ := r.store.Load("kraken", "BTC/USD", "1m"); len(got) != 3 {
		t.Errorf("got %d candles, want 3 including those from the failed save", len(got))
	}
	r.Save(context.Background()) // offline
	if len(r.Warnings()) != 1 {
		t.Errorf("want one warning when offline, got %v", r.Warnings())
	}
}
