package bench

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"

	"trendtraderv2025/m/v2/config"
)

// Saved is the result a change is measured against.
type Saved struct {
	Version string `json:"version"`
	Result  Result `json:"result"`
}

const (
	savedPath = "bench/baseline.json"
	dataDir   = "data/bench"
)

// Verdict says whether now is at least as good as before: no less profit in any group or
// period, and no worst fall more than a tenth bigger.
func Verdict(before, now Result) (pass bool, why []string) {
	for g := range Groups {
		for p := range Periods {
			b, n := before[g][p], now[g][p]
			where := Groups[g].Name + " " + Periods[p]
			if n.Profit < b.Profit-1 {
				why = append(why, fmt.Sprintf("%s: %.0f$ less profit", where, b.Profit-n.Profit))
			}
			if n.Fall > b.Fall*1.1+1 {
				why = append(why, fmt.Sprintf("%s: worst fall %.0f$ bigger", where, n.Fall-b.Fall))
			}
		}
	}
	return len(why) == 0, why
}

// Command runs the test and compares it with the saved result.
func Command(ctx context.Context, out io.Writer, cfg config.MonitorConfig, version string, args []string) error {
	fl := flag.NewFlagSet("bench", flag.ContinueOnError)
	fl.SetOutput(out)
	noJudge := fl.Bool("no-judge", false, "run without the judge")
	stop := fl.Float64("stop", 0, "first stop in 4h ranges, in place of config.json")
	trail := fl.Float64("trail", 0, "trailing distance in 4h ranges, in place of config.json")
	reprice := fl.Int("reprice", -1, "minutes between order reworkings, 0 = only at the close")
	save := fl.Bool("save", false, "keep this result as the one to beat")
	if err := fl.Parse(args); err != nil {
		return err
	}
	changed := *noJudge
	if *stop > 0 {
		cfg.Pullback.StopATR, changed = *stop, true
	}
	if *trail > 0 {
		cfg.Pullback.TrailATR, changed = *trail, true
	}
	if *reprice >= 0 {
		cfg.Pullback.RepriceMinutes, changed = *reprice, true
	}
	if *save && changed {
		return errors.New("bench: only what config.json says can be saved; drop the other options")
	}
	data, err := Load(ctx, dataDir, func(s string) { fmt.Fprintln(out, s) })
	if err != nil {
		return err
	}
	now := Run(data, Options{Monitor: cfg, NoJudge: *noJudge})
	p := cfg.Pullback
	fmt.Fprintf(out, "Whole-bot test, version %s: stop %g, trail %g, reworked every %d min, judge sizing %v\n", version, p.StopATR, p.TrailATR, p.RepriceMinutes, cfg.Judge && cfg.JudgeSizes && !*noJudge)
	fmt.Fprintf(out, "$%.0f account for each group of coins, fees and funding paid, %s to %s\n\n", cfg.Account.Equity, From.Format("2006-01-02"), To.Format("2006-01-02"))
	for g := range Groups {
		for i := range Periods {
			fmt.Fprintf(out, "%-12s %s  %s\n", Groups[g].Name, Periods[i], now[g][i].Line())
		}
	}
	var saved Saved
	raw, err := os.ReadFile(savedPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fmt.Fprintln(out, "\nNothing saved to compare with yet.")
	case err != nil:
		return err
	default:
		if err := json.Unmarshal(raw, &saved); err != nil {
			return fmt.Errorf("%s: %w", savedPath, err)
		}
		pass, why := Verdict(saved.Result, now)
		if pass {
			fmt.Fprintf(out, "\nPASS: at least as good as %s everywhere.\n", saved.Version)
		} else {
			fmt.Fprintf(out, "\nNOT BETTER than %s:\n", saved.Version)
			for _, w := range why {
				fmt.Fprintln(out, "  "+w)
			}
		}
	}
	if *save {
		raw, err := json.MarshalIndent(Saved{version, now}, "", " ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(savedPath, append(raw, '\n'), 0o644); err != nil {
			return err
		}
		fmt.Fprintln(out, "Saved as the result to beat.")
	}
	return nil
}
