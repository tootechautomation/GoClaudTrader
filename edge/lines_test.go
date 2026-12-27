package edge

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
)

// risingSupport is flat 4h candles with two higher swing lows, then a close through them.
func risingSupport() []hlc {
	var out []hlc
	for i := 0; i < 82; i++ { // 41 candles of 8h
		t, low := int64(i)*h4, 110.0
		switch i / 2 {
		case 10:
			low = 100
		case 24:
			low = 104
		}
		c := hlc{t, 112, 113, low, 112}
		if i >= 80 {
			c = hlc{t, 112, 112, 102, 103}
		}
		out = append(out, c)
	}
	return out
}

func TestSupportBreakIsShortedAndFollowed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "paper_lines.json")
	tr, err := NewLines(Options{CostPct: 0.16, Path: path})
	if err != nil {
		t.Fatal(err)
	}
	var sent []string
	tr.Notify = func(s string) { sent = append(sent, s) }
	bars := risingSupport()
	now := bars[len(bars)-1].T + h4 + 5
	if err := tr.apply("ETH", bars, now); err != nil {
		t.Fatal(err)
	}
	if err := tr.apply("ETH", bars, now); err != nil { // the same candle again adds nothing
		t.Fatal(err)
	}
	if len(tr.trades) != 1 || len(sent) != 1 || !strings.Contains(sent[0], "PAPER SHORT ETH #L1") {
		t.Fatalf("trades %d, messages %q", len(tr.trades), sent)
	}
	x := tr.trades[0]
	if x.Entry != 103 || x.Stop <= x.Entry || math.Abs((x.Entry-x.Target)-3*(x.Stop-x.Entry)) > 1e-9 {
		t.Fatalf("bad levels: %+v", x)
	}

	last := bars[len(bars)-1]
	bars = append(bars, hlc{last.T + h4, 103, 103, x.Target - 1, x.Target})
	if err := tr.apply("ETH", bars, now+h4); err != nil {
		t.Fatal(err)
	}
	got := tr.trades[0]
	want := (x.Entry - x.Target - 0.0016*x.Entry) / (x.Stop - x.Entry)
	if got.Closed == 0 || math.Abs(got.R-want) > 1e-9 {
		t.Fatalf("closed %d with %v, want %v", got.Closed, got.R, want)
	}

	if err := MarkLineTaken(path, 1); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := ReportLines(&out, path); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "(taken)") || !strings.Contains(out.String(), "the ones you took: 1") {
		t.Fatal(out.String())
	}
}

func TestOldBreakIsNotAlerted(t *testing.T) {
	tr, _ := NewLines(Options{Path: filepath.Join(t.TempDir(), "p.json")})
	bars := risingSupport()
	if err := tr.apply("ETH", bars, bars[len(bars)-1].T+h4+3600); err != nil {
		t.Fatal(err)
	}
	if len(tr.trades) != 0 {
		t.Fatalf("an hour late: %+v", tr.trades)
	}
}
