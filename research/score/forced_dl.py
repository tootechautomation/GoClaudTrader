import urllib.request, urllib.error, io, zipfile, datetime as dt, concurrent.futures as cf, numpy as np, os
B="https://data.binance.vision/data/futures/um"
def rows(u):
    for k in range(5):
        try:
            z=zipfile.ZipFile(io.BytesIO(urllib.request.urlopen(u,timeout=60).read())); break
        except urllib.error.HTTPError as e:
            if e.code==404: return []
        except Exception: pass
    else: raise SystemExit("failed "+u)
    return io.TextIOWrapper(z.open(z.namelist()[0])).read().splitlines()
def kl(u):
    out=[]
    for l in rows(u):
        r=l.split(',')
        if r[0].isdigit():
            t=int(r[0]); t//=1000000 if t>10**14 else 1000
            out.append((t,float(r[1]),float(r[2]),float(r[3]),float(r[4]),float(r[5]),float(r[9])))
    return out
def oi(u):
    out=[]
    for l in rows(u):
        r=l.split(',')
        if r[0].startswith('20') and r[2].strip('"'):
            t=dt.datetime.fromisoformat(r[0].strip('"')).replace(tzinfo=dt.timezone.utc).timestamp()
            out.append((t,float(r[2].strip('"'))))
    return out
days=[str(dt.date(2021,1,1)+dt.timedelta(i)) for i in range((dt.date(2026,12,26)-dt.date(2021,1,1)).days)]
for c in "BTC ETH SOL DOGE BNB ZEC".split():
    s=c+"USDT"
    if os.path.exists(f"forced/{c}.npz"): continue
    ku=[f"{B}/monthly/klines/{s}/5m/{s}-5m-{y}-{m:02d}.zip" for y in range(2021,2027) for m in range(1,13) if (y,m)<(2026,12)]
    ku+=[f"{B}/daily/klines/{s}/5m/{s}-5m-2026-12-{d:02d}.zip" for d in range(1,26)]
    with cf.ThreadPoolExecutor(16) as ex:
        k=np.array([x for p in ex.map(kl,ku) for x in p])
        m=np.array([x for p in ex.map(oi,[f"{B}/daily/metrics/{s}/{s}-metrics-{d}.zip" for d in days]) for x in p])
    m=m[np.argsort(m[:,0])]
    np.savez(f"forced/{c}.npz",k=k,m=m); print(c,len(k),len(m),flush=True)
