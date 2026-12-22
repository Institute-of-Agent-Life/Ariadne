"""S01 synthetic regressions. Exercise the derivations without their fixture premises."""
import copy
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
import check
import inventory
import model_check
import scenarios
from contracts import Invalid, canonical, csv_rows, digest, equal


def read(name):
    return json.loads((ROOT/name).read_bytes())


def model(case="base"):
    raw = {p.name:p.read_bytes() for p in (ROOT/"models"/case).iterdir() if not p.name.startswith("._")}
    docs = {k:json.loads(v) if k.endswith(".json") else csv_rows(v,k)
            for k,v in raw.items() if k.endswith((".json",".csv"))}
    return docs,raw,check.version(),read("operations.json")[case]


class Models(unittest.TestCase):
    def setUp(self):
        self.args = model()
        self.docs = self.args[0]
        self.design = self.docs["model.json"]["design"]
        self.argv = self.docs["manifest.json"]["steps"][0]["pipeline"][0]

    def test_simple_target(self):
        self.argv[-1]="simple"
        with self.assertRaisesRegex(Invalid,"target.term"):
            model_check.derive(*self.args)

    def test_simple_fit(self):
        self.argv[-1]="simple"
        self.docs["manifest.json"]["target"]["term"]="x"
        self.docs["study.lineage.json"]["coefficient"]["term"]="x"
        self.docs["manifest.json"]["spec"]["model"]="y ~ x | app"
        setting,design,*_ = model_check.build(self.docs,self.argv)
        self.assertEqual(list(design),["x"])
        self.assertEqual(setting["terms"],["x"])
        with tempfile.TemporaryDirectory() as tmp:
            folder = shutil.copytree(ROOT/"models/base",Path(tmp)/"simple")
            (folder/"study.lineage.json").write_text(json.dumps(self.docs["study.lineage.json"]))
            p = subprocess.run(self.argv,cwd=folder,capture_output=True,check=True)
            outputs = {f.name:f.read_bytes() for f in (folder/"out").iterdir() if not f.name.startswith("._")}
            outputs["estimate.txt"]=p.stdout
            result,_ = model_check.derive(self.docs,dict(self.args[1],**{"old.csv":p.stdout}),
                                          self.args[2],dict(self.args[3],variation=False),outputs=outputs)
            self.assertEqual(result["rank"],1)
            self.assertEqual(json.loads(outputs["fit.json"])["vcov_order"],["x"])

    def test_simple_script(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = shutil.copytree(ROOT/"models/base",Path(tmp)/"case")
            p = subprocess.run(self.argv[:-1]+["simple"],cwd=path,capture_output=True)
            self.assertNotEqual(p.returncode,0)
            self.assertIn(b"target.term",p.stderr)

    def test_intercept(self):
        self.design["intercept"]=True
        with self.assertRaisesRegex(Invalid,"model.json.design.intercept"):
            model_check.derive(*self.args)

    def test_correction(self):
        self.design["correction"]="none"
        with self.assertRaisesRegex(Invalid,"model.json.design.correction"):
            model_check.derive(*self.args)

    def test_formula(self):
        self.docs["manifest.json"]["spec"]["model"]="y ~ x | app"
        with self.assertRaisesRegex(Invalid,"manifest.json.spec.model"):
            model_check.derive(*self.args)

    def test_symmetric(self):
        for args in (self.args,model("ambiguous")):
            self.assertEqual(model_check.derive(*args)[0].get("ambiguous_in_sample"),["xw","xz"])

    def test_reverse_candidates(self):
        before = model_check.derive(*self.args)
        self.design["candidates"].reverse()
        self.assertEqual(before,model_check.derive(*self.args))

    def test_one_row(self):
        row = next(r for r in self.docs["panel.csv"] if int(r["x"]))
        row.update(z="3",xz=str(3*int(row["x"])))
        self.assertNotIn("ambiguous_in_sample",model_check.derive(*self.args)[0])

    def test_absorbed(self):
        self.assertEqual(model_check.derive(*model("absorbed"))[0]["reason"],"absorbed_by_fe")

    def test_variation(self):
        result = model_check.derive(*self.args)[0]["variation"]
        self.assertEqual(result["w"]["within"],0)
        self.assertGreater(result["xw"]["remaining"],0)

    def test_overlap(self):
        flow = model_check.derive(*self.args)[1]
        self.assertEqual(flow["overlap"]["empty_unit|not_listed|missing_input"],1)
        self.assertEqual(flow["excluded"],["r65","r66"])

    def test_deletion(self):
        base = model_check.derive(*self.args)[0]["delete_a7"]
        self.assertEqual(base["state"],"estimated")
        from estimate import fit
        from numeric import ols
        setting,design,artifacts,*_ = model_check.build(self.docs,self.argv)
        frame = artifacts["frame.csv"]
        for removed in ({"a6"},{"a7"},{"a6","a7"}):
            subset = [row for row in frame if row["app"] not in removed]
            self.assertEqual(len(subset),len(frame)-8*len(removed))
            qr = ols(subset,design,setting["fixed_effects"],setting["inference"]["cluster"])
            normal = fit(subset,self.design)
            self.assertEqual(qr["vcov_order"],["x","xw"])
            for key in ("estimate","se"):
                self.assertAlmostEqual(qr["terms"][1][key],normal["terms"][1][key],places=10)
        self.assertEqual(model_check.derive(*model("rank_drop"))[0]["delete_a7"]["state"],"not_estimable")

    def test_support(self):
        support = read("story.json")["support"]
        self.assertFalse(scenarios.distribution(support["hole"])["common_support"])
        self.assertTrue(scenarios.distribution(support["partial"])["common_support"])
        # Neighbours in both groups do not make an out-of-range value interpolable.
        near = scenarios.distribution(support["near"])
        self.assertIn([10,10],near["near"])
        self.assertFalse(near["common_support"])
        reference = scenarios.distribution(support["reference"])
        self.assertEqual(reference["reference_supported"],[True,False])
        self.assertEqual(reference["gap_positions"],[])
        pred = model_check.derive(*model("square"))[0]["conditional"]["prediction"]
        self.assertEqual(pred["c"],[1,1,9])
        self.assertAlmostEqual(pred["estimate"],4.34165094080717,places=10)


class Project(unittest.TestCase):
    def setUp(self):
        self.tables = read("tables.json")
        self.files = {p:(ROOT/"project"/p).read_bytes() for p in inventory.snapshot(ROOT/"project")[0]}
        self.m = read("models/base/manifest.json")
        self.ref = self.files["a/old.csv"]
        self.proof = self.tables.get("comparison",{})

    def old(self):
        fit = dict(model_check.derive(*model())[0],n=64)
        args = (self.files,self.tables["columns"],self.m,self.ref,fit,["2025-01","2025-08"])
        return inventory.old_table(*args,self.proof)

    def downgrade(self,why):
        states = self.old()
        self.assertEqual(states["confirmed"],"numeric_match")
        self.assertIn(why,states["gaps"]["confirmed"])

    def test_separator(self):
        lines = self.ref.splitlines(keepends=True)
        lines[1]=lines[1].replace(b" , ",b",")
        self.ref=b"".join(lines)
        self.files["a/old.csv"]=self.ref
        self.files["b/old.csv"]=self.ref.replace(b"N , 64",b"N , 65")
        self.proof["reference_sha256"]=digest(self.ref)
        self.downgrade("target")

    def test_target_line(self):
        self.m["extract"]["estimate"]["occurrence"]=2
        self.downgrade("target")

    def test_block(self):
        self.m["extract"]["block"]["start_occurrence"]=2
        self.downgrade("block")

    def test_reference(self):
        self.proof["reference_sha256"]=digest(self.files["b/old.csv"])
        self.downgrade("reference")

    def test_no_comparison(self):
        self.proof={}
        self.downgrade("comparison")

    def test_failed_compare(self):
        self.proof["reproduced"]=False
        self.downgrade("comparison")

    def test_other_manifest(self):
        self.m["reference"]["files"]["out/estimate.txt"]="other.csv"
        self.downgrade("manifest")

    def test_reading(self):
        self.proof["readings"]["estimate"]["line"]+=1
        self.downgrade("readings")

    def test_columns(self):
        result = self.old()
        self.assertEqual([result[k] for k in ("confirmed","other_column","different_period","wrong_n")],
                         ["reproduced","numeric_match","contradicted","candidate"])

    def scan(self):
        return inventory.inventory(self.files,["outside","secrets"],self.tables)

    def test_inventory(self):
        scan = self.scan()
        self.assertIn(["a/analyse.R","b/analyse.R"],scan["same_name"])
        self.assertIn(["a/analyse.R","new.R"],scan["duplicates"])
        self.assertEqual(scan["missing"],["absent.csv"])
        self.assertEqual(scan["skipped"],["outside","secrets"])

    def test_script_changed(self):
        before = self.scan()["scripts"]
        self.assertEqual(before["a/analyse.R"],"same")
        self.files["a/analyse.R"]+=b"# edit"
        self.assertEqual(self.scan()["scripts"],dict(before,**{"a/analyse.R":"changed"}))

    def test_same_name(self):
        self.assertEqual(self.scan()["scripts"]["c/analyse.R"],"moved_candidate")

    def test_confirmed_rename(self):
        self.assertEqual(self.scan()["scripts"]["old.R"],"renamed")

    def test_rename_then_edit(self):
        self.files["new.R"]+=b"# edit"
        self.assertEqual(self.scan()["scripts"]["old.R"],"changed")

    def test_missing_script(self):
        self.assertEqual(self.scan()["scripts"]["gone.R"],"missing")

    def archive_fault(self,key):
        scripts = self.tables["scripts"]
        value = scripts.pop("old.R")
        scripts["other.R" if key=="path" else "old.R"]=value if key=="path" else digest(b"altered")
        with self.assertRaisesRegex(Invalid,"tables.json.scripts"):
            inventory.verify_scripts(scripts,{p.relative_to(ROOT/"legacy").as_posix():p.read_bytes()
                                             for p in (ROOT/"legacy").rglob("*.R")})

    def test_archive_path(self):
        self.archive_fault("path")

    def test_archive_hash(self):
        self.archive_fault("sha256")


class Coverage(unittest.TestCase):
    def setUp(self):
        self.doc = read("coverage.json")
        self.case = self.doc["cases"]["middle"]
        self.row = self.case["observations"][1]

    def result(self):
        return scenarios.coverage(self.doc,self.case)

    def test_coverage(self):
        result = self.result()
        self.assertEqual((result["checked"],result["worst_overall"]),(4,-1))
        self.assertEqual(scenarios.coverage(self.doc,self.doc["cases"]["period"])["checked"],3)

    def test_zero_base(self):
        row = self.case["observations"][0]
        row["estimate"]=0
        if "base" in self.case:
            self.case["base"]["sha256"]=canonical({k:v for k,v in row.items() if k!="base"})
            for r in self.case["observations"]:
                r["base"]=self.case["base"]
        result = self.result()
        self.assertIsNone(result["worst_checked"])
        self.assertEqual(result["bounds"],[-1,1])
        self.assertEqual(result["states"]["control"],"negative")

    def fault(self,key,value):
        self.row[key]=value
        result = self.result()
        self.assertEqual(result["not_comparable"],[dict(index=1,fields=[key])])
        self.assertEqual(result["checked"],3)

    def test_changes(self):
        self.fault("changes",[])

    def test_sample_rule(self):
        self.fault("sample_rule","other")

    def test_script(self):
        self.fault("script_sha256",digest(b"other"))

    def test_input(self):
        self.fault("input_sha256",digest(b"other"))

    def test_dependency(self):
        self.fault("dependency_sha256",digest(b"other"))

    def test_model(self):
        self.fault("model",dict(self.row["model"],intercept=True))

    def test_settings(self):
        self.fault("settings",dict(self.row["settings"],weights="wt"))

    def test_term(self):
        self.fault("term","z")

    def test_command(self):
        self.fault("command",["other"])

    def test_combined_fault(self):
        self.row.update(changes=[],sample_rule="different",script_sha256=digest(b"different"))
        result = self.result()
        self.assertEqual(result["checked"],3)
        self.assertEqual(set(result["not_comparable"][0]["fields"]),{"changes","sample_rule","script_sha256"})

    def test_base_binding(self):
        self.fault("base",{"run":"other","sha256":digest(b"other")})

    def test_terms(self):
        self.fault("terms",["x"])


class Access(unittest.TestCase):
    def setUp(self):
        self.doc = read("access.json")
        self.doc["grant"]=read("sources/authorization.json")
        self.doc["usage"]=read("sources/authorization-use.json")
        self.doc["archives"]=read("sources/archives.json")

    def blocked(self,action,replace=None):
        steps = self.doc.get("steps",[])
        for step in steps[:]:
            if step["action"]==action:
                if replace=="late":
                    steps.append(steps.pop(steps.index(step)))
                elif replace:
                    step["id"]=replace
                else:
                    steps.remove(step)
        result = scenarios.access(self.doc)
        self.assertEqual(result["recovered"],[])
        self.assertEqual(result["after_terminal"]["status"],"in_flight")
        self.assertEqual(result["after_terminal"]["events"],[])
        self.assertEqual(result["proposal_after_erase"],[])

    def test_no_terminal(self):
        self.blocked("terminal")

    def test_only_lease(self):
        self.doc["steps"]=[s for s in self.doc.get("steps",[]) if s["action"]!="stop"]
        self.blocked("terminal")

    def test_no_release(self):
        self.blocked("release")

    def test_late_terminal(self):
        self.blocked("terminal","late")

    def test_other_job(self):
        self.blocked("terminal","base")

    def test_other_lease(self):
        self.blocked("release","other")

    def test_no_stop(self):
        self.blocked("stop")

    def test_resume(self):
        r = scenarios.access(self.doc)
        self.assertEqual(r["refused"],dict(status="in_flight",running=["pending-run","share-lease"],events=[]))
        self.assertEqual(r["after_terminal"]["status"],"ready")
        self.assertEqual(r["interrupted"],["selection"])
        self.assertEqual(r["recovered"],["selection","proposal","share","base"])
        self.assertEqual(r["missing"],["visible"])
        self.assertEqual(r["changed"],["visible"])

    def misuse(self,key,value):
        obj = self.doc["usage"]
        for field in key.split(".")[:-1]:
            obj = obj[field]
        obj[key.split(".")[-1]]=value
        with self.assertRaisesRegex(Invalid,"authorization-use.json.*"+key.split(".")[-1]):
            scenarios.access(self.doc)

    def test_wrong_run(self):
        self.misuse("use.result.run","grandchild")

    def test_wrong_request(self):
        self.misuse("use.request_id","replaced")

    def test_wrong_digest(self):
        self.misuse("use.result.run_sha256",digest(b"other"))

    def test_wrong_base(self):
        self.misuse("base.run_sha256",digest(b"other"))

    def test_wrong_item(self):
        self.misuse("use.item",1)

    def test_wrong_preview(self):
        self.misuse("use.preview.sha256","n1/preview/1")

    def test_wrong_authorization(self):
        self.misuse("use.authorization","other")

    def account(self,deleted):
        files=self.doc["files"]
        frozen=scenarios.resolve_account(self.doc["usage"],self.doc["grant"],files,self.doc["archives"])
        return scenarios.account(self.doc["usage"],deleted,frozen,self.doc["grant"]["limit"],
                                 {f["path"]:f["content"] for f in files})

    def test_wrong_deletion(self):
        entry = dict(self.doc["usage"]["base"],state="deleted",seq=2,run_sha256=digest(b"wrong"))
        with self.assertRaisesRegex(Invalid,r"deletions.0.run_sha256"):
            self.account([entry])

    def test_retained(self):
        r = scenarios.access(self.doc)
        self.assertEqual(r["used"],1)
        self.assertTrue(r["proposal_after_erase"][0]["erased"])
        self.assertFalse(r["proposal_retained"][0]["rerun_allowed"])
        base, = r["after_terminal"]["runs"]
        self.assertEqual(base["run_sha256"],self.doc["usage"]["request"]["base_run_sha256"])
        self.assertEqual(self.account([base]),r["proposal_retained"])
        self.assertEqual(scenarios.consumption([self.doc["usage"]]*2),1)

    def test_citation(self):
        before = scenarios.access(self.doc)
        self.doc["log"][2]["keep_citation"]=False
        self.assertNotEqual(before,scenarios.access(self.doc))

    def test_collection(self):
        self.doc["captures"][0]["collected_at"]="2025-08-01T00:00:00Z"
        with self.assertRaisesRegex(Invalid,"access.json.captures.*collected_at"):
            scenarios.access(self.doc)


class Tree(unittest.TestCase):
    def setUp(self):
        self.story = read("story.json")
        self.dispatch = read("dispatch.json")
        self.raw = {p.name:p.read_bytes() for p in (ROOT/"sources").iterdir() if not p.name.startswith("._")}
        self.items = scenarios.source_items(self.raw)
        self.dispatch["pending"]=read("sources/pending.json")

    def tree(self):
        return scenarios.tree(self.story,self.items,self.dispatch)

    def test_run_instead_of_proposal(self):
        self.dispatch["request"]["proposal"]="n0"
        with self.assertRaisesRegex(Invalid,"dispatch.json.request.proposal"):
            self.tree()

    def test_wrong_proposal(self):
        self.dispatch["request"]["proposal"]="n2"
        with self.assertRaisesRegex(Invalid,"dispatch.json.request.proposal"):
            self.tree()

    def test_wrong_pending(self):
        self.dispatch.setdefault("pending",{})["proposal"]="n2"
        with self.assertRaisesRegex(Invalid,"proposal"):
            self.tree()

    def test_duplicate_alias(self):
        self.story["nodes"][2]["request"]=self.story["nodes"][1].get("request")
        with self.assertRaisesRegex(Invalid,"story.json.nodes.*request"):
            self.tree()

    def change(self,kind,field="id"):
        before = copy.deepcopy(self.tree())
        obj = next(i for i in self.items if i["obligation"]==kind)
        target = obj if field in ("binding_sha256","origin_step") else obj["object"]
        target[field] = 2 if field=="version" else "other"
        self.assertNotEqual(self.tree(),before)

    def test_dispute_object(self):
        self.change("dispute")

    def test_input_object(self):
        self.change("researcher_input")

    def test_deadline_object(self):
        self.change("deadline")

    def test_conflict_object(self):
        self.change("conflict")

    def test_object_version(self):
        self.change("deadline","version")

    def test_origin(self):
        self.change("dispute","origin_step")

    def test_binding(self):
        self.change("researcher_input","binding_sha256")

    def test_notice(self):
        self.dispatch["notices"][1]["same_step"]=True
        result = self.tree()
        self.assertEqual(result["unknown"],2)
        self.assertTrue(next(r for r in result["details"] if r["obligation"]=="run_authorization")["also_from"])

    def test_pending_details(self):
        details = {r["obligation"]:r for r in self.tree()["details"]}
        self.assertEqual(set(details["tool_grant"]["identity"]),{"object","origin_step","binding_sha256","obligation"})
        self.assertEqual(len(details["tool_grant"]["also_from"]),1)
        self.assertEqual(details["run_authorization"]["also_from"],[])
        for key in ("question","options","reason","decide_by","evidence"):
            self.assertIsNone(details["budget_confirm"][key])

    def invented(self,key):
        actual = self.tree()
        fake = copy.deepcopy(actual)
        if "details" in fake:
            next(r for r in fake["details"] if r["obligation"]=="budget_confirm")[key]="2025-05-01T00:00:00Z"
        with self.assertRaisesRegex(Invalid,"details.0."+key):
            equal(fake,actual,"expected.json.tree")

    def test_invented_reason(self):
        self.invented("reason")

    def test_invented_deadline(self):
        self.invented("decide_by")

    def test_pending_version(self):
        doc = json.loads(self.raw["deadline.notification.json"])
        doc["refers_to"]["object"]["version"]+=1
        self.raw["deadline.notification.json"]=json.dumps(doc).encode()
        with self.assertRaisesRegex(Invalid,"deadline.notification.json.refers_to.object.version"):
            scenarios.source_items(self.raw)

    def test_binding_separates(self):
        item = self.items[0]
        wrong = dict(item,binding_sha256=digest(b"new"))
        result = scenarios.pending([item,wrong],[dict(kind="decision",id="notice",refers_to=item)])
        self.assertEqual(len(result),2)
        self.assertEqual(result[canonical(wrong)]["also_from"],[])
        self.assertEqual(result[canonical(item)]["also_from"],["notice"])

    def test_heartbeat(self):
        self.assertIsNone(self.tree()["heartbeat"])

    def test_groups(self):
        self.assertEqual(self.tree()["groups"],[10]*4)

    def test_away(self):
        result = self.tree()
        self.assertEqual(result["unseen"],["n4"])
        self.assertEqual(sorted(v for k,v in result["progress"].items() if k.startswith("datasets/")),[4,8])


class Validation(unittest.TestCase):
    def path_fault(self,name):
        data,skip = check.documents(ROOT)
        doc = json.loads(data[name])
        doc["files"][0]["path"]=[]
        data[name]=json.dumps(doc).encode()
        with self.assertRaisesRegex(Invalid,name+r".files.0.path:"):
            check.compute(data,skip)

    def test_manifest_path(self):
        self.path_fault("models/base/manifest.json")

    def test_access_path(self):
        self.path_fault("access.json")

    def publication(self,extra):
        with tempfile.TemporaryDirectory() as tmp:
            root = shutil.copytree(ROOT,Path(tmp)/"sample",symlinks=True,ignore=shutil.ignore_patterns("._*"))
            key = "sources/extra.json" if extra else "sources/question.json"
            if extra:
                (root/key).write_text("{}")
            else:
                (root/key).unlink()
            (root/"expected.json").write_text("{}")
            def snapshot():
                return {p:(p.read_bytes(),p.stat().st_mtime_ns) for p in root.rglob("*") if p.is_file()}
            before = snapshot()
            p = subprocess.run([sys.executable,"-I",root/"generate.py"],capture_output=True,text=True)
            self.assertNotEqual(p.returncode,0)
            self.assertIn(key,p.stderr)
            self.assertEqual(before,snapshot())

    def test_extra_source(self):
        self.publication(True)

    def test_missing_source(self):
        self.publication(False)


if __name__=="__main__":
    unittest.main()
