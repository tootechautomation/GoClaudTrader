# Shorts on 8h support-line breaks, the rule in edge/lines.go. Usage:
#   python lines.py DIR      DIR holds COIN.csv hourly candles: unix time, open, high, low, close
import numpy as np, sys, datetime as dt
COINS="BTC ETH SOL DOGE BNB ZEC".split()
def candles(path,sec=8*3600):
    g={}
    for r in np.loadtxt(path,delimiter=',',usecols=range(5)):
        b=int(r[0])//sec*sec
        if b not in g: g[b]=[b,r[1],r[2],r[3],r[4]]
        else: c=g[b]; c[2]=max(c[2],r[2]); c[3]=min(c[3],r[3]); c[4]=r[4]
    return np.array([g[b] for b in sorted(g)])
def signals(c,k=4):
    t,o,h,l,cl=c.T
    tr=np.maximum(h-l,np.maximum(abs(h-np.roll(cl,1)),abs(l-np.roll(cl,1)))); tr[0]=h[0]-l[0]
    piv=[i for i in range(k,len(c)-k) if l[i]==l[i-k:i+k+1].min()]
    p=[]; j=0; out=[]
    for i in range(len(c)):
        while j<len(piv) and piv[j]+k<i: p.append(piv[j]); j+=1
        if i<30 or len(p)<2: continue
        a,b=p[-2],p[-1]; s=(np.log(l[b])-np.log(l[a]))/(b-a)
        line=np.exp(np.log(l[b])+s*(i-b)); atr=tr[i-13:i+1].mean()
        if line-cl[i]>.1*atr and cl[i-1]>=line: out.append((i,max(1.5*atr,cl[i]*.003)))
    return out
def trade(c,i,risk,cost=.002):
    t,o,h,l,cl=c.T; e=cl[i]; stop=e+risk; tgt=e-3*risk
    for q in range(i+1,min(i+31,len(c))):
        if h[q]>=stop: x=max(stop,o[q]); break
        if l[q]<=tgt: x=tgt; break
    else: x=cl[min(i+30,len(c)-1)]
    return (e-x-cost*e)/risk
if __name__=="__main__":
    cut=[dt.datetime(y,1,1,tzinfo=dt.timezone.utc).timestamp() for y in (2021,2024,2026)]
    res=[]; 
    for coin in COINS:
        c=candles(f"{sys.argv[1]}/{coin}.csv"); busy=0
        for i,risk in signals(c):
            if i<busy: continue
            busy=i+5
            for q in range(i+1,min(i+31,len(c))):
                if c[q,2]>=c[i,4]+risk or c[q,3]<=c[i,4]-3*risk: busy=q+1; break
            else: busy=i+31
            res.append((c[i,0],trade(c,i,risk)))
    res=np.array(res); p=np.searchsorted(cut,res[:,0],"right")
    for n,name in enumerate(("2018-20","2021-23","2024-25","2026")):
        print(f"{name}: {(p==n).sum()} trades, {res[p==n,1].mean():+.2f}R each, total {res[p==n,1].sum():+.0f}R")
