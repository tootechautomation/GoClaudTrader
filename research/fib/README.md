# Fib retracement, higher-timeframe trend, lower-timeframe entry (December 2026)

Research scripts, not part of the app. Needs numpy and numba. Each takes a working folder holding an `m1/` subfolder.

1. `dl.py`      downloads 1m Binance spot candles for 16 coins, 2021 to now
2. `bt.py`      384 settings, spot and shorts (about 1 minute)
3. `report.py`  ranks on 2021-23, then shows 2024-25 and 2026
4. `control.py` compares the fib entry with random entries, and measures drawdown

Result, spot, 0.2% round trip, $10,000: the best picks made about $4-7 a day on 0.8 trades a day and nothing in 2026.
No setting with 3+ trades a day made more than a few dollars a day. Holding until the trend changes was the best exit.
Random entries with the same trend, stop and exit did as well as fib entries, so the fib zone added nothing measurable.
