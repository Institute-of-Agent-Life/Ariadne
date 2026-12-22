"""Aggregate synthetic comments by declared product-month and collection order."""

import argparse
from collections import Counter, defaultdict
import csv
from decimal import Decimal
from pathlib import Path
import sys


def parser():
    args = argparse.ArgumentParser()
    args.add_argument("rule", choices=("text", "all", "user", "exclude"))
    args.add_argument("--restore", action="append", default=[], metavar="UNIT")
    args.add_argument("--restore-record", action="append", default=[], metavar="KEY")
    args.add_argument("--exclude-product", action="append", default=[], metavar="PRODUCT")
    args.add_argument("--preview", action="store_true")
    args.add_argument("--with-batch", choices=("data/batch-2025-07.csv",))
    args.add_argument("--definition", choices=("a", "b"), default="a")
    args.add_argument("--comments", required=True)
    return args


def read(path):
    with open(path, encoding="utf-8", newline="") as stream:
        return list(csv.DictReader(stream))


def write(path, header, rows):
    with open(path, "w", newline="", encoding="utf-8") as stream:
        writer = csv.writer(stream, lineterminator="\n")
        writer.writerow(header)
        writer.writerows(rows)


def number(value):
    return format(value, ".15f").rstrip("0").rstrip(".")


def aggregate(unit, records, rule, members, restored, excluded):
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
        if key in restored:
            code, reason = "exception_restore", "研究者单独恢复这条评论，原同文组代表仍保留。"
        elif rule == "text" and key != first:
            code, reason = "duplicate_text", "同文组只计首条，改用逐条计数可恢复本条。"
        elif rule == "exclude" and counts[text] > 1:
            code, reason = "repeated_text_excluded", "重复文本整组排除，改用逐条计数可恢复全组。"
        keep = int(code in ("kept", "exception_restore"))
        if keep and r.get("label_state") == "undetermined":
            print(f"缺依據：{key} 在定義 b 下未定", file=sys.stderr)
            sys.exit(3)
        weight = Decimal(keep) / (accounts[r["account"]] if rule == "user" else 1)
        member = [key, unit["unit"], keep, code, reason, number(weight), r["label"],
                  group, first, rule, f"dedupe-{rule}/v1", r["label_version"]]
        if "label_state" in r:
            member.append(r["label_state"])
        members.append(member)
        kept += keep
        numerator += weight * int(r["label"])
        denominator += weight
    value = number(100 * numerator / denominator) if denominator else ""
    status = "computable" if denominator else "not_computable"
    in_sample = 0 if excluded else int(denominator > 0)
    return [unit["unit"], unit["product"], unit["month"], value, number(numerator),
            number(denominator), kept, len(records), status, in_sample]


def apply_definition_b(comments):
    labels = read("data/labels-b.csv")
    by_id = {r["comment_id"]: r for r in labels}
    if len(by_id) != len(labels) or by_id.keys() != {r["comment_id"] for r in comments}:
        raise ValueError("Definition b must have one label per comment")
    for r in comments:
        row = by_id[r["comment_id"]]
        value = row["label_b"]
        if value not in ("0", "1", "undetermined"):
            raise ValueError("Invalid definition b label")
        r["label_version"] = row["label_version"]
        r["label_state"] = "undetermined" if value == "undetermined" else "determined"
        r["label"] = "0" if value == "undetermined" else value


def clean(args):
    units = read("data/units.csv")
    comments = read(args.comments)
    if args.with_batch:
        if not args.preview:
            parser().error("--with-batch requires --preview")
        batch = read(args.with_batch)
        new_units = {}
        for row in batch:
            new_units.setdefault(row["unit"], row)
        units.extend(new_units.values())
        comments.extend(batch)
    if args.definition == "b":
        apply_definition_b(comments)

    records = defaultdict(list)
    for row in comments:
        records[row["unit"]].append(row)
    ids = {unit["unit"] for unit in units}
    if len(ids) != len(units) or (set(records) | set(args.restore)) - ids:
        raise ValueError("Duplicate or unknown product-month key")
    keys = {r["comment_id"] for r in comments}
    restored = set(args.restore_record)
    if len(keys) != len(comments) or restored - keys:
        raise ValueError("Duplicate or unknown comment key")
    if set(args.exclude_product) - {key.split("-")[0] for key in ids}:
        raise ValueError("Unknown product key")

    # Resolve every decision before opening any output, including a late label gap.
    members, months, sample = [], [], []
    for unit in units:
        key = unit["unit"]
        actual = "all" if key in args.restore else args.rule
        excluded = key.split("-")[0] in args.exclude_product
        month = aggregate(unit, records[key], actual, members, restored, excluded)
        months.append(month)
        if month[-1]:
            sample.append([key])

    header = ["comment_id", "unit", "kept", "reason_code", "reason", "weight",
              "in_numerator", "group", "representative", "rule", "rule_version", "label_version"]
    if args.definition == "b":
        header.append("label_state")
    Path("out").mkdir(exist_ok=True)
    write("out/membership.csv", header, members)
    write("out/product_month.csv", ["unit", "product", "month", "x", "numerator", "denominator",
                                    "kept", "total", "status", "in_sample"], months)
    if args.preview:
        write("out/sample.csv", ["unit"], sample)


if __name__ == "__main__":
    clean(parser().parse_args())
