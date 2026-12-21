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


def distinguish(observations, passed, manipulated, separate=False):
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
    kinds = []
    for _,members in groups:
        vectors = {tuple(sorted(r["expected"].items())) for r in members}
        kinds.append(prediction(list(members[0]["expected"].values()))["kind"]
                     if len(vectors)==1 else "undetermined")
    return dict(kind=kinds[0] if len(kinds)==1 else "combined",
                distinguishable=passed and (manipulated or separate) and "differs" in kinds
                and len({r["item"] for r in observations if r.get("item")})>=2 and len(groups)>=2)


def groups(factors,prices,planned,remove=None):
    axes = [r for r in factors if r["kind"]=="manipulated"]
    cells = ["-".join(x) for x in itertools.product(*(r["levels"] for r in axes))]
    active = [c for c in cells if c!=remove]
    # Marginal means and their interaction each need every cell.
    missing = set(cells)-set(active)
    contrasts = [r["node"] for r in axes]+(["interaction"] if len(axes)>1 else [])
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
    original = d["factors"]
    factors = [dict(f,**d["change"]) if f["node"]==d["change"]["node"] else f for f in original]
    measured,base = groups(original,d["groups"],d["planned_n"])
    cross,cells = groups(factors,d["groups"],d["planned_n"])
    deleted,_ = groups(factors,d["groups"],d["planned_n"],d["delete"])
    split = {b:[c for c in cells if c.startswith(b+"-")] for b in base}
    rows = d["predictions"]
    by = {o["observation"]:o for o in rows}
    pred = {k:prediction(list(o["expected"].values())) for k,o in by.items()}
    passed = d["discriminant"]=="pass"
    manipulated = any(f["kind"]=="manipulated" for f in factors)
    for key in ("unique","shared"):
        subset = [by[key],by["second"]] if key=="unique" else [by[key]]
        pred[key]["distinguishable"] = distinguish(subset,passed,manipulated)["distinguishable"]
    copy = distinguish([by["shared"],dict(by["unique"],**d["duplicate"])],passed,manipulated)
    corr = distinguish(rows,passed,False)
    a,b,c = [m["text"] for m in d["materials"]]
    tone = data["material"]["tone"]["quote"]
    i = d["order"].index
    return dict(pred,measured=measured,cross=cross,deleted=deleted,split=split,copy=copy,
                correlation=dict(distinguishable=corr["distinguishable"]),speed=material(a,b,tone),
                tone=material(a,c,tone),recall=i("trust")>i("present"),prompt=i("check")<i("outcome"))


def variance(k,m,var,rho):
    return var*(1+(m-1)*rho)/(k*m)


def power(t):
    ratios = t["r"]
    require(ratios and all(type(x)==int and x>0 for x in ratios) and math.gcd(*ratios)==1,
            "power.json r reduced positive ratio")
    z = NormalDist().inv_cdf
    factor = z(1-float(t["alpha"])/t.get("sides",2))+z(float(t["power"]))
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
    if not feasible:
        return dict(feasible=False,method="needs_simulation")
    formula = math.ceil((delta(1)/float(t["delta"]))**2)
    valid = [p for p in feasible if delta(p[0])<=float(t["delta"])]
    if not valid and "budget" not in t:
        return dict(feasible=False,minimum=feasible[0][2])
    q,recruit,cost = valid[0] if valid else feasible[-1]
    affordable = [p for p in feasible if p[2]<=t.get("budget",cost)]
    if not affordable:
        return dict(feasible=False,minimum=feasible[0][2])
    reverse = affordable[-1][0]
    limited = t["team"]+t["person"]*t["m"]>0
    if limited and "budget" not in t:
        require(q==reverse and delta(reverse)<=float(t["delta"]),"power.json inverse budget")
    return dict(q=q,reverse=reverse,detectable=delta(reverse),cost=cost,limited=limited,
                recruit=recruit,formula=formula,method="needs_simulation" if formula<feasible[0][0] else "normal")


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
    if domain!=other:
        return None
    f = {"casefold":str.casefold,"trim":str.strip,"exact":str}[method]
    return set(map(f,a)) & set(map(f,b))


def population_rows(units,assigned,received,outcomes,excluded,missing):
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


def population(data):
    launch,p = data["launch"],data["pilot"]
    units = {k:r["assign_unit"] for k,r in data["units.csv"].items()}
    groups = {k:r["group"] for k,r in data["assignment.csv"].items()}
    actual = {k:r["received"] for k,r in data["received.csv"].items()}
    y = {k:r["y"] for k,r in data["formal.csv"].items()}
    diff = [k for k in groups if groups[k]!=actual[k]]
    sample = estimate(data["formal.csv"],data["assignment.csv"],data["units.csv"])
    itt,pp,rows = population_rows(units,groups,actual,y,set(),data["analysis"]["missing"])
    require(rows==sample["population"],"formal.csv primary_not_as_assigned")
    _,_,filled = population_rows(units,groups,actual,y,set(),"impute")
    x,z = launch["swap"]
    swapped = dict(groups)
    swapped[x],swapped[z] = groups[z],groups[x]
    def accepted(candidate):
        return population_rows(units,candidate,actual,y,set(),data["analysis"]["missing"])[2]==rows
    def overlap(keys):
        return align(p["formal_domain"],p["domain"],p["normalize"],units,keys)
    seen = overlap(p["explore"])
    decisions_in = launch["decisions"]
    left,right = p["findings"]
    def record(rows):
        return launch_actions(rows,launch["review"]["state"],True,not launch["missing"])
    def pilot_decision(researcher,intersect):
        if intersect is None:
            return "unverified"
        if intersect:
            return "overlap" if researcher else "blocked"
        return "new"
    return dict(authorized_overlap=pilot_decision(True,overlap(p["keys"])),
                unaligned=pilot_decision(False,align(p["formal_domain"],"foreign",p["normalize"],units,p["keys"])),
                draws=impute(y,units,**launch["imputation"]),n_assign=len(groups),n_observe=len(units),itt=itt,per_protocol=pp,complete=sample["keys"],
                imputed=[k for k,r in filled.items() if r["imputed"]=="1"],
                ignored=[x for x in diff if x==launch["submitted_exclusion"]],deviations=diff,
                primary_received=accepted(actual),swapped=accepted(swapped),
                contradiction=all(left[k]==right[k] for k in left if k!="supports"),
                pilot="redo_material" if p["issue"]=="comprehension" else "redo_measure",
                pilot_lock=pilot_decision(False,overlap(p["keys"]))!="blocked",exploration="unverified" if seen is None else ("overlap" if seen else "new"),
                automatic=record([]),assistant=decisions([dict(r,by="assistant") for r in decisions_in]),
                single=record(decisions_in[:1]),both=record(decisions_in))
