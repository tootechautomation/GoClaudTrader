package wm

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

// The setups you took are kept in their own file, so marking one never collides with the
// running app rewriting its record.
func takenPath(path string) string { return strings.TrimSuffix(path, ".json") + "_taken.txt" }

func loadTaken(path string) (map[int]bool, error) {
	data, err := os.ReadFile(takenPath(path))
	if errors.Is(err, os.ErrNotExist) {
		return map[int]bool{}, nil
	}
	taken := map[int]bool{}
	for _, f := range strings.Fields(string(data)) {
		if id, err := strconv.Atoi(f); err == nil {
			taken[id] = true
		}
	}
	return taken, err
}

// MarkTaken records that you took a setup.
func MarkTaken(path string, id int) error {
	setups, err := Load(path)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(setups, func(s Setup) bool { return s.ID == id }) {
		return fmt.Errorf("there is no setup #%d", id)
	}
	f, err := os.OpenFile(takenPath(path), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, id)
	return errors.Join(err, f.Close())
}

// Report lists the setups and compares the ones you took with the ones you skipped.
func Report(out io.Writer, path string) error {
	setups, err := Load(path)
	if err != nil {
		return err
	}
	taken, err := loadTaken(path)
	if err != nil {
		return err
	}
	if len(setups) == 0 {
		fmt.Fprintln(out, "No W setups recorded yet.")
		return nil
	}
	fmt.Fprintln(out, "  #  time (local)      price     best   result  carried  took")
	for _, s := range setups[max(len(setups)-20, 0):] {
		result, carriedTo, mine := "open", "-", ""
		if s.Incomplete {
			result = "unknown"
		} else if s.Settled {
			result = fmt.Sprintf("%+.2f%%", s.ResultPct)
		}
		if !s.FourHour.IsZero() {
			carriedTo = "4h"
		} else if !s.Hour.IsZero() {
			carriedTo = "1h"
		}
		if taken[s.ID] {
			mine = "yes"
		}
		fmt.Fprintf(out, "%3d  %s  %9.2f  %+5.2f%%  %7s  %-7s  %s\n", s.ID, s.Time.Local().Format("Jan 02 15:04"), s.Price, s.BestPct, result, carriedTo, mine)
	}
	fmt.Fprintf(out, "\nFinished setups. Result: sell at +%.1f%%, at a broken base or after 3 days, less %.1f%% fees.\n", target, costPct)
	for _, group := range []struct {
		name string
		want func(Setup) bool
	}{{"All", func(Setup) bool { return true }}, {"Taken", func(s Setup) bool { return taken[s.ID] }}, {"Skipped", func(s Setup) bool { return !taken[s.ID] }}} {
		n, sum, won, small, big := 0, 0.0, 0, 0, 0
		for _, s := range setups {
			if !s.Settled || s.Incomplete || !group.want(s) {
				continue
			}
			n, sum = n+1, sum+s.ResultPct
			if s.ResultPct > 0 {
				won++
			}
			if s.BestPct >= 0.75 {
				small++
			}
			if s.BestPct >= 3 {
				big++
			}
		}
		if n == 0 {
			fmt.Fprintf(out, "  %-8s none yet\n", group.name)
			continue
		}
		fmt.Fprintf(out, "  %-8s %3d  average %+.2f%%  winners %d%%  reached +0.75%%: %d%%  +3%%: %d%%\n",
			group.name, n, sum/float64(n), won*100/n, small*100/n, big*100/n)
	}
	return nil
}
