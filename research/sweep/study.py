"""What the 3%+ winners had in common, what the bad days looked like, and how often a stop was only a wick."""
import sys, numpy as np
from bt import *
load()
base = trades()
F = features()
T, eq = portfolio(base)
print("columns:", " | ".join(p[0] for p in PERIODS), " (spot, $25k, 0.2% round trip; t = trades a day)")
print(line('current rules', stats(T, eq)))

ret = T[:, 2] - 0.002; R = ret / T[:, 3]
big = ret > 0.03
print(f"\n{len(T)} trades: {big.mean():.0%} made over 3% and earned ${T[big, 9].sum():+.0f}; the rest ${T[~big, 9].sum():+.0f}")
X = np.array([F[(int(r[5]), int(r[6]))] for r in T])
print("\nBy what was known at entry: average result in R for the lowest, middle and highest third")
for i, name in enumerate(FEATS):
    edges = np.quantile(X[:, i], [1/3, 2/3])
    group = np.searchsorted(edges, X[:, i], 'right')
    row = []
    for _, a, b in PERIODS:
        m = (T[:, 0] >= a) & (T[:, 0] < b)
        row.append(" ".join(f"{R[m & (group == g)].mean():+5.2f}" if (m & (group == g)).sum() > 20 else "    -" for g in range(3)))
    print(f"  {name:18} cuts {edges[0]:6.2f} {edges[1]:6.2f}   " + " | ".join(row))

daily = np.diff(eq, prepend=0.0)
worst = np.argsort(daily)[:40]
btc = DATA['BTC']['daily']
move = np.array([btc[1][i] / btc[1][i-1] - 1 for i in np.searchsorted(btc[0], DAYS[worst] + 86400)])
held = [((T[:, 0] < DAYS[i]) & (T[:, 1] > DAYS[i])).sum() for i in worst]
print(f"\n40 worst days: ${daily[worst].sum():+.0f} together, average ${daily[worst].mean():+.0f}. Bitcoin fell on {(move < 0).sum()} of them (median {np.median(move):+.1%}); "
      f"median positions already held {np.median(held):.0f} of 6")
up_before = np.array([daily[max(i-5, 0):i].sum() for i in worst])
print(f"  the 5 days before them had been profitable {(up_before > 0).mean():.0%} of the time (mostly open profit being given back)")

# After a stop, did price come back above it, and then carry on?
print("\nStop-outs:")
for _, a, b in PERIODS:
    back = run_on = n = 0
    for r in base[(base[:, 1] >= a) & (base[:, 1] < b)]:
        d = DATA[COINS[int(r[5])]]; i = np.searchsorted(d['t'], r[1])
        stop = r[7] * (1 + r[2]); R1 = r[7] * r[3]
        after = slice(i + 1, i + 1 + 1440)
        hit = np.flatnonzero(d['c'][after] > stop * 1.005)
        n += 1
        if len(hit):
            back += 1
            j = i + 1 + hit[0]
            fwd = d['h'][j:j + 7 * 1440]
            down = d['l'][j:j + 7 * 1440] < stop - R1 / 2
            upto = np.argmax(down) if down.any() else len(down)
            run_on += bool(upto and fwd[:upto].max() > stop + R1)
    print(f"  {n:4} stops: price was back 0.5% above the stop within a day {back / n:.0%}; "
          f"then gained a full risk unit before losing half of one {run_on / n:.0%}")
