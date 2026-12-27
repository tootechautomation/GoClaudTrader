import numpy as np, datetime as dt
from sklearn.ensemble import HistGradientBoostingRegressor
exec(open('forced.py').read())
pat=open('pat.py').read(); exec(pat[pat.index('def candles'):])
coins="BTC ETH SOL DOGE BNB ZEC".split(); COST=0.0016
D={c:load(c) for c in coins}
btc_t,btc_c=D['BTC'][0],D['BTC'][4]
def ago(x,n): out=np.zeros(len(x)); out[n:]=x[n:]/x[:-n]-1; return out

@njit
def outcome(o,h,l,c,j,d,stop,R):
    entry=c[j]; risk=max(abs(entry-stop),entry*0.003); stop=entry-d*risk; tgt=entry+d*R*risk
    n=len(c); q=j+1; x=0.0
    while q<n:
        if d*((l[q] if d>0 else h[q])-stop)<=0: x=min(stop,o[q]) if d>0 else max(stop,o[q]); break
        if d*((h[q] if d>0 else l[q])-tgt)>=0: x=tgt; break
        if q-j>=288: x=c[q]; break
        q+=1
    if x==0: x=c[n-1]
    return (d*(x-entry)-COST*entry)/risk, risk/entry

@njit
def forced_entries(o,h,l,c,z,rel,zmin,side,mode):
    n=len(c); out=np.empty((n//6,3)); k=0; i=2100
    while i<n-2:
        if not (-side*z[i]>=zmin and rel[i]>=2.5): i+=1; continue
        ext=l[i-11:i+1].min() if side>0 else h[i-11:i+1].max(); j=i+1
        while j<min(i+25,n-1):
            if mode==0:
                ext=min(ext,l[j]) if side>0 else max(ext,h[j])
                if side*(c[j]-(h[j-3:j].max() if side>0 else l[j-3:j].min()))>0: out[k,0]=j; out[k,1]=side; out[k,2]=ext; k+=1; break
            elif j-i>=4:
                if side*(ext-c[j])>0: out[k,0]=j; out[k,1]=-side; out[k,2]=h[i+1:j+1].max() if side>0 else l[i+1:j+1].min(); k+=1; break
            else: ext=min(ext,l[j]) if side>0 else max(ext,h[j])
            j+=1
        i=j+1
    return out[:k]

X=[]; Y=[]; T=[]; KIND=[]
for ci,c in enumerate(coins):
    d=np.load(f"forced/{c}.npz"); k,m=d['k'],d['m']
    t,o,h,l,cl,z,doi,rel=D[c]; v=k[:,5]; buy=k[:,6]; n=len(t)
    s=lambda x,w:(lambda cs:np.concatenate([np.full(w-1,np.nan),cs[w:]-cs[:-w]]))(np.cumsum(np.insert(x,0,0)))
    takers=s(buy,12)/np.maximum(s(v,12),1e-9); takers4=s(buy,48)/np.maximum(s(v,48),1e-9)
    atr=s(np.maximum(h-l,0),168)/168
    r1,r4,r24,r7,r50=(ago(cl,x) for x in (12,48,288,2016,14400))
    j=np.searchsorted(m[:,0],t,'right')-1
    oi=np.where(j>=0,m[np.maximum(j,0),1],np.nan); oi=np.where(oi>0,oi,np.nan)
    oi24=np.full(n,np.nan); oi24[288:]=oi[288:]/oi[:-288]-1
    hi24=np.array([0.0]*n); lo24=np.array([0.0]*n)
    sw=np.lib.stride_tricks.sliding_window_view
    hi24[287:]=sw(h,288).max(1); lo24[287:]=sw(l,288).min(1)
    b=np.clip(np.searchsorted(btc_t,t,'right')-1,0,len(btc_t)-1)
    b1,b24=ago(btc_c,12)[b],ago(btc_c,288)[b]
    cands=[]
    for side in (1,-1):
        for mode in (0,1):
            for row in forced_entries(o,h,l,cl,z,rel,2.5,side,mode): cands.append((int(row[0]),int(row[1]),row[2],(0 if side>0 else 2)+mode))
    # chart patterns on 15m (retest, wick, sweep, change of character, sweep then change), long and, mirrored, short
    a5=np.stack([t-300,o,h,l,cl,v],1)
    for d_ in (1,-1):
        a=a5 if d_>0 else np.stack([t-300,-o,-l,-h,-cl,v],1)
        T_,o_,h_,l_,c_,v_=candles(a,900)
        for kind in range(5):
            sig,en,st=signals(o_,h_,l_,c_,v_,kind)
            for i in np.flatnonzero(sig):
                q=np.searchsorted(t,T_[i])
                if q<n-2: cands.append((int(q),d_,float(d_*st[i]),4+kind))
    for q,side,stop,kind in cands:
        if q<15000 or q>=n-300: continue
        R,risk=outcome(o,h,l,cl,q,side,stop,3.0)
        rng=max(h[q]-l[q],1e-12); when=dt.datetime.fromtimestamp(int(t[q]),dt.timezone.utc)
        wick_with=((min(o[q],cl[q])-l[q]) if side>0 else (h[q]-max(o[q],cl[q])))/rng
        X.append([kind,side,ci,side*z[q],rel[q],doi[q],oi24[q],side*(takers[q]-0.5),side*(takers4[q]-0.5),side*r1[q],side*r4[q],side*r24[q],side*r7[q],side*r50[q],
                  side*b1[q],side*b24[q],wick_with,(cl[q]-lo24[q])/max(hi24[q]-lo24[q],1e-12) if side>0 else (hi24[q]-cl[q])/max(hi24[q]-lo24[q],1e-12),
                  (hi24[q]-lo24[q])/cl[q],atr[q]/cl[q],when.hour,when.weekday(),int(not(13<=when.hour<21) or when.weekday()>=5),risk])
        Y.append(R); T.append(t[q]); KIND.append(kind)
X=np.array(X); Y=np.array(Y); T=np.array(T)
tr=(T>=ts(2021))&(T<ts(2023)-86400); va=(T>=ts(2023))&(T<ts(2024)-86400)
print(f"{len(Y)} candidate trades; taking all: {Y.mean():+.3f}R after fees")
preds=np.mean([HistGradientBoostingRegressor(max_depth=3,learning_rate=0.02,max_iter=300,min_samples_leaf=400,max_features=0.7,random_state=s).fit(X[tr],np.clip(Y[tr],-2,3)).predict(X) for s in range(5)],0)
span={'2023 (used to choose)':va,'2024-25 (unseen)':(T>=ts(2024))&(T<ts(2026)),'2026 (unseen)':T>=ts(2026)}
days={'2023 (used to choose)':365,'2024-25 (unseen)':731,'2026 (unseen)':360}
for top in (0.5,0.2,0.1,0.05,0.02):
    cut=np.quantile(preds[va],1-top); out=f"model's top {top:4.0%}: "
    for name,m in span.items():
        q=Y[m&(preds>=cut)]; out+=f"| {name} {q.mean():+.3f}R n={len(q):5} ({len(q)/days[name]:.1f}/day) "
    print(out)
