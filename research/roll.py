import sys,numpy as np,lightgbm as lgb,datetime as dt
S=sys.argv[1]; src=open(S+'/bin/sim.py').read().split("P={h:")[0]; exec(src)
def ts(y,m=1): return int(dt.datetime(y,m,1,tzinfo=dt.timezone.utc).timestamp())
X=np.load(S+'/out/ml_X.npy',mmap_mode='r'); times=np.tile(T[idx],6); h=60
y=np.concatenate([raw[s][idx+1+h,1]/raw[s][idx+1,1]-1 for s in COINS]).astype(np.float32)
months=[ts(a,b) for a in (2024,2025,2026) for b in range(1,13)]+[ts(2027)]
pred=np.full(len(y),np.nan,np.float32); cut=np.full(len(y),np.nan)
for a,b in zip(months,months[1:]):
    sub=np.flatnonzero((times>=a-365*86400)&(times<a-h*60-600))[::3]; te=(times>=a)&(times<b)
    if not te.any(): continue
    Xs=np.asarray(X[sub]); clip=np.quantile(np.abs(y[sub]),.99)
    m=lgb.train(dict(objective='huber',alpha=clip/5,learning_rate=.03,num_leaves=31,min_data_in_leaf=2000,feature_fraction=.7,bagging_fraction=.7,bagging_freq=1,lambda_l2=10,verbose=-1,seed=1,num_threads=8),
                lgb.Dataset(Xs,np.clip(y[sub],-clip,clip)),num_boost_round=200)
    pred[te]=m.predict(np.asarray(X[te])); cut[te]=np.percentile(m.predict(Xs),99.9)
ok=~np.isnan(pred)
for yr in (2024,2025,2026):
    sel=ok&(times>=ts(yr))&(times<ts(yr+1)); take=[]; last={}
    for i in np.flatnonzero(sel&(pred>cut)):
        k=i//len(idx)
        if times[i]>=last.get(k,0): take.append(i); last[k]=times[i]+3600
    g=y[take]; days=(min(ts(yr+1),int(T[-1]))-ts(yr))/86400
    print(f"{yr}: correlation {np.corrcoef(pred[sel],y[sel])[0,1]:+.3f} | strongest 0.1%: {len(take)/days:.1f}/day win {100*(g>0).mean():.0f}% before fees ${1e4*g.mean():+.1f} per $10k trade")
