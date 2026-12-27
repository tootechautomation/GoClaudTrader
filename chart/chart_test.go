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
		Bars: sample(200, false), Width: 90, Height: 14, EMAs: []int{21},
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

func TestLegendAndAverages(t *testing.T) {
	color.NoColor = true
	lines := Render(Options{Bars: sample(200, false), Width: 110, Height: 16, EMAs: []int{21, 50}, Average: 103, Trendlines: true, Legend: true})
	if len(lines) != 16 {
		t.Fatalf("got %d lines", len(lines))
	}
	for _, want := range []string{"EMA 21", "EMA 50", "50-day avg 103.00", "trendlines"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("legend is missing %q: %s", want, lines[0])
		}
	}
	text := strings.Join(lines[1:], "\n")
	for _, want := range []string{"◄ EMA21", "◄ EMA50", "┄"} {
		if !strings.Contains(text, want) {
			t.Errorf("chart is missing %q\n%s", want, text)
		}
	}
}

func TestCandlesColouredByPosition(t *testing.T) {
	at := func(n int) time.Time { return time.Unix(int64(n)*60, 0) }
	held := []Position{{From: at(2), To: at(4)}, {From: at(8), Short: true}}
	for n, want := range []style{stFlat, stFlat, stUp, stUp, stUp, stFlat, stFlat, stFlat, stDown, stDown} {
		end := at(n + 1)
		if n == 9 {
			end = time.Time{}
		}
		if got := heldStyle(held, at(n), end); got != want {
			t.Errorf("candle %d: style %d, want %d", n, got, want)
		}
	}
}

func TestWideCandles(t *testing.T) {
	color.NoColor = true
	bars := sample(100, false)
	for i := range bars {
		bars[i].Open = bars[i].Close - 0.4
	}
	lines := Render(Options{Bars: bars, Width: 70, Height: 14, EMAs: []int{21}, Wide: true})
	if len(lines) != 14 {
		t.Fatalf("got %d lines", len(lines))
	}
	if !strings.Contains(strings.Join(lines, "\n"), "▐█▌") {
		t.Errorf("want bodies three characters wide:\n%s", strings.Join(lines, "\n"))
	}
	for _, l := range lines {
		if n := utf8.RuneCountInString(ansi.ReplaceAllString(l, "")); n > 70 {
			t.Errorf("line too wide (%d): %s", n, l)
		}
	}
}
