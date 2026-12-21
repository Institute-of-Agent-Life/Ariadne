"""Synthetic independent trial. Receives a P11 input scenario, never a job receipt."""
import json
import sys

d=json.load(sys.stdin)
eligible={}
for row in d["rows"]:
    if row["language"]!=d["language"] or row["item"] in d["exceptions"] or d["drop"] in row["text"]:
        continue
    if row["score"] is None or all(x in row["text"] for x in d["labels"]):
        continue
    previous=eligible.get(row["group"])
    if not previous or row["score"]>previous["score"]:
        eligible[row["group"]]=row
print(json.dumps(sorted(r["item"] for r in eligible.values() if r["score"]>=d["script"]["min_score"])))
