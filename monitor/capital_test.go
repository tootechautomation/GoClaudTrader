package monitor

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"trendtraderv2025/m/v2/config"
	"trendtraderv2025/m/v2/market"
)

func trailTrade(r, pct float64, at time.Time) Idea {
	return Idea{Strategy: StrategyTrail, Status: StatusClosed, ResultR: r, ResultPct: pct, Notional: 1000, ClosedAt: at}
}

func TestCapitalAndSweeps(t *testing.T) {
	now := time.Now()
	acct := config.AccountConfig{Equity: 1000, MaxDrawdownPct: 35}
	ago := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

	ideas := []Idea{trailTrade(1, 20, ago(5)), trailTrade(-1, -5, ago(3)), {Status: StatusOpen, ResultPct: 99, Notional: 1000}}
	c := ComputeCapital(acct, ideas, []Sweep{{Time: ago(4), Amount: 100}}, nil)
	if !near(c.Profit, 150) || !near(c.Balance, 1050) || !near(c.Excess(), 50) || !near(c.Sizing(), 1000) {
		t.Errorf("%+v", c)
	}
	if !near(c.DrawdownPct, 50.0/1100*100) { // the sweep isn't a loss: the best is 1200 less the 100 moved
		t.Errorf("drawdown = %v", c.DrawdownPct)
	}

	// Down 40%, then an open trade closes well. It stays stopped until resumed.
	ideas = []Idea{trailTrade(-1, -40, ago(5)), trailTrade(1, 30, ago(3))}
	if c = ComputeCapital(acct, ideas, nil, nil); !c.Stopped || !near(c.DrawdownPct, 10) || !near(c.Sizing(), 900) {
		t.Errorf("%+v", c)
	}
	if c = ComputeCapital(acct, ideas, nil, []Sweep{{Time: ago(1)}}); c.Stopped || c.DrawdownPct != 0 {
		t.Errorf("resumed: %+v", c)
	}
	if c = ComputeCapital(acct, ideas[:1], nil, []Sweep{{Time: ago(9)}}); !c.Stopped {
		t.Error("an earlier resume must not cover a later loss")
	}
	if c = ComputeCapital(acct, []Idea{trailTrade(-1, -200, now)}, nil, nil); c.Sizing() != 0 {
		t.Errorf("%+v", c)
	}

	path := filepath.Join(t.TempDir(), "sweeps.jsonl")
	if s, err := LoadSweeps(path); err != nil || s != nil {
		t.Errorf("missing file: %v %v", s, err)
	}
	for _, a := range []float64{25, 75} {
		if err := AddSweep(path, Sweep{Time: now, Amount: a}); err != nil {
			t.Fatal(err)
		}
	}
	if s, err := LoadSweeps(path); err != nil || len(s) != 2 || s[1].Amount != 75 {
		t.Errorf("%v %v", s, err)
	}
}

func TestSizesShrinkAfterLosses(t *testing.T) {
	cfg := &config.Config{}
	cfg.Monitor = config.MonitorConfig{Source: "test", Symbols: []string{"BTC/USD"}}.WithDefaults()
	cfg.Monitor.Account.Equity = 1000
	cfg.Monitor.JournalDir = t.TempDir()
	cfg.Monitor.Trail.Enabled = true
	feeds, err := market.New(cfg.Monitor)
	if err != nil {
		t.Fatal(err)
	}
	j, err := OpenJournal(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	m := New(cfg, feeds, j)
	e := m.streams[0].engine
	equity := func() float64 { a, _ := e.cfg.Live(); return a.Equity }
	if got := equity(); got != 1000 {
		t.Errorf("equity at the start = %v", got)
	}
	lost := trailTrade(-1, -40, time.Now())
	lost.ID = 1
	if err := j.Record(Event{Type: EventClose, Idea: lost}); err != nil {
		t.Fatal(err)
	}
	if got := equity(); got != 600 {
		t.Errorf("equity after losing $400 = %v", got)
	}
}

func TestReviewVerdicts(t *testing.T) {
	now := time.Now()
	run := func(n int, r float64) Review {
		var ideas []Idea
		for k := 0; k < n; k++ {
			ideas = append(ideas, trailTrade(r, r, now.Add(time.Duration(k-n)*time.Hour)))
		}
		return ReviewTrail(ideas, time.Time{})
	}
	for _, c := range []struct {
		n    int
		r    float64
		want string
	}{{0, 0, "No finished"}, {5, -1, "Too few"}, {40, TestedAvgR, "In line"}, {40, -1, "Worse than"}, {40, 2, "Better than"}} {
		if got := run(c.n, c.r); !strings.HasPrefix(got.Verdict, c.want) {
			t.Errorf("%d trades of %vR: %q", c.n, c.r, got.Verdict)
		}
	}
	if r := run(40, -1); math.Abs(r.MaxDrawdown-40) > 1e-9 {
		t.Errorf("drawdown = %v", r.MaxDrawdown)
	}
	old := []Idea{trailTrade(1, 1, now.AddDate(0, 0, -10)), trailTrade(1, 1, now)}
	if r := ReviewTrail(old, now.AddDate(0, 0, -7)); r.Trades != 1 {
		t.Errorf("last 7 days has %d trades", r.Trades)
	}
}

func TestRiskFollowsTheMarket(t *testing.T) {
	cfg := &config.Config{}
	cfg.Monitor = config.MonitorConfig{Source: "test", Symbols: []string{"BTC/USD"}, JournalDir: t.TempDir()}
	cfg.Monitor.Account = config.AccountConfig{Equity: 1000, RiskPct: 0.75, AdaptRisk: true, CalmRiskPct: 1, WildRiskPct: 0.375}
	cfg.Monitor = cfg.Monitor.WithDefaults()
	cfg.Monitor.Trail.Enabled = true
	feeds, err := market.New(cfg.Monitor)
	if err != nil {
		t.Fatal(err)
	}
	j, err := OpenJournal(cfg.Monitor.JournalDir, "test")
	if err != nil {
		t.Fatal(err)
	}
	m := New(cfg, feeds, j)
	now := time.Now()
	for _, c := range []struct {
		state string
		at    time.Time
		risk  float64
	}{{"calm", now, 1}, {"normal", now, 0.75}, {"wild", now, 0.375}, {"", now, 0.75}, {"calm", now.Add(-72 * time.Hour), 0.75}} {
		m.marketState, m.marketAt = c.state, c.at
		i := Idea{Side: "long", Entry: 100, Stop: 95}
		m.streams[0].engine.size(&i)
		if math.Abs(i.Size*5-1000*c.risk/100) > 1e-9 || i.RiskPct != c.risk {
			t.Errorf("%q at %v: risks $%.2f (%v%%), want %v%%", c.state, c.at, i.Size*5, i.RiskPct, c.risk)
		}
	}
	cfg.Monitor.Account.AdaptRisk = false
	if got := cfg.Monitor.Account.RiskFor("calm"); got != 0.75 {
		t.Errorf("turned off, risk = %v", got)
	}
}

func TestCompounding(t *testing.T) {
	c := Capital{Start: 1000, Balance: 1500}
	if c.Sizing() != 1000 {
		t.Error("profit set aside for savings shouldn't be risked")
	}
	c.Compound = true
	if c.Sizing() != 1500 {
		t.Error("profit should compound while sweeps are off")
	}
}

func TestByCoin(t *testing.T) {
	a, b := trailTrade(1, 1, time.Now()), trailTrade(-1, -1, time.Now())
	a.Symbol, b.Symbol = "BTC/USD", "ETH/USD"
	open := Idea{Symbol: "BTC/USD", Strategy: StrategyTrail, Status: StatusOpen}
	if got := ByCoin([]Idea{a, a, b, open}); len(got["BTC/USD"]) != 2 || len(got["ETH/USD"]) != 1 {
		t.Errorf("%v", got)
	}
}
