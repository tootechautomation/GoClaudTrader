package ui

import "strings"

// box is one bordered section of a page.
type box struct {
	title string
	lines []string
}

// height is the lines a box takes: its contents and the border above them.
func (b box) height() int { return len(b.lines) + 1 }

// border draws a horizontal edge w wide, with a title set into its left end and
// an optional note into its right.
func border(left, right, title, note string, w int) string {
	if title != "" {
		title = " " + truncate(title, w-6) + " "
	}
	if note != "" {
		note = " " + note + " "
		if visibleLen(title)+visibleLen(note) > w-4 {
			note = ""
		}
	}
	fill := max(0, w-3-visibleLen(title)-visibleLen(note))
	return cDim.Sprint(left+"─") + title + cDim.Sprint(strings.Repeat("─", fill)) + note + cDim.Sprint(right)
}

// row puts one line between the side borders.
func row(s string, w int) string {
	// ⚠️ is one column in some terminals and two in others, which would bend the border.
	s = strings.ReplaceAll(s, "⚠️", "!")
	return cDim.Sprint("│") + pad(truncate(s, w-2), w-2) + cDim.Sprint("│")
}

// frame draws the boxes stacked inside one outline, h lines high. Spare height goes
// below the last box, and keys are set into the bottom edge.
func frame(top, note string, boxes []box, keys string, w, h int) []string {
	var out []string
	for i, b := range boxes {
		if i == 0 {
			out = append(out, border("┌", "┐", top, note, w))
		} else {
			out = append(out, border("├", "┤", b.title, "", w))
		}
		for _, l := range b.lines {
			out = append(out, row(l, w))
		}
	}
	out = out[:min(len(out), h-1)]
	for len(out) < h-1 {
		out = append(out, row("", w))
	}
	return append(out, border("└", "┘", cDim.Sprint(truncate(keys, w-6)), "", w))
}

// wrap breaks plain text into lines no wider than w, indenting the continuations.
func wrap(s string, w int) []string {
	indent := len(s) - len(strings.TrimLeft(s, " "))
	lead := strings.Repeat(" ", indent)
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		switch {
		case line == "":
			line = lead + word
		case visibleLen(line)+1+visibleLen(word) <= w:
			line += " " + word
		default:
			out = append(out, line)
			line = lead + "   " + word
		}
	}
	return append(out, line)
}

// flow joins short items into as few lines as fit in w.
func flow(items []string, sep string, w int) []string {
	var out []string
	line := ""
	for _, item := range items {
		switch {
		case item == "":
		case line == "":
			line = " " + item
		case visibleLen(line)+visibleLen(sep)+visibleLen(item) <= w:
			line += sep + item
		default:
			out = append(out, line)
			line = " " + item
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}
