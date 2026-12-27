# Sweep or real move? (December 2026)

Research scripts, not part of the app. `dl.py <dir>` downloads hourly candles with taker-buy volume and futures open
interest (16 coins, about 10 minutes); `study.py <dir>` needs numpy and lightgbm.

41,838 breaks of yesterday's high or low and of 4h swing points, 2021 to December 2026. Price reversed about as often as it
carried on (mostly 45-52%), whatever the close, wick, volume or open interest showed. A model using every clue scored
0.52 (2024-25) and 0.51 (2026), where 0.50 is no skill. Its highest-rated 3% of breaks averaged +0.06% and +0.34% after
costs, too few and uneven to build on. Order-book and liquidation-map history was not available.
