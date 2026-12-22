"""Synthetic two-arm team analysis. Same input paths for every run."""
import csv
import json
import math
import re
from pathlib import Path
import statistics
import sys


def read(name):
    with open(name+".csv", newline="") as f:
        reader = csv.DictReader(f)
        if len(set(reader.fieldnames)) != len(reader.fieldnames):
            raise ValueError(name+" duplicate header")
        rows = list(reader)
        if not rows or any(None in r or None in r.values() for r in rows):
            raise ValueError(name+" row width")
        keys = [r[reader.fieldnames[0]] for r in rows]
        if len(set(keys)) != len(keys):
            raise ValueError(name+" duplicate key")
        return rows


def emit(name, cols, rows):
    with open("out/"+name+".csv","w",newline="") as f:
        writer = csv.writer(f,lineterminator="\n")
        writer.writerow(cols.split())
        writer.writerows(rows)


def main(offset=0):
    data = {r["observe_unit"]:r["y"] for r in read("input")}
    for key,text in data.items():
        if text and (not re.fullmatch(r"[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?",text)
                     or not math.isfinite(float(text))):
            print("input.csv",key,"y invalid decimal",file=sys.stderr)
            return 6
    if not any(data.values()):
        print("low_quality: no valid responses", file=sys.stderr)
        return 7
    teams = {r["assign_unit"]:r["group"] for r in read("assignment")}
    values = {team:[] for team in teams}
    sample, population = [], []
    units = read("units")
    if data.keys()!={r["observe_unit"] for r in units} or teams.keys()!={r["assign_unit"] for r in units}:
        print("input.csv observe_unit or assignment.csv assign_unit mismatch",file=sys.stderr)
        return 6
    for r in units:
        key, team = r["observe_unit"], r["assign_unit"]
        missing = data[key]==""
        population.append([key,teams[team],int(not missing),"missing" if missing else "",int(missing),0])
        if not missing:
            values[team].append(float(data[key]))
            sample.append([key])
    arms = [[statistics.mean(values[t]) for t in teams if teams[t]==g] for g in ("fast","slow")]
    effect = statistics.mean(arms[0])-statistics.mean(arms[1])+offset
    se = math.sqrt(sum(statistics.variance(a)/len(a) for a in arms))
    n = len(sample)
    Path("out").mkdir(exist_ok=True)
    emit("sample","observe_unit",sample)
    emit("population","observe_unit group included excluded_by outcome_missing imputed",population)
    report = dict(schema="ariadne.model-report/v1",term="fast",
                  engine=dict(name="python",version=sys.version.split()[0],algorithm="team means",
                              precision="double",missing="listwise",defaults={}),
                  formula=dict(outcome="y",terms=["fast"],fixed_effects=[]),weights=None,
                  sample="complete_case",products="original",n=n,
                  inference=dict(se_type="cluster",cluster="team",groups=len(teams),df="normal",
                                 level=.95,estimate=effect,se=se,
                                 ci=[effect-1.959963984540054*se,effect+1.959963984540054*se],
                                 conditions=["equal team weights"]))
    Path("out/model.json").write_text(json.dumps(report))
    print(f"N= {n}\nterm estimate se\nfast {effect:.12g} {se:.12g}\nEND MODEL")
    return 0


if __name__ == "__main__":
    sys.exit(main())
