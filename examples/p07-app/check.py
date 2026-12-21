"""Independent synthetic P07 oracle. Reads only data and declarations."""
import calendar
import csv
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


def flip(a,b):
    def signature(cell):
        lo,hi = cell["ci"]
        return (cell["estimate"]>0)-(cell["estimate"]<0),lo<=0<=hi
    return signature(a)!=signature(b)


def groups(data):
    spec = data.model["groupchecks"]["main"]
    require(spec["loo"]==APPS[:-1],"a12 not_requested")
    require(spec["clean"]==dict(lever="dedupe",value="all"),"dedupe")
    equal(spec["joint_limit"],4,"joint_limit")
    require([g["id"] for g in spec["joint"]]==["dev1","dev2","dev3","dev4","review"],"joint definitions")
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
            require(basis["researcher"]["reason"].strip() and basis["researcher"]["products"]==["a01","a03"],"review basis")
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
    def select(data, metrics):
        result,missing,failed = set(),{},{}
        for app,cell in metrics["report"]["leave_one_out"].items():
            for test in rule["dynamic"]["all"]:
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
            if app not in failed and app not in missing:
                result.add(app)
        return result,missing,failed
    original = set(rule["fixed"])
    require(select(first,a)[0]==original,"dynamic origin")
    current,missing,failed = select(second,b)
    present = set(b["report"]["leave_one_out"])
    fixed = dict(persistent=sorted(original&present),new=[],exited={k:"absent_from_sample" for k in original-present})
    dynamic = dict(persistent=sorted(original&current),new=sorted(current-original),undetermined=missing,
                   exited={k:failed.get(k,dict(reason="absent_from_sample")) for k in original-current-missing.keys()})
    require(fixed["persistent"]==["a01","a07","a08"] and dynamic["persistent"]==["a07","a08"],"persistent")
    require("a12" not in failed and missing=={"a12":"leave_one_out.diff"},"undetermined")
    require(dynamic["new"]==["a03"],"dynamic new")
    return dict(fixed=fixed,dynamic=dynamic)


def timing(data):
    config = read(ROOT/"timing.json")
    equal(config["window"],dict(pre=2,post=2),"window")
    equal(config["month_end_days"],3,"month_end_days")
    events = indexed(rows(data.root/config["events"]["path"]),"notice_id")
    require(set(events)=={k for k,v in data.notices.items() if v["label"]=="1"},"events")
    out = {}
    for assignment in ("current","next"):
        counts,ambiguous = Counter(),set()
        for key,row in events.items():
            day = date.fromisoformat(row["notice_date"])
            app,m = row["app"],day.month
            require(day.isoformat()==row["notice_date"] and data.notices[key]["unit"]==f"{app}-2025-{m:02}","event month")
            if calendar.monthrange(day.year,m)[1]-day.day<config["month_end_days"]:
                ambiguous.update([(app,m),(app,m+1)])
                if assignment=="next":
                    m += 1
            counts[app,m] += 1
        require(ambiguous=={("a01",1),("a01",2)} and max(counts.values())>=2,"month end / duplicate")
        require(set(APPS)-{a for a,_ in counts}=={"a06","a12"},"never treated")
        def unit(a,m):
            return f"{a}-2025-{m:02}"
        cells,support = {},{}
        for a in APPS:
            for m in range(1,9):
                offsets = [m-e for p,e in counts if p==a and abs(m-e)<=2]
                flags = dict(treated=0 in offsets,pre=any(d<0 for d in offsets),post=any(d>0 for d in offsets),
                             cross_exposed=len(offsets)>1,ambiguous=(a,m) in ambiguous,missing=unit(a,m) not in data.panel)
                cells[unit(a,m)] = [k for k,v in flags.items() if v]
        for (a,m),count in sorted(counts.items()):
            window = range(m-2,m+3)
            controls = [q for q in APPS if q!=a and all(cells.get(unit(q,k))==[] for k in window)]
            support[unit(a,m)] = dict(count=count,observations=sum(unit(a,k) in data.panel for k in window),
                                      controls=controls,status="supported" if controls else "no_support")
        require(support["a05-2025-08"]["status"]=="no_support","no_support")
        require("cross_exposed" in cells["a07-2025-02"],"overlap")
        out[assignment] = dict(cells=cells,events=support)
    equal(out,read(ROOT/"timing-expected.json"),"timing")
    return out


def flags_of(manifest):
    argv = manifest["steps"][0]["pipeline"][0]
    require(argv[2]=="text" and len(argv[3:])%2==0,"argv")
    return {k[2:]:v for k,v in zip(argv[3::2],argv[4::2])}


def grid(data):
    specs = read(ROOT/"specgrid.json")
    require([s["spec_id"] for s in specs]==[f"s{i:03}" for i in range(1,101)],"100 specs")
    jobs = read(ROOT/"attempts.json")["manifests"]
    require(len(set(jobs))==len(jobs),"duplicate attempts")
    result,seen,targets,states = defaultdict(dict),set(),defaultdict(set),Counter()
    broken = indexed(rows(ROOT/"broken/data/panel.csv"),"unit")
    equal(broken,dict(data.panel,**{"a01-2025-02":dict(data.panel["a01-2025-02"],y="invalid")}),"broken input")
    for spec in specs:
        name,versions = spec["spec_id"],spec["versions"]
        require(len(versions)==(0 if name=="s100" else 2 if name=="s005" else 1),"versions "+name)
        term = spec["estimand"]["term"]
        require(spec["estimand"]["outcome"]=="y","estimand")
        previous = None
        attempts = []
        for version in versions:
            path = ROOT/version["manifest"]
            digest = sha(path.read_bytes())
            require(digest==version["manifest_sha256"] and digest not in seen, "manifest_sha256 "+name)
            require(version["supersedes"]==previous and version["reason"].strip(),"supersedes "+name)
            previous = digest
            seen.add(digest)
            m = read(path)
            flags = flags_of(m)
            input_row, = (f for f in m["files"] if f["path"]=="data/panel.csv")
            require(input_row["sha256"]==sha((path.parent/"data/panel.csv").read_bytes()),"panel binding "+name)
            terms = data.model["flags"]["--spec"][flags["spec"]]["terms"]
            require(term==m["target"]["term"] and term in terms,"target "+name)
            targets[tuple(flags.items())].add(term)
            if version["manifest"] in jobs:
                attempt = dict(manifest=version["manifest"],status="failed" if path.parent.name=="broken" else "succeeded")
                if attempt["status"]=="succeeded":
                    frame = data.frame(flags)
                    attempt.update(fit(frame,terms,term,flags["vcov"])[0],settings=flags)
                attempts.append(attempt)
        status = "not_attempted" if not attempts else attempts[-1]["status"]
        states[status] += 1
        result[term][name] = dict(status=status,attempts=attempts)
    auxiliary = {"main-r.manifest.json","python/main-python.manifest.json","batch2/main-r.manifest.json",
                 "batch2/python/main-python.manifest.json",*("retry/"+k+"/table.manifest.json" for k in ("old","crash","fixed"))}
    require(auxiliary<=set(jobs),"group/retry manifests")
    for name in auxiliary:
        src = ROOT/name
        manifest = read(src)
        if name.startswith("retry/"):
            require([step["name"] for step in manifest["steps"]]==["estimate","publish"] and
                    manifest["steps"][1]["outputs"]==["out/table.csv"],"two-step "+name)
        else:
            model = read(src.parent/"model.json")
            require(settings(model,flags_of(manifest))==dict(model["base"],groupcheck="main"),"group settings "+name)
            equal(model,dict(data.model,base=dict(data.model["base"],engine=flags_of(manifest)["engine"])),"group model")
    require(len(jobs)==50 and sum(len(s["attempts"]) for group in result.values() for s in group.values())==43,
            "spec counts / retry")
    require(set(result)=={"x","lag_x","lag_active"} and any(len(v)>1 for v in targets.values()),"three estimands")
    require(states==dict(succeeded=40,failed=2,not_attempted=58),"spec counts")
    require([r["status"] for r in result["lag_active"]["s005"]["attempts"]]==["failed","succeeded"],"retry")
    derived = read(ROOT/"derived.json")
    require(derived==dict(synthetic=True,requires="P06-L",status="not_attempted",base_manifest="s001.manifest.json",
                          changes=[dict(lever="vcov",old="iid",new="cluster_app")],expected_spec="s100",
                          expected_estimate=derived["expected_estimate"]),"P06-L")
    equal(derived["expected_estimate"],fit(data.frame(BASE),vcov="cluster_app")[0]["estimate"],"P06-L estimate")
    return dict(by_term=dict(result),counts=dict(states))


def hypotheses(specs):
    cases = read(ROOT/"hypotheses.json")
    result = {}
    for case in cases:
        name = case["id"]
        pred = case["prediction"]
        cell = specs["by_term"]["x"][case["spec"]]["attempts"][-1]
        level = .90 if cell["settings"]["vcov"]=="hc1" else .95
        try:
            registered = datetime.strptime(case["registered_at"],"%Y-%m-%dT%H:%M:%SZ")
        except (TypeError,ValueError):
            raise ValueError("UTC registered_at")
        require(registered.strftime("%Y-%m-%dT%H:%M:%SZ")==case["registered_at"],"UTC")
        lo,hi = cell["ci"]
        status = "consistent" if lo>0 else "contradicts" if hi<0 else "inconclusive"
        require(pred["direction"]==("zero" if name in ("invalid","wide") else "positive"),"prediction direction")
        if pred["direction"]=="zero":
            require(lo<0<hi,"wide interval")
            band = pred["equivalence"]
            if name=="wide":
                equal(band,dict(low=-.01,high=.01),"equivalence")
            status = "invalid" if band is None else ("consistent" if band["low"]<=lo<=hi<=band["high"]
                      else "contradicts" if lo>band["high"] or hi<band["low"] else "inconclusive")
        deviations = []
        if pred["settings"]!=settings(read(ROOT/"model.json"),cell["settings"]):
            deviations.append("settings")
        if pred["sample"]["sha256"]!=cell["sample_sha256"]:
            deviations.append("sample")
        if pred["level"]!=level:
            deviations.append("level")
        timing = "post_hoc" if registered>datetime(2025,11,1) else "ex_ante"
        require(case["timing"]==timing and case["would_change_mind"] and pred["estimand"]==dict(outcome="y",term="x"),"hypothesis")
        result[name] = [timing,status,deviations]
    equal(result,dict(positive=["ex_ante","contradicts",[]],changed=["ex_ante","contradicts",["settings","sample"]],
                      level=["ex_ante","contradicts",["settings","level"]],later=["post_hoc","contradicts",[]],
                      wide=["ex_ante","inconclusive",[]],invalid=["ex_ante","invalid",[]]),"hypotheses")
    return result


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
    require(indexed(rows(out/"sample.csv"),"unit").keys()==frame.keys(),"sample.csv")
    units = indexed(rows(out/"product_month.csv"),"unit")
    require(units.keys()==data.panel.keys(),"units")
    for k,u in units.items():
        labs = data.all[k] if swap else data.labels[k].values()
        require(u["product"]==k[:3] and u["month"]==k[4:] and int(u["in_sample"])==int(k in frame)
                and int(u["denominator"])==len(labs) and int(u["numerator"])==sum(labs),"unit "+k)
        equal(float(u["x"]),100.*sum(labs)/len(labs),"unit x "+k)
    members = indexed(rows(out/"membership.csv"),"notice_id")
    require(members.keys()==data.notices.keys(),"membership")
    seen = set()
    for nid,r in sorted(data.notices.items(),key=lambda p:int(p[1]["seq"])):
        key = r["unit"],r["text"]
        m = members[nid]
        require(m["kept"]==m["weight"]==str(int(bool(swap) or key not in seen)) and
                m["unit"]==r["unit"] and m["in_numerator"]==r["label"],"membership "+nid)
        seen.add(key)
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


def compute():
    base,second = Data(ROOT),Data(ROOT/"batch2")
    lever, = read(ROOT/"levers.json")["levers"]
    require(lever["kind"]=="enum" and lever["id"]=="dedupe" and
            {k:v["argv"] for k,v in lever["values"].items()}=={"text":"text","all":"all"},"dedupe lever")
    equal(lever["position"],2,"dedupe position")
    groups_base = groups(base)
    equal(second.model,base.model,"batch metric")
    require(all(second.panel[k]==r and second.x[k]==base.x[k] for k,r in base.panel.items()),"batch history")
    a,b = groups_base,groups(second)
    specs = grid(base)
    return dict(synthetic=True,main=a,batch2=b,track=track(base,second,a,b),timing=timing(base),
                specs=specs,hypotheses=hypotheses(specs))


if __name__=="__main__":
    try:
        if len(sys.argv)==3 and sys.argv[1]=="--artifacts":
            run = Path(sys.argv[2])
            manifest = read(run/"manifest.json")
            require(manifest["synthetic"] is True and not manifest.get("derivation"),"baseline only")
            flags = flags_of(manifest)
            require(flags.get("groupcheck")=="main","groupcheck main")
            data = Data(ROOT/"batch2" if (run/"evidence/files/data/exports/2025-09.csv").is_file() else ROOT)
            artifacts(run,data,flags,manifest["target"]["term"])
            print("PASS synthetic archived groupcheck")
            sys.exit(0)
        require(sys.argv[1:] in ([],["--write"]),"arguments")
        actual = compute()
        path = ROOT/"expected.json"
        if sys.argv[1:]==["--write"]:
            path.write_text(json.dumps(actual,ensure_ascii=False,indent=2,sort_keys=True,allow_nan=False)+"\n")
        equal(read(path),actual,"expected")
        print("PASS synthetic App: 95 units, 12 single deletions checked, a06 zero, a12 not_requested, dev3 joint_only")
        print("PASS batch2, timing 192 cells, specs",actual["specs"]["counts"],"P06-L not_attempted")
    except (OSError,ValueError,KeyError,TypeError,IndexError) as e:
        sys.exit(f"FAIL {e}")
