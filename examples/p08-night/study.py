"""Independent synthetic P08 study oracle adapted from P07. Reads only data and declarations."""
import csv
from collections import defaultdict
import hashlib
import json
from math import fsum, isclose, isfinite, sqrt
import re
from pathlib import Path
from statistics import NormalDist

ROOT = Path(__file__).resolve().parent/"study"
APPS = [f"a{i:02}" for i in range(1,13)]


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def read(path):
    def unique(pairs):
        require(len(dict(pairs))==len(pairs), "duplicate JSON key "+path.name)
        return dict(pairs)
    return json.loads(path.read_bytes(),object_pairs_hook=unique)


def rows(path):
    with path.open(encoding="utf8",newline="") as f:
        return list(csv.DictReader(f))


def sha(data):
    return hashlib.sha256(data).hexdigest()


def canonical(obj):
    return sha(json.dumps(obj,sort_keys=True,ensure_ascii=False,separators=(",",":")).encode())


def sample(keys):
    return sha("\n".join(sorted(keys)).encode())


def equal(actual, expected, path):
    if type(expected) is dict:
        require(type(actual) is dict and actual.keys()==expected.keys(),path+" fields")
        for k,v in expected.items():
            equal(actual[k],v,path+"."+k)
    elif type(expected) is list:
        require(type(actual) is list and len(actual)==len(expected),path+" length")
        for i,v in enumerate(expected):
            equal(actual[i],v,path+"."+str(v.get("id",i) if isinstance(v,dict) else i))
    elif type(expected) is float:
        require(type(actual) in (float,int) and isfinite(actual) and
                isclose(actual,expected,abs_tol=1e-12,rel_tol=1e-9),f"{path} {actual} != {expected}")
    else:
        require(type(actual) is type(expected) and actual==expected,f"{path} {actual} != {expected}")


def indexed(data, key):
    result = {r[key]:r for r in data}
    require(len(data)==len(result),"duplicate "+key)
    return result


class Data:
    def __init__(self, root):
        self.root = root
        self.model = read(root/"model.json")
        data = root/"data"
        self.products = indexed(rows(data/"products.csv"),"app")
        require(sorted(self.products)==APPS,"12 apps")
        require([self.products[a]["developer"] for a in APPS]==[f"dev{i//3+1}" for i in range(12)],"developers")
        self.panel = indexed(rows(data/"panel.csv"),"unit")
        months = 9 if root.name=="batch2" else 8
        keys = {f"{a}-2025-{m:02}" for a in APPS for m in range(1,months+1)}
        require(keys-self.panel.keys()=={"a12-2025-08"} and self.panel.keys()<=keys,"missing unit")
        require(all(k==r["app"]+"-"+r["month"] for k,r in self.panel.items()),"unit mapping")
        audit = read(root/"audit.json")
        require(audit["time"]["range"]==["2025-01",f"2025-{months:02}"],"audit months")
        self.activity = {}
        for m in range(1,months+1):
            month = f"2025-{m:02}"
            file = audit["sources"][1]["from"]["files"][month]
            exported = indexed(rows(root/file),"app")
            require(sorted(exported)==APPS and all(r["month"]==month for r in exported.values()),"exports")
            self.activity.update({a+"-"+month:r["active"] for a,r in exported.items()})
        activity = rows(data/"activity.csv")
        require(len(activity)==len(self.activity) and
                {r["app"]+"-"+r["month"]:r["active"] for r in activity}==self.activity,"activity")
        self.labels = defaultdict(dict)
        self.all = defaultdict(list)
        self.notices = indexed(rows(data/"bulletins.csv"),"notice_id")
        for r in sorted(self.notices.values(),key=lambda r:int(r["seq"])):
            k = r["unit"]
            lab = int(r["label"])
            require(lab in (0,1) and self.labels[k].setdefault(r["text"],lab)==lab,"notice label")
            self.all[k].append(lab)
        require(self.panel.keys()==self.all.keys(),"notice coverage")
        self.x = {k:sum(r.values())/len(r) for k,r in self.labels.items()}
        self.alt = {k:sum(v)/len(v) for k,v in self.all.items()}
        require(0<sum(self.alt[k]!=self.x[k] for k in self.x)<len(self.x),"dedupe sensitivity")
        history = rows(data/"history.csv")
        require(len(history)==len(self.x) and {r["app"]+"-"+r["month"]:float(r["x"]) for r in history}==self.x,"lag_x")
        require(self.model["variables"]["x"]=={"unit":"x","scale":.01},"unit scale")

    def frame(self, flags, swap=None):
        names = set(self.model["flags"]["--spec"][flags["spec"]]["terms"])
        needed = names.union(self.model["samples"][flags["sample"]]["require"])
        apps = {a for a,p in self.products.items() if p["in_original"]=="1"}
        if flags["products"]=="reselect":
            apps = set(sorted(APPS,key=lambda a:(-int(self.products[a]["score"]),a))[:9])
            if self.root.name!="batch2":
                require(set(APPS)-apps==set(APPS[3:6]),"biased dev2")
        frame = {}
        for k,r in self.panel.items():
            a,m = r["app"],r["month"]
            if a not in apps:
                continue
            previous = a+"-2025-%02d"%(int(m[-2:])-1)
            lags = dict(lag_x=self.x.get(previous),lag_active=self.activity.get(previous))
            if any(lags[v] is None for v in needed.intersection(lags)):
                continue
            x = self.alt[k] if swap in ("all",a) else self.x[k]
            indicator = int(self.products[a]["developer"]=="dev3")
            require(int(r["dev3"])==indicator and float(r["x_dev3"])==indicator*self.x[k],"interaction "+k)
            row = dict(unit=k,app=a,month=m,y=float(r["y"]),x=x,dev3=indicator,x_dev3=x*indicator)
            row.update({v:float(lags[v]) for v in names.intersection(lags)})
            frame[k] = row
        return frame


BASE = dict(spec="old",products="original",sample="original",vcov="iid",engine="r")


def fit(frame, terms=("x",), term="x", vcov="iid"):
    """Solve normal equations twice, for coefficients and the target row of the inverse."""
    data = list(frame.values())
    indicators = [(k,v) for k in ("app","month") for v in sorted({r[k] for r in data})[1:]]
    X = [[1.]+[float(r[k]==v) for k,v in indicators]+[r[k] for k in terms] for r in data]
    y = [r["y"] for r in data]
    cols = list(zip(*X))
    n,p = len(y),len(cols)
    j = p-len(terms)+terms.index(term)
    def dot(u,v):
        return fsum(a*b for a,b in zip(u,v))
    mat = [[dot(c,d) for d in cols]+[dot(c,y),float(i==j)] for i,c in enumerate(cols)]
    for i in range(p):
        pivot = max(range(i,p),key=lambda k:abs(mat[k][i]))
        mat[i],mat[pivot] = mat[pivot],mat[i]
        scale = mat[i][i]
        require(abs(scale)>1e-11,"singular regression")
        mat[i] = [v/scale for v in mat[i]]
        for k in range(p):
            if k!=i:
                factor = mat[k][i]
                mat[k] = [a-factor*b for a,b in zip(mat[k],mat[i])]
    beta = [r[-2] for r in mat]
    inverse = [r[-1] for r in mat]
    residual = [v-dot(row,beta) for row,v in zip(X,y)]
    weights = [dot(r,inverse) for r in X]
    score = [a*b for a,b in zip(weights,residual)]
    if vcov=="iid":
        var = inverse[j]*dot(residual,residual)/(n-p)
    elif vcov=="hc1":
        var = dot(score,score)*n/(n-p)
    else:
        by = defaultdict(list)
        for r,s in zip(data,score):
            by[r["app"]].append(s)
        g = len(by)
        var = fsum(fsum(u)**2 for u in by.values())*g/(g-1)*(n-1)/(n-p)
    b,se = beta[j],sqrt(var)
    require(se>0 and isfinite(b+se),"non-finite fit")
    z = NormalDist().inv_cdf(.95 if vcov=="hc1" else .975)
    result = dict(estimate=b,se=se,ci=[b-z*se,b+z*se],n=n,sample_sha256=sample(frame))
    return result,dict(zip(frame,residual)),dict(zip(frame,[v/inverse[j] for v in weights]))

def flags_of(manifest):
    argv = manifest["steps"][0]["pipeline"][0]
    require(argv[2]=="text" and len(argv[3:])%2==0,"argv")
    return {k[2:]:v for k,v in zip(argv[3::2],argv[4::2])}

def settings(model,flags):
    state = model["base"].copy()
    for name,value in flags.items():
        state.update(model["flags"]["--"+name][value])
    return state


def artifacts(run,data,flags,term,swap=None):
    out = run/"outputs/out"
    frame = data.frame(flags,swap)
    table = indexed(rows(out/"frame.csv"),"unit")
    require(table.keys()==frame.keys(),"frame keys")
    for k,row in frame.items():
        actual = table[k]
        for field,value in row.items():
            if type(value) in (int,float):
                actual[field] = type(value)(actual[field])
        require(abs(actual["x_dev3"]-actual["x"]*actual["dev3"])<=1e-12,"frame interaction "+k)
        equal(actual,row,"frame."+k)
    equal(rows(out/"sample.csv"),[dict(unit=k) for k in frame],"sample.csv")
    units = indexed(rows(out/"product_month.csv"),"unit")
    require(units.keys()==data.panel.keys(),"units")
    for k,u in units.items():
        labs = data.all[k] if swap else data.labels[k].values()
        require(u["status"]=="computable" and u["product"]==k[:3] and u["month"]==k[4:] and int(u["in_sample"])==int(k in frame)
                and int(u["denominator"])==len(labs) and int(u["numerator"])==sum(labs),"unit "+k)
        equal(float(u["x"]),100.*sum(labs)/len(labs),"unit x "+k)
    members = indexed(rows(out/"membership.csv"),"notice_id")
    require(members.keys()==data.notices.keys(),"membership")
    seen = {}
    for nid,r in sorted(data.notices.items(),key=lambda p:int(p[1]["seq"])):
        key = r["unit"],r["text"]
        m = members[nid]
        require(m["kept"]==m["weight"]==str(int(bool(swap) or key not in seen)) and
                m["unit"]==r["unit"] and m["in_numerator"]==r["label"],"membership "+nid)
        first = seen.setdefault(key,nid)
        require(m["group"]==m["representative"]==first and m["rule"]=="text" and
                m["rule_version"]=="text/v1" and m["label_version"]=="v1" and
                (m["reason_code"],m["reason"])==(("kept","合成計入") if first==nid else
                                                  ("duplicate_text","合成同文轉載")),"membership reason "+nid)
    state = settings(data.model,flags)
    terms = state["terms"]
    cell = fit(frame,terms,term,flags["vcov"])[0]
    n = len(frame)
    g = len({r["app"] for r in frame.values()})
    months = len({r["month"] for r in frame.values()})
    clustered = flags["vcov"]=="cluster_app"
    inference = dict(state["inference"],df=g-1 if clustered else n-g-months+1-len(terms),
                     groups=g if clustered else None,level=.90 if flags["vcov"]=="hc1" else .95,
                     conditions=["合成常態近似 "+flags["vcov"]],**{k:cell[k] for k in ("estimate","se","ci")})
    name = flags["engine"]
    probes = indexed(read(run/"run.json")["env_probes"],"name")
    versions = {}
    for key,eng in data.model["engines"].items():
        probe = probes[eng["probe"]]
        version = re.fullmatch(eng["version"],(run/probe["stdout"]).read_text().removesuffix("\n"))
        require(probe["argv"]==eng["argv"] and probe["exit_code"]==0 and version,"probe "+key)
        versions[key] = version[1]
    engine = dict(name=name,version=versions[name],algorithm="qr" if name=="r" else "modified_gram_schmidt",
                  precision="double",missing="listwise",defaults=dict(interval="normal"))
    report = dict(schema="ariadne.model-report/v1",term=term,engine=engine,n=n,inference=inference,
                  formula=dict(outcome="y",terms=terms,fixed_effects=["app","month"]),weights=None,
                  sample=flags["sample"],products=flags["products"])
    if "x_dev3" in terms:
        report["coefficients"] = {}
        for t in terms:
            result = fit(frame,terms,t,flags["vcov"])[0]
            report["coefficients"][t] = {k:result[k] for k in ("estimate","n","ci")}
    real = read(out/"model.json")
    equal(real,report,"model")
    text = (out/"estimate.txt").read_text().splitlines()
    require(text[0].split()==["N=",str(n)] and text[1].split()==["term","estimate","se"]
            and text[3:]==["END MODEL"], "estimate.txt format")
    name,b,se = text[2].split()
    require(name==term,"estimate term")
    equal([float(b),float(se)],[cell["estimate"],cell["se"]],"estimate.txt")
