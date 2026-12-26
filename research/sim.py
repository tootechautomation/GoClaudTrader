import sys,numpy as np,datetime as dt
S=sys.argv[1]; COINS="ETH BTC SOL DOGE BNB ZEC".split()
def ts(y,m=1): return int(dt.datetime(y,m,1,tzinfo=dt.timezone.utc).timestamp())
raw={s:np.load(f"{S}/m1/{s}.npy")[:,:5] for s in COINS}
T=raw['BTC'][:,0]
for s in COINS:
    a=raw[s]
    if len(a)!=len(T) or not np.array_equal(a[:,0],T):
        a=a[np.clip(np.searchsorted(a[:,0],T,'right')-1,0,len(a)-1)]; raw[s]=a
N=len(T); idx=np.arange(1440*7,N-1442,5); M=len(idx)
P={h:np.load(f"{S}/out/pred_{h}.npy") for h in (60,240)}
Q={(h,q):np.load(f"{S}/out/cut_{h}_{q}.npy") for h in (60,240) for q in (99,99.9)}
with np.errstate(invalid='ignore'):
    SIG={
     '60m top 0.1%': (P[60]>Q[60,99.9],60,P[60]/Q[60,99.9]),
     '240m top 1%':  (P[240]>Q[240,99],240,P[240]/Q[240,99]),
     '240m top 0.1%':(P[240]>Q[240,99.9],240,P[240]/Q[240,99.9]),
     'both agree (top 1% each)':((P[60]>Q[60,99])&(P[240]>Q[240,99]),240,P[60]/Q[60,99]),
    }
def sim(name,exit_,entry,slots,fee,delay=1):
    mask,h,score=SIG[name]
    cand=np.flatnonzero(mask); cand=cand[np.argsort(idx[cand%M]*10-score[cand],kind='stable')]
    open_=[]; out=[]
    for j in cand:
        k,i=divmod(j,M); s=COINS[k]; t=idx[i]
        open_=[x for x in open_ if x[0]>t]
        if len(open_)>=slots or any(x[1]==k for x in open_): continue
        a=raw[s]; start=t+delay
        if start+h+2>=N: continue
        if entry=='market': e=a[start,1]; fi=start
        else:   # limit a little under the signal price, good for 15 minutes; must trade through it
            lim=a[t,4]*(1-0.0015); w=a[start:start+15]; hit=np.flatnonzero(w[:,3]<lim*0.9999)
            if not len(hit): continue
            fi=start+hit[0]; e=min(lim,a[fi,1])
        if exit_=='time':
            end=min(fi+h,N-1); x=a[end,1]
        else:   # hold longer when it works: after +1% trail 1% behind the best, else leave at the time limit
            end=None; best=e; stop=0
            path=a[fi+1:min(fi+4320,N)]
            for n,(tt,o,hi,lo,c) in enumerate(path):
                if stop and lo<=stop: end=fi+1+n; x=min(stop,o); break
                best=max(best,hi)
                if best>=e*1.01: stop=max(e,best*0.99)
                if n>=h and not stop: end=fi+1+n; x=c; break
            if end is None: end=fi+len(path); x=a[end,4]
        open_.append((end,k)); out.append((int(T[t]),x/e-1-fee,k,x/e-1))
    return out
def show(res,slots,label):
    row=[]
    for y in (2024,2025,2026):
        r=[x for x in res if ts(y)<=x[0]<ts(y+1)]
        days=(min(ts(y+1),int(T[-1]))-ts(y))/86400
        g=np.array([x[1] for x in r])*10000/slots
        if not len(r): row.append("no trades"); continue
        cum=np.cumsum(g); dd=(np.maximum.accumulate(np.maximum(cum,0))-cum).max()
        row.append(f"{len(r)/days:4.1f}/d win{100*(g>0).mean():3.0f}% ${g.sum()/days:+6.1f}/d dd${dd:5.0f}")
    print(f"  {label:44}"+" | ".join(row))
for fee,nm in ((0.005,'$50'),(0.002,'$20'),(0.001,'$10')):
    print(f"\n##### $10k account, round-trip cost {nm} per $10k trade  (2024 | 2025 | 2026)")
    for name in SIG:
        for exit_ in ('time','trail'):
            for entry in ('market','limit'):
                show(sim(name,exit_,entry,3,fee),3,f"{name}, {exit_}, {entry}")
print("\nStress: enter 5 minutes late, $20 cost")
for name in SIG: show(sim(name,'time','market',3,0.002,delay=5),3,name)
print("\nBy coin, 60m top 0.1%, market, time exit, before fees: average $ per $10k trade")
r=sim('60m top 0.1%','time','market',6,0)
for k,s in enumerate(COINS):
    g=[x[3]*1e4 for x in r if x[2]==k]; print(f"  {s} {len(g):4} trades {np.mean(g) if g else 0:+6.1f}",end=';')
m={}
for x in r: m.setdefault(dt.datetime.fromtimestamp(x[0],dt.timezone.utc).strftime('%y%m'),[]).append(x[3])
tot={k:sum(v) for k,v in m.items()}; top=sorted(tot.values(),reverse=True)
print(f"\nmonths positive before fees {sum(v>0 for v in tot.values())}/{len(tot)}; share of all profit from the best 3 months {sum(top[:3])/sum(top):.0%}")
