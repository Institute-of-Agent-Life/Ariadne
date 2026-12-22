"""Direct contrasts without scenario premises. reject / change / same name the expected outcome."""
from copy import deepcopy
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT=Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
sys.dont_write_bytecode=True
import check
import claims
import contrasts
import impact
import live
import premises
import records
import revision
import test_census
from records import canonical,sha,read


def numbered(rows):
    return [dict(row,seq=i) for i,row in enumerate(rows,1)]


class Replay(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.inputs=[read(ROOT/(name+".json")) for name in ("graph","paper","evidence","review")]
        cls.inputs[0]=check.loaded(ROOT,cls.inputs[0])
        cls.docs=revision.read_docs(ROOT)

    def setUp(self):
        self.g,self.p,self.e,self.r=deepcopy(self.inputs)
        self.plan=self.g["plan"]
        tmp=tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp=Path(tmp.name)

    def race(self,case,edit):
        stream=self.g["races"][case]
        rows=stream["events"]
        rows[:]=numbered(edit(rows))
        with self.assertRaisesRegex(ValueError,"graph.json.races.*(rights|wait)"):
            impact.race(stream)

    def test_reject_rights_split_lock(self):
        self.race("after",lambda r:r[:5]+r[-4:-2]+[r[-1]]+r[5:-4]+[r[-4]]+r[-2:])

    def test_reject_after_without_revocation(self):
        self.race("after",lambda r:[e for e in r if e["intent"]!="rights"])

    def test_reject_wait_without_revocation(self):
        self.race("wait",lambda r:[e for e in r if e["intent"]!="rights"])

    def test_reject_duplicate_publish(self):
        self.race("after",lambda r:r[:-1]+r[-2:])

    def test_reject_no_wait(self):
        self.race("wait",lambda r:[e for e in r if e["op"]!="wait"])

    def test_reject_proposal_as_trusted(self):
        self.r["trusted"]=[self.r["binding"]["proposal"]]
        self.merge()
        with self.assertRaisesRegex(ValueError,"review.json.trusted.*run"):
            claims.review(self.r)

    def merge(self,option="conditional"):
        self.r["events"]=[dict(seq=1,op="merge",by="researcher",checks=["left","right"]),
                          dict(seq=2,op="choose",by="researcher",option=option)]

    def test_reject_claim_as_rerun(self):
        self.r["rerun"]["kind"]="claim"
        self.r["planned_checks"][1]["expects"]["kind"]="claim"
        with self.assertRaisesRegex(ValueError,"review.json.*rerun"):
            claims.review(self.r)

    def retry(self,rows):
        return impact.fold(dict(self.plan,events=numbered(rows)))

    def test_reject_consumed_grant(self):
        with self.assertRaisesRegex(ValueError,"graph.json.plan.*consumed"):
            self.retry([self.plan["events"][0],self.plan["retry"][0],
                        dict(op="retry",authorization="another"),self.plan["events"][0]])

    def test_reject_failed_reselection(self):
        with self.assertRaisesRegex(ValueError,"graph.json.plan.*failed"):
            self.retry(self.plan["retry"]+[dict(op="receipt",run="A1"),dict(op="reselect",run="A1")])

    def test_reject_prior_generation(self):
        with self.assertRaisesRegex(ValueError,"graph.json.plan.*generation"):
            self.retry(self.plan["events"][:1]+self.plan["retry"]+[self.plan["events"][-1]])

    def test_change_second_reselection(self):
        rows=self.plan["events"]+[dict(seq=4,op="reselect",run="A1")]
        out=impact.fold(dict(self.plan,events=rows+rows[-1:]))
        self.assertEqual(out["generations"],dict(A=1,B=3,C=3,D=3))
        self.assertEqual(out.get("selected"),"A1")

    def reruns(self,root=ROOT):
        return check.reruns(self.g,check.panel(root,"old"),check.panel(root,"new"),root)[0]

    def test_reject_zero_old_digest(self):
        self.g["pending"][0]["old_sha256"]="0"*64
        with self.assertRaisesRegex(ValueError,"pending.*old_sha256"):
            self.reruns()

    def test_reject_wrong_old_digest(self):
        self.g["pending"][0]["old_sha256"]=self.plan["receipts"][0]["outputs"]["unit"]
        with self.assertRaisesRegex(ValueError,"pending.*old_sha256"):
            self.reruns()

    def test_reject_a2_old_digest(self):
        self.g["pending"][0]["old_sha256"]=self.plan["receipts"][1]["outputs"]["unit"]
        with self.assertRaisesRegex(ValueError,"pending.0.old_sha256"):
            self.reruns()

    def test_reject_other_output_digest(self):
        self.g["pending"][0]["old_sha256"]=self.plan["receipts"][0]["outputs"]["sample"]
        with self.assertRaisesRegex(ValueError,"pending.0.old_sha256"):
            self.reruns()

    def test_reject_interrupted_recovery_without_recover(self):
        stream=self.g["races"]["committed_export"]
        events=stream["events"]
        i=next(i for i,e in enumerate(events) if e["intent"]=="rights" and e["op"]=="recover")
        stream["events"]=numbered(events[:i]+events[i-2:i]+events[i:])
        with self.assertRaisesRegex(ValueError,"races.*rights.*recover"):
            impact.race(stream)

    def test_reject_empty_second_export_lock(self):
        stream=self.g["races"]["after"]
        stream["events"]=numbered(stream["events"]+[dict(intent="export",op=op) for op in ("lock","unlock")])
        with self.assertRaisesRegex(ValueError,"races.*export.*(recheck|terminal)"):
            impact.race(stream)

    def test_same_block_directive(self):
        self.assertEqual(impact.classify("do","/*\nversion 16\n*/","/*\nversion 17\n*/"),"cosmetic")
        self.assertEqual(impact.classify("do","version 16","version 17"),"undecided")

    def reading(self):
        return impact.reading(self.g,impact.trace(self.g))

    def test_reject_switch_in_place(self):
        self.g["reading"][4].update(document="north",sentence="result",state="accepted")
        with self.assertRaisesRegex(ValueError,"reading.*study"):
            self.reading()

    def refresh_graph(self):
        contrasts.refresh_nodes(self.inputs[0],self.g)
        check.linked(ROOT,dict(graph=self.g,review=self.r,evidence=self.e,numbers=read(ROOT/"numbers.json")))

    def change_node(self,k,**changes):
        ref=self.g["nodes"][k]
        old=deepcopy(ref)
        ref.update(changes)
        body=self.g["contents"][k]
        body.update(changes)
        for content in self.g["contents"].values():
            for i,source in enumerate(content["sources"]):
                if source==old:
                    content["sources"][i]=ref
        ref["sha256"]=sha(canonical(body))
        for group in self.g["uses"].values():
            for edge in group.values():
                for key in ("ref","consumer"):
                    if edge.get(key)==old:
                        edge[key]=ref

    def test_reject_all_north(self):
        for k,node in self.g["nodes"].items():
            if node["study"]["id"]=="south":
                self.change_node(k,study=dict(id="north",synthetic=True))
        self.refresh_graph()
        self.g["reading"][4]["document"]="north"
        with self.assertRaisesRegex(ValueError,"reading.*study"):
            self.reading()

    def test_change_figure_identity(self):
        before=impact.trace(self.g)
        self.change_node("figure",kind="sentence")
        self.refresh_graph()
        self.assertNotEqual(before,impact.trace(self.g))

    def test_reject_south_gap(self):
        del self.g["uses"]["south-measure"]["south-run"]
        self.g["contents"]["south-run"]["sources"]=[]
        self.refresh_graph()
        with self.assertRaisesRegex(ValueError,"south-run.*gap"):
            impact.trace(self.g)

    def table(self,i,change):
        item=self.g["comparisons"][i]
        path=self.tmp/item["path"]
        t=read(ROOT/path.name)
        change(t["request"],t["output"])
        path.write_bytes(canonical(t))
        item["ref"]["sha256"]=item["ref"]["id"]=sha(path.read_bytes())

    def tables(self):
        for entry in self.g["comparisons"]:
            if not (self.tmp/entry["path"]).exists():
                shutil.copyfile(ROOT/entry["path"],self.tmp/entry["path"])
        return check.comparisons(self.tmp,self.g)

    def test_reject_run_group(self):
        def replace(q,t):
            r=self.plan["receipts"][3]
            q["common_new"].update(id=r["run"],sha256=r["run_sha256"])
            t["cells"][2].update(run=r["run"],run_sha256=r["run_sha256"])
        self.table(1,replace)
        with self.assertRaisesRegex(ValueError,"comparison.*run group"):
            self.tables()

    def test_reject_tolerances(self):
        for i in range(2):
            self.table(i,lambda q,t:q.update(estimate_abs="0.5"))
        with self.assertRaisesRegex(ValueError,"comparison.*estimate_abs"):
            self.tables()

    def test_change_fractional_delta(self):
        r=self.plan["receipts"][2]
        self.archive_change("A3","report.json",lambda b:canonical(dict(json.loads(b),estimate=.216)))
        def change(q,t):
            q["common_new"]["sha256"]=r["run_sha256"]
            t["cells"][2].update(estimate=.216,run_sha256=r["run_sha256"])
            t["steps"][1]["delta"]=t["total"]["delta"]=.001
        for i in range(2):
            self.table(i,change)
        self.assertEqual(len(self.tables()),2)

        root=self.complete("A3")
        check.compare(check.compute(root),read(root/"expected.json"))

    def complete(self,*runs):
        """A full copy holding the edited archives and tables, with every reference updated."""
        root=shutil.copytree(ROOT,self.tmp/"case",ignore=shutil.ignore_patterns("._*"))
        original=contrasts.snapshot(root)
        updates={}
        for key in runs:
            folder=self.tmp/"receipts"/key
            run="receipts/"+key+"/run.json"
            updates.update(contrasts.rebound({**original,**updates},run,(folder/"run.json").read_bytes()))
            for path in folder.rglob("*"):
                if path.is_file():
                    updates[path.relative_to(self.tmp).as_posix()]=path.read_bytes()
        for entry in self.g["comparisons"]:
            name=entry["path"]
            if (self.tmp/name).exists():
                updates.update(contrasts.rebound({**original,**updates},name,(self.tmp/name).read_bytes()))
        for name,raw in updates.items():
            (root/name).write_bytes(raw)
        return root

    def mentions(self):
        return claims.claims(self.e,self.p,self.docs[0],check.comparisons(ROOT,self.g))

    def bind_all(self,key):
        for loc in [self.e["result"]]+[m["result"] for m in self.e["mentions"] if m["result"]]:
            loc["locator"]["comparison"]["key"]=key

    def test_reject_missing_cell(self):
        self.bind_all("Z")
        with self.assertRaisesRegex(ValueError,"mentions.*key"):
            self.mentions()

    def test_reject_six_rebound(self):
        self.bind_all("B")
        with self.assertRaisesRegex(ValueError,"mentions.*result"):
            self.mentions()

    def test_reject_wrong_document_version(self):
        row=self.e["mentions"][3]
        row["document"]["version"]=row["sentence"]["version"]=99
        with self.assertRaisesRegex(ValueError,"mentions.3.document"):
            self.mentions()

    def test_reject_eighth_sentence(self):
        docs=self.e["document"]
        docs.append("第八處 20%")
        rows=self.e["mentions"]
        m=deepcopy(rows[-1])
        rows.append(m)
        m.update(text=docs[-1],span=[0,len(docs[-1])])
        m["sentence"].update(id=m["document"]["id"]+"#7",sha256=sha(docs[-1].encode()))
        for row in rows+self.e["registration"]:
            row["document"]["sha256"]=sha(canonical(docs))
        with self.assertRaisesRegex(ValueError,"mentions.*7"):
            self.mentions()

    def paper_error(self,msg):
        with self.assertRaisesRegex(ValueError,"paper.json.*"+msg):
            check.manuscript(self.p,self.docs)

    def test_reject_run_ancestor(self):
        for ref in [self.p["base"]]+[x["base"] for x in self.p["decisions"]]+[x["ancestor"] for x in self.p["incoming"]]:
            ref["kind"]="run"
        self.paper_error("document")

    def test_reject_unoffered_text(self):
        self.p["decisions"][1]["spans"][0]["text"]="別的字"
        self.paper_error("accept")

    def test_reject_wrong_candidate(self):
        self.p["decisions"][1].update(item_version=2,candidate_sha256=self.p["revisions"][1]["candidate_sha256"])
        self.paper_error("version")

    def test_reject_single_entry(self):
        for x in self.p["writes"]:
            x["entry"]="south"
        self.paper_error("entry")

    def test_reject_retry_by_winner(self):
        self.p["writes"][2]["entry"]="north"
        self.paper_error("retry")

    def test_reject_decimal_overflow(self):
        self.p["incoming"][0]["estimate"]="1e999999999999999999999"
        self.paper_error("incoming.0.estimate.*range")

    def product(self,name,content):
        shutil.copyfile(ROOT/"new.csv",self.tmp/"input.csv")
        shutil.copyfile(ROOT/"new/measurement.json",self.tmp/"measurement.json")
        out=self.tmp/"outputs"
        out.mkdir()
        for key in ("input.csv","measurement.json"):
            shutil.copyfile(self.tmp/key,out/key)
        stdout=subprocess.check_output([sys.executable,"-I",ROOT/"estimate.py","up"],cwd=out)
        (out/"out/estimate.txt").write_bytes(stdout)
        live.verify_outputs(self.tmp,ROOT/"new.csv",False)
        path=out/"out"/name
        path.write_bytes(content(path.read_bytes()))
        with self.assertRaisesRegex(ValueError,name+".*(object|lines)"):
            live.verify_outputs(self.tmp,ROOT/"new.csv",False)

    def test_reject_report_null(self):
        self.product("report.json",lambda _:b"null")

    def test_reject_extra_line(self):
        self.product("estimate.txt",lambda data:data+b"extra\n")

    def test_same_star_comment(self):
        self.assertEqual(impact.classify("do","  * keep if x>0","  * keep if x>1"),"cosmetic")

    def test_same_block_comment(self):
        self.assertEqual(impact.classify("do","/*\nkeep if x>0\n*/","/*\nkeep if x>1\n*/"),"cosmetic")

    def test_same_eval_comment(self):
        self.assertEqual(impact.classify("do","* eval(x)","* eval(y)"),"cosmetic")

    def test_change_stata_keep(self):
        self.assertEqual(impact.classify("do","keep if x>0","keep if x>1"),"sample")

    def test_change_wrapped_eval(self):
        self.assertEqual(impact.classify("py","(eval)(s)","(eval)(t)"),"undecided")

    def test_change_wrapped_exec(self):
        self.assertEqual(impact.classify("py","(exec)(s)","(exec)(t)"),"undecided")

    def test_reject_unrelated_cycle(self):
        self.assertFalse(test_census.explains("graph.json","plan.receipts.3.n","graph.json.plan.deps cycle"))

    def test_reject_unrelated_prev(self):
        self.assertFalse(test_census.explains("paper.json","decisions.4.spans.0.text","paper.json.decisions.0.prev missing"))

    def test_change_percent(self):
        self.assertEqual(claims.change("40","60"),[20,50])

    def test_change_conflicting_votes(self):
        self.assertEqual(claims.state(["C","S"],False,False),"conflict")

    def test_change_access(self):
        self.assertEqual(claims.access(["full"],"新版"),"新版")

    def test_change_figure(self):
        src=dict(spec=dict(units="cm"),script="pass",style={},data="x")
        self.assertEqual(impact.figure(src,dict(src,spec=dict(units="mm"))),"value")

    def test_change_replace(self):
        self.assertEqual(impact.replacement({"fresh":"input"},[],True),"no_replacement")

    def test_change_replay(self):
        deps={"new":{},"next":{"new":["unit"]}}
        self.assertEqual(impact.replay(deps,{"new":"invalidated"}),{"new":"invalidated","next":"blocked"})

    def test_reject_moved_original_note(self):
        from zipfile import ZipFile
        original,other=self.p["plans"]["move"][0][:2]
        for name,mark in (("paper.md","[^1]"),("paper.tex",r"\footnote{"+self.docs[-1]+"}")):
            s=(ROOT/name).read_text()
            (self.tmp/name).write_text(s.replace(mark,"",1).replace(original,original+mark))
        with ZipFile(ROOT/"paper.docx") as src,ZipFile(self.tmp/"paper.docx","w") as out:
            for name in src.namelist():
                raw=src.read(name)
                if name=="word/document.xml":
                    raw=raw.replace((original+other).encode(),original.encode()).replace(
                        b'footnoteReference w:id="1"/></w:r><w:r><w:t>',b'footnoteReference w:id="1"/></w:r><w:r><w:t>'+other.encode())
                out.writestr(name,raw)
        self.docs=revision.read_docs(self.tmp)
        for ref in [self.p["base"]]+[e["base"] for e in self.p["decisions"]]+[e["ancestor"] for e in self.p["incoming"]]:
            ref["sha256"]=self.docs.digest
        self.paper_error("footnote")

    def test_reject_unread_audience(self):
        from unittest.mock import patch
        import schema
        self.p["audience"]="draft"
        with patch.dict(schema.paper,audience={"draft","public"}):
            trials=[v for path,v in test_census.alternatives(self.p,"paper") if path==("audience",)]
            self.assertIn("public",trials,"paper.json.audience no legal alternative")
            altered=dict(self.p,audience=trials[0])
            schema.validate("paper",altered)
            neutral=set()
            if check.manuscript(altered,self.docs)==check.manuscript(self.p,self.docs):
                neutral.add("paper.json.audience")
            with self.assertRaisesRegex(AssertionError,"paper.json.audience"):
                test_census.verify_inert(neutral,{})

    def test_change_selection_identity(self):
        self.trust("A2")
        self.merge()
        old=claims.review(self.r,self.g)
        self.merge("total")
        self.assertEqual(old["review"]["selected"],dict(estimand="conditional",event_seq=2))
        self.assertEqual(claims.review(self.r,self.g)["review"]["selected"],dict(estimand="total",event_seq=2))

    def test_same_raw_outputs(self):
        self.product_files()
        r=self.plan["receipts"][0]
        for key in r["outputs"]:
            self.assertEqual(r["outputs"][key],sha((self.tmp/"out"/(key+".csv")).read_bytes()))
        self.assertEqual(self.reruns()["initial"]["first"],"A1")

    def product_files(self):
        shutil.copyfile(ROOT/"new.csv",self.tmp/"input.csv")
        shutil.copyfile(ROOT/"new/measurement.json",self.tmp/"measurement.json")
        subprocess.check_output([sys.executable,"-I",ROOT/"estimate.py","up"],cwd=self.tmp)

    def trust(self,run,stream="events",seq=3,gen=1):
        row=next(r for r in self.plan["receipts"] if r["run"]==run)
        self.r["trusted"]=[dict(self.g["nodes"]["run"],id=run,sha256=row["run_sha256"])]
        self.r["binding"].update(stream=stream,event_seq=seq,gen=gen)
        self.r["rerun"]["sha256"]=sha(canonical(self.r["binding"]))
        self.r["planned_checks"][1]["expects"]=self.r["rerun"]
        self.merge()

    def test_change_current_trusted(self):
        self.trust("A2")
        self.assertEqual(claims.review(self.r,self.g)["review"]["state"],"done")

    def test_reject_superseded_time(self):
        self.trust("A1",seq=2)
        with self.assertRaisesRegex(ValueError,"binding.event_seq"):
            claims.review(self.r,self.g)

    def test_reject_wrong_trusted(self):
        self.trust("A1")
        with self.assertRaisesRegex(ValueError,"trusted selected"):
            claims.review(self.r,self.g)

    def test_change_switch_trusted(self):
        self.trust("A3","switch")
        self.assertEqual(claims.review(self.r,self.g)["review"]["choose"],"ready")

    def test_reject_switch_previous(self):
        self.trust("A2","switch")
        with self.assertRaisesRegex(ValueError,"trusted selected"):
            claims.review(self.r,self.g)

    def observed_retry(self):
        self.plan["retry"]=numbered(self.plan["events"][:1]+self.plan["retry"])

    def test_change_retry_trusted(self):
        self.observed_retry()
        self.trust("A4","retry",4,2)
        self.assertEqual(claims.review(self.r,self.g)["review"]["state"],"done")
        self.assertEqual(self.retry(self.plan["retry"])["selected"],"A4")

    def test_reject_retry_old_trusted(self):
        self.observed_retry()
        self.trust("A2","retry",4,2)
        with self.assertRaisesRegex(ValueError,"trusted selected"):
            claims.review(self.r,self.g)

    def test_reject_wrong_bound_generation(self):
        self.plan["grants"][3]["bound"]["gen"]=1
        with self.assertRaisesRegex(ValueError,"bound generation"):
            self.retry(self.plan["retry"])

    def test_reject_failed_replace(self):
        with self.assertRaisesRegex(ValueError,"failed run"):
            self.retry(self.plan["retry"]+[dict(op="replace",run="A1")])

    def test_reject_old_role(self):
        self.g["pending"][0]["role"]="script"
        with self.assertRaisesRegex(ValueError,"pending.0.role"):
            self.reruns()

    def test_reject_old_path(self):
        self.g["pending"][0]["path"]="other.csv"
        with self.assertRaisesRegex(ValueError,"pending.0.path"):
            self.reruns()

    def alternate_base(self,register):
        for folder in ("new","old"):
            (self.tmp/folder).mkdir()
            shutil.copyfile(ROOT/folder/"measurement.json",self.tmp/folder/"measurement.json")
            shutil.copyfile(ROOT/(folder+".csv"),self.tmp/(folder+".csv"))
        folder=self.tmp/"receipts/B1"
        (folder/"files").mkdir(parents=True)
        data=(ROOT/"receipts/A2/outputs/out/unit.csv").read_bytes()
        (folder/"files/upstream.csv").write_bytes(data)
        b=read(ROOT/"receipts/B0/run.json")
        b["files"][0]["sha256"]=sha(data)
        b["run_id"]="B1"
        (folder/"run.json").write_bytes(canonical(b))
        ref=dict(self.plan["bases"]["B"],id="B1",sha256=sha(canonical(b)))
        self.g["pending"][0].update(base=ref,old_sha256=sha(data))
        if register:
            self.plan["bases"]["B"]=ref
        for entry in self.g["comparisons"]:
            shutil.copyfile(ROOT/entry["path"],self.tmp/entry["path"])
        return check.reruns(self.g,check.panel(ROOT,"old"),check.panel(ROOT,"new"),self.tmp)[0]["resolved"]

    def test_reject_unregistered_base(self):
        with self.assertRaisesRegex(ValueError,"pending.0.base"):
            self.alternate_base(False)

    def test_change_registered_base(self):
        original=self.reruns()["resolved"]
        other=self.alternate_base(True)
        self.assertNotEqual(original,other)
        self.assertEqual(other["current"][0]["id"],"B1")

    def test_reject_missing_appendix(self):
        del self.g["nodes"]["appendix"],self.g["contents"]["appendix"],self.g["uses"]["aside"]
        with self.assertRaisesRegex(ValueError,"unrelated"):
            self.reading()

    def test_reject_reconnected_appendix(self):
        self.g["contents"]["appendix"]["sources"]=[self.g["nodes"]["figure"]]
        del self.g["uses"]["aside"]
        self.refresh_graph()
        self.assertIn("appendix",impact.trace(self.g)["withdraw"])
        with self.assertRaisesRegex(ValueError,"unrelated"):
            self.reading()

    def test_reject_appendix_decision(self):
        self.g["reading"]=numbered([dict(op="decide",sentence="appendix",action="discuss")]+self.g["reading"])
        with self.assertRaisesRegex(ValueError,"unrelated state appendix"):
            self.reading()

    def test_same_unrelated_content(self):
        out=self.reading()
        self.assertEqual(out["unrelated"],{"appendix":"accepted"})
        self.assertEqual({out["states"][k] for k in ("abstract","result","talk")},{"accepted","conflict","needs_review"})

    def archive_change(self,key,file,mutate):
        folder=shutil.copytree(ROOT/"receipts"/key,self.tmp/"receipts"/key)
        path=folder/"outputs/out"/file
        path.write_bytes(mutate(path.read_bytes()))
        info=read(folder/"run.json")
        next(x for x in info["outputs"] if x["path"]=="out/"+file)["sha256"]=sha(path.read_bytes())
        raw=canonical(info)
        (folder/"run.json").write_bytes(raw)
        row=next(r for r in self.plan["receipts"] if r["run"]==key)
        row.update(records.archive(folder,key,sha(raw)))

    def d_cell(self,**fields):
        self.table(0,lambda q,t:t["cells"][-1].update(fields))
        with self.assertRaisesRegex(ValueError,"comparison.*cells.D"):
            self.tables()

    def test_reject_missing_d(self):
        self.table(0,lambda q,t:t["cells"].pop())
        with self.assertRaisesRegex(ValueError,"cells A-D"):
            self.tables()

    def test_reject_d_status(self):
        self.d_cell(status="absent")

    def test_reject_d_reason(self):
        self.d_cell(reason="unavailable")

    def test_reject_d_missing(self):
        self.d_cell(missing=[])

    def test_reject_extra_cell(self):
        self.table(0,lambda q,t:t["cells"].append(t["cells"][0]))
        with self.assertRaisesRegex(ValueError,"cells A-D"):
            self.tables()

    def test_reject_duplicate_cell(self):
        self.table(0,lambda q,t:t["cells"][-1].update(cell="A"))
        with self.assertRaisesRegex(ValueError,"cells A-D"):
            self.tables()

    def test_reject_renamed_cell(self):
        self.table(0,lambda q,t:t["cells"][-1].update(cell="E"))
        with self.assertRaisesRegex(ValueError,"cells A-D"):
            self.tables()

    def score_only(self,i):
        self.g["comparisons"][i]["new_spec"]["variables"]=["score"]
        self.table(i,lambda q,t:t["cells"][-1].update(status="absent",reason=None,missing=[]))

    def test_reject_d_spec_conflict(self):
        self.score_only(1)
        with self.assertRaisesRegex(ValueError,"comparison.*new_spec.*comparison"):
            self.tables()

    def test_reject_score_only_missing(self):
        for item in self.g["comparisons"]:
            item["new_spec"]["variables"]=["score"]
        with self.assertRaisesRegex(ValueError,"comparison.*cells.D.status"):
            self.tables()

    def test_change_score_only(self):
        for i in range(2):
            self.score_only(i)
        self.assertEqual([t["cells"][-1]["status"] for t in self.tables().values()],["absent"]*2)
        self.assertEqual([t["cells"][-1]["status"] for t in check.comparisons(ROOT,check.loaded(ROOT,read(ROOT/"graph.json"))).values()],["not_estimable"]*2)

    def lag(self,empty):
        def add(raw):
            lines=raw.decode().splitlines()
            return ("\n".join([lines[0]+",lag"]+[v+("," if i==0 and empty else ",1") for i,v in enumerate(lines[1:])])+"\n").encode()
        self.archive_change("A1","unit.csv",add)
        digest=self.plan["receipts"][0]["run_sha256"]
        def update(q,t):
            q["original_old"]["sha256"]=t["cells"][0]["run_sha256"]=digest
            if not empty:
                t["cells"][-1].update(status="absent",reason=None,missing=[])
        for i in range(2):
            self.table(i,update)
        return [t["cells"][-1]["status"] for t in self.tables().values()]

    def test_change_complete_lag(self):
        self.assertEqual(self.lag(False),["absent"]*2)

    def test_same_partial_lag(self):
        self.assertEqual(self.lag(True),["not_estimable"]*2)

    def test_reject_unit_join(self):
        with self.assertRaisesRegex(ValueError,"unit.csv.*join"):
            self.archive_change("A1","unit.csv",lambda b:b.replace(b"sun",b"star"))

    def test_reject_nonexistent_cell_field(self):
        for loc in [self.e["result"]]+[m["result"] for m in self.e["mentions"] if m["result"]]:
            loc["locator"]["comparison"]["field"]="invented"
        with self.assertRaisesRegex(ValueError,"mentions.*field"):
            self.mentions()

    def test_reject_same_piece_wrong_version(self):
        self.p["candidates"][1]["pieces"][1]["text"]="已核對"
        digest=sha("改寫段已核對".encode())
        self.p["revisions"][1]["candidate_sha256"]=digest
        self.p["decisions"][1].update(item_version=2,candidate_sha256=digest)
        self.paper_error("version")

    def test_change_visible_candidate(self):
        version=self.p["revisions"][1]
        version["from_seq"]=1
        for decision in self.p["decisions"][1:]:
            decision.update(item_version=2,candidate_sha256=version["candidate_sha256"])
        self.paper_error("accept")
        self.p["decisions"][1]["spans"][0]["text"]="待補充"
        after=check.manuscript(self.p,self.docs)["decisions"][2]
        self.assertEqual(after["text"],"結果段待補充")
        self.assertEqual(after["active"],[dict(item="B",span=[3,7],item_version=2,
            candidate_sha256=version["candidate_sha256"],action="accept",text="待補充")])

    def test_same_footnote_owner(self):
        self.p["incoming_note"]=dict(self.p["original_note"],sentence_id=2)
        result=check.manuscript(self.p,self.docs)["V287"]
        self.assertFalse(result["detached"])
        self.assertEqual(result["original"],self.p["original_note"])
        self.assertEqual(result["incoming"],self.p["incoming_note"])

    def test_same_continued_statement(self):
        self.assertEqual(impact.classify("do","keep if /// one\n x>1","keep if /// two\n x>1"),"cosmetic")

    def test_change_comment_symbols_in_string(self):
        self.assertEqual(impact.classify("do",'display "/* * // keep if x>0 */"','display "/* * // keep if x>1 */"'),"value")

    def test_reject_significant_digits(self):
        with self.assertRaisesRegex(ValueError,"report.estimate decimal range"):
            records.decimal("1"*401,"report.estimate")

    def test_same_exponent_limit(self):
        self.assertEqual(records.decimal("1e400","limit"),check.Decimal("1e400"))

    def test_change_replayed_review(self):
        self.trust("A2")
        shutil.copytree(ROOT,self.tmp,dirs_exist_ok=True)
        (self.tmp/"review.json").write_bytes(canonical(self.r))
        result=check.compute(self.tmp,scenario=False)
        self.assertEqual(result["review"]["state"],"done")

    def test_change_render_outcome(self):
        self.assertEqual(check.error_of(revision.render,"abcdef",[],[3],[0,1],False),"rendered")

    def test_reject_delivery_before_rights_recovery(self):
        case=self.g["races"]["committed_export"]
        steps=("paper.lock paper.commit paper.unlock paper.recover export.precheck "
               "rights.lock rights.commit rights.interrupt "
               "export.lock export.recheck export.rename export.read export.ready export.unlock "
               "rights.lock rights.recover rights.unlock").split()
        case["events"]=numbered([dict(zip(("intent","op"),x.split("."))) for x in steps])
        with self.assertRaisesRegex(ValueError,"races.9.export.lock.*rights recover"):
            impact.race(case)

    def test_reject_lookup_before_rights_recovery(self):
        case=self.g["races"]["committed_export"]
        rows=case["events"]
        i=next(i for i,e in enumerate(rows) if e["op"]=="interrupt")+1
        case["events"]=numbered(rows[:i]+[dict(intent="lookup",op=op) for op in ("lock","snapshot","unlock")]+rows[i:])
        case["required"].append("lookup")
        with self.assertRaisesRegex(ValueError,"races.9.lookup.lock.*rights recover"):
            impact.race(case)

    def test_reject_wait_without_later_revocation(self):
        case=self.g["races"]["wait"]
        case["events"]=numbered([e for e in case["events"] if e["intent"]!="rights" or e["op"]=="wait"])
        case["required"].remove("rights")
        with self.assertRaisesRegex(ValueError,"races.8.rights.wait.*acquire"):
            impact.race(case)

    def test_reject_after_without_declared_revocation(self):
        g=read(ROOT/"graph.json")
        premises.validate("graph",g,self.docs)
        case=g["races"]["after"]
        case["events"]=numbered([e for e in case["events"] if e["intent"]!="rights"])
        case["required"].remove("rights")
        with self.assertRaisesRegex(ValueError,"graph.json.races.after.required fixed scenario"):
            premises.validate("graph",g,self.docs)

    def test_same_revocation_outcomes(self):
        keys=("ready","refused","waited","recovered_rights")
        got={k:tuple(impact.race(self.g["races"][k])[x] for x in keys) for k in ("committed_export","wait","after")}
        self.assertEqual(got,dict(committed_export=(False,True,False,True),wait=(True,False,True,False),
                                  after=(True,False,False,False)))

    def foreign(self,*refs):
        self.trust("A2")
        self.r=deepcopy(self.r)
        south=dict(id="south",synthetic=True)
        for ref in refs:
            {"proposal":self.r["binding"]["proposal"],"rerun":self.r["rerun"],
             "trusted":self.r["trusted"][0]}[ref]["study"]=south
        self.r["rerun"]["sha256"]=sha(canonical(self.r["binding"]))
        for row,ref in zip(self.r["planned_checks"],(self.r["binding"]["proposal"],self.r["rerun"])):
            row["expects"]=deepcopy(ref)

    def rejected_review(self,reason):
        with self.assertRaisesRegex(ValueError,reason):
            claims.review(self.r,self.g)
        root=self.complete()
        (root/"review.json").write_bytes(canonical(self.r))
        with self.assertRaisesRegex(ValueError,reason):
            check.compute(root,False)

    def test_reject_foreign_rerun(self):
        self.foreign("rerun")
        self.rejected_review("review.json.rerun study")

    def test_reject_foreign_review_chain(self):
        self.foreign("proposal","rerun","trusted")
        with self.assertRaisesRegex(ValueError,"review.json.binding.proposal study"):
            claims.review(self.r,self.g)

    def test_same_study_review(self):
        self.foreign()
        root=self.complete()
        (root/"review.json").write_bytes(canonical(self.r))
        self.assertEqual(check.compute(root,False)["review"]["state"],"done")

    def test_change_failure_after_observation(self):
        self.observed_retry()
        got=self.reruns()
        self.assertEqual(got["failure"],["failed","blocked"])
        self.assertEqual(got["retry"]["selected"],"A4")

    def replayed(self,name,edit):
        root=self.complete()
        obj=read(root/name)
        edit(obj)
        (root/name).write_bytes(canonical(obj))
        return check.compute(root,False)

    def test_same_replayed_selection(self):
        got=self.replayed("graph.json",lambda g:g["plan"]["events"].append(g["plan"]["events"][-1]))
        self.assertEqual(got,check.compute(ROOT))

    def test_same_replayed_failure(self):
        got=self.replayed("graph.json",lambda g:g["plan"]["retry"].insert(1,g["plan"]["retry"][0]))
        self.assertEqual(got,check.compute(ROOT))

    def test_change_switch_after_replay(self):
        self.plan["events"].append(self.plan["events"][-1])
        self.trust("A3","switch")
        self.assertEqual(claims.review(self.r,self.g)["review"]["state"],"done")

    def receive(self,step):
        self.g["pending"][0]["step"]=step
        self.plan["bases"]={step:self.plan["bases"]["B"]}
        return self.reruns()

    def test_reject_unknown_receiving_step(self):
        with self.assertRaisesRegex(ValueError,"pending.0.step ghost"):
            self.receive("ghost")

    def test_reject_receiving_step_of_other_output(self):
        with self.assertRaisesRegex(ValueError,"pending.0.step C.*A.unit"):
            self.receive("C")

    def test_reject_unknown_registered_base(self):
        self.plan["bases"]["ghost"]=self.plan["bases"]["B"]
        with self.assertRaisesRegex(ValueError,"plan.bases.ghost"):
            self.reruns()

    def test_same_receiving_step(self):
        self.assertEqual(self.receive("B")["resolved"]["used"],["unit"])

    def add_source(self,key,source):
        self.g["contents"][key]["sources"].append(self.g["nodes"][source])

    def test_reject_self_source(self):
        self.add_source("run","run")
        with self.assertRaisesRegex(ValueError,"contents.run.sources.1.*self"):
            impact.trace(self.g)

    def test_reject_citation_source_of_run(self):
        self.add_source("run","aside")
        with self.assertRaisesRegex(ValueError,"contents.run.sources.1.*aside.*measurement"):
            impact.trace(self.g)

    def test_change_unmapped_source(self):
        self.g["contents"]["appendix"]["sources"].append(self.g["nodes"]["figure"])
        self.assertIn("appendix",impact.trace(self.g)["withdraw"])

    def ghost(self,key):
        self.change_node(key,study=dict(id="ghost",synthetic=True))
        self.refresh_graph()
        with self.assertRaisesRegex(ValueError,"nodes."+key+".study ghost"):
            impact.trace(self.g)

    def test_reject_unregistered_run_study(self):
        self.ghost("south-run")

    def test_reject_unregistered_measurement_study(self):
        self.ghost("south-measure")

    def test_reject_unregistered_coding_study(self):
        self.ghost("south-coding")

    def test_reject_repeated_run(self):
        def repeat(q,t):
            q["common_old"]=q["common_new"]=q["original_old"]
            for cell in t["cells"][1:3]:
                cell.update({k:t["cells"][0][k] for k in ("run","run_sha256")})
        for i in range(2):
            self.table(i,repeat)
        with self.assertRaisesRegex(ValueError,"comparison-0.001.json.request.*three distinct runs"):
            self.tables()

    def lag_checked(self,empty):
        statuses=self.lag(empty)
        root=self.complete("A1")
        check.compare(check.compute(root),read(root/"expected.json"))
        return statuses

    def test_change_complete_lag_checked(self):
        self.assertEqual(self.lag_checked(False),["absent"]*2)

    def test_same_partial_lag_checked(self):
        self.assertEqual(self.lag_checked(True),["not_estimable"]*2)

    def test_reject_changed_rerun_score(self):
        self.archive_change("A1","unit.csv",lambda b:b.replace(b",0.2\n",b",0.200\n"))
        digest=self.plan["receipts"][0]["run_sha256"]
        def update(q,t):
            q["original_old"]["sha256"]=t["cells"][0]["run_sha256"]=digest
        for i in range(2):
            self.table(i,update)
        with self.assertRaisesRegex(ValueError,"plan.receipts same outputs"):
            check.compute(self.complete("A1"))

    def estimate(self,token,delta):
        """Set the A3 estimate and both nonzero differences as literal JSON tokens."""
        self.archive_change("A3","report.json",lambda b:b.replace(b"0.215",token.encode()))
        digest=self.plan["receipts"][2]["run_sha256"]
        for i,item in enumerate(self.g["comparisons"]):
            self.table(i,lambda q,t:None)
            path=self.tmp/item["path"]
            raw=(ROOT/path.name).read_text()
            old=read(ROOT/path.name)["request"]["common_new"]["sha256"]
            raw=raw.replace(old,digest)
            head,mid=raw.split('"cell": "C"')
            mid=mid.replace("0.215",token,1)
            first,second=mid.split('"kind": "spec"')
            second=second.replace("0.0",delta,1).replace('"delta": 0\n','"delta": '+delta+"\n",1)
            path.write_text(head+'"cell": "C"'+first+'"kind": "spec"'+second)
            item["ref"]["sha256"]=item["ref"]["id"]=sha(path.read_bytes())

    def test_change_integer_estimate(self):
        self.estimate("1","0.785")
        self.assertEqual([t["total"]["delta"] for t in self.tables().values()],[check.Decimal("0.785")]*2)
        root=self.complete("A3")
        check.compare(check.compute(root),read(root/"expected.json"))

    def raw_delta(self,old,new):
        item=self.g["comparisons"][0]
        path=self.tmp/item["path"]
        source=path if path.exists() else ROOT/item["path"]
        raw=source.read_text()
        self.assertIn(old,raw)
        path.write_text(raw.replace(old,new,1))
        item["ref"]["sha256"]=item["ref"]["id"]=sha(path.read_bytes())

    def test_reject_tiny_delta(self):
        self.raw_delta('"delta": 0.0','"delta": 1e-401')
        with self.assertRaisesRegex(ValueError,"comparison-0.001.json.output.steps.0.delta decimal range"):
            self.tables()

    def test_reject_extreme_delta(self):
        self.raw_delta('"delta": 0.0','"delta": -1e-999999999999999999999')
        with self.assertRaisesRegex(ValueError,"comparison-0.001.json.output.steps.0.delta decimal range"):
            self.tables()

    def test_reject_rounded_total(self):
        self.estimate("0.216","0.001")
        self.assertEqual(len(self.tables()),2)
        self.raw_delta('"total": {\n      "delta": 0.001','"total": {\n      "delta": 0.00100000000000000001')
        with self.assertRaisesRegex(ValueError,"comparison-0.001.json.total.delta"):
            self.tables()

    def test_same_delta_exponent_limit(self):
        for token in ("0e-400","0E+400"):
            with self.subTest(token=token):
                shutil.copyfile(ROOT/"comparison-0.001.json",self.tmp/"comparison-0.001.json")
                self.raw_delta('"delta": 0.0','"delta": '+token)
                self.assertEqual(len(self.tables()),2)

    def test_reject_estimate_range(self):
        with self.assertRaisesRegex(ValueError,"report.json.estimate decimal range"):
            self.archive_change("A3","report.json",lambda b:b.replace(b"0.215",b"1e-401"))

    def test_reject_long_integer(self):
        with self.assertRaisesRegex(ValueError,"report.json.n decimal range"):
            self.archive_change("A3","report.json",lambda b:b.replace(b'"n": 4',b'"n": '+b"4"*5000))

    def run_change(self,key,edit):
        folder=shutil.copytree(ROOT/"receipts"/key,self.tmp/"receipts"/key)
        info=read(folder/"run.json")
        edit(info)
        raw=canonical(info)
        (folder/"run.json").write_bytes(raw)
        i,row=next((i,r) for i,r in enumerate(self.plan["receipts"]) if r["run"]==key)
        row.update(records.archive(folder,key,sha(raw)))
        role=("original_old","common_old","common_new")[i]
        def update(q,t):
            q[role]["sha256"]=t["cells"][i]["run_sha256"]=row["run_sha256"]
        for j in range(2):
            self.table(j,update)
        return self.complete(key)

    def test_reject_unknown_output_step(self):
        def rename(info):
            for row in info["outputs"]:
                row["step"]="not-a-step"
        with self.assertRaisesRegex(ValueError,"run.json.outputs.0.step not-a-step"):
            self.run_change("A3",rename)

    def test_reject_undeclared_output_step(self):
        with self.assertRaisesRegex(ValueError,"run.json.steps estimate"):
            self.run_change("A3",lambda info:info.update(steps=[dict(name="other")]))

    def test_same_declared_output_step(self):
        root=self.run_change("A3",lambda info:info.update(steps=[dict(name="estimate")]))
        check.compare(check.compute(root),read(root/"expected.json"))

    def test_same_reordered_files(self):
        root=self.run_change("A3",lambda info:info["files"].reverse())
        check.compare(check.compute(root),read(root/"expected.json"))

    def test_reject_duplicate_preview_input(self):
        preview=deepcopy(self.g["preview"])
        preview["inputs"].append(preview["inputs"][0])
        self.assertEqual(impact.verify_receipt(preview,self.plan["receipts"][0]),"preview_mismatch")

    def synchronized(self,**changes):
        for row in (self.e["mentions"][3],self.e["registration"][3]):
            row["document"].update(changes)
            row["sentence"].update(changes)

    def test_reject_synchronized_version(self):
        self.synchronized(version=99)
        with self.assertRaisesRegex(ValueError,"mentions.3.document common manuscript"):
            self.mentions()

    def test_reject_synchronized_study(self):
        self.synchronized(study=dict(id="south",synthetic=True))
        with self.assertRaisesRegex(ValueError,"mentions.3.document common manuscript"):
            self.mentions()

    def placed(self):
        premises.placements(self.e,self.g)

    def test_reject_synchronized_cells(self):
        self.bind_all("B")
        for row in self.e["registration"][1:]:
            row["result"]["locator"]["comparison"]["key"]="B"
        self.mentions()
        with self.assertRaisesRegex(ValueError,"mentions.1.result fixed placement"):
            self.placed()

    def test_reject_synchronized_table(self):
        other=self.g["comparisons"][1]["ref"]
        for loc in [self.e["result"]]+[r["result"] for r in self.e["mentions"]+self.e["registration"] if r["result"]]:
            loc["ref"]=other
        self.mentions()
        with self.assertRaisesRegex(ValueError,"mentions.1.result fixed placement"):
            self.placed()

    def test_reject_synchronized_manuscript(self):
        for row in self.e["mentions"]+self.e["registration"]:
            row["document"]["version"]=row["sentence"]["version"]=99
        self.mentions()
        with self.assertRaisesRegex(ValueError,"mentions.0.document fixed manuscript"):
            self.placed()

    def test_same_placements(self):
        self.placed()
        self.assertEqual(self.mentions()["V285"]["bound"],6)

    def second_version(self):
        version=self.p["revisions"][1]
        version["from_seq"]=1
        for decision in self.p["decisions"][1:]:
            decision.update(item_version=2,candidate_sha256=version["candidate_sha256"])
        self.p["decisions"][1]["spans"][0]["text"]="待補充"
        return check.manuscript(self.p,self.docs)

    def test_same_replayed_first_decision(self):
        before=self.second_version()
        self.p["decisions"].insert(1,self.p["decisions"][0])
        self.assertEqual(check.manuscript(self.p,self.docs),before)

    def test_same_replayed_second_decision(self):
        before=self.second_version()
        self.p["decisions"].insert(2,self.p["decisions"][1])
        self.assertEqual(check.manuscript(self.p,self.docs),before)

    def test_reject_conflicting_decision_replay(self):
        self.second_version()
        self.p["decisions"].insert(1,dict(self.p["decisions"][0],item="B"))
        self.paper_error("decisions.1 seq conflicting replay")

    def test_reject_wrong_version_after_replay(self):
        self.second_version()
        rows=self.p["decisions"]
        rows[1].update(item_version=1,candidate_sha256=self.p["revisions"][0]["candidate_sha256"])
        rows.insert(1,rows[0])
        self.paper_error("decisions.1 candidate version at sequence")

    def test_reject_unread_comparison_audience(self):
        import schema
        from unittest.mock import patch
        files=contrasts.snapshot(ROOT)
        names=[entry["path"] for entry in self.g["comparisons"]]
        base=check.compute(ROOT)
        with patch.dict(schema.comparison["request"],audience={"draft","public"}):
            for name in names:
                obj=read(ROOT/name)
                obj["request"]["audience"]="draft"
                files.update(contrasts.rebound(files,name,canonical(obj)))
            replay=test_census.Replay(ROOT,files,base)
            result=test_census.sweep(replay,files,names)
        fields={name+".request.audience" for name in names}
        self.assertEqual((result.errors,fields-result.neutral),([],set()))
        self.assertFalse(fields & result.reasons.keys())
        with self.assertRaisesRegex(AssertionError,".*".join(sorted(fields))):
            test_census.verify_inert(result.neutral,{k:v for k,v in test_census.INERT.items() if k.startswith("comparison-")})


if __name__=="__main__":
    unittest.main()
