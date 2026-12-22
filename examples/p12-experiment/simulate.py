"""Synthetic report-level simulation. No P12 runner or authorization is assumed."""
from functools import lru_cache
from decimal import Decimal
import hashlib
import math
from statistics import NormalDist, fmean, stdev
import struct

from check import require

Z = NormalDist().inv_cdf
KINDS = {"null_effect","known_effect","missing","low_quality"}


def seeds(seed, key, rep):
    name = key.encode("utf-8")
    raw = struct.pack(">QI",seed,len(name))+name+struct.pack(">Q",rep)
    return list(struct.unpack(">QQ",hashlib.sha256(b"ariadne.sim/v1\x00"+raw).digest()[:16]))


def random64(hi,lo):
    """math/rand/v2 PCG-DXSM, retaining the carry of the low limb."""
    mask = (1<<64)-1
    while True:
        low = 4865540595714422341*lo + 1442695040888963407
        hi = (2549297995355413924*lo+4865540595714422341*hi+6364136223846793005+(low>>64)) & mask
        lo = low & mask
        t = ((hi^(hi>>32))*0xda942042e4dd58b5)&mask
        yield ((t^(t>>48))*(lo|1))&mask


@lru_cache(maxsize=256)
def interval(k,n):
    require(0<=k<=n and n>0,"simulation.json binomial denominator")
    def bound(x):
        if x==0:
            return 0.
        # Invert P(X >= x) using the probability mass at x and adjacent ratios.
        left,right = 0.,x/n
        logc = math.lgamma(n+1)-math.lgamma(x+1)-math.lgamma(n-x+1)
        for _ in range(44):
            p = (left+right)/2
            mass = math.exp(logc+x*math.log(p)+(n-x)*math.log1p(-p))
            tail = mass
            for j in range(x,n):
                mass *= (n-j)*p/((j+1)*(1-p))
                tail += mass
                if tail>.005 or mass<1e-18:
                    break
            if tail>.005:
                right = p
            else:
                left = p
        return (left+right)/2
    return [bound(k),1-bound(n-k)]


@lru_cache(maxsize=512)
def critical(alpha,df):
    """Upper tail t quantile by inversion of the regularized incomplete beta."""
    if df=="normal":
        return Z(1-alpha)
    require(0<alpha<1 and df>0,"simulation.json alpha/df domain")
    if alpha>=.5:
        return -critical(1-alpha,df) if alpha>.5 else 0.
    def beta(a,b,x):
        if x>(a+1)/(a+b+2):
            return 1-beta(b,a,1-x)
        if not x:
            return 0.
        def safe(x):
            return x if abs(x)>1e-290 else 1e-290
        c,d = 1.,1/safe(1-(a+b)*x/(a+1))
        value = d
        for i in range(1,501):
            z = a+2*i
            for coef in (i*(b-i)*x/((z-1)*z),-(a+i)*(a+b+i)*x/(z*(z+1))):
                d = 1/safe(1+coef*d)
                c = safe(1+coef/c)
                value *= c*d
            if abs(c*d-1)<1e-14:
                return value*math.exp(math.lgamma(a+b)-math.lgamma(a)-math.lgamma(b)
                                      +a*math.log(x)+b*math.log1p(-x))/a
        raise ValueError("simulation.json df beta convergence")
    def tail(t):
        return beta(df/2,.5,df/(df+t*t))/2
    left,right = 0.,1.
    while tail(right)>alpha:
        right *= 2
    for _ in range(65):
        mid = (left+right)/2
        if tail(mid)>alpha:
            left = mid
        else:
            right = mid
    return right


def classify(value,se,alpha,limits,df="normal",direction="two_sided"):
    value,se,alpha = float(value),float(se),float(alpha)
    df = df if df=="normal" else float(df)
    require(0<alpha<1 and se>0 and direction in ("two_sided","positive","negative","zero"),
            "trials.json direction alpha se")
    if limits:
        lo,hi = map(float,limits)
        require(lo<hi,"trials.json equivalence limits")
        z = critical(alpha,df)
        if value-lo>=z*se and hi-value>=z*se:
            return "0"
    if direction in ("positive","negative"):
        sign = 1 if direction=="positive" else -1
        return ("+" if sign==1 else "-") if sign*value>=critical(alpha,df)*se else "?"
    return ("+" if value>0 else "-") if abs(value)>=critical(alpha/2,df)*se else "?"


def rejected(value,se,alpha,primary,df="normal"):
    eq = primary["test"]=="equivalence"
    result = classify(value,se,alpha,primary["equivalence"] if eq else None,df,
                      "two_sided" if primary["sides"]==2 else primary["direction"])
    return result=="0" if eq else result in ("+","-")


def check_plan(plan,path="simulation.json"):
    """Types, ranges and denominators of a plan, before any arithmetic uses them."""
    def need(row,name,ok,kinds=(int,float,Decimal)):
        x = row.get(name) if isinstance(row,dict) else None
        require(type(x) in kinds and math.isfinite(x) and ok(x),path+" "+name+" domain")
    def share(x):
        return 0<x<1
    for name in ("alpha","ci_level","discriminate_min"):
        need(plan,name,share)
    need(plan,"seed",lambda x:0<=x<2**64,(int,))
    precision,params,caps = plan.get("precision"),(plan.get("generator") or {}).get("params"),plan.get("caps")
    need(precision,"mc_se_power",share)
    need(precision,"max_invalid_share",lambda x:0<=x<=1)
    for row,names in ((precision,"min_valid"),(params,"teams members"),(caps,"reps minutes")):
        for name in names.split():
            need(row,name,lambda x:x>0,(int,))
    need(caps,"cost_micros",lambda x:x>=0,(int,))
    for name in ("noise","team_effect","tail_z"):
        need(params,name,lambda x:x>=0)
    need(params,"tail",lambda x:0<=x<=1)
    for row in plan["scenarios"]:
        need(row["params"],"effect",lambda x:True)
        need(dict(dict(missing=0),**row["params"]),"missing",lambda x:0<=x<1)
        ratio = row["params"].get("ratio",[1])
        require(isinstance(ratio,list) and ratio and all(type(x) is int and x>0 for x in ratio),path+" ratio domain")


def admissible(rows, primary):
    for r in rows:
        if r["expected"]["mode"]!="estimates":
            threshold = r["expected"].get("min_share")
            if type(threshold) not in (int,float,Decimal) or not math.isfinite(threshold) or not 0<threshold<=1:
                return False
    if any(type(r["gate"]) is not bool or r["expected"]["mode"] not in ("estimates","biased","flags","fails")
           or (r["expected"]["mode"]=="fails" and Decimal(str(r["expected"].get("min_share")))!=Decimal(".99"))
           for r in rows):
        return False
    gates = {r["kind"] for r in rows if r["gate"] and r["expected"]["mode"]=="estimates"}
    if not {"null_effect","known_effect"}<=gates:
        return False
    nulls = set()
    for r in rows:
        k,mode = r["kind"],r["expected"]["mode"]
        eq = primary["test"]=="equivalence"
        if k in ("null_effect","known_effect"):
            if mode!="estimates" or r["truth"]!=r["params"]["effect"]:
                return False
            if k=="null_effect":
                if r["truth"] not in (primary["equivalence"] if eq else [0]):
                    return False
                if r["gate"]:
                    nulls.add(r["truth"])
            elif (r["truth"]==0)!=eq:
                return False
        if k=="missing" and mode not in ("estimates","biased","flags"):
            return False
        if k=="low_quality" and mode not in ("fails","flags","biased"):
            return False
    return nulls==(set(primary["equivalence"]) if primary["test"]=="equivalence" else {0})


def can_resume(first,next_plan):
    def comparable(p):
        return dict(p,precision={k:v for k,v in p["precision"].items() if k!="mc_se_power"},caps={})
    return comparable(first)==comparable(next_plan)


def overall(rows,statuses,interrupted=False):
    require(rows and len(rows)==len(statuses) and len({r["id"] for r in rows})==len(rows),
            "simulation.json scenarios coverage")
    gates = [(r["kind"],s) for r,s in zip(rows,statuses) if r["gate"]]
    if any(s=="fail" for _,s in gates):
        return "fail"
    if interrupted or not KINDS<={k for k,_ in gates} or any(s!="pass" for _,s in gates):
        return "inconclusive"
    return "pass"


def stop(plan,mode,m,r,x):
    prec = plan["precision"]
    if mode!="estimates":
        if m>=600:
            return "fixed"
    elif not r and m>=1000:
        return "invalid"
    elif r>=max(400,prec["min_valid"]):
        p = (x+1)/(r+2)
        if math.sqrt(p*(1-p)/(r+2))<=float(prec["mc_se_power"]):
            return "precision"
    if m+200>min(5000,plan["caps"]["reps"]):
        return "cap"
    return None


def valid(row,level):
    df = row.get("df")
    def numeric(x):
        return type(x) in (int,float,Decimal) and math.isfinite(x)
    bounds = row.get("ci")
    return (isinstance(bounds,list) and len(bounds)==2 and all(map(numeric,bounds)) and
            bounds[0]<=bounds[1] and "error" not in row and numeric(row.get("level")) and float(row["level"])==float(level) and
            (df=="normal" or numeric(df) and df>0) and
            all(numeric(row.get(k)) for k in ("estimate","se")) and row["se"]>0)


def meets(s,plan,primary,n,count,covered,bias,error):
    """The pass rule for estimates and its 99% interval, whoever computed the counts."""
    alpha,level = float(plan["alpha"]),float(plan["ci_level"])
    if s["kind"]=="null_effect":
        bounds = interval(count,n)
        return bounds[0]<=alpha and (primary["test"]=="equivalence" or alpha<=bounds[1]),bounds
    bounds = interval(covered,n)
    return bounds[0]<=level<=bounds[1] and abs(bias)<=3*error,bounds


def credible(s,plan,primary,r,path):
    """Refuse a pass that its own counts, stopping point or statistics contradict."""
    m,n,mode = r["executed"],r["valid"],s["expected"]["mode"]
    require(type(m) is int and type(n) is int and 0<=n<=m and m>0 and m%200==0 and
            r.get("invalid",m-n)==m-n,path+"invalid counts")
    def numeric(*names):
        for name in names:
            require(type(r[name]) in (int,float,Decimal) and math.isfinite(r[name]),path+name)
    if mode!="estimates":
        require(m==600 and r["stop"]=="fixed",path+"stop fixed")
        if "share" in r:
            numeric("share")
            require(interval(round(float(r["share"])*m),m)[0]>=float(s["expected"]["min_share"]),path+"min_share")
        return
    require((m-n)/m<=float(plan["precision"]["max_invalid_share"]),path+"invalid share")
    require(type(r["rate"]) in (int,float,Decimal) and 0<=r["rate"]<=1,path+"power")
    rate = float(r["rate"])
    require(r["stop"]==stop(plan,mode,m,n,rate*n)=="precision",path+"stop precision at "+str(m))
    from check import same
    same(math.sqrt(rate*(1-rate)/n),r["mc_se"],path+"power mc_se")
    if s["kind"]=="null_effect":
        require(meets(s,plan,primary,n,round(rate*n),None,None,None)[0],path+"power")
    elif "coverage" in r:
        numeric("coverage","bias","bias_se")
        require(0<=r["coverage"]<=1 and meets(s,plan,primary,n,None,round(float(r["coverage"])*n),
                float(r["bias"]),float(r["bias_se"]))[0],path+"coverage bias")


def verdict(s,plan,reports,primary=None):
    exp = s["expected"]
    mode = exp["mode"]
    alpha,level = float(plan["alpha"]),float(plan["ci_level"])
    usable = [r for r in reports if valid(r,level)]
    n,m = len(usable),len(reports)
    truth = float(s["truth"])
    require(m<=min(plan["caps"]["reps"],5000),"simulation.json caps.reps exceeded")
    result = dict(executed=m,valid=n,invalid=m-n)
    # Reconstruct the first stopping point, including an unaffordable first batch.
    finish = stop(plan,mode,0,0,0)
    count = used = 0
    for start in range(0,m,200):
        require(not finish,"simulation.json "+s["id"]+" 停止後追加")
        batch = reports[start:start+200]
        if len(batch)<200:
            break
        if mode=="estimates":
            for r in batch:
                if valid(r,level):
                    used += 1
                    count += rejected(r["estimate"],r["se"],alpha,primary,r["df"])
        finish = stop(plan,mode,start+200,used,count)
    if mode!="estimates":
        def matches(r):
            if mode=="fails":
                return r.get("error")==exp["class"]
            if mode=="flags":
                return exp["flag"] in r.get("flags",[])
            return valid(r,level) and (float(r["estimate"])-truth)*(1 if exp["sign"]=="positive" else -1)>0
        require(type(exp.get("min_share")) in (float,int,Decimal) and 0<exp["min_share"]<=1,
                "simulation.json min_share domain")
        require(mode!="fails" or Decimal(str(exp["min_share"]))==Decimal(".99"),
                "simulation.json fails min_share 0.99")
        count = sum(map(matches,reports))
        bounds = interval(count,m) if m else [0,1]
        threshold = float(exp["min_share"])
        status = "pass" if bounds[0]>=threshold else ("fail" if bounds[1]<threshold else "inconclusive")
        result.update(ci=bounds,share=count/m if m else None)
        if finish!="fixed":
            status = "inconclusive"
    else:
        status = "inconclusive"
        if finish=="invalid":
            status = "fail"
        elif finish=="precision":
            rate = count/n
            cover = sum(float(r["ci"][0])<=truth<=float(r["ci"][1]) for r in usable)
            estimates = [float(r["estimate"]) for r in usable]
            bias = fmean(estimates)-truth
            error = stdev(estimates)/math.sqrt(n)
            good,bounds = meets(s,plan,primary,n,count,cover,bias,error)
            if (m-n)/m>float(plan["precision"]["max_invalid_share"]):
                good = False
            status = "pass" if good else "fail"
            result.update(rate=rate,mc_se=math.sqrt(rate*(1-rate)/n),bias=bias,bias_se=error,
                          coverage=cover/n,ci=bounds)
    return dict(result,stop=finish or "interrupted",verdict=status if s["gate"] else "report_only")


@lru_cache(maxsize=128)
def ranks(seed,key,batch):
    indices = range(batch*200+1,(batch+1)*200+1)
    return {index:i for i,index in enumerate(sorted(indices,key=lambda n:next(random64(*seeds(seed,key,n)))))}


def report(plan,row,i,offset=0):
    """Stratified finite noise distribution. Replication ids determine the permutation."""
    if row["params"].get("quality",1)==0:
        return dict(error="low_quality")
    params = plan["generator"]["params"]
    rank = ranks(plan["seed"],row["id"],(i-1)//200)[i]
    tail = rank<200*float(params["tail"])
    size = float(params["tail_z"]) if tail else 1
    counts = [params["teams"]*r for r in row["params"].get("ratio",(1,1))]
    members = params["members"]*(1-float(row["params"].get("missing",0)))
    team_var = float(params["team_effect"])**2+float(params["noise"])**2/members
    se = math.sqrt(sum(team_var/k for k in counts))
    effect = float(row["params"]["effect"])+float(offset)+(1 if rank%2 else -1)*se*size
    half = Z(.5+.5*float(plan["ci_level"]))*se
    return dict(estimate=effect,se=se,n=int(sum(counts)*members),df="normal",level=float(plan["ci_level"]),ci=[effect-half,effect+half])


def distinguish(vector,data,alpha,minimum):
    """A rate exists only for a design that can tell its own mechanisms apart."""
    keys = vector["terms"]
    from design import evidence,proof
    require(proof(data)["distinguishable"],"design.json independent differs observations required")
    predictions = data["design"]["predictions"]
    independent,_ = evidence(predictions)
    info = {r.get("report_term",r["observation"]):r for r in predictions}
    require(len(info)==len(predictions),"design.json duplicate report_term")
    lookup = {r.get("report_term",r["observation"]):r["expected"] for r in independent}
    require(keys and len(set(keys))==len(keys) and set(keys)==set(lookup),
            "trials.json vector terms require all differs observations exactly once")
    require(vector["reports"] and vector["mechanism"] in lookup[keys[0]],"trials.json reports mechanism")
    models = {m:[lookup[k][m] for k in keys] for m in lookup[keys[0]]}
    right = wrong = total = 0
    for *estimates,n in vector["reports"]:
        require(len(estimates)==len(keys) and type(n) is int and n>0,"trials.json reports terms count")
        signs = [classify(x,vector["se"],info[k]["alpha"],info[k]["equivalence"],
                          direction=info[k]["direction"]) for k,x in zip(keys,estimates)]
        match = [m for m,t in models.items() if t==signs]
        total += n
        if len(match)==1:
            if match[0]==vector["mechanism"]:
                right += n
            else:
                wrong += n
    bounds = interval(right,total)
    return dict(valid=total,right=right,wrong=wrong,undecided=total-right-wrong,rate=right/total,
                ci=bounds,threshold="above" if bounds[0]>minimum else ("below" if bounds[1]<minimum else "undecided"))


def cells(conditions,vector,data,alpha,minimum):
    """Compressed observations, with both mechanisms represented per condition."""
    results = []
    for c in conditions:
        for mechanism in data["design"]["predictions"][0]["expected"]:
            rows = []
            for *measurements,n in c["reports"]:
                if mechanism!=vector["mechanism"]:
                    measurements = [-x for x in measurements]
                rows.append(measurements+[n])
            case = dict(vector,condition=c["id"],mechanism=mechanism,reports=rows)
            results.append(dict(condition=c["id"],mechanism=mechanism,**distinguish(case,data,alpha,minimum)))
    return results


def run_scenarios(plan,primary):
    rows = plan["scenarios"]
    check_plan(plan)
    require(admissible(rows,primary),"simulation.json scenarios gate mode truth or fails min_share")
    require(len({r["id"] for r in rows})==len(rows),"simulation.json scenarios duplicate id")
    results,reports = {},{}
    for row in rows:
        stream = reports[row["id"]] = []
        mode = row["expected"]["mode"]
        count = n = 0
        while not stop(plan,mode,len(stream),n,count):
            start = len(stream)+1
            batch = [report(plan,row,i) for i in range(start,start+200)]
            stream.extend(batch)
            for r in batch:
                if valid(r,plan["ci_level"]):
                    n += 1
                    count += rejected(r["estimate"],r["se"],plan["alpha"],primary,r["df"])
        results[row["id"]] = verdict(row,plan,stream,primary)
    return results,reports


def verify_summary(summary,results,plan,name,data=None):
    from check import same
    require(data is not None,name+".json cells missing design and trial evidence")
    check_plan(plan,name+".json plan")
    primary = data[plan["analysis"]["id"]]["primary"]
    rows = plan["scenarios"]
    projection = []
    for s in rows:
        r = results[s["id"]]
        if r["verdict"]=="pass":
            credible(s,plan,primary,r,name+".json "+s["id"]+" ")
        projection.append(dict(id=s["id"],kind=s["kind"],stop=r["stop"],valid=r["valid"],reps=r["executed"],power=r.get("rate"),
                               mc_se=r.get("mc_se"),verdict=r["verdict"]))
    for row,observed in zip(projection,summary["scenarios"]):
        if row["verdict"]!=observed.get("verdict"):
            raise ValueError(name+".json scenarios "+row["id"]+" verdict expected "+row["verdict"])
    same(projection,summary["scenarios"],name+".json scenarios")
    trial = data["trials"]
    expected = cells(trial["conditions"],trial["vector"],data,
                     float(plan["alpha"]),float(plan["discriminate_min"]))
    same(expected,summary["cells"],name+".json cells")
    same(overall(rows,[r["verdict"] for r in projection]),summary["verdict"],name+".json verdict")


def evaluate(data):
    plan,tests = data["simulation"],data["trials"]
    primary = data["analysis"]["primary"]
    rows = plan["scenarios"]
    results,reports = run_scenarios(plan,primary)
    verify_summary(data["simulation_result"],results,plan,"simulation_result",data)
    alternate,_ = run_scenarios(data["alt_plan"],data["alternative"]["primary"])
    verify_summary(data["alt_result"],alternate,data["alt_plan"],"alt_result",data)
    status = [r["verdict"] for r in results.values()]
    known = next(r for r in rows if r["kind"]=="known_effect")
    bad = next(r for r in rows if r["kind"]=="low_quality")
    wrong = dict(known,id=known["id"]+"-inflated")
    inflated = verdict(wrong,plan,[report(plan,wrong,i,tests["bad_script"]["offset"]) for i in range(1,401)],primary)
    output = dict(results=results,total=overall(rows,status),mixed=overall(rows+[wrong],status+[inflated["verdict"]]),
                  overestimate=inflated,seeds=[seeds(plan["seed"],k,n) for k,n in tests["controls"]])
    failed_only = [dict(r,expected=bad["expected"]) for r in rows]
    output["all_fails"] = "valid" if admissible(failed_only,primary) else "invalid"
    subset = [r for r in rows if r["kind"]!=tests["omitted"]]
    output["uncovered"] = overall(subset,[results[r["id"]]["verdict"] for r in subset])
    for n in tests["deepen"]:
        v = verdict(bad,plan,reports[bad["id"]][:n])
        output["low"+str(n)] = dict(verdict=v["verdict"],lower=v["ci"][0])
    alpha = float(plan["alpha"])
    neg,eq = tests["negative"],tests["equivalence"]
    output["negative"] = rejected(neg["estimate"],neg["se"],alpha,dict(primary,sides=1,direction="negative"))
    output["equivalence"] = classify(float(eq["estimate"]),float(eq["se"]),alpha,eq["limits"])
    output["vector"] = distinguish(tests["vector"],data,alpha,float(plan["discriminate_min"]))
    output["cells"] = cells(tests["conditions"],tests["vector"],data,alpha,
                            float(plan["discriminate_min"]))
    output["short_reps"] = len(reports[known["id"]][:tests["short"]])
    output["short"] = verdict(known,plan,reports[known["id"]][:tests["short"]],primary)["verdict"]
    eq_primary = dict(primary,test="equivalence",equivalence=eq["limits"],direction="zero")
    limits = [dict(rows[0],id="null"+str(i),params=dict(effect=v),truth=v)
              for i,v in enumerate(eq["nulls"])]
    require(admissible(limits+[dict(known,params=dict(effect=eq["power"]),truth=eq["power"])],eq_primary),
            "trials.json equivalence null boundaries and power")
    equivalence_rows = limits+[dict(known,params=dict(effect=eq["power"]),truth=eq["power"])]
    # Independent narrow-SE reports test the two size boundaries and power at zero.
    output["equivalence_rates"] = []
    for row in equivalence_rows:
        trial = []
        for i in range(400):
            z = (2.5 if i<20 else 1)*(-1 if i%2 else 1)
            x = float(row["truth"])+z*float(eq["se"])
            h = Z(.5+float(plan["ci_level"])/2)*float(eq["se"])
            trial.append(dict(estimate=x,se=eq["se"],level=plan["ci_level"],ci=[x-h,x+h],df="normal"))
        decision = verdict(row,plan,trial,eq_primary)
        require(decision["verdict"]=="pass","trials.json equivalence boundary or power")
        output["equivalence_rates"].append(decision["rate"])
    t = tests["interrupted"]
    previous = dict(plan,caps=dict(plan["caps"],reps=tests["short"]))
    require(can_resume(previous,plan),"trials.json interrupted incompatible plan")
    cache = {i:report(plan,known,i) for i in t["completed"]}
    missing = set(range(1,t["through"]+1))-cache.keys()
    for i in sorted(missing,reverse=True):
        cache[i] = report(plan,known,i)
    output.update(added=len(missing),resumed=[cache[i] for i in sorted(cache)]==reports[known["id"]])
    v = verdict(known,dict(plan,caps=dict(plan["caps"],reps=1000)),[dict(error="missing")]*1000,primary)
    output["no_valid"] = dict(verdict=v["verdict"],executed=v["executed"])
    return output
