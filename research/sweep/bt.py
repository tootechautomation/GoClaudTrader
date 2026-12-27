"""The app's 4h breakout with trailing stop, buy only, replayed on 1m prices, with ways of handling stop-outs.
Usage: bt.py <dir holding m1/ from research/fib/dl.py>"""
import sys, datetime as dt, numpy as np
from numba import njit
S = sys.argv[1]
COINS = "BTC ETH BNB XRP ADA DOGE DOT LTC LINK BCH XLM UNI SOL AVAX ATOM ZEC".split()
FEATS = ['vol x20', 'breakout ATRs', 'ATR %', 'above 50d %', 'BTC above 50d', 'BTC 7d %', 'coin 7d - BTC 7d', 'trendiness', 'UTC hour', 'coins breaking']

def ts(y, m=1, d=1):
    return int(dt.datetime(y, m, d, tzinfo=dt.timezone.utc).timestamp())

PERIODS = (('2021-23', ts(2021), ts(2024)), ('2024-25', ts(2024), ts(2026)), ('2026', ts(2026), ts(2026, 12, 26)))

def bars(t, o, h, l, c, v, mins):
    key = t // (mins * 60)
    st = np.flatnonzero(np.diff(key, prepend=key[0] - 1)); end = np.append(st[1:], len(t)) - 1
    return (key[st] + 1) * mins * 60, np.maximum.reduceat(h, st), np.minimum.reduceat(l, st), c[end], np.add.reduceat(v, st)

def prepare(coin):
    a = np.load(f"{S}/m1/{coin}.npy")
    t = a[:, 0].astype(np.int64); o, h, l, c = (a[:, i].copy() for i in range(1, 5))
    d = {'t': t, 'o': o, 'h': h, 'l': l, 'c': c}
    ct, hh, ll, cc, _ = bars(t, o, h, l, c, c, 240)
    dct, _, _, dc, _ = bars(t, o, h, l, c, c, 1440)
    n = len(cc)
    tr = np.maximum(hh - ll, np.maximum(abs(hh - np.roll(cc, 1)), abs(ll - np.roll(cc, 1)))); tr[0] = hh[0] - ll[0]
    atr = tr.copy()
    for i in range(1, n):
        atr[i] = atr[i-1] + (tr[i] - atr[i-1]) / 14
    top = np.full(n, np.inf)
    top[20:] = np.lib.stride_tricks.sliding_window_view(hh, 20)[:-1].max(1)
    ma = np.full(len(dc), np.inf)
    ma[49:] = np.lib.stride_tricks.sliding_window_view(dc, 50).mean(1)
    k = np.searchsorted(dct, ct, 'right') - 1
    up = (k >= 49) & (cc > ma[np.maximum(k, 0)])
    at = np.searchsorted(t, ct - 60)  # the last minute of each 4h candle
    ok = (at < len(t)) & (t[np.minimum(at, len(t) - 1)] == ct - 60)
    for name, val in (('sig', (cc > top) & up), ('atr', atr), ('c4', cc), ('up', up)):
        x = np.zeros(len(t), val.dtype); x[at[ok]] = val[ok]; d[name] = x
    close4 = np.zeros(len(t), np.bool_); close4[at[ok]] = True; d['end4'] = close4
    for mins in (15, 60):
        d[f'end{mins}'] = (t + 60) % (mins * 60) == 0
    d['bars'] = (ct, hh, ll, cc, atr, top, ma[np.maximum(k, 0)], bars(t, o, h, l, c, a[:, 1] * 0 + 1, 240)[4])
    d['daily'] = (dct, dc, ma)
    return d

# stopmode: 0 stop on touch; 60 or 240 exit only if a candle of that length closes below, with a hard stop `hard` ATRs lower
@njit
def run(o, h, l, c, sig, atr4, c4, up, end4, stopend, reend, stopmode, hard, reclaim, window, maxre, breakeven, panic, tight):
    n = len(o)
    out = np.empty((20000, 8)); k = 0
    state = 0  # 0 flat, 1 limit waiting, 2 holding, 3 stopped and watching for a reclaim
    limit = stop = entry = risk = atr = level = low = 0.0; left = 0; ei = 0; sigat = 0; re = 0; quit_next = False; regime = False
    for i in range(1, n - 1):
        if end4[i - 1]:
            atr = atr4[i - 1]; regime = up[i - 1]
        if state == 2:
            x = 0.0; done = False
            if quit_next:
                x = o[i]; done = True
            elif l[i] <= (stop if stopmode == 0 else stop - hard * atr):
                x = min(stop if stopmode == 0 else stop - hard * atr, o[i]); done = True
            elif stopmode > 0 and stopend[i] and c[i] < stop:
                quit_next = True
            if done:
                out[k, 0] = ei; out[k, 1] = i; out[k, 2] = entry; out[k, 3] = x; out[k, 4] = risk; out[k, 5] = re; out[k, 6] = sigat; out[k, 7] = stop
                k += 1; quit_next = False
                state = 0
                if reclaim > 0 and re < maxre:
                    state = 3; level = stop; low = l[i]; left = window * 240
                continue
            if breakeven > 0 and h[i] >= entry * (1 + breakeven * risk):
                stop = max(stop, entry * 1.002)
            if end4[i]:
                stop = max(stop, c4[i] - 3 * atr4[i])
            if panic[i] and stopend[i]:  # Bitcoin is falling hard: pull the stop close
                stop = max(stop, c[i] - tight * atr)
            continue
        if state == 3:
            low = min(low, l[i]); left -= 1
            if reend[i] and c[i] > level and regime:
                e = o[i + 1]
                s = min(low - 0.25 * atr, e - atr)
                state = 2; entry = e; stop = s; risk = (e - s) / e; ei = i + 1; re += 1
                continue
            if left <= 0:
                state = 0
        if state == 1:
            left -= 1
            if l[i] < limit * 0.9998:
                entry = min(limit, o[i]); stop = limit - 3 * atr4[sigat]; risk = (entry - stop) / entry; ei = i; state = 2; re = 0
                if l[i] <= stop:
                    out[k, 0] = i; out[k, 1] = i; out[k, 2] = entry; out[k, 3] = stop; out[k, 4] = risk; out[k, 5] = 0; out[k, 6] = sigat; out[k, 7] = stop
                    k += 1; state = 0
                continue
            if left <= 0:
                state = 0
        if (state == 0 or state == 3 or state == 1) and end4[i] and sig[i]:
            limit = c4[i] - 0.1 * atr4[i]; state = 1; left = 5 * 240; sigat = i
    return out[:k]

DATA = {}

def load():
    for coin in COINS:
        DATA[coin] = prepare(coin)

def features():
    """What was known when each breakout candle closed, keyed by (coin, close time)."""
    btc = DATA['BTC']; bct, _, _, bcc, _, _, bma, _ = btc['bars']
    breaking = {}
    for coin in COINS:
        ct, hh, ll, cc, atr, top, ma, _ = DATA[coin]['bars']
        for x in ct[(cc > top)]:
            breaking[x] = breaking.get(x, 0) + 1
    F = {}
    for j, coin in enumerate(COINS):
        ct, hh, ll, cc, atr, top, ma, _ = DATA[coin]['bars']
        a = np.load(f"{S}/m1/{coin}.npy", mmap_mode='r')
        t = DATA[coin]['t']
        # volume is not kept in the fib download, so the candle's range stands in for it
        rng = (hh - ll) / atr
        for i in np.flatnonzero(cc > top):
            if i < 100:
                continue
            b = np.searchsorted(bct, ct[i], 'right') - 1
            move = abs(cc[i] - cc[i-20]) / np.abs(np.diff(cc[i-20:i+1])).sum()
            F[(j, int(ct[i]))] = (rng[i], (cc[i] - top[i]) / atr[i], 100 * atr[i] / cc[i], 100 * (cc[i] / ma[i] - 1),
                                  float(bcc[b] > bma[b]), 100 * (bcc[b] / bcc[b-42] - 1), 100 * (cc[i] / cc[i-42] - bcc[b] / bcc[b-42]),
                                  move, (ct[i] // 3600) % 24, breaking[ct[i]])
    return F

def panic_flags(drop):
    """Minutes when Bitcoin is more than `drop` below its price a day earlier."""
    c = DATA['BTC']['c']; f = np.zeros(len(c), np.bool_)
    if drop:
        f[1440:] = c[1440:] / c[:-1440] - 1 < -drop
    return f

def trades(stopmode=0, hard=0.0, reclaim=0, window=6, maxre=1, breakeven=0.0, drop=0.0, tight=1.0):
    """Rows of (entry time, exit time, gross return, risk fraction, re-entry number, coin, signal time, entry price)."""
    res = []
    for j, coin in enumerate(COINS):
        d = DATA[coin]; t = d['t']
        stopend = d['end4'] if stopmode == 240 else d['end60']
        reend = d['end4'] if reclaim == 240 else d['end60'] if reclaim == 60 else d['end15']
        f = panic_flags(drop)
        if len(f) != len(t):
            f = f[np.clip(np.searchsorted(DATA['BTC']['t'], t), 0, len(f) - 1)]
        a = run(d['o'], d['h'], d['l'], d['c'], d['sig'], d['atr'], d['c4'], d['up'], d['end4'], stopend, reend, stopmode, hard, reclaim, window, maxre, breakeven, f, tight)
        res.append(np.stack([t[a[:, 0].astype(int)], t[a[:, 1].astype(int)], a[:, 3] / a[:, 2] - 1, a[:, 4], a[:, 5],
                             np.full(len(a), j), t[a[:, 6].astype(int)] + 60, a[:, 2]], 1))
    r = np.concatenate(res)
    return r[np.argsort(r[:, 0], kind='stable')]

DAYS = np.arange(ts(2021), ts(2026, 12, 26), 86400)

def portfolio(tr, capital=25000.0, slots=6, risk=0.0075, cost=0.002, allow=None, size_by=None, per_day=99, day_loss=0.0):
    """Fixed-capital account. Returns the trades taken (with $ size and result) and the daily equity, open trades included."""
    open_ = []; taken = []; started = {}; closed = []
    for row in tr:
        en = row[0]; d = en // 86400
        open_ = [p for p in open_ if p[0] > en]
        if len(open_) >= slots or any(p[1] == row[5] for p in open_) or started.get(d, 0) >= per_day:
            continue
        if allow is not None and not allow(row):
            continue
        if day_loss and sum(p for x, p in closed if x <= en and x // 86400 == d) < -day_loss * capital:
            continue
        size = min(capital * risk / row[3], capital / slots) * (size_by(row) if size_by else 1.0)
        pnl = size * (row[2] - cost)
        open_.append((row[1], row[5])); started[d] = started.get(d, 0) + 1; closed.append((row[1], pnl))
        taken.append((*row, size, pnl))
    T = np.array(taken)
    eq = np.zeros(len(DAYS)); ends = DAYS + 86400
    for row in T:
        en, ex, coin, price, size, pnl = row[0], row[1], int(row[5]), row[7], row[8], row[9]
        a, b = np.searchsorted(ends, en, 'right'), np.searchsorted(ends, ex, 'right')
        if b > a:
            d = DATA[COINS[coin]]
            eq[a:b] += size * (d['c'][np.searchsorted(d['t'], ends[a:b]) - 1] / price - 1)
        eq[b:] += pnl
    return T, eq

def stats(T, eq):
    out = []
    daily = np.diff(eq, prepend=0.0)
    for _, a, b in PERIODS:
        m = (DAYS >= a) & (DAYS < b)
        curve = np.concatenate([[0], np.cumsum(daily[m])])
        dd = (np.maximum.accumulate(curve) - curve).max()
        s = T[(T[:, 0] >= a) & (T[:, 0] < b)]
        out.append((daily[m].mean(), dd, len(s) / m.sum()))
    return out

def line(label, st):
    return f"{label:46}" + " | ".join(f"${m:+6.1f}/d dd${d:6.0f} {n:3.1f}t" for m, d, n in st)
