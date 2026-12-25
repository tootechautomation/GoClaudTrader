package main

import (
	"context"
	"flag"
	"fmt"
	"sort"
	"strings"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/ui"
)

// openRecords loads the journal and sweeps for the source given in args or config.
func openRecords(fs *flag.FlagSet, args []string) (mc config.MonitorConfig, ideas []monitor.Idea, sweeps, resumes []monitor.Sweep, err error) {
	mc = mustLoadConfig().Monitor.WithDefaults()
	source := fs.String("source", mc.Source, "weex, okx, kalshi or kraken")
	if err = fs.Parse(args); err != nil {
		return
	}
	mc.Source = strings.ToLower(*source)
	j, err := monitor.OpenJournal(mc.JournalDir, mc.Source)
	if err != nil {
		return
	}
	if sweeps, err = monitor.LoadSweeps(monitor.SweepPath(mc.JournalDir, mc.Source)); err != nil {
		return
	}
	resumes, err = monitor.LoadSweeps(monitor.ResumePath(mc.JournalDir, mc.Source))
	return mc, j.Ideas(), sweeps, resumes, err
}

// runReview prints how live results compare with testing.
func runReview(args []string) error {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	resume := fs.Bool("resume", false, "allow new trades again after the drawdown cut-off")
	mc, ideas, sweeps, resumes, err := openRecords(fs, args)
	if err != nil {
		return err
	}
	now := time.Now()
	fmt.Printf("Review of the 4h breakout strategy, %s, after fees\n\n", mc.Source)
	fmt.Printf("%-10s %7s %6s %9s %9s %10s\n", "PERIOD", "TRADES", "WINS", "TOTAL", "AVG", "PROFIT")
	for _, p := range []struct {
		name string
		days int
	}{{"1 day", 1}, {"7 days", 7}, {"30 days", 30}, {"90 days", 90}, {"all", 100000}} {
		r := monitor.ReviewTrail(ideas, now.AddDate(0, 0, -p.days))
		fmt.Printf("%-10s %7d %5.0f%% %+8.2fR %+8.2fR %+10.2f\n", p.name, r.Trades, r.WinRate(), r.TotalR, r.AvgR(), r.Profit)
	}
	all := monitor.ReviewTrail(ideas, time.Time{})
	fmt.Println()
	if all.Trades > 0 {
		fmt.Printf("Expected for %d trades: between %+.1fR and %+.1fR. Largest drawdown so far: %.1fR.\n", all.Trades, all.Low, all.High, all.MaxDrawdown)
	}
	if by := monitor.ByCoin(ideas); len(by) > 0 {
		var symbols []string
		for sym := range by {
			symbols = append(symbols, sym)
		}
		sort.Strings(symbols)
		fmt.Println("\nBy coin (30 or more trades each before dropping one):")
		for _, sym := range symbols {
			r := monitor.ReviewTrail(by[sym], time.Time{})
			fmt.Printf("  %-10s %4d trades %+7.2fR avg %+10.2f\n", sym, r.Trades, r.AvgR(), r.Profit)
		}
	}
	if by := monitor.ByMarket(ideas); len(by) > 0 {
		fmt.Println("\nBy market when the trade opened (calm should do best and wild worst; judge only after 30 or more of each):")
		for _, k := range []string{"calm", "normal", "wild"} {
			if st, ok := by[k]; ok {
				fmt.Printf("  %-7s %4d trades %+7.2fR avg   risks %.3g%%\n", k, st.Trades, st.AvgR(), mc.Account.RiskFor(k))
			}
		}
		fmt.Println()
	}
	c := monitor.ComputeCapital(mc.Account, ideas, sweeps, resumes)
	fmt.Printf("Trading balance: $%.2f, from $%.2f to start, %+.2f profit and $%.2f moved to savings.\n", c.Balance, c.Start, c.Profit, c.Swept)
	fmt.Printf("Drawdown: %.1f%% of a %.0f%% limit.\n", c.DrawdownPct, mc.Account.MaxDrawdownPct)
	switch {
	case *resume && !c.Stopped:
		return fmt.Errorf("trading isn't stopped, so there is nothing to resume")
	case *resume:
		if err := monitor.AddSweep(monitor.ResumePath(mc.JournalDir, mc.Source), monitor.Sweep{Time: now, Note: "resumed after the drawdown cut-off"}); err != nil {
			return err
		}
		fmt.Println("\nResumed. New trades are allowed, and drawdown is now measured from today's balance.")
	case c.Stopped:
		fmt.Println("\nSTOPPED: the drawdown cut-off was reached, so no new trades open. Open ones are still followed to their stops.")
		fmt.Println("Re-test the strategy on recent data before trading again. To allow new trades: go run . review -resume")
	}
	fmt.Println("\n" + all.Verdict)
	fmt.Println("Check daily for anything broken, but change settings only on a fresh backtest: a day or a week is mostly luck.")
	return nil
}

// runSweep shows, or records, profit moved from trading to long-term spot.
func runSweep(args []string) error {
	fs := flag.NewFlagSet("sweep", flag.ContinueOnError)
	done := fs.Float64("done", 0, "record that you have moved this many dollars")
	mc, ideas, sweeps, resumes, err := openRecords(fs, args)
	if err != nil {
		return err
	}
	if mc.Account.Equity <= 0 {
		return fmt.Errorf("set monitor.account.equity in config.json to your trading capital first")
	}
	c := monitor.ComputeCapital(mc.Account, ideas, sweeps, resumes)
	if *done != 0 {
		if *done < 0 || *done > c.Excess()+0.005 {
			return fmt.Errorf("can only record between $0 and the $%.2f above your trading capital", c.Excess())
		}
		s := monitor.Sweep{Time: time.Now(), Amount: *done}
		if err := monitor.AddSweep(monitor.SweepPath(mc.JournalDir, mc.Source), s); err != nil {
			return err
		}
		c = monitor.ComputeCapital(mc.Account, ideas, append(sweeps, s), resumes)
		fmt.Printf("Recorded $%.2f moved to savings.\n", *done)
	}
	fmt.Printf("Trading capital $%.2f · balance $%.2f · moved to savings so far $%.2f\n", c.Start, c.Balance, c.Swept)
	if !mc.Savings.Enabled {
		fmt.Printf("Sweeps are on hold, so profit stays in the account and compounds. $%.2f is above your starting capital.\n", c.Excess())
		fmt.Println("To start moving profit into spot, set savings.enabled to true in config.json.")
		return nil
	}
	trigger := c.Start * (1 + mc.Savings.SweepAbovePct/100)
	if c.Balance < trigger || c.Excess() <= 0 {
		fmt.Printf("Nothing to move. The next sweep is due when the balance reaches $%.2f.\n", trigger)
		return nil
	}
	fmt.Printf("\nMove $%.2f out of the trading account and buy:\n", c.Excess())
	total := 0.0
	var symbols []string
	for sym, w := range mc.Savings.Buy {
		if w > 0 {
			total += w
			symbols = append(symbols, sym)
		}
	}
	sort.Strings(symbols)
	feeds, err := market.New(mc)
	if err != nil {
		return err
	}
	for _, sym := range symbols {
		usd := c.Excess() * mc.Savings.Buy[sym] / total
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		snap, err := feeds.Trend.Fetch(ctx, sym)
		cancel()
		if err != nil {
			fmt.Printf("  $%.2f of %s (no price: %v)\n", usd, sym, err)
			continue
		}
		fmt.Printf("  $%.2f of %s: about %.6g at %s\n", usd, sym, usd/snap.Last, ui.Price(snap.Last))
	}
	fmt.Printf("\nThen record it: go run . sweep -done %.2f\n", c.Excess())
	fmt.Println("This app doesn't move money or place orders.")
	return nil
}
