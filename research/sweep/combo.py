"""The parts that helped on 2021-23, put together, plus re-entry that only runs while it has been working.
Usage: combo.py <dir>"""
import sys, numpy as np
exec(open(__file__.replace('combo.py', 'test.py')).read().split("def show(")[0])

either = lambda r: calm(r) or strong(r)

def gated(tr, look=30):
    """Keeps a re-entry only if the last `look` re-entries that had finished by then made money on average."""
    R = (tr[:, 2] - 0.002) / tr[:, 3]; keep = np.ones(len(tr), bool)
    again = np.flatnonzero(tr[:, 4] > 0); by_exit = again[np.argsort(tr[again, 1])]; exits = tr[by_exit, 1]
    for i in again:
        n = np.searchsorted(exits, tr[i, 0])
        keep[i] = n >= look and R[by_exit[n - look:n]].mean() > 0
    return tr[keep]

base = trades(); sweep = trades(reclaim=240, window=6, maxre=1); adaptive = gated(sweep)
print("columns:", " | ".join(p[0] for p in PERIODS), " (spot, $25k)")
rows = [
    ('current rules', base, {}),
    ('A  filtered breakouts, 4 open', base, dict(allow=either, slots=4)),
    ('B  A + sweep re-entry', sweep, dict(allow=either, slots=4)),
    ('C  A + re-entry only while it works', adaptive, dict(allow=either, slots=4)),
    ('D  current rules + re-entry only while it works', adaptive, {}),
]
for cost in (0.002, 0.004):
    print(f"\nround-trip cost {cost:.1%}, risk 0.75% a trade")
    for name, tr, kw in rows:
        T, eq = portfolio(tr, cost=cost, **kw)
        print(line(name, stats(T, eq)))
print("\nMore risk on A (0.2% cost)")
for risk in (0.0075, 0.015, 0.03):
    T, eq = portfolio(base, allow=either, slots=4, risk=risk)
    d = np.diff(eq, prepend=0.0); curve = eq
    months = np.add.reduceat(d, np.arange(0, len(d), 30))
    print(line(f"risk {risk:.2%}", stats(T, eq)))
    print(f"      whole 2021-2026: ${d.mean():+.0f}/day, largest fall ${(np.maximum.accumulate(np.maximum(curve, 0)) - curve).max():.0f}, "
          f"30-day blocks that made money {(months > 0).mean():.0%}, days of $150+ {(d >= 150).mean():.0%}, days of -$150 or worse {(d <= -150).mean():.0%}")

mine = [COINS.index(c) for c in "BTC ETH SOL DOGE BNB ZEC".split()]
for label, coins in (('the app\'s 6 coins', mine), ('the other 10 coins', [i for i in range(16) if i not in mine])):
    print(f"\n{label}, 0.2% cost, risk 0.75%")
    for name, tr, kw in rows[:3]:
        T, eq = portfolio(tr[np.isin(tr[:, 5], coins)], **kw)
        print(line(name, stats(T, eq)))
