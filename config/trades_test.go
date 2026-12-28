package config

import "testing"

func TestTrades(t *testing.T) {
	if !(MonitorConfig{}).Trades("BTC/USD") {
		t.Error("with no list every coin trades")
	}
	m := MonitorConfig{TradeSymbols: []string{"ETH/USD"}}
	if !m.Trades("ETH/USD") || m.Trades("BTC/USD") {
		t.Error("only listed coins trade")
	}
}
