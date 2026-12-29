package monitor

import (
	"testing"

	"trendtraderv2025/m/v2/config"
)

func TestSlotsKeptForFirstCoins(t *testing.T) {
	journal, err := OpenJournal(t.TempDir(), "weex")
	if err != nil {
		t.Fatal(err)
	}
	m := &Monitor{journal: journal, cfg: config.MonitorConfig{JournalDir: t.TempDir(), Source: "weex",
		TradeSymbols: []string{"ETH/USD", "ZEC/USD"}, FirstSymbols: []string{"ETH/USD"}, HeldForFirst: 2,
		Account: config.AccountConfig{Equity: 10000, MaxOpenTrades: 4},
	}}
	held := func(symbols ...string) {
		m.streams = nil
		for _, s := range symbols {
			m.streams = append(m.streams, &stream{symbol: s, engine: &Engine{open: &Idea{}}})
		}
	}
	for _, tc := range []struct {
		name     string
		held     []string
		eth, zec bool // may open
	}{
		{"others at their limit", []string{"ZEC/USD", "ZEC/USD"}, true, false},
		{"first coins don't count against others", []string{"ETH/USD", "ETH/USD", "ZEC/USD"}, true, true},
		{"account full", []string{"ETH/USD", "ETH/USD", "ZEC/USD", "ZEC/USD"}, false, false},
		{"coins with orders off take no slot", []string{"BNB/USD", "DOGE/USD", "BTC/USD", "BNB/USD", "ZEC/USD"}, true, true},
	} {
		held(tc.held...)
		if eth, zec := m.blocked("ETH/USD"), m.blocked("ZEC/USD"); (eth == "") != tc.eth || (zec == "") != tc.zec {
			t.Errorf("%s: eth %q, zec %q", tc.name, eth, zec)
		}
	}
}
