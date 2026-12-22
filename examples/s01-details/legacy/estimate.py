"""Synthetic historical script inventory."""
import csv
from pathlib import Path
rows=list(csv.DictReader(Path("input.csv").read_text().splitlines()))
Path("out").mkdir(exist_ok=True)
Path("out/sample.csv").write_text("unit\n"+"".join(r["unit"]+"\n" for r in rows))
print("term estimate se")
print("x",sum(int(r["x"]) for r in rows)/len(rows),1)
print("N",len(rows))
print("END")
