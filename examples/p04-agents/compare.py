"""Compare a synthetic T01 oracle result against an archived or direct run."""

import argparse
import csv
from decimal import Decimal, InvalidOperation
import json
from pathlib import Path


def keyed(path, key):
    result = {}
    with path.open(encoding="utf-8", newline="") as source:
        reader = csv.DictReader(source)
        if not reader.fieldnames or len(set(reader.fieldnames)) != len(reader.fieldnames):
            raise ValueError(f"{path.name}: missing or repeated header")
        for row in reader:
            name = row[key]
            if not name or name in result:
                raise ValueError(f"{path.name}: invalid or duplicate key {name!r}")
            result[name] = row
    return result


def differences(answer, out):
    if (out / "outputs/out").is_dir():
        out = out / "outputs/out"
    members = keyed(out / "membership.csv", "comment_id")
    units = keyed(out / "product_month.csv", "unit")
    sample = keyed(out / "sample.csv", "unit")
    expected = set(answer["members"])
    actual = set()
    for key, row in members.items():
        if row["kept"] == "1":
            actual.add(key)
        elif row["kept"] != "0":
            yield f"member {key}: invalid kept"
    for key in sorted(expected ^ actual):
        yield f"member {key}: {'missing' if key in expected else 'extra'}"
    for key in sorted(set(units) | set(answer["units"])):
        if key not in units or key not in answer["units"]:
            yield f"unit {key}: {'missing' if key not in units else 'extra'}"
            continue
        for name in ("numerator", "denominator", "in_sample"):
            want, got = answer["units"][key][name], units[key][name]
            if Decimal(got) != want:
                yield f"unit {key} {name}: expected={want} actual={got}"
    wanted_sample = {k for k, v in answer["units"].items() if v["in_sample"]}
    for key in sorted(wanted_sample ^ set(sample)):
        yield f"sample {key}: {'missing' if key in wanted_sample else 'extra'}"
    lines = [line.split() for line in (out / "estimate.txt").read_text().splitlines() if line.strip()]
    ns = [line[1] for line in lines if line[0] == "N=" and len(line) >= 2]
    if ns != [str(answer["N"])]:
        yield f"N expected={answer['N']} actual={ns}"
    for name in ("x", "a"):
        matches = [line[1] for line in lines if line[0] == name and len(line) >= 2]
        if len(matches) != 1 or answer["coef"][name] is None:
            yield f"coef {name}: missing or ambiguous"
            continue
        delta = Decimal(matches[0]) - answer["coef"][name]
        if not delta.is_finite() or abs(delta) > Decimal("1e-9"):
            yield f"coef {name} delta={delta}"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--oracle", type=Path, required=True)
    parser.add_argument("--run", type=Path, required=True)
    args = parser.parse_args()
    try:
        problems = list(differences(json.loads(args.oracle.read_bytes(), parse_float=Decimal), args.run))
    except (OSError, ValueError, InvalidOperation, KeyError, TypeError) as exc:
        problems = [f"invalid comparison input: {exc}"]
    print("\n".join(problems) if problems else "PASS")
    raise SystemExit(int(bool(problems)))
