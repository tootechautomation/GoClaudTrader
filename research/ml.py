import sys,numpy as np,lightgbm as lgb,datetime as dt
S=sys.argv[1]; COINS="ETH BTC SOL DOGE BNB ZEC".split(); STEP=5
def ts(y,m): return int(dt.datetime(y,m,1,tzinfo=dt.timezone.utc).timestamp())
raw={s:np.load(f"{S}/m1/{s}.npy") for s in COINS}
T=raw['BTC'][:,0]
for s in COINS:  # put every coin on Bitcoin's clock
    a=raw[s]
    if len(a)!=len(T) or not np.array_equal(a[:,0],T):
        i=np.clip(np.searchsorted(a[:,0],T,'right')-1,0,len(a)-1); b=a[i].copy(); gap=b[:,0]!=T; b[gap,5:]=0; b[gap,1:4]=b[gap,4:5]; b[:,0]=T; raw[s]=b
N=len(T); idx=np.arange(1440*7,N-1442,STEP)
def cs(x): return np.concatenate([[0],np.cumsum(x)])
def roll(c,i,w): return c[i+1]-c[i+1-w]
def ext(x,w,f):  # running max/min over the last w minutes
    from collections import deque
    out=np.empty_like(x); q=deque()
    for i,v in enumerate(x):
        while q and f(v,x[q[-1]]): q.pop()
        q.append(i)
        if q[0]<=i-w: q.popleft()
        out[i]=x[q[0]]
    return out
def feats(s):
    _,o,h,l,c,v,n,tb=raw[s].T
    lc=np.log(c); r1=np.diff(lc,prepend=lc[0]); vol=np.sqrt(np.maximum(cs(r1*r1)[idx+1]-cs(r1*r1)[idx-1439],0)/1440)+1e-9
    F={}
    for w in (1,5,15,60,240,1440,10080): F[f'ret{w}']=(lc[idx]-lc[idx-w])/(vol*np.sqrt(w))
    V,B,Nn=cs(v),cs(tb),cs(n)
    for w in (1,5,15,60,240): F[f'flow{w}']=(2*roll(B,idx,w)-roll(V,idx,w))/(roll(V,idx,w)+1e-9)
    for w in (5,60):
        F[f'volx{w}']=roll(V,idx,w)/w/(roll(V,idx,10080)/10080+1e-9)
        F[f'size{w}']=(roll(V,idx,w)/(roll(Nn,idx,w)+1))/(roll(V,idx,10080)/(roll(Nn,idx,10080)+1)+1e-12)
    for w in (60,1440):
        hi=ext(h,w,lambda a,b:a>=b)[idx]; lo=ext(l,w,lambda a,b:a<=b)[idx]
        F[f'pos{w}']=(c[idx]-lo)/(hi-lo+1e-12); F[f'range{w}']=np.log(hi/lo)/(vol*np.sqrt(w))
    for w in (5,15,60):  # wicks of the last w minutes taken as one candle
        hi=ext(h,w,lambda a,b:a>=b)[idx]; lo=ext(l,w,lambda a,b:a<=b)[idx]; op=o[idx-w+1]; cl=c[idx]; rg=hi-lo+1e-12
        F[f'lowwick{w}']=(np.minimum(op,cl)-lo)/rg; F[f'upwick{w}']=(hi-np.maximum(op,cl))/rg
    F['vol']=vol; F['vol_change']=np.sqrt(np.maximum(cs(r1*r1)[idx+1]-cs(r1*r1)[idx-59],0)/60)/vol
    F['hour']=(T[idx]//3600)%24; F['dow']=(T[idx]//86400+4)%7
    return F
base={s:feats(s) for s in COINS}
X=[];
for k,s in enumerate(COINS):
    F=dict(base[s])
    for w in (1,5,15,60): F[f'btc_ret{w}']=base['BTC'][f'ret{w}']
    F['btc_flow5']=base['BTC']['flow5']; F['btc_flow60']=base['BTC']['flow60']; F['coin']=np.full(len(idx),k)
    names=list(F); X.append(np.stack([F[n] for n in names],1).astype(np.float32))
X=np.concatenate(X); times=np.tile(T[idx],len(COINS)); np.save(f"{S}/out/ml_X.npy",X)
print('features ready',flush=True)
def forward(h):
    return np.concatenate([raw[s][idx+1+h,1]/raw[s][idx+1,1]-1 for s in COINS]).astype(np.float32)
quarters=[ts(y,m) for y in (2024,2025,2026) for m in (1,4,7,10)]+[ts(2027,1)]
for h in (15,60,240,1440):
    y=forward(h); pred=np.full(len(y),np.nan,np.float32); thr={}
    cuts={q:np.full(len(y),np.nan) for q in (90,99,99.9)}
    for a,b in zip(quarters,quarters[1:]):
        tr=(times<a-h*60-600); te=(times>=a)&(times<b)
        if not te.any(): continue
        sub=np.flatnonzero(tr)[::max(3,h//30)]   # thin overlapping labels
        clip=np.quantile(np.abs(y[sub]),.99)
        m=lgb.train(dict(objective='huber',alpha=clip/5,learning_rate=.03,num_leaves=31,min_data_in_leaf=2000,feature_fraction=.7,bagging_fraction=.7,bagging_freq=1,lambda_l2=10,verbose=-1,seed=1,num_threads=8),
                    lgb.Dataset(X[sub],np.clip(y[sub],-clip,clip)),num_boost_round=200)
        pred[te]=m.predict(X[te]); ptr=m.predict(X[sub])
        for q in cuts: cuts[q][te]=np.percentile(ptr,q)
        if b==quarters[-1] or a==quarters[-2]: imp=sorted(zip(m.feature_importance('gain'),names),reverse=True)[:6]
    np.save(f"{S}/out/pred_{h}.npy",pred); [np.save(f"{S}/out/cut_{h}_{q}.npy",cuts[q]) for q in cuts]
    ok=~np.isnan(pred)
    print(f"\n=== hold {h} minutes: correlation of prediction with what happened {np.corrcoef(pred[ok],y[ok])[0,1]:+.3f}; main inputs: {', '.join(n for _,n in imp)}")
    for q in cuts:
        row=[]
        for yr in (2024,2025,2026):
            sel=ok&(times>=ts(yr,1))&(times<ts(yr+1,1))&(pred>cuts[q])
            # one position per coin at a time
            take=[]; last={}
            for i in np.flatnonzero(sel):
                k=i//len(idx)
                if times[i]>=last.get(k,0): take.append(i); last[k]=times[i]+h*60
            g=y[take]; days=(min(ts(yr+1,1),int(T[-1]))-ts(yr,1))/86400
            row.append(f"{yr}: {len(take)/days:5.1f}/day win {100*(g>0).mean() if len(g) else 0:3.0f}% gross ${1e4*g.mean() if len(g) else 0:+6.1f}")
        print(f"  buy the strongest {100-q:g}% of signals | "+" | ".join(row))
