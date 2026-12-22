"""Synthetic P01 original analysis. Each observation contributes one indicator."""
import json
from pathlib import Path
import sys

values = json.loads(Path("sample.json").read_text())
seed = int(sys.argv[1])
out = Path("out")
out.mkdir(exist_ok=True)
n = len(values)
if not n:
    raise SystemExit("synthetic empty sample")
p = sum(values.values()) / n
se = (p*(1-p)/n)**0.5
(out/"sample.csv").write_text("unit\n"+"".join(k+"\n" for k in sorted(values)))
(out/"metrics.json").write_text(json.dumps(dict(seed=seed, n=n, positive=sum(values.values()),
                                               rate=p, se=se, units=sorted(values))))
print("N=",n)
print("term estimate se")
print("share", p, se)
print("END MODEL")
