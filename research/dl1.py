import urllib.request,io,zipfile,sys,time,concurrent.futures as cf,numpy as np
S=sys.argv[1]
def get(u):
    for k in range(4):
        try: return urllib.request.urlopen(u,timeout=60).read()
        except urllib.error.HTTPError as e:
            if e.code==404: return None
            time.sleep(3)
        except Exception: time.sleep(3)
    raise SystemExit("fail "+u)
def month(a):
    s,u=a; b=get(u)
    if b is None: return []
    z=zipfile.ZipFile(io.BytesIO(b)); out=[]
    for line in io.TextIOWrapper(z.open(z.namelist()[0])):
        r=line.split(',')
        if not r[0].isdigit(): continue
        t=int(r[0]); t//=1000000 if t>10**14 else 1000
        out.append((t,float(r[1]),float(r[2]),float(r[3]),float(r[4]),float(r[5]),float(r[8]),float(r[9])))
    return out
base="https://data.binance.vision/data/spot"
for s in "ETH BTC SOL DOGE BNB ZEC".split():
    urls=[(s,f"{base}/monthly/klines/{s}USDT/1m/{s}USDT-1m-{y}-{m:02d}.zip") for y in range(2023,2027) for m in range(1,13) if (y,m)<(2026,12)]
    urls+=[(s,f"{base}/daily/klines/{s}USDT/1m/{s}USDT-1m-2026-12-{d:02d}.zip") for d in range(1,27)]
    with cf.ThreadPoolExecutor(8) as ex: rows=[x for c in ex.map(month,urls) for x in c]
    a=np.array(rows); np.save(f"{S}/m1/{s}.npy",a); print(s,len(a),flush=True)
