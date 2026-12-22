"""Synthetic premise regressions, using disposable copies and real checker exits."""
from contextlib import contextmanager
from copy import deepcopy
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
from test_revision import ROOT, check, bind, write
import numbers_check


class Premises(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.root = shutil.copytree(ROOT, Path(tmp.name)/"fixture",
                                   ignore=shutil.ignore_patterns("._*", "__pycache__"))
        cls.original = {p:p.read_bytes() for p in cls.root.rglob("*") if p.is_file()}

    @contextmanager
    def restored(self):
        check.compute(self.root,check.documents(self.root))
        try:
            yield
        finally:
            for f, content in self.original.items():
                if f.read_bytes() != content:
                    f.write_bytes(content)
            check.compute(self.root,check.documents(self.root))

    def case(self, name, file, rule, edit):
        with self.subTest(case=name), self.restored():
            path = self.root/file
            if path.suffix == ".csv":
                edit(path)
            else:
                obj = check.read(path)
                edit(obj)
                if file.endswith(".manifest.json"):
                    confirm(obj)
                write(path, obj)
            bind(self.root, path)
            self.assertNotEqual(self.original[path], path.read_bytes())
            p = subprocess.run([sys.executable, "-I", self.root/"check.py"], capture_output=True, text=True)
            self.assertEqual(p.returncode, 1, p.stdout+p.stderr)
            self.assertNotIn("Traceback", p.stderr)
            self.assertIn(file, p.stderr)
            self.assertIn(rule, p.stderr)

    def test_r15_spans(self):
        for name,first,value in (("minus","－0.37","0.37"),("percent","−0.37","−0.37"),
                                 ("opaque","x-1,234.56","234.56"),("decimal","1.96","96")):
            def change(doc):
                line = first+" to −0.05 β = −0.21"+("％" if name=="percent" else "")
                text = line[1:] if name=="minus" else line
                q = doc["quotes"]["survey"]
                src = self.root/"sources/s5.html"
                src.write_text(src.read_text().replace(q["quote"],line))
                doc["sources"]["s5"]["sha256"] = check.sha(src)
                q.update(quote=text,span=[len(line)-len(text),len(line)])
                i = text.index("−0.21")
                doc["stat"].update(value_span=[i,i+5],interval=[value,"−0.05"],
                                   interval_span=[text.index(value),text.index("−0.05")+5])
            self.case(name,"literature.json","span" if name=="minus" else "value_mismatch",change)

    def all_lineages(self, primary, edit):
        edit(primary)
        for spec in ("reduced","missing"):
            path = self.root/(spec+".lineage.json")
            doc = check.read(path)
            edit(doc)
            write(path,doc)
            bind(self.root,path)

    def test_r15_flow(self):
        for mode,field in (("same id","flow.edges"),("isolated","flow.nodes"),("bind isolated","binds"),
                           ("bind input","binds"),("two connected","flow.nodes")):
            def change(doc):
                def edit(d):
                    flow = d["flow"]
                    if mode=="same id":
                        flow["edges"][0]["id"] = "fit"
                    elif mode!="bind input":
                        flow["nodes"].append(dict(flow["nodes"][1],id="unused"))
                        if mode=="two connected":
                            flow["edges"].append(dict(flow["edges"][0],id="more",to="unused"))
                self.all_lineages(doc,edit)
                if mode.startswith("bind"):
                    doc["binds"][0]["flow"] = "panel" if mode=="bind input" else "unused"
            self.case(mode,"t05.lineage.json",field,change)

    def test_r15_rules(self):
        for field in ("weights","missing","threshold","dedupe","restore","label"):
            for sync in (True,False):
                def change(doc):
                    def edit(d):
                        d["rules"]["all"][field] = "依 trust 加權" if field=="weights" else "替換"
                    if sync:
                        self.all_lineages(doc,edit)
                    else:
                        edit(doc)
                self.case((field,sync),"t05.lineage.json","rules.all."+field,change)

    def test_r15_design(self):
        theory = check.read(ROOT/"t05.lineage.json")["theory"]
        for node in ("speed","urgency"):
            for mode in ("same","whitespace","swap"):
                def change(s):
                    f = s["draft"]["factors"][0] if node=="speed" else s["draft_edits"][0]
                    a,b = f["levels"]
                    if mode=="swap":
                        a["operation"],b["operation"] = b["operation"],a["operation"]
                    elif mode=="whitespace":
                        a["operation"],b["operation"] = " A  B", "A B "
                    else:
                        b["operation"] = a["operation"]
                self.case((node,mode),"story.json","operation",change)
                if mode!="swap":
                    s = check.read(ROOT/"story.json")
                    change(s)
                    with self.subTest(generic=node,mode=mode), self.assertRaisesRegex(ValueError,node+".*operation"):
                        check.drafts(s,{n["id"] for n in theory["nodes"]},{e["id"]:e for e in theory["edges"]})
        for field,value in (("elements",["w-trust"]),("weights",{"slow":1,"fast":-1})):
            self.case(field,"story.json","draft.planned_contrasts",
                      lambda d:d["draft"]["planned_contrasts"][0].update({field:value}))

    def test_r15_support(self):
        def change(doc):
            if mode=="relation":
                doc["claims"]["survey"]["relation"] = "causal"
                return
            story = check.read(self.root/"story.json")
            for i in (0,2,3,4):
                story["candidates"][i]["claim"] = "stable"
            write(self.root/"story.json",story)
            claim = doc["claims"]["stable"]
            claim.update(support=["survey"],relation="causal" if mode=="causal" else "theoretical")
            if mode=="background":
                claim["background"].append("other")
            elif mode=="unregistered":
                claim["support"] = ["interview"]
            elif mode in ("alias","first paragraph"):
                q = doc["quotes"]["other"] = deepcopy(doc["quotes"]["survey"])
                if mode=="first paragraph":
                    text = "合成調查只報告相關。"
                    q.update(paragraph=1,quote=text,span=[0,len(text)])
                claim["support"] = ["other"]
            elif mode=="mixed":
                claim["support"].append("other")
        for mode in ("causal","theoretical","relation","background","alias","first paragraph","unregistered"):
            self.case(mode,"literature.json","claims."+("survey" if mode=="relation" else "stable"),change)
        with self.restored():
            mode = "mixed"
            doc = check.read(self.root/"literature.json")
            change(doc)
            write(self.root/"literature.json",doc)
            check.compute(self.root,check.documents(self.root))

    def test_quote_edges(self):
        for left in (False, True):
            def truncate(doc):
                line = ("−0.37 to −0.05 β = −0.21" if left else "β = −0.21，95% CI −0.37 to −0.059")
                text = line[1:] if left else line[:-1]
                q = doc["quotes"]["survey"]
                src = self.root/"sources/s5.html"
                src.write_text(src.read_text().replace(q["quote"], line))
                doc["sources"]["s5"]["sha256"] = check.sha(src)
                q.update(quote=text, span=[int(left),int(left)+len(text)])
                start = text.index("−0.21")
                doc["stat"].update(value_span=[start,start+5], interval_span=[0 if left else 17,
                                   text.index("−0.05")+5], interval=["0.37" if left else "−0.37","−0.05"])
            self.case("left sign" if left else "right decimal", "literature.json", "span", truncate)

    def test_numeric_context(self):
        text = "3 或 −2.5% 或 9"
        stat = dict(value_span=[0,5], value="−2.5", unit="percent", interval=None)
        self.assertTrue(numbers_check.matches(text,stat,[4,9]))
        for span in ([5,9],[4,8],[4,7]):
            self.assertFalse(numbers_check.whole_span(text,span))

    def test_unreported_number(self):
        def truncate(doc):
            coef = doc["quotes"]["coef"]
            coef["span"][1] -= 2
            coef["quote"] = coef["quote"][:-2]
        self.case("partial coefficient before period","literature.json","span",truncate)

    def test_text(self):
        self.case("correction", "literature.json", "reason", lambda d:d["corrections"][0].update(reason=True))
        self.case("control", "graph.json", "reason", lambda d:next(
            x["op"] for x in d["steps"] if x["id"]=="inside").update(reason=1))
        self.case("stop", "story.json", "stop_when", lambda d:d["direction"].update(stop_when=True))
        self.case("blank", "story.json", "failure", lambda d:d["draft_edits"][0]["planned_contrasts"][0].update(failure=" "))

    def test_alias_withdrawal(self):
        for partial in (False, True):
            def alias(doc):
                q = doc["quotes"]["other"] = deepcopy(doc["quotes"]["scale"])
                if partial:
                    q.update(quote="scale", span=[9,14])
            self.case("partial" if partial else "whole", "literature.json", "keep affected", alias)

    def test_impact(self):
        doc = check.read(ROOT/"literature.json")
        quotes = doc["quotes"]
        quotes["other"] = dict(quotes["scale"],quote="scale",span=[9,14])
        quotes["previous"] = dict(quotes["scale"], source="s1")
        result = check.passage_impact(doc,"s2",{(1,3)})
        self.assertEqual(result["passages"],["other","scale"])
        self.assertEqual(result["status"]["mixed"],"partly_affected")
        self.assertEqual(result["status"]["stable"],"needs_review")
        for claim, keep in (("mixed",{"coef"}),("stable",set())):
            self.assertEqual(check.retainable(doc,claim,[result]),keep)
            self.assertEqual(check.retainable(doc,claim,[result,check.passage_impact(doc,"s2",{(1,2)})]),set())

    def test_declarations(self):
        def duplicate(outputs):
            outputs.append(outputs[0])
        self.case("step", "full.manifest.json", "outputs", lambda d:duplicate(d["steps"][0]["outputs"]))
        self.case("preview", "levers.json", "outputs", lambda d:duplicate(d["preview"]["outputs"]))
        self.case("empty tolerance", "full.manifest.json", "tolerance", lambda d:d["tolerance"].clear())
        def rules(d):
            d["rules"]["all"].clear()
            for name in ("reduced","missing"):
                p = self.root/(name+".lineage.json")
                other = check.read(p)
                other["rules"]["all"].clear()
                write(p,other)
                bind(self.root,p)
        self.case("empty rules", "t05.lineage.json", "rules", rules)
        for mode in ("duplicate","empty","width"):
            def csv_change(p):
                rows = [line.split(",") for line in p.read_text().splitlines()]
                col = rows[0].index("trust")
                if mode=="duplicate":
                    for row in rows:
                        row.append(row[col])
                elif mode=="empty":
                    rows[0][col] = ""
                else:
                    rows[1].pop()
                p.write_text("".join(",".join(row)+"\n" for row in rows))
            self.case(mode,"data/panel.csv",mode,csv_change)

    def test_unsupported_settings(self):
        for field,value in (("weights","trust"),("fixed_effects",["ability"]),("se_type","hc1"),
                            ("cluster","unit"),("sample","other"),("products","other")):
            def override(d):
                inference = field in ("se_type","cluster")
                (d["base"]["inference"] if inference else d["base"])[field] = value
                for spec in ("full","missing","reduced"):
                    p = self.root/"reference"/(spec+".json")
                    r = check.read(p)
                    target = r["inference"] if inference else r["formula"] if field=="fixed_effects" else r
                    target[field] = value
                    write(p,r)
                    if field in ("se_type","sample"):
                        p = self.root/(spec+".manifest.json")
                        m = check.read(p)
                        m["spec"]["parameters" if inference else "sample"] = "合成 "+value if inference else value
                        m["reference"]["spec"] = m["spec"]
                        confirm(m)
                        write(p,m)
            self.case(field,"model.json",field,override)

    def test_duplicate_sets(self):
        for file,path in (("missing.lineage.json","binds"),("story.json","draft.edges"),
                          ("story.json","starts.literature.sources"),("literature.json","links"),
                          ("literature.json","claims.mixed.support"),("literature.json","uses.path"),
                          ("story.json","libraries.fixture"),("graph.json","initial"),
                          ("graph.json","steps.8.op.moderations")):
            def repeat(doc):
                seq = doc
                for part in path.split("."):
                    seq = seq[int(part) if part.isdigit() else part]
                seq.append(deepcopy(seq[0]))
            self.case(path,file,path,repeat)

    def test_other_model(self):
        import replay
        state = dict(edges={("x","y")},mods={},controls={},joint=[],columns={},time={"x":0,"y":1})
        rows = {n:dict(x=n,y=2*n) for n in range(12)}
        variables = {k:dict(source="table",column=k) for k in ("x","y")}
        equations, blocked, _, samples = replay.equations(state,rows,variables)
        self.assertEqual((equations,blocked,samples),({"y":["x"]},[],{"y":set(rows)}))
        model = dict(base=dict(outcome="y",fixed_effects=[]),variables=variables,
                     flags={"--spec":{"plain":dict(terms=["x"])}})
        lever = dict(flag="--spec",values=dict(plain=dict(argv=["plain"])))
        self.assertEqual(replay.proposal(["x"],"x",blocked,model,lever,"old"),("ready",["plain"]))
        theory = {"edges":[{"id":"e1","from":"x","to":"y","kind":"effect"}]}
        report = dict(formula=dict(outcome="y",terms=["x"],fixed_effects=[]))
        self.assertEqual(replay.match(state,["x"],theory,model,report,{"x":True,"y":True})["state"],"match")
        scene = dict(draft=dict(columns=["x"],edges=["e1"]),runs=dict(seen="plain"),
                     events=dict(single=["coverage_started","details","set"]),
                     views=dict(details=dict(run="seen",surface="coefficient",object="x")))
        self.assertEqual(check.exposure(scene,{"plain":("x",theory,report,{})}),
                         ({"single":"after"},{"single":"after"}))

    def test_remapped_measurement(self):
        self.case("other downstream column","graph.json","mapping.missing",
                  lambda g:g["mapping"].update(missing="linear"))

    def test_projection(self):
        for mode in ("downstream","self","kind","swap"):
            def change(d):
                edges = {e["id"]:e for e in d["theory"]["edges"]}
                e = edges["resp-warmth"]
                if mode=="swap":
                    a,b = edges["w-trust"],edges["w-urgency"]
                    a["id"],b["id"] = b["id"],a["id"]
                    d["binds"][0]["theory"] = b["id"]
                elif mode=="kind":
                    e["kind"] = "effect"
                else:
                    e["from"] = e["term"] = "ability" if mode=="downstream" else "warmth"
            self.case(mode,"missing.lineage.json","theory",change)

    def test_draft_edits(self):
        for field,value in (("n",312),("discriminant",{"state":"pass"}),("order_evidence",{"verdict":"sufficient"})):
            self.case(field,"story.json",field,lambda s:s["draft_edits"][int(field!="n")].update({field:value}))
        for name, fn in (("target",lambda c:c[2].update(elements=["w-trust"])),
                         ("weights",lambda c:c[2].update(weights=c[1]["weights"])),
                         ("low",lambda c:c.pop(0))):
            self.case(name,"story.json","planned_contrasts",lambda s:fn(s["draft_edits"][0]["planned_contrasts"]))
        self.case("order","story.json","order_conditions",lambda s:s["draft"]["order_conditions"][0].append("warmth"))

    def test_other_group(self):
        s = check.read(ROOT/"story.json")
        theory = check.read(ROOT/"t05.lineage.json")["theory"]
        weights = s["draft_edits"][0]["planned_contrasts"][2]["weights"]
        weights.update({k:-v for k,v in weights.items()})
        s["draft_edits"][1]["remove_group"] = "slow-low"
        import premises
        premises.contrasts(s["draft_edits"][0]["planned_contrasts"])
        versions,_ = check.drafts(s,{n["id"] for n in theory["nodes"]},{e["id"]:e for e in theory["edges"]})
        self.assertEqual(versions[-1]["missing"],["low","interaction"])

    def test_gap(self):
        self.case("unknown formula","story.json","gap",lambda s:s["events"].update(
            gap=["coverage_started","older","set","tree",dict(run="current",edge="speed-resp")]))
        def remove(s):
            del s["events"]["gap"]
            path = self.root/"expected.json"
            e = check.read(path)
            for key in ("timing","initial_timing"):
                del e["story"][key]["gap"]
            write(path,e)
        self.case("deleted gap","story.json","gap",remove)

    def test_candidates(self):
        for idx,patch in ((2,dict(node="trust")),(3,dict(edge="resp-warmth")),
                          (3,dict(node="urgency",indicator="urgency")),(4,dict(claim="survey"))):
            self.case(str(patch),"story.json","candidates",lambda s:s["candidates"][idx].update(patch))

    def test_r15_group_support(self):
        row = check.read(ROOT/"story.json")["candidates"][0]
        for relation in ("causal","theoretical","association"):
            for mixed in (False,True):
                with self.subTest(relation=relation,mixed=mixed):
                    claim = dict(relation=relation,support=["alias"],background=["other"])
                    if mixed:
                        claim.update(support=["alias","other"],background=[])
                    groups,clues = check.group_candidates([dict(row,claim="renamed")],{},{"renamed":claim},
                        {row["edge"]:{"kind":"effect"}},{row["node"]},{row["node"]:row["time"]},
                        {"alias":"association","other":"other"})
                    self.assertEqual((groups,clues),([[0]],{}) if mixed and relation!="association"
                                     else ([],{"0":"association_only"}))

    def test_new_candidates(self):
        c = dict(check.read(ROOT/"story.json")["candidates"][0],node="a",indicator="a",edge="ab",claim="lit")
        rows = [c,dict(c,expected="-"),dict(c,node="alias")]
        groups, clues = check.group_candidates(rows,{"alias":"a"},{"lit":dict(relation="theoretical",support=["q"])},
                                              {"ab":{"kind":"effect"}},{"a","b"},{"a":0},{"q":"other"})
        self.assertEqual(groups,[[0,2],[1]])
        self.assertEqual(clues,{})


def confirm(m):
    m["confirmation"]["digest"] = check.canonical({k:m[k] for k in ("target","spec","tolerance","extract")})


if __name__=="__main__":
    unittest.main()
