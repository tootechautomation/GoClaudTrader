"""Price runs through a likely pool of stops. Can what is known at that hour's close say whether it reverses (a sweep)
or carries on? Trained on 2021-23 only, tested on 2024-25 and 2026. Usage: study.py <dir> (after dl.py)"""
import sys, datetime as dt, numpy as np, lightgbm as lgb
S = sys.argv[1]
COINS = "BTC ETH BNB XRP ADA DOGE DOT LTC LINK BCH XLM UNI SOL AVAX ATOM ZEC".split()
PIVOT, HORIZON, TARGET, COST = 5, 48, 2.0, 0.002

def ts(y, m=1, d=1):
    return int(dt.datetime(y, m, d, tzinfo=dt.timezone.utc).timestamp())

NAMES = ['low side', 'kind of level', 'times touched', 'level age h', 'closed back inside', 'pierce ATR', 'close past level ATR',
         'wick share', 'volume x normal', 'taker buying', 'taker buying 6h', 'open interest 1h %', 'open interest 6h %',
         'open interest 24h %', 'price 24h ATR', 'from 50d avg %', 'BTC 1h %', 'BTC 24h %', 'ATR %', 'UTC hour']

def events(coin, btc):
    z = np.load(f"{S}/liq_{coin}.npz")
    t = z['k'][:, 0].astype(np.int64); o, h, l, c, v, buy = z['k'][:, 1:].T
    n = len(t)
    tr = np.maximum(h - l, np.maximum(abs(h - np.roll(c, 1)), abs(l - np.roll(c, 1)))); tr[0] = h[0] - l[0]
    atr = tr.copy()
    for i in range(1, n):
        atr[i] = atr[i-1] + (tr[i] - atr[i-1]) / 24
    vn = np.convolve(v, np.ones(168) / 168)[:n]
    buy6 = np.convolve(buy, np.ones(6))[:n] / (np.convolve(v, np.ones(6))[:n] + 1e-9)
    oi = np.full(n, np.nan)
    if len(z['oi']):
        ot, ov = z['oi'][:, 0], z['oi'][:, 1]
        k = np.searchsorted(ot, t + 3600, 'right') - 1
        good = (k >= 0) & (t + 3600 - ot[np.maximum(k, 0)] < 3600) & (ov[np.maximum(k, 0)] > 0)
        oi[good] = ov[k[good]]
    # 4h swing points, known only once PIVOT later candles have closed
    key = t // 14400; st = np.flatnonzero(np.diff(key, prepend=key[0] - 1))
    H, L = np.maximum.reduceat(h, st), np.minimum.reduceat(l, st); done = (key[st] + 1) * 14400
    day = t // 86400; dst = np.flatnonzero(np.diff(day, prepend=day[0] - 1))
    DH, DL, DC = np.maximum.reduceat(h, dst), np.minimum.reduceat(l, dst), c[np.append(dst[1:], n) - 1]
    dayno = np.searchsorted(dst, np.arange(n), 'right') - 1
    levels = {1: [], -1: []}  # side -> [price, born hour, touches, kind]
    out = []; p = PIVOT; last_day = -1
    for i in range(200, n - 1):
        now = t[i] + 3600
        d = dayno[i]
        if d != last_day and d > 0:  # yesterday's high and low
            last_day = d
            for side, price in ((1, DL[d-1]), (-1, DH[d-1])):
                levels[side] = [x for x in levels[side] if x[3] != 0] + [[price, i, 1, 0]]
        j = np.searchsorted(done, t[i], 'right') - 1 - p  # newest 4h candle that can be judged as a swing
        if j >= p and done[j + p] > t[i] - 3600:
            for side, arr in ((1, L), (-1, H)):
                w = arr[j-p:j+p+1]
                if arr[j] == (w.min() if side == 1 else w.max()):
                    same = [x for x in levels[side] if x[3] and abs(x[0] - arr[j]) < 0.5 * atr[i]]
                    if same:  # equal lows or highs: more stops resting there
                        same[0][2] += 1; same[0][3] = 2
                        same[0][0] = min(same[0][0], arr[j]) if side == 1 else max(same[0][0], arr[j])
                    else:
                        levels[side].append([arr[j], i, 1, 1])
        for side in (1, -1):
            keep = []; hit = []
            for x in levels[side]:
                through = l[i] < x[0] if side == 1 else h[i] > x[0]
                if through:
                    before = c[i-1] > x[0] if side == 1 else c[i-1] < x[0]
                    if before:
                        hit.append(x)
                elif i - x[1] < 24 * 60:
                    keep.append(x)
            levels[side] = keep
            if not hit:
                continue
            x = max(hit, key=lambda q: (q[2], q[3]))
            price, a = x[0], atr[i]
            entry = c[i]
            end = min(i + HORIZON, n - 1)
            up = np.flatnonzero(h[i+1:end+1] >= entry + TARGET * a); dn = np.flatnonzero(l[i+1:end+1] <= entry - TARGET * a)
            u = up[0] if len(up) else 10**9; w = dn[0] if len(dn) else 10**9
            exit_ = entry + TARGET * a if u < w else entry - TARGET * a if w < 10**9 else c[end]
            rose = exit_ > entry
            b = np.searchsorted(btc[0], t[i])
            rng = h[i] - l[i] + 1e-12
            wick = (min(o[i], c[i]) - l[i]) / rng if side == 1 else (h[i] - max(o[i], c[i])) / rng
            feat = [side == 1, x[3], x[2], i - x[1], (c[i] - price) * side > 0, ((price - l[i]) if side == 1 else (h[i] - price)) / a,
                    (c[i] - price) * side / a, wick, v[i] / (vn[i] + 1e-9), buy[i] / (v[i] + 1e-9), buy6[i],
                    100 * (oi[i] / oi[i-1] - 1), 100 * (oi[i] / oi[i-6] - 1), 100 * (oi[i] / oi[i-24] - 1), (c[i] - c[i-24]) / a,
                    100 * (c[i] / DC[max(d-50, 0):d].mean() - 1) if d > 50 else np.nan,
                    100 * (btc[1][b] / btc[1][b-1] - 1), 100 * (btc[1][b] / btc[1][b-24] - 1), 100 * a / c[i], (t[i] // 3600) % 24]
            out.append((now, COINS.index(coin), side, rose, exit_ / entry - 1, t[end], feat))
    return out

z = np.load(f"{S}/liq_BTC.npz")
btc = (z['k'][:, 0].astype(np.int64), z['k'][:, 4])
E = [e for coin in COINS for e in events(coin, btc)]
when = np.array([e[0] for e in E]); side = np.array([e[2] for e in E]); rose = np.array([e[3] for e in E])
ret = np.array([e[4] for e in E]); X = np.array([e[6] for e in E], float)
reversed_ = np.where(side == 1, rose, ~rose)  # sweep: price came back the other way
periods = (('2021-23', ts(2021), ts(2024)), ('2024-25', ts(2024), ts(2026)), ('2026', ts(2026), ts(2027)))
print(f"{len(E)} level breaks on 16 coins; open interest known for {np.isfinite(X[:, 11]).mean():.0%}")

def share(m):
    out = []
    for _, a, b in periods:
        s = m & (when >= a) & (when < b)
        out.append(f"{100 * reversed_[s].mean():4.0f}% of {s.sum():5}" if s.sum() > 30 else "     too few")
    return " | ".join(out)

print(f"\nHow often price reversed (a sweep) rather than carried on. A coin flip is 50%.   {' | '.join(p[0] for p in periods)}")
f = {n: X[:, i] for i, n in enumerate(NAMES)}
for label, cond in (('every break', np.ones(len(E), bool)), ('closed back inside the level', f['closed back inside'] == 1),
                    ('closed beyond it', f['closed back inside'] == 0), ('long wick (over half the candle)', f['wick share'] > 0.5),
                    ('volume over 3x normal', f['volume x normal'] > 3), ('open interest fell 2%+ in the hour', f['open interest 1h %'] < -2),
                    ('open interest rose 2%+ in the hour', f['open interest 1h %'] > 2), ('equal lows or highs', f['kind of level'] == 2),
                    ('textbook sweep: back inside, volume, OI down', (f['closed back inside'] == 1) & (f['volume x normal'] > 2) & (f['open interest 1h %'] < -1))):
    for s, name in ((1, 'lows'), (-1, 'highs')):
        print(f"  {label:46} {name:5} {share(cond & (side == s))}")

train = when < ts(2024) - HORIZON * 3600
pred = np.zeros(len(E)); seeds = 5
for seed in range(seeds):
    m = lgb.train(dict(objective='binary', learning_rate=.01, num_leaves=15, min_data_in_leaf=300, feature_fraction=.7, bagging_fraction=.7,
                       bagging_freq=1, lambda_l2=10, seed=seed, verbose=-1), lgb.Dataset(X[train], rose[train]), 300)
    pred += m.predict(X) / seeds

def auc(p, y):
    r = np.argsort(np.argsort(p)) + 1
    return (r[y].sum() - y.sum() * (y.sum() + 1) / 2) / (y.sum() * (~y).sum())

print("\nModel using every clue (0.50 = no skill, 1.00 = perfect):",
      ", ".join(f"{n} {auc(pred[(when >= a) & (when < b)], rose[(when >= a) & (when < b)]):.3f}" for n, a, b in periods[1:]))
print("Most used:", ", ".join(n for _, n in sorted(zip(m.feature_importance('gain'), NAMES), reverse=True)[:6]))
print("\nBuying (spot) the breaks the model rates highest, cutoff set on 2021-23; out at +/-2 ATR or 48h; 0.2% cost")
for q in (0.8, 0.9, 0.97):
    cut = np.quantile(pred[train], q); row = []
    for name, a, b in periods[1:]:
        s = (pred >= cut) & (when >= a) & (when < b)
        net = ret[s] - COST
        row.append(f"{name}: {s.sum():5} trades, up first {100 * rose[s].mean():3.0f}%, average {100 * net.mean():+.2f}%" if s.sum() else f"{name}: none")
    print(f"  top {100 * (1 - q):.0f}%: " + " | ".join(row))
