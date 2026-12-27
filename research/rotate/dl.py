"""Daily candles for every USDT spot pair Binance has had, delisted ones included. Usage: dl.py <dir>"""
import http.client, ssl, threading, urllib.parse, io, zipfile, sys, time, re, datetime as dt, concurrent.futures as cf, numpy as np
S = sys.argv[1]
TLS = ssl.create_default_context()
LIST = "https://s3-ap-northeast-1.amazonaws.com/data.binance.vision"
BASE = "https://data.binance.vision"
SKIP = re.compile(r"(UP|DOWN|BULL|BEAR)USDT$|^(USDC|BUSD|TUSD|USDP|PAX|FDUSD|DAI|SUSD|UST|USTC|EUR|GBP|AUD|AEUR|USD1|USDE|XUSD|EURI|PAXG|WBTC|WBETH|BNSOL)USDT$")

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

def listing(prefix, tag):
    marker, out = "", []
    while True:
        x = get(f"{LIST}?delimiter=/&prefix={prefix}&marker={marker}").decode()
        found = re.findall(tag, x)
        out += found
        m = re.search(r"<NextMarker>(.*?)</NextMarker>", x)
        if not m:
            return out
        marker = m.group(1)

def part(url):
    b = get(url)
    if b is None:
        return []
    z = zipfile.ZipFile(io.BytesIO(b))
    out = []
    for line in io.TextIOWrapper(z.open(z.namelist()[0])):
        r = line.split(',')
        if r[0].isdigit():
            t = int(r[0]); t //= 1000000 if t > 10**14 else 1000
            out.append((t // 86400, float(r[1]), float(r[2]), float(r[3]), float(r[4]), float(r[7])))
    return out

syms = listing("data/spot/monthly/klines/", r"<Prefix>data/spot/monthly/klines/([A-Z0-9]+USDT)/</Prefix>")
syms = [s for s in syms if not SKIP.search(s)]
print(len(syms), "pairs", flush=True)
today = dt.datetime.now(dt.timezone.utc).date()
with cf.ThreadPoolExecutor(32) as ex:
    keys = ex.map(lambda s: listing(f"data/spot/monthly/klines/{s}/1d/", r"<Key>([^<]+\.zip)</Key>"), syms)
    urls = [(s, f"{BASE}/{k}") for s, ks in zip(syms, keys) for k in ks]
    previous = (today.replace(day=1) - dt.timedelta(1)).strftime("%Y-%m")
    live = [s for (s, u) in urls if u.endswith(previous + ".zip")]
    urls += [(s, f"{BASE}/data/spot/daily/klines/{s}/1d/{s}-1d-{today.replace(day=d)}.zip") for s in live for d in range(1, today.day)]
    print(len(urls), "files", flush=True)
    rows = {}
    for (s, _), got in zip(urls, ex.map(lambda a: part(a[1]), urls)):
        rows.setdefault(s, []).extend(got)
rows = {s: np.array(sorted(r)) for s, r in rows.items() if r}
np.savez_compressed(f"{S}/daily.npz", **rows)
print(len(rows), "saved")
