package monitor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"trendtraderv2025/m/v2/market"
)

func trendReplay(t *testing.T) string {
	t.Helper()
	files, _ := filepath.Glob("../data/SOXL/SOXL_2025-1*.json")
	if len(files) == 0 {
		t.Skip("cached SOXL data not available")
	}
	var out strings.Builder
	for _, f := range files {
		bars := readBars(t, f)
		if len(bars) < 150 {
			continue
		}
		fmt.Fprintf(&out, "# %s\n", filepath.Base(f))
		e := testEngine(false, nil)
		e.Update(market.Snapshot{Closed: bars[:70]})
		for i := 70; i < len(bars); i++ {
			for _, ev := range e.Update(market.Snapshot{Closed: bars[i : i+1]}) {
				d := ev.Idea
				fmt.Fprintf(&out, "%d %s %s %s %.4f %.4f %.4f %.4f %s %.4f %.4f\n", i, ev.Type, d.Side, d.Reason, d.Entry, d.Stop, d.Target, d.RiskReward, d.ExitKind, d.Exit, d.ResultR)
			}
		}
	}
	return out.String()
}

// TestTrendEngineUnchanged compares every trend idea, on real cached candles, with
// results recorded before the engine learned to run other strategies.
func TestTrendEngineUnchanged(t *testing.T) {
	want, err := os.ReadFile("testdata/trend_replay_baseline.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got := trendReplay(t); got != string(want) {
		t.Error("trend strategy output differs from the recorded baseline")
	}
}
