"""Is the fib zone better than buying at random moments with the same trend, stop and exit? Usage: control.py <dir>"""
import sys, numpy as np, datetime as dt
sys.argv = sys.argv[:2]
from bt import *
load()
BEST = ('4h', '4h', '15m', 0.382, False, 0, 0.0)  # smallest drawdown for its profit among the top picks on 2021-23

def show(label, both, cost=0.002, slots=6, risk=0.0075, sides=(1,)):
    p = portfolio(np.concatenate([both[s] for s in sides]), cost, slots, risk)
    print(f"{label:34}" + " | ".join(f"{t:4.1f}/d ${d:+5.1f}/d dd${dd:6.0f}" for t, d, dd, w, h in (stats(p, a, b) for _, a, b in PERIODS)))
    return p

print('columns: 2021-23 | 2024-25 | 2026, spot, 0.2% round trip')
p = show('fib 0.382 dip + 15m trigger', work(BEST)[1])
show('no dip needed, 15m breakout', work(BEST[:3] + (0.0,) + BEST[4:])[1])
for prob in (0.005, 0.02, 0.08):
    show(f'random entry, chance {prob}', work(('4h', '4h', 'rnd', 0.382, False, 0, prob))[1])

month = {}
for r in p:
    k = dt.datetime.fromtimestamp(r[1], dt.timezone.utc).strftime('%Y-%m'); month[k] = month.get(k, 0) + r[2]
v = np.array(list(month.values())); g = p[:, 2]
print(f"\nmonths that made money {(v > 0).sum()} of {len(v)}; worst month ${v.min():+.0f}; best ${v.max():+.0f}")
print(f"best 5% of trades made ${np.sort(g)[-len(g)//20:].sum():+.0f} of ${g.sum():+.0f} total")
print('by year', {y: round(float(p[(p[:, 0] >= ts(y)) & (p[:, 0] < ts(y + 1)), 2].sum())) for y in range(2021, 2027)})

# Drawdown including open trades, valued at each day's close
close = {k: (DATA[1][c]['t'], DATA[1][c]['c']) for k, c in enumerate(COINS)}
days = np.arange(ts(2021), ts(2026, 12) + 26 * 86400, 86400)
for risk in (0.0075, 0.015, 0.03):
    for slots in (6, 3):
        q = portfolio(work(BEST)[1][1], 0.002, slots, risk)
        eq = np.zeros(len(days))
        for en, ex, pnl, size, coin, side, price in q:
            t, c = close[int(coin)]
            live = (days > en) & (days <= ex)
            eq[live] += size * (c[np.searchsorted(t, days[live]) - 1] / price - 1)
            eq[days > ex] += pnl
        dd = (np.maximum.accumulate(np.maximum(eq, 0)) - eq).max()
        per = eq[-1] / len(days)
        print(f"risk {risk:.2%}, {slots} slots: ${per:+.1f}/day average, largest fall from a high ${dd:.0f}; account needed for $150/day: ${10000 * 150 / per:,.0f}")
