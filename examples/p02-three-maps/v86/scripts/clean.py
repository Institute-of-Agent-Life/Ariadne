"""Aggregate synthetic comments by declared product-month and collection order."""

import argparse
from collections import Counter, defaultdict
import csv
from decimal import Decimal
from pathlib import Path


def parser():
    args = argparse.ArgumentParser()
    args.add_argument("rule", choices=("text", "all", "user", "exclude"))
    args.add_argument("--restore", action="append", default=[], metavar="UNIT")
    return args


def read(path):
    with open(path, encoding="utf-8", newline="") as stream:
        return list(csv.DictReader(stream))


def number(value):
    return format(value, ".15f").rstrip("0").rstrip(".")


def aggregate(unit, records, rule, members):
    records.sort(key=lambda r: int(r["seq"]))
    counts = Counter(r["text"] for r in records)
    accounts = Counter(r["account"] for r in records)
    groups = {}
    numerator = denominator = Decimal(0)
    kept = 0
    for r in records:
        text, key = r["text"], r["comment_id"]
        if text not in groups:
            groups[text] = (f'{unit["unit"]}/g{len(groups)+1:02d}', key)
        group, first = groups[text]
        code, reason = "kept", "按当前规则保留，无需恢复。"
        if rule == "text" and key != first:
            code, reason = "duplicate_text", "同文组只计首条，改用逐条计数可恢复本条。"
        elif rule == "exclude" and counts[text] > 1:
            code, reason = "repeated_text_excluded", "重复文本整组排除，改用逐条计数可恢复全组。"
        keep = int(code == "kept")
        weight = Decimal(keep) / (accounts[r["account"]] if rule == "user" else 1)
        members.writerow([key, unit["unit"], keep, code, reason, number(weight), r["label"],
                          group, first, rule, f"dedupe-{rule}/v1", r["label_version"]])
        kept += keep
        numerator += weight * int(r["label"])
        denominator += weight
    value = number(100 * numerator / denominator) if denominator else ""
    status = "computable" if denominator else "not_computable"
    return [unit["unit"], unit["product"], unit["month"], value, number(numerator),
            number(denominator), kept, len(records), status, int(denominator > 0)]


def clean(rule, restore):
    units = read("data/units.csv")
    records = defaultdict(list)
    for row in read("data/comments.csv"):
        records[row["unit"]].append(row)
    ids = {unit["unit"] for unit in units}
    if len(ids) != len(units) or (set(records) | set(restore)) - ids:
        raise ValueError("Duplicate or unknown product-month key")
    Path("out").mkdir(exist_ok=True)
    with open("out/membership.csv", "w", newline="", encoding="utf-8") as raw, \
            open("out/product_month.csv", "w", newline="", encoding="utf-8") as panel:
        members = csv.writer(raw, lineterminator="\n")
        months = csv.writer(panel, lineterminator="\n")
        members.writerow(["comment_id", "unit", "kept", "reason_code", "reason", "weight",
                          "in_numerator", "group", "representative", "rule", "rule_version", "label_version"])
        months.writerow(["unit", "product", "month", "x", "numerator", "denominator",
                         "kept", "total", "status", "in_sample"])
        for unit in units:
            key = unit["unit"]
            actual = "all" if key in restore else rule
            months.writerow(aggregate(unit, records[key], actual, members))


if __name__ == "__main__":
    args = parser().parse_args()
    clean(args.rule, args.restore)
