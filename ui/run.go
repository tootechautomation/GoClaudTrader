package ui

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"

	"github.com/fatih/color"
	"golang.org/x/term"
)

// IsInteractive reports whether the dashboard can be drawn on this terminal.
func IsInteractive() bool { return term.IsTerminal(int(os.Stdout.Fd())) }

// TermWidth returns the terminal width, or fallback when not on a terminal.
func TermWidth(fallback int) int {
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 {
		return w
	}
	return fallback
}

// RunPlain prints each entry and exit as it happens, for files and pipes.
func RunPlain(ctx context.Context, mon *monitor.Monitor) {
	v := mon.View()
	fmt.Printf("GoTrendTrader v%s monitor | source: %s | charts: %d | ideas only, no orders are placed\n", Version, v.SourceName, len(v.Symbols))
	if v.Simulated {
		fmt.Println("TEST DATA: prices are simulated, not the real market.")
	}
	errTick := time.NewTicker(time.Minute)
	defer errTick.Stop()
	go mon.Run(ctx)
	for {
		select {
		case ev, ok := <-mon.Events():
			if !ok {
				return
			}
			fmt.Println(EventCard(ev))
		case <-errTick.C:
			for _, line := range problems(mon.View(), time.Now()) {
				fmt.Println(ansiRE.ReplaceAllString(line, ""))
			}
		}
	}
}

// RunDashboard draws the live screen until the user quits or ctx is cancelled.
func RunDashboard(ctx context.Context, cancel context.CancelFunc, mon *monitor.Monitor, bell, classic bool) {
	out := color.Output

	// Raw mode delivers single key presses. If it's unavailable (stdin is not a
	// terminal) the dashboard still runs, just without keyboard controls.
	keys := make(chan byte, 16)
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
		if old, err := term.MakeRaw(fd); err == nil {
			defer term.Restore(fd, old)
			go readKeys(os.Stdin, keys)
		}
	}
	fmt.Fprint(out, "\x1b[?1049h\x1b[?25l")       // alternate screen, hide cursor
	defer fmt.Fprint(out, "\x1b[?25h\x1b[?1049l") // always give the terminal back

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		mon.Run(ctx)
	}()
	defer wg.Wait()

	st := State{Desk: !classic}
	var screen screenBuffer
	redraw := func() {
		v := mon.View()
		symbol, tf := resolveChart(v, st)
		mon.Watch(symbol, tf)
		screen.draw(out, mon.View(), st)
	}
	redraw()

	// Data changes mark the screen dirty and the next pacing tick draws it, so a burst
	// of updates costs one redraw. Key presses draw immediately.
	pace := time.NewTicker(frameInterval)
	defer pace.Stop()
	clock := time.NewTicker(time.Second)
	defer clock.Stop()
	events, updates := mon.Events(), mon.Updates()
	dirty := false
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if bell && (ev.Type == monitor.EventOpen || ev.Type == monitor.EventFill || ev.Type == monitor.EventStop || ev.Idea.Status == monitor.StatusClosed) {
				fmt.Fprint(out, "\a")
			}
			dirty = true
		case <-updates:
			dirty = true
		case <-clock.C:
			dirty = true
		case <-pace.C:
			if dirty {
				redraw()
				dirty = false
			}
		case k := <-keys:
			if handleKey(k, &st, mon) {
				cancel()
				return
			}
			redraw()
			dirty = false
		}
	}
}

// frameInterval caps the redraw rate at 10 per second.
const frameInterval = 100 * time.Millisecond

func readKeys(r io.Reader, keys chan<- byte) {
	buf := make([]byte, 64)
	for {
		n, err := r.Read(buf)
		if err != nil {
			return
		}
		for _, k := range parseKeys(buf[:n]) {
			keys <- k
		}
	}
}

// parseKeys turns raw terminal input into key presses. Up and down arrows become
// 'k' and 'j'. Any other escape sequence, or Esc by itself, is ignored.
func parseKeys(in []byte) []byte {
	var out []byte
	for i := 0; i < len(in); i++ {
		if in[i] != 0x1b {
			out = append(out, in[i])
			continue
		}
		if i+1 >= len(in) || (in[i+1] != '[' && in[i+1] != 'O') {
			continue // a lone Esc
		}
		j := i + 2
		for j < len(in) && in[j] < 0x40 { // parameter bytes
			j++
		}
		if j < len(in) {
			switch in[j] {
			case 'A':
				out = append(out, 'k')
			case 'B':
				out = append(out, 'j')
			}
		}
		i = j
	}
	return out
}

// handleKey applies a key press and returns true when the user wants to quit.
func handleKey(k byte, st *State, mon *monitor.Monitor) bool {
	if k == 'q' || k == 'Q' || k == 3 { // 3 is Ctrl+C in raw mode
		return true
	}
	if st.Screen == ScreenHelp { // any key leaves help
		st.Screen = ScreenLive
		return false
	}
	v := mon.View()
	switch k {
	case 'h', 'H':
		if st.Screen == ScreenHistory {
			st.Screen = ScreenLive
		} else {
			st.Screen, st.Scroll = ScreenHistory, 0
		}
	case '?':
		st.Screen = ScreenHelp
	case 'v', 'V':
		st.Desk, st.Screen, st.Scroll = !st.Desk, ScreenLive, 0
	case 'm', 'M':
		st.Screen, st.Scroll = ScreenLive, 0
	case 's', 'S':
		st.Screen, st.Scroll = ScreenSignals, 0
	case 'b', 'B':
		st.Screen, st.Scroll = ScreenBooks, 0
	case 'n', 'N', '\t':
		if symbols := chartSymbols(v); len(symbols) > 0 {
			cur, _ := resolveChart(v, *st)
			for i, sym := range symbols {
				if sym == cur {
					st.ChartSymbol = symbols[(i+1)%len(symbols)]
					break
				}
			}
		}
	case 'z', 'Z':
		if wideCandles(*st, TermWidth(100)) {
			st.Zoom = -1
		} else {
			st.Zoom = 1
		}
	case 'a', 'A':
		st.ChartSymbol, st.ChartTF = "", ""
	case '[', ']':
		_, cur := resolveChart(v, *st)
		step := 1
		if k == '[' {
			step = -1
		}
		st.ChartTF = stepTimeframe(cur, step)
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		if n := int(k - '1'); n < len(market.Timeframes) {
			st.ChartTF = market.Timeframes[n]
		}
	case 'j':
		switch st.Screen {
		case ScreenHistory:
			st.Scroll = min(st.Scroll+1, MaxScroll(v.Ideas, TermWidth(100)))
		case ScreenSignals:
			st.Scroll = min(st.Scroll+1, maxSectionScroll(v, monitor.PageSignals, TermWidth(100), termHeight(40)))
		case ScreenBooks:
			st.Scroll = min(st.Scroll+1, maxSectionScroll(v, monitor.PageBooks, TermWidth(100), termHeight(40)))
		}
	case 'k':
		st.Scroll = max(st.Scroll-1, 0)
	}
	return false
}

func termHeight(fallback int) int {
	if _, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil && h > 0 {
		return h
	}
	return fallback
}

// screenBuffer remembers what is on screen so only changed lines are sent.
// That keeps output tiny, which matters most over SSH or remote desktop.
type screenBuffer struct {
	prev []string
	w, h int
}

func (sb *screenBuffer) draw(out io.Writer, v monitor.View, st State) {
	w, h, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || w <= 0 || h <= 0 {
		w, h = 100, 40
	}
	full := w != sb.w || h != sb.h // a resize scrambles the screen, so repaint everything
	lines := Frame(v, st, w, h, time.Now())
	if update := diffFrame(sb.prev, lines, full, h); update != "" {
		fmt.Fprint(out, update)
	}
	sb.prev, sb.w, sb.h = lines, w, h
}

// diffFrame returns the terminal output that turns prev into next, or "" if they
// match. Synchronized-output markers stop supporting terminals showing a half-drawn
// frame; other terminals ignore them.
func diffFrame(prev, next []string, full bool, height int) string {
	var sb strings.Builder
	for i, l := range next {
		if !full && i < len(prev) && prev[i] == l {
			continue
		}
		fmt.Fprintf(&sb, "\x1b[%d;1H%s\x1b[K", i+1, l)
	}
	// Clear below only if there is a row below: a move past the last row stops on the
	// last row, and the clear would erase it.
	if (full || len(next) < len(prev)) && len(next) < height {
		fmt.Fprintf(&sb, "\x1b[%d;1H\x1b[J", len(next)+1)
	}
	if sb.Len() == 0 {
		return ""
	}
	return "\x1b[?2026h" + sb.String() + "\x1b[?2026l"
}

// PrintSessionSummary prints a short recap after the dashboard closes.
func PrintSessionSummary(ideas []monitor.Idea, csvPath string) {
	fmt.Println(cTitle.Sprint("GoTrendTrader monitor stopped."))
	for _, l := range statsBlock(ideas) {
		if l != "" {
			fmt.Println(l)
		}
	}
	fmt.Println(cDim.Sprint(" History: go run . history   |   Spreadsheet: " + csvPath))
}
