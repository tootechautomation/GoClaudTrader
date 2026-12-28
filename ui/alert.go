package ui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // New York time, even on a machine without zone files
	"unicode/utf8"

	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/notify"
)

// alertWidth is about what a phone shows on one line, after the icon.
const alertWidth = 30

var eastern = func() *time.Location {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		return time.UTC
	}
	return loc
}()

// AlertText is an event as a message for a phone: one fact to a line, each short enough not
// to wrap. The first lines say what happened, because a notification popup shows only those.
// history is every idea so far, for the running record sent when a trade closes.
func AlertText(ev monitor.Event, history ...monitor.Idea) string {
	i := ev.Idea
	coin := strings.TrimSuffix(i.Symbol, "/USD")
	price := notify.ShortPrice
	pick := func(long, short string) string {
		if i.Side == "short" {
			return short
		}
		return long
	}
	var lines []string
	add := func(format string, a ...any) { lines = append(lines, fmt.Sprintf(format, a...)) }
	head := func(format string, a ...any) {
		s := fmt.Sprintf(format, a...)
		if i.Test {
			s += " · TEST"
		}
		lines = append(lines, s)
	}
	stop := func() { add("🔴 Stop %s (%+.1f%%)", price(i.Stop), i.PctAt(i.Stop)) }
	target := func() {
		if i.Trailing() {
			add("🎯 No target, stop trails")
		} else {
			add("🎯 Target %s (%+.1f%%)", price(i.Target), i.PctAt(i.Target))
		}
	}
	size := func() {
		if i.Notional > 0 {
			add("💵 $%.0f = %.4g %s", i.Notional, i.Size, coin)
		}
	}
	why := func(reason string) {
		if reason != "" {
			add("📝 %s", clip(reason, alertWidth))
		}
	}

	judged := func() {
		if v := i.Judgement; v != nil {
			add("🧠 %.3gx size, %d warnings", v.Size, len(v.Warnings))
			for _, w := range v.Warnings[:min(len(v.Warnings), 3)] {
				add("⚠️ %s", clip(w, alertWidth))
			}
			if len(v.News) > 0 {
				add("📰 %s", clip(v.News[0], 2*alertWidth))
			}
		}
	}

	at := i.OpenedAt
	switch {
	case ev.Type == monitor.EventStop:
		at = i.StopMovedAt
		head("🟡 MOVE STOP %s %s", coin, price(i.Stop))
		add("🔵 Entry %s", price(i.Entry))
		add("💵 Locks in %+.2fR", i.RAt(i.Stop))
	case ev.Type == monitor.EventFill:
		at = i.FilledAt
		head("🟢 %s %s %s", pick("BOUGHT", "SHORTED"), coin, price(i.Entry))
		stop()
		target()
		size()
	case i.Status == monitor.StatusMissed:
		at = i.ClosedAt
		head("⚪ CANCEL %s %s %s", coin, pick("buy", "sell"), price(i.Entry))
		add("📝 Not filled")
		why(i.ExitReason)
	case ev.Type == monitor.EventOpen:
		head("🔵 %s %s %s", pick("BUY", "SHORT"), coin, price(i.Entry))
		stop()
		target()
		size()
		if i.Status == monitor.StatusPending {
			add("⏰ gtc %s", i.ExpiresAt.In(eastern).Format("1/2 15:04 MST"))
		}
		why(i.Reason)
		judged()
	case i.Status == monitor.StatusVoid:
		at = i.ClosedAt
		head("⚪ VOID %s idea", coin)
		why(i.ExitReason)
	default:
		at = i.ClosedAt
		icon, result := "✅", fmt.Sprintf("%+.2f%%", i.ResultPct)
		if i.ResultPct < 0 {
			icon = "🔴"
		}
		if i.Notional > 0 {
			usd, sign := i.Notional*i.ResultPct/100, "+"
			if usd < 0 {
				usd, sign = -usd, "-"
			}
			result = fmt.Sprintf("%s$%.0f (%s)", sign, usd, result)
		}
		head("%s %s %s %s", icon, pick("SELL", "COVER"), coin, price(i.Exit))
		add("💵 %s", result)
		add("🎯 %s -> %s  %+.2fR", price(i.Entry), price(i.Exit), i.ResultR)
		add("⏰ Held %s", humanAge(i.ClosedAt.Sub(i.OpenedAt)))
		why(i.ExitReason)
		lines = append(lines, record(history)...)
	}
	add("📖 #%d %s · %s", i.ID, i.Setup(), at.In(eastern).Format("1/2 15:04"))
	return strings.Join(lines, "\n")
}

// recentTrades is how many finished trades make up "recent" in the running record.
const recentTrades = 10

// record is the win rate and money so far, and whether the latest trades did better or
// worse than the ones before them.
func record(history []monitor.Idea) []string {
	var done []monitor.Idea
	for _, i := range history {
		if i.Status == monitor.StatusClosed {
			done = append(done, i)
		}
	}
	if len(done) == 0 {
		return nil
	}
	slices.SortStableFunc(done, func(a, b monitor.Idea) int { return a.ClosedAt.Compare(b.ClosedAt) })

	all := monitor.ComputeStats(done)
	total := 0.0
	for _, i := range done {
		total += i.Profit()
	}
	sign := "+"
	if total < 0 {
		sign = "-"
	}
	lines := []string{
		fmt.Sprintf("📊 Win %.0f%% (%d of %d)", all.WinRate(), all.Wins, all.Trades),
		fmt.Sprintf("💰 Total %s$%.0f", sign, math.Abs(total)),
	}
	if len(done) < 2*recentTrades {
		return append(lines, fmt.Sprintf("⏳ Trend after %d trades", 2*recentTrades))
	}
	last := monitor.ComputeStats(done[len(done)-recentTrades:])
	before := monitor.ComputeStats(done[len(done)-2*recentTrades : len(done)-recentTrades])
	icon, word := "📈", "better"
	switch {
	case last.TotalR < before.TotalR:
		icon, word = "📉", "worse"
	case last.TotalR == before.TotalR:
		icon, word = "➖", "level"
	}
	return append(lines, fmt.Sprintf("%s Last %d: %.0f%% win, %s", icon, recentTrades, last.WinRate(), word))
}

// clip shortens text to at most n characters, at a word where it can.
func clip(text string, n int) string {
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	cut := string([]rune(text)[:n-1])
	if at := strings.LastIndexByte(cut, ' '); at > n/2 {
		cut = cut[:at]
	}
	return strings.TrimRight(cut, " ,;:(") + "…"
}
