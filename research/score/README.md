# Rebuilding the paper-score model (`edge/model.json`)

Needs Python with numpy, numba and scikit-learn. Run from this folder:

    mkdir forced
    python forced_dl.py   # Binance futures 5m candles and open interest, 2021 to date (large)
    python combo.py       # results by year
    python export.py      # writes ../../edge/model.json

`forced_dl.py` has a fixed end date, and `combo.py` a fixed split (train 2021-22, choose
2023, test 2024 on). If the features change, `edge/features.go` must change with them.
