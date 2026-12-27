"""Independent synthetic P07 oracle. Reads only data and declarations."""
import calendar
import csv
from decimal import Decimal
from fractions import Fraction
from functools import lru_cache
import runpy
from collections import Counter, defaultdict
from datetime import date, datetime
import hashlib
import json
from math import fsum, isclose, isfinite, sqrt
import operator
import re
from pathlib import Path
from statistics import NormalDist
import sys

ROOT = Path(__file__).resolve().parent
APPS = [f"a{i:02}" for i in range(1,13)]


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


@lru_cache(None)
def premises():
    # Fixture-only assertions. Source validation for generation uses no premise module.
    return runpy.run_path(str(ROOT/"premises.py"))


def read(path,exact=False):
    def unique(pairs):
        require(len(dict(pairs))==len(pairs), "duplicate JSON key "+path.name)
        return dict(pairs)
    return json.loads(path.read_bytes(),object_pairs_hook=unique,parse_float=Decimal if exact else float)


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


def month_index(value):
    month = datetime.strptime(value,"%Y-%m")
    require(month.strftime("%Y-%m")==value,"month "+value)
    return month.year*12 + month.month-1


def month_name(index):
    year,month = divmod(index,12)
    return f"{year:04}-{month+1:02}"


def notice_order(row):
    seq = row.get("seq")
    digits = seq.lstrip("0") if isinstance(seq,str) else ""
    require(0<len(digits)<=20 and re.fullmatch("[0-9]+",digits) and int(digits)<2**64,
            "data/bulletins.csv "+row["notice_id"]+" seq positive uint64")
    return int(digits)


def representatives(notices,mode):
    groups = defaultdict(list)
    for row in notices.values():
        groups[row["unit"],row["text"]].append(row)
    result = {}
    for key,records in groups.items():
        first = min(records,key=notice_order)
        if mode=="text":
            start = notice_order(first)
            tied = [r["notice_id"] for r in records if notice_order(r)==start]
            require(len(tied)==1,"data/bulletins.csv "+",".join(tied)+" seq tied earliest")
        result[key] = first["notice_id"]
    return result


class Data:
    def __init__(self, root):
        self.root = root
        self.model = read(root/"model.json",exact=True)
        data = root/"data"
        products = self.model["products"]
        self.products = indexed(rows(root/products["table"]),products["key"])
        require(sorted(self.products)==APPS,"12 apps")
        require([self.products[a]["developer"] for a in APPS]==[f"dev{i//3+1}" for i in range(12)],"developers")
        lists = products["lists"]
        rank = lists["reselect"]
        top = rank["top"]
        require(type(top) is int and 0<top<=len(self.products),"model.json products.lists.reselect.top")
        require(all(rank["rank_by"] in r for r in self.products.values()),"model.json products.lists.reselect.rank_by")
        ranked = sorted(self.products,key=lambda a:(-int(self.products[a][rank["rank_by"]]),a))
        self.lists = dict(original={a for a,r in self.products.items() if r[lists["original"]["column"]]=="1"},
                          reselect=set(ranked[:top]))
        audit = read(root/"audit.json")
        candidate = audit["candidates"]
        self.entity,self.time = candidate["entity"],candidate["time"]
        self.panel = indexed(rows(root/candidate["table"]),candidate["key"])
        first,last = map(month_index,audit["time"]["range"])
        self.months = range(first,last+1)
        require(first==month_index("2025-01") and len(self.months)==(9 if root.name=="batch2" else 8),"audit months")
        self.target = {a+"-"+month_name(m):r["developer"] for a,r in self.products.items() for m in self.months}
        self.missing = sorted(self.target.keys()-self.panel.keys())
        require(self.missing==["a12-2025-08"] and self.panel.keys()<=self.target.keys(),
                "audit.json candidates "+candidate["table"]+" missing unit")
        require(all(k==r[self.entity]+"-"+r[self.time] for k,r in self.panel.items()),"unit mapping")
        sources = indexed(audit["sources"],"id")
        require(sources["panel"]["table"]==candidate["table"],"audit.json candidates.table")
        self.activity = {}
        for m in self.months:
            month = month_name(m)
            file = sources["activity"]["from"]["files"][month]
            exported = indexed(rows(root/file),"app")
            require(sorted(exported)==APPS and all(r["month"]==month for r in exported.values()),"exports")
            self.activity.update({a+"-"+month:r["active"] for a,r in exported.items()})
        tables = {}
        for name in ("activity","history"):
            src = sources[name]
            entity,period = src["key"]
            records = rows(root/src["table"])
            tables[name] = {r[entity]+"-"+r[period]:r for r in records}
            require(len(records)==len(tables[name]),"audit.json duplicate "+name)
        require({k:r["active"] for k,r in tables["activity"].items()}==self.activity,"activity")
        self.lags = {}
        for name,var in self.model["variables"].items():
            if "lag" in var:
                lag = var["lag"]
                equal(lag["step"],1,"model.json variables."+name+".lag.step")
                values = {k:r[lag["value"]] for k,r in tables[lag["source"]].items()}
                self.lags[name] = lag["step"],values
        self.labels = defaultdict(dict)
        self.all = defaultdict(list)
        self.notices = indexed(rows(data/"bulletins.csv"),"notice_id")
        for r in sorted(self.notices.values(),key=notice_order):
            k = r["unit"]
            lab = int(r["label"])
            require(lab in (0,1) and self.labels[k].setdefault(r["text"],lab)==lab,"notice label")
            self.all[k].append(lab)
        require(self.panel.keys()==self.all.keys(),"notice coverage")
        self.x = {k:sum(r.values())/len(r) for k,r in self.labels.items()}
        self.alt = {k:sum(v)/len(v) for k,v in self.all.items()}
        require(0<sum(self.alt[k]!=self.x[k] for k in self.x)<len(self.x),"dedupe sensitivity")
        require({k:float(r["x"]) for k,r in tables["history"].items()}==self.x,"lag_x")
        require(self.model["variables"]["x"]=={"unit":"x","scale":Decimal("0.01")},"unit scale")

    def frame(self, flags, swap=None):
        return self.rebuild(flags,swap)[0]

    def rebuild(self,flags,swap=None):
        names = set(self.model["flags"]["--spec"][flags["spec"]]["terms"])
        needed = names.union(self.model["samples"][flags["sample"]]["require"])
        apps = self.lists[flags["products"]]
        frame,excluded = {},{}
        for k,r in self.panel.items():
            a,m = r[self.entity],r[self.time]
            if a not in apps:
                excluded[k] = dict(reason="not_listed",missing=[])
                continue
            lags,missing = {},{}
            for field in sorted(needed.intersection(self.lags)):
                step,values = self.lags[field]
                prev = month_index(m)-step
                key = a+"-"+month_name(prev)
                if not values.get(key):
                    missing[field] = "first_month" if prev<self.months.start else "gap" if key not in values else "missing_input"
                else:
                    lags[field] = float(values[key])
            if missing:
                excluded[k] = dict(reason=next(iter(missing.values())),missing=sorted(missing))
                continue
            x = self.alt[k] if swap in ("all",a) else self.x[k]
            indicator = int(self.products[a]["developer"]=="dev3")
            require(int(r["dev3"])==indicator and float(r["x_dev3"])==indicator*self.x[k],"interaction "+k)
            row = dict(unit=k,app=a,month=m,y=float(r["y"]),x=x,dev3=indicator)
            if "x_dev3" in names:
                row["x_dev3"] = x*indicator
            row.update({v:float(lags[v]) for v in names.intersection(lags)})
            frame[k] = row
        return frame,excluded


def biased_sample(data):
    flags = flags_of(read(data.root/"s054.manifest.json"))
    frame,excluded = data.rebuild(flags)
    dev2 = {k for k in data.panel if data.target[k]=="dev2"}
    require(len(dev2)==24 and excluded.keys()==dev2 and len(frame)==71 and
            all(v==dict(reason="not_listed",missing=[]) for v in excluded.values()),
            "model.json reselect.rank_by/reselect.top biased dev2 exclusions")
    return frame,excluded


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


def flip(a,b):
    def signature(cell):
        lo,hi = cell["ci"]
        return (cell["estimate"]>0)-(cell["estimate"]<0),lo<=0<=hi
    return signature(a)!=signature(b)


def group_definition(model):
    spec = model["groupchecks"]["main"]
    require(spec["loo"]==APPS[:-1],"a12 not_requested")
    require(spec["clean"]==dict(lever="dedupe",value="all"),"dedupe")
    equal(spec["joint_limit"],4,"joint_limit")
    require([g["id"] for g in spec["joint"]]==["dev1","dev2","dev3","dev4","review"],"joint definitions")
    review = spec["joint"][-1]["basis"]["researcher"]
    require(review["reason"].strip() and review["products"]==["a01","a03"],"review basis")
    return spec


def groups(data):
    spec = group_definition(data.model)
    frame = data.frame(BASE)
    apps = sorted({r["app"] for r in frame.values()})
    base,errors,residual = fit(frame)
    initial = data.root.name!="batch2"
    if initial:
        require(base["ci"][1]<0,"negative interval")
    def estimate(f):
        cell = fit(f)[0]
        return dict(cell,status="estimated",diff=cell["estimate"]-base["estimate"])
    loo,parts,clean = {},{},{}
    den = fsum(x*x for x in residual.values())
    for app in apps:
        subset = {k:r for k,r in frame.items() if r["app"]!=app}
        cell = estimate(subset)
        if initial:
            require(not flip(cell,base),"single flip "+app)
        loo[app] = cell if app in spec["loo"] else dict(status="not_estimated",reason="not_requested")
        s = fsum(v*v for k,v in residual.items() if k not in subset)
        parts[app] = dict(n=len(frame)-len(subset),sum=s,share=s/den)
        changed = data.frame(BASE,app)
        clean[app] = dict(estimate(changed),units_changed=sum(changed[k]["x"]!=r["x"] for k,r in frame.items()),
                          keys="out/groupcheck/clean-"+app+".keys")
    joint,skipped,only,unknown = [],[],[],[]
    for i,g in enumerate(spec["joint"]):
        basis = g["basis"]
        if i==4:
            skipped.append(dict(id=g["id"],products=basis["researcher"]["products"],reason="joint_limit"))
            continue
        require(basis==dict(field="developer",value=g["id"]),"joint basis")
        group = {a for a in APPS if data.products[a]["developer"]==g["id"]}
        members = sorted(group.intersection(apps))
        absent = sorted(group.difference(apps))
        if g["id"]=="dev3":
            require(absent==([] if initial else ["a09"]),"members_absent")
        cell = estimate({k:r for k,r in frame.items() if r["app"] not in group})
        joint.append(dict(g,**cell,members=members,members_absent=absent))
        if any(loo[a]["status"]!="estimated" for a in members):
            unknown.append(g["id"])
        elif flip(cell,base) and not any(flip(loo[a],base) for a in members):
            only.append(g["id"])
    if initial:
        require(joint[2]["estimate"]>0 and only==["dev3"],"dev3 joint_only")
    if initial:
        require(max(abs(e) for k,e in errors.items() if k.startswith("a06-"))<=1e-12,"a06 residual")
        require(abs(loo["a06"]["diff"])<=1e-12,"a06 deletion")
    artifact = dict(schema="ariadne.groupcheck/v1",name="main",definition_sha256=canonical(spec),
                    term="x",level=.95,base=base,leave_one_out=loo,
                    effective_variation=dict(method="fwl",status="estimated",denominator=den,products=parts),
                    clean_swap=dict(spec["clean"],status="estimated",products=clean),joint=joint,not_run=skipped)
    return dict(report=artifact,joint_only=only,undetermined=unknown,
                flips={g["id"]:flip(g,base) for g in joint})


def track(first, second, a, b):
    rule = read(ROOT/"group.json")
    require(rule["fixed"]==["a01","a07","a08","a09"],"fixed")
    equal(rule["dynamic"]["rule_version"],1,"rule_version")
    actions = defaultdict(set)
    equal(rule["dynamic"]["all"],[dict(field="products.score",op=">=",value=80),
                                  dict(field="leave_one_out.diff",op="<",value=10)],"group.json undetermined conditions")
    for exception in rule["exceptions"]:
        require(isinstance(exception,dict),"group.json exception object")
        product,action = exception["product"],exception["action"]
        require(product in first.products and action in ("exclude","include"),"group.json product/action")
        require(isinstance(exception.get("reason"),str) and exception["reason"].strip(),"group.json exceptions.reason")
        require(action not in actions[product],"group.json duplicate exception "+product)
        actions[product].add(action)
    def select(data, metrics, apply=False):
        result,missing,failed = set(),{},{}
        for app,cell in metrics["report"]["leave_one_out"].items():
            if apply and actions.get(app):
                if "exclude" in actions[app]:
                    failed[app] = dict(reason="exception")
                else:
                    result.add(app)
                continue
            for test in rule["dynamic"]["all"]:
                require(type(test["value"]) is int,"group.json dynamic value")
                field = test["field"]
                if field=="leave_one_out.diff":
                    if "diff" not in cell:
                        missing[app] = field
                        continue
                    value = cell["diff"]
                else:
                    require(field=="products.score","dynamic field")
                    value = int(data.products[app]["score"])
                if not {">=":operator.ge,"<":operator.lt}[test["op"]](value,test["value"]):
                    failed[app] = dict(reason="condition_failed",field=field,value=value)
            if app in failed:
                missing.pop(app,None)
            elif app not in missing:
                result.add(app)
        return result,missing,failed
    original = set(rule["fixed"])
    require(select(first,a)[0]==original,"dynamic origin")
    current,missing,failed = select(second,b,True)
    present = set(b["report"]["leave_one_out"])
    fixed = dict(persistent=sorted(original&present),new=[],exited={k:"absent_from_sample" for k in original-present})
    dynamic = dict(persistent=sorted(original&current),new=sorted(current-original),undetermined=missing,
                   exited={k:failed.get(k,dict(reason="absent_from_sample")) for k in original-current-missing.keys()})
    return dict(fixed=fixed,dynamic=dynamic)


def timing(data):
    config = read(data.root/"timing.json")
    spec = config["events"]
    pre,post = config["window"]["pre"],config["window"]["post"]
    end = config["month_end_days"]
    for field,n in [("window.pre",pre),("window.post",post),("month_end_days",end)]:
        require(type(n) is int and n>=0,"timing.json "+field)
    source = rows(data.root/spec["path"])
    require(source,"timing.json events empty")
    for field in ("id","product","date"):
        require(spec[field] in source[0],"timing.json events."+field)
    events = indexed(source,spec["id"])
    require(set(events)=={k for k,v in data.notices.items() if v["label"]=="1"},"timing.json events.id")
    out = {}
    def unit(a,m):
        return a+"-"+month_name(m)
    for assignment in ("current","next"):
        counts,ambiguous = Counter(),set()
        for key,row in events.items():
            raw = row[spec["date"]]
            where = spec["path"]+" "+key+" "+spec["date"]
            try:
                day = date.fromisoformat(raw)
            except (ValueError,TypeError):
                raise ValueError(where+" format")
            app,m = row[spec["product"]],month_index(day.isoformat()[:7])
            require(day.isoformat()==raw and data.notices[key]["unit"]==unit(app,m),where+" event month")
            if calendar.monthrange(day.year,day.month)[1]-day.day<end:
                ambiguous.update([(app,m),(app,m+1)])
                if assignment=="next":
                    m += 1
            counts[app,m] += 1
        cells,support = {},{}
        for a in data.products:
            for m in data.months:
                offsets = [m-e for p,e in counts if p==a and -pre<=m-e<=post]
                flags = dict(treated=0 in offsets,pre=any(d<0 for d in offsets),post=any(d>0 for d in offsets),
                             cross_exposed=len(offsets)>1,ambiguous=(a,m) in ambiguous,missing=unit(a,m) not in data.panel)
                cells[unit(a,m)] = [k for k,v in flags.items() if v]
        for (a,m),count in sorted(counts.items()):
            window = range(m-pre,m+post+1)
            controls = [q for q in sorted(data.products) if q!=a and all(cells.get(unit(q,k))==[] for k in window)]
            support[unit(a,m)] = dict(count=count,observations=sum(unit(a,k) in data.panel for k in window),
                                      controls=controls,status="supported" if controls else "no_support")
        out[assignment] = dict(cells=cells,events=support)
        equal(config["window"],dict(pre=2,post=2),"timing.json window")
        equal(end,3,"timing.json month_end_days")
        require(len(cells)==96 and len(support)==18 and max(counts.values())>=2,"events count / duplicate")
        require(set(data.products)-{a for a,_ in counts}=={"a06","a12"},"never treated")
        require(support["a05-2025-08"]["status"]=="no_support","no_support")
        require("cross_exposed" in cells["a07-2025-02"],"overlap")
        require(all("ambiguous" in cells["a01-2025-0"+m] for m in "12"),"data/notices.csv month end")
    manual = read(ROOT/"timing-expected.json")
    for mode,projection in out.items():
        for k,flags in projection["cells"].items():
            require(("cross_exposed" in flags)==("cross_exposed" in manual[mode]["cells"][k]),
                    spec["path"]+" "+mode+" overlap "+k)
        reference = manual[mode]["events"]
        for event,details in projection["events"].items():
            require(event in reference,f'{spec["path"]} {mode} {event} controls {details["controls"]} unexpected event month')
        equal(projection["events"],reference,spec["path"]+" "+mode+" controls")
    equal(out,manual,spec["path"]+" timing")
    return out


def flags_of(manifest):
    argv = manifest["steps"][0]["pipeline"][0]
    require(argv[2]=="text" and len(argv[3:])%2==0,"argv")
    return {k[2:]:v for k,v in zip(argv[3::2],argv[4::2])}


RETRY = ["retry/"+k+"/table.manifest.json" for k in ("old","crash","fixed")]


FOLDERS = ("","broken","python","batch2","batch2/python","retry/old","retry/crash","retry/fixed")
SUPPORT = ("model.json","audit.json","timing.json","levers.json")
OUTPUTS = ["out/"+name for name in ("membership.csv","product_month.csv","sample.csv","model.json","frame.csv")]


def declarations(folder):
    names = ["app.lineage.json",*SUPPORT]
    if folder in ("","broken"):
        names.extend(["lag_active.lineage.json","lag_x.lineage.json"])
    return {name:read(ROOT/folder/name,exact=True) for name in names}


def validate_declarations(folder,docs,base):
    """Validate each local interface, then check that only batch and engine vary."""
    prefix = folder+"/" if folder else ""
    model,audit,clock,levers = (docs[k] for k in SUPPORT)
    engine = "python" if folder.endswith("python") else "r"
    last = 9 if folder.startswith("batch2") else 8
    path = prefix+"model.json "
    equal(model["schema"],"ariadne.model-decl/v1",path+"schema")
    group_definition(model)
    equal(model["stage"],dict(step=0,stage=0),path+"stage")
    equal(model["output"],"out/model.json",path+"output")
    equal(model["base"],dict(outcome="y",terms=["x"],fixed_effects=["app","month"],weights=None,
                            sample="original",products="original",engine=engine,
                            inference=dict(se_type="iid",cluster=None)),path+"group settings base")
    equal(model["products"],dict(table="data/products.csv",key="app",lists=dict(
        original=dict(column="in_original"),reselect=dict(rank_by="score",top=9))),path+"products")
    equal(model["samples"],dict(original=dict(require=[]),common_lag=dict(require=["lag_active"])),path+"samples")
    variables = {k:dict(source="panel",column=k) for k in ("y","x_dev3")}
    variables["x"] = dict(unit="x",scale=Decimal("0.01"))
    for var,source,value in (("lag_active","activity","active"),("lag_x","history","x")):
        variables[var] = dict(lag=dict(source=source,value=value,step=1))
    equal(model["variables"],variables,path+"variables")
    terms = dict(old=["x"],active=["x","lag_active"],lag=["x","lag_x"],
                 both=["x","lag_active","lag_x"],interaction=["x","x_dev3"])
    flags = {"--spec":{k:dict(terms=v) for k,v in terms.items()},
             "--vcov":{k:dict(inference=dict(se_type=k,cluster=None)) for k in ("iid","hc1")}}
    flags["--vcov"]["cluster_app"] = dict(inference=dict(se_type="cluster",cluster="app"))
    for key,values in [("sample",model["samples"]),("products",model["products"]["lists"]),
                       ("engine",("r","python")),("groupcheck",("main",))]:
        flags["--"+key] = {v:{key:v} for v in values}
    equal(model["flags"],flags,path+"flags")
    premises()["versions"](model,path)
    for name,eng in model["engines"].items():
        require(name in ("r","python") and eng["probe"]==name+"_version",path+"engines probe")
        equal(eng["files"],["scripts/estimate."+("R" if name=="r" else "py")],path+"engines files")
        equal(eng["argv"],["Rscript","--vanilla","-e","cat(R.version.string)"] if name=="r" else
              ["/usr/bin/python3","-c","import sys; print(sys.version.split()[0])"],path+"engines argv")
    require(set(model["engines"])=={"r","python"},path+"engines")
    path = prefix+"audit.json "
    equal(audit["schema"],"ariadne.audit/v1",path+"schema")
    equal(audit["time"],dict(column="month",format="YYYY-MM",range=["2025-01",f"2025-{last:02}"]),path+"time")
    equal(audit["frame"],dict(file="out/frame.csv",key="unit"),path+"frame")
    equal(audit["candidates"],dict(table="data/panel.csv",key="unit",entity="app",time="month"),path+"candidates")
    sources = [dict(id=k,table="data/"+k+".csv",key=["app","month"]) for k in ("panel","activity","history")]
    exports = {f"2025-{i:02}":f"data/exports/2025-{i:02}.csv" for i in range(1,last+1)}
    sources[1].update(values=["active"],label=dict(product="app",month="month"))
    sources[1]["from"] = dict(by="month",files=exports,key=["app"],values=["active"])
    equal(audit["sources"],sources,path+"sources")
    equal(clock,dict(events=dict(path="data/notices.csv",id="notice_id",product="app",date="notice_date"),
                     window=dict(pre=2,post=2),month_end_days=3),prefix+"timing.json")
    path = prefix+"levers.json "
    for filename,decl in docs.items():
        if filename.endswith(".lineage.json"):
            premises()["lineage"](decl,prefix+filename,equal)
    rules = docs["app.lineage.json"]["rules"]
    equal(levers["stage"],0,path+"stage")
    equal(levers["gap_exit"],3,path+"gap_exit")
    equal(levers["preview"],dict(append=["--preview"],outputs=OUTPUTS[:3]),path+"preview")
    require(levers["schema"]=="ariadne.levers/v1" and levers["study"]=="p07-app" and
            levers["step"]=="estimate",path+"schema/study/step")
    require(len(levers["levers"])==1,path+"dedupe lever")
    lever = levers["levers"][0]
    equal(lever["values"],{k:dict(argv=k,rule=rules[k]) for k in ("text","all")},path+"dedupe lever values")
    require(lever["kind"]=="enum" and lever["id"]=="dedupe" and lever["label"].strip(),path+"dedupe lever")
    equal(lever["position"],2,path+"position")
    origin = docs["app.lineage.json"]
    for filename,decl in docs.items():
        if filename.endswith(".lineage.json"):
            term = "x" if filename=="app.lineage.json" else filename.split(".")[0]
            path = prefix+filename
            require(decl["schema"]=="ariadne.lineage/v1" and decl["synthetic"] is True and
                    decl["study"]["id"]=="p07-app" and decl["branch"]["id"]=="base" and
                    decl["branch"]["parent"] is None,path+" study/branch")
            equal(decl["coefficient"]["term"],term,path+" coefficient.term")
            require(len(origin["theory"]["edges"])==1,path+" theory.edges")
            edges = [dict(origin["theory"]["edges"][0],term=term)]
            equal(decl,dict(origin,coefficient=decl["coefficient"],theory=dict(origin["theory"],edges=edges)),path)
        if folder:
            expected = base[filename]
            if filename=="model.json":
                expected = dict(expected,base=dict(expected["base"],engine=engine))
            if filename=="audit.json" and last==9:
                continue  # Every field, including the ninth export, was checked above.
            equal(decl,expected,prefix+filename)


def manifest_context(folder,docs):
    root = ROOT/folder
    inputs = {p.relative_to(root).as_posix() for p in (root/"data").rglob("[a-z0-9]*.csv")}
    scripts = {"scripts/"+k for k in ("pipeline.py","estimate.py","estimate.R")}
    if folder.startswith("retry/"):
        scripts.update("scripts/"+k for k in ("helper.py","renderer.py","publish.py"))
    hashes = {k:sha((root/k).read_bytes()) for k in inputs.union(docs)}
    keys = ["out/groupcheck/clean-"+r["app"]+".keys" for r in rows(root/"data/products.csv") if r["in_original"]=="1"]
    return inputs,scripts,hashes,keys


def validate_manifest(rel,m,docs,context,term):
    inputs,scripts,hashes,keys = context
    model = docs["model.json"]
    name = Path(rel).name.split(".")[0]
    main = name.startswith("main-")
    retry = rel.startswith("retry/")
    broken = rel.startswith("broken/")
    lineage = ("app" if term=="x" else term)+".lineage.json"
    require(lineage in docs,rel+" target.term")
    decl = docs[lineage]
    require("derivation" not in m,rel+" baseline only")
    equal(m["schema"],"ariadne.baseline/v1",rel+" schema")
    equal(m["synthetic"],True,rel+" synthetic")
    equal(m["study"],decl["study"]["question"],rel+" study")
    equal(m["target"],decl["coefficient"],rel+" target")
    equal(m["confirmation"]["by"],"synthetic-fixture",rel+" confirmation.by")
    ref = m["reference"]
    require(len(m["steps"])==(2 if retry else 1),rel+" two-step")
    step = m["steps"][0]
    flags = {}
    for field,command in (("steps",step),("reference.commands",ref["commands"]["estimate"])):
        path = rel+" "+field
        require(command["workdir"]=="." and len(command["pipeline"])==1,path+" workdir/pipeline")
        args = command["pipeline"][0]
        equal(args[:3],["/usr/bin/python3","scripts/pipeline.py","text"],path+" pipeline")
        options = set(model["flags"])
        if not main:
            options.remove("--groupcheck")
        require(len(args)==3+2*len(options) and set(args[3::2])==options,path+" flag names")
        flags = {}
        for key,value in zip(args[3::2],args[4::2]):
            require(value in model["flags"][key],path+" "+key+" value "+str(value))
            flags[key[2:]] = value
        state = settings(model,flags)
        require(term in state["terms"],path+" target.term/spec")
        for kind,spec in (("spec",m["spec"]),("reference.spec",ref["spec"])):
            equal(spec["parameters"],"合成同文轉載 "+flags["engine"]+" "+flags["vcov"],path+" "+kind+" engine/vcov")
            equal(spec["sample"],state["products"]+" / "+state["sample"],path+" "+kind+" products/sample")
            equal(spec["model"],"y ~ "+" + ".join(state["terms"])+" + factor(app) + factor(month)",path+" "+kind+" model")
    equal(ref["commands"],dict(estimate=dict(workdir=".",pipeline=step["pipeline"])),rel+" reference.commands")
    outputs = OUTPUTS+(["out/groupcheck.json"]+keys if main else [])
    equal(step,dict(name="estimate",role="original",pipeline=step["pipeline"],workdir=".",
                    stdout="out/estimate.txt",timeout_seconds=60,outputs=outputs),rel+" steps")
    if retry:
        equal(m["steps"][1],dict(name="publish",role="adapter",workdir=".",timeout_seconds=60,
              pipeline=[["/usr/bin/python3","-B","scripts/publish.py"]],stdout="out/publish.txt",
              outputs=["out/table.csv"]),rel+" steps.publish")
    equal(m["env_probes"],[dict(name=e["probe"],argv=e["argv"],timeout_seconds=30)
                          for e in model["engines"].values()],rel+" env_probes")
    require(set(ref["env"])=={p["name"] for p in m["env_probes"]},rel+" reference.env")
    for e in model["engines"].values():
        require(re.fullmatch(e["version"],ref["env"][e["probe"]]),rel+" reference.env version")
    equal(ref["kind"],"output",rel+" reference.kind")
    equal(ref["files"],{} if broken else {"out/estimate.txt":f"reference/{name}.txt"},rel+" reference.files")
    equal(ref["sample_file"],None if broken else f"reference/{name}.csv",rel+" reference.sample_file")
    require(ref["values"] is None and ref["image"] is None,rel+" reference.values/image")
    equal(m["tolerance"],dict.fromkeys(("estimate_abs","se_abs","block_abs"),"1e-9"),rel+" tolerance")
    equal(m["extract"],dict(block=dict(file="out/estimate.txt",start="^N= ",start_occurrence=1,end="^END MODEL$",
                                      require=["^term estimate se$","^"+term+r"\s"]),
                            estimate=dict(occurrence=1,term_field=1,estimate_field=2,se_field=3),
                            n=dict(line="^N= ",occurrence=1,field=2),fit=[],
                            sample=dict(file="out/sample.csv",key_cols=["unit"])),rel+" extract")
    registered = {"outputs/"+k for k in step["outputs"]}|{"evidence/files/"+k for k in inputs}
    for level,row in decl["levels"].items():
        require(row["file"] in registered,f"{rel} {lineage} levels.{level}.file unregistered")
    expected = inputs|scripts|set(SUPPORT)|{lineage}
    files = indexed(m["files"],"path")
    require(files.keys()==expected==ref["file_sha256"].keys(),rel+" files.path")
    for k,row in files.items():
        role = "input" if k in inputs else "script" if k in scripts else "support"
        require(row["role"]==role,rel+" files.role "+k)
        if role=="input":
            equal(row["rows"],{"format":"csv"},rel+" files.rows "+k)
        for h in (row["sha256"],ref["file_sha256"][k]):
            require(re.fullmatch("[0-9a-f]{64}",h),rel+" files sha256 format "+k)
        require(row["sha256"]==ref["file_sha256"][k],rel+" reference.file_sha256 "+k)
        if k not in scripts:
            require(hashes[k]==row["sha256"],rel+" files binding "+k)
    require(re.fullmatch("[0-9a-f]{64}",m["confirmation"]["digest"]),rel+" confirmation.digest format")
    require(m["confirmation"]["digest"]==canonical({k:m[k] for k in ("target","spec","extract","tolerance")}),
            rel+" confirmation.digest")
    return flags


def spec_index(specs,plan):
    require([s["spec_id"] for s in specs]==[f"s{i:03}" for i in range(1,101)],"100 specs")
    require(plan["synthetic"] is True,"attempts.json synthetic")
    jobs = plan["manifests"]
    require([p for p in jobs if p.startswith("retry/")]==RETRY,"attempts.json manifests retry order old/crash/fixed")
    require(len(set(jobs))==len(jobs),"duplicate attempts")
    terms = {}
    for spec in specs:
        name,versions = spec["spec_id"],spec["versions"]
        require(len(versions)==(0 if name=="s100" else 2 if name=="s005" else 1),"versions "+name)
        term = spec["estimand"]["term"]
        require(spec["estimand"]["outcome"]=="y","estimand")
        require(term in ("x","lag_active","lag_x"),"specgrid.json target "+name)
        paths = [("broken/" if name in ("s098","s099") or (name=="s005" and i==0) else "")+name+".manifest.json"
                 for i in range(len(versions))]
        require([v["manifest"] for v in versions]==paths,"specgrid.json manifest "+name)
        for i,v in enumerate(versions):
            require(re.fullmatch("[0-9a-f]{64}",v["manifest_sha256"]),"specgrid.json manifest_sha256 format")
            require(v["supersedes"]==(versions[i-1]["manifest_sha256"] if i else None),"specgrid.json supersedes "+name)
            require(v["reason"]==("修正合成月度結果" if i else "合成初版"),"specgrid.json reason "+name)
            terms[v["manifest"]] = term
    require(len(jobs)==50 and set(jobs)<=terms.keys()|AUXILIARY,"attempts.json spec counts / retry")
    require(AUXILIARY<=set(jobs),"group/retry manifests")
    return terms


AUXILIARY = {"main-r.manifest.json","python/main-python.manifest.json","batch2/main-r.manifest.json",
             "batch2/python/main-python.manifest.json",*RETRY}


def specifications(data):
    specs,plan = read(ROOT/"specgrid.json"),read(ROOT/"attempts.json")
    jobs = plan["manifests"]
    seen,targets = set(),defaultdict(set)
    ordered = {}
    for spec in specs:
        name,versions = spec["spec_id"],spec["versions"]
        term = spec["estimand"]["term"]
        attempts = []
        for version in versions:
            path = ROOT/version["manifest"]
            digest = sha(path.read_bytes())
            require(digest==version["manifest_sha256"] and digest not in seen,"manifest_sha256 "+name)
            seen.add(digest)
            m = read(path)
            flags = flags_of(m)
            terms = data.model["flags"]["--spec"][flags["spec"]]["terms"]
            require(term==m["target"]["term"] and term in terms,"target "+name)
            targets[tuple(flags.items())].add(term)
            if version["manifest"] in jobs:
                attempt = dict(manifest=version["manifest"],status="failed" if path.parent.name=="broken" else "succeeded")
                attempts.append(attempt)
        attempts.sort(key=lambda r:jobs.index(r["manifest"]))
        expected_order = [v["manifest"] for v in versions if v["manifest"] in jobs]
        require([r["manifest"] for r in attempts]==expected_order,"attempts.json supersedes "+name)
        ordered[name] = term,attempts
    for name in AUXILIARY:
        manifest = read(ROOT/name)
        if name not in RETRY:
            model = read((ROOT/name).parent/"model.json")
            require(settings(model,flags_of(manifest))==dict(model["base"],groupcheck="main"),"group settings "+name)
    return ordered,targets


def grid(data,plan):
    ordered,targets = plan
    broken = indexed(rows(ROOT/"broken/data/panel.csv"),"unit")
    equal(broken,dict(data.panel,**{"a01-2025-02":dict(data.panel["a01-2025-02"],y="invalid")}),"broken input")
    result,states = defaultdict(dict),Counter()
    for name,(term,attempts) in ordered.items():
        for attempt in attempts:
            if attempt["status"]=="succeeded":
                flags = flags_of(read(ROOT/attempt["manifest"]))
                terms = data.model["flags"]["--spec"][flags["spec"]]["terms"]
                attempt.update(fit(data.frame(flags),terms,term,flags["vcov"])[0],settings=flags)
        status = "not_attempted" if not attempts else attempts[-1]["status"]
        states[status] += 1
        result[term][name] = dict(status=status,attempts=attempts)
    require(sum(len(s["attempts"]) for group in result.values() for s in group.values())==43,
            "spec counts / retry")
    require(set(result)=={"x","lag_x","lag_active"} and any(len(v)>1 for v in targets.values()),"three estimands")
    require(states==dict(succeeded=40,failed=2,not_attempted=58),"spec counts")
    require([r["status"] for r in result["lag_active"]["s005"]["attempts"]]==["failed","succeeded"],"retry")
    derived = read(ROOT/"derived.json")
    require(derived["synthetic"] is True and derived==dict(synthetic=True,requires="P06-L",status="not_attempted",base_manifest="s001.manifest.json",
                          changes=[dict(lever="vcov",old="iid",new="cluster_app")],expected_spec="s100",
                          expected_estimate=derived["expected_estimate"]),"P06-L")
    equal(derived["expected_estimate"],fit(data.frame(BASE),vcov="cluster_app")[0]["estimate"],"P06-L estimate")
    return dict(by_term=dict(result),counts=dict(states))


def hypothesis_format(case, path, allow_missing=False):
    def check(ok,field):
        require(ok,path+" "+field)

    def text(value):
        return isinstance(value,str) and bool(value.strip())

    def number(value):
        return type(value) in (int,float,Decimal) and isfinite(value)

    check(isinstance(case,dict),"hypothesis object")
    check(text(case.get("statement")),"statement")
    pred = case.get("prediction")
    check(isinstance(pred,dict),"prediction")
    direction = pred.get("direction")
    check(direction in ("positive","negative","zero"),"prediction direction")
    check("equivalence" in pred,"prediction.equivalence")
    band = pred["equivalence"]
    if direction=="zero" and not allow_missing:
        check(isinstance(band,dict) and set(band)=={"low","high"} and
              all(number(v) for v in band.values()) and band["low"]<band["high"],"prediction.equivalence")
    else:
        check(band is None,"hypotheses.invalid equivalence" if allow_missing else "prediction.equivalence")
    check(pred.get("estimand")==dict(outcome="y",term="x"),"prediction.estimand")
    check(number(pred.get("level")) and 0<pred["level"]<1,"prediction.level")
    sample_ref = pred.get("sample")
    check(isinstance(sample_ref,dict) and sample_ref.get("kind")=="frame_keys","prediction.sample.kind")
    check(isinstance(sample_ref.get("sha256"),str) and re.fullmatch("[0-9a-f]{64}",sample_ref["sha256"]),"prediction.sample.sha256")
    criteria = case.get("would_change_mind")
    check(isinstance(criteria,list) and criteria,"would_change_mind")
    ids = set()
    for row in criteria:
        check(isinstance(row,dict) and text(row.get("id")) and row["id"] not in ids,"would_change_mind.id")
        ids.add(row["id"])
        check(text(row.get("description")),"would_change_mind.description")
        check(row.get("evidence_kind") in ("literature","data","run","note"),"would_change_mind.evidence_kind")
    try:
        registered = datetime.strptime(case.get("registered_at"),"%Y-%m-%dT%H:%M:%SZ")
    except (TypeError,ValueError):
        raise ValueError(path+" UTC registered_at")
    check(registered.strftime("%Y-%m-%dT%H:%M:%SZ")==case["registered_at"],"UTC registered_at")
    timing = "post_hoc" if registered>datetime(2025,11,1) else "ex_ante"
    check(case.get("timing")==timing,"hypothesis timing")


# Synthetic source contracts, also used by the generator before opening any output.
# Each row specifies the cited run, expected deviations and registration class.
CASES = {
    "positive": ("s001", [], "ex_ante"),
    "changed": ("s003", ["settings","sample"], "ex_ante"),
    "level": ("s019", ["settings","level"], "ex_ante"),
    "later": ("s001", [], "post_hoc"),
    "wide": ("s017", [], "ex_ante"),
    "invalid": ("s017", [], "ex_ante"),
}


def before_rejection(registered, decision, path):
    field = path+" registered_at / reasoning.json "+decision["id"]+".at"
    value = decision.get("at")
    try:
        at = datetime.strptime(value,"%Y-%m-%dT%H:%M:%SZ")
    except (TypeError,ValueError):
        raise ValueError(field+" UTC")
    require(at.strftime("%Y-%m-%dT%H:%M:%SZ")==value,field+" UTC")
    require(datetime.strptime(registered,"%Y-%m-%dT%H:%M:%SZ")<at,field+" 登記未早於否決")


def validate_prediction(case,name,path,data,decision=None,band=None):
    target,wanted,timing = CASES[name]
    hypothesis_format(case,path,name=="invalid")
    if decision is not None:
        before_rejection(case["registered_at"],decision,path)
    require(case["timing"]==timing,path+" timing expected "+timing)
    model = data.model
    pred = case["prediction"]
    zero = name in ("wide","invalid")
    require(pred["direction"]==("zero" if zero else "positive"),path+" prediction direction")
    require(pred["level"]==Decimal("0.95"),path+" prediction.level hypotheses."+name)
    if name=="wide":
        limits = band if band is not None else dict(low=Decimal("-0.01"), high=Decimal("0.01"))
        for key,value in limits.items():
            require(pred["equivalence"][key]==value,path+" prediction.equivalence."+key+" fixed "+str(value))
    state = pred.get("settings")
    equal(state,dict(model["base"],terms=["x","x_dev3"]) if zero else model["base"],path+" prediction.settings")
    # Resolve the prediction independently of the cited manifest, including lag requirements.
    spec = next((k for k,v in model["flags"]["--spec"].items() if v["terms"]==state["terms"]),None)
    require(spec is not None,path+" prediction.settings.terms")
    frozen = data.frame(dict(spec=spec,products=state["products"],sample=state["sample"]))
    require(pred["sample"]["sha256"]==sample(frozen),path+" prediction.sample.sha256 frozen keys")
    flags = flags_of(read(data.root/(target+".manifest.json")))
    actual = data.frame(flags)
    level = Decimal("0.90" if flags["vcov"]=="hc1" else "0.95")
    deviations = [k for k,changed in (("settings",state!=settings(model,flags)),
                  ("sample",frozen.keys()!=actual.keys()),("level",pred["level"]!=level)) if changed]
    require(deviations==wanted,path+" "+target+" deviations "+str(deviations)+" expected "+str(wanted))
    if name=="changed":
        require((len(frozen),len(actual))==(95,83),path+" s003 sample sizes")


def hypothesis_sources(cases,decisions=None,data=None,band=None):
    require(isinstance(cases,list) and len(cases)==len(CASES) and
            all(isinstance(h,dict) and isinstance(h.get("id"),str) for h in cases) and
            {h["id"] for h in cases}==CASES.keys(),"hypotheses.json id")
    if decisions is not None:
        for rid in ("r1","r2"):
            require(rid in decisions and decisions[rid].get("kind")=="reject","reasoning.json "+rid+" rejection")
    data = data or Data(ROOT)
    for case in cases:
        name = case["id"]
        path = "hypotheses.json "+name
        require(case.get("spec")==CASES[name][0],path+" spec")
        rid = {"positive":"r1","wide":"r2"}.get(name)
        decision = decisions[rid] if decisions is not None and rid else None
        validate_prediction(case,name,path,data,decision,band)
    return indexed(cases,"id")


def hypotheses(specs):
    cases = hypothesis_sources(read(ROOT/"hypotheses.json",exact=True),band=premises()["BAND"]).values()
    model = read(ROOT/"model.json")
    result = {}
    for case in cases:
        name = case["id"]
        pred = case["prediction"]
        cell = specs["by_term"]["x"][case["spec"]]["attempts"][-1]
        level = Decimal("0.90" if cell["settings"]["vcov"]=="hc1" else "0.95")
        lo,hi = cell["ci"]
        status = "consistent" if lo>0 else "contradicts" if hi<0 else "inconclusive"
        if pred["direction"]=="zero":
            require(lo<0<hi,"wide interval")
            band = pred["equivalence"]
            status = "invalid" if band is None else ("consistent" if band["low"]<=lo<=hi<=band["high"]
                      else "contradicts" if lo>band["high"] or hi<band["low"] else "inconclusive")
        deviations = []
        if pred["settings"]!=settings(model,cell["settings"]):
            deviations.append("settings")
        if pred["sample"]["sha256"]!=cell["sample_sha256"]:
            deviations.append("sample")
        if pred["level"]!=level:
            deviations.append("level")
        result[name] = [case["timing"],status,deviations]
    equal(result,dict(positive=["ex_ante","contradicts",[]],changed=["ex_ante","contradicts",["settings","sample"]],
                      level=["ex_ante","contradicts",["settings","level"]],later=["post_hoc","contradicts",[]],
                      wide=["ex_ante","inconclusive",[]],invalid=["ex_ante","invalid",[]]),"hypotheses")
    return result


def settings(model,flags):
    state = model["base"].copy()
    for name,value in flags.items():
        state.update(model["flags"]["--"+name][value])
    return state


DECIMAL = re.compile(r"[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?")
ABSOLUTE = Fraction(1,10**9)


def table_number(raw,path):
    require(isinstance(raw,str) and DECIMAL.fullmatch(raw),path+" decimal")
    return Fraction(Decimal(raw))


def check_table(path, key, expected):
    actual = {}
    columns = set(next(iter(expected.values())))
    seen = set()
    with path.open(encoding="utf8",newline="") as f:
        reader = csv.DictReader(f)
        header = reader.fieldnames or []
        require(len(header)==len(columns) and set(header)==columns,
                f"{path.name} columns {sorted(set(header)^columns)}")
        for row in reader:
            k = row[key]
            where = f"{path.name}.{k}"
            require(k in expected and k not in seen,where+" duplicate or unknown "+key)
            seen.add(k)
            require(None not in row and None not in row.values(),where+" columns")
            for field,value in expected[k].items():
                raw = row[field]
                at = where+"."+field
                if field in ("x","weight","numerator","denominator"):
                    row[field] = table_number(raw,at)
                    require(abs(row[field]-value)<=ABSOLUTE,at+" absolute error > 1e-9")
                else:
                    equal(raw,value,at)
            actual[k] = row
    require(seen==expected.keys(),f"{path.name} missing {sorted(expected.keys()-seen)}")
    return actual


def verify_tables(out,data,frame,mode):
    reps = representatives(data.notices,mode)
    members = {}
    for key,r in data.notices.items():
        unit = r["unit"]
        first = reps[unit,r["text"]]
        keep = mode=="all" or key==first
        members[key] = dict(notice_id=key,unit=unit,group=first,representative=first,
                            kept=str(int(keep)),weight=int(keep),in_numerator=r["label"],
                            reason_code="kept" if keep else "duplicate_text",
                            reason="合成計入" if keep else "合成同文轉載",
                            rule=mode,rule_version=mode+"/v1",label_version="v1")
    actual = check_table(out/"membership.csv","notice_id",members)
    sums = defaultdict(lambda: [0,0])
    for row in actual.values():
        if row["kept"]=="1":
            counts = sums[row["unit"]]
            counts[0] += row["weight"]*int(row["in_numerator"])
            counts[1] += row["weight"]
    units = {}
    for k,row in data.panel.items():
        labels = data.all[k] if mode=="all" else data.labels[k].values()
        units[k] = dict(unit=k,product=row[data.entity],month=row[data.time],status="computable",
                        numerator=sum(labels),denominator=len(labels),x=Fraction(100*sum(labels),len(labels)),
                        in_sample=str(int(k in frame)))
    for key,row in check_table(out/"product_month.csv","unit",units).items():
        at = "product_month.csv."+key+"."
        ratio = 100*row["numerator"]/row["denominator"]
        require(abs(row["x"]-ratio)<=ABSOLUTE,at+"x inconsistent with archived ratio")
        for field,total in zip(("numerator","denominator"),sums[key]):
            require(abs(row[field]-total)<=ABSOLUTE,at+field+" inconsistent with membership.csv weight sum")


def artifacts(run,data,flags,term,swap=None):
    out = run/"outputs/out"
    frame = data.frame(flags,swap)
    table = indexed(rows(out/"frame.csv"),"unit")
    require(table.keys()==frame.keys(),"frame keys")
    for k,row in frame.items():
        actual = table[k]
        require(("x_dev3" in actual)==("x_dev3" in row),"frame interaction column "+k)
        for field,value in row.items():
            if type(value) in (int,float):
                actual[field] = type(value)(actual[field])
        if "x_dev3" in row:
            require(abs(actual["x_dev3"]-actual["x"]*actual["dev3"])<=1e-12,"frame interaction "+k)
        equal(actual,row,"frame."+k)
    require(indexed(rows(out/"sample.csv"),"unit").keys()==frame.keys(),"sample.csv")
    mode = read(run/"manifest.json")["steps"][0]["pipeline"][0][2]
    require(mode==("all" if swap=="all" else "text"),"manifest.json dedupe")
    verify_tables(out,data,frame,mode)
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
    if "groupcheck" in flags:
        expected = groups(data)["report"]
        gc = read(out/"groupcheck.json")
        equal(gc,expected,"groupcheck")
        for app,clean in gc["clean_swap"]["products"].items():
            keys = (run/"outputs"/clean["keys"]).read_text().splitlines()
            require(keys==sorted(data.frame(flags,app)) and len(keys)==clean["n"],clean["keys"])
        if data.root==ROOT:
            require(abs(gc["leave_one_out"]["a06"]["diff"])<=1e-12,"a06 actual deletion")
    return real["inference"]["estimate"]


def bindings(root,manifest,names):
    files = indexed(read(root/manifest)["files"],"path")
    for name in names:
        require(files[name]["sha256"]==sha((root/name).read_bytes()),
                f"{root.name}/{name} support sha256 in {manifest}")


def compute():
    docs = {folder:declarations(folder) for folder in FOLDERS}
    for folder,local in docs.items():
        validate_declarations(folder,local,docs[""])
    base,second = Data(ROOT),Data(ROOT/"batch2")
    for data in (base,second):
        representatives(data.notices,"text")
    _,excluded = biased_sample(base)
    schedule = timing(base)
    manifest_terms = spec_index(read(ROOT/"specgrid.json"),read(ROOT/"attempts.json"))
    manifest_terms.update(dict.fromkeys(AUXILIARY,"x"))
    contexts = {folder:manifest_context(folder,local) for folder,local in docs.items()}
    groups_base = groups(base)
    require(all(second.panel[k]==r and second.x[k]==base.x[k] for k,r in base.panel.items()),"batch history")
    a,b = groups_base,groups(second)
    scripts = {}
    for rel,term in manifest_terms.items():
        folder = rel.rpartition("/")[0]
        manifest = read(ROOT/rel)
        validate_manifest(rel,manifest,docs[folder],contexts[folder],term)
        for row in manifest["files"]:
            if row["role"]=="script":
                key = (folder,row["path"])
                first,h = scripts.setdefault(key,(rel,row["sha256"]))
                require(h==row["sha256"],f"{rel} files {row['path']} sha256 differs from {first}")
    plan = specifications(base)
    specs = grid(base,plan)
    return dict(synthetic=True,main=a,batch2=b,track=track(base,second,a,b),timing=schedule,
                s054=dict(excluded=excluded,missing_records=base.missing),
                specs=specs,hypotheses=hypotheses(specs))


if __name__=="__main__":
    try:
        if len(sys.argv)==3 and sys.argv[1]=="--artifacts":
            run = Path(sys.argv[2])
            manifest = read(run/"manifest.json")
            require(manifest["synthetic"] is True and not manifest.get("derivation"),"baseline only")
            flags = flags_of(manifest)
            data = Data(ROOT/"batch2" if (run/"evidence/files/data/exports/2025-09.csv").is_file() else ROOT)
            artifacts(run,data,flags,manifest["target"]["term"])
            print("PASS synthetic archived run")
            sys.exit(0)
        require(sys.argv[1:] in ([],["--write"]),"arguments")
        actual = compute()
        path = ROOT/"expected.json"
        if sys.argv[1:]==["--write"]:
            path.write_text(json.dumps(actual,ensure_ascii=False,indent=2,sort_keys=True,allow_nan=False)+"\n")
        frozen = read(path)
        for field in ("undetermined","new","persistent","exited"):
            equal(frozen["track"]["dynamic"][field],actual["track"]["dynamic"][field],"group.json dynamic "+field)
        equal(frozen,actual,"expected")
        print("PASS synthetic App: 95 units, 12 single deletions checked, a06 zero, a12 not_requested, dev3 joint_only")
        print("PASS batch2, timing 192 cells, specs",actual["specs"]["counts"],"P06-L not_attempted")
    except (OSError,ValueError,KeyError,TypeError,IndexError) as e:
        sys.exit(f"FAIL {e}")
