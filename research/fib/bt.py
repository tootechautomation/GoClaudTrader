"""Higher-timeframe trend and swing, fib retracement zone, lower-timeframe entry, held to a stop, target or
trend change. $10,000, spot sizing (never more than the account). Usage: bt.py <dir> (after dl.py)"""
import sys, itertools, pickle, datetime as dt, numpy as np, multiprocessing as mp
from numba import njit
S = sys.argv[1]
COINS = "BTC ETH BNB XRP ADA DOGE DOT LTC LINK BCH XLM UNI SOL AVAX ATOM ZEC".split()
TF = {'1m': 1, '5m': 5, '15m': 15, '1h': 60, '4h': 240, '1d': 1440}
SWING_BARS = 48

def ts(y, m=1):
    return int(dt.datetime(y, m, 1, tzinfo=dt.timezone.utc).timestamp())

def bars(t, o, h, l, c, mins):
    key = t // (mins * 60)
    st = np.flatnonzero(np.diff(key, prepend=key[0] - 1))
    end = np.append(st[1:], len(t)) - 1
    return (key[st] + 1) * mins * 60, np.maximum.reduceat(h, st), np.minimum.reduceat(l, st), c[end]

@njit
def ema(x, n):
    out = np.empty_like(x); a = 2 / (n + 1); e = x[0]
    for i in range(len(x)):
        e += a * (x[i] - e); out[i] = e
    return out

@njit
def swings(h, l, c, n):
    """Highest high of the last n bars, and the lowest low in the n bars up to it."""
    m = len(h); hi = np.full(m, np.nan); lo = np.full(m, np.nan); hid = np.full(m, -1); atr = np.full(m, np.nan)
    a = h[0] - l[0]
    for j in range(1, m):
        tr = max(h[j] - l[j], abs(h[j] - c[j-1]), abs(l[j] - c[j-1])); a += (tr - a) / 14
        atr[j] = a
        if j < 2 * n:
            continue
        p = j - n + 1
        for k in range(j - n + 1, j + 1):
            if h[k] >= h[p]:
                p = k
        low = l[p]
        for k in range(p - n, p + 1):
            low = min(low, l[k])
        hi[j] = h[p]; lo[j] = low; hid[j] = p
    return hi, lo, hid, atr

def prepare(coin, side):
    a = np.load(f"{S}/m1/{coin}.npy")
    t = a[:, 0].astype(np.int64); o, h, l, c = a[:, 1].copy(), a[:, 2].copy(), a[:, 3].copy(), a[:, 4].copy()
    if side < 0:  # shorts: the same rules on the upside-down price
        o, h, l, c = 1 / o, 1 / l, 1 / h, 1 / c
    d = {'t': t, 'o': o, 'h': h, 'l': l, 'c': c}
    now = t + 60
    def last(close_time):  # index of the last finished higher bar at each minute's close
        return np.maximum(np.searchsorted(close_time, now, 'right') - 1, 0)
    for name in ('1h', '4h'):
        ct, hh, ll, cc = bars(t, o, h, l, c, TF[name])
        hi, lo, hid, atr = swings(hh, ll, cc, SWING_BARS)
        i = last(ct)
        d['S' + name] = (hi[i], lo[i], hid[i], atr[i])
    for name in ('4h', '1d'):
        ct, hh, ll, cc = bars(t, o, h, l, c, TF[name])
        e20, e50 = ema(cc, 20), ema(cc, 50)
        i = last(ct)
        warm = i > 60
        d['T' + name] = (((cc > e50) & (e20 > e50))[i] & warm, (cc > e50)[i])
    for name in ('1m', '5m', '15m'):
        ct, hh, ll, cc = bars(t, o, h, l, c, TF[name])
        top = np.full(len(cc), np.inf)
        top[3:] = np.maximum(np.maximum(hh[2:-1], hh[1:-2]), hh[:-3])
        flag = np.zeros(len(t), np.bool_); closes = np.zeros(len(t), np.bool_)
        i = np.searchsorted(t, ct - 60)
        ok = (i < len(t)) & (t[np.minimum(i, len(t) - 1)] == ct - 60)
        flag[i[ok]] = (cc > top)[ok]; closes[i[ok]] = True
        d['L' + name] = (flag, closes)
    return d

# trigger: 0 resting limit at the fib level, 1 lower-timeframe breakout after the dip, 2 random (control)
@njit
def run(o, h, l, c, hi, lo, hid, atr, up, hold, flag, closes, trigger, r, deep, exitmode, prob, seed):
    np.random.seed(seed)
    n = len(o)
    out = np.empty((60000, 5)); k = 0
    pos = False; used = -1; touched = -1
    entry = stop = target = best = risk = banked = 0.0; left = 1.0; e_i = 0; want_out = False
    for i in range(1, n - 1):
        if pos:
            x = 0.0; done = False
            if want_out:
                x = o[i]; done = True
            elif l[i] <= stop:
                x = min(stop, o[i]); done = True
            elif exitmode == 2 and h[i] > target:
                x = max(target, o[i]); done = True
            else:
                if exitmode == 3 and left == 1.0 and h[i] > target:
                    banked = 0.5 * max(target, o[i]); left = 0.5; stop = max(stop, entry)
                best = max(best, h[i])
                if (exitmode == 1 and best >= target) or (exitmode == 3 and left < 1.0):
                    stop = max(stop, best - 3 * atr[i])
                if not hold[i]:
                    want_out = True
            if done:
                out[k, 0] = e_i; out[k, 1] = i; out[k, 2] = entry; out[k, 3] = banked + left * x; out[k, 4] = risk
                k += 1; pos = False
                if k == len(out):
                    break
            continue
        # no position: is there a swing to buy a dip in?
        j = i - 1
        if not up[j] or hid[j] < 0 or hid[j] == used:
            continue
        size = hi[j] - lo[j]
        if not size >= 3 * atr[j]:
            continue
        level = hi[j] - r * size
        floor = (hi[j] - 0.786 * size if deep else lo[j]) - 0.25 * atr[j]
        price = 0.0
        if trigger == 0:
            if o[i] > level and l[i] < level * 0.9998:
                price = level
        elif trigger == 1:
            if l[i] <= level:
                touched = hid[j]
            if touched == hid[j] and closes[i]:
                if c[i] <= floor:
                    used = hid[j]
                elif flag[i] and c[i] < hi[j] - 0.236 * size:
                    price = o[i + 1]
        elif closes[i] and c[i] < hi[j] and c[i] > floor and np.random.random() < prob:
            price = o[i + 1]
        if price <= 0 or price <= floor:
            continue
        if (price - floor) / price < 0.006:  # a stop this close is mostly fees
            continue
        pos = True; used = hid[j]; entry = price; stop = floor; e_i = i if trigger == 0 else i + 1
        risk = (price - floor) / price; best = price; banked = 0.0; left = 1.0; want_out = False
        target = hi[j] if exitmode in (1, 3) else hi[j] + 0.272 * size
        if target <= price * 1.003:
            target = price * 1.003
        if trigger == 0 and l[i] <= floor and k < len(out):  # filled and stopped within the same minute
            out[k, 0] = i; out[k, 1] = i; out[k, 2] = price; out[k, 3] = floor; out[k, 4] = risk
            k += 1; pos = False
    return out[:k]

DATA = {}

def trades(cfg, side):
    sw, tr, ltf, r, deep, ex, prob = cfg
    trig = 0 if ltf == 'limit' else 2 if ltf.startswith('rnd') else 1
    name = {'limit': '1m', 'rnd': '5m'}.get(ltf, ltf)
    res = []
    for k, coin in enumerate(COINS):
        d = DATA[side][coin]
        a = run(d['o'], d['h'], d['l'], d['c'], *d['S' + sw], *d['T' + tr], *d['L' + name], trig, r, deep, ex, prob, 7 + k)
        if len(a):
            t = d['t']; e, x = a[:, 2], a[:, 3]
            gross = x / e - 1 if side > 0 else 1 - e / x
            res.append(np.stack([t[a[:, 0].astype(int)], t[a[:, 1].astype(int)], gross, a[:, 4],
                                 np.full(len(a), k), np.full(len(a), side), e if side > 0 else 1 / e], 1))
    return np.concatenate(res) if res else np.empty((0, 7))

def portfolio(tr, cost, slots=6, risk=0.0075, equity=10000.0):
    """Takes trades in order while a slot is free. Returns rows of (entry, exit, $ result, $ size, coin, side, price)."""
    tr = tr[np.argsort(tr[:, 0], kind='stable')]
    open_ = []; out = []
    for row in tr:
        open_ = [p for p in open_ if p[0] > row[0]]
        if len(open_) >= slots or any(p[1] == row[4] for p in open_):
            continue
        size = min(equity * risk / row[3], equity / slots)
        open_.append((row[1], row[4]))
        out.append((row[0], row[1], size * (row[2] - cost), size, row[4], row[5], row[6]))
    return np.array(out).reshape(-1, 7)

PERIODS = (('2021-23', ts(2021), ts(2024)), ('2024-25', ts(2024), ts(2026)), ('2026', ts(2026), ts(2026, 12) + 25 * 86400))

def stats(p, a, b):
    s = p[(p[:, 0] >= a) & (p[:, 0] < b)]
    days = (b - a) / 86400
    if not len(s):
        return (0, 0, 0, 0, 0)
    g = s[np.argsort(s[:, 1]), 2]
    cum = np.cumsum(g); dd = (np.maximum.accumulate(np.maximum(cum, 0)) - cum).max()
    return (len(s) / days, g.sum() / days, dd, 100 * (g > 0).mean(), np.median(s[:, 1] - s[:, 0]) / 3600)

def work(cfg):
    out = {}
    for side in DATA:
        out[side] = trades(cfg, side)
    return cfg, out

def load(sides=(1, -1)):
    for side in sides:
        DATA[side] = {c: prepare(c, side) for c in COINS}

GRID = list(itertools.product(('1h', '4h'), ('4h', '1d'), ('limit', '1m', '5m', '15m'), (0.382, 0.5, 0.618), (False, True), (0, 1, 2, 3), (0.0,)))

if __name__ == '__main__':
    load()
    print('data ready', flush=True)
    work(GRID[0])  # compile once before forking
    with mp.get_context('fork').Pool(8) as pool:
        results = dict(pool.map(work, GRID, chunksize=2))
    pickle.dump(results, open(f"{S}/results.pkl", 'wb'))
    print('done', len(results))
