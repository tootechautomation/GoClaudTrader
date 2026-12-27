package edge

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestModelLoadsAndScores(t *testing.T) {
	m, err := LoadModel()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Trees) < 1000 || m.AlertCut <= m.RecordCut {
		t.Fatalf("%d trees, cuts %v %v", len(m.Trees), m.AlertCut, m.RecordCut)
	}
	x := make([]float64, 24)
	x[5] = math.NaN() // open interest can be missing
	if s := m.Score(x); math.IsNaN(s) || math.Abs(s) > 3 {
		t.Fatal("score", s)
	}
}

// quiet candles, then a heavy fall that turns.
func flush() []Bar {
	var bars []Bar
	p := 100.0
	add := func(c, v float64) {
		bars = append(bars, Bar{T: int64(len(bars)+1) * barSec, O: p, H: math.Max(p, c) + 0.05, L: math.Min(p, c) - 0.05, C: c, V: v, Buy: v / 2, OI: 1000})
		p = c
	}
	for i := range 3000 {
		add(100+0.1*float64(i%2), 10)
	}
	for range 6 {
		add(p-1, 200)
	}
	add(p+0.4, 50)
	add(p+2, 50)
	return bars
}

func TestForcedSellingExhaustionIsFoundOnTheTurn(t *testing.T) {
	bars := flush()
	found := 0
	for end := 3000; end < len(bars); end++ {
		for _, c := range candidates(newSeries(bars[:end+1])) {
			if c.Kind == 0 {
				found++
				if c.Side != 1 || c.Level >= bars[end].C {
					t.Fatalf("%+v", c)
				}
			}
		}
	}
	if found != 1 {
		t.Fatalf("found %d times", found)
	}
}

func TestPaperTradeRecordedClosedAndReported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "paper_score.json")
	tr, err := New(Options{CostPct: 0.16, Path: path})
	if err != nil {
		t.Fatal(err)
	}
	var sent []string
	tr.Notify = func(m string) { sent = append(sent, m) }
	bar := Bar{T: 1_800_000_000, C: 100}
	items := []Item{{"one", 20, true}, {"two", 10, false}}
	c := Candidate{Kind: 0, Side: 1, Level: 99}
	for _, score := range []float64{tr.model.RecordCut - 1, tr.model.AlertCut + 0.1, tr.model.AlertCut + 0.1} {
		if err := tr.open("ETH", c, bar, score, items); err != nil {
			t.Fatal(err)
		}
	}
	if len(tr.trades) != 1 || len(sent) != 1 || !strings.Contains(sent[0], "PAPER LONG ETH #1") || tr.trades[0].Points != 20 {
		t.Fatalf("trades %+v, sent %q", tr.trades, sent)
	}
	next := []Bar{bar, {T: bar.T + barSec, O: 100, H: 103.5, L: 99.5, C: 103}}
	if err := tr.follow("ETH", next); err != nil {
		t.Fatal(err)
	}
	// 3:1 on a 1% stop, less 0.16% costs
	if got := tr.trades[0].R; math.Abs(got-2.84) > 1e-9 || len(sent) != 2 {
		t.Fatalf("R %v, sent %q", got, sent)
	}
	if err := MarkTaken(path, 2); err == nil {
		t.Fatal("marked a trade that doesn't exist")
	}
	if err := MarkTaken(path, 1); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := Report(&out, path, time.Unix(bar.T, 0).Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"you took", "+2.84R", "2/90 days, 1/150", "not yet"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in\n%s", want, out.String())
		}
	}
}

func TestMergeFillsDerivativesData(t *testing.T) {
	candle := func(ms, v, done string) []string { return []string{ms, "1", "2", "0.5", "1.5", "0", v, "0", done} }
	got := merge(nil, [][]string{candle("600000", "8", "0"), candle("300000", "10", "1")},
		[][]string{{"300000", "500"}}, [][]string{{"300000", "1", "3"}}, 10)
	if len(got) != 1 || got[0] != (Bar{T: 600, O: 1, H: 2, L: 0.5, C: 1.5, V: 10, Buy: 7.5, OI: 500}) {
		t.Fatalf("%+v", got)
	}
}
