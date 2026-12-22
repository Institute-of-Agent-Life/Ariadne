"""Synthetic P11 one-star prediction. No training or external dependencies."""
import csv
import json
import math
from pathlib import Path

out = Path("out")
out.mkdir(exist_ok=True)
with open("features.csv",encoding="utf-8",newline="") as f:
    reader = csv.DictReader(f)
    if reader.fieldnames != ["unit","text","rank","target"]:
        raise ValueError("features.csv header")
    rows = list(reader)
scores = {}
for row in rows:
    if None in row or None in row.values() or row["unit"] in scores:
        raise ValueError("features.csv row")
    prediction = "只给一星" in row["text"] or row["rank"] == "A"
    scores[row["unit"]] = int(prediction == (row["target"] == "1"))
n = len(scores)
accuracy = sum(scores.values()) / n
se = math.sqrt(accuracy*(1-accuracy)/n)
(out/"metrics.json").write_text(json.dumps(dict(synthetic=True,correct=scores,n=n,accuracy=accuracy,se=se))+"\n")
(out/"sample.csv").write_text("unit\n"+"".join(unit+"\n" for unit in scores))
print("N=",n)
print("term estimate se")
print("accuracy", accuracy, se)
print("END MODEL")
