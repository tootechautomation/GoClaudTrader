package ui

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"trendtraderv2025/m/v2/monitor"
)

func TestAlertLinesAreShortAndSayWhatHappened(t *testing.T) {
	i := monitor.Idea{ID: 1, Symbol: "BTC/USD", Side: "long", Status: monitor.StatusPending, Test: true,
		Entry: 65000, Stop: 62000, Notional: 2000, ExpiresAt: time.Date(2026, 12, 28, 0, 57, 0, 0, time.UTC),
		Reason: "4h close above the 20-candle high, in the direction of the 50-day average"}
	alert := func(kind monitor.EventType, want ...string) {
		t.Helper()
		text := AlertText(monitor.Event{Type: kind, Idea: i})
		for _, l := range strings.Split(text, "\n") {
			if utf8.RuneCountInString(l) > alertWidth+4 {
				t.Errorf("line too long for a phone: %q", l)
			}
		}
		if !strings.HasPrefix(text, want[0]+"\n") {
			t.Errorf("want first line %q, got:\n%s", want[0], text)
		}
		for _, w := range want[1:] {
			if !strings.Contains(text, w) {
				t.Errorf("missing %q:\n%s", w, text)
			}
		}
	}
	alert(monitor.EventOpen, "🔵 BUY BTC 65k · TEST", "🔴 Stop 62k", "⏰ gtc 12/27 19:57 EST")
	i.Status = monitor.StatusOpen
	alert(monitor.EventFill, "🟢 BOUGHT BTC 65k · TEST", "💵 $2000")
	alert(monitor.EventStop, "🟡 MOVE STOP BTC 62k · TEST")
	i.Status, i.Exit, i.ResultPct, i.ExitReason = monitor.StatusClosed, 63700, -2.2, "stop hit"
	alert("", "🔴 SELL BTC 63.7k · TEST", "💵 -$44 (-2.20%)", "🎯 65k -> 63.7k")
	i.Status = monitor.StatusMissed
	alert("", "⚪ CANCEL BTC buy 65k · TEST")
}

func TestSaleAlertShowsRecordAndTrend(t *testing.T) {
	var history []monitor.Idea
	for n := range 20 { // ten losses, then four wins in the last ten
		i := monitor.Idea{ID: n + 1, Status: monitor.StatusClosed, ResultR: -1, ResultPct: -1, Notional: 1000,
			ClosedAt: time.Date(2026, 1, 1+n, 0, 0, 0, 0, time.UTC)}
		if n >= 16 {
			i.ResultR, i.ResultPct = 2, 2
		}
		history = append(history, i)
	}
	sale := monitor.Event{Idea: history[19]}
	text := AlertText(sale, history...)
	for _, want := range []string{"📊 Win 20% (4 of 20)", "💰 Total -$80", "📈 Last 10: 40% win, better"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q:\n%s", want, text)
		}
	}
	if early := AlertText(sale, history[:5]...); !strings.Contains(early, "Trend after 20 trades") {
		t.Errorf("too few trades for a trend:\n%s", early)
	}
}
