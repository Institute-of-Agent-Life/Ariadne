"""Independent synthetic T01 oracle. Read only raw CSV inputs, never analysis code."""

import argparse
import csv
from fractions import Fraction
from itertools import groupby
import json
from pathlib import Path


def read_csv(path):
    with path.open(encoding="utf-8", newline="") as source:
        return list(csv.DictReader(source))


def solve(observations):
    # Each observation is [1, x, a, y]. Form [X'X | X'y] using exact fractions.
    matrix = [[sum(row[i] * row[j] for row in observations) for j in range(4)]
              for i in range(3)]
    for col in range(3):
        pivot = max(range(col, 3), key=lambda i: abs(matrix[i][col]))
        matrix[col], matrix[pivot] = matrix[pivot], matrix[col]
        divisor = matrix[col][col]
        if not divisor:
            raise ValueError("singular normal equations")
        matrix[col] = [n / divisor for n in matrix[col]]
        for i in range(3):
            if i != col:
                multiple = matrix[i][col]
                matrix[i] = [n - multiple * m for n, m in zip(matrix[i], matrix[col])]
    return [float(row[-1]) for row in matrix]


def weights(rows, rule, exceptions):
    usable = [r for r in rows if r["label"] != ""]
    if rule == "all":
        return [(r, Fraction(1)) for r in usable]
    field = "account" if rule == "user" else "text"
    result = []
    for _, items in groupby(sorted(usable, key=lambda r: r[field]), key=lambda r: r[field]):
        group = list(items)
        if rule == "user":
            result.extend((r, Fraction(1, len(group))) for r in group)
        else:
            first = min(group, key=lambda r: int(r["seq"]))
            result.extend((r, Fraction(1)) for r in group
                          if r is first or r["comment_id"] in exceptions)
    return result


def calculate(args):
    inputs = read_csv(args.data / "units.csv")
    covariates = {r["unit"]: r for r in inputs}
    if len(inputs) != len(covariates):
        raise ValueError("duplicate unit")
    groups = {key: [] for key in covariates}
    comments = read_csv(args.data / "comments.csv")
    if args.with_batch:
        batch = read_csv(args.data / args.with_batch)
        for key in {r["unit"] for r in batch}:
            if key in groups:
                raise ValueError(f"existing batch unit {key}")
            groups[key] = []
        comments.extend(batch)
    seen = set()
    for r in comments:
        key = r["comment_id"]
        if not key or key in seen or r["unit"] not in groups:
            raise ValueError(f"invalid comment or unit for {key}")
        seen.add(key)
        groups[r["unit"]].append(r)

    products = {u.partition("-")[0] for u in groups}
    for values, valid in ((args.restore, groups.keys()), (args.restore_record, seen),
                          (args.exclude_product, products)):
        unknown = set(values) - valid
        if unknown:
            raise ValueError(f"unknown keys {sorted(unknown)}")
    members, units, observations = [], {}, []
    for unit, rows in groups.items():
        rule = "all" if unit in args.restore else args.rule
        pairs = weights(rows, rule, set(args.restore_record))
        members.extend(r["comment_id"] for r, _ in pairs)
        numerator = sum(w for r, w in pairs if r["label"] == "1")
        denominator = sum(w for _, w in pairs)
        included = denominator > 0 and unit.partition("-")[0] not in args.exclude_product
        units[unit] = dict(numerator=float(numerator), denominator=float(denominator),
                           in_sample=int(included))
        if included and not args.with_batch:
            source = covariates[unit]
            observations.append([Fraction(1), 100 * numerator / denominator,
                                 Fraction(source["a"]), Fraction(source["y"])])
    # July has no response or covariate observations. It is preview-only.
    values = [None] * 3 if args.with_batch else solve(observations)
    return dict(members=sorted(members), units=units, N=sum(u["in_sample"] for u in units.values()),
                coef=dict(zip(("(Intercept)", "x", "a"), values)))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--data", type=Path, required=True)
    parser.add_argument("--rule", required=True, choices=("text", "all", "user"))
    for flag in ("--restore", "--restore-record", "--exclude-product"):
        parser.add_argument(flag, action="extend", nargs="+", default=[])
    parser.add_argument("--with-batch", nargs="?", const="batch-2025-07.csv")
    try:
        print(json.dumps(calculate(parser.parse_args()), sort_keys=True, allow_nan=False))
    except (ValueError, OSError, KeyError) as exc:
        parser.error(str(exc))
