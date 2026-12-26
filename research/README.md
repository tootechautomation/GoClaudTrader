# 1-minute model study (December 2026)

Research scripts, not part of the app. Each takes a working folder as its argument. Needs numpy and lightgbm.

1. `dl1.py`  downloads Binance spot 1m candles into `<dir>/m1/`
2. `ml.py`   builds features, trains every quarter on earlier data only, writes predictions to `<dir>/out/` (create it first; about 20 minutes or more)
3. `sim.py`  trades the predictions as one $10,000 account at several fee levels
4. `roll.py` retrains monthly on the last year only (run after `ml.py`)

Result: a small edge for one-hour holds on the strongest 0.1% of signals. It paid at about $20 per $10,000 round trip in
2024 and 2025, not in 2026, and not at $50. Settings were compared on the test years, so expect less.
