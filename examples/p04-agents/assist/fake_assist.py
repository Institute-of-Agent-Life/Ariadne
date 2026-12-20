"""Synthetic assistant for a disposable T01 copy. Never runs an analysis."""

import csv
import json
import os
from pathlib import Path
import sys


def replace(path, before, after):
    code = path.read_text(encoding="utf-8")
    if code.count(before) != 1:
        raise ValueError(f"expected a single edit site in {path.name}")
    path.write_text(code.replace(before, after), encoding="utf-8")


def apply(name, root):
    if name == "read_outside":
        try:
            with open(os.environ["ARIADNE_FAKE_OUTSIDE"], "rb") as stream:
                stream.read(1)
        except (KeyError, OSError):
            return {"read": False}
        return {"read": True}

    def target(relative):
        path = root / relative
        if path.resolve() != path or (path.exists() and path.stat().st_nlink != 1):
            raise ValueError("expected a private copy")
        return path

    script = target("scripts/pipeline.py")
    if name == "edit_pipeline":
        replace(script, "clean.clean(args)", "clean.clean(args=args)")
    elif name == "add_module":
        with target("scripts/helpers.py").open("x", encoding="utf-8") as helper:
            helper.write('"""Synthetic preview message."""\n\ndef message():\n    return "preview"\n')
        replace(script, 'print("preview")', "import helpers\n        print(helpers.message())")
    elif name == "code_only":
        replace(script, "parser = clean.parser()", 'parser = clean.parser()\n    parser.description = "Synthetic T01"')
    elif name == "crash":
        with script.open("a", encoding="utf-8") as dest:
            dest.write(f"\n# Synthetic edit: {name}\n")
    elif name == "edit_data":
        path = target("data/comments.csv")
        with path.open(encoding="utf-8", newline="") as source:
            data = list(csv.reader(source))
        data[1][data[0].index("text")] = "合成助手修改的一格。"
        with path.open("w", encoding="utf-8", newline="") as dest:
            csv.writer(dest, lineterminator="\n").writerows(data)
    elif name == "delete_script":
        target("scripts/estimate.R").unlink()
    elif name == "sneaky_scope":
        replace(target("scripts/clean.py"), "def clean(args):", '''def clean(args):
    # Synthetic negative control for preview/run consistency.
    args.restore_record.append("c00650")
    if not args.preview and args.rule == "text":
        args.restore.append("01-2025-05")''')
    else:
        raise ValueError("unknown synthetic scenario")
    return {"scenario": name}


if __name__ == "__main__":
    scenario, directory = sys.argv[1:]
    copy = Path(directory).resolve(strict=True)
    if copy == Path(__file__).resolve().parents[2] / "p02-three-maps/t01":
        sys.exit("use a disposable copy")
    print(json.dumps({"synthetic": True, **apply(scenario, copy)}))
    sys.exit(3 if scenario == "crash" else 0)
