"""The comparison refuses a core that answers wrongly. The answers are made up here."""
import copy
from pathlib import Path
import sys
import unittest

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))
import compare
from check import canonical, read

WANTED = read(ROOT/"expected.json")
GRAPH = read(ROOT/"graph.json")
RUN = {"study": compare.STUDY, "kind": "run", "id": "run-1", "version": 0, "sha256": "1"*64}
BASE = compare.based(RUN, {n: {"kind": "measure", "id": n, "version": 1} for n in GRAPH["time"]})
PARTS = {"speed": "speed-resp", "urgency": "urgency", "speed:urgency": "w-urgency", "resp": "resp-intent"}


def signed(x, rerun):
    return x | {"id": canonical({"run": rerun["run"], "equation": rerun["equation"], "mapping": x["mapping"], "lever": x["lever"]})}


def factor(node):
    return {"node": node, "measure": {"kind": "measure", "id": node, "version": 1}, "name": node, "source": {"kind": "column", "table": "data/panel.csv", "column": node}}


def term(name):
    return {"elements": [PARTS.get(name, name)], "term": name, "factors": [factor(n) for n in name.split(":")]}


def option(rerun, value):
    """A repetition of the run as the core offers it."""
    lever = {"lever": "spec", "flag": "--spec", "old": "full", "value": value}
    terms = sorted(compare.SPECS["--spec"][value]["terms"])
    words = lambda spec: ["/usr/bin/python3", "estimate.py", "--spec", spec]
    mapping = {"equation": rerun["equation"], "outcome": factor(rerun["equation"]), "terms": [*map(term, terms)], "fixed_effects": [], "lever": lever}
    return signed({"lever": lever, "mapping": mapping, "terms": terms, "argv_diff": {"before": words("full"), "after": words(value)}}, rerun)


def kind(name):
    return {"w": "moderation", "joint": "joint", "ctl": "control"}.get(name.split("-")[0], "edge")


def answer(step):
    """A preview as the core gives it, made from what a step expects."""
    want = compare.expected(WANTED["models"], step, GRAPH["focal"])
    elsewhere = compare.ELSEWHERE.get(step)
    equations = [{"outcome": factor(name), "terms": [term(t) | {"kind": "", "blocked": []} for t in terms],
                  "blocked": want["blocked"] if elsewhere in (None, name) else []} for name, terms in want["equations"].items()]
    ids = {"added": want["added"], "removed": want["removed"], "pending": [x["id"] for x in want["pending"]]}
    active = lambda name: {"id": name, "moderator": name[2:], "target": "speed-resp", "was": None, "status": "active"}
    model = {"edges": [], "moderations": [dict(x, question="") for x in want["pending"]], "joints": [], "controls": []}
    if step != "reverse":
        model["edges"].append({"id": "speed-resp", "from": "speed", "to": "resp"})
    if step == "drop_other":  # it was there before
        model["moderations"].append(active("w-urgency"))
    for name in want["added"]:
        if not any(x["id"] == name for x in model[kind(name)+"s"]):
            model[kind(name)+"s"].append(active(name) if kind(name) == "moderation" else {"id": name, "from": "", "to": ""})
    rerun = {"run": RUN, "equation": want["equation"], "state": want["proposal"], "gap": want["gap"]}
    return {"model": model, "changes": [{"kind": k, "element": {"id": i, "kind": kind(i)}} for k in ids for i in ids[k]], "equations": equations,
            "roles": {n: [r for r, held in want["roles"].items() if n in held] for held in want["roles"].values() for n in held},
            "sample": [{"outcome": "resp", "before": want["before"], "after": want["after"],
                        "excluded": [{"key": k} for k in want["excluded"]], "readmitted": want["readmitted"]}],
            "reruns": [rerun | {"options": [option(rerun, o) for o in want["options"]]}], "retime": want["retime"]}


class Core:
    """Keeps the reviews of one claim, and may keep something else than it was told."""

    def __init__(self, claim, tamper=lambda line: None):
        self.lines = [{"seq": 1, "kind": "opened", "target": claim}]
        self.tamper = tamper

    def get(self, path):
        assert path == "library/reviews"
        return {"reviews": copy.deepcopy(self.lines)}

    def post(self, path, base_seq, reason, keep, **line):
        assert path == "library/reviews" and base_seq == len(self.lines) and reason
        line = {"seq": base_seq+1, "kind": "settled", **line, "keep": {"statistics": None, **keep}}
        self.tamper(line)
        self.lines.append(line)


class Comparison(unittest.TestCase):
    def compare(self, step, change=lambda effect: None):
        effect = answer(step)
        change(effect)
        compare.compared(effect, WANTED["models"], step, GRAPH["focal"], BASE)

    def test_steps(self):
        for step in (s["id"] for s in GRAPH["steps"]):
            with self.subTest(step):
                self.compare(step)

    def test_blocked_and_ready(self):
        def ready(effect):
            effect["reruns"][0].update(state="ready", options=[option(effect["reruns"][0], "reduced")])
        for step in ("cycle", "early", "reverse", *compare.ELSEWHERE):
            with self.subTest(step), self.assertRaises(ValueError):
                self.compare(step, ready)

    def test_options_of_a_blocked_equation(self):
        with self.assertRaises(ValueError):
            self.compare("cycle", lambda effect: effect["reruns"][0].update(options=[option(effect["reruns"][0], "reduced")]))

    def refuses(self, step, wrong):
        for name, change in wrong.items():
            with self.subTest(name), self.assertRaises(ValueError):
                self.compare(step, change)

    def test_an_equation_twice(self):
        blocked = lambda name: {"outcome": {"node": name}, "terms": [{"term": "speed", "blocked": []}], "blocked": ["cycle"]}
        self.refuses("one", {f"{name} {where}": lambda effect, name=name, where=where: effect["equations"].insert(where, blocked(name))
                             for name in ("resp", "intent") for where in (0, 9)})

    def test_an_element_twice(self):
        self.refuses("full", {"added": lambda effect: effect["changes"].append(effect["changes"][0]), "sample": lambda effect: effect["sample"].append(effect["sample"][0]),
                              "rerun": lambda effect: effect["reruns"].append(effect["reruns"][0]),
                              "in the model": lambda effect: effect["model"]["moderations"].append(effect["model"]["moderations"][0]),
                              "not in the model": lambda effect: effect["model"].update(moderations=[])})

    def test_pending_moderation(self):
        def edit(**fields):
            return lambda effect: effect["model"]["moderations"][0].update(fields)
        self.refuses("reverse", {"still active": edit(status="active", target="resp-speed"), "active without a target": edit(status="active"),
                                 "another target": edit(target="resp-speed"), "another former target": edit(was="resp-intent"), "no former target": edit(was=None),
                                 "another moderator": edit(moderator="speed"), "unknown state": edit(status="open"),
                                 "not said": lambda effect: effect.update(changes=[c for c in effect["changes"] if c["kind"] != "pending"]),
                                 "gone": lambda effect: effect["model"]["moderations"].pop()})
        self.refuses("full", {"nobody said so": edit(status="pending", target=None, was="speed-resp")})

    def test_option(self):
        def edit(change, sign=False):
            def f(effect):
                rerun = effect["reruns"][0]
                x = copy.deepcopy(rerun["options"][0])
                change(x)
                rerun["options"] = [signed(x, rerun) if sign else x]
            return f
        def part(x, name):
            return next(t for t in x["mapping"]["terms"] if t["term"] == name)
        def elsewhere(effect):
            rerun = effect["reruns"][0]
            rerun["run"] = dict(RUN, id="run-2")
            rerun["options"] = [signed(x, rerun) for x in rerun["options"]]
        wrong = {"another flag": lambda x: x["lever"].update(flag="--other"), "another lever": lambda x: x["lever"].update(lever="rule"),
                 "another old value": lambda x: x["lever"].update(old="missing"), "another value": lambda x: x["lever"].update(value="missing"),
                 "its own value": lambda x: x["lever"].update(value="full"), "an unknown value": lambda x: x["lever"].update(value="small"),
                 "another lever in the mapping": lambda x: x["mapping"].update(lever=dict(x["lever"], value="missing")),
                 "another equation": lambda x: x["mapping"].update(equation="intent"), "another outcome": lambda x: x["mapping"].update(outcome={"node": "intent"}),
                 "other terms": lambda x: x.update(terms=["speed"]), "a term twice": lambda x: x["terms"].append("speed"),
                 "other terms in the mapping": lambda x: x["mapping"]["terms"].pop(),
                 "the command before": lambda x: x["argv_diff"].update(before=["/usr/bin/python3", "estimate.py", "--spec", "missing"]),
                 "the command after": lambda x: x["argv_diff"].update(after=["/usr/bin/python3", "estimate.py", "--spec", "missing"]),
                 "more in the command": lambda x: x["argv_diff"]["after"].append("--force"),
                 "the lever twice in both commands": lambda x: [words.extend(["--spec", "full"]) for words in x["argv_diff"].values()],
                 "a word before both": lambda x: [words.insert(0, "env") for words in x["argv_diff"].values()],
                 "an element that is not there": lambda x: part(x, "speed:urgency").update(elements=["w-nobody"]),
                 "the element of another term": lambda x: part(x, "speed:urgency").update(elements=["speed-resp"]), "no element": lambda x: part(x, "speed").update(elements=[]),
                 "another factor": lambda x: part(x, "speed:urgency")["factors"].__setitem__(1, factor("trust")),
                 "no factors": lambda x: part(x, "speed:urgency").update(factors=[]), "a factor twice": lambda x: part(x, "speed")["factors"].append(factor("speed")),
                 "another measure": lambda x: part(x, "speed")["factors"][0].update(measure=factor("trust")["measure"]),
                 "another version of a measure": lambda x: part(x, "speed")["factors"][0]["measure"].update(version=2),
                 "another column": lambda x: part(x, "speed")["factors"][0]["source"].update(column="trust"),
                 "another table": lambda x: part(x, "speed")["factors"][0]["source"].update(table="data/shuffled.csv"),
                 "another name": lambda x: part(x, "speed")["factors"][0].update(name="trust"),
                 "another measure of the outcome": lambda x: x["mapping"]["outcome"].update(measure=factor("intent")["measure"]),
                 "a fixed effect": lambda x: x["mapping"].update(fixed_effects=["person"]), "something else in the mapping": lambda x: x["mapping"].update(weights="w")}
        self.refuses("one", {name: edit(change, sign=True) for name, change in wrong.items()} | {"no id": edit(lambda x: x.update(id="")),
                     "the id of another run": edit(lambda x: x.update(id=signed(x, {"run": {"id": "run-2"}, "equation": "resp"})["id"])),
                     "another run, also in the id": elsewhere,
                     "an equation with another factor": lambda effect: effect["equations"][[e["outcome"]["node"] for e in effect["equations"]].index("resp")]["terms"][0]["factors"][0].update(node="trust"),
                     "twice": lambda effect: effect["reruns"][0]["options"].append(effect["reruns"][0]["options"][0])})
        self.refuses("drop_target", {"another run, and no option": lambda effect: effect["reruns"][0].update(run=dict(RUN, id="run-2"))})

    def test_another_equation_is_blocked(self):
        def elsewhere(effect):
            for e in effect["equations"]:
                e["blocked"] = WANTED["models"]["cycle"]["blocked"] if e["outcome"]["node"] == "intent" else []
        with self.assertRaises(ValueError):
            self.compare("cycle", elsewhere)
        def focal(effect):
            for e in effect["equations"]:
                e["blocked"] = WANTED["models"]["blank"]["blocked"] if e["outcome"]["node"] == "resp" else []
        with self.assertRaises(ValueError):
            self.compare("blank", focal)

    def test_run_of_another_equation(self):
        with self.assertRaises(ValueError):
            self.compare("one", lambda effect: effect["reruns"][0].update(equation="intent"))

    def test_direction(self):
        view = {"theory": {"o": "distinguishes"}, "competing": True, "supported": [], "undecided": True}
        compare.outlook(view, WANTED["story"])
        for wrong in ({"theory": {"o": "shared"}}, {"theory": {"o": "unknown"}}, {"theory": {}}, {"competing": False}, {"supported": ["e0"]}, {"undecided": False}):
            with self.subTest(wrong), self.assertRaises(ValueError):
                compare.outlook(view | wrong, WANTED["story"])

    def test_branches(self):
        fork = next(s["op"] for s in GRAPH["steps"] if s["id"] == "serial_a")
        self.assertEqual([compare.branch([1, 2, 3], fork), compare.branch([1], {"kind": "add_edge"})], [2, 1])
        for rows, op in (([1, 2], fork), ([1, 2, 3, 4], fork), ([1, 2], {"kind": "add_edge"}), ([], {"kind": "add_edge"})):
            with self.subTest(rows), self.assertRaises(ValueError):
                compare.branch(rows, op)

    def test_kept(self):
        support, review = ["coef", "scale", "other"], {"settles": [1], "keep": ["other"]}
        self.assertEqual(compare.reviewed(Core("mixed"), "mixed", support, review), ["other"])
        kept = compare.reviewed(Core("mixed", lambda line: line["keep"].update(passages=[0])), "mixed", support, review)
        self.assertNotEqual(kept, WANTED["literature"]["changes"][0]["kept"])
        for name, passages in {"the last one from behind": [-1], "beyond the end": [3], "twice": [2, 2], "a truth": [True], "no number": ["2"]}.items():
            with self.subTest(name), self.assertRaises(ValueError):
                compare.reviewed(Core("mixed", lambda line: line["keep"].update(passages=passages)), "mixed", support, review)
        for name, tamper in {"state": lambda line: line.update(state="revised"), "review": lambda line: line.update(settles=[2]),
                             "statistic": lambda line: line["keep"].update(statistics=[0])}.items():
            with self.subTest(name), self.assertRaises(ValueError):
                compare.reviewed(Core("mixed", tamper), "mixed", support, review)


if __name__ == "__main__":
    unittest.main()
