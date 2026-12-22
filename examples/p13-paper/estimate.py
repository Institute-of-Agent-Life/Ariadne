"""Synthetic intercept-only fit. Run only inside a baseline snapshot."""
import csv
import hashlib
import json
from pathlib import Path
import statistics
import sys

mode = sys.argv[1]
if mode == "fail":
    sys.exit("synthetic estimate stopped before membership")
source = Path("input.csv")
if mode == "up":
    sidecar = json.loads(Path("measurement.json").read_bytes())
    if hashlib.sha256(source.read_bytes()).hexdigest() != sidecar["csv_sha256"]:
        sys.exit("measurement pair mismatch")
with source.open(newline="") as f:
    data = list(csv.DictReader(f))
values = [float(r["score"]) * (100 if mode=="down" else 1) for r in data]
point = statistics.mean(values)
se = statistics.stdev(values)/len(data)**0.5
out = Path("out")
out.mkdir(exist_ok=True)
for name, header, rows in [
    ("membership", ["record","unit","kept","weight"],[(r["unit"]+"-aggregate",r["unit"],1,1) for r in data]),
    ("unit",["unit","numerator","denominator","score"],[(r["unit"],r["numerator"],r["denominator"],str(y)) for r,y in zip(data,values)]),
    ("sample",["unit"],[(r["unit"],) for r in data])
]:
    with (out/(name+".csv")).open("w",newline="") as f:
        w = csv.writer(f,lineterminator="\n")
        w.writerow(header)
        w.writerows(rows)
(out/"report.json").write_text(json.dumps(dict(term="mean",estimate=point,se=se,n=len(data))))
print("N=",len(values))
print("term estimate se")
print("mean",point,se)
print("END MODEL")
