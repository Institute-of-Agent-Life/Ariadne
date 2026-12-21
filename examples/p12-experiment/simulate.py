"""Synthetic report-level simulation. No P12 runner or authorization is assumed."""
from functools import lru_cache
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


def classify(value,se,alpha,limits):
    if limits:
        lo,hi = map(float,limits)
        z = Z(1-alpha)
        if value-lo>=z*se and hi-value>=z*se:
            return "0"
    return ("+" if value>0 else "-") if abs(value)>=Z(1-alpha/2)*se else "?"


def rejected(value,se,alpha,primary):
    if primary["test"]=="equivalence":
        return classify(value,se,alpha,primary["equivalence"])=="0"
    if primary["sides"]==2:
        return abs(value/se)>=Z(1-alpha/2)
    return value/se*(1 if primary["direction"]=="positive" else -1)>=Z(1-alpha)


def admissible(rows, primary):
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
    if m>=min(5000,plan["caps"]["reps"]):
        return "cap"
    return None


def valid(row,level):
    df = row.get("df")
    return ("error" not in row and row.get("level")==level and
            (df=="normal" or type(df) in (float,int) and df>0) and
            all(math.isfinite(row.get(k,math.nan)) for k in ("estimate","se")) and row["se"]>0)


def verdict(s,plan,reports,primary=None):
    exp = s["expected"]
    mode = exp["mode"]
    alpha,level = float(plan["alpha"]),float(plan["ci_level"])
    usable = [r for r in reports if valid(r,level)]
    n,m = len(usable),len(reports)
    truth = s["truth"]
    result = dict(executed=m,valid=n,invalid=m-n)
    if mode!="estimates":
        def matches(r):
            if mode=="fails":
                return r.get("error")==exp["class"]
            if mode=="flags":
                return exp["flag"] in r.get("flags",[])
            return valid(r,level) and (r["estimate"]-truth)*(1 if exp["sign"]=="positive" else -1)>0
        count = sum(map(matches,reports))
        bounds = interval(count,m) if m else [0,1]
        threshold = float(exp["min_share"])
        status = "pass" if bounds[0]>=threshold else ("fail" if bounds[1]<threshold else "inconclusive")
        result.update(ci=bounds,share=count/m if m else None)
        finish = stop(plan,mode,m,n,0)
        if finish!="fixed" or m<plan["precision"]["min_valid"]:
            status = "inconclusive"
    else:
        count = sum(rejected(r["estimate"],r["se"],alpha,primary) for r in usable)
        finish = stop(plan,mode,m,n,count)
        status = "inconclusive"
        if finish=="invalid":
            status = "fail"
        elif n>=plan["precision"]["min_valid"]:
            rate = count/n
            cover = sum(r["ci"][0]<=truth<=r["ci"][1] for r in usable)
            estimates = [r["estimate"] for r in usable]
            bias = fmean(estimates)-truth
            error = stdev(estimates)/math.sqrt(n)
            if s["kind"]=="null_effect":
                bounds = interval(count,n)
                good = bounds[0]<=alpha and (primary["test"]=="equivalence" or alpha<=bounds[1])
            else:
                bounds = interval(cover,n)
                good = bounds[0]<=level<=bounds[1] and abs(bias)<=3*error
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
    effect = row["params"]["effect"]+offset+(1 if rank%2 else -1)*se*size
    half = Z(.5+.5*float(plan["ci_level"]))*se
    return dict(estimate=effect,se=se,n=int(sum(counts)*members),df="normal",level=float(plan["ci_level"]),ci=[effect-half,effect+half])


def distinguish(vector,predictions,alpha,minimum):
    keys = vector["terms"]
    lookup = {r["observation"]:r["expected"] for r in predictions}
    models = {m:[lookup[k][m] for k in keys] for m in lookup[keys[0]]}
    right = wrong = total = 0
    for *estimates,n in vector["reports"]:
        signs = [classify(x,float(vector["se"]),alpha,None) for x in estimates]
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


def cells(conditions,vector,predictions,alpha,minimum):
    """Compressed observations, with both mechanisms represented per condition."""
    results = []
    for c in conditions:
        for mechanism in predictions[0]["expected"]:
            rows = []
            for *measurements,n in c["reports"]:
                if mechanism!=vector["mechanism"]:
                    measurements = [-x for x in measurements]
                rows.append(measurements+[n])
            case = dict(vector,condition=c["id"],mechanism=mechanism,reports=rows)
            results.append(distinguish(case,predictions,alpha,minimum))
    return results


def run_scenarios(plan,primary):
    rows = plan["scenarios"]
    require(admissible(rows,primary),"simulation.json scenarios gate mode or truth")
    results = {}
    reports = {}
    for row in rows:
        stream = reports[row["id"]] = []
        while True:
            stream.extend(report(plan,row,i) for i in range(len(stream)+1,len(stream)+201))
            stats = verdict(row,plan,stream,primary)
            if stats["stop"]!="interrupted":
                break
        results[row["id"]] = stats
    return results,reports


def verify_summary(summary,results,plan,name):
    from check import same
    rows = plan["scenarios"]
    projection = []
    for s in rows:
        r = results[s["id"]]
        projection.append(dict(id=s["id"],valid=r["valid"],reps=r["executed"],power=r.get("rate"),
                               mc_se=r.get("mc_se"),verdict=r["verdict"]))
    same(projection,summary["scenarios"],name+".json scenarios")
    same(overall(rows,[r["verdict"] for r in projection]),summary["verdict"],name+".json verdict")


def evaluate(data):
    plan,tests = data["simulation"],data["trials"]
    primary = data["analysis"]["primary"]
    rows = plan["scenarios"]
    results,reports = run_scenarios(plan,primary)
    verify_summary(data["simulation_result"],results,plan,"simulation_result")
    alternate,_ = run_scenarios(data["alt_plan"],data["alternative"]["primary"])
    verify_summary(data["alt_result"],alternate,data["alt_plan"],"alt_result")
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
    output["vector"] = distinguish(tests["vector"],data["design"]["predictions"],alpha,float(plan["discriminate_min"]))
    output["cells"] = cells(tests["conditions"],tests["vector"],data["design"]["predictions"],alpha,
                            float(plan["discriminate_min"]))
    output["short"] = verdict(known,plan,reports[known["id"]][:tests["short"]],primary)["verdict"]
    eq_primary = dict(primary,test="equivalence",equivalence=eq["limits"],direction="zero")
    limits = [dict(rows[0],id="null"+str(i),params=dict(effect=v),truth=v)
              for i,v in enumerate(eq["nulls"])]
    require(admissible(limits+[dict(known,params=dict(effect=eq["power"]),truth=eq["power"])],eq_primary),
            "trials.json equivalence null boundaries and power")
    t = tests["interrupted"]
    previous = dict(plan,caps=dict(plan["caps"],reps=tests["short"]))
    require(can_resume(previous,plan),"trials.json interrupted incompatible plan")
    cache = {i:report(plan,known,i) for i in t["completed"]}
    missing = set(range(1,t["through"]+1))-cache.keys()
    for i in sorted(missing,reverse=True):
        cache[i] = report(plan,known,i)
    output.update(added=len(missing),resumed=[cache[i] for i in sorted(cache)]==reports[known["id"]])
    v = verdict(known,plan,[dict(error="missing")]*1000,primary)
    output["no_valid"] = dict(verdict=v["verdict"],executed=v["executed"])
    return output
