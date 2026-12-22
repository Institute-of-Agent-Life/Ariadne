"""Synthetic independent trial. Receives a P11 input scenario, never a job receipt."""
import json
import sys

d=json.load(sys.stdin)
groups={}
for row in d["rows"]:
    target=dict(dataset=row["dataset"],item=row["item"])
    if row["language"]!=d["language"] or target in d["exceptions"] or d["drop"] in row["text"]:
        continue
    key=(json.dumps(row["dataset"],sort_keys=True),row["group"])
    groups.setdefault(key,[]).append(row)

selected=[]
for group in groups.values():
    ordered=sorted(group,key=lambda r:r["item"].encode())
    winner=max(ordered,key=lambda r:(r["score"] is not None,r["score"]))
    if winner["score"] is None:
        continue
    if sum(word in winner["text"] for word in d["labels"])>1:
        continue
    if winner["score"]>=d["script"]["min_score"]:
        selected.append(winner["item"])
print(json.dumps(sorted(selected)))
