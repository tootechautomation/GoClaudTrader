package ui

import (
	"strings"
	"testing"

	"trendtraderv2025/m/v2/monitor"
)

func TestAlertFirstLineSaysWhatHappened(t *testing.T) {
	i := monitor.Idea{ID: 1, Symbol: "BTC/USD", Side: "long", Status: monitor.StatusPending,
		Entry: 65000, Stop: 62000, Notional: 2000, Test: true}
	first := func(kind monitor.EventType) string {
		line, _, _ := strings.Cut(AlertText(monitor.Event{Type: kind, Idea: i}), "\n")
		return line
	}
	check := func(got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	check(first(monitor.EventOpen), "TEST 🔔 BUY BTC limit 65,000.00 · stop 62,000.00 · $2000")
	i.Status = monitor.StatusOpen
	check(first(monitor.EventFill), "TEST ✅ BOUGHT BTC at 65,000.00 · stop 62,000.00 · $2000")
	check(first(monitor.EventStop), "TEST ✋ MOVE STOP BTC to 62,000.00")
	i.Status, i.Exit, i.ResultPct = monitor.StatusClosed, 63700, -2.2
	check(first(""), "TEST 🔴 SELL BTC at 63,700.00 · -$44 (-2.20%)")
	i.Status = monitor.StatusMissed
	check(first(""), "TEST ❌ CANCEL BTC buy order at 65,000.00 · not filled")
}
