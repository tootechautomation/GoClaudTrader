"""Download Binance spot 1m candles, 2021 to now, into <dir>/m1/. Usage: dl.py <dir>"""
import urllib.request, urllib.error, io, zipfile, sys, time, datetime as dt, concurrent.futures as cf, numpy as np
S = sys.argv[1]
# Large coins at the start of 2021 (plus ZEC, already traded), so the list isn't picked for how they did later.
COINS = "BTC ETH BNB XRP ADA DOGE DOT LTC LINK BCH XLM UNI SOL AVAX ATOM ZEC".split()
BASE = "https://data.binance.vision/data/spot"

def get(u):
    for k in range(5):
        try:
            return urllib.request.urlopen(u, timeout=60).read()
        except urllib.error.HTTPError as e:
            if e.code == 404:
                return None
        except Exception:
            pass
        time.sleep(3)
    raise SystemExit("failed " + u)

def part(u):
    b = get(u)
    if b is None:
        return []
    z = zipfile.ZipFile(io.BytesIO(b))
    out = []
    for line in io.TextIOWrapper(z.open(z.namelist()[0])):
        r = line.split(',')
        if r[0].isdigit():
            t = int(r[0])
            t //= 1000000 if t > 10**14 else 1000
            out.append((t, float(r[1]), float(r[2]), float(r[3]), float(r[4])))
    return out

today = dt.datetime.now(dt.timezone.utc).date()
for s in COINS:
    urls = [f"{BASE}/monthly/klines/{s}USDT/1m/{s}USDT-1m-{y}-{m:02d}.zip"
            for y in range(2021, today.year + 1) for m in range(1, 13) if (y, m) < (today.year, today.month)]
    urls += [f"{BASE}/daily/klines/{s}USDT/1m/{s}USDT-1m-{today.replace(day=d)}.zip" for d in range(1, today.day)]
    with cf.ThreadPoolExecutor(8) as ex:
        a = np.array([x for c in ex.map(part, urls) for x in c])
    np.save(f"{S}/m1/{s}.npy", a)
    print(s, len(a), dt.datetime.fromtimestamp(a[0, 0], dt.timezone.utc).date(), dt.datetime.fromtimestamp(a[-1, 0], dt.timezone.utc).date(), flush=True)
