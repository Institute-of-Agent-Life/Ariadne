"""Play the synthetic story on the real core, through its routes and commands, and
compare what it answers with expected.json. Nothing here is written to an example."""
import base64
import hashlib
import http.client
import json
from pathlib import Path
from typing import NamedTuple
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))
from check import canonical, equal, need, read, sha
from live import baseline

STUDY = {"id": "p10-literature", "synthetic": True}
QUERY = "?study=p10-literature&synthetic=true"
BRANCHES = ["parallel", "serial_a", "serial_b"]
# The script stops a whole step for one blocked equation, and the core only the runs
# of that equation. In these steps it is another one than that of the run, so the
# core has to answer as in a step that leaves the equation of the run the same.
ELSEWHERE = {"linear": "intent", "blank": "intent", "scale": "intent"}
# What the runs of the example can be repeated with.
LEVERS, SPECS = read(ROOT/"levers.json"), read(ROOT/"model.json")["flags"]


def only(rows, path):
    """The one row of an answer that should have no other."""
    rows = [*rows]
    need(len(rows) == 1, f"{path}: {len(rows)} instead of one")
    return rows[0]


def by(rows, key, path):
    """The rows by name. A second one of a name would hide the first."""
    out = {}
    for row in rows:
        need(key(row) not in out, f"{path}: {key(row)} twice")
        out[key(row)] = row
    return out


class Core:
    """One core with a workspace of its own."""

    def __init__(self, cli, runs, work):
        self.cli, self.runs, self.work, self.n = cli, runs, work, 0

    def __enter__(self):
        self.process = subprocess.Popen([self.cli, "serve", "-runs", self.runs, "-workspace", self.work],
                                        stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
        info = json.loads(self.process.stdout.readline())
        self.host, self.token = info["url"].removeprefix("http://"), info["token"]
        return self

    def __exit__(self, *_):
        self.process.stdin.close()
        try:
            self.process.wait(30)
        except subprocess.TimeoutExpired:
            self.process.kill()
            self.process.wait()
        self.process.stdout.close()

    def ask(self, method, path, body=None):
        link = http.client.HTTPConnection(self.host, timeout=120)
        try:
            link.request(method, "/v1/"+path, None if body is None else json.dumps(body),
                         {"Authorization": "Bearer "+self.token, "Content-Type": "application/json"})
            answer = link.getresponse()
            return answer.status, json.loads(answer.read())
        finally:
            link.close()

    def get(self, path, query=QUERY):
        code, value = self.ask("GET", path+query)
        need(code == 200, f"GET {path}: {code} {value}")
        return value

    def post(self, path, study=STUDY, **body):
        code, value = self.send(path, study, **body)
        need(code == 200, f"POST {path}: {code} {value}")
        return value

    def send(self, path, study=STUDY, **body):
        self.n += 1
        return self.ask("POST", path, {"study": study, "request_id": f"compare-{self.n}", **body})

    def look(self, path, **body):
        code, value = self.ask("POST", path, {"study": STUDY, **body})
        need(code == 200, f"POST {path}: {code} {value}")
        return value


def command(core, *words):
    """The commands work on the same stores as the core."""
    p = subprocess.run([core.cli, *words, "-runs", core.runs, "-workspace", core.work, "-study", STUDY["id"], "-synthetic"],
                       capture_output=True, text=True, stdin=subprocess.DEVNULL, timeout=120)
    need(p.returncode == 0, f"{words}: {p.stderr}")
    return json.loads(p.stdout)


def upload(core, path):
    data = path.read_bytes()
    at = core.post("library/uploads", name=path.name, size=len(data), sha256=sha(path))["upload_id"]
    for call, body in (("chunks", {"index": 0, "data": base64.b64encode(data).decode()}), ("finish", None)):
        code, value = core.ask("POST", f"library/uploads/{at}/{call}", body)
        need(code == 200, f"{path.name} {call}: {value}")
    kind = {".pdf": "pdf", ".html": "html", ".txt": "text"}[path.suffix]
    return {"sha256": sha(path), "kind": kind}


def literature(core, doc, wanted):
    sources, passages, claims = {}, {}, {}
    links = {a: {"kind": kind, "source": b} for a, kind, b in doc["links"]}
    for name in sorted(doc["sources"], key=lambda k: (k in links, k)):
        relations = [dict(links[name], source=sources[links[name]["source"]])] if name in links else []
        s = doc["sources"][name]
        sources[name] = core.post("library/sources", id=name, title=name, edition=s["edition"],
                                  file=upload(core, ROOT/s["path"]), relations=relations)["ref"]
    checks = {}
    for name, q in doc["quotes"].items():
        p = core.post("library/passages", id=name, source=sources[q["source"]], quote=q["quote"], span=q["span"],
                      loc={"page": q["page"], "paragraph": q["paragraph"]}, corrected=q["corrected"])
        passages[name], checks[name] = p["ref"], p["content"]["check"]
    equal(checks, wanted["quotes"], "literature.quotes")
    works = core.get("library/sources")["works"]
    for key in ("articles", "independent", "work"):
        equal(works[key], wanted[key], "literature."+key)
    changed = {name: [p["old"]["paragraph"] for p in core.get("library/sources/s2/changes", f"{QUERY}&from={name}")["paragraphs"]]
               for name in wanted["changed"]}
    equal(changed, wanted["changed"], "literature.changed")

    stat = dict(doc["stat"], passage=passages["survey"])
    for name, c in doc["claims"].items():
        cited = [{"ref": passages[p], "role": role} for role in ("support", "background") for p in c[role]]
        said = core.post("library/claims", id=name, text="合成主張 "+name, relation=c["relation"], scope={"design": "survey"},
                         strength="unclear", measurable="pending", passages=cited, statistics=[stat] if name == "survey" else [])
        if name == "survey":
            equal(only(said["content"]["statistics"], "statistics")["check"], wanted["statistic"], "literature.statistic")
        claims[name] = core.post(f"library/claims/{name}/adopt", base_version=1, reason="讀過原文")["ref"]
    ids = {json.dumps(ref, sort_keys=True): name for name, ref in [*claims.items(), *passages.items()]}
    named = lambda ref: ids[json.dumps(ref, sort_keys=True)]

    for i, c in enumerate(doc["corrections"]):
        affected = {"by_diff": sources[c["by_diff"]]} if "by_diff" in c else {"passages": [passages[p] for p in c["passages"]]}
        impact = core.post(f"library/sources/{c['source']}/status", status=c.get("status", "corrected"),
                           reason=c["reason"], target=sources[c["source"]], affected=affected)["impact"]
        touched = by(impact["claims"], lambda x: named(x["claim"]), "claims")
        states = dict.fromkeys(claims, "unchanged") | {name: x["state"] for name, x in touched.items()}
        want = wanted["changes"][i]
        equal(sorted(map(named, impact["passages"])), want["passages"], f"literature.changes[{i}].passages")
        equal(states, want["status"], f"literature.changes[{i}].status")
        equal([named(x["claim"]) for x in impact["claims"] if x["hint"]], want["hints"], f"literature.changes[{i}].hints")

    # Each correction opened a review of its own, and one is settled at a time.
    mixed = lambda: only(core.get("library/claims", QUERY+"&id=mixed")["claims"], "mixed")["usable"]
    for i, review in enumerate(doc["reviews"]):
        need("review_open" in mixed()["reasons"], "mixed is under review")
        equal(reviewed(core, claims["mixed"], doc["claims"]["mixed"]["support"], review), wanted["changes"][i]["kept"],
              f"literature.changes[{i}].kept")
    need("review_open" not in mixed()["reasons"], "mixed was reviewed")
    return sources


def reviewed(core, claim, support, review):
    """Settle one review, and read from the core what it kept of the claim."""
    lines = core.get("library/reviews")["reviews"]
    opened = [x["seq"] for x in lines if x["kind"] == "opened" and x["target"] == claim]
    settles = [opened[n-1] for n in review["settles"]]
    core.post("library/reviews", target=claim, base_seq=len(lines), settles=settles, state="kept",
              keep={"passages": [support.index(p) for p in review["keep"]]}, reason="重讀原文")
    now = core.get("library/reviews")["reviews"]
    equal(now[:-1], lines, "reviews before")
    line = now[-1]
    equal([line[k] for k in ("kind", "target", "state", "settles")], ["settled", claim, "kept", settles], "review")
    need(not line["keep"]["statistics"], "no statistic was kept")
    kept = line["keep"]["passages"]
    need(all(type(n) is int and 0 <= n < len(support) for n in kept) and len({*kept}) == len(kept), f"kept passages {kept} of {len(support)}")
    return [support[n] for n in kept]


def dictionary(core, graph, run):
    """The constructs of the story, each with the measure that it declares."""
    constructs, measures = {}, {}

    def measure(name, of, file, column):
        items = graph["items"].get(column)
        measures[name] = core.post("dictionary/measures", id=name, construct=constructs[of], kind="column",
                                   column={"run": run, "file": file, "column": column, "variable": ""},
                                   scale={"name": column, "items": [items]} if items else None)["ref"]
    for name in graph["time"]:
        meaning = {} if name == "blank" else {"definition": {"text": name+" 的定義"}}
        constructs[name] = core.post("dictionary/constructs", id=name, name=name, **meaning)["ref"]
        if name == "scale":
            measures[name] = core.post("dictionary/measures", id=name, construct=constructs[name], kind="scale",
                                       scale={"name": "原文量表", "items": ["題項"]})["ref"]
        elif name != "blank":
            measure(name, name, "data/panel.csv", name)
    for name, file, column in (("copy", "data/panel.csv", "copy"), ("linear", "data/panel.csv", "linear"), ("shuffled", "data/shuffled.csv", "copy")):
        measure(name, "ability", file, column)
    return constructs, measures


class Models:
    def __init__(self, core, graph, constructs, measures):
        self.core, self.graph, self.constructs, self.measures = core, graph, constructs, measures
        self.steps = {s["id"]: s for s in graph["steps"]}

    def node(self, name):
        return {"id": name, "construct": self.constructs[name], "measure": self.measures.get(name), "time": self.graph["time"][name]}

    def base(self, name):
        edges = [dict(zip(("from", "to"), e.split("-")), id=e, expected="+") for e in self.graph["initial"]]
        nodes = dict.fromkeys(n for e in self.graph["initial"] for n in e.split("-"))
        return self.core.post("models", id=name, nodes=[self.node(n) for n in nodes], edges=edges)["ref"]

    def translate(self, model, op):
        """Write an operation of the script with the whole elements that it adds."""
        op = {k: v for k, v in op.items() if k != "branch"}
        known = {n["id"] for n in model["nodes"]}
        node = lambda name: name if name in known else self.node(name)
        kind = op["kind"]
        if kind == "fork_order":
            op["mediators"] = [node(n) for n in op["mediators"]]
        elif kind in ("insert_mediator", "add_moderation", "add_control"):
            op["node"] = node(op["node"])
        elif kind == "remove_control":
            op = {"kind": kind, "control": "ctl-"+op["node"]}
        elif kind == "redefine":
            op = {"kind": kind, "element": op["element"], "fields": {"measure": self.measures[op["column"]]}}
        elif kind == "add_edge":
            a, b = op["edge"].split("-")
            op = {"kind": kind, "edge": {"id": op["edge"], "from": a, "to": b, "expected": "?"}}
            if a not in known:
                op = {"kind": "batch", "ops": [{"kind": "add_node", "node": self.node(a)}, op]}
        return op

    def preview(self, at, op):
        shown = self.core.get("models/"+at["id"])
        op = self.translate(shown["model"], op)
        return op, self.core.look(f"models/{at['id']}/preview", base_version=at["version"], op=op)

    def apply(self, at, op):
        done, p = self.preview(at, op)
        made = self.core.post(f"models/{at['id']}/apply", base_version=at["version"], op=done,
                              preview_sha256=p["preview_sha256"], reason="合成劇本")
        if op["kind"] != "fork_order":
            return only((o["ref"] for o in made["outputs"] if o["ref"]["kind"] == "model"), "models made")
        fork = only((o for o in made["outputs"] if o["ref"]["kind"] == "fork"), "forks made")
        return branch(fork["content"]["branches"], op)["model"]

    def reach(self, step, name):
        """Draw a model of its own up to one step."""
        if step == "base":
            return self.base(name)
        s = self.steps[step]
        return self.apply(self.reach(s["parent"], name), s["op"])


def branch(rows, op):
    """The answer about one branch. Only a fork of the order has more than one."""
    if op["kind"] != "fork_order":
        return only(rows, op["kind"])
    need(len(rows) == len(BRANCHES), f"{len(rows)} branches")
    return rows[BRANCHES.index(op.get("branch", "parallel"))]


class Base(NamedTuple):
    """What the runs of the example were made with. None of it comes from an answer."""
    run: dict       # the run that the columns are read from
    argv: list      # its command, as the manifest has it
    fixed: list     # the fixed effects that its model declares
    measures: dict  # of each node
    table: str

    def factor(self, node):
        return {"node": node, "measure": self.measures[node], "name": node, "source": {"kind": "column", "table": self.table, "column": node}}

    def term(self, model, focal, name):
        nodes = sorted(name.split(":"))
        return {"term": ":".join(nodes), "elements": [stands(model, focal, nodes)], "factors": [self.factor(n) for n in nodes]}


def based(run, measures):
    steps = read(ROOT/"full.manifest.json")["steps"]
    return Base(run, only(only(steps, "steps")["pipeline"], "pipeline"), read(ROOT/"model.json")["base"]["fixed_effects"], measures, "data/panel.csv")


def stands(model, focal, nodes):
    """The part of a drawn model that a term with these nodes stands for."""
    edges = {e["id"]: e for e in model["edges"] if e["to"] == focal}
    active = [w for w in model["moderations"] if w["status"] == "active" and w["target"] in edges]
    if len(nodes) == 1:
        found = [i for i, e in edges.items() if [e["from"]] == nodes] or [w["moderator"] for w in active if [w["moderator"]] == nodes]
    else:
        found = [w["id"] for w in active if sorted([w["moderator"], edges[w["target"]]["from"]]) == nodes]
    return only(found, "parts of "+":".join(nodes))


def written(rows):
    """The terms of an equation or a mapping, whatever order they and their factors have."""
    return sorted(({"term": ":".join(sorted(t["term"].split(":"))), "elements": t["elements"], "factors": sorted(t["factors"], key=lambda f: f["node"])}
                   for t in rows), key=lambda t: t["term"])


def told(option, rerun, equations, model, base):
    """What a run could be repeated with, once all that the option says about that agrees."""
    lever, mapping, argv = option["lever"], option["mapping"], option["argv_diff"]
    declared = only((x for x in LEVERS["levers"] if x["kind"] == "model"), "levers")
    old = declared["default"]
    equal(lever, {"lever": declared["id"], "flag": declared["flag"], "old": old, "value": lever["value"]}, "option.lever")
    need(lever["value"] != old and lever["value"] in declared["values"], f"option.lever.value {lever['value']}")
    focal = rerun["equation"]
    need(focal in equations, f"option.equation {focal}")
    equation = equations[focal]
    terms = [base.term(model, focal, t) for t in SPECS[declared["flag"]][lever["value"]]["terms"]]
    terms.sort(key=lambda t: t["term"])
    # The mapping says the same as the equation, and both what the study declared.
    equal({"outcome": equation["outcome"], "terms": written(equation["terms"])}, {"outcome": base.factor(focal), "terms": terms}, "option.equation")
    equal(dict(mapping, terms=written(mapping["terms"])),
          {"equation": focal, "outcome": base.factor(focal), "terms": terms, "fixed_effects": base.fixed, "lever": lever}, "option.mapping")
    equal(sorted(option["terms"]), [t["term"] for t in terms], "option.terms")
    given = lambda value: [declared["flag"], *declared["values"][value]["argv"]]
    at = base.argv.index(declared["flag"])
    need(base.argv.count(declared["flag"]) == 1 and base.argv[at:at+len(given(old))] == given(old), "the manifest gives the lever once")
    equal(argv, {"before": base.argv, "after": [*base.argv[:at], *given(lever["value"]), *base.argv[at+len(given(old)):]]}, "option.argv_diff")
    equal(option["id"], canonical({"run": base.run, "equation": focal, "mapping": mapping, "lever": lever}), "option.id")
    return lever["value"]


def judged(effect, base):
    """Write a previewed change with the names of the script, and as the core gave it."""
    model = effect["model"]
    held = {kind: by(model[kind+"s"], lambda x: x["id"], "model."+kind) for kind in ("edge", "moderation", "joint", "control")}
    def changes(kind):
        rows = [c["element"] for c in effect["changes"] if c["kind"] == kind and c["element"]["kind"] != "node"]
        for x in rows:  # what the change says about an element, the model that comes with it says too
            need((x["id"] in held[x["kind"]]) == (kind != "removed"), f"{x['kind']} {x['id']} was {kind}")
        return sorted(by(rows, lambda x: x["id"], kind))
    pending = sorted(({k: x[k] for k in ("id", "moderator", "target", "was", "status")} for x in held["moderation"].values() if x["status"] != "active"),
                     key=lambda x: x["id"])
    for x in held["moderation"].values():
        need((x["target"] in held["edge"]) == (x["status"] == "active"), f"target of {x['id']}")
    equal(changes("pending"), [x["id"] for x in pending], "changes.pending")
    equations = by(effect["equations"], lambda e: e["outcome"]["node"], "equations")
    stopped = {name: {*e["blocked"], *(b for t in e["terms"] for b in t["blocked"]),
                      *{"collinear"}.intersection((e.get("estimable") or {}).get("reasons", []))} for name, e in equations.items()}
    terms = {name: sorted(t["term"] for t in e["terms"]) for name, e in equations.items()}
    roles = {role: sorted(n for n, held in effect["roles"].items() if role in held) for role in ("mediator", "moderator", "control")}
    sample = only((s for s in effect["sample"] if s["outcome"] == "resp"), "sample")
    rerun = only(effect["reruns"], "reruns")
    equal(rerun["run"], base.run, "reruns.run")
    gap = rerun["gap"] and {k: sorted(rerun["gap"][k] or []) for k in ("missing_terms", "extra_terms")}
    return {"added": changes("added"), "removed": changes("removed"), "pending": pending, "equations": terms, "roles": roles,
            "blocked": sorted(set().union(*stopped.values())), "stopped": sorted(k for k, why in stopped.items() if why),
            "equation": rerun["equation"], "retime": sorted(effect["retime"]), "proposal": rerun["state"],
            "options": sorted(told(o, rerun, equations, model, base) for o in rerun["options"] or []), "gap": gap, "before": sample["before"], "after": sample["after"],
            "excluded": sorted(x["key"] for x in sample["excluded"]), "readmitted": sorted(sample["readmitted"])}


def expected(wanted, step, focal):
    """What the core should answer to a step of the script."""
    want = dict(wanted[step])
    want["equations"] = {k: sorted(v) for k, v in want["equations"].items()}
    terms = want["equations"].get(focal)
    want["equation"] = focal if terms else ""
    if step in ELSEWHERE:
        need(want["blocked"], step+" is blocked")
        same = [w for w in wanted.values() if not w["blocked"] and sorted(w["equations"].get(focal, [])) == terms]
        need(same, step+" has a step to compare with")
        for w in same:
            equal([w[k] for k in ("proposal", "options", "gap")], [same[0][k] for k in ("proposal", "options", "gap")], step)
        want.update({k: same[0][k] for k in ("proposal", "options", "gap")})
    want["pending"] = sorted(want["pending"], key=lambda x: x["id"])
    for key in ("added", "removed", "blocked", "retime", "options", "excluded", "readmitted"):
        want[key] = sorted(want[key])
    want["gap"] = want["gap"] and {k: sorted(v) for k, v in want["gap"].items()}
    return want


def compared(effect, wanted, step, focal, base):
    got, want = judged(effect, base), expected(wanted, step, focal)
    stopped = got.pop("stopped")
    equal(got, {k: want[k] for k in got}, "models."+step)
    if step in ELSEWHERE:
        equal(stopped, [ELSEWHERE[step]], f"models.{step}.stopped")
    elif want["blocked"] and want["equation"]:
        need(focal in stopped, f"models.{step} stops the equation of the run")


def models(core, m, wanted, base):
    for i, step in enumerate(m.graph["steps"]):
        at = m.reach(step["parent"], f"step-{i}")
        _, p = m.preview(at, step["op"])
        compared(branch(p["after"], step["op"]), wanted, step["id"], m.graph["focal"], base)


def independent(core, m, wanted):
    for name, want in wanted.items():
        at = m.base("pair-"+name)
        own, m.measures["ability"] = m.measures["ability"], m.measures[name]
        try:
            m.apply(at, m.steps["parallel"]["op"])
        finally:
            m.measures["ability"] = own
        fork = only((f for f in core.get("forks")["forks"] if f["content"]["base"]["id"] == at["id"]), "forks of pair-"+name)
        need(len(fork["judgments"]) == len(BRANCHES), "a judgment for each branch")
        equal(fork["judgments"][0]["independent"]["state"], want, "independent."+name)


def searches(core, story, wanted):
    everything = {"study": STUDY, "run": None, "libraries": [{"id": k, "disciplines": v} for k, v in story["libraries"].items()]}
    grant = {"id": "search", "executor_fingerprint": hashlib.sha256(b"ariadne-local").hexdigest(), "action": "search_library",
             "object": {"study": STUDY["id"], "synthetic": STUDY["synthetic"], "runless": everything}, "expires_at": "2099-01-01T00:00:00Z"}
    # The researcher allows this in the window. No command can.
    for path, body in (("policy/"+STUDY["id"], {"base_version": 0, "confirm": "我確認這份策略", "policy": {"study": STUDY["id"], "synthetic": STUDY["synthetic"], "grants": [grant]}}),
                       ("budget", {"base_version": 0, "confirm": "我確認這份額度與價格", "config": {"prices": {"local/search_library": 1}}})):
        code, value = core.ask("POST", path, {"request_id": "allow-"+path[:6], "body": body})
        need(code == 200, f"{path}: {code} {value}")
    got = []
    for q in story["searches"]:
        ask = dict(library=q["library"], discipline=q["discipline"], query="lost" if q["lost"] else q["query"], filters={}, request_id="search-"+q["id"])
        code, out = core.send("library/searches", **ask)
        if code != 200:
            need(code in (403, 409), f"{q['id']}: {code} {out}")
            got.append("denied")
            continue
        if out["state"] == "unverified":
            # The answer was lost. The same request again only finds out.
            code, out = core.send("library/searches", **ask)
            need(code == 200, f"{q['id']}: {out}")
            got.append({"finished": "recovered"}.get(out["state"], out["state"]))
            continue
        shown = only((s for s in core.get("library/searches")["searches"] if s["job"] == out["job"]), q["id"])
        got.append([{"仅摘要": "僅摘要"}.get(x, x) for x in shown["labels"]] or "not_found")
    equal(got, wanted["search"], "story.search")


def beginnings(core, story, sources, wanted):
    """Every way to begin makes a study, and an empty one makes none."""
    given = {"question": {"kind": "question", "original": story["starts"]["question"]["original"], "question": story["starts"]["question"]["question"]},
             "phenomenon": {"kind": "phenomenon", "original": story["starts"]["phenomenon"]["original"], "phenomenon": {"falsifiers": []}},
             "literature": {"kind": "literature", "literature": [{"ref": sources[s]} for s in story["starts"]["literature"]["sources"]]},
             "empty": {}}
    began = {}
    for name, body in given.items():
        # Literature is only known in the study that has it.
        study = STUDY if name == "literature" else {"id": "start-"+name, "synthetic": True}
        code, value = core.send("starts", study, **body)
        need(code in (200, 400), f"start {name}: {code} {value}")
        listed = [s["study"] for s in core.get("starts", "")["studies"]]
        equal(study in listed, code == 200, "story.starts."+name+" listed")
        began[name] = code == 200
    equal(began, wanted["starts"], "story.starts")


def direction(core, story, wanted):
    study = {"id": "direction", "synthetic": True}
    d = story["direction"]
    seen = core.post("starts", study, kind="phenomenon", original=story["starts"]["phenomenon"]["original"],
                     phenomenon={"scene": d["scene"], "falsifiers": d["falsifiers"]})["ref"]
    signs = [*d["predictions"].values()][0]
    core.post("directions", study, id="d", phenomenon=seen, stop_when=d["stop_when"], searched=["fixture"],
              explanations=[{"id": f"e{i}", "text": text, "predictions": [{"observation": "o", "expected": signs[i]}]} for i, text in enumerate(d["explanations"])],
              observations=[{"id": "o", "text": [*d["predictions"]][0], "measurable": "pending"}],
              next_test={"what": d["next_test"], "observations": ["o"]})
    view = only(core.get("directions", "?study=direction&synthetic=true")["directions"], "directions")["outlook"]
    outlook(view, wanted)


def outlook(view, wanted):
    """The explanations compete, and that alone does not say that the observation tells them apart."""
    equal([*view["theory"]], ["o"], "story.direction.observations")
    need(view["competing"] is True, "the explanations compete")
    equal({"distinguishes": view["theory"]["o"] == "distinguishes", "supported": view["supported"], "both": view["undecided"]},
          wanted["direction"], "story.direction")


def drafts(core, m, story, wanted):
    d, step = story["draft"], story["draft"]["model"]
    model = m.reach(step, "drafted")
    asked = {"model": model, "edges": d["edges"], "measures": [m.measures[c] for c in [*d["columns"], *d["order_conditions"][0]]], "factors": d["factors"],
             "planned_contrasts": d["planned_contrasts"], "order_conditions": d["order_conditions"],
             "judgment_rule": {"text": d["rule"]["text"], "test": "合成檢驗"}}
    got = []
    for version, edit in enumerate([{}, *story["draft_edits"]]):
        if "node" in edit:
            factor = {k: edit[k] for k in ("node", "kind", "levels")}
            asked["factors"] = [factor if f["node"] == edit["node"] else f for f in asked["factors"]]
            asked["planned_contrasts"] = edit["planned_contrasts"]
        if "remove_group" in edit:
            asked["dropped"] = [edit["remove_group"]]
        core.post("experiments", id=d["id"], base_version=version, **asked)
        x = only(core.get("experiments", QUERY+"&id="+d["id"])["experiments"], "experiments")
        need(x["experiment"]["sample"]["n"] is None, "nobody chose a sample size")
        equal(x["order"], wanted["order"], "story.order")
        got.append({"groups": x["experiment"]["groups"], "missing": x["missing_contrasts"], "incomplete_factorial": x["incomplete_factorial"]})
    equal(got, wanted["drafts"], "story.drafts")


def timing(cli, tmp, archive, run, graph, wanted):
    """Whether a rule was written before its result was seen, in a core of its own each."""
    look = {"tree": "tree", "coefficient": f"runs/{run['id']}/coefficient"}
    for name, before, after in (("tree", ["tree"], []), ("coefficient", ["coefficient"], []), ("before", [], ["tree"]), ("gap", [], ["tree"])):
        runs, work = tmp/("runs-"+name), tmp/("work-"+name)
        runs.mkdir()
        work.mkdir()
        if name == "gap":  # the run is older than the log
            shutil.copytree(archive, runs, dirs_exist_ok=True)
        with Core(cli, runs, work) as core:
            core.post("starts", kind="question", original="合成問題")
            shutil.copytree(archive, runs, dirs_exist_ok=True)
            for surface in before:
                core.get(look[surface], "")
            m = Models(core, graph, *dictionary(core, graph, run))
            core.post("experiments", id="x", model=m.base("m"), edges=["speed-resp"], measures=[m.measures[c] for c in ("speed", "resp")],
                      judgment_rule={"text": "快速組較高才成立", "test": ""})
            for surface in after:
                core.get(look[surface], "")
            equal(only(core.get("experiments")["experiments"], "experiments")["timing"], wanted[name], "story.timing."+name)


def play(cli, tmp):
    doc, story, graph, wanted = (read(ROOT/(n+".json")) for n in ("literature", "story", "graph", "expected"))
    need(all(x["synthetic"] is True for x in (doc, story, graph, wanted)), "synthetic only")
    runs, work, single = tmp/"runs", tmp/"work", tmp/"single"
    for d in (runs, work, work/"library-scripts", single):
        d.mkdir()
    hits = [{"title": a, "doi": "10.1/"+a, "access": a} for a in story["searches"][0]["access"]]
    found = {"hits": hits, "usage": {"requests": 1}, "provider_request_id": "p-1"}
    for name, disciplines in story["libraries"].items():
        lookup = next(q["lookup"] for q in story["searches"] if q["library"] == name) == "supported"
        script = {"schema": "ariadne.library-script/v1", "about": {"id": name, "disciplines": disciplines, "lookup": lookup, "price": 1},
                  "answers": {"reply": found, "lost": found, "no hits": dict(found, hits=[])}, "lose": ["lost"]}
        (work/"library-scripts"/(name+".json")).write_text(json.dumps(script))
    archives = {}
    for spec in ("full", "reduced", "missing"):
        path = baseline(cli, ROOT/(spec+".manifest.json"), single if spec == "full" else runs)
        archives[spec] = {"study": STUDY, "kind": "run", "id": path.name, "version": 0, "sha256": sha(path/"run.json")}
    # The receipts of both folders are apart, so the first one is made again.
    path = baseline(cli, ROOT/"full.manifest.json", runs)
    run = {"study": STUDY, "kind": "run", "id": path.name, "version": 0, "sha256": sha(path/"run.json")}
    with Core(cli, runs, work) as core:
        sources = literature(core, doc, wanted["literature"])
        beginnings(core, story, sources, wanted["story"])
        direction(core, story, wanted["story"])
        searches(core, story, wanted["story"])
        m = Models(core, graph, *dictionary(core, graph, run))
        models(core, m, wanted["models"], based(run, m.measures))
        independent(core, m, wanted["independent"])
        drafts(core, m, story, wanted["story"])
        for spec, step in graph["mapping"].items():
            at = m.reach(step, "match-"+spec)
            got = command(core, "model", "match", "-id", at["id"], "-equation", graph["focal"], "-run", (run if spec == "full" else archives[spec])["id"])
            equal({"state": got["state"], "missing": sorted(got["terms"]["missing"]), "extra": sorted(got["terms"]["extra"])}, wanted["match"][spec], "match."+spec)
    timing(cli, tmp, single, archives["full"], graph, wanted["story"]["timing"])


def main():
    with tempfile.TemporaryDirectory(prefix="ariadne-p10-compare-") as name:
        tmp = Path(name).resolve()
        cli = tmp/"ariadne"
        subprocess.run(["go", "build", "-o", cli, "./cmd/ariadne"], cwd=ROOT.parents[1], check=True)
        play(cli, tmp)
    print("PASS the real core gives the expected literature, searches, models, matches, drafts and timing")


if __name__ == "__main__":
    main()
