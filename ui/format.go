// Package ui presents the monitor: the live dashboard, history views, and plain
// text alerts for when output is redirected to a file.
package ui

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"trendtraderv2025/m/v2/monitor"

	"github.com/fatih/color"
)

var (
	cTitle  = color.New(color.FgHiWhite, color.Bold)
	cHead   = color.New(color.FgCyan, color.Bold)
	cDim    = color.New(color.FgHiBlack)
	cLong   = color.New(color.FgHiGreen, color.Bold)
	cShort  = color.New(color.FgHiRed, color.Bold)
	cGood   = color.New(color.FgHiGreen)
	cBad    = color.New(color.FgHiRed)
	cWarn   = color.New(color.FgHiYellow)
	cBanner = color.New(color.FgBlack, color.BgHiYellow, color.Bold)
	cLive   = color.New(color.FgBlack, color.BgHiGreen, color.Bold)
	cNew    = color.New(color.FgBlack, color.BgHiCyan, color.Bold)
	cEntry  = color.New(color.FgHiCyan)
	cStop   = color.New(color.FgRed)
	cTarget = color.New(color.FgGreen)
	cSwing  = color.New(color.FgHiMagenta)
	cTrail  = color.New(color.FgHiBlue)
)

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// visibleLen returns the on-screen width of s, ignoring colour codes.
func visibleLen(s string) int {
	n := 0
	for _, r := range ansiRE.ReplaceAllString(s, "") {
		n += runeWidth(r)
	}
	return n
}

// runeWidth is how many columns a terminal gives r: two for emoji, none for the
// invisible marks that ride along with them.
func runeWidth(r rune) int {
	switch {
	case r == 0xFE0F || r == 0x200D || unicode.Is(unicode.Mn, r):
		return 0
	case r >= 0x1F300 && r <= 0x1FAFF, r == 0x26A1, r == 0x26AA, r == 0x26AB,
		r >= 0x2E80 && r <= 0x9FFF, r >= 0xAC00 && r <= 0xD7A3, r >= 0xFF01 && r <= 0xFF60:
		return 2
	}
	return 1
}

// pad right-pads s to width w on screen.
func pad(s string, w int) string {
	if n := visibleLen(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

// padL left-pads s to width w on screen.
func padL(s string, w int) string {
	if n := visibleLen(s); n < w {
		return strings.Repeat(" ", w-n) + s
	}
	return s
}

// truncate cuts s to w visible characters and leaves colour codes intact.
func truncate(s string, w int) string {
	if visibleLen(s) <= w {
		return s
	}
	var sb strings.Builder
	count := 0
	rest := s
	for len(rest) > 0 {
		if loc := ansiRE.FindStringIndex(rest); loc != nil && loc[0] == 0 {
			sb.WriteString(rest[:loc[1]])
			rest = rest[loc[1]:]
			continue
		}
		r, size := utf8.DecodeRuneInString(rest)
		rest = rest[size:]
		if count+runeWidth(r) <= w {
			sb.WriteRune(r)
			count += runeWidth(r)
		} else {
			count = w // nothing after a cut character may slip in
		}
	}
	return sb.String()
}

// Price formats a price with thousands separators and sensible precision.
func Price(p float64) string {
	a := math.Abs(p)
	dec := 2
	switch {
	case a == 0:
	case a < 0.01:
		dec = 7
	case a < 1:
		dec = 5
	case a < 10:
		dec = 4
	}
	s := fmt.Sprintf("%.*f", dec, a)
	whole, frac, _ := strings.Cut(s, ".")
	var sb strings.Builder
	if p < 0 {
		sb.WriteByte('-')
	}
	for i, d := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			sb.WriteByte(',')
		}
		sb.WriteRune(d)
	}
	if frac != "" {
		sb.WriteString("." + frac)
	}
	return sb.String()
}

// RR formats a reward/risk ratio as 1:2.50.
func RR(v float64) string { return fmt.Sprintf("1:%.2f", v) }

// ideaRR is an idea's reward/risk. A trailing stop has no target, so it's open-ended.
func ideaRR(i monitor.Idea) string {
	if i.Trailing() {
		return "open"
	}
	return RR(i.RiskReward)
}

// targetText labels an idea's exit target, or says the stop trails instead.
func targetText(i monitor.Idea, word string) string {
	if i.Trailing() {
		return cTarget.Sprint("Trailing, no target")
	}
	return cTarget.Sprint(word + Price(i.Target))
}

// sizeText is the suggested position, if the account size is set.
func sizeText(i monitor.Idea) string {
	if i.Size <= 0 {
		return ""
	}
	return cDim.Sprint("  size ") + fmt.Sprintf("%.4g ($%.0f)", i.Size, i.Notional)
}

func sideLabel(side string) string {
	if side == "short" {
		return cShort.Sprint("▼ SHORT")
	}
	return cLong.Sprint("▲ LONG")
}

// sideArrow is sideLabel for a narrow window.
func sideArrow(side string) string {
	if side == "short" {
		return cShort.Sprint("▼")
	}
	return cLong.Sprint("▲")
}

// setupLabel shows the strategy and timeframe, coloured by strategy.
func setupLabel(i monitor.Idea) string {
	switch i.StrategyName() {
	case monitor.StrategySwing:
		return cSwing.Sprint(i.Setup())
	case monitor.StrategyTrail, monitor.StrategyLine, monitor.StrategyPullback:
		return cTrail.Sprint(i.Setup())
	}
	return cDim.Sprint(i.Setup())
}

// orderLabel names a pending order the way it would be entered at a broker.
func orderLabel(side string) string {
	if side == "short" {
		return cShort.Sprint("▼ SELL LIMIT")
	}
	return cLong.Sprint("▲ BUY LIMIT")
}

func signColor(v float64) *color.Color {
	switch {
	case v > 0:
		return cGood
	case v < 0:
		return cBad
	}
	return cDim
}

func fmtR(v float64) string   { return signColor(v).Sprintf("%+.2fR", v) }
func fmtPct(v float64) string { return signColor(v).Sprintf("%+.2f%%", v) }
func humanAge(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// exitLabel describes how an idea ended, in colour.
func exitLabel(i monitor.Idea) string {
	switch i.ExitKind {
	case monitor.ExitTarget:
		return cGood.Sprint("Take profit")
	case monitor.ExitStop:
		if i.Trailing() {
			return signColor(i.ResultR).Sprint("Trail stop")
		}
		return cBad.Sprint("Stop loss")
	case monitor.ExitReversal:
		return cWarn.Sprint("Reversal")
	case monitor.ExitVoid:
		return cDim.Sprint("Void")
	case monitor.ExitMissed:
		return cDim.Sprint("Not filled")
	}
	if i.Status == monitor.StatusPending {
		return cWarn.Sprint("Limit order")
	}
	return cEntry.Sprint("Open")
}

func exitPlain(i monitor.Idea) string { return ansiRE.ReplaceAllString(exitLabel(i), "") }

// sparkline draws values as a small bar graph.
func sparkline(vals []float64) string {
	if len(vals) == 0 {
		return ""
	}
	blocks := []rune("▁▂▃▄▅▆▇█")
	lo, hi := vals[0], vals[0]
	for _, v := range vals {
		lo, hi = math.Min(lo, v), math.Max(hi, v)
	}
	out := make([]rune, len(vals))
	for i, v := range vals {
		idx := 0
		if hi > lo {
			idx = int((v - lo) / (hi - lo) * float64(len(blocks)-1))
		}
		out[i] = blocks[idx]
	}
	return string(out)
}

// progressBar shows where price sits between stop and target.
func progressBar(i monitor.Idea, price float64, width int) string {
	if i.Trailing() {
		return cStop.Sprint("Stop " + Price(i.Stop))
	}
	span := i.Target - i.Stop
	if span == 0 || width < 5 {
		return ""
	}
	posOf := func(p float64) int {
		f := (p - i.Stop) / span
		f = math.Max(0, math.Min(1, f))
		return int(math.Round(f * float64(width-1)))
	}
	entry, now := posOf(i.Entry), posOf(price)
	var sb strings.Builder
	sb.WriteString(cStop.Sprint("SL "))
	for c := 0; c < width; c++ {
		var ch string
		switch {
		case c == now:
			ch = cTitle.Sprint("●")
		case c == entry:
			ch = cEntry.Sprint("┼")
		case c < entry:
			ch = cStop.Sprint("─")
		default:
			ch = cTarget.Sprint("─")
		}
		sb.WriteString(ch)
	}
	sb.WriteString(cTarget.Sprint(" TP"))
	return sb.String()
}
