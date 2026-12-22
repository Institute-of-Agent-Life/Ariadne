"""Independent synthetic oracle. No pipeline, Go or R imports."""
from collections import defaultdict
from math import cos, fsum, prod, sqrt, atan, sin


def dot(a,b):
    return fsum(x*y for x,y in zip(a,b))


def within(values,groups,weights=None):
    if not values or not groups or any(len(g)!=len(values) for g in groups):
        raise ValueError("frame groups: dimensions")
    w = weights if weights is not None else [1]*len(values)
    if len(w)!=len(values) or min(w)<=0:
        raise ValueError("frame weights: positive")
    v = list(values)
    for _ in range(10000):
        step = 0.
        for labels in groups:
            sums = defaultdict(float)
            mass = defaultdict(float)
            for key,x,m in zip(labels,v,w):
                sums[key] += x*m
                mass[key] += m
            offsets = {key:sums[key]/mass[key] for key in sums}
            step = max(step,max(map(abs,offsets.values())))
            v = [x-offsets[k] for x,k in zip(v,labels)]
        if step<=1e-12:
            return v
    raise ValueError("frame fixed_effects: not_converged")


def qr(columns):
    # Pivot columns by residual length. Transform the identity alongside them,
    # so the resulting orthogonal basis also gives the rows of X+.
    n = len(columns)
    work = [(i,x,[float(i==j) for j in range(n)]) for i,x in enumerate(columns)]
    scale = max(sqrt(dot(x,x)) for x in columns)
    basis,transform = [],[]
    while work:
        i,x,t = max(work,key=lambda row:dot(row[1],row[1]))
        norm = sqrt(dot(x,x))
        if norm<=scale*1e-10:
            return None
        q = [v/norm for v in x]
        b = [v/norm for v in t]
        basis.append(q)
        transform.append(b)
        rest = []
        for j,y,s in work:
            if i!=j:
                h = dot(q,y)
                rest.append((j,[v-h*u for v,u in zip(y,q)],[v-h*u for v,u in zip(s,b)]))
        work = rest
    return [[dot(a,b) for b in zip(*basis)] for a in zip(*transform)]


def ols(frame,design,fe,cluster,weight=None):
    if not frame or not design or len(set(design))!=len(design):
        raise ValueError("frame terms: empty or duplicate")
    groups = [[r[f] for r in frame] for f in fe]
    clusters = [r[cluster] for r in frame]
    g = len(set(clusters))
    w = [int(r[weight]) if weight else 1 for r in frame]
    if g<2:
        raise ValueError("frame cluster: insufficient")
    def residual(t):
        col = [float(r[t]) for r in frame]
        return [v*sqrt(a) for v,a in zip(within(col,groups,w),w)]
    y = residual("y")
    x = {t:residual(t) for t in design}
    absorbed = [t for t,c in x.items() if dot(c,c)<=1e-20*max(1,fsum(float(r[t])**2 for r in frame))]
    names = [t for t in x if t not in absorbed]
    if not names:
        return dict(absorbed=absorbed,vcov_order=[],rank=0)
    cols = [x[k] for k in names]
    inv = qr(cols)
    if inv is None:
        raise ValueError("frame terms: collinear")
    beta = [dot(v,y) for v in inv]
    errors = [obs-dot(row,beta) for row,obs in zip(zip(*cols),y)]
    scores = defaultdict(lambda:[0.]*len(names))
    for key,e,row in zip(clusters,errors,zip(*inv)):
        for i,v in enumerate(row):
            scores[key][i] += v*e
    vcov = [[fsum(s[i]*s[j] for s in scores.values())*g/(g-1) for j in range(len(names))]
            for i in range(len(names))]
    terms = []
    for i,t in enumerate(names):
        fs = design[t]
        kind = "square" if sum(a["power"] for a in fs)==2 and len(fs)==1 else (
               "interaction" if len(fs)>1 else "linear")
        terms.append(dict(name=t,kind=kind,factors=fs,estimate=beta[i],se=sqrt(vcov[i][i])))
    return dict(schema="ariadne.fit/v1",terms=terms,intercept=False,vcov=vcov,vcov_order=names,
                fixed_effects=[dict(name=f,levels=len(set(c)),redundant=int(i>0)) for i,(f,c) in enumerate(zip(fe,groups))],
                n=len(y),k=len(names),rank=len(names),df=g-1,correction="cluster_g",absorbed=absorbed)


def critical(df,level=.95):
    # Integrate the t density via t=sqrt(df)*tan(theta).
    def area(theta):
        a,b = theta,sin(theta)
        for k in range(2,df):
            a,b = b,(sin(theta)*cos(theta)**(k-1)+(k-1)*a)/k
        return a if df==1 else b
    lo,hi = 0.,100.
    goal = level*area(atan(float("inf")))
    for _ in range(70):
        mid = (lo+hi)/2
        if area(atan(mid/sqrt(df))) < goal:
            lo = mid
        else:
            hi = mid
    return hi


def variation(frame,fields,controls):
    labels = [[r["app"] for r in frame]]
    def centered(k):
        return within([int(r[k]) for r in frame],labels)
    result = {}
    for k in fields:
        raw = [int(r[k]) for r in frame]
        col = centered(k)
        total = fsum((v-fsum(raw)/len(raw))**2 for v in raw)
        others = [centered(u) for u in controls if u!=k]
        inv = qr(others) if others else []
        residual = [v-dot(row,[dot(q,col) for q in inv]) for v,row in zip(col,zip(*others))] if others else col
        rem = dot(residual,residual)
        result[k] = dict(total=total,within=dot(col,col),between=total-dot(col,col),remaining=rem,
                         share=rem/total if total else None)
    return result


def contrast(fit,x,x0,w):
    def vector(pos):
        return [prod((pos if f["column"]=="x" else w)**f["power"] for f in t["factors"])
                for t in fit["terms"]]
    c = [a-b for a,b in zip(vector(x),vector(x0))]
    deriv = []
    for t in fit["terms"]:
        power = sum(f["power"] for f in t["factors"] if f["column"]=="x")
        deriv.append(power*x**(power-1)*prod(w**f["power"] for f in t["factors"]
                                            if f["column"]!="x") if power else 0)
    return dict(prediction=linear(fit,c),effect=linear(fit,deriv))


def linear(fit,c):
    b = dot(c,[t["estimate"] for t in fit["terms"]])
    se = sqrt(dot(c,[dot(c,row) for row in fit["vcov"]]))
    radius = critical(fit["df"])*se
    return dict(c=c,estimate=b,se=se,ci=[b-radius,b+radius])
