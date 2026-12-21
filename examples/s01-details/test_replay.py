"""Synthetic S01 direct cases. reject = invalid, change = new conclusion, same = equivalent."""
import copy
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
import check
import inventory
import model_check
import numeric
import scenarios as sc
from contracts import Invalid, canonical, digest
from test_revision import read, model


class Removal(unittest.TestCase):
    def setUp(self):
        self.doc = read("access.json")
        self.doc["grant"]=read("sources/authorization.json")
        self.record = self.doc["usage"] = read("sources/authorization-use.json")
        self.steps = self.doc["steps"]

    def reject(self,pattern):
        with patch.object(sc,"erase",wraps=sc.erase) as attempt:
            with self.assertRaisesRegex(Invalid,pattern):
                sc.access(self.doc)
            attempt.assert_not_called()

    def collision(self,name):
        self.doc["running"][0]["id"]=name
        for step in self.steps:
            if step.get("id")=="pending-run":
                step["id"]=name
        self.reject("access.json.running.0.id.*archiv")

    def test_reject_base_in_flight(self):
        self.collision("base")

    def test_reject_child_in_flight(self):
        self.collision("child")

    def test_reject_string_quarantine(self):
        self.steps[2]["quarantined"]="false"
        self.reject("access.json.steps.2.quarantined.*bool")

    def test_reject_lease_kind(self):
        self.doc["running"][0]["kind"]="unknown"
        self.reject("access.json.running.0.kind")

    def test_reject_extra_step_key(self):
        self.steps[0]["id"]="other"
        self.reject("access.json.steps.0.id")

    def test_reject_step_id(self):
        self.steps[1]["id"]=[]
        self.reject("access.json.steps.1.id.*str")

    def test_reject_log_subject(self):
        self.doc["log"][1]["subject"]=[]
        self.reject("access.json.log.1.subject.*str")

    def blocked(self):
        after=sc.access(self.doc)["after_terminal"]
        self.assertEqual(after,dict(status="in_flight",running=["pending-run"],events=[]))

    def test_change_no_quarantine(self):
        self.steps[2]["quarantined"]=False
        self.blocked()

    def test_change_other_outcome(self):
        self.steps[2]["outcome"]="failed"
        self.blocked()

    def missing(self,key):
        del self.record["request"][key]
        self.reject("authorization-use.json.request."+key)

    def test_reject_missing_request_id(self):
        self.missing("request_id")

    def test_reject_missing_authorization(self):
        self.missing("authorization")

    def test_reject_missing_item(self):
        self.missing("item")

    def test_reject_missing_proposal(self):
        self.missing("proposal")

    def test_reject_missing_content_sha256(self):
        self.missing("content_sha256")

    def test_reject_missing_base_run(self):
        self.missing("base_run")

    def test_reject_missing_base_run_sha256(self):
        self.missing("base_run_sha256")

    def test_reject_missing_preview(self):
        self.missing("preview")

    def test_reject_extra_request_key(self):
        self.record["request"]["ignored"]=1
        self.reject("authorization-use.json.request.ignored")

    def test_reject_missing_result(self):
        del self.record["use"]["result"]
        self.reject("authorization-use.json.use.result")

    def test_reject_missing_status(self):
        del self.record["receipt"]["status"]
        self.record["receipt_sha256"]=canonical(self.record["receipt"])
        self.reject("authorization-use.json.receipt.status")

    def omit(self,section,key):
        del self.record[section][key]
        if section=="receipt":
            self.record["receipt_sha256"]=canonical(self.record["receipt"])
        self.reject("authorization-use.json."+section+"."+key)

    def test_reject_missing_use_request_id(self):
        self.omit("use","request_id")

    def test_reject_missing_use_authorization(self):
        self.omit("use","authorization")

    def test_reject_missing_use_item(self):
        self.omit("use","item")

    def test_reject_missing_use_proposal(self):
        self.omit("use","proposal")

    def test_reject_missing_use_content_sha256(self):
        self.omit("use","content_sha256")

    def test_reject_missing_use_base_run(self):
        self.omit("use","base_run")

    def test_reject_missing_use_base_run_sha256(self):
        self.omit("use","base_run_sha256")

    def test_reject_missing_use_preview(self):
        self.omit("use","preview")

    def test_reject_missing_receipt_request_id(self):
        self.omit("receipt","request_id")

    def test_reject_missing_receipt_run(self):
        self.omit("receipt","run")

    def test_reject_missing_receipt_run_sha256(self):
        self.omit("receipt","run_sha256")

    def bind(self,**changes):
        for key in ("request","use"):
            self.record[key].update(changes)
        self.reject("authorization.*"+next(iter(changes)))

    def test_reject_item_index(self):
        self.bind(item=1)

    def test_reject_preview_version(self):
        self.bind(preview=dict(version=2,sha256="n3/preview/2"))

    def test_reject_new_proposal_aliases(self):
        self.bind(authorization="authorization/n1",proposal="n1",content_sha256="n1/content",
                  preview=dict(version=1,sha256="n1/preview/1"))

    def grandchild(self,rename):
        for r in (self.record["use"]["result"],self.record["receipt"]):
            r["run"]="grandchild"
            if rename:
                r["run_sha256"]="grandchild/run.json"
        self.record["receipt_sha256"]=canonical(self.record["receipt"])
        self.reject("authorization-use.json.*run_sha256" if not rename else "access.json.files.*via")

    def test_reject_renamed_run(self):
        self.grandchild(False)

    def test_reject_renamed_run_and_digest(self):
        self.grandchild(True)

    def test_change_alternative(self):
        result=sc.access(self.doc)
        self.assertEqual([r["run"] for r in result["after_terminal"]["alternative_runs"]],["base","child"])
        self.assertTrue(result["proposal_after_erase"][0]["erased"])
        self.assertEqual(result["used"],1)

    def replaced(self):
        self.doc["replacements"]["child"]="replacement"
        result=sc.access(self.doc)
        self.assertIn("child",result["changed"])
        for k in ("proposal_retained","proposal_after_erase"):
            self.assertFalse(result[k][0]["erased"])
        for k in ("runs","alternative_runs"):
            self.assertEqual([r["run"] for r in result["after_terminal"][k]],["base"])

    def test_change_child_bytes(self):
        self.replaced()

    def test_change_child_erasable(self):
        self.doc["log"][2]["keep_derived"]=False
        self.doc["erase"].append("child")
        self.replaced()

    def test_change_limit(self):
        self.doc["grant"]["limit"]=self.record["limit"]=2
        frozen=sc.resolve_account(self.record,self.doc["grant"],self.doc["files"])
        result=sc.account(self.record,[],frozen,self.doc["grant"]["limit"])
        self.assertEqual(result,[dict(run="child",erased=False,rerun_allowed=True)])

    def test_change_impact(self):
        self.doc["files"][2]["via"].append("june")
        self.assertEqual(sc.impact(self.doc["files"],[self.doc["log"][2]])["selection"],"shared")

    def test_change_consumption(self):
        other=copy.deepcopy(self.record)
        for key in ("request","use","receipt"):
            other[key]["request_id"]="second"
        other["receipt_sha256"]=canonical(other["receipt"])
        self.assertEqual(sc.consumption([self.record,other,self.record]),2)

    def test_change_confirmed(self):
        files={"a":dict(content="alpha")}
        self.assertEqual(sc.confirmed(files,["a"],[dict(path="a",state="deleted",sha256=digest(b"beta"))]),["a"])

    def test_change_erase(self):
        events=[]
        sc.erase(["x"],{"x":dict(content="alpha")},{"x":"beta"},events)
        self.assertEqual([e["state"] for e in events],["changed"])

    def test_change_barrier(self):
        self.steps.pop(1)
        self.assertEqual(sc.barrier(self.doc,{"may"})[-1]["running"],["pending-run"])


class Evidence(unittest.TestCase):
    def setUp(self):
        self.story=read("story.json")
        self.rows=self.story["rounds"]
        self.raw={p.name:p.read_bytes() for p in (ROOT/"sources").iterdir() if not p.name.startswith("._")}
        self.dispatch=dict(read("dispatch.json"),pending=read("sources/pending.json"))

    def tree(self):
        return sc.tree(self.story,sc.source_items(self.raw),self.dispatch)

    def reject(self,key):
        with self.assertRaisesRegex(Invalid,key):
            self.tree()

    def test_reject_missing_round(self):
        self.rows.pop()
        self.reject("story.json.rounds")

    def test_reject_duplicate_round(self):
        self.rows.append(self.rows[0])
        self.reject("story.json.rounds")

    def test_reject_swapped_round(self):
        self.rows[1]["id"],self.rows[2]["id"]="decided","argument"
        self.reject("story.json.rounds.*ruling")

    def test_reject_unknown_sealed(self):
        self.rows[0]["id"]="unknown"
        self.reject("story.json.rounds.0.id")

    def test_reject_unknown_argument(self):
        self.rows[1]["id"]="unknown"
        self.reject("story.json.rounds.1.id")

    def test_reject_unknown_decided(self):
        self.rows[2]["id"]="unknown"
        self.reject("story.json.rounds.2.id")

    def test_reject_ruling_version(self):
        key="decided.ruling.json"
        self.raw[key]=json.dumps(dict(json.loads(self.raw[key]),base_version=1)).encode()
        self.reject(key+".base_version")

    def test_reject_borrowed_event(self):
        self.raw["argument.round_events.jsonl"]=self.raw["decided.round_events.jsonl"]
        self.reject("argument.round_events.jsonl.*request_id")

    def test_change_source_items(self):
        del self.raw["decided.ruling.json"]
        rows=sc.source_items(self.raw)
        self.assertEqual(sum(v["obligation"]=="dispute" for v in rows),2)

    def test_change_pending(self):
        item=sc.source_items(self.raw)[0]
        result=sc.pending([item],[dict(kind="decision",id="new",refers_to=item)])
        self.assertEqual([r["also_from"] for r in result.values()],[["new"]])

    def test_change_two_disputes(self):
        del self.raw["decided.ruling.json"]
        self.rows[2]["ruling"]=None
        result=self.tree()
        self.assertEqual(result["pending"].count("dispute"),2)
        items=[v["identity"] for v in result["details"] if v["obligation"]=="dispute"]
        self.assertEqual({v["binding_sha256"] for v in items},
                         {digest(self.raw[k+".round.json"]) for k in ("argument","decided")})
        notice=dict(id="one",kind="decision",refers_to=items[1])
        merged=sc.pending(items,[notice])
        self.assertEqual([merged[canonical(i)]["also_from"] for i in items],[[],["one"]])

    def test_reject_merge_cell(self):
        self.story["merge"]["cell"]=[]
        self.reject("story.json.merge.cell.*str")

    def test_reject_alternate_child(self):
        self.story["alternate"]["child"]=[]
        self.reject("story.json.alternate.child.*str")

    def test_reject_proposal_base(self):
        self.story["nodes"][1]["request"]["base"]=[]
        self.reject("story.json.nodes.1.request.base.*str")

    def test_change_progress_after(self):
        self.assertEqual(self.tree()["unseen"],["n4"])
        self.story["progress"][-1]["jobs/n4/events.jsonl"]=999
        self.assertEqual(self.tree()["unseen"],[])

    def test_change_progress_before(self):
        for snap in self.story["progress"]:
            snap["jobs/n0/events.jsonl"]=0
        self.assertEqual(self.tree()["unseen"],["n0","n4"])

    def test_same_other_cursor(self):
        self.story["progress"][-1]["datasets/d1/events.jsonl"]=999
        self.assertEqual(self.tree()["unseen"],["n4"])

    def test_change_empty_progress(self):
        self.story["progress"]=[]
        self.assertEqual(self.tree()["unseen"],["n0","n4"])

    def test_change_all_cursors(self):
        self.story["progress"]=[dict.fromkeys(list(self.story["progress"][0])+
            ["jobs/n0/events.jsonl","jobs/n4/events.jsonl"],999)]
        self.assertEqual(self.tree()["unseen"],[])


class Estimation(unittest.TestCase):
    def mapping(self,key,column,script):
        docs,raw,version,op=model()
        docs["model.json"]["variables"][key]["column"]=column
        raw["model.json"]=json.dumps(docs["model.json"]).encode()
        m=docs["manifest.json"]
        h=digest(raw["model.json"])
        m["reference"]["file_sha256"]["model.json"]=h
        next(f for f in m["files"] if f["path"]=="model.json")["sha256"]=h
        raw["manifest.json"]=json.dumps(m).encode()
        where="model.json.variables."+key+".column"
        if script:
            with tempfile.TemporaryDirectory() as tmp:
                for name,body in raw.items():
                    (Path(tmp)/name).write_bytes(body)
                p=subprocess.run(m["steps"][0]["pipeline"][0],cwd=tmp,capture_output=True,text=True)
                self.assertNotEqual(p.returncode,0)
                self.assertIn(where,p.stderr)
        else:
            with self.assertRaisesRegex(Invalid,where):
                model_check.derive(docs,raw,version,op)

    def test_reject_mapping_xw(self):
        self.mapping("xw","x",False)

    def test_reject_script_xw(self):
        self.mapping("xw","x",True)

    def test_reject_mapping_x(self):
        self.mapping("x","w",False)

    def test_reject_script_x(self):
        self.mapping("x","w",True)

    def test_reject_mapping_y(self):
        self.mapping("y","x",False)

    def test_reject_script_y(self):
        self.mapping("y","x",True)

    def test_change_distribution(self):
        result=sc.distribution([{"12":5},{"12":6}])
        self.assertEqual(result["references"],[12])

    def test_change_build(self):
        docs=model()[0]
        argv=docs["manifest.json"]["steps"][0]["pipeline"][0]
        docs["records.csv"][0]["positive"]="1"
        units=model_check.build(docs,argv)[2]["units.csv"]
        self.assertEqual(units[0]["numerator"],"1")

    def test_change_variation(self):
        data=[dict(app="a",x=1),dict(app="a",x=5)]
        self.assertEqual(numeric.variation(data,["x"],[])["x"]["remaining"],8)

    def test_change_contrast(self):
        f=dict(terms=[dict(estimate=3,factors=[dict(column="x",power=2)])],df=5,vcov=[[1]])
        result=numeric.contrast(f,5,2,0)
        self.assertEqual(result["prediction"]["estimate"],63)
        self.assertEqual(result["effect"]["estimate"],30)

    def test_change_critical(self):
        self.assertAlmostEqual(numeric.critical(2),4.30265272975,places=9)

    def test_change_bitmap(self):
        rows=(ROOT/"project/scan.pbm").read_text().splitlines()
        for i,v in enumerate("26227",2):
            rows[i]=" ".join(list(format(int(v),"03b"))+rows[i].split()[3:])
        self.assertEqual(inventory.bitmap("\n".join(rows).encode())[0],"1.682733560186")

    def test_change_control_target(self):
        doc=read("coverage.json")
        doc["flags"]["control"]["terms"]=["c0"]
        for group in doc["cases"].values():
            for row in group["observations"]:
                if row["argv"][1]=="control":
                    row["terms"]=["c0"]
        out=sc.coverage(doc,doc["cases"]["middle"])
        self.assertEqual(out["checked"],3)
        self.assertEqual(out["not_comparable"],[dict(index=1,fields=["term"])])
        self.assertIsNone(out["worst_overall"])

    def test_reject_missing_target(self):
        doc=read("coverage.json")
        doc["term"]="unknown"
        for group in doc["cases"].values():
            for row in group["observations"]:
                row["term"]=doc["term"]
            group["base"]["sha256"]=canonical({k:v for k,v in group["observations"][0].items() if k!="base"})
            for row in group["observations"]:
                row["base"]=group["base"]
        with self.assertRaisesRegex(Invalid,"coverage.json.base.term"):
            sc.coverage(doc,doc["cases"]["middle"])

    def test_change_negative_anchor(self):
        doc=read("coverage.json")
        group=doc["cases"]["middle"]
        row=group["observations"][0]
        row["estimate"]=-2
        group["base"]["sha256"]=canonical({k:v for k,v in row.items() if k!="base"})
        for r in group["observations"]:
            r["base"]=group["base"]
        out=sc.coverage(doc,group)
        self.assertEqual(out["states"]["control"],"same")
        self.assertEqual(out["states"]["trend"],"opposite")

    def test_reject_legacy_type(self):
        data,skip=check.documents(ROOT)
        data["legacy/manifest.json"]=b'["x"]'
        with self.assertRaisesRegex(Invalid,"legacy/manifest.json.*object"):
            check.compute(data,skip)


class Blocks(unittest.TestCase):
    def variant(self,end=False):
        data,skip=check.documents(ROOT)
        for name in ("project/a/old.csv","project/b/old.csv","models/base/old.csv"):
            lines=data[name].splitlines(True)
            index=3 if end else 1
            lines[index]=b",".join(lines[index].rsplit(b" , ",1))
            data[name]=b"".join(lines)
        tables=read("tables.json")
        ref=data["models/base/old.csv"]
        tables["comparison"]["reference_sha256"]=digest(ref)
        data["tables.json"]=json.dumps(tables).encode()
        return data,skip,tables

    def direct(self,end=False):
        data,_,tables=self.variant(end)
        ref=data["models/base/old.csv"]
        files={k[8:]:v for k,v in data.items() if k.startswith("project/")}
        manifest=read("models/base/manifest.json")
        proof=dict(manifest=canonical(manifest),reference_sha256=digest(ref),reproduced=True,
                   readings=inventory.locate(ref,manifest)[0])
        return inventory.old_table(files,tables["columns"],manifest,ref,
                dict(model_check.derive(*model())[0],n=64),["2025-01","2025-08"],proof)

    def test_change_b_separator(self):
        out=self.direct()
        self.assertEqual(out["confirmed"],"numeric_match")
        self.assertIn("block",out["gaps"]["confirmed"])
        self.assertIn("line 2 column 7",out["gaps"]["confirmed"])

    def test_change_full_b_separator(self):
        data,skip,_=self.variant()
        self.assertEqual(check.compute(data,skip)["old"]["confirmed"],"numeric_match")

    def test_same_end_separator(self):
        self.assertEqual(self.direct(True)["confirmed"],"reproduced")
        data,skip,_=self.variant(True)
        self.assertEqual(check.compute(data,skip)["old"]["confirmed"],"reproduced")

    def test_change_locate(self):
        m=read("models/base/manifest.json")
        m["extract"]["block"]["start_occurrence"]=2
        raw=(ROOT/"models/base/old.csv").read_bytes()
        self.assertEqual(inventory.locate(raw+raw,m)[0]["estimate"]["line"],6)


class Publication(unittest.TestCase):
    def collision(self,mode,key):
        with tempfile.TemporaryDirectory() as tmp:
            root=shutil.copytree(ROOT,Path(tmp)/"sample",symlinks=True,ignore=shutil.ignore_patterns("._*"))
            out=root/"expected.json"
            out.write_text("{}")
            if mode=="empty":
                (root/key).mkdir()
            elif mode=="parent":
                (root/key).rename(root/"declared")
                (root/key).symlink_to("declared")
            elif mode=="pair":
                (root/key).unlink()
                os.link(root/"project/new.R",root/key)
            else:
                out.unlink()
                if mode=="link":
                    out.symlink_to("story.json")
                else:
                    os.link(root/("contracts.py" if mode=="program" else "story.json"),out)
            def snapshot():
                return {p:(p.read_bytes(),p.lstat().st_mtime_ns) for p in root.rglob("*") if p.is_file()}
            before=snapshot()
            p=subprocess.run([sys.executable,"-I",root/"generate.py"],capture_output=True,text=True)
            self.assertTrue(before==snapshot(),"publication changed original files")
            self.assertNotEqual(p.returncode,0)
            self.assertIn(key,p.stderr)

    def test_reject_extra_directory(self):
        self.collision("empty","models/extra")

    def test_reject_parent_symlink(self):
        self.collision("parent","models")

    def test_reject_answer_symlink(self):
        self.collision("link","expected.json")

    def test_reject_answer_hardlink(self):
        self.collision("hard","expected.json")

    def test_reject_program_hardlink(self):
        self.collision("program","expected.json")

    def test_reject_source_hardlink(self):
        self.collision("pair","project/a/analyse.R")


if __name__=="__main__":
    unittest.main()
