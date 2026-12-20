"""Regenerate both synthetic P01 panels. Historical references stay frozen."""

import csv
from pathlib import Path
import random


def panel():
    rng = random.Random(90115)
    month_effects = [0, 35, -20, 45, 10, 60]
    for product in range(1, 41):
        baseline = rng.randint(800, 1400)
        ad = product % 2
        for month, effect in enumerate(month_effects, 1):
            post = int(month >= 4)
            sales = baseline + effect + 75 * ad * post + rng.randint(-50, 50)
            yield f"P{product:02d}", month, ad, post, f"{sales / 100:.2f}", "synthetic"


if __name__ == "__main__":
    root = Path(__file__).resolve().parent
    for case in ("correct", "wrong-script"):
        path = root / case / "data" / "panel.csv"
        path.parent.mkdir(parents=True, exist_ok=True)
        with path.open("w", encoding="utf-8", newline="") as out:
            writer = csv.writer(out, lineterminator="\n")
            writer.writerow(["product", "month", "ad", "post", "sales", "source"])
            writer.writerows(panel())
