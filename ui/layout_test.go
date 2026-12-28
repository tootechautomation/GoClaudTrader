package ui

import (
	"fmt"
	"strings"
	"testing"

	"trendtraderv2025/m/v2/monitor"

	"github.com/fatih/color"
)

func panelView() monitor.View {
	v := trailView()
	reads := make([]string, 30)
	for i := range reads {
		reads[i] = fmt.Sprintf("🧭 COIN%02d  24h -3.4%%, above 10-day avg  |  4 days -1.7%%, below 40-day avg · base building", i)
	}
	v.Panel = []monitor.Section{
		{Page: monitor.PageMain, Lines: []string{"⚠️ CPI at Tue 13:30 UTC, in 2h. Expect bigger moves; direction unknown."}},
		{Page: monitor.PageSignals, Title: "MARKET READ", Lines: reads},
		{Page: monitor.PageBooks, Title: "FAST BOOK", Lines: []string{"Fast book: 8 open"}, Brief: "fast 8 open, -82$ 24h"},
	}
	return v
}

// Every page keeps its outline whole: each line is exactly as wide as the window.
func TestPagesKeepTheirBorders(t *testing.T) {
	color.NoColor = true
	for _, screen := range []Screen{ScreenLive, ScreenSignals, ScreenBooks} {
		for _, size := range [][2]int{{44, 30}, {60, 40}, {99, 30}, {100, 50}, {200, 75}} {
			for _, scroll := range []int{0, 7, 1000} {
				lines := Frame(panelView(), State{Screen: screen, Scroll: scroll}, size[0], size[1], now)
				if len(lines) != size[1] {
					t.Errorf("screen %d at %v: %d lines", screen, size, len(lines))
				}
				for _, l := range lines {
					if visibleLen(l) != size[0] {
						t.Errorf("screen %d at %v: %d wide: %q", screen, size, visibleLen(l), l)
					}
				}
			}
		}
	}
}

// A phone shows the whole account line, wrapped rather than cut off.
func TestNarrowAccountLineIsWhole(t *testing.T) {
	v := panelView()
	v.Account.Start, v.Account.Balance, v.Limits.MaxDrawdownPct = 10000, 9970, 35
	v.RiskPct, v.Market = 0.375, "wild"
	got := ansiRE.ReplaceAllString(strings.Join(Frame(v, State{}, 52, 40, now), "\n"), "")
	for _, want := range []string{"$9970", "35% limit", "0.375%", "Bitcoin getting wilder"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}

// The bottom edge names the page keys at any width, without cutting one off.
func TestBottomEdgeNamesThePageKeys(t *testing.T) {
	color.NoColor = true
	for _, screen := range []Screen{ScreenLive, ScreenSignals, ScreenBooks} {
		for _, w := range []int{44, 56, 90, 100, 160} {
			lines := Frame(panelView(), State{Screen: screen}, w, 40, now)
			last := lines[len(lines)-1]
			short := strings.Contains(last, "m/s/b pages")
			for _, want := range []string{"m main", "s sig", "b books"} {
				if !short && !strings.Contains(last, want) {
					t.Errorf("screen %d width %d: missing %q in %q", screen, w, want, last)
				}
			}
		}
	}
}

func TestOpenProfitAndCapitalShow(t *testing.T) {
	color.NoColor = true
	v := panelView()
	v.Account.Start, v.Account.Balance = 10000, 9970
	for _, s := range v.Symbols {
		if s.Open != nil {
			s.Open.Notional = 1000
		}
	}
	u := v.Unrealized()
	for _, w := range []int{44, 160} {
		got := strings.Join(Frame(v, State{}, w, 40, now), "\n")
		for _, want := range []string{"OPEN P&L", "after fees", fmt.Sprintf("$%.2f", 9970+u.Gross), fmt.Sprintf("$%.2f", 9970+u.Net)} {
			if !strings.Contains(got, want) {
				t.Errorf("width %d: missing %q in\n%s", w, want, got)
			}
		}
	}
}

func TestPanelsAreSortedIntoPages(t *testing.T) {
	color.NoColor = true
	text := func(st State, w, h int) string { return strings.Join(Frame(panelView(), st, w, h, now), "\n") }
	main := text(State{}, 60, 40)
	for _, want := range []string{"CPI at", "fast 8 open, -82$ 24h", "CHART", "s signals"} {
		if !strings.Contains(main, want) {
			t.Errorf("main page missing %q:\n%s", want, main)
		}
	}
	if strings.Contains(main, "COIN00") || strings.Contains(main, "Fast book:") {
		t.Errorf("side features belong on their own pages:\n%s", main)
	}
	if got := text(State{Screen: ScreenSignals}, 60, 40); !strings.Contains(got, "MARKET READ") || !strings.Contains(got, "COIN00") {
		t.Errorf("signals page:\n%s", got)
	}
	if got := text(State{Screen: ScreenBooks}, 60, 40); !strings.Contains(got, "Fast book: 8 open") {
		t.Errorf("books page:\n%s", got)
	}
	end := text(State{Screen: ScreenSignals, Scroll: 1000}, 60, 20)
	if !strings.Contains(end, "COIN29") || strings.Contains(end, "COIN00") {
		t.Errorf("scrolling should reach the end:\n%s", end)
	}
}
