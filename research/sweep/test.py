"""Variants of the breakout strategy: re-entry after a sweep, wick-proof stops, entry filters and bad-day controls.
Usage: test.py <dir>"""
import sys, numpy as np
from bt import *
load()
F = features()
info = lambda r: F[(int(r[5]), int(r[6]))]
calm = lambda r: info(r)[2] < 2.0        # ATR under 2% of price
strong = lambda r: info(r)[0] >= 2.0     # breakout candle at least 2 ATR from low to high
btc_c = DATA['BTC']['c']; btc_t = DATA['BTC']['t']
def btc_ok(r):
    i = np.searchsorted(btc_t, r[0]) - 1
    return btc_c[i] / btc_c[i - 1440] - 1 > -0.03

def show(label, tr, **kw):
    T, eq = portfolio(tr, **kw)
    st = stats(T, eq)
    print(line(label, st))
    return st, T

base = trades()
print("columns:", " | ".join(p[0] for p in PERIODS), " (spot, $25k, 0.2% round trip)")
show('current rules', base)

print("\n1. Get back in after a stop (reclaim of the stop price = sweep)")
for reclaim, window, maxre in ((15, 2, 1), (60, 2, 1), (60, 6, 1), (60, 12, 1), (240, 6, 1), (240, 12, 2), (60, 6, 2)):
    tr = trades(reclaim=reclaim, window=window, maxre=maxre)
    st, T = show(f"re-enter on {reclaim}m close, within {window} candles, x{maxre}", tr)
    R = (T[:, 2] - 0.002) / T[:, 3]; again = T[:, 4] > 0
    print("      the re-entries alone, average R: " + " | ".join(
        f"{R[again & (T[:, 0] >= a) & (T[:, 0] < b)].mean():+.2f}" for _, a, b in PERIODS) + "   first entries: " + " | ".join(
        f"{R[~again & (T[:, 0] >= a) & (T[:, 0] < b)].mean():+.2f}" for _, a, b in PERIODS))

print("\n2. Don't stop on a wick: exit only when a candle closes below (hard stop further down)")
for mode in (60, 240):
    for hard in (0.5, 1.0, 2.0):
        show(f"{mode}m close, hard stop {hard} ATR lower", trades(stopmode=mode, hard=hard))

print("\n3. Protect open profit")
for be in (1.0, 2.0):
    show(f"stop to break-even after +{be:.0f}R", trades(breakeven=be))

print("\n4. Only the kind of breakout the big winners came from")
show('calm coins only', base, allow=calm)
show('strong breakout candle only', base, allow=strong)
show('either', base, allow=lambda r: calm(r) or strong(r))

print("\n5. Bad-day controls")
show('at most 4 open', base, slots=4)
show('at most 2 new a day', base, per_day=2)
show('no new entries after a -2% day', base, day_loss=0.02)
show('no entries when BTC is down 3% on the day', base, allow=btc_ok)
for drop, tight in ((0.03, 1.0), (0.05, 1.0), (0.03, 2.0)):
    show(f"BTC down {drop:.0%}: pull stops to {tight:.0f} ATR", trades(drop=drop, tight=tight))
