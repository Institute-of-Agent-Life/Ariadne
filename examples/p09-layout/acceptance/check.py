"""Check the synthetic P09 register. Never promote a rule."""
import ast
import json
from pathlib import Path
import re
import sys

ROOT = Path(__file__).resolve().parent
FIXED = {key: "in_round" for key in (
    "R01.13", "R01.16", *(f"R01.{i}" for i in range(40, 81)),
    *(f"V{i}" for i in range(330, 335)), *(f"Q{i}" for i in range(11577, 11582)))}
FIXED.update({"real-display-hotplug": "real_pending", "q-followups": "deferred"})


def require(ok, message):
    if not ok:
        raise ValueError(message)


def unique(pairs):
    obj = {}
    for key, value in pairs:
        require(key not in obj, f"duplicate {key}")
        obj[key] = value
    return obj


def read(name):
    data = json.loads((ROOT / name).read_bytes(), object_pairs_hook=unique)
    require(data["synthetic"] is True, name)
    return data


def test_names():
    names = set()
    repo = ROOT.parents[2]
    for folder in ("examples", "internal", "cmd", "desktop", "tests", "ci"):
        for path in (repo / folder).rglob("*"):
            if set(path.parts) & {"node_modules", "dist", "vendor", "coverage", "build"} or path.name.startswith("."):
                continue
            if path.match("test_*.py") or path.match("*_test.py"):
                tree = ast.parse(path.read_bytes())
                names.update(f.name for f in ast.walk(tree) if isinstance(f, (ast.FunctionDef, ast.AsyncFunctionDef))
                             and f.name.startswith("test_"))
            elif path.match("*_test.go"):
                names.update(re.findall(r"^func\s+(Test\w+)\(", path.read_text(encoding="utf8"), re.M))
            elif re.search(r"\.(test|spec)\.[jt]sx?$", path.name):
                names.update(re.findall(r"""^\s*(?:test|it)\(\s*["']([^"']+)["']""",
                                        path.read_text(encoding="utf8"), re.M))
    return names


def check():
    scope = read("scope.json")["rules"]
    doc = read("p09.json")
    require(type(doc["final"]) is bool, "final")
    seen = set()
    tests = None
    for rule, value in FIXED.items():
        require(scope.get(rule) == value, f"{rule} scope")
    require(scope == FIXED, "scope extra")
    for row in doc["items"]:
        key = row["rule"]
        require(key in scope and key not in seen, f"missing or duplicate {key}")
        seen.add(key)
        require(set(row) == {"rule", "scope", "synthetic", "evidence", "real", "reason"}, f"{key} fields")
        require(row["scope"] == scope[key], f"{key} scope")
        result, evidence = row["synthetic"], row["evidence"]
        require(result in ("pass", "pending", "n/a"), f"{key} synthetic {result}")
        require(row["real"] in ("pending", "n/a") and isinstance(row["reason"], str), f"{key} real/reason")
        require(isinstance(evidence, list), f"{key} evidence")
        if scope[key] == "deferred":
            require(result == "n/a" and row["reason"] == "追問，不在本階段任務正文範圍", f"{key} deferred")
        if doc["final"] and scope[key] == "in_round":
            require(result == "pass", f"{key} final")
        if result == "pass":
            if tests is None:
                tests = test_names()
            require(evidence and isinstance(evidence[0], str) and evidence[0] in tests, f"{key} evidence {evidence}")
            for item in evidence[1:]:
                require((type(item) is int and item > 0) or (isinstance(item, str) and item.strip() and
                        (not item.startswith(("test_", "Test")) or item in tests)), f"{key} evidence {item}")
    require(seen == set(FIXED), f"missing {sorted(set(FIXED)-seen)}")
    print(f"PASS synthetic P09 scope {len(seen)} (53 in_round, 1 real_pending, 1 deferred), final={doc['final']}")


if __name__ == "__main__":
    try:
        check()
    except (ValueError, OSError, KeyError, TypeError, SyntaxError) as exc:
        sys.exit(f"FAIL {exc}")
