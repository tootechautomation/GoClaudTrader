package ui

import (
	"fmt"
	"strings"
	"time"

	"trendtraderv2025/m/v2/monitor"
)

const historyTableWidth = 130

func historyScreen(v monitor.View, st State, w, h int, now time.Time) []string {
	lines := header(v, w, now)
	lines = append(lines, rule(w, fmt.Sprintf(" TRADE HISTORY (%d)", len(v.Ideas))))
	lines = append(lines, statsBlock(v.Ideas)...)
	footer := footerLine(" ↑/↓ scroll · h back to live · ? help · q quit · saved to "+v.CSVPath, w)

	rows := HistoryRows(v.Ideas, w, now)
	space := h - len(lines) - 1
	head, body := rows[:rowsHeader(w)], rows[rowsHeader(w):]
	lines = append(lines, head...)
	space -= len(head)
	if len(body) == 0 {
		lines = append(lines, cDim.Sprint(" No trade ideas recorded yet."))
	} else {
		start := clamp(st.Scroll, 0, max(0, len(body)-space))
		lines = append(lines, body[start:min(start+space, len(body))]...)
	}
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	return append(lines, footer)
}

// MaxScroll returns the largest useful scroll offset for the history screen.
func MaxScroll(ideas []monitor.Idea, w int) int {
	return len(HistoryRows(ideas, w, time.Now())) - rowsHeader(w)
}

func rowsHeader(w int) int {
	if w >= historyTableWidth {
		return 1
	}
	return 0
}

func clamp(v, lo, hi int) int {
	return max(lo, min(v, hi))
}

func statsBlock(ideas []monitor.Idea) []string {
	s := monitor.ComputeStats(ideas)
	byStrategy := strategyStatLines(ideas)
	open, pending, missed, void := 0, 0, 0, 0
	for _, i := range ideas {
		switch i.Status {
		case monitor.StatusOpen:
			open++
		case monitor.StatusPending:
			pending++
		case monitor.StatusMissed:
			missed++
		case monitor.StatusVoid:
			void++
		}
	}
	line := fmt.Sprintf(" %d finished · %d open · %d waiting · %d not filled", s.Trades, open, pending, missed)
	if void > 0 {
		line += fmt.Sprintf(" · %d void", void)
	}
	if s.Trades == 0 {
		return []string{line}
	}
	line += fmt.Sprintf(" · %s wins (%d/%d) · avg %s · total %s · avg win %s · avg loss %s · best %s · worst %s",
		signColor(s.WinRate()-50).Sprintf("%.0f%%", s.WinRate()), s.Wins, s.Trades,
		fmtR(s.AvgR()), fmtR(s.TotalR), fmtR(s.AvgWinR), fmtR(s.AvgLossR), fmtR(s.BestR), fmtR(s.WorstR))
	return append(append([]string{line}, byStrategy...), "")
}

// strategyStatLines gives one line per strategy, when there is more than one to compare.
func strategyStatLines(ideas []monitor.Idea) []string {
	var lines []string
	for _, name := range []string{monitor.StrategyTrend, monitor.StrategySwing, monitor.StrategyTrail, monitor.StrategyLine, monitor.StrategyPullback} {
		if stats := monitor.ComputeStats(monitor.OfStrategy(ideas, name)); stats.Trades > 0 {
			lines = append(lines, strategyStatLine(monitor.StrategyLabel(name), stats))
		}
	}
	if len(lines) < 2 { // one strategy: the overall line already says it
		return nil
	}
	return lines
}

func strategyStatLine(name string, s monitor.Stats) string {
	return fmt.Sprintf("   %s: %d finished · %s wins · avg %s · total %s", name, s.Trades,
		signColor(s.WinRate()-50).Sprintf("%.0f%%", s.WinRate()), fmtR(s.AvgR()), fmtR(s.TotalR))
}

// HistoryRows renders ideas newest first: a one-line table when there is room,
// otherwise a compact two-line layout.
func HistoryRows(ideas []monitor.Idea, w int, now time.Time) []string {
	var out []string
	wide := w >= historyTableWidth
	if wide {
		out = append(out, cDim.Sprintf(" %4s %-11s %-8s %-8s %-7s %9s %9s %9s %6s %-11s %-11s %9s %7s %6s",
			"#", "OPENED", "SETUP", "SYMBOL", "SIDE", "ENTRY", "STOP", "TARGET", "R:R", "STATUS", "CLOSED", "EXIT", "RESULT", "%"))
	}
	for n := len(ideas) - 1; n >= 0; n-- {
		i := ideas[n]
		if wide {
			out = append(out, tableRow(i))
		} else {
			out = append(out, compactRows(i, now)...)
		}
	}
	return out
}

func tableRow(i monitor.Idea) string {
	closed, exit, r, pct := cDim.Sprint("—"), cDim.Sprint("—"), cDim.Sprint("—"), cDim.Sprint("—")
	if !i.ClosedAt.IsZero() {
		closed = cDim.Sprint(i.ClosedAt.Format("01-02 15:04"))
	}
	if i.Status == monitor.StatusClosed {
		exit = Price(i.Exit)
		r, pct = fmtR(i.ResultR), fmtPct(i.ResultPct)
	}
	if i.Status == monitor.StatusMissed {
		closed = cDim.Sprint(i.ClosedAt.Format("01-02 15:04"))
	}
	return fmt.Sprintf(" %s %s %s %s %s %s %s %s %s %s %s %s %s %s",
		padL(cDim.Sprintf("#%d", i.ID), 4), cDim.Sprint(i.OpenedAt.Format("01-02 15:04")), pad(setupLabel(i), 8),
		pad(cTitle.Sprint(i.Symbol), 8), pad(sideLabel(i.Side), 7),
		padL(cEntry.Sprint(Price(i.Entry)), 9), padL(cStop.Sprint(Price(i.Stop)), 9), padL(tableTarget(i), 9),
		padL(ideaRR(i), 6), pad(exitLabel(i), 11), pad(closed, 11), padL(exit, 9), padL(r, 7), padL(pct, 6))
}

func tableTarget(i monitor.Idea) string {
	if i.Trailing() {
		return cTarget.Sprint("trailing")
	}
	return cTarget.Sprint(Price(i.Target))
}

func compactRows(i monitor.Idea, now time.Time) []string {
	first := fmt.Sprintf(" %s %s %s  Entry %s  %s  %s  %s",
		padL(cDim.Sprintf("#%d", i.ID), 4), pad(sideLabel(i.Side), 7), pad(cTitle.Sprint(i.Symbol), 8),
		cEntry.Sprint(Price(i.Entry)), cStop.Sprint("SL "+Price(i.Stop)), targetText(i, "TP "), ideaRR(i))
	opened := setupLabel(i) + " " + cDim.Sprint(i.OpenedAt.Format("01-02 15:04"))
	var second string
	switch i.Status {
	case monitor.StatusOpen, monitor.StatusPending:
		second = fmt.Sprintf("      %s %s for %s · %s", opened, exitLabel(i), humanAge(now.Sub(i.OpenedAt)), cDim.Sprint(i.Reason))
	case monitor.StatusVoid, monitor.StatusMissed:
		second = fmt.Sprintf("      %s %s · %s", opened, exitLabel(i), cDim.Sprint(i.ExitReason))
	default:
		second = fmt.Sprintf("      %s → %s %s @ %s  %s %s · held %s", opened, cDim.Sprint(i.ClosedAt.Format("15:04")), exitLabel(i),
			Price(i.Exit), fmtR(i.ResultR), fmtPct(i.ResultPct), humanAge(i.ClosedAt.Sub(i.OpenedAt)))
	}
	return []string{first, second}
}

// EventCard renders an entry or exit as a short plain-text alert block. It is used
// when output goes to a file or pipe rather than an interactive terminal.
func EventCard(ev monitor.Event) string {
	i := ev.Idea
	tag := ""
	if i.Test {
		tag = " [TEST DATA]"
	}
	var sb strings.Builder
	stamp := func(t time.Time) string { return t.Format("2006-01-02 15:04:05") }
	if ev.Type == monitor.EventStop {
		fmt.Fprintf(&sb, "[%s] MOVE STOP #%d%s  %s %s  (%s)\n", stamp(i.StopMovedAt), i.ID, tag, sideLabel(i.Side), i.Symbol, i.Setup())
		fmt.Fprintf(&sb, "    New stop %s   Entry %s   Locks in %s\n", Price(i.Stop), Price(i.Entry), fmtR(i.RAt(i.Stop)))
		return sb.String()
	}
	if ev.Type == monitor.EventFill {
		fmt.Fprintf(&sb, "[%s] LIMIT FILLED #%d%s  %s %s  (%s)\n", stamp(i.FilledAt), i.ID, tag, sideLabel(i.Side), i.Symbol, i.Setup())
		if i.Trailing() {
			fmt.Fprintf(&sb, "    Filled %s   Stop %s   No target, the stop trails\n", Price(i.Entry), Price(i.Stop))
		} else {
			fmt.Fprintf(&sb, "    Filled %s   Stop %s   Target %s   R:R %s\n", Price(i.Entry), Price(i.Stop), Price(i.Target), RR(i.RiskReward))
		}
		return sb.String()
	}
	if i.Status == monitor.StatusMissed {
		fmt.Fprintf(&sb, "[%s] NOT FILLED #%d%s  %s %s  (%s): %s\n", stamp(i.ClosedAt), i.ID, tag, orderLabel(i.Side), i.Symbol, i.Setup(), i.ExitReason)
		sb.WriteString("    Cancel your order if it is still open.\n")
		return sb.String()
	}
	if ev.Type == monitor.EventOpen {
		if i.Status == monitor.StatusPending {
			fmt.Fprintf(&sb, "[%s] NEW LIMIT ORDER #%d%s  %s %s  (%s)\n", stamp(i.OpenedAt), i.ID, tag, orderLabel(i.Side), i.Symbol, i.Setup())
			fmt.Fprintf(&sb, "    Limit  %s  (good until %s)\n", Price(i.Entry), i.ExpiresAt.Format("01-02 15:04 MST"))
		} else {
			fmt.Fprintf(&sb, "[%s] NEW TRADE IDEA #%d%s  %s %s  (%s)\n", stamp(i.OpenedAt), i.ID, tag, sideLabel(i.Side), i.Symbol, i.Setup())
			fmt.Fprintf(&sb, "    Entry  %s\n", Price(i.Entry))
		}
		fmt.Fprintf(&sb, "    Stop   %s (%+.2f%%)\n", Price(i.Stop), i.PctAt(i.Stop))
		if i.Size > 0 {
			fmt.Fprintf(&sb, "    Size   %.4g ($%.0f)\n", i.Size, i.Notional)
		}
		if i.Trailing() {
			fmt.Fprintf(&sb, "    Target none: the stop trails, and alerts tell you when to move it\n")
		} else {
			fmt.Fprintf(&sb, "    Target %s (%+.2f%%)\n", Price(i.Target), i.PctAt(i.Target))
			fmt.Fprintf(&sb, "    R:R    %s\n", RR(i.RiskReward))
		}
		if i.Confidence > 0 {
			fmt.Fprintf(&sb, "    Why    %s (confidence %.0f%%)\n", i.Reason, i.Confidence*100)
		} else {
			fmt.Fprintf(&sb, "    Why    %s\n", i.Reason)
		}
		if v := i.Judgement; v != nil {
			fmt.Fprintf(&sb, "    Judge  %s\n", v.Summary())
		}
		return sb.String()
	}
	if i.Status == monitor.StatusVoid {
		fmt.Fprintf(&sb, "[%s] VOID #%d%s  %s %s: %s\n", i.ClosedAt.Format("2006-01-02 15:04:05"), i.ID, tag, sideLabel(i.Side), i.Symbol, i.ExitReason)
		return sb.String()
	}
	fmt.Fprintf(&sb, "[%s] EXIT #%d%s  %s %s  (%s)  %s\n", i.ClosedAt.Format("2006-01-02 15:04:05"), i.ID, tag, sideLabel(i.Side), i.Symbol, i.Setup(), exitPlain(i))
	fmt.Fprintf(&sb, "    %s -> %s  %s %s  held %s\n", Price(i.Entry), Price(i.Exit), fmtR(i.ResultR), fmtPct(i.ResultPct), humanAge(i.ClosedAt.Sub(i.OpenedAt)))
	fmt.Fprintf(&sb, "    Why    %s\n", i.ExitReason)
	return sb.String()
}

// PrintHistory writes the history command's report.
func PrintHistory(ideas []monitor.Idea, title, csvPath string, width int) {
	fmt.Println(cTitle.Sprint(" " + title))
	fmt.Println(rule(width, ""))
	for _, l := range statsBlock(ideas) {
		fmt.Println(l)
	}
	rows := HistoryRows(ideas, width, time.Now())
	if len(rows) == rowsHeader(width) {
		fmt.Println(cDim.Sprint(" No trade ideas match."))
	} else {
		for _, r := range rows {
			fmt.Println(r)
		}
	}
	fmt.Println(rule(width, ""))
	fmt.Println(cDim.Sprint(" All results are hypothetical: ideas are reported, never executed. Fees are taken off; perp funding is not."))
	fmt.Println(cDim.Sprint(" Spreadsheet copy: " + csvPath))
}
