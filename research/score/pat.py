import numpy as np, datetime as dt
from numba import njit
def candles(a,sec):
    t=a[:,0].astype(np.int64); key=t//sec; st=np.flatnonzero(np.diff(key,prepend=key[0]-1)); end=np.append(st[1:],len(t))-1
    return (key[st]+1)*sec, a[st,1], np.maximum.reduceat(a[:,2],st), np.minimum.reduceat(a[:,3],st), a[end,4], np.add.reduceat(a[:,5],st)

@njit
def signals(o,h,l,c,v,kind):
    n=len(c); sig=np.zeros(n,np.bool_); entry=np.zeros(n); stop=np.zeros(n)
    atr=0.0; av=0.0
    sh=np.zeros(4); sl=np.zeros(4); shi=np.zeros(4); sli=np.zeros(4)  # latest swings, newest last
    lvl=0.0; lvl_i=-999
    for i in range(1,n):
        tr=max(h[i]-l[i],abs(h[i]-c[i-1]),abs(l[i]-c[i-1])); atr=tr if i==1 else atr+(tr-atr)/14
        if i<110: continue
        av=v[i-20:i].mean()
        j=i-3
        if h[j]==h[j-3:i+1].max(): sh[:3]=sh[1:]; sh[3]=h[j]; shi[:3]=shi[1:]; shi[3]=j
        if l[j]==l[j-3:i+1].min(): sl[:3]=sl[1:]; sl[3]=l[j]; sli[:3]=sli[1:]; sli[3]=j
        rng=h[i]-l[i]
        hammer = rng>=1.2*atr and (min(o[i],c[i])-l[i])>=0.6*rng
        if kind==0:  # breakout, then buy the retest
            top=h[i-48:i].max()
            if lvl>0 and i-lvl_i<=12 and l[i]<=lvl:
                sig[i]=True; entry[i]=min(lvl,o[i]); stop[i]=lvl-atr; lvl=0
            elif c[i]>top and c[i-1]<=top and v[i]>=1.5*av: lvl=top; lvl_i=i
            elif i-lvl_i>12: lvl=0
        elif kind==1:  # big lower wick at a low, on volume
            if hammer and l[i]<=l[i-48:i].min() and v[i]>=1.5*av: sig[i]=True
        elif kind==2:  # wick sweeps an earlier low and closes back above it
            if hammer and l[i]<sl[3] and c[i]>sl[3] and l[i]<=l[i-24:i].min(): sig[i]=True
        elif kind==3:  # change of character: lower highs and lows, then a close above the last high
            if sh[3]<sh[2] and sl[3]<sl[2] and c[i]>sh[3] and c[i-1]<=sh[3]: sig[i]=True
        elif kind==4:  # sweep wick first, then change of character within 24 candles
            if hammer and l[i]<sl[3] and l[i]<=l[i-24:i].min(): lvl=l[i]; lvl_i=i
            if lvl>0 and l[i]<lvl: lvl=0
            if lvl>0 and i-lvl_i<=24 and i>lvl_i and sh[3]>0 and c[i]>sh[3] and c[i-1]<=sh[3]: sig[i]=True; entry[i]=c[i]; stop[i]=lvl; lvl=0
        elif kind==5:  # momentum: 5x volume surge up 3%+, buy the first break after a small pullback
            if v[i]>=5*av and c[i]/c[i-12]-1>=0.03 and c[i]>=h[i-96:i].max(): lvl=c[i]; lvl_i=i
            elif lvl>0 and i-lvl_i<=8 and i-lvl_i>=2 and c[i]>h[i-1] and h[i-1]<=h[i-2]:
                low=l[lvl_i+1:i+1].min()
                if low>lvl*0.95: sig[i]=True; entry[i]=c[i]; stop[i]=low
                lvl=0
            elif i-lvl_i>8: lvl=0
        if sig[i] and entry[i]==0: entry[i]=c[i]; stop[i]=l[i]-0.1*atr
    return sig,entry,stop

@njit
def trades(o,h,l,c,sig,entry,stop,mode,cost):
    n=len(c); out=np.empty((n//2,2)); k=0; i=0
    while i<n-1:
        if not sig[i] or entry[i]<=stop[i]: i+=1; continue
        e=entry[i]; s=stop[i]; risk=e-s; j=i+1; x=0.0
        while j<n:
            if l[j]<=s: x=min(s,o[j]); break
            if mode==0 and h[j]>=e+2*risk: x=e+2*risk; break
            if mode==1 and h[j]-e>=risk: s=max(s,l[max(j-14,0):j+1].min())
            if j-i>=288: x=c[j]; break
            j+=1
        if x==0: x=c[n-1]; j=n-1
        out[k,0]=i; out[k,1]=(x/e-1-cost)*100; k+=1; i=j+1
    return out[:k]
