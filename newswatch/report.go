package newswatch

import (
	"fmt"
	"io"
	"time"

	"trendtraderv2025/m/v2/monitor"
)

// totals adds up a watch's figures.
func totals(a Alert) (closeOnly, short, skip float64, open int) {
	for _, l := range a.Longs {
		closeOnly += l.Close
		short += l.Short
		if !l.Done {
			open++
		}
	}
	for _, s := range a.Skips {
		skip += s.Diff
		if !s.Done {
			open++
		}
	}
	return
}

func results(alerts []Alert) []string {
	var closeOnly, short, skip float64
	confirmed, open := 0, 0
	for _, a := range alerts {
		c, s, k, o := totals(a)
		closeOnly, short, skip, open = closeOnly+c, short+s, skip+k, open+o
		if !a.Confirmed.IsZero() {
			confirmed++
		}
	}
	out := []string{
		fmt.Sprintf("%d watches, %d confirmed by BTC rolling over. Better (+) or worse than what the bot did:", len(alerts), confirmed),
		fmt.Sprintf("  halve longs %+.0f$ · close longs %+.0f$ · close and short %+.0f$", closeOnly/2, closeOnly, closeOnly+short),
		fmt.Sprintf("  new longs during a watch: half size %+.0f$ · skip %+.0f$", skip/2, skip),
	}
	if open > 0 {
		out = append(out, fmt.Sprintf("  %d figures still moving", open))
	}
	return out
}

// Sections is the watch's part of the dashboard.
func (w *Watch) Sections() []monitor.Section {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := monitor.Section{Page: monitor.PageSignals, Title: "NEWS WATCH", Lines: []string{"Record only, nothing is traded."}}
	if n := len(w.alerts); n > 0 {
		a := w.alerts[n-1]
		if w.now().Before(a.Expires) {
			state := "waiting for BTC to roll over"
			if !a.Confirmed.IsZero() {
				state = fmt.Sprintf("BTC rolled over %s at %.6g", a.Confirmed.UTC().Format("Jan 2 15:04"), a.BTC)
			}
			s.Brief = "🌐 news watch on"
			s.Lines = append(s.Lines, fmt.Sprintf("ON until %s UTC, %s", a.Expires.UTC().Format("Jan 2 15:04"), state),
				"  "+a.Headlines[len(a.Headlines)-1].Title)
		} else {
			s.Lines = append(s.Lines, "Off. Last watch ended "+a.Expires.UTC().Format("Jan 2 15:04")+" UTC.")
		}
		s.Lines = append(s.Lines, results(w.alerts)...)
	} else {
		s.Lines = append(s.Lines, "Off. No escalation headline yet.")
	}
	if w.problem != "" {
		s.Lines = append(s.Lines, "⚠ "+w.problem)
	}
	return []monitor.Section{s}
}

// Report prints the record watch by watch.
func Report(out io.Writer, path string) error {
	alerts, err := load(path)
	if err != nil {
		return err
	}
	if len(alerts) == 0 {
		fmt.Fprintln(out, "No news watches recorded yet.")
		return nil
	}
	for _, line := range results(alerts) {
		fmt.Fprintln(out, line)
	}
	stamp := func(t time.Time) string { return t.UTC().Format("Jan 2 15:04") }
	for _, a := range alerts {
		fmt.Fprintf(out, "\nWatch %s to %s UTC, %d headlines\n  %s\n", stamp(a.Start), stamp(a.Expires), a.Count, a.Headlines[0].Title)
		if a.Confirmed.IsZero() {
			fmt.Fprintln(out, "  BTC has not rolled over.")
		} else {
			fmt.Fprintf(out, "  BTC rolled over %s at %.6g\n", stamp(a.Confirmed), a.BTC)
		}
		for _, l := range a.Longs {
			fmt.Fprintf(out, "  #%d %-9s open then at %.6g: close %+.2f$, short after %+.2f$\n", l.ID, l.Symbol, l.Price, l.Close, l.Short)
		}
		for _, s := range a.Skips {
			fmt.Fprintf(out, "  #%d %-9s filled during the watch: skipping it %+.2f$\n", s.ID, s.Symbol, s.Diff)
		}
	}
	return nil
}
