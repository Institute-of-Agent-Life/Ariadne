"""Synthetic T05. OLS by residualizing the target last (as in P07)."""
import argparse
import csv
import json
import math
from pathlib import Path
import sys


def read(path):
    with open(path, newline="") as f:
        return list(csv.DictReader(f))


def emit(name, rows):
    with (Path("out")/name).open("w", newline="") as f:
        writer = csv.DictWriter(f, list(rows[0]), lineterminator="\n")
        writer.writeheader()
        writer.writerows(rows)


def dot(x, y):
    return math.fsum(a*b for a, b in zip(x, y))


def fit(frame, terms, target):
    residual = [float(r["resp"]) for r in frame]
    basis = []
    for name in [None]+[t for t in terms if t != target]+[target]:
        col = [float(r[name]) if name else 1.0 for r in frame]
        for q in basis:
            coef = dot(col, q)
            col = [a-coef*b for a, b in zip(col, q)]
        norm = math.sqrt(dot(col, col))
        q = [v/norm for v in col]
        basis.append(q)
        slope = dot(residual, q)
        residual = [a-slope*b for a, b in zip(residual, q)]
    df = len(frame)-len(basis)
    return slope/norm, math.sqrt(dot(residual, residual)/df)/norm, df


def main():
    model = json.loads(Path("model.json").read_bytes())
    target = json.loads(next(Path(".").glob("[a-z]*.lineage.json")).read_bytes())["coefficient"]["term"]
    specs = model["flags"]["--spec"]
    parser = argparse.ArgumentParser()
    parser.add_argument("--spec", required=True, choices=specs)
    parser.add_argument("--preview", action="store_true")
    args = parser.parse_args()
    terms = specs[args.spec]["terms"]
    frame, units, members = [], [], []
    selected = {r["person"] for r in read("data/products.csv") if r["included"] == "1"}
    Path("out").mkdir(exist_ok=True)
    for row in read("data/panel.csv"):
        unit, key = row["unit"], row["record"]
        keep = row["person"] in selected and row["resp"] != ""
        members.append(dict(record=key, unit=unit, kept=1, weight=1, reason_code="kept",
                            reason="合成單次回信", in_numerator=row["speed"], group=key,
                            representative=key, rule="all", rule_version="all/v1", label_version="v1"))
        units.append(dict(unit=unit, person=row["person"], month=row["month"],
                          fast=int(row["speed"])*100, numerator=row["speed"], denominator=1,
                          status="computable", in_sample=int(keep)))
        if keep:
            data = {k:row[k] for k in ("unit", *model["variables"])}
            for t in terms:
                if ":" in t:
                    data[t] = math.prod(int(row[k]) for k in t.split(":"))
            frame.append(data)
    emit("membership.csv", members)
    emit("units.csv", units)
    emit("sample.csv", [dict(unit=r["unit"]) for r in frame])
    if args.preview:
        return
    emit("frame.csv", frame)
    beta, se, df = fit(frame, terms, target)
    report = dict(schema="ariadne.model-report/v1", term=target,
                  engine=dict(name="python", version=sys.version.split()[0],
                              algorithm="modified_gram_schmidt", precision="double",
                              missing="listwise", defaults=dict(interval="normal")),
                  formula=dict(outcome="resp", terms=terms, fixed_effects=[]),
                  weights=None, sample="original", products="original", n=len(frame),
                  inference=dict(se_type="iid", cluster=None, groups=None, df=df, level=.95,
                                 estimate=beta, se=se, ci=[beta-1.96*se, beta+1.96*se],
                                 conditions=["合成常態近似 iid"]))
    Path("out/model.json").write_text(json.dumps(report, ensure_ascii=False))
    print("N=", len(frame))
    print("term estimate se")
    print(target, format(beta, ".14g"), format(se, ".14g"))
    print("END MODEL")


if __name__ == "__main__":
    main()
