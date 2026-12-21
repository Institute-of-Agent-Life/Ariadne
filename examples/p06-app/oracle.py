"""Synthetic T04 data-only oracle. No access to estimation scripts or run output."""
import argparse
from collections import Counter, defaultdict
import csv
from datetime import date, timedelta
import json
from math import isclose, sqrt
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parent


def require(test, reason):
    if not test:
        raise ValueError(reason)


def near(x, y):
    return isclose(float(x), float(y), rel_tol=1e-9, abs_tol=1e-12)


def check_expected(actual, saved, path=()):
    """Allow numerical noise only in statistical results, never in keys or counts."""
    reason = "expected.json differs at " + ".".join(path)
    if isinstance(actual, dict):
        require(isinstance(saved, dict) and actual.keys()==saved.keys(), reason)
        for k,v in actual.items():
            check_expected(v, saved[k], path+(k,))
    elif isinstance(actual, list):
        require(isinstance(saved, list) and len(actual)==len(saved), reason)
        for i,v in enumerate(actual):
            check_expected(v, saved[i], path+(str(i),))
    elif path[-1] in ("estimate","delta") or (len(path)>1 and path[-2] in ("se","ci","deltas")):
        require(type(saved) in (float,int) and near(actual,saved), reason)
    else:
        require(type(actual) is type(saved) and actual==saved, reason)


def rows(path):
    with path.open(encoding="utf8", newline="") as stream:
        return list(csv.DictReader(stream))


def unique(records, key):
    index = {r[key]: r for r in records}
    require(len(records) == len(index) and "" not in index, f"duplicate/empty {key}")
    return index


def rosters(root):
    products = unique(rows(root/"data/products.csv"), "app")
    require(len(products)==15, "15 products required")
    require(products.keys()=={r["app"] for r in rows(root/"data/panel.csv")}, "panel products differ")
    rule = json.loads((root/"model.json").read_bytes())["products"]["lists"]
    old = {a for a,r in products.items() if r[rule["original"]["column"]] == "1"}
    require(len(old) == 12, "original must have 12 apps")
    rank = rule["reselect"]
    new = set(sorted(products, key=lambda a: (-int(products[a][rank["rank_by"]]), a))[:rank["top"]])
    result = dict(original=old, reselect=new, common=old & new, exited=old-new, entered=new-old, union=old|new)
    require(len(new) == 10, "reselect must have 10 apps")
    require([len(result[k]) for k in ("common","exited","entered","union")] == [7,5,3,15],
            "product counts must be 7/5/3/15")
    return {k: sorted(v) for k,v in result.items()}


def membership(root, restored=()):
    notices = unique(rows(root/"data/notices.csv"), "notice")
    groups = defaultdict(list)
    for key, r in notices.items():
        groups[r["unit"], r["text"]].append(key)
    kept = {min(keys, key=lambda k: int(notices[k]["seq"])) for keys in groups.values()}
    require(len(kept) < len(notices), "no same-month repost")
    kept.update(restored)
    den = Counter(notices[k]["unit"] for k in kept)
    num = Counter(notices[k]["unit"] for k in kept if notices[k]["label"] == "1")
    return sorted(kept), {u: dict(numerator=num[u],denominator=d,x=num[u]/d) for u,d in sorted(den.items())}


def rebuild(root, apps, spec, sample, units):
    model = json.loads((root/"model.json").read_bytes())
    require(model["variables"]["x"]=={"unit":"x","scale":.01}, "x scale must convert percent to proportion")
    terms = model["flags"]["--spec"][spec]["terms"]
    needed = set(terms + model["samples"][sample]["require"])
    right = rows(root/"data/activity.csv")
    active = {(r["app"], r["month"]): r["active"] for r in right}
    require(len(active) == len(right), "activity duplicate")
    first = min(r["month"] for r in right)
    panel = unique(rows(root/"data/panel.csv"), "unit")
    keys = {f"a{i:02}-2025-{m:02}" for i in range(1,16) for m in range(1,9)}
    require(set(panel) == keys == set(units), "120 candidate keys with notices required")
    frame, excluded = {}, {}
    for key, r in sorted(panel.items()):
        app, month = r["app"], r["month"]
        require(key == app+"-"+month, "candidate mapping "+key)
        previous = (date.fromisoformat(month+"-01")-timedelta(days=1)).isoformat()[:7]
        lag = active.get((app, previous))
        if app not in apps:
            excluded[key] = dict(reason="not_listed", missing=[])
        elif not r["y"]:
            excluded[key] = dict(reason="missing_input", missing=["y"])
        elif "lag_active" in needed and not lag:
            reason = "first_month" if previous < first else "gap" if lag is None else "missing_input"
            excluded[key] = dict(reason=reason, missing=["lag_active"])
        else:
            frame[key] = dict(app=app, month=month, x=units[key]["x"], y=float(r["y"]))
            if "lag_active" in terms:
                frame[key]["lag_active"] = float(lag)
    return frame, excluded


def fit(frame):
    """Solve the augmented normal equations for both beta and the x influence column."""
    data = list(frame.values())
    categories = [(field, v) for field in ("month", "app") for v in sorted({r[field] for r in data})[1:]]
    X = [[1., r["x"]] + [float(r[k]==v) for k,v in categories] +
         ([r["lag_active"]] if "lag_active" in r else []) for r in data]
    n, k = len(X), len(X[0])
    y = [r["y"] for r in data]
    cols = list(zip(*X))
    def dot(a,b):
        return sum(v*w for v,w in zip(a,b))
    matrix = [[dot(c,d) for d in cols] + [dot(c,y),float(i==1)] for i,c in enumerate(cols)]
    for j in range(k):
        pivot = max(range(j,k), key=lambda i: abs(matrix[i][j]))
        matrix[j],matrix[pivot] = matrix[pivot],matrix[j]
        scale = matrix[j][j]
        require(abs(scale)>1e-12, "singular design")
        matrix[j] = [x/scale for x in matrix[j]]
        for i in range(k):
            if i != j:
                factor = matrix[i][j]
                matrix[i] = [x-factor*v for x,v in zip(matrix[i],matrix[j])]
    beta, inv = zip(*(row[-2:] for row in matrix))
    residuals = [v-dot(r,beta) for r,v in zip(X,y)]
    scores = [dot(r,inv)*e for r,e in zip(X,residuals)]
    grouped = defaultdict(float)
    for r,s in zip(data,scores):
        grouped[r["app"]] += s
    g = len(grouped)
    return dict(n=n, groups=g, estimate=beta[1],
                se=dict(iid=sqrt(inv[1]*dot(residuals,residuals)/(n-k)),
                        hc1=sqrt(dot(scores,scores)*n/(n-k)),
                        cluster_app=sqrt(sum(v*v for v in grouped.values())*g*(n-1)/((g-1)*(n-k)))))


def check_activity(root, apps):
    """Check all months, including those that cannot affect a fitted lag."""
    gap = ("a01","2025-05")
    base = {(a,f"2025-{m:02}") for a in apps for m in range(1,9)} - {gap}
    original = {}
    for variant in ("base","prior-only","with-prior"):
        folder = root if variant=="base" else root/"variants"/variant
        data = rows(folder/"data/activity.csv")
        right = {(r["app"],r["month"]):r["active"] for r in data}
        wanted = base.copy()
        if variant!="base":
            wanted.update((a,"2024-12") for a in apps)
        if variant=="with-prior":
            wanted.add(gap)
        require(len(data)==len(right), variant+" duplicate activity")
        for key in sorted(wanted ^ right.keys()):
            label = "missing" if key in wanted else "extra"
            raise ValueError(f"{variant} activity {label} {'-'.join(key)}")
        for month in sorted({m for a,m in wanted}):
            export = unique(rows(folder/"data/exports"/(month+".csv")), "app")
            require(export.keys()=={a for a,m in wanted if m==month}, f"{variant} export keys {month}")
            for app,r in export.items():
                key = app,month
                value = original.get(key,r["active"])
                require(right[key]==value==r["active"] and value!="",
                        f"{variant} activity changed {app}-{month}")
        original.update(right)


def compute(root=ROOT):
    lists = rosters(root)
    kept, units = membership(root)
    cells, samples = {}, {}
    for variant, count in (("base",83), ("prior-only",95), ("with-prior",96)):
        folder = root if variant=="base" else root/"variants"/variant
        if variant!="base":
            require(rosters(folder)==lists, variant+" product lists differ")
        collected = samples[variant] = {}
        errors = []
        for cell, spec, sample in (("A","old","original"), ("B","old","common_lag"),
                                   ("C","new","common_lag"), ("D","new","original")):
            frame, excluded = rebuild(folder, lists["original"], spec, sample, units)
            expected = 96 if cell=="A" else count
            if len(frame)!=expected or len(excluded)!=120-expected:
                errors.append(f"{variant} {cell}={expected} excluded={120-expected}, got {len(frame)}/{len(excluded)}")
            collected[cell] = dict(keys=sorted(frame), excluded=excluded)
            cells[variant+"-"+cell] = fit(frame)
        lost = set(collected["A"]["keys"]) - set(collected["B"]["keys"])
        if variant=="base" and len(lost)!=13:
            errors.append(f"13 exits required, got {len(lost)}")
        require(not errors, "; ".join(errors))
        require(collected["B"]==collected["C"]==collected["D"], variant+" lag sample")
        if variant == "prior-only":
            require(set(collected["A"]["keys"])-set(collected["D"]["keys"])=={"a01-2025-06"}, "95 gap")
    base = samples["base"]
    exits = {k:base["B"]["excluded"][k] for k in base["A"]["keys"] if k not in base["B"]["keys"]}
    require(len(exits)==13, "13 exits")
    require({k for k,x in exits.items() if x["reason"]=="first_month"} ==
            {f"a{i:02}-2025-01" for i in range(1,13)}, "whole January: 12 first_month")
    require([k for k,x in exits.items() if x["reason"]=="gap"] == ["a01-2025-06"], "partial June: 1 gap")
    right = rows(root/"data/activity.csv")
    require(len(right)==119 and not any(r["app"]=="a01" and r["month"]=="2025-05" for r in right),
            "missing a01 May")
    check_activity(root, lists["union"])
    a,b,c = (cells["base-"+k]["estimate"] for k in "ABC")
    require(a>0>c, f"sign A={a} C={c}")
    require(abs(b-a)<abs(c-b)/10, f"sample delta must be under one tenth: {b-a} vs {c-b}")
    dynamic = {}
    for key,spec,scope in (("A","old","original"), ("B","old","common_lag"),
                           ("C","new","common_lag"), ("D","new","original")):
        frame,excluded = rebuild(root,lists["reselect"],spec,scope,units)
        dynamic[key] = dict(keys=sorted(frame),excluded=excluded,fit=fit(frame))
    return dict(synthetic=True, lists=lists, kept=kept, units=units, samples=samples, exits=exits,
                cells=cells, reselect=dynamic, deltas=dict(sample=b-a,spec=c-b,total=c-a))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write",action="store_true")
    args = parser.parse_args()
    try:
        data = compute()
        path = ROOT/"expected.json"
        content = (json.dumps(data, ensure_ascii=False, sort_keys=True, indent=2)+"\n").encode()
        if args.write:
            path.write_bytes(content)
        else:
            check_expected(data, json.loads(path.read_bytes()))
        print("PASS synthetic T04 original=12 reselect=10 common/exit/enter/union=7/5/3/15")
        print("PASS A=96 B=C=83 excluded=24/37 prior-only=95 with-prior=96 exits=13 (Jan 12, Jun 1)")
        for k in "ABC":
            print(k,data["cells"]["base-"+k])
        print("PASS deltas",data["deltas"])
    except (ValueError, KeyError, OSError) as e:
        sys.exit(f"FAIL {e}")
