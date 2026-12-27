"""Binance spot 1h candles with taker-buy volume, and USDT-futures open interest, 2021 to now. Usage: dl.py <dir>"""
import http.client, ssl, threading, urllib.parse, io, zipfile, sys, time, datetime as dt, concurrent.futures as cf, numpy as np
S = sys.argv[1]
TLS = ssl.create_default_context()
COINS = "BTC ETH BNB XRP ADA DOGE DOT LTC LINK BCH XLM UNI SOL AVAX ATOM ZEC".split()
BASE = "https://data.binance.vision/data"
LOCAL = threading.local()

def get(u):
    """One kept-open connection per thread and host: a new one for each small file costs far more than the file."""
    url = urllib.parse.urlsplit(u)
    for attempt in range(5):
        conns = LOCAL.__dict__.setdefault('conns', {})
        try:
            if url.netloc not in conns:
                conns[url.netloc] = http.client.HTTPSConnection(url.netloc, timeout=60, context=TLS)
            c = conns[url.netloc]
            c.request("GET", url.path + ("?" + url.query if url.query else ""))
            r = c.getresponse()
            body = r.read()
            if r.status == 200:
                return body
            if r.status == 404:
                return None
        except Exception:
            conns.pop(url.netloc, None)
        time.sleep(attempt)
    raise SystemExit("failed " + u)

def rows(u):
    b = get(u)
    if b is None:
        return []
    z = zipfile.ZipFile(io.BytesIO(b))
    return [l.strip().split(',') for l in io.TextIOWrapper(z.open(z.namelist()[0]))]

def candles(u):
    out = []
    for r in rows(u):
        if r[0].isdigit():
            t = int(r[0]); t //= 1000000 if t > 10**14 else 1000
            out.append((t, float(r[1]), float(r[2]), float(r[3]), float(r[4]), float(r[7]), float(r[10])))
    return out

def interest(u):
    out = []
    for r in rows(u)[1:]:
        if r[2]:
            t = dt.datetime.strptime(r[0], "%Y-%m-%d %H:%M:%S").replace(tzinfo=dt.timezone.utc)
            out.append((int(t.timestamp()), float(r[2])))  # open interest in coins
    return out

today = dt.datetime.now(dt.timezone.utc).date()
days = [dt.date(2021, 1, 1) + dt.timedelta(i) for i in range((today - dt.date(2021, 1, 1)).days)]
months = sorted({(d.year, d.month) for d in days if (d.year, d.month) < (today.year, today.month)})
with cf.ThreadPoolExecutor(32) as ex:
    for s in COINS:
        k = [f"{BASE}/spot/monthly/klines/{s}USDT/1h/{s}USDT-1h-{y}-{m:02d}.zip" for y, m in months]
        k += [f"{BASE}/spot/daily/klines/{s}USDT/1h/{s}USDT-1h-{d}.zip" for d in days if (d.year, d.month) == (today.year, today.month)]
        o = [f"{BASE}/futures/um/daily/metrics/{s}USDT/{s}USDT-metrics-{d}.zip" for d in days]
        a = np.array(sorted(x for c in ex.map(candles, k) for x in c))
        oi = np.array(sorted(x for c in ex.map(interest, o) for x in c))
        np.savez_compressed(f"{S}/liq_{s}.npz", k=a, oi=oi)
        print(s, len(a), len(oi), flush=True)
