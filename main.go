package main

import (
	"context"
	_ "embed"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"trendtraderv2025/m/v2/backtest"
	"trendtraderv2025/m/v2/bench"
	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/edge"
	"trendtraderv2025/m/v2/history"
	"trendtraderv2025/m/v2/judge"
	"trendtraderv2025/m/v2/market"
	"trendtraderv2025/m/v2/monitor"
	"trendtraderv2025/m/v2/news"
	"trendtraderv2025/m/v2/newswatch"
	"trendtraderv2025/m/v2/notify"
	"trendtraderv2025/m/v2/shadow"
	"trendtraderv2025/m/v2/soxl"
	"trendtraderv2025/m/v2/strength"
	"trendtraderv2025/m/v2/ui"
	"trendtraderv2025/m/v2/watch"
	"trendtraderv2025/m/v2/web"
)

const usage = `GoTrendTrader: live trade-idea monitor. Reports ideas only; it cannot place orders.

Usage:
  go run .                   Open the live dashboard
  go run . history           Show past trade ideas and their results
  go run . backtest-recorded Backtest the breakout strategies on recorded data, after fees
  go run . review            Compare results so far with what testing predicted
  go run . sweep             Profit to move from trading into long-term spot
  go run . soxl              SOXL paper account and what it would hold now
  go run . backtest-soxl     Backtest the SOXL strategy on all available daily prices
  go run . plan              Long-term holdings: how much of each coin to hold now
  go run . plan-alert        Today's spot buys and sells, sent to Telegram and email
  go run . test-alert        Send a test message to Telegram and email
  go run . watch             What price did after each real-time warning
  go run . shadow            What taking profit early would have done, trade by trade
  go run . newswatch         What cutting longs on war news would have done
  go run . fast              The fast paper trades and how each rule has done
  go run . strength          The strongest-against-weakest paper book
  go run . bench             The fixed test of the whole pullback bot, against the saved result
  go run . paper             Paper trades and their results (paper took 3, or L3, marks one)
  go run . version           Show which version this is
  go run . data              Show recorded data and the space it uses
  go run . help              Show this message

Monitor options:
  -source weex|okx|kalshi|kraken|test
                             Override monitor.source in config.json
  -symbols BTC/USD,ETH/USD   Override monitor.symbols in config.json
  -classic                   Start the terminal in its original layout (the v key switches)
  -web 127.0.0.1:8787        Also serve a view-only dashboard to a browser (off by default)

History options:
  -source weex|okx|kalshi|kraken|test
                             Which journal to read (each source is kept separate)
  -symbol BTC/USD            Only this symbol
  -strategy trail|line       Only this strategy (old journals also: trend, swing)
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
	case "watch":
		err = watch.Report(os.Stdout, watch.Path(mustLoadConfig().Monitor.WithDefaults().JournalDir))
	case "fast":
		err = watch.FastReport(os.Stdout, watch.FastPath(mustLoadConfig().Monitor.WithDefaults().JournalDir))
	case "strength":
		err = strength.Report(os.Stdout, strength.Path(mustLoadConfig().Monitor.WithDefaults().JournalDir))
	case "bench":
		err = bench.Command(context.Background(), os.Stdout, mustLoadConfig().Monitor.WithDefaults(), ui.Version, args)
	case "paper":
		err = runPaper(args)
	case "version":
		fmt.Println("GoTrendTrader " + ui.Version)
	case "shadow":
		err = shadow.Report(os.Stdout, shadow.Path(mustLoadConfig().Monitor.WithDefaults().JournalDir))
	case "newswatch":
		err = newswatch.Report(os.Stdout, newswatch.Path(mustLoadConfig().Monitor.WithDefaults().JournalDir))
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
	classic := fs.Bool("classic", false, "start the terminal dashboard in its original layout (v switches)")
	webAddr := fs.String("web", "", "serve a view-only browser dashboard on this local address")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg := mustLoadConfig()
	cfg.Monitor = cfg.Monitor.WithDefaults()
	if *source != "" {
		cfg.Monitor.Source = *source
	}
	if *symbols != "" {
		cfg.Monitor.Symbols, cfg.Monitor.TradeSymbols = nil, nil // coins named by hand are all traded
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
	if alerts == nil {
		warnings = append(warnings, func() []string {
			return []string{"Telegram and email alerts are off: no settings found in .env (check with: go run . test-alert)"}
		})
	}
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
	var desk *judge.Desk
	if cfg.Monitor.Judge && cfg.Monitor.Source != "test" {
		desk = judge.NewDesk(judge.DefaultSources(cfg.Monitor.WithDefaults().OKXBaseURL))
		desk.Notify = func(text string) {
			if alerts != nil {
				alerts.Send(text)
			}
		}
		first, done := context.WithTimeout(ctx, 45*time.Second) // so the first orders are judged too
		desk.Refresh(first)
		done()
		mon.SetJudge(desk.Judge)
	}
	var watcher *watch.Watcher
	if cfg.Monitor.Watch && cfg.Monitor.Source != "test" {
		if watcher, err = newWatcher(cfg.Monitor.WithDefaults(), mon); err != nil {
			return err
		}
		if err := useReads(watcher, cfg.Monitor.WithDefaults(), desk); err != nil {
			return err
		}
		if mc := cfg.Monitor.WithDefaults(); mc.Fast {
			fee := mc.SourceFees()
			if err := watcher.UseFast(mc.JournalDir, watch.FastCosts{MakerPct: fee.MakerPct, TakerPct: fee.TakerPct + fee.SlippagePct}); err != nil {
				return err
			}
		}
		watcher.Notify = func(text string) {
			if alerts != nil {
				alerts.Send(text)
			}
			if !ui.IsInteractive() {
				fmt.Println(text)
			}
		}
		go watcher.Run(ctx)
		if desk != nil {
			desk.Story = watcher.Headline
		}
	}
	var onNews *newswatch.Watch
	if mc := cfg.Monitor.WithDefaults(); mc.NewsWatch && desk != nil {
		if onNews, err = newNewsWatch(mc, journal); err != nil {
			return err
		}
		onNews.Notify = func(text string) {
			if alerts != nil {
				alerts.Send(text)
			}
			if !ui.IsInteractive() {
				fmt.Println(text)
			}
		}
		desk.Fresh = onNews.Headline
		go onNews.Run(ctx)
	}
	if desk != nil {
		go desk.Run(ctx)
	}
	if cfg.Monitor.Recorder.Enabled && cfg.Monitor.Source != "test" {
		rec, err := history.NewRecorder(cfg.Monitor, feeds)
		if err != nil {
			return err
		}
		warnings = append(warnings, rec.Warnings)
		go rec.Run(ctx)
	}
	var panels []func() []monitor.Section
	add := func(page monitor.Page, title string, lines func() []string, brief func() string) {
		panels = append(panels, func() []monitor.Section {
			s := monitor.Section{Page: page, Title: title, Lines: lines()}
			if brief != nil {
				s.Brief = brief()
			}
			return []monitor.Section{s}
		})
	}
	if desk != nil {
		add(monitor.PageSignals, "NEWS AND JUDGE", desk.Lines, nil)
	}
	if onNews != nil {
		panels = append(panels, onNews.Sections)
	}
	if watcher != nil {
		panels = append(panels, watcher.Sections)
	}
	if mc := cfg.Monitor.WithDefaults(); mc.Shadow && mc.Source != "test" {
		t, err := newShadow(mc, journal)
		if err != nil {
			return err
		}
		add(monitor.PageBooks, "PROFIT-TAKING TRACKER", t.Lines, nil)
		go t.Run(ctx)
	}
	if mc := cfg.Monitor.WithDefaults(); mc.Strength.Enabled && mc.Source != "test" {
		book, err := newStrength(mc)
		if err != nil {
			return err
		}
		book.Notify = func(text string) {
			if alerts != nil {
				alerts.Send(text)
			}
			if !ui.IsInteractive() {
				fmt.Println(text)
			}
		}
		add(monitor.PageBooks, "STRENGTH BOOK", book.Lines, book.Brief)
		go book.Run(ctx)
	}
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
		add(monitor.PageBooks, "SOXL", t.Lines, t.Brief)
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
		add(monitor.PageBooks, "PLAN", p.Lines, nil)
		go p.Run(ctx)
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
		add(monitor.PageBooks, "PAPER SCORES", s.Lines, nil)
		go s.Run(ctx)
	}
	if cfg.Score.Lines && cfg.Monitor.Source != "test" {
		s, err := edge.NewLines(edge.Options{CostPct: cfg.Score.CostPct, Path: edge.LinePath(cfg.Monitor.JournalDir), BaseURL: cfg.Monitor.OKXBaseURL})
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
		add(monitor.PageBooks, "PAPER SCORES", s.Lines, nil)
		mon.SetGuides(s.Guides)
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
	add(monitor.PageMain, "", cal.Lines, nil)
	if cfg.Monitor.Source != "test" {
		go cal.Run(ctx)
	}
	mon.SetPanel(func() []monitor.Section {
		var out []monitor.Section
		for _, sections := range panels {
			out = append(out, sections()...)
		}
		return out
	})
	if *webAddr != "" {
		own, err := market.New(cfg.Monitor) // feeds of its own, as each remembers what it has handed over
		if err != nil {
			return err
		}
		if err := web.Start(ctx, *webAddr, ui.Version, mon.View, own.Build); err != nil {
			return err
		}
		if !ui.IsInteractive() {
			fmt.Println("Browser dashboard: http://" + *webAddr)
		}
	}
	if ui.IsInteractive() {
		ui.RunDashboard(ctx, cancel, mon, cfg.Monitor.AlertBell, *classic)
		ui.PrintSessionSummary(journal.Ideas(), journal.CSVPath())
	} else {
		ui.RunPlain(ctx, mon)
	}
	return nil
}

// useReads gives the watcher feeds of its own for the hourly and 4h market read.
func useReads(w *watch.Watcher, mc config.MonitorConfig, desk *judge.Desk) error {
	feeds, err := market.New(mc)
	if err != nil {
		return err
	}
	hourly, err := feeds.Build("1h", time.Minute)
	if err != nil {
		return err
	}
	four, err := feeds.Build("4h", time.Minute)
	if err != nil {
		return err
	}
	var oi func(string) float64
	if desk != nil {
		oi = desk.OI4h
	}
	w.UseReads(hourly, four, oi)
	return nil
}

// newNewsWatch records what acting on war news would have done, with a feed of its own.
func newNewsWatch(mc config.MonitorConfig, journal *monitor.Journal) (*newswatch.Watch, error) {
	feeds, err := market.New(mc)
	if err != nil {
		return nil, err
	}
	hourly, err := feeds.Build("1h", time.Minute)
	if err != nil {
		return nil, err
	}
	return newswatch.Open(mc.JournalDir, hourly, journal.Ideas, mc.SourceFees().TakerPct)
}

// newShadow records other ways of taking profit beside the bot's trades, with a feed of its own.
func newShadow(mc config.MonitorConfig, journal *monitor.Journal) (*shadow.Tracker, error) {
	feeds, err := market.New(mc)
	if err != nil {
		return nil, err
	}
	four, err := feeds.Build("4h", 5*time.Minute)
	if err != nil {
		return nil, err
	}
	return shadow.Open(mc.JournalDir, four, journal.Ideas, mc.SourceFees().TakerPct)
}

// newStrength opens the strength book, with a 4h feed of its own.
func newStrength(mc config.MonitorConfig) (*strength.Book, error) {
	feeds, err := market.New(mc)
	if err != nil {
		return nil, err
	}
	four, err := feeds.Build("4h", 5*time.Minute)
	if err != nil {
		return nil, err
	}
	s, fee := mc.Strength, mc.SourceFees()
	return strength.Open(mc.JournalDir, strength.Settings{Coins: s.Coins, LookbackDays: s.LookbackDays, Each: s.Each,
		Dollars: s.Dollars, CostPct: fee.TakerPct + fee.SlippagePct}, four)
}

// newWatcher follows every symbol between candle closes, with feeds of its own.
func newWatcher(mc config.MonitorConfig, mon *monitor.Monitor) (*watch.Watcher, error) {
	// A set of its own, so its requests never hold up the ones that trade.
	feeds, err := market.New(mc)
	if err != nil {
		return nil, err
	}
	minute, err := feeds.Build("1m", 10*time.Second)
	if err != nil {
		return nil, err
	}
	quarter, err := feeds.Build("15m", time.Minute)
	if err != nil {
		return nil, err
	}
	w, err := watch.New(mc.JournalDir, append(slices.Clone(mc.Symbols), mc.PerpSymbols...), minute, quarter)
	if err != nil {
		return nil, err
	}
	// Every warning on a contract that comes first, such as SOXL; others only against a position.
	w.Always = slices.DeleteFunc(slices.Clone(mc.PerpSymbols), func(s string) bool { return !mc.First(s) })
	w.Positions = func() []watch.Position {
		var out []watch.Position
		for _, i := range mon.Held() {
			out = append(out, watch.Position{ID: i.ID, Symbol: i.Symbol, Side: i.Side, Waiting: i.Status == monitor.StatusPending})
		}
		return out
	}
	return w, nil
}

// runPaper shows the paper trades, or records one you took.
func runPaper(args []string) error {
	dir := mustLoadConfig().Monitor.WithDefaults().JournalDir
	path := edge.Path(dir)
	if len(args) == 0 {
		if err := edge.Report(os.Stdout, path, time.Now()); err != nil {
			return err
		}
		fmt.Println()
		return edge.ReportLines(os.Stdout, edge.LinePath(dir))
	}
	if len(args) == 2 && args[0] == "took" {
		num, short := strings.CutPrefix(strings.ToUpper(strings.TrimPrefix(args[1], "#")), "L")
		id, err := strconv.Atoi(num)
		if err != nil {
			return fmt.Errorf("%q is not a trade number", args[1])
		}
		mark := edge.MarkTaken
		if short {
			path, mark = edge.LinePath(dir), edge.MarkLineTaken
		}
		if err := mark(path, id); err != nil {
			return err
		}
		fmt.Printf("Marked %s as taken.\n", args[1])
		return nil
	}
	return fmt.Errorf("use: go run . paper, or go run . paper took 3")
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
	strat := fs.String("strategy", "", "only this strategy: trail or line; old journals also trend and swing")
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
