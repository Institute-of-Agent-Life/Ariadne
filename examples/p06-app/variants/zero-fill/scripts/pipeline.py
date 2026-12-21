"""Synthetic T04. Deduplicate notices, form App months, then fit the requested model."""
import argparse
import csv
import io
import json
from pathlib import Path
import random
import subprocess
import sys
from collections import defaultdict

OUT = Path("out")
MODEL = json.loads(Path("model.json").read_bytes())
REPS, SEED = 199, 6104
MISSING = "listwise"


def read(path):
    with open(path, encoding="utf-8", newline="") as f:
        return list(csv.DictReader(f))


def encode(rows):
    stream = io.StringIO()
    writer = csv.DictWriter(stream, list(rows[0]), lineterminator="\n")
    writer.writeheader()
    writer.writerows(rows)
    return stream.getvalue()


def settings(args):
    state = MODEL["base"].copy()
    for flag, options in MODEL["flags"].items():
        value = getattr(args, flag[2:])
        if value and flag != "--joint":
            state.update(options[value])
    return state


def count_notices(restored):
    groups, totals = {}, defaultdict(lambda: [0, 0, 0])
    members = []
    for item in sorted(read("data/notices.csv"), key=lambda r: int(r["seq"])):
        unit, key = item["unit"], item["notice"]
        bucket = groups.setdefault(unit, {})
        group, rep = bucket.setdefault(item["text"], (f"{unit}/g{len(bucket)+1:02}", key))
        kept = rep == key or key in restored
        if key in restored:
            code, reason = "exception_restore", "研究者单独恢复合成转发"
        elif kept:
            code, reason = "kept", "同月首次通报"
        else:
            code, reason = "duplicate_text", "同月转发不重复计入，可单独恢复"
        label = int(item["label"])
        members.append(dict(notice=key, unit=unit, kept=int(kept), reason_code=code, reason=reason,
                            weight=int(kept), in_numerator=label, group=group, representative=rep,
                            rule="text", rule_version="dedupe-text/v1", label_version="t04/v1"))
        totals[unit][0] += kept*label
        totals[unit][1] += kept
        totals[unit][2] += 1
    (OUT/"membership.csv").write_text(encode(members), encoding="utf-8")
    return totals


def make_frame(state, units):
    products = read("data/products.csv")
    if state["products"] == "original":
        apps = {r["app"] for r in products if r["in_original"] == "1"}
    else:
        ranked = sorted(products, key=lambda r: (-float(r["score"]), r["app"]))
        apps = {r["app"] for r in ranked[:10]}
    activity = {(r["app"], r["month"]): r["active"] for r in read("data/activity.csv")}
    keys = set(state["terms"] + MODEL["samples"][state["sample"]]["require"])
    scale = MODEL["variables"]["x"]["scale"]
    frame = []
    for r in read("data/panel.csv"):
        key, app, month = r["unit"], r["app"], r["month"]
        year, m = map(int, month.split("-"))
        prior = f"{year}-{m-1:02}" if m > 1 else f"{year-1}-12"
        lag = "0" if m == 1 and state["sample"] == "original" and "lag_active" in state["terms"] else activity.get((app, prior))
        if app not in apps or not r["y"] or ("lag_active" in keys and not lag):
            continue
        row = dict(unit=key, app=app, month=month, y=r["y"], x=float(units[key]["x"])*scale)
        if "lag_active" in state["terms"]:
            row["lag_active"] = lag
        frame.append(row)
    return frame


def estimate(state, frame, draws):
    engine = state["engine"]
    command = (["Rscript", "--vanilla", "scripts/estimate.R"] if engine == "r"
               else [sys.executable, "scripts/estimate.py"])
    output = subprocess.check_output(command + [args.vcov, draws], input=encode(frame), text=True)
    summary, *boot = output.splitlines()
    b, se, df, critical, version, correction = summary.split()
    b, se, df, critical = float(b), float(se), int(df), float(critical)
    inference = state["inference"].copy()
    cluster = inference["cluster"]
    groups = len({r["app"] for r in frame}) if cluster else None
    assumption = {"iid": "独立同方差", "hc1": "独立异方差，N/(N-K)",
                  "cluster_app": "App 间独立，组内允许相关，修正 " + correction}[args.vcov]
    inference.update(estimate=b, se=se, df=df, groups=groups, level=.95,
                     ci=[b-critical*se, b+critical*se], conditions=[assumption])
    defaults = {"cluster_df": "G-1", "correction": correction} if cluster else {"df": "N-K"}
    report = dict(schema="ariadne.model-report/v1", term="x",
                  engine=dict(name=engine, version=version, algorithm="qr" if engine=="r" else "modified_gram_schmidt",
                              precision="double", missing="fill_zero" if state["sample"] == "original" and "lag_active" in state["terms"] else MISSING, defaults=defaults),
                  formula={k:state[k] for k in ("outcome","terms","fixed_effects")},
                  weights=None, sample=state["sample"], products=state["products"], n=len(frame), inference=inference)
    cell = dict(settings=state, estimate=b, se=se, n=len(frame))
    return report, cell, list(map(float, boot))


def run():
    OUT.mkdir(exist_ok=True)
    totals = count_notices(set(args.restore_record))
    unit_rows = []
    for row in read("data/panel.csv"):
        key = row["unit"]
        num, den, total = totals[key]
        unit_rows.append(dict(unit=key, product=row["app"], month=row["month"], x=100*num/den,
                              numerator=num, denominator=den, kept=den, total=total,
                              status="computable", in_sample=0))
    table = OUT/"product_month.csv"
    table.write_text(encode(unit_rows))
    units = {r["unit"]: r for r in read(table)}
    state = settings(args)
    frame = make_frame(state, units)
    for row in frame:
        units[row["unit"]]["in_sample"] = 1
    table.write_text(encode(list(units.values())))
    (OUT/"sample.csv").write_text(encode([dict(unit=r["unit"]) for r in frame]))
    if args.preview:
        print("preview")
        return
    draws = ""
    if args.joint:
        rng = random.Random(SEED)
        apps = sorted({r["app"] for r in frame})
        draws = ";".join(",".join(rng.choices(apps, k=len(apps))) for _ in range(REPS))
    report, cell, boot = estimate(state, frame, draws)
    if args.joint:
        other = dict(state, sample="common_lag") if args.joint=="sample" else dict(state, terms=["x","lag_active"])
        second = make_frame(other, units)
        if {r["app"] for r in second} != set(apps):
            raise ValueError("joint requires the same App population")
        _, cell2, boot2 = estimate(other, second, draws)
        delta = cell2["estimate"]-cell["estimate"]
        diff = sorted(b-a for a,b in zip(boot, boot2))
        if len(diff) != REPS:
            raise ValueError("incomplete bootstrap")
        report["joint"] = dict(kind=args.joint, cells=[cell,cell2], delta=delta,
                               ci=[diff[4],diff[-5]], level=.95,
                               method=dict(type="cluster_bootstrap", cluster="app", reps=REPS, seed=SEED))
    (OUT/"frame.csv").write_text(encode(frame))
    (OUT/"model.json").write_text(json.dumps(report, ensure_ascii=False, indent=2, allow_nan=False)+"\n", encoding="utf8")
    print("N=", len(frame))
    print("term estimate se")
    print("x", cell["estimate"], cell["se"])
    print("END MODEL")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(allow_abbrev=False)
    for flag, options in MODEL["flags"].items():
        parser.add_argument(flag, choices=options, required=flag!="--joint")
    parser.add_argument("--restore-record", action="append", default=[])
    parser.add_argument("--preview", action="store_true")
    args = parser.parse_args()
    run()
