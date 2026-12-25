package chart

import (
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"trendtraderv2025/m/v2/strategy"

	"github.com/fatih/color"
)

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func sample(n int, flat bool) []strategy.Bar {
	out := make([]strategy.Bar, n)
	for i := range out {
		p := 100 + float64(i%7)
		if flat {
			p = 100
		}
		out[i] = strategy.Bar{Time: time.Unix(int64(i)*60, 0), Open: p, High: p + 0.5, Low: p - 0.5, Close: p}
		if flat {
			out[i].High, out[i].Low = p, p
		}
	}
	return out
}

func TestRenderSizeAndLevels(t *testing.T) {
	color.NoColor = true
	lines := Render(Options{
		Bars: sample(200, false), Width: 90, Height: 14, EMAPeriod: 21,
		Levels: []Level{{112, "Target", LevelTarget}, {103, "Entry", LevelEntry}, {95, "Stop", LevelStop}},
	})
	if len(lines) != 14 {
		t.Fatalf("got %d lines", len(lines))
	}
	text := strings.Join(lines, "\n")
	for _, want := range []string{"Target 112.00", "Entry 103.00", "Stop 95.00"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	for _, l := range lines {
		if n := utf8.RuneCountInString(ansi.ReplaceAllString(l, "")); n > 90 {
			t.Errorf("line too wide (%d): %s", n, l)
		}
	}
}

func TestRenderEdgeCases(t *testing.T) {
	color.NoColor = true
	if Render(Options{Width: 80, Height: 10}) != nil {
		t.Error("no data should render nothing")
	}
	if Render(Options{Bars: sample(5, false), Width: 10, Height: 10}) != nil {
		t.Error("no room should render nothing")
	}
	if got := Render(Options{Bars: sample(50, true), Width: 80, Height: 10}); len(got) != 10 {
		t.Errorf("a flat market must still draw: %d lines", len(got))
	}
	if got := Render(Options{Bars: sample(1, false), Width: 80, Height: 10}); len(got) != 10 {
		t.Errorf("one candle must still draw: %d lines", len(got))
	}
}

func TestLabelsNeverCollide(t *testing.T) {
	color.NoColor = true
	text := strings.Join(Render(Options{
		Bars: sample(80, true), Width: 80, Height: 8,
		Levels: []Level{{100.001, "Target", LevelTarget}, {100.0, "Entry", LevelEntry}, {99.999, "Stop", LevelStop}},
	}), "\n")
	for _, want := range []string{"Target", "Entry", "Stop"} {
		if !strings.Contains(text, want) {
			t.Errorf("%s label lost when levels are close together\n%s", want, text)
		}
	}
}
