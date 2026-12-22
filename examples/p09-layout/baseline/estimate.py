"""Synthetic P09. Fit both cleaning rules on the registered comments."""
import csv
from math import sqrt
from pathlib import Path
import sys


def write(name, header, rows):
    with (Path("out") / (name + ".csv")).open("w", newline="", encoding="utf8") as stream:
        writer = csv.writer(stream, lineterminator="\n")
        writer.writerow(header.split())
        writer.writerows(rows)


def fit(rule):
    members, units, groups = [], [], {}
    for item in comments:
        groups.setdefault(item["unit"], []).append(item)
    for unit, rows in groups.items():
        first, labels = {}, []
        for r in rows:
            key = r["comment_id"]
            representative = first.setdefault(r["text"], key)
            keep = int(rule == "all" or key == representative)
            if keep:
                labels.append(int(r["label"]))
            members.append([key, unit, keep, "kept" if keep else "duplicate_text",
                            "合成保留" if keep else "合成同文", keep, r["label"], representative,
                            representative, rule, rule + "/v1", "synthetic/v1"])
        units.append([unit, unit, "2026-01", 100*sum(labels)/len(labels), sum(labels), len(labels),
                      "computable", 1, int(rows[0]["y"])])
    n = len(units)
    mx = sum(u[3] for u in units)/n
    my = sum(u[-1] for u in units)/n
    xx = sum((u[3]-mx)**2 for u in units)
    beta = sum((u[3]-mx)*(u[-1]-my) for u in units)/xx
    se = sqrt(sum((u[-1]-my-beta*(u[3]-mx))**2 for u in units)/(n-2)/xx)
    if rule == sys.argv[2]:
        write("membership", "comment_id unit kept reason_code reason weight in_numerator group "
              "representative rule rule_version label_version", members)
        write("units", "unit product month x numerator denominator status in_sample y", units)
        write("sample", "unit", [[u[0]] for u in units])
        print(f"N= {n}\nterm estimate se\nx {beta:.10f} {se:.10f}\nEND MODEL")
    return [rule, "x", f"{beta:.10f}", n, 1]


with Path(sys.argv[1]).open(encoding="utf8", newline="") as src:
    comments = list(csv.DictReader(src))
Path("out").mkdir(exist_ok=True)
write("tables", "table_id row_key coefficient N synthetic", [fit("all"), fit("text")])
