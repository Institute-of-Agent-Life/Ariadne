"""Synthetic P12 oracle. No generator, trial program or tests are executed here."""
import csv
from decimal import Decimal
from hashlib import sha256
import io
import json
import math
from pathlib import Path
import re
import sys

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))


def require(ok, rule):
    if not ok:
        raise ValueError(rule)


def number(text):
    require(isinstance(text,str) and re.fullmatch(r"[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[Ee][+-]?[0-9]+)?",text),
            "decimal token "+str(text))
    value = Decimal(text)
    require(value.is_finite() and math.isfinite(float(value)), "non-finite decimal")
    return value


def unique(pairs):
    result = {}
    for k,v in pairs:
        require(k not in result, "duplicate key "+k)
        result[k] = v
    return result


def decode(raw):
    return json.loads(raw,object_pairs_hook=unique,parse_float=number,parse_constant=number)


def csv_rows(raw):
    rows = list(csv.reader(io.StringIO(raw.decode()), strict=True))
    require(len(rows)>1 and rows[0] and len(set(rows[0]))==len(rows[0]),"CSV empty or duplicate header")
    result = {}
    for i,row in enumerate(rows[1:],2):
        require(len(row)==len(rows[0]),"CSV width row "+str(i))
        require(row[0] and row[0] not in result, "CSV duplicate key "+row[0])
        result[row[0]] = dict(zip(rows[0],row))
    return result


def csv_read(file):
    return csv_rows(file.read_bytes())


def same(a,b,path):
    if isinstance(a,dict):
        require(isinstance(b,dict),path+" object")
        require(a.keys()==b.keys(),path+" keys "+str(sorted(a.keys() ^ b.keys())))
        for k,v in a.items():
            same(v,b[k],path+"."+k)
    elif isinstance(a,list):
        require(isinstance(b,list) and len(a)==len(b),path+" list length")
        for i,v in enumerate(a):
            same(v,b[i],path+"."+str(i))
    elif type(a) in (float,Decimal):
        require(type(b) in (int,float,Decimal) and
                abs(Decimal(str(a))-Decimal(str(b)))<=Decimal("1e-10"),path+" calculated value")
    else:
        require(type(a)==type(b) and a==b,path+" expected "+str(a))


def estimate(data,assignment,units):
    require(data and data.keys()==units.keys(),"input.csv observe_unit mapping")
    values = {team:[] for team in assignment}
    population,keys = {},[]
    for key,member in units.items():
        team = member["assign_unit"]
        missing = not data[key]["y"]
        if not missing:
            values[team].append(number(data[key]["y"]))
            keys.append(key)
        population[key] = dict(observe_unit=key,group=assignment[team]["group"],included=str(int(not missing)),
                               excluded_by="missing" if missing else "",outcome_missing=str(int(missing)),imputed="0")
    if not keys:
        return None
    require(all(values.values()),"input.csv empty team")
    def arm(group):
        means = [sum(v)/len(v) for t,v in values.items() if assignment[t]["group"]==group]
        n = len(means)
        require(n>=2,"assignment.csv group degrees of freedom")
        mean = sum(means)/n
        return mean,(sum(x*x for x in means)-n*mean**2)/(n*(n-1))
    a,v = arm("fast")
    b,w = arm("slow")
    return dict(keys=keys,estimate=float(a-b),se=float((v+w).sqrt()),groups=len(assignment),population=population)


def block(t):
    return "N= %d\nterm estimate se\nfast %.12g %.12g\nEND MODEL\n"%(len(t["keys"]),t["estimate"],t["se"])


def artifacts(out,truth,offset=0):
    import statistics
    import subprocess
    mean = truth["estimate"]+offset
    se = truth["se"]
    keys = truth["keys"]
    same(truth["population"],csv_read(out/"population.csv"),"population.csv")
    same({u:dict(observe_unit=u) for u in keys},csv_read(out/"sample.csv"),"sample.csv")
    version = subprocess.check_output(["/usr/bin/python3","-V"],text=True).strip().split()[1]
    half = statistics.NormalDist().inv_cdf(.975)*se
    report = dict(schema="ariadne.model-report/v1",term="fast",n=len(keys),sample="complete_case",
                  products="original",weights=None,formula=dict(outcome="y",terms=["fast"],fixed_effects=[]),
                  engine=dict(name="python",version=version,algorithm="team means",precision="double",
                              missing="listwise",defaults={}),
                  inference=dict(se_type="cluster",cluster="team",groups=truth["groups"],df="normal",
                                 level=.95,estimate=mean,se=se,ci=[mean-half,mean+half],
                                 conditions=["equal team weights"]))
    same(report,decode((out/"model.json").read_bytes()),"model.json")
    lines = (out/"estimate.txt").read_text().splitlines()
    require(len(lines)==4 and lines[:2]==["N= "+str(len(keys)),"term estimate se"] and
            lines[-1]=="END MODEL","estimate.txt block")
    terms = lines[2].split(" ")
    require(len(terms)==3 and terms[0]=="fast","estimate.txt term")
    same([mean,se],list(map(number,terms[1:])),"estimate.txt")


def inputs(root=ROOT):
    return {p.name:p.read_bytes() for p in root.iterdir() if not p.name.startswith(".")
            and p.suffix in (".csv",".json",".py") and
            (p.suffix!=".py" or p.name in ("analyze.py","inflated.py")) and p.name!="expected.json"}


def parse(raw):
    data = {}
    for name,content in raw.items():
        try:
            if name.endswith(".csv"):
                data[name] = csv_rows(content)
            elif name.endswith(".json"):
                data[name[:-5]] = decode(content)
        except (ValueError,csv.Error) as exc:
            raise ValueError(name+" "+str(exc)) from exc
    return data


def compute(raw,with_premises=True):
    from contracts import validate_inputs
    import design
    import simulate
    import verify
    data = parse(raw)
    if with_premises:
        import premises
        premises.validate(data,raw)
    validate_inputs(data,raw)
    simulation = simulate.evaluate(data)
    return dict(synthetic=True,design=design.evaluate(data),power=design.power_cases(data["power"]),
                population=design.population(data),simulation=simulation,
                visibility=verify.twins(data["twins"]),protocol=verify.workflow(data,raw,simulation))


def main():
    same(compute(inputs()),decode((ROOT/"expected.json").read_bytes()),"expected.json")
    print("PASS synthetic P12 design power population simulation visibility protocol")


if __name__ == "__main__":
    try:
        main()
    except (ValueError,OSError) as exc:
        sys.exit("FAIL "+str(exc))
