"""Each day hold the k best-ranked liquid coins, spot only, fixed $25,000. Settings are ranked on 2019-2023 only.
Usage: bt.py <dir> (after dl.py)"""
import sys, itertools, datetime as dt, numpy as np
S = sys.argv[1]
CAPITAL = 25000.0

def day(y, m=1, d=1):
    return (dt.date(y, m, d) - dt.date(1970, 1, 1)).days

Z = np.load(f"{S}/daily.npz")
names = sorted(Z.files)
first = day(2018); last = max(int(Z[s][-1, 0]) for s in names)
D, N = last - first + 1, len(names)
O, H, C, V = (np.full((D, N), np.nan) for _ in range(4))
for j, s in enumerate(names):
    a = Z[s]; a = a[a[:, 0] >= first]; i = a[:, 0].astype(int) - first
    O[i, j], H[i, j], C[i, j], V[i, j] = a[:, 1], a[:, 2], a[:, 4], a[:, 5]

def window(x, n, f):
    out = np.full_like(x, np.nan)
    v = np.lib.stride_tricks.sliding_window_view(x, n, 0)
    out[n - 1:] = f(v, axis=-1)
    return out

vol30 = window(V, 30, np.mean)  # nan until 30 unbroken days
rank = np.argsort(np.argsort(-np.nan_to_num(vol30, nan=-1), 1), 1)
def change(n):
    out = np.full_like(C, np.nan); out[n:] = C[n:] / C[:-n] - 1
    return out

SIGNALS = {f'momentum {n}d': change(n) for n in (1, 3, 7, 14, 30, 90)}
SIGNALS.update({f'dip {n}d': -change(n) for n in (1, 3, 7)})
SIGNALS['volume surge'] = np.where(change(1) > 0, V / vol30, np.nan)
SIGNALS['near 90d high'] = C / window(H, 90, np.max)
own20 = C > window(C, 20, np.mean)
btc = C[:, names.index('BTCUSDT')]
MARKET = {'any market': np.ones(D, bool)}
for n in (20, 50, 100):
    MARKET[f'BTC>{n}d'] = btc > window(btc[:, None], n, np.mean)[:, 0]

def run(signal, market, universe, k, keep, side_cost, delay=1):
    """Ranks at a day's close and trades at the next open. Returns daily $ result and number of orders."""
    score = SIGNALS[signal]
    ok = (rank < universe) & (vol30 > 1e6) & np.isfinite(score)
    if not signal.startswith('dip'):
        ok &= own20
    pnl = np.zeros(D); orders = np.zeros(D); held = []
    for t in range(120, D - 1 - delay):
        buy = t + delay  # filled at this day's open, valued at the next
        new = []
        if MARKET[market][t]:
            idx = np.flatnonzero(ok[t])
            best = idx[np.argsort(-score[t, idx], kind='stable')]
            stay = set(best[:k * keep])
            new = [j for j in held if j in stay]
            for j in best:
                if len(new) >= k:
                    break
                if j not in new and np.isfinite(O[buy, j]):
                    new.append(j)
        new = [j for j in new if np.isfinite(O[buy, j])]
        changed = len(set(new) ^ set(held))
        r = 0.0
        for j in new:
            end = O[buy + 1, j]
            if not np.isfinite(end):  # delisted: out at the last close
                end = C[buy, j]
            r += end / O[buy, j] - 1
        pnl[buy] = CAPITAL / k * (r - side_cost * changed); orders[buy] = changed
        held = new
    return pnl, orders

PERIODS = (('2019-23', day(2019), day(2024)), ('2024-25', day(2024), day(2026)), ('2026', day(2026), last))

def stats(pnl, orders):
    out = []
    for _, a, b in PERIODS:
        p = pnl[a - first:b - first]; cum = np.cumsum(p)
        dd = (np.maximum.accumulate(np.maximum(cum, 0)) - cum).max()
        out.append((p.mean(), dd, orders[a - first:b - first].mean()))
    return out

def line(label, st):
    return f"{label:52}" + " | ".join(f"${m:+5.0f}/d dd${dd:6.0f} {n:4.1f} orders/d" for m, dd, n in st)

GRID = list(itertools.product(SIGNALS, MARKET, (30, 60, 150), (3, 5, 10), (1, 3)))

if __name__ == '__main__':
    print(f"{N} pairs, to {dt.date(1970, 1, 1) + dt.timedelta(last)}; columns: {' | '.join(p[0] for p in PERIODS)}")
    res = {c: stats(*run(*c, 0.0015)) for c in GRID}
    label = lambda c: f"{c[0]:13} {c[1]:10} top{c[2]:<3} hold {c[3]:<2} keep {c[4]}"
    for j, p in enumerate(PERIODS):
        v = [r[j][0] for r in res.values()]
        print(f"{p[0]}: {sum(x > 0 for x in v)} of {len(v)} made money, {sum(x >= 150 for x in v)} averaged $150+/day, best ${max(v):.0f}/day")
    print("\nBest 8 by 2019-23 profit for its drawdown (0.15% a side):")
    top = sorted(res, key=lambda c: -res[c][0][0] / (res[c][0][1] + 2000))[:8]
    for c in top:
        print(line(label(c), res[c]))
    print("\nBest 5 by 2019-23 profit alone:")
    for c in sorted(res, key=lambda c: -res[c][0][0])[:5]:
        print(line(label(c), res[c]))
    print("\nThe first pick under harsher conditions:")
    print(line('0.30% a side', stats(*run(*top[0], 0.003))))
    print(line('filled a day late', stats(*run(*top[0], 0.0015, delay=2))))
    b = top[0]
    pnl, orders = run(*b, 0.0015)
    months = {}
    for i in range(day(2019) - first, D):
        d = dt.date(1970, 1, 1) + dt.timedelta(first + i)
        months[(d.year, d.month)] = months.get((d.year, d.month), 0) + pnl[i]
    m = np.array(list(months.values()))
    print(f"months made money {(m > 0).sum()}/{len(m)}, lost {(m < 0).sum()}; worst ${m.min():+.0f}; median ${np.median(m):+.0f}")
    print('$/day by year', {y: round(float(pnl[max(0, day(y) - first):day(y + 1) - first].mean())) for y in range(2019, 2027)})
    active = pnl[day(2019) - first:]
    print(f"days up {(active > 0).mean():.0%}, down {(active < 0).mean():.0%}, flat {(active == 0).mean():.0%}; days of $150+ {(active >= 150).mean():.0%}; worst day ${active.min():+.0f}")
