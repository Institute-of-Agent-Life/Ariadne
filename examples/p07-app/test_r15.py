"""Synchronous mutations of synthetic declarations and real archived tables."""
import csv
from contextlib import ExitStack

from test_census import linked, load, patch, run


def outcome(test, label, proc, *fields):
    print(label, proc.returncode, (proc.stderr or proc.stdout).strip().splitlines()[0], flush=True)
    test.assertEqual(proc.returncode, int(bool(fields)), proc.stderr)
    test.assertNotIn("Traceback", proc.stderr)
    for field in fields:
        test.assertIn(field, proc.stderr)


def shared_edits(test, root):
    edits = [
        ("flow.edges[0].to", lambda d: d["flow"]["edges"][0].update(to="absent")),
        ("levels.membership.columns.representative", lambda d:
         d["levels"]["membership"]["columns"].update(representative="unknown_column")),
        ("binds[0].flow", lambda d: d["binds"][0].update(flow="absent")),
        ("theory.edges[0].to", lambda d: d["theory"]["edges"][0].update(to="absent")),
        ("flow.nodes[1].id", lambda d: d["flow"]["nodes"][1].update(id="f-raw")),
        ("levels.unit.file", lambda d: d["levels"]["unit"].update(file="outputs/out/absent.csv")),
    ]
    for field, edit in edits + [("engines.r.version", rx) for rx in
            (".*", r"^R version ([0-9]+)(.*)$", r"^R version ([0-9]+).*", r"^(.*)$")]:
        model = isinstance(edit, str)
        pattern = "model.json" if model else "*.lineage.json"
        with test.subTest(field=field, rule=edit if model else pattern), ExitStack() as stack:
            paths = [p for p in root.rglob(pattern) if not p.name.startswith("._")]
            test.assertEqual(len(paths), 8 if model else 12)
            for path in paths:
                obj = load(path)
                if model:
                    obj["engines"]["r"]["version"] = edit
                else:
                    edit(obj)
                stack.enter_context(patch(root, linked(root, path.relative_to(root).as_posix(), obj)))
            outcome(test, "shared "+field+" "+(edit if model else pattern), run(root), pattern.strip("*"), field)
    outcome(test, "shared recovery", run(root))


def script_edits(test, root, check_bytes):
    rel, name = "s037.manifest.json", "scripts/pipeline.py"
    doc = load(root/rel)
    row = next(r for r in doc["files"] if r["path"] == name)
    row["sha256"] = doc["reference"]["file_sha256"][name] = "0"*64
    with patch(root, linked(root, rel, doc)):
        with test.subTest(script=name, check="shared"):
            outcome(test, "s037 shared digest", run(root), rel, name)
        with test.subTest(script=name, check="bytes"):
            with test.assertRaisesRegex(AssertionError, rel+".*"+name):
                check_bytes(root/rel)
    outcome(test, "script recovery", run(root))


def table_edits(test, root, run_path):
    out = run_path/"outputs/out"
    unit = "a01-2025-01"
    cases = {"x": ["1_2.5", "12.50000001", " 12.5", "nan", "1.25e1", "12.500"],
             "numerator": ["1_0", "1.00000001", " 1", "inf", "+1e0", "1.000", "1.0000000005"],
             "denominator": ["0_8", "8.00000001", " 8", "nan", "8e0", "8.000"],
             "weight": ["0_1", "1.00000001", " 1", "nan", "1.e0", "1.000", "1.0000000004"]}
    for field, values in cases.items():
        path = out/("membership.csv" if field=="weight" else "product_month.csv")
        original = path.read_bytes()
        for index, value in enumerate(values):
            with test.subTest(field=field, value=value):
                with path.open() as stream:
                    rows = list(csv.DictReader(stream))
                for r in rows:
                    if r["unit"]==unit and r.get("kept","1")=="1":
                        r[field] = value
                try:
                    with path.open("w", newline="") as stream:
                        writer = csv.DictWriter(stream, list(rows[0]), lineterminator="\n")
                        writer.writeheader()
                        writer.writerows(rows)
                    if index==6:
                        expected = ("product_month.csv",unit,"x" if field=="numerator" else "denominator")
                    elif index in (4,5):
                        expected = ()
                    else:
                        expected = (path.name, "n010100" if field=="weight" else unit, field)
                    outcome(test, field+"="+value, run(root,"--artifacts",run_path), *expected)
                finally:
                    path.write_bytes(original)
    bulletin = root/"data/bulletins.csv"
    raw = bulletin.read_bytes()
    for seq in ("1","0","-1","1.0"):
        with test.subTest(seq=seq), ExitStack() as stack:
            try:
                with bulletin.open() as stream:
                    rows = list(csv.DictReader(stream))
                next(r for r in rows if r["notice_id"]=="n010108")["seq"] = seq
                with bulletin.open("w", newline="") as stream:
                    writer = csv.DictWriter(stream, list(rows[0]), lineterminator="\n")
                    writer.writeheader()
                    writer.writerows(rows)
                stack.enter_context(patch(root,linked(root,"data/bulletins.csv",None)))
                outcome(test, "seq="+seq, run(root,"--artifacts",run_path),"bulletins.csv","n010108","seq")
            finally:
                bulletin.write_bytes(raw)
    outcome(test, "tables recovery", run(root,"--artifacts",run_path))


def exact_sources(test,root):
    path = root/"hypotheses.json"
    original = path.read_bytes()
    for value in ("0.0100000005","0.010000000005","0.0100000000000000001"):
        with test.subTest(high=value):
            try:
                path.write_bytes(original.replace(b'"high": 0.01',b'"high": '+value.encode()))
                test.assertNotEqual(path.read_bytes(),original)
                outcome(test,"wide "+value,run(root),"hypotheses.json","equivalence.high")
            finally:
                path.write_bytes(original)
    for index,field,value in [(0,"sample.sha256","0"*64),(4,"equivalence",dict(low=-100,high=100)),
                              (1,"sample.sha256","0"*64),(1,"sample.sha256",load(root/"expected.json")
                              ["specs"]["by_term"]["x"]["s003"]["attempts"][-1]["sample_sha256"])]:
        cases = load(path)
        case = cases[index]
        if field=="equivalence":
            case["prediction"][field] = value
        else:
            case["prediction"]["sample"]["sha256"] = value
        with test.subTest(case=case["id"],value=value), patch(root,{"hypotheses.json":cases}):
            outcome(test,case["id"]+" "+field,run(root),"hypotheses.json",case["id"],field)
    outcome(test,"hypothesis recovery",run(root))
