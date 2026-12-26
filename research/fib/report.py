"""Ranks the settings on 2021-23 only, then shows how they did afterwards. Usage: report.py <dir> (after bt.py)"""
import sys, pickle, numpy as np
sys.argv = sys.argv[:2]
from bt import *
R = pickle.load(open(f"{S}/results.pkl", 'rb'))
EX = ['trend change', 'trail', 'fib 1.272', 'half + trail']

def name(c):
    return f"swing {c[0]} trend {c[1]} entry {c[2]:5} fib {c[3]} {'stop .786' if c[4] else 'stop low '} {EX[c[5]]}"

def rows(c, cost, sides, slots=6, risk=0.0075):
    tr = np.concatenate([R[c][s] for s in sides])
    p = portfolio(tr, cost, slots, risk)
    return [stats(p, a, b) for _, a, b in PERIODS]

def line(label, st):
    return f"{label:66}" + " | ".join(f"{t:4.1f}/d ${d:+5.0f}/d dd${dd:5.0f} win{w:3.0f}% {h:4.0f}h" for t, d, dd, w, h in st)

for cost in (0.002, 0.005, 0.001):
    for sides, label in (((1,), 'SPOT, buy only'), ((1, -1), 'buys and shorts (needs perps)')):
        all_ = {c: rows(c, cost, sides) for c in R}
        print(f"\n######## {label}, round-trip cost {cost:.1%}   columns: {' | '.join(n for n, *_ in PERIODS)}")
        for j, (n, *_) in enumerate(PERIODS):
            print(f"  settings that made money in {n}: {sum(v[j][1] > 0 for v in all_.values())} of {len(all_)}")
        print(f"  made money in all three: {sum(all(x[1] > 0 for x in v) for v in all_.values())}")
        print("  best 6 by 2021-23 (profit / drawdown):")
        for c in sorted(all_, key=lambda c: -all_[c][0][1] * 1000 / (all_[c][0][2] + 500))[:6]:
            print('   ' + line(name(c), all_[c]))
        busy = [c for c in all_ if all_[c][0][0] >= 3]
        print(f"  best 4 by 2021-23 among the {len(busy)} with 3+ trades a day:")
        for c in sorted(busy, key=lambda c: -all_[c][0][1])[:4]:
            print('   ' + line(name(c), all_[c]))
        if cost == 0.002:
            print("  average $/day over all settings, by choice (2021-23 | 2024-25 | 2026):")
            for i, what in enumerate(('swing', 'trend', 'entry', 'fib', 'deep stop', 'exit')):
                for v in sorted({c[i] for c in R}, key=str):
                    m = np.mean([[x[1] for x in all_[c]] for c in all_ if c[i] == v], 0)
                    t = np.mean([all_[c][0][0] for c in all_ if c[i] == v])
                    print(f"    {what:9} {EX[v] if i == 5 else v!s:13} {m[0]:+6.1f} {m[1]:+6.1f} {m[2]:+6.1f}   {t:.1f} trades/day")
