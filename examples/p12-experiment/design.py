"""Independent design, precision and population calculations for synthetic P12."""
from decimal import Decimal
import difflib
import itertools
import math
import re
from statistics import NormalDist

from check import require, estimate, number


def prediction(values):
    known = set(values)-{"unspecified"}
    incomplete = "unspecified" in values
    kind = "differs" if len(known)>1 else ("undetermined" if incomplete else "shared")
    labels = ["supports_neither","distinguishes","compatible_with_both"]
    return dict(kind=kind,results={x:("undetermined" if incomplete else labels[min(2,values.count(x))])
                                   for x in "+-0"})


def clusters(observations):
    require(observations and len({o.get("observation",i) for i,o in enumerate(observations)})==len(observations),
            "design.json duplicate observation")
    # Equivalence classes are transitive, even across different forms of copying.
    groups = []
    for row in observations:
        attrs = {(k,row[k]) for k in ("item","column") if row.get(k)}
        if row.get("source"):
            attrs.add(("column",row["source"]))
        if row.get("values"):
            attrs.add(("values",tuple(row["values"])))
        cluster = [row]
        for keys,members in groups[:]:
            if keys & attrs:
                groups.remove((keys,members))
                attrs |= keys
                cluster += members
        groups.append((attrs,cluster))
    def identity(row):
        return row.get("observation","").encode()
    return sorted((sorted(rows,key=identity) for _,rows in groups),key=lambda rows:identity(rows[0]))


def evidence(observations,mediators=None):
    independent = []
    for members in clusters(observations):
        r = members[0]
        if (all(m["expected"]==r["expected"] for m in members) and r.get("item") and
                prediction(list(r["expected"].values()))["kind"]=="differs"):
            independent.append(r)
    items = {r["item"] for r in independent}
    valid = len(items)>=2 and (mediators is None or len(set(mediators))==len(mediators)>=2 and set(mediators)<=items)
    return independent,valid


def distinguish(observations, passed, manipulated, separate=False,mediators=None):
    independent,valid = evidence(observations,mediators)
    kinds = [prediction(list(g[0]["expected"].values()))["kind"]
             if all(r["expected"]==g[0]["expected"] for r in g) else "undetermined"
             for g in clusters(observations)]
    return dict(kind=kinds[0] if len(kinds)==1 else "combined",
                distinguishable=passed and (manipulated or separate) and valid)


def proof(data,factors=None):
    """The one design result behind the design page and every discrimination rate."""
    d = data["design"]
    return distinguish(d["predictions"],d["discriminant"]=="pass",
                       any(f["kind"]=="manipulated" for f in (factors or d["factors"])),
                       mediators=[data[r["id"]].get("mediator") for r in d["mechanisms"]])


def groups(factors,prices,planned,remove=None):
    require(factors and len({r["node"] for r in factors})==len(factors),"design.json factors duplicate")
    axes = [r for r in factors if r["kind"]=="manipulated"]
    for f in factors:
        levels = f["levels"]
        require(levels and all(x["operation"].strip() and x["element"]==f["node"] for x in levels) and
                len({x["id"] for x in levels})==len(levels),"design.json levels duplicate or operation")
    cells = [dict(zip([a["node"] for a in axes],levels)) for levels in
             itertools.product(*([v["id"] for v in a["levels"]] for a in axes))]
    require(remove is None or remove in cells,"variants.json delete unknown cell")
    active = [c for c in cells if c!=remove]
    # Marginal means and their interaction each need every cell.
    missing = len(cells)!=len(active)
    contrasts = sorted(r["node"] for r in axes)+(["interaction"] if len(axes)>1 else [])
    return dict(groups=len(active),cost=prices["fixed_micros"]+len(active)*prices["n"]*prices["price_micros"],
                complete=not missing,planned_n=planned,lost=contrasts if missing else []),active


def material(left,right,tone):
    def counts(s):
        return [len(s),len(re.findall("[。！？]",s)),len(re.findall(r"[0-9]+",s)),
                s.count("您"),len([x for x in re.split("[。！？]",s) if x])]
    edits = [[left[a:b],right[c:d]] for op,a,b,c,d in difflib.SequenceMatcher(None,left,right).get_opcodes()
             if op!="equal"]
    delta = [y-x for x,y in zip(counts(left),counts(right))]
    return dict(diff=edits,counts=delta,unintended=any(delta) or tone in right or
                any(not (a.isdigit() and b.isdigit()) for a,b in edits))


def evaluate(data):
    d = data["design"]
    scenario = data["variants"]
    require(d["planned_n"] is None or (type(d["planned_n"]) is int and d["planned_n"]>0 and
            d.get("decision",{}).get("by")=="researcher"),"design.json planned_n researcher decision")
    original = d["factors"]
    factors = [dict(f,**scenario["change"]) if f["node"]==scenario["change"]["node"] else f for f in original]
    measured,base = groups(original,d["groups"],d["planned_n"])
    cross,cells = groups(factors,d["groups"],d["planned_n"])
    deleted,_ = groups(factors,d["groups"],d["planned_n"],scenario["delete"])
    def label(c):
        return "-".join(c[key] for key in sorted(c))
    split = {label(b):[label(c) for c in cells if b.items()<=c.items()] for b in base}
    rows = d["predictions"]
    by = {o["observation"]:o for o in rows}
    pred = {k:prediction(list(o["expected"].values())) for k,o in by.items()}
    passed = d["discriminant"]=="pass"
    manipulated = any(f["kind"]=="manipulated" for f in factors)
    mediators = [data[r["id"]]["mediator"] for r in d["mechanisms"]]
    ready = proof(data,factors)["distinguishable"]
    pred["unique"]["distinguishable"] = ready
    pred["shared"]["distinguishable"] = pred["shared"]["kind"]=="differs" and ready
    copy = distinguish([dict(r,**scenario["duplicate"]) if r["observation"]=="unique" else r
                        for r in rows],passed,manipulated,mediators=mediators)
    corr = distinguish(rows,passed,False)
    mat = data["material"]
    a,b,c = [m["text"] for m in mat["versions"]]
    tone = mat["tone"]["quote"]
    require(tone and tone in re.findall("[^。！？]+[。！？]",c),"material.json tone.quote complete sentence")
    i = d["order"].index
    return dict(pred,measured=measured,cross=cross,deleted=deleted,split=split,copy=copy,
                correlation=dict(distinguishable=corr["distinguishable"]),speed=material(a,b,tone),
                tone=material(a,c,tone),recall=i("trust")>i("present"),prompt=i("check")<i("outcome"))


def variance(k,m,var,rho):
    return var*(1+(m-1)*rho)/(k*m)


def quantile_gap(low,high):
    """Normal quantile difference of two decimals, kept positive when they nearly meet."""
    require(high>low,"power.json power must exceed alpha/sides")
    normal = NormalDist()
    def z(p):
        return normal.inv_cdf(float(p)) if p<=Decimal(".5") else -normal.inv_cdf(float(1-p))
    if high-low<low*Decimal("1e-5"):
        # Subtracting the quantiles would cancel. The slope at the midpoint does not.
        return float(high-low)/normal.pdf(z((high+low)/2))
    return z(high)-z(low)


def power(t):
    ratios = t["r"]
    for field in ("min_units","max_units","m","fixed","team","person","budget","sides"):
        if field in t:
            require(type(t[field]) is int and t[field]>=0,"power.json "+field+" integer domain")
    require(t["min_units"]>=10,"power.json min_units >= 10")
    require(t["max_units"]>0 and t["m"]>0 and t.get("sides",2) in (1,2),"power.json max_units m sides")
    for name in ("alpha","power","team_loss","person_loss","rho","variance","delta"):
        x = t[name]
        require(type(x) in (float,int,Decimal) and math.isfinite(x) and
                (0<x<1 if name in ("alpha","power") else 0<=x<1 if name.endswith("loss")
                 else 0<=x<=1 if name=="rho" else x>0),"power.json "+name+" domain")
    require(ratios and all(type(x)==int and x>0 for x in ratios) and math.gcd(*ratios)==1,
            "power.json r reduced positive ratio")
    factor = quantile_gap(Decimal(str(t["alpha"]))/t.get("sides",2),Decimal(str(t["power"])))
    m = t["m"]*(1-float(t["person_loss"]))
    weights = t.get("contrast",[1,-1])
    require(len(weights)==len(ratios) and sum(weights)==0 and any(weights),"power.json contrast")
    def delta(q):
        return factor*math.sqrt(sum(float(c)**2*variance(q*r,m,float(t["variance"]),float(t["rho"]))
                                    for c,r in zip(weights,ratios)))
    def point(q):
        sizes = [math.ceil(Decimal(q*r)/(1-Decimal(str(t["team_loss"])))) for r in ratios]
        return q,sizes,t["fixed"]+sum(sizes)*(t["team"]+t["m"]*t["person"])
    feasible = []
    for q in range(1,t["max_units"]//sum(ratios)+1):
        p = point(q)
        if sum(p[1])>t["max_units"]:
            break
        if q*min(ratios)>=t["min_units"] and q*sum(ratios)>len(ratios):
            feasible.append(p)
    formula = math.ceil((delta(1)/float(t["delta"]))**2)
    def describe(p):
        if p is None:
            return dict(feasible=False,q=None,recruit=[],cost=None,method="infeasible" if feasible else "needs_simulation",
                        minimum_cost=feasible[0][2] if feasible else None)
        return dict(feasible=True,q=p[0],recruit=p[1],cost=p[2],method="normal",detectable=delta(p[0]))
    low = feasible[0] if feasible else None
    forward = next((p for p in feasible if delta(p[0])<=float(t["delta"])),None)
    budget = t.get("budget",forward[2] if forward else -1)
    reverse = next((p for p in reversed(feasible) if p[2]<=budget),None)
    limited = t["team"]+t["person"]*t["m"]>0
    if limited and "budget" not in t and forward:
        require(forward==reverse,"power.json inverse budget")
    return dict(forward=describe(forward),reverse=describe(reverse),minimum=describe(low),
                limited=limited,formula=formula,choices=["minimum","simulation"] if low and formula<low[0] else [])


def power_cases(rows):
    t = rows["ratio"]
    v = variance(t["min_units"],t["m"],float(t["variance"]),float(t["rho"]))
    require(abs(v-.036)<1e-12,"power.json single design effect 0.036")
    return dict({key:power(t) for key,t in rows.items()},variance=v)


def decisions(records):
    out = []
    for r in records:
        if r["by"]!="researcher" or r["action"] not in ("recruit","pay"):
            continue
        require(r["action"] not in out,"launch.json duplicate action")
        out.append(r["action"])
    return out


def launch_actions(records,review,confirmed,complete):
    # Neither a readiness transition nor a review is a decision.
    for r in records:
        require(r["by"]=="researcher" and not r.get("automatic") and r["action"] in ("recruit","pay")
                and r["scope"] and r["reason"].strip() and type(r["amount_micros"]) is int
                and r["amount_micros"]>=0,"launch.json decision requires explicit researcher action")
    return decisions(records)


def align(domain,other,method,a,b):
    if not domain or not other or domain!=other:
        return None
    f = {"casefold":str.casefold,"trim":str.strip,"exact":str}[method]
    return set(map(f,a)) & set(map(f,b))


def population_rows(units,assigned,received,outcomes,excluded,missing):
    require(units and set(assigned)==set(units.values()) and received.keys()==assigned.keys(),
            "received.csv assign_unit coverage")
    require(outcomes.keys()==units.keys() and set(excluded)<=units.keys(),"formal.csv observe_unit coverage")
    require(missing in ("complete_case","impute"),"analysis.json missing")
    eligible = [k for k in units if k not in excluded]
    conform = [k for k in eligible if assigned[units[k]]==received[units[k]]]
    rows = {}
    for k,t in units.items():
        lost = outcomes[k]==""
        impute = k in eligible and lost and missing=="impute"
        include = k in eligible and (not lost or impute)
        rows[k] = dict(observe_unit=k,group=assigned[t],included=str(int(include)),
                       excluded_by="" if include else ("missing" if k in eligible else "rule"),
                       outcome_missing=str(int(lost)),imputed=str(int(impute)))
    return eligible,conform,rows


def impute(outcomes,groups,seed,draws):
    # Team-mean imputation is deterministic. Save the requested draw ids and seed.
    require(type(seed)==int and type(draws)==int and draws>0,"launch.json imputation")
    output = []
    for key,v in outcomes.items():
        if v!="":
            continue
        donors = [number(y) for k,y in outcomes.items() if y!="" and groups[k]==groups[key]]
        require(donors,"formal.csv imputation no donors "+key)
        output.extend(dict(observe_unit=key,draw=i+1,value=float(sum(donors)/len(donors))) for i in range(draws))
    return output


def compare_findings(left,right):
    dims = ("population","operation","measure","time","estimand","outcome_kind")
    differences = [k for k in dims if left[k]!=right[k]]
    return dict(comparable=not differences,differences=differences,
                notice="一項是行為，一項是意願，不構成直接矛盾" if "outcome_kind" in differences else None,
                contradiction=not differences and left["direction"]!=right["direction"])


def verify_population(expected,submitted,draws=None,config=None):
    from check import same
    same(expected,submitted,"population.csv primary_not_as_assigned")
    keys = [k for k,row in expected.items() if row["imputed"]=="1"]
    if keys or config:
        require(config and type(config.get("seed")) is int and type(config.get("draws")) is int
                and config["draws"]>0,"imputations.csv seed draws")
        targets = {(k,i+1) for k in keys for i in range(config["draws"])}
        require(isinstance(draws,list),"imputations.csv observe_unit draw coverage")
        for row in draws:
            key = (row.get("observe_unit"),row.get("draw"))
            require(type(key[1]) is int and isinstance(key[0],str) and key in targets and
                    type(row.get("value")) in (int,float,Decimal) and math.isfinite(row["value"]),
                    "imputations.csv observe_unit draw coverage "+str(key))
            targets.remove(key)
        require(not targets,"imputations.csv observe_unit draw coverage "+str(sorted(targets)))
    else:
        require(draws is None,"imputations.csv complete_case")
    return True


def sample(data,ref):
    """Assigned population of one analysis version. Returns its inputs and its rows."""
    a = data[ref["id"]]
    units = {k:r["assign_unit"] for k,r in data["units.csv"].items()}
    groups = {k:r["group"] for k,r in data[data["launch"]["assignment"]["file"]].items()}
    actual = {k:r["received"] for k,r in data["received.csv"].items()}
    y = {k:r["y"] for k,r in data["formal.csv"].items()}
    excluded = {k for rule in a["exclusions"] for k in data[rule["id"]]["excluded"]}
    source = units,groups,actual,y,excluded
    return source,population_rows(*source,a["missing"])


def included(rows):
    return sum(r["included"]=="1" for r in rows.values())


def population(data,submitted=None):
    launch,p = data["experiment"],data["pilot"]
    main = [arm["analysis"] for arm in data["protocol"]["arms"] if arm["id"]=="main"]
    require(len(main)==1,"protocol.json main analysis")
    a = data[main[0]["id"]]
    source,(itt,pp,rows) = sample(data,main[0])
    units,groups,actual,y,excluded = source
    attr = data["attrition.csv"]
    require(attr.keys()==units.keys(),"attrition.csv observe_unit coverage")
    for k,r in attr.items():
        require(r["stage"] in ("before_treatment","after_treatment","none") and
                (r["stage"]=="none")== (not r["reason"]) and (r["stage"]=="none")==bool(y.get(k)),
                "attrition.csv "+k+" stage reason / formal.csv y")
    diff = [k for k in groups if groups[k]!=actual[k]]
    from verify import utc
    for k,r in data["received.csv"].items():
        require(utc(r["at"])<=utc(data["story"]["revision"]["shown"]),"received.csv "+k+" at after reveal")
        require(actual[k] in groups.values() and (k in diff)==bool(r["reason"].strip()),"received.csv "+k+" reason/group")
    _,_,filled = population_rows(*source,"impute")
    draws = impute({k:y[k] for k in itt},units,**launch["imputation"])
    def verify(mode,submission):
        from check import same
        if mode=="complete_case":
            require("config" not in submission and "imputations" not in submission,"imputations.csv complete_case")
        expected = filled if mode=="impute" else population_rows(*source,mode)[2]
        verify_population(expected,submission["population"],submission.get("imputations"),submission.get("config"))
        if mode=="impute":
            same(launch["imputation"],submission["config"],"imputations.csv seed draws")
            indexed = {(r["observe_unit"],r["draw"]):r for r in submission["imputations"]}
            for r in draws:
                key = r["observe_unit"],r["draw"]
                same(r,indexed[key],"imputations.csv values "+str(key))
    if submitted is None:
        for mode in ("complete_case","impute"):
            verify(mode,data["submissions"][mode])
    else:
        verify(a["missing"],submitted)
    x,z = launch["swap"]
    swapped = dict(groups)
    swapped[x],swapped[z] = groups[z],groups[x]
    def accepted(candidate):
        return population_rows(units,candidate,actual,y,excluded,a["missing"])[2]==rows
    def overlap(keys):
        return align(launch["domain"],launch["domain"],data["domain"]["normalize"],units,keys)
    seen = overlap(launch["explore"])
    decisions_in = [data[ref["id"]] for ref in launch["decisions"]]
    left,right = data["alignment"]["findings"]
    def record(rows):
        return launch_actions(rows,data["launch"]["review"]["state"],True,not data["launch"]["missing"])
    def pilot_decision(researcher,intersect):
        if intersect is None:
            return "unverified"
        if intersect:
            return "overlap" if researcher else "blocked"
        return "new"
    means = {key:estimate(data[key+".csv"],data[data["launch"]["assignment"]["file"]],data["units.csv"])["estimate"]
             for key in ("formal","simulation")}
    main_analysis = dict(missing=a["missing"],included=included(rows),
                         imputed=[k for k,r in rows.items() if r["imputed"]=="1"])
    return dict(main_analysis=main_analysis,estimates=means,authorized_overlap=pilot_decision(True,overlap(p["keys"])),
                unaligned=pilot_decision(False,align(launch["domain"],"foreign",data["domain"]["normalize"],units,p["keys"])),
                draws=draws,n_assign=len(groups),n_observe=len(units),itt=itt,per_protocol=pp,complete=[k for k in itt if y[k]!=""],
                imputed=[k for k,r in filled.items() if r["imputed"]=="1"],
                ignored=[x for x in diff if x==launch["submitted_exclusion"]],deviations=diff,
                primary_received=accepted(actual),swapped=accepted(swapped),
                **compare_findings(left,right),
                pilot="redo_material" if p["issue"]=="comprehension" else "redo_measure",
                exploration="unverified" if seen is None else ("overlap" if seen else "new"),
                automatic=record([]),assistant=decisions([dict(r,by="assistant") for r in decisions_in]),
                single=record(decisions_in[:1]),both=record(decisions_in))
