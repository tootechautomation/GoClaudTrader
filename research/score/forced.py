import numpy as np, datetime as dt
from numba import njit
ts=lambda y:int(dt.datetime(y,1,1,tzinfo=dt.timezone.utc).timestamp())
def roll(x,w):  # mean of the w values before each one
    cs=np.cumsum(np.insert(x,0,0)); out=np.full(len(x),np.nan); out[w:]=(cs[w:-1]-cs[:-w-1])/w; return out
def load(c):
    d=np.load(f"forced/{c}.npz"); k,m=d['k'],d['m']
    t=k[:,0].astype(np.int64)+300; o,h,l,cl,v,buy=(k[:,i] for i in range(1,7))
    j=np.searchsorted(m[:,0],t,'right')-1
    oi=np.where((j>=0)&(t-m[np.maximum(j,0),0]<900)&(m[np.maximum(j,0),1]>0),m[np.maximum(j,0),1],np.nan)
    W=2016  # a week
    ret=np.zeros(len(t)); ret[12:]=cl[12:]/cl[:-12]-1
    sd=np.sqrt(roll(ret**2,W))
    z=ret/sd
    doi=np.full(len(t),np.nan); doi[12:]=oi[12:]/oi[:-12]-1
    vol=np.zeros(len(t)); cs=np.cumsum(np.insert(v,0,0)); vol[11:]=cs[12:]-cs[:-12]
    rel=vol/(roll(v,W)*12)
    return t,o,h,l,cl,np.nan_to_num(z),doi,np.nan_to_num(rel)

@njit
def run(o,h,l,c,z,doi,rel,zmin,oimax,side,mode,R,cost):
    # side +1: a forced move DOWN (long sellers); -1: a forced move UP (short covering)
    n=len(c); out=np.empty((n//12,2)); k=0; i=2100
    while i<n-2:
        if not (-side*z[i]>=zmin and rel[i]>=3 and (oimax>=1 or doi[i]<=oimax)): i+=1; continue
        ext = l[i-11:i+1].min() if side>0 else h[i-11:i+1].max()
        entry=0.0; stop=0.0; d=0; j=i+1
        while j<min(i+25,n-1):
            if mode==0:  # exhaustion: price turns back through the last 3 candles; stop past the extreme
                ext = min(ext,l[j]) if side>0 else max(ext,h[j])
                if side>0 and c[j]>h[j-3:j].max(): d=1; entry=c[j]; stop=ext; break
                if side<0 and c[j]<l[j-3:j].min(): d=-1; entry=c[j]; stop=ext; break
            else:  # continuation: after a pause of 3+ candles, a close beyond the extreme
                if j-i>=4:
                    if side>0 and c[j]<ext: d=-1; entry=c[j]; stop=h[i+1:j+1].max(); break
                    if side<0 and c[j]>ext: d=1; entry=c[j]; stop=l[i+1:j+1].min(); break
                else:
                    ext = min(ext,l[j]) if side>0 else max(ext,h[j])
            j+=1
        if d==0: i=j+1; continue
        risk=max(abs(entry-stop),entry*0.003)
        stop=entry-d*risk; tgt=entry+d*R*risk; x=0.0; q=j+1
        while q<n:
            if d>0:
                if l[q]<=stop: x=min(stop,o[q]); break
                if h[q]>=tgt: x=tgt; break
            else:
                if h[q]>=stop: x=max(stop,o[q]); break
                if l[q]<=tgt: x=tgt; break
            if q-j>=288: x=c[q]; break
            q+=1
        if x==0: x=c[n-1]; q=n-1
        out[k,0]=j; out[k,1]=(d*(x-entry)-cost*entry)/risk; k+=1; i=q+1
    return out[:k]
