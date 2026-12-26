package ui

import (
	"fmt"
	"strings"

	"trendtraderv2025/m/v2/monitor"
)

// AlertText is an event as a message for a phone. The first line says what happened and what
// to do, because that is all a notification popup shows. The details follow.
func AlertText(ev monitor.Event) string {
	card := strings.TrimSpace(ansiRE.ReplaceAllString(EventCard(ev), ""))
	title, details, _ := strings.Cut(card, "\n")
	lines := []string{headline(ev), ""}
	for _, l := range strings.Split(details, "\n") {
		lines = append(lines, strings.TrimSpace(l))
	}
	// The card's title has the number, strategy and time.
	return strings.TrimSpace(strings.Join(append(lines, "", title), "\n"))
}

func headline(ev monitor.Event) string {
	i := ev.Idea
	coin := strings.TrimSuffix(i.Symbol, "/USD")
	short := i.Side == "short"
	pick := func(long, other string) string {
		if short {
			return other
		}
		return long
	}
	size := ""
	if i.Notional > 0 {
		size = fmt.Sprintf(" · $%.0f", i.Notional)
	}

	var s string
	switch {
	case ev.Type == monitor.EventStop:
		s = fmt.Sprintf("✋ MOVE STOP %s to %s", coin, Price(i.Stop))
	case ev.Type == monitor.EventFill:
		s = fmt.Sprintf("✅ %s %s at %s · stop %s%s", pick("BOUGHT", "SHORTED"), coin, Price(i.Entry), Price(i.Stop), size)
	case i.Status == monitor.StatusMissed:
		s = fmt.Sprintf("❌ CANCEL %s %s order at %s · not filled", coin, pick("buy", "sell"), Price(i.Entry))
	case ev.Type == monitor.EventOpen:
		at := "limit"
		if i.Status != monitor.StatusPending {
			at = "at"
		}
		s = fmt.Sprintf("🔔 %s %s %s %s · stop %s%s", pick("BUY", "SHORT"), coin, at, Price(i.Entry), Price(i.Stop), size)
	case i.Status == monitor.StatusVoid:
		s = fmt.Sprintf("⚠️ VOID %s idea · %s", coin, i.ExitReason)
	default:
		icon, result := "🟢", fmt.Sprintf("%+.2f%%", i.ResultPct)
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
		s = fmt.Sprintf("%s %s %s at %s · %s", icon, pick("SELL", "COVER"), coin, Price(i.Exit), result)
	}
	if i.Test {
		s = "TEST " + s
	}
	return s
}
