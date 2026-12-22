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


def only(values):
    return values[0] if len(values) == 1 else None


def produced(out):
    """Read a run into the shape of the oracle's answer. Numbers stay as written."""
    if (out / "outputs/out").is_dir():
        out = out / "outputs/out"
    members = keyed(out / "membership.csv", "comment_id")
    for key, row in members.items():
        if row["kept"] not in ("0", "1"):
            raise ValueError(f"member {key}: invalid kept")
    units = keyed(out / "product_month.csv", "unit")
    lines = [line.split() for line in (out / "estimate.txt").read_text().splitlines() if line.strip()]
    found = lambda name: only([line[1] for line in lines if line[0] == name and len(line) >= 2])
    return dict(members=sorted(k for k, row in members.items() if row["kept"] == "1"),
                units={k: {name: row[name] for name in ("numerator", "denominator", "in_sample")}
                       for k, row in units.items()},
                sample=sorted(keyed(out / "sample.csv", "unit")),
                N=found("N="), coef={name: found(name) for name in ("(Intercept)", "x", "a")})


def differences(answer, run):
    expected = set(answer["members"])
    for key in sorted(expected ^ set(run["members"])):
        yield f"member {key}: {'missing' if key in expected else 'extra'}"
    for key in sorted(set(run["units"]) | set(answer["units"])):
        if key not in run["units"] or key not in answer["units"]:
            yield f"unit {key}: {'missing' if key not in run['units'] else 'extra'}"
            continue
        for name in ("numerator", "denominator", "in_sample"):
            want, got = answer["units"][key][name], run["units"][key][name]
            if Decimal(got) != want:
                yield f"unit {key} {name}: expected={want} actual={got}"
    wanted_sample = {k for k, v in answer["units"].items() if v["in_sample"]}
    for key in sorted(wanted_sample ^ set(run["sample"])):
        yield f"sample {key}: {'missing' if key in wanted_sample else 'extra'}"
    if run["N"] != str(answer["N"]):
        yield f"N expected={answer['N']} actual={run['N']}"
    for name in ("(Intercept)", "x", "a"):
        if run["coef"][name] is None or answer["coef"][name] is None:
            yield f"coef {name}: missing or ambiguous"
            continue
        delta = Decimal(run["coef"][name]) - answer["coef"][name]
        if not delta.is_finite() or abs(delta) > Decimal("1e-9"):
            yield f"coef {name} delta={delta}"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--oracle", type=Path, required=True)
    parser.add_argument("--run", type=Path, required=True)
    parser.add_argument("--save", type=Path, help="keep what was read from the run")
    args = parser.parse_args()
    try:
        run = produced(args.run)
        if args.save:
            args.save.write_text(json.dumps(run, sort_keys=True) + "\n", encoding="utf-8")
        problems = list(differences(json.loads(args.oracle.read_bytes(), parse_float=Decimal), run))
    except (OSError, ValueError, InvalidOperation, KeyError, TypeError) as exc:
        problems = [f"invalid comparison input: {exc}"]
    print("\n".join(problems) if problems else "PASS")
    raise SystemExit(int(bool(problems)))
