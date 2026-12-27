package main

import (
	"context"
	_ "embed"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"trendtraderv2025/m/v2/backtest"
	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/edge"
	"trendtraderv2025/m/v2/history"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/news"
	"trendtraderv2025/m/v2/notify"
	"trendtraderv2025/m/v2/soxl"
	"trendtraderv2025/m/v2/ui"
	"trendtraderv2025/m/v2/wm"
)

// BEST:
// 2025:

// TESTS
// No Safety / No Chop - Test 1 (COMPLETE)
// ____________________________
//
// Results:
// 2025: $203,660.00 (482%)  ////////////// $340,760.00 (874%)
// 2024: $423,860 (1111%)
// 2023: $220,120.00 (529%)
// 2022: $220,120.00 (529%)
// 2021: $293,120.00 (737%)
// ____________________________   $1,360,880
//
// No Safety / With Chop - Test 2 (COMPLETE) *WINNER*
//
// Results:
// 2025: $224,680.00 (542%)                    | New Changes - $271,800 (677%)  (No Safety)
// 2024: $498,640.00 (1325%)                   | New Changes - $491,680 (1305%) (No Safety)
// 2023: $202,820.00 (480%)                    | New Changes - $203,480 (480%)   (No Safety)
// 2022: $455,760.00 (1202%)                   | New Changes - $456,800 (1205%) (No Safety)
// 2021: $389,260.00 (1012%)                   | New Changes - $389,940 (1014%) (No Safety)
// ____________________________   $1,771,160   | $1,813,700
//
// Safety / With Chop - Test 3
//
// Results:
// 2025: $195,900.00 (460%)                   | New Changes - $232,000 (563%) (Safety)
// 2024: $448,120.00 (1180%)                  | New Changes - $444,660 (1170%) (Safety)
// 2023: $152,540.00 (336%)                   | New Changes - $165,580 (373%) (Safety)
// 2022: $420,440.00 (1101%)                  | New Changes - $420,320 (1101%) (Safety)
// 2021: $262,180.00 (649%)                   | New Changes - $321,160 (818%) (Safety)
// ____________________________   $1,479,180  | $1,583,720
//
// Safety / No Chop - Test 4
//
// Results:
// 2025:
// 2024:
// 2023:
// 2022:
// 2021:
// ____________________________
//

// Month Single Tests / (trades)
// 1
// Safety: $2080 (13)
// No Safety:  $3420 (23)
// 2
// Safety: $-60 (8)
// No Safety:  $220 (6)
// 3
// Safety: $1040 (11)
// No Safety:  $180 (11)
// 6
// Safety: $320 (8)
// No Safety:  -$1360 (9)
// 7
// Safety: $3640 (13)
// No Safety:  $8080 (11)
// 8
// Safety: $4200 (18)
// No Safety:  $5740 (21)
// 9
// Safety: $3440 (7)
// No Safety:  $2600 (14)
// 10
// Safety: $8180 (16)
// No Safety:  $7520 (17)
// 13
// Safety: $1460 (16)
// No Safety:  $880 (15)
// 14
// Safety: -$820 (7)
// No Safety:  $2280 (8)
// 15
// Safety: $2700 (9)
// No Safety:  $7200 (20)
// 16
// Safety: $-700 (5)
// No Safety:  $1920 (8)
// 17
// Safety: $740 (6)
// No Safety:  $920 (5)
// 20
// Safety: $980 (6)
// No Safety:  $920 (7)
// 21
// Safety: $840 (10)
// No Safety:  $680 (21)
// 22
// Safety: $7040 (11)
// No Safety:  $4380 (11)
// 23
// Safety: $980 (6)
// No Safety:  $3000 (19)

// Safety: $36,060
// No Safety: $48,580

const usage = `GoTrendTrader: live trade-idea monitor. Reports ideas only; it cannot place orders.

Usage:
  go run .                   Open the live dashboard
  go run . history           Show past trade ideas and their results
  go run . backtest          Backtest the trend strategy on cached data
  go run . backtest-swing    Backtest the swing strategy on cached data
  go run . backtest-trail    Backtest the trailing-stop swing strategy on cached data
  go run . backtest-recorded Backtest every strategy on recorded live data, after fees
  go run . review            Compare results so far with what testing predicted
  go run . sweep             Profit to move from trading into long-term spot
  go run . soxl              SOXL paper account and what it would hold now
  go run . backtest-soxl     Backtest the SOXL strategy on all available daily prices
  go run . plan              Long-term holdings: how much of each coin to hold now
  go run . plan-alert        Today's spot buys and sells, sent to Telegram and email
  go run . test-alert        Send a test message to Telegram and email
  go run . paper             Paper trades from the scored setups (paper took 3 marks one)
  go run . setups            W alerts and their results (setups took 3 marks one)
  go run . version           Show which version this is
  go run . data              Show recorded data and the space it uses
  go run . help              Show this message

Monitor options:
  -source weex|okx|kalshi|kraken|test
                             Override monitor.source in config.json
  -symbols BTC/USD,ETH/USD   Override monitor.symbols in config.json
  -timeframe 5m              Trend strategy candles: 5s 1m 5m 15m 1h 4h 8h 12h 1d
  -swing 4h,1d               Swing strategy candles, from the same list

History options:
  -source weex|okx|kalshi|kraken|test
                             Which journal to read (each source is kept separate)
  -symbol BTC/USD            Only this symbol
  -strategy trend|swing|trail  Only this strategy
  -open                      Only ideas that are still open
  -last 20                   Only the newest N ideas
`

// version.txt is built into the app, so a running copy can be checked against the repo.
//
//go:embed version.txt
var versionFile string

func main() {
	ui.Version = strings.TrimSpace(versionFile)
	args := os.Args[1:]
	cmd := "monitor"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}

	if err := notify.LoadEnv(".env"); err != nil {
		log.SetFlags(0)
		log.Fatalf("Error reading .env: %v", err)
	}

	var err error
	switch cmd {
	case "monitor":
		err = runMonitor(args)
	case "history":
		err = runHistory(args)
	case "backtest":
		cfg := mustLoadConfig()
		err = backtest.BacktestSOXL(cfg.Period)
	case "backtest-swing":
		err = backtest.BacktestSwing(mustLoadConfig())
	case "backtest-trail":
		err = backtest.BacktestTrail(mustLoadConfig())
	case "backtest-recorded":
		cfg := mustLoadConfig()
		fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
		source := fs.String("source", cfg.Monitor.Source, "weex, okx, kalshi or kraken")
		if err = fs.Parse(args); err == nil {
			cfg.Monitor.Source = strings.ToLower(*source)
			err = backtest.BacktestRecorded(cfg)
		}
	case "soxl":
		cfg := mustLoadConfig()
		mc := cfg.Monitor.WithDefaults()
		var t *soxl.Tracker
		if t, err = soxl.Open(cfg.SOXL.WithDefaults(), mc.JournalDir, mc.WeexBaseURL); err == nil {
			t.Refresh(context.Background())
			t.PrintStatus()
		}
	case "backtest-soxl":
		err = soxl.Backtest(context.Background(), mustLoadConfig().SOXL.WithDefaults())
	case "review":
		err = runReview(args)
	case "sweep":
		err = runSweep(args)
	case "paper":
		err = runPaper(args)
	case "setups":
		err = runSetups(args)
	case "version":
		fmt.Println("GoTrendTrader " + ui.Version)
	case "test-alert":
		err = runTestAlert()
	case "plan-alert":
		err = runPlanAlert()
	case "plan":
		err = runPlan(args)
	case "data":
		err = history.PrintUsage(history.StoreFromConfig(mustLoadConfig().Monitor.WithDefaults().Recorder))
	case "help":
		fmt.Print(usage)
	default:
		fmt.Print(usage)
		err = fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		log.SetFlags(0)
		log.Fatalf("Error: %v", err)
	}
}

func mustLoadConfig() *config.Config {
	cfg, err := config.LoadConfig()
	if err != nil {
		log.SetFlags(0)
		log.Fatalf("Error: %v\nRun this from the GoTrendTrader folder, next to config.json.", err)
	}
	return cfg
}

func runMonitor(args []string) error {
	fs := flag.NewFlagSet("monitor", flag.ContinueOnError)
	source := fs.String("source", "", "weex, okx, kalshi, kraken or test")
	symbols := fs.String("symbols", "", "comma-separated symbols, e.g. BTC/USD,ETH/USD")
	timeframe := fs.String("timeframe", "", "trend strategy candles, e.g. 5m")
	swing := fs.String("swing", "", "comma-separated swing strategy candles, e.g. 4h,1d")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg := mustLoadConfig()
	cfg.Monitor = cfg.Monitor.WithDefaults()
	if *source != "" {
		cfg.Monitor.Source = *source
	}
	if *symbols != "" {
		cfg.Monitor.Symbols = nil
		for _, s := range strings.Split(*symbols, ",") {
			if s = strings.TrimSpace(s); s != "" {
				cfg.Monitor.Symbols = append(cfg.Monitor.Symbols, s)
			}
		}
		if len(cfg.Monitor.Symbols) == 0 {
			return fmt.Errorf("-symbols did not contain any symbols")
		}
	}
	cfg.Monitor.Source = strings.ToLower(cfg.Monitor.Source)
	if *timeframe != "" {
		cfg.Monitor.Timeframe = *timeframe
	}
	if *swing != "" {
		cfg.Monitor.Swing.Timeframes = strings.Split(strings.ReplaceAll(*swing, " ", ""), ",")
	}

	feeds, err := market.New(cfg.Monitor)
	if err != nil {
		return err
	}
	journal, err := monitor.OpenJournal(cfg.Monitor.JournalDir, cfg.Monitor.Source)
	if err != nil {
		return err
	}
	mon := monitor.New(cfg, feeds, journal)
	alerts, err := notify.FromEnv(os.Getenv)
	if err != nil {
		return err
	}
	var warnings []func() []string
	if alerts != nil {
		defer alerts.Close(20 * time.Second)
		mon.SetAlert(func(ev monitor.Event) { alerts.Send(ui.AlertText(ev, journal.Ideas()...)) })
		warnings = append(warnings, alerts.Warnings)
	}
	mon.SetWarnings(func() []string {
		var out []string
		for _, w := range warnings {
			out = append(out, w()...)
		}
		return out
	})

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if cfg.Monitor.Recorder.Enabled && cfg.Monitor.Source != "test" {
		rec, err := history.NewRecorder(cfg.Monitor, feeds)
		if err != nil {
			return err
		}
		warnings = append(warnings, rec.Warnings)
		go rec.Run(ctx)
	}
	var panels []func() []string
	if cfg.SOXL.Enabled {
		t, err := soxl.Open(cfg.SOXL.WithDefaults(), cfg.Monitor.JournalDir, cfg.Monitor.WeexBaseURL)
		if err != nil {
			return err
		}
		t.OnChange = func(line string) {
			if alerts != nil {
				alerts.Send(line)
			}
			if !ui.IsInteractive() {
				fmt.Println(line)
			} else if cfg.Monitor.AlertBell {
				fmt.Print("\a")
			}
		}
		panels = append(panels, t.Lines)
		go t.Run(ctx)
	}
	if cfg.Plan.Enabled && cfg.Monitor.Source != "test" {
		p := newPlanner(cfg, feeds)
		p.Notify = func(text string) {
			if alerts != nil {
				alerts.Send(text)
			}
			if !ui.IsInteractive() {
				fmt.Println(text)
			} else if cfg.Monitor.AlertBell {
				fmt.Print("\a")
			}
		}
		panels = append(panels, p.Lines)
		go p.Run(ctx)
	}
	if cfg.WM.Enabled && cfg.Monitor.Source != "test" {
		w, err := wm.New(wm.Options{Symbol: cfg.WM.Symbol, MinVolume: cfg.WM.MinVolume, Require4h: cfg.WM.Require4h,
			Path: wm.Path(cfg.Monitor.JournalDir, cfg.Monitor.Source)}, feeds)
		if err != nil {
			return err
		}
		w.Notify = func(text string) {
			if alerts != nil {
				alerts.Send(text)
			}
			if !ui.IsInteractive() {
				fmt.Println(text)
			} else if cfg.Monitor.AlertBell {
				fmt.Print("\a")
			}
		}
		panels = append(panels, w.Lines)
		go w.Run(ctx)
	}
	if cfg.Score.Enabled && cfg.Monitor.Source != "test" {
		s, err := edge.New(edge.Options{CostPct: cfg.Score.CostPct, Path: edge.Path(cfg.Monitor.JournalDir), BaseURL: cfg.Monitor.OKXBaseURL})
		if err != nil {
			return err
		}
		s.Notify = func(text string) {
			if alerts != nil {
				alerts.Send(text)
			}
			if !ui.IsInteractive() {
				fmt.Println(text)
			} else if cfg.Monitor.AlertBell {
				fmt.Print("\a")
			}
		}
		panels = append(panels, s.Lines)
		go s.Run(ctx)
	}
	cal, err := news.New(cfg.NewsEvents, cfg.Monitor.JournalDir)
	if err != nil {
		return err
	}
	cal.Notify = func(text string) {
		if alerts != nil {
			alerts.Send(text)
		}
		if !ui.IsInteractive() {
			fmt.Println(text)
		} else if cfg.Monitor.AlertBell {
			fmt.Print("\a")
		}
	}
	panels = append(panels, cal.Lines)
	if cfg.Monitor.Source != "test" {
		go cal.Run(ctx)
	}
	mon.SetPanel(func() []string {
		var out []string
		for _, lines := range panels {
			out = append(out, lines()...)
		}
		return out
	})
	if ui.IsInteractive() {
		ui.RunDashboard(ctx, cancel, mon, cfg.Monitor.AlertBell)
		ui.PrintSessionSummary(journal.Ideas(), journal.CSVPath())
	} else {
		ui.RunPlain(ctx, mon)
	}
	return nil
}

// runPaper shows the paper trades, or records one you took.
func runPaper(args []string) error {
	path := edge.Path(mustLoadConfig().Monitor.WithDefaults().JournalDir)
	if len(args) == 0 {
		return edge.Report(os.Stdout, path, time.Now())
	}
	if len(args) == 2 && args[0] == "took" {
		id, err := strconv.Atoi(strings.TrimPrefix(args[1], "#"))
		if err != nil {
			return fmt.Errorf("%q is not a trade number", args[1])
		}
		if err := edge.MarkTaken(path, id); err != nil {
			return err
		}
		fmt.Printf("Marked #%d as taken.\n", id)
		return nil
	}
	return fmt.Errorf("use: go run . paper, or go run . paper took 3")
}

// runSetups lists the W alerts and their results, or records one you took.
func runSetups(args []string) error {
	mc := mustLoadConfig().Monitor.WithDefaults()
	path := wm.Path(mc.JournalDir, strings.ToLower(mc.Source))
	if len(args) == 0 {
		return wm.Report(os.Stdout, path)
	}
	if len(args) == 2 && args[0] == "took" {
		id, err := strconv.Atoi(strings.TrimPrefix(args[1], "#"))
		if err != nil {
			return fmt.Errorf("%q is not a setup number", args[1])
		}
		if err := wm.MarkTaken(path, id); err != nil {
			return err
		}
		fmt.Printf("Marked #%d as taken.\n", id)
		return nil
	}
	return fmt.Errorf("use: go run . setups, or go run . setups took 3")
}

func runTestAlert() error {
	alerts, err := notify.FromEnv(os.Getenv)
	if err != nil {
		return err
	}
	if alerts == nil {
		return fmt.Errorf("no alerts are set up; see Alerts in README.md")
	}
	alerts.Send("GoTrendTrader test alert\nAlerts are working.")
	alerts.Close(time.Minute)
	if w := alerts.Warnings(); len(w) > 0 {
		return fmt.Errorf("%s", strings.Join(w, "; "))
	}
	fmt.Println("Test alert sent to " + alerts.Channels() + ".")
	return nil
}

func runHistory(args []string) error {
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	source := fs.String("source", "", "weex, okx, kalshi, kraken or test")
	symbol := fs.String("symbol", "", "only this symbol")
	strat := fs.String("strategy", "", "only this strategy: trend, swing or trail")
	openOnly := fs.Bool("open", false, "only ideas that are still open")
	last := fs.Int("last", 0, "only the newest N ideas")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg := mustLoadConfig()
	mc := cfg.Monitor.WithDefaults()
	if *source != "" {
		mc.Source = *source
	}
	mc.Source = strings.ToLower(mc.Source)
	journal, err := monitor.OpenJournal(mc.JournalDir, mc.Source)
	if err != nil {
		return err
	}
	for _, w := range journal.Warnings {
		fmt.Fprintln(os.Stderr, "Warning:", w)
	}

	var ideas []monitor.Idea
	for _, i := range journal.Ideas() {
		if *symbol != "" && !strings.EqualFold(i.Symbol, *symbol) {
			continue
		}
		if *strat != "" && !strings.EqualFold(i.StrategyName(), *strat) {
			continue
		}
		if *openOnly && i.Status != monitor.StatusOpen {
			continue
		}
		ideas = append(ideas, i)
	}
	if *last > 0 && len(ideas) > *last {
		ideas = ideas[len(ideas)-*last:]
	}
	title := fmt.Sprintf("Trade idea history: %s", mc.Source)
	if mc.Source == "test" {
		title += " (simulated prices)"
	}
	ui.PrintHistory(ideas, title, journal.CSVPath(), ui.TermWidth(130))
	return nil
}
