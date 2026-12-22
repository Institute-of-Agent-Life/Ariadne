"""Independent P13 input contrasts. No expected.json or premise calls."""
import copy
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT=Path(__file__).resolve().parent
sys.dont_write_bytecode=True
sys.path.insert(0,str(ROOT))
import check
import impact
import revision
import claims
import contrasts
from records import canonical,sha


class Design(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.inputs={k:check.read(ROOT/(k+".json")) for k in
                    ("graph","paper","evidence","review","changes","numbers")}
        cls.inputs["graph"]=check.loaded(ROOT,cls.inputs["graph"])
        cls.docs=revision.read_docs(ROOT)

    def setUp(self):
        self.g,self.p,self.e,self.r,self.c,self.n=copy.deepcopy(list(self.inputs.values()))

    def test_missing_support(self):
        self.g["uses"]["ruleset"]["hypothesis"]=dict(self.g["uses"]["run"].pop("hypothesis"),
                                                        ref=self.g["nodes"]["ruleset"])
        with self.assertRaisesRegex(ValueError,"graph.json.*support"):
            impact.trace(self.g)

    def test_missing_coding(self):
        self.g["uses"]["ruleset"]["measure"]=dict(self.g["uses"]["coding"].pop("measure"),
                                                     ref=self.g["nodes"]["ruleset"])
        self.g["uses"]["coding"]["talk"]=dict(ref=self.g["nodes"]["coding"],map=None,
             consumer=self.g["nodes"]["talk"],record=self.g["nodes"]["talk"])
        with self.assertRaisesRegex(ValueError,"graph.json.*coding"):
            impact.trace(self.g)

    def test_null_output(self):
        with self.assertRaisesRegex(ValueError,"graph.json.*output"):
            impact.resolve(dict(A=None,B=None),None)

    def test_missing_anchor(self):
        with self.assertRaisesRegex(ValueError,"sentence"):
            revision.bookmark("missing",["dual","single","dual"],{"another":"accepted"})

    def test_same_estimand(self):
        self.assertEqual(claims.review(self.r)["review"]["options"],2)
        self.r["reviewers"][1]["estimand"]=self.r["reviewers"][0]["estimand"]
        self.assertEqual(claims.review(self.r)["review"]["options"],1)

    def test_same_wording(self):
        self.r["reviewers"][1]["option"]=self.r["reviewers"][0]["option"]
        self.assertEqual(claims.review(self.r)["review"]["options"],2)

    def test_comment_eval(self):
        self.assertEqual(impact.classify("py","x=1 # eval(s)","x=1 # eval(s) # note"),"cosmetic")

    def test_literal_keep(self):
        self.assertEqual(impact.classify("py","s='keep';x=y>0","s='keep';x=y>1"),"value")

    def test_cell_list(self):
        self.assertEqual(claims.compare_cell({"cells":[dict(cell="Z",status="ok",n=6)]},
                         dict(table="cells",key="Z",field="n")),6)

    def test_incoming_main(self):
        self.p["incoming"][0]["line"]="main"
        with self.assertRaisesRegex(ValueError,"paper.json.*incoming.*line"):
            check.manuscript(self.p,self.docs)

    def test_same_bytes(self):
        self.assertEqual(impact.resolve({"one":"abc","two":"abc"},"abc"),"possible")
        self.assertEqual(impact.resolve({"one":"abc","two":"def"},"abc"),"certain")

    def test_eighth_mention(self):
        self.e["mentions"].append(copy.deepcopy(self.e["mentions"][-1]))
        with self.assertRaisesRegex(ValueError,"evidence.json.*mentions"):
            self.evidence()

    def test_secondary_swap(self):
        cases=self.e["cases"]
        cases["only_secondary"],cases["unchecked"]=cases["unchecked"],cases["only_secondary"]
        got=self.evidence()["states"]
        self.assertEqual(got["only_secondary"],["pending",True,["unreviewed"]])
        self.assertEqual(got["unchecked"],["pending",True,["secondary"]])

    def evidence(self):
        return claims.claims(self.e,self.p,self.docs[0])

    def test_null_target(self):
        for x in self.r["planned_checks"]:
            x["expects"]=None
        with self.assertRaisesRegex(ValueError,"review.json.*expects"):
            claims.review(self.r)

    def test_dangling_target(self):
        self.r["planned_checks"][0]["expects"]["id"]="not-registered"
        with self.assertRaisesRegex(ValueError,"review.json.*expects"):
            claims.review(self.r)

    def test_full_still_restricted(self):
        self.r["rights"]["levels"]["south"]="full"
        out=claims.review(self.r)["export"]
        self.assertFalse(out["copy"])
        self.assertEqual(out["visible"],[True,False,False])
        self.assertNotIn("0.21",str(out["restricted"]))

    def test_unmerged(self):
        run=self.g["plan"]["receipts"][1]
        self.r["trusted"]=[dict(self.g["nodes"]["run"],id=run["run"],sha256=run["run_sha256"])]
        got=claims.review(self.r,self.g)["review"]
        self.assertEqual((got["state"],got["choose"]),("done","shared_checks_pending"))

    def test_early_check_required(self):
        self.remove_event("check_revoke","precheck","precheck")

    def test_lock_required(self):
        self.remove_event("lock","lock","lock")

    def remove_event(self,key,op,reason):
        case=self.g["races"][key]
        events=case["events"]
        events.pop(next(i for i,x in enumerate(events) if x["op"]==op))
        for i,x in enumerate(events,1):
            x["seq"]=i
        with self.assertRaisesRegex(ValueError,"graph.json.*"+reason):
            impact.race(case)

    def fold(self):
        return impact.fold(self.g["plan"])

    def test_no_selection(self):
        self.g["plan"]["events"].pop()
        self.assertEqual(set(self.fold()["generations"].values()),{1})

    def test_render_identity(self):
        self.assertEqual(revision.render("abc",[(1,2,"X")],[],[0],False),["aXc"])

    def test_round_trip(self):
        self.g["plan"]["events"].append(dict(op="reselect",seq=4,run="A1"))
        self.assertEqual(self.fold()["generations"],dict(A=1,B=3,C=3,D=3))

    def test_reselect(self):
        self.assertEqual(self.fold()["superseded"],["B:1","C:1","D:1"])
        r=self.fold()
        self.assertEqual(r["generations"],dict(A=1,B=2,C=2,D=2))
        self.g["plan"]["events"].pop()
        self.assertEqual(self.fold()["superseded"],[])

    def test_missing_run(self):
        self.g["plan"]["events"][-1]["run"]="ghost"
        with self.assertRaisesRegex(ValueError,"graph.json.*unknown run"):
            self.fold()

    def test_untrusted(self):
        self.g["plan"]["trusted"].remove("A2")
        with self.assertRaisesRegex(ValueError,"graph.json.*untrusted"):
            self.fold()

    def cli_error(self,name,change,field):
        with tempfile.TemporaryDirectory() as t:
            root=shutil.copytree(ROOT,Path(t)/"case",ignore=shutil.ignore_patterns("._*"))
            path=root/(name+".json")
            obj=check.read(path)
            change(obj)
            path.write_text(json.dumps(obj))
            p=subprocess.run([sys.executable,"-I",root/"check.py"],capture_output=True,text=True)
            self.assertEqual(p.returncode,1,p.stdout)
            self.assertNotIn("Traceback",p.stderr)
            self.assertIn(name+".json."+field,p.stderr)
            print(p.returncode,p.stderr.strip())

    def test_text_type(self):
        self.cli_error("paper",lambda p:p["decisions"][4]["spans"][0].update(text=True),
                       "decisions.4.spans.0.text")

    def test_target_type(self):
        self.cli_error("review",lambda r:r["planned_checks"][0].update(expects=[]),
                       "planned_checks.0.expects")

    def test_missing_field(self):
        self.cli_error("paper",lambda p:p["incoming"][0].pop("ancestor"),"incoming.0.ancestor")

    def test_exact_ratio(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=shutil.copytree(ROOT,Path(tmp)/"case")
            p=root/"new.csv"
            a=check.digest(p)
            p.write_bytes(p.read_bytes().replace(b"0.21,",b"0.210000000000000000000000000000001,"))
            s=root/"new/measurement.json"
            s.write_bytes(s.read_bytes().replace(a.encode(),check.digest(p).encode()))
            with self.assertRaisesRegex(ValueError,"new.csv.*score"):
                check.panel(root,"new")

    def test_compact(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=shutil.copytree(ROOT,Path(tmp)/"case")
            p=root/"new/measurement.json"
            contrasts.write(root,contrasts.snapshot(root),"new/measurement.json",
                            json.dumps(check.read(p),separators=(",",":")).encode())
            check.check(root)


    def test_moderator(self):
        self.g["changed"]=["relation"]
        x=impact.trace(self.g)
        self.assertEqual(x["sentences"],["background","method","summary"])
        self.assertEqual(x["unaffected"],["conclusion","condition"])

    def test_unknown_map(self):
        self.g["uses"]["hypothesis"]["theory"]["map"]={"relation":"all"}
        self.assertIn("theory",impact.trace(self.g)["unaffected"])

    def test_two_studies(self):
        self.g["uses"]["south-run"].pop("talk")
        self.g["contents"]["talk"]["sources"]=[]
        got=impact.trace(self.g)
        self.assertNotIn("talk",got["places"])
        self.assertIn("talk",got["gap"])

    def test_withdrawal(self):
        self.g["effects"].pop()
        self.assertEqual(impact.trace(self.g)["withdraw"],[])

    def test_figure_path(self):
        self.g["uses"]["run"].pop("figure")
        self.g["contents"]["figure"]["sources"]=[]
        got=impact.trace(self.g)
        self.assertFalse(set(got["places"]) & {"discussion","figure","abstract"})
        self.assertEqual(got["withdraw_paths"]["table"],[["ruleset","coding","measure","run","table"]])

    def t08(self):
        return impact.reading(self.g,impact.trace(self.g))

    def test_fork_rights(self):
        self.g["grants"][1]["allow"]=True
        self.assertEqual(self.t08()["forks"],["north","south"])

    def test_accept_result(self):
        self.assertEqual(self.t08()["states"]["result"],"accepted")
        self.g["reading"][0]["action"]="discuss"
        for e in self.g["reading"][2:]:
            if e["sentence"]=="result":
                e["state"]="conflict"
        got=self.t08()
        self.assertEqual(got["states"]["result"],"conflict")
        self.assertEqual(got["states"]["abstract"],"conflict")
        self.assertEqual(got["unrelated"],{"appendix":"accepted"})

    def test_return_state(self):
        self.g["reading"][-1]["state"]="needs_review"
        with self.assertRaisesRegex(ValueError,"graph.json.*state"):
            self.t08()

    def test_return_anchor(self):
        self.g["reading"][-1]["sentence"]="missing"
        with self.assertRaisesRegex(ValueError,"graph.json.*sentence"):
            self.t08()

    def test_edge_ref(self):
        self.g["uses"]["run"]["table"]["ref"]["version"]+=1
        with self.assertRaisesRegex(ValueError,"graph.json.*ref"):
            impact.trace(self.g)

    def test_gap_producer(self):
        self.g["input"]="different bytes"
        self.assertEqual(impact.trace(self.g)["producer"],"gap")

    def test_replace_one_path(self):
        self.g["plan"]["events"][-1].update(op="replace",run="A3")
        self.assertEqual(self.fold()["generations"],dict(A=1,B=2,C=1,D=2))

    def test_replayed_choice(self):
        events=self.g["plan"]["events"]
        events.append(copy.deepcopy(events[-1]))
        self.assertEqual(self.fold()["generations"],dict(A=1,B=2,C=2,D=2))

    def test_contradictory_run(self):
        attempts=self.g["plan"]["receipts"]
        self.assertNotEqual(attempts[2]["outputs"],attempts[0]["outputs"])
        attempts[2]["run"]=attempts[0]["run"]
        with self.assertRaisesRegex(ValueError,"graph.json.*contradictory"):
            self.fold()

    def test_owner(self):
        plan=self.g["plan"]
        plan["events"].pop()
        plan["grants"][1]["bound"]=plan["grants"][0]["bound"]
        plan["grants"][0]["bound"]=None
        plan["owner"]=plan["receipts"][1]["authorization"]
        self.assertEqual(self.fold()["first"],plan["receipts"][1]["run"])

    def test_retry(self):
        plan=self.g["plan"]
        plan["events"]=plan["retry"]
        a=self.fold()
        self.assertEqual(a,self.fold())
        self.assertEqual(a["generations"]["A"],2)
        self.assertEqual(a["states"]["A"],"done")
        plan["events"]=plan["retry"][:1]
        self.assertEqual(self.fold()["states"]["B"],"blocked")

    def test_retry_authorization(self):
        plan=self.g["plan"]
        plan["events"]=plan["retry"]
        plan["events"][1]["authorization"]=plan["owner"]
        with self.assertRaisesRegex(ValueError,"graph.json.*authorization"):
            self.fold()

    def formal(self):
        r=self.g["plan"]["receipts"][0]
        r["outputs"]={k:sha(canonical(v)) for k,v in r["tables"].items()}
        r["run_sha256"]=sha(canonical({k:v for k,v in r.items() if k not in ("run","run_sha256")}))
        return impact.verify_receipt(self.g["preview"],r)

    def test_estimate_only(self):
        self.g["plan"]["receipts"][0]["estimate"]="0.45"
        self.assertEqual(self.formal(),"verified")

    def test_member_added(self):
        old,new=[check.panel(ROOT,n) for n in ("old","new")]
        self.assertEqual(check.reruns(self.g,old,new,ROOT)[1]["entered"],["lake"])
        new.pop("lake")
        with self.assertRaisesRegex(ValueError,"graph.json.*preview"):
            check.reruns(self.g,old,new,ROOT)

    def test_pair(self):
        self.assertEqual(impact.replacement(self.g["files"],self.g["replace"][:1],True),"pair_required")

    def test_support(self):
        self.assertEqual(impact.replacement(self.g["files"],[self.g["forbidden"]],True),"out_of_scope")

    def test_no_declaration(self):
        self.assertEqual(impact.replacement(self.g["files"],self.g["replace"],False),"needs_setup")

    def test_equivalent_sidecar_wrong_output(self):
        self.g["replace"][1]["sha256"]=self.g["replace"][0]["sha256"]
        self.assertEqual(impact.check_pair(self.g["replace"],(ROOT/"old/measurement.json").read_bytes(),
                                          (ROOT/"new/measurement.json").read_bytes()),"out_of_scope")

    def test_missing_recheck(self):
        self.remove_event("normal","recheck","recheck")

    def test_missing_unlock(self):
        self.remove_event("lock","unlock","unlock")

    def test_before_precheck(self):
        self.assertFalse(impact.race(self.g["races"]["before"])["initial"])
        self.assertTrue(impact.race(self.g["races"]["check_revoke"])["initial"])

    def test_revoke_waits(self):
        r=impact.race(self.g["races"]["wait"])
        self.assertTrue(r["waited"] and r["ready"])
        self.assertFalse(impact.race(self.g["races"]["after"])["waited"])

    def test_broken_lock(self):
        case=self.g["races"]["wait"]
        events=case["events"]
        i=next(i for i,e in enumerate(events) if e["op"]=="wait")
        events[i]["op"]="commit"
        with self.assertRaisesRegex(ValueError,"graph.json.*lock"):
            impact.race(case)

    def test_internal_recovery(self):
        x=impact.race(self.g["races"]["resume"])
        self.assertTrue(x["internal"] and x["refused"])
        self.remove_event("resume","recover","recover")

    def test_revoke_recovery(self):
        self.assertTrue(impact.race(self.g["races"]["committed_export"])["recovered_rights"])
        self.remove_event("committed_export","recover","recover")

    def test_double_recovery(self):
        a=impact.race(self.g["races"]["repeat"])
        self.assertTrue(a["internal"] and a["refused"])
        self.assertEqual(a["recoveries"],2)
        self.assertEqual(a["publications"],1)

    def test_token_eval(self):
        self.assertEqual(impact.classify("py","x=eval(s)","x=eval(s) # note"),"undecided")
        self.assertEqual(impact.classify("py","x='eval(s)'","x='eval(s)' # note"),"cosmetic")

    def test_group_filter(self):
        self.assertEqual(check.changes(self.c,ROOT)["figures"]["filter"],"undecided")
        self.assertEqual(check.changes(self.c,ROOT)["dropped"],["a"])
        self.c["edits"]["filter"]["script"]="plot(rows)"
        with self.assertRaisesRegex(ValueError,"changes.json.*filter"):
            check.changes(self.c,ROOT)

    def test_page(self):
        self.c["citation"][1][1]="corrected"
        self.assertEqual(check.changes(self.c,ROOT)["page"],"value")

    def test_score_types(self):
        with self.assertRaisesRegex(ValueError,"graph.json.*n"):
            self.g["plan"]["receipts"][0]["n"]=True
            self.fold()


    def test_formal_membership(self):
        self.g["plan"]["receipts"][0]["tables"]["membership"][0][-1]='0'
        self.assertEqual(self.formal(),"preview_mismatch")

    def test_formal_unit(self):
        self.g["plan"]["receipts"][0]["tables"]["unit"][0][-1]='0.7'
        self.assertEqual(self.formal(),"preview_mismatch")

    def test_formal_sample(self):
        self.g["plan"]["receipts"][0]["tables"]["sample"][0][0]='other'
        self.assertEqual(self.formal(),"preview_mismatch")

    def test_formal_inputs(self):
        self.g["plan"]["receipts"][0]["inputs"][0]["sha256"]=sha((ROOT/"old.csv").read_bytes())
        self.assertEqual(self.formal(),"preview_mismatch")

    def test_formal_term(self):
        self.g["plan"]["receipts"][0]["term"]='slope'
        self.assertEqual(self.formal(),"preview_mismatch")

    def test_formal_n(self):
        self.g["plan"]["receipts"][0]["n"]=3
        self.assertEqual(self.formal(),"preview_mismatch")

    def test_py_note(self):
        self.assertEqual(impact.classify(*self.c["scripts"]["py_note"]),"cosmetic")
        self.assertEqual(impact.classify(*['py', 'y=1', 'y=2 # new']),"value")

    def test_R_note(self):
        self.assertEqual(impact.classify(*self.c["scripts"]["R_note"]),"cosmetic")
        self.assertEqual(impact.classify(*['R', 'a <- 1', 'a <- 2 # note']),"value")

    def test_do_note(self):
        self.assertEqual(impact.classify(*self.c["scripts"]["do_note"]),"cosmetic")
        self.assertEqual(impact.classify(*['do', 'x=1', 'x=2 // note']),"value")

    def test_py_literal(self):
        self.assertEqual(impact.classify(*self.c["scripts"]["py_literal"]),"value")
        self.assertEqual(impact.classify(*['py', 'x="#"', 'x="#" # msg']),"cosmetic")

    def test_R_literal(self):
        self.assertEqual(impact.classify(*self.c["scripts"]["R_literal"]),"value")
        self.assertEqual(impact.classify(*['R', 'x <- "#"', 'x <- "#" # msg']),"cosmetic")

    def test_do_literal(self):
        self.assertEqual(impact.classify(*self.c["scripts"]["do_literal"]),"value")
        self.assertEqual(impact.classify(*['do', 'local s "//"', 'local s "//" // tail']),"cosmetic")

    def test_encoding(self):
        self.assertEqual(impact.classify(*['py', '# coding: utf-8', ' # coding: latin-1']),"undecided")

    def test_sample(self):
        self.assertEqual(impact.classify(*['py', 'keep=x>3', 'keep=x>4']),"sample")

    def test_indent(self):
        self.assertEqual(impact.classify(*['py', 'if b:\n x=2\n z=3', 'if b:\n x=2\nz=3']),"value")

    def test_figure_title(self):
        self.assertEqual(check.changes(self.c,ROOT)["figures"]["title"],"undecided")
        self.c["edits"]["title"]={"font":"C"}
        self.assertEqual(check.changes(self.c,ROOT)["figures"]["title"],"cosmetic")

    def test_figure_font(self):
        self.assertEqual(check.changes(self.c,ROOT)["figures"]["font"],"cosmetic")
        self.c["edits"]["font"]={"units":"percent"}
        self.assertEqual(check.changes(self.c,ROOT)["figures"]["font"],"value")

    def test_figure_unit(self):
        self.assertEqual(check.changes(self.c,ROOT)["figures"]["unit"],"value")
        self.c["edits"]["unit"]={"font":"C"}
        self.assertEqual(check.changes(self.c,ROOT)["figures"]["unit"],"cosmetic")

    def test_figure_coordinates(self):
        self.assertEqual(check.changes(self.c,ROOT)["figures"]["coordinates"],"value")
        self.c["edits"]["coordinates"]={"font":"C"}
        self.assertEqual(check.changes(self.c,ROOT)["figures"]["coordinates"],"cosmetic")

    def paper(self):
        return check.manuscript(self.p,self.docs)

    def test_ancestor(self):
        self.p["incoming"][0]["ancestor"]["version"]+=1
        with self.assertRaisesRegex(ValueError,"paper.json.*ancestor"):
            self.paper()

    def test_two_writers(self):
        got=self.paper()["incoming"]
        self.assertEqual([(x["entry"],x["status"],x["version"],x["conflicts_with"]) for x in got["writes"]],
                         [("north",200,2,None),("south",409,2,"north"),("south",200,3,None)])
        self.p["writes"].pop()
        self.assertEqual(self.paper()["incoming"]["writes"],got["writes"][:2])

    def test_first_sentence(self):
        self.p["incoming"][0]["first"]=self.p["incoming"][1]["first"]
        self.assertFalse(self.paper()["incoming"]["conflict"])

    def test_incoming_number(self):
        self.p["incoming"][0]["estimate"]=self.p["source"]["estimate"]
        got=self.paper()["incoming"]
        self.assertEqual(got["missing"],[])
        self.assertEqual(got["renumbered"],["L"])
        self.assertFalse(got["main_advanced"])

    def test_incoming_table(self):
        self.p["incoming"][1]["table"]+=3
        self.assertEqual(self.paper()["incoming"]["renumbered"],["L","R"])

    def test_moved_only(self):
        self.p["plans"]["move"][1][1]="換寫新句。"
        v=self.paper()["V287"]
        self.assertIn(self.p["source"]["first"],v["order"])
        self.assertIn("手寫",v["protected"])
        self.assertEqual(v["split"],3)

    def test_footnote(self):
        self.assertTrue(self.paper()["V287"]["detached"])
        self.p["incoming_note"].update(sentence_id=2,span=[0,len(self.p["plans"]["move"][1][2])])
        self.assertFalse(self.paper()["V287"]["detached"])

    def test_mark_moved(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=shutil.copytree(ROOT,Path(tmp)/"case")
            path=root/"paper.md"
            path.write_text(path.read_text().replace("[^1]手寫","手寫").replace("意願相關。","意願相關。[^1]"))
            with self.assertRaisesRegex(ValueError,"footnote"):
                revision.read_docs(root)

    def test_cross_chapter(self):
        self.assertTrue(self.paper()["render"]["cross_chapter"])
        self.p["fragments"][0]["chapter"]=self.p["fragments"][1]["chapter"]
        self.assertFalse(self.paper()["render"]["cross_chapter"])

    def test_cut_conflict(self):
        with self.assertRaisesRegex(ValueError,"cut_conflict"):
            revision.render("abcdef",[(2,4,"y")],[3],[1,0],False)

    def test_translation_anchor(self):
        a,b,anchors=self.p["plans"]["translation"]
        self.assertEqual(revision.align(a,b,anchors)[0]["how"],"edited")
        self.assertEqual(revision.align(a,b),[])

    def test_negation(self):
        self.assertEqual(self.paper()["align"]["move"][0]["decision"],"needs_reconfirm")
        self.p["plans"]["move"][1][1]=self.p["plans"]["move"][0][0]
        m=self.paper()["align"]["move"][0]
        self.assertEqual((m["new"],m["decision"],m["meaning_changed"]),(1,"inherited",False))

    def test_split_ratio(self):
        old,new,anchors=self.p["plans"]["split"]
        new[0],new[2]=new[2],new[0]
        m=revision.align(old,new,anchors)
        self.assertEqual([(r["source"],r["new"]) for r in m if r["how"]=="split"],[([0,68],0),([68,80],2)])

    def test_merge(self):
        old,new,_=self.p["plans"]["merge"]
        self.assertEqual([x["how"] for x in revision.align(old[::-1],new)],["merged","merged"])

    def test_shift(self):
        self.p["plans"]["move"][1]=self.p["plans"]["move"][0][:3]
        for i,row in enumerate(self.p["destinations"]):
            row[1]=i
        self.p["incoming_note"]["span"]=[0,len(self.p["plans"]["move"][1][0])]
        self.assertFalse(self.paper()["V287"]["shifted"])

    def test_counter_restored(self):
        self.assertEqual(self.paper()["V287"]["frozen"],[0,3])
        self.p["plans"]["move"][1].append(self.p["plans"]["move"][0][-1])
        self.p["destinations"].append(["discussion",3])
        self.assertEqual(self.paper()["V287"]["frozen"],[])

    def test_margin(self):
        self.p["margin"]=1
        self.assertEqual(self.paper()["Q7781"]["mapped"],2)

    def test_new_caption(self):
        self.assertTrue(self.paper()["Q7779"]["reminded"][2])
        self.p["new_caption"]=self.p["caption"]
        self.assertFalse(self.paper()["Q7779"]["reminded"][2])

    def test_actor(self):
        self.p["actor"]="helper"
        with self.assertRaisesRegex(ValueError,"paper.json.*actor"):
            self.paper()

    def test_after_half(self):
        self.p["decisions"][1]["spans"][0].update(action="reject",text="")
        got=self.paper()["decisions"][2]
        self.assertFalse(got["recheck"])
        self.assertEqual(got["text"],self.p["text"])

    def test_half_kept(self):
        self.p["decisions"]=self.p["decisions"][:3]
        self.p["revisions"][1]["from_seq"]=3
        got=self.paper()["decisions"][-1]
        self.assertTrue(got["recheck"])
        self.assertEqual(got["text"],"結果段已核對")
        self.assertNotIn(self.p["keys"][0],got["open"])

    def test_settled_once(self):
        self.p["decisions"][0]["spans"][0]["settles"]=[]
        self.assertEqual(self.paper()["decisions"][0]["open"],sorted(self.p["keys"]))

    def test_withdraw_twice(self):
        self.p["decisions"][0]["spans"][0]["settles"]=[self.p["keys"][2]]
        self.assertEqual(self.paper()["decisions"][0]["open"],self.p["keys"][:2])

    def test_replace_decision(self):
        self.p["decisions"][-1]["spans"][0]["text"]="另改"
        self.assertEqual(self.paper()["decisions"][-1]["text"],"另改仍待核對")

    def test_candidate_b(self):
        self.p["candidates"][1]["pieces"][0]["text"]="另寫"
        self.p["revisions"][1]["candidate_sha256"]=sha("另寫待補充".encode())
        got=self.paper()["render"]
        self.assertTrue(got["candidate_changed"])
        self.assertEqual(got["retained"],"修訂段仍待核對")

    def test_overlap(self):
        self.p["edits"][1]=[3,5,"修訂"]
        self.assertEqual(self.paper()["render"]["same_text"],"rendered")

    def test_distinct_overlap(self):
        self.assertTrue(revision.conflicts([(0,4,"a"),(1,3,"b")]))
        self.assertFalse(revision.conflicts([(0,4,"a"),(4,5,"b")]))

    def test_abandoned(self):
        self.p["branches"][1]="open"
        self.assertEqual(self.paper()["render"]["abandoned"],"text_conflict")

    def test_stale_base(self):
        self.p["latest"]=self.p["base"]["version"]
        self.assertEqual(self.paper()["render"]["stale_base"],200)

    def test_supply(self):
        self.p["card"]["supply"].append("code")
        card=self.paper()["card"]
        self.assertEqual(card["parts"]["code"],"provided")
        self.assertEqual(card["coefficient"],"unverified")

    def test_measurement_change(self):
        self.assertEqual(self.evidence()["V288"]["words"],[11,16])
        self.e["four"][1]["evidence"][0]["outcome_type"]="behaviour"
        got=self.evidence()["V288"]
        self.assertEqual(got["states"],["supported","supported","missing","missing"])
        self.assertEqual(got["words"],[])
        self.assertEqual(got["three"][1],"out_of_scope")

    def test_independent(self):
        self.e["invalid"]=["a"]
        got=self.evidence()
        self.assertEqual(got["remaining"]["a"][3],dict(before="supported",after="supported",remaining=["b"]))
        self.assertEqual([x["assertion"] for x in got["narrow"]["a"]],[0])

    def test_narrow(self):
        self.e["invalid"]=["b"]
        got=self.evidence()["narrow"]["b"]
        self.assertEqual([(x["span"],x["reason"]) for x in got],[([5,9],"missing"),([10,13],"young")])

    def test_missing_mention(self):
        self.e["mentions"].pop()
        with self.assertRaisesRegex(ValueError,"evidence.json.*mentions"):
            self.evidence()

    def test_result_version(self):
        self.e["mentions"][1]["result"]["ref"]["version"]+=1
        with self.assertRaisesRegex(ValueError,"evidence.json.*mentions.1"):
            self.evidence()

    def test_direction_bound(self):
        self.e["registration"][0]["result"]=self.e["mentions"][0]["result"]=self.e["mentions"][1]["result"]
        got=self.evidence()["V285"]
        self.assertEqual(got["bound"],7)
        self.assertFalse(got["suspended"])

    def test_direction_word(self):
        self.assertEqual(self.evidence()["V285"]["unresolved"],[0])
        self.e["direction"]="降低"
        self.assertEqual(self.evidence()["V285"]["unresolved"],[])

    def test_causal(self):
        self.assertEqual(self.evidence()["V285"]["causal"],[1])
        self.e["strengths"][1]="伴隨"
        self.assertEqual(self.evidence()["V285"]["causal"],[])

    def test_verb(self):
        self.e["candidate"]="回覆與意願相關"
        got=self.evidence()["Q7881"]
        self.assertEqual(got,dict(flag=[],protected=True))

    def test_level(self):
        self.e["four"][0]["evidence"][0]["level"]="team"
        self.assertEqual(self.evidence()["V288"]["states"][0],"out_of_scope")

    def test_population(self):
        self.e["four"][0]["evidence"][0]["scope"]="young"
        self.assertEqual(self.evidence()["V288"]["states"][0],"out_of_scope")

    def test_direction_only(self):
        self.e["four"][0]["evidence"].clear()
        self.assertEqual(self.evidence()["V288"]["states"],["missing","out_of_scope","missing","missing"])

    def test_only_mechanism(self):
        self.e["four"][2]["evidence"]=self.e["four"][0]["evidence"]
        self.assertEqual(self.evidence()["V288"]["states"],["supported","out_of_scope","supported","missing"])

    def test_three(self):
        self.e["three"][2]["evidence"].clear()
        self.assertEqual(self.evidence()["V288"]["three"],["supported","out_of_scope","missing"])

    def test_merge_confirmed(self):
        run=self.g["plan"]["receipts"][1]
        self.r["trusted"]=[dict(self.g["nodes"]["run"],id=run["run"],sha256=run["run_sha256"])]
        self.r["events"].insert(0,dict(seq=1,op="merge",by="researcher",checks=["left","right"]))
        self.r["events"][-1]["seq"]=2
        self.assertEqual(claims.review(self.r,self.g)["review"]["choose"],"ready")

    def test_same_check(self):
        self.r["reviewers"][1]["check"]="left"
        status=claims.review(self.r)["review"]
        self.assertEqual((status["shared"],status["merge_pending"],status["choose"]),
                         (True,False,"shared_checks_pending"))

    def test_free(self):
        self.r["rights"]["states"]=["full"]*3
        self.r["rights"]["levels"]["south"]="full"
        out=claims.review(self.r)["export"]
        self.assertIn("unconfirmed",out["reasons"])
        self.assertFalse(out["copy"])

    def test_declared(self):
        self.r["declared"]="not_run"
        result=claims.review(self.r)["review"]
        self.assertFalse(result["false_claim"])
        self.assertEqual(result["reply"],"尚未執行")

    def test_redact(self):
        self.r["redact"].remove("path")
        self.assertIn("redact:path",claims.review(self.r)["export"]["reasons"])

    def test_none(self):
        self.r["rights"]["states"]=["full"]*3
        out=claims.review(self.r)["export"]
        self.assertIn("none:south",out["reasons"])
        self.assertFalse(out["copy"])

    def test_confirmation_changed(self):
        self.r["free"][2]+=" 0.25"
        self.assertFalse(claims.review(self.r)["review"]["free"][2])

    def test_confirmed_copy(self):
        self.r["rights"]["states"]=["full"]*3
        self.r["rights"]["levels"]["south"]="full"
        self.r["free"]=self.r["free"][2:]
        self.r["declared"]="not_run"
        self.assertTrue(claims.review(self.r)["export"]["copy"])

    def test_restored(self):
        self.r["available"]="2026-01-05T00:00:00Z"
        self.assertEqual(claims.review(self.r)["history"][3]["role"],"confirmatory")

    def test_combination(self):
        self.r["versions"][2]=self.r["versions"][1]
        self.assertFalse(claims.review(self.r)["history"][2]["post_hoc"])



    def test_caption_versions(self):
        self.e["captions"][1][1]="old"
        self.assertTrue(self.evidence()["Q7573"]["single_sufficient"])

    def test_se_only(self):
        self.assertTrue(self.evidence()["V285"]["se_only"])
        self.e["history"][1][0]="0.22"
        self.assertFalse(self.evidence()["V285"]["se_only"])

    def test_scope(self):
        self.assertTrue(self.evidence()["V285"]["scope"])
        self.e["discussion"]="本組適用"
        self.assertFalse(self.evidence()["V285"]["scope"])

    def test_chain(self):
        self.e["chain"]["intro"].append("sample")
        self.assertEqual(self.evidence()["Q7579"][0],["intro","sample"])

    def test_alias(self):
        self.assertTrue(self.evidence()["V285"]["alias_conflict"])
        self.e["aliases"]["reply"]="speed"
        self.assertFalse(self.evidence()["V285"]["alias_conflict"])

    def test_screenshot(self):
        self.e["screenshots"][0]=True
        got=self.evidence()
        self.assertEqual(got["V285"]["unsearched"],[])
        self.assertNotIn("export",got["literature"]["revisit"])

    def test_independent_sources(self):
        self.e["works"].pop()
        self.assertEqual(self.evidence()["literature"]["independent"],2)

    def test_outcome_revised(self):
        self.e["revision"][0][1]="intention"
        self.assertEqual(self.evidence()["Q7874"],[False,False])

    def test_preprint(self):
        self.e["works"].pop(0)
        self.assertEqual(self.evidence()["literature"]["preprint_uses"],0)

    def test_subgroup(self):
        self.e["sources"]["c"]["scope"]="west"
        self.e["subgroup"]="west"
        self.assertEqual(self.evidence()["literature"]["subgroup"],"west")

    def test_secondary(self):
        self.e["cases"]["only_secondary"]=["a"]
        got=self.evidence()
        self.assertEqual(got["states"]["only_secondary"][0],"supported")
        self.assertNotIn("primary",got["literature"]["revisit"])

    def test_mixed(self):
        self.e["mixed"]["estimate"]=self.e["mixed"]["n"]
        self.assertFalse(self.evidence()["literature"]["frozen"])

    def test_supplement(self):
        self.e["cases"]["supplement"].remove("d")
        self.assertEqual(self.evidence()["states"]["supplement"],["supported",False,[]])

    def test_secondary_partial(self):
        self.e["cases"]["secondary_partial"].remove("c")
        self.assertEqual(self.evidence()["states"]["secondary_partial"],["pending",True,["secondary"]])

    def test_irrelevant(self):
        self.e["sources"]["e"]["relation"]="supports"
        self.assertEqual(self.evidence()["states"]["irrelevant"],["pending",True,["unreviewed"]])

    def test_sentence_text(self):
        self.e["sentence"]="改"+self.e["sentence"]
        with self.assertRaisesRegex(ValueError,"evidence.json.assertions.0"):
            self.evidence()

    def numeric(self):
        rows=self.n["forms"]+self.n["rounding"]
        doc=sha(canonical([r["text"] for r in rows]))
        for row in rows:
            row["document"]["sha256"]=doc
            row["span"]=[0,len(row["text"])]
            row["sentence"]["sha256"]=sha(row["text"].encode())
        table=check.read(ROOT/self.g["comparisons"][0]["path"])["output"]
        return claims.numbers(self.n,check.panel(ROOT,"new"),table)

    def test_percent(self):
        self.n["forms"][0]["text"]="增加 1%"
        self.assertEqual(self.numeric()["valid"],[False,True,False,False])

    def test_relative(self):
        self.n["forms"][1]["text"]="相對增加 1%"
        self.assertEqual(self.numeric()["valid"],[True,False,False,False])

    def test_rounding(self):
        self.n["rounding"][1]["text"]="0.22"
        self.assertEqual(self.numeric()["rounding"],[0,2])

    def test_not_estimable(self):
        t=check.read(ROOT/self.g["comparisons"][0]["path"])["output"]
        t["cells"][-1]["estimate"]=1.2
        self.assertEqual(claims.compare_cell(t,self.n["cell"]["locator"]["comparison"]),"no_value")

    def test_numeric_cell(self):
        self.n["cell"]["locator"]["comparison"]["key"]="B"
        self.assertEqual(self.numeric()["cell"],check.Decimal("0.215"))

    def test_comparison_pair(self):
        a,b=self.g["comparisons"]
        self.assertNotEqual(a["ref"]["id"],b["ref"]["id"])
        self.assertEqual(list(check.comparisons(ROOT,self.g)),[a["ref"]["id"],b["ref"]["id"]])
        self.g["comparisons"][1]=a
        with self.assertRaisesRegex(ValueError,"comparison identity"):
            check.comparisons(ROOT,self.g)

    def alter_table(self,edit,reason):
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp)
            for x in self.g["comparisons"]:
                shutil.copyfile(ROOT/x["path"],root/x["path"])
            item=self.g["comparisons"][0]
            path=root/item["path"]
            obj=check.read(path)
            edit(obj)
            path.write_bytes(canonical(obj))
            item["ref"].update(id=check.digest(path),sha256=check.digest(path))
            with self.assertRaisesRegex(ValueError,reason):
                check.comparisons(root,self.g)

    def test_comparison_cell(self):
        self.alter_table(lambda o:o["output"]["cells"][0].update(n=5),"comparison.*cells.0.n")

    def test_comparison_run(self):
        self.alter_table(lambda o:o["request"]["common_new"].update(id="ghost"),"comparison.*common_new run")

    def test_receipt_outputs(self):
        with tempfile.TemporaryDirectory() as tmp:
            folder=shutil.copytree(ROOT/"receipts/A2",Path(tmp)/"run")
            data=check.read(folder/"run.json")
            data["outputs"][1]["sha256"]=data["outputs"][0]["sha256"]
            (folder/"run.json").write_bytes(canonical(data))
            with self.assertRaisesRegex(ValueError,"run.json.*outputs"):
                check.records.archive(folder,"A2",sha(canonical(data)))

    def test_coding_run(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp)
            shutil.copytree(ROOT/"new",root/"new")
            shutil.copyfile(ROOT/"new.csv",root/"new.csv")
            path=root/"new/coding.json"
            data=check.read(path)
            data["layers"][0]["sources"][0]["run"]=check.read(ROOT/"old/receipt.json")["run"]
            contrasts.write(root,contrasts.snapshot(root),"new/coding.json",canonical(data))
            with self.assertRaisesRegex(ValueError,"coding.json.*run"):
                check.panel(root,"new")

    def test_ready_required(self):
        self.remove_event("normal","ready","READY")

    def test_rename_required(self):
        self.remove_event("after","rename","READY|rename")

    def test_snapshot_under_lock(self):
        self.assertFalse(impact.race(self.g["races"]["lock"])["visible"])
        self.assertTrue(impact.race(self.g["races"]["normal"])["visible"])
        self.remove_event("lock","snapshot","snapshot")

    def test_no_support(self):
        self.g["uses"]["run"].pop("hypothesis")
        self.g["contents"]["hypothesis"]["sources"]=[]
        got=impact.trace(self.g)
        self.assertEqual((got["gap"],got["shared_basis"],got["review"]),(["theory","support run"],[],[]))

    def test_revoke_after_rename(self):
        a,b=[impact.race(self.g["races"][k]) for k in ("check_revoke","after")]
        self.assertEqual([(x["initial"],x["refused"],x["ready"]) for x in (a,b)],
                         [(True,True,False),(True,False,True)])

    def test_sealed(self):
        self.r["rights"]["states"]=["sealed","full","full"]
        self.r["rights"]["levels"]["south"]="full"
        self.assertIn("sealed",claims.review(self.r)["export"]["reasons"])

    def test_untested_reply(self):
        self.r["free"].pop()
        got=claims.review(self.r)
        self.assertTrue(got["review"]["false_claim"])
        self.assertEqual(got["review"]["reply"],"尚未執行")
        self.assertFalse(got["export"]["copy"])

    def test_free_number(self):
        self.r["free"]=["估計為 0.21"]
        got=claims.review(self.r)
        self.assertEqual(got["review"]["free"],[False])
        self.assertIn("unconfirmed",got["export"]["reasons"])

    def test_posthoc(self):
        self.r["available"]=self.r["dates"][0]
        self.assertEqual(claims.review(self.r)["history"][0]["role"],"exploratory")

    def test_shared_pending(self):
        self.r["events"]=[dict(seq=1,op="merge",by="researcher",checks=["left","right"]),
                          dict(self.r["events"][0],seq=2)]
        got=claims.review(self.r,self.g)["review"]
        self.assertTrue(got["shared"])
        self.assertEqual(got["choose"],"shared_checks_pending")

    def test_researcher_role(self):
        self.p["roles"]["editor"]="assistant"
        with self.assertRaisesRegex(ValueError,"paper.json.actor"):
            self.paper()


    def test_insertions(self):
        self.assertTrue(revision.intersects((1,1),(1,1)))

    def test_relative_value(self):
        self.assertEqual(claims.change("20","21"),[1,5])


    def test_other_receipt(self):
        r=self.g["plan"]["receipts"][0]
        r.update(run="archive-27",job="child-5",authorization="grant-7",proposal="third",n=3)
        for key,rows in r["tables"].items():
            rows.pop()
            r["outputs"][key]=sha(canonical(rows))
        r["run_sha256"]=sha(canonical({k:v for k,v in r.items() if k not in ("run","run_sha256")}))
        plan=dict(root="parent",deps={"parent":{},"consumer":{"parent":["sample"]}},
                  receipts=[r],trusted=[r["run"]],owner=r["authorization"],
                  grants=[dict(job=r["job"],authorization=r["authorization"],proposal=r["proposal"],limit=1,bound=dict(step="parent",rerun="other",gen=1))],
                  events=[dict(seq=1,op="receipt",run=r["run"])])
        self.assertEqual(impact.fold(plan)["first"],"archive-27")
        self.assertEqual(impact.verify_receipt(dict(self.g["preview"],tables=copy.deepcopy(r["tables"])),r),
                         "verified")
        self.assertEqual(impact.generations(plan["deps"],[("parent","all")]),[{"parent":1,"consumer":2}])

    def test_other_identity(self):
        base=self.p["base"]
        prior=base["id"]
        base.update(id="another/text",version=11)
        self.p["latest"]=12
        for item in self.p["incoming"]:
            item["ancestor"]=base
            item["version"]=9
            item["id"]=item["id"].replace(prior,base["id"])
        for e in self.p["decisions"]:
            e["base"]=base
        for e in self.p["writes"]:
            e["base_version"]+=10
        self.assertEqual([[w["status"],w["version"]] for w in self.paper()["incoming"]["writes"]],[[200,12],[409,12],[200,13]])
        self.r["binding"]["gen"]=7
        self.r["rerun"].update(id="new-plan",version=8,sha256=sha(canonical(self.r["binding"])))
        self.r["planned_checks"][1]["expects"]=self.r["rerun"]
        self.assertTrue(claims.review(self.r)["review"]["merge_pending"])

    def test_other_mention_count(self):
        rows=self.e["mentions"][:-2]
        self.e["document"]=self.e["document"][:-2]
        for i,x in enumerate(rows):
            x["document"].update(id="draft/body",version=5,sha256=sha(canonical(self.e["document"])))
            x["sentence"].update(id="draft/body#"+str(i),version=5)
        self.e["mentions"]=rows
        self.e["registration"]=[{k:r[k] for k in ("sentence","document","result")} for r in rows]
        self.assertEqual(self.evidence()["V285"]["bound"],4)

    def test_other_graph(self):
        g=self.g
        before=self.t08()
        for key,ref in g["nodes"].items():
            if ref["version"]>0:
                ref["version"]+=7
        for body in g["contents"].values():
            for ref in body["sources"]:
                if ref["version"]>0:
                    ref["version"]+=7
        for src,group in g["uses"].items():
            for dest,edge in group.items():
                edge.update(ref=g["nodes"][src],consumer=g["nodes"][dest],record=g["nodes"][dest])
        for e in g["effects"]:
            e["ref"]=g["nodes"][g["origin"]]
        self.assertEqual(self.t08(),before)

    def test_bad_table_ref(self):
        self.g["comparisons"][0]["ref"]["sha256"]="f"*64
        with self.assertRaisesRegex(ValueError,"comparison.*identity"):
            check.comparisons(ROOT,self.g)

    def test_conflicting_job(self):
        self.g["plan"]["grants"][0]["job"]="other"
        with self.assertRaisesRegex(ValueError,"graph.json.*job"):
            self.fold()

    def test_retry_status_without_result(self):
        plan=self.g["plan"]
        plan["events"]=plan["retry"][:-1]
        self.assertEqual(self.fold()["needs_authorization"],["A"])

    def test_unchanged_after_candidate(self):
        self.p["candidates"][1]["pieces"]=self.p["candidates"][0]["pieces"]
        self.p["revisions"][1]["candidate_sha256"]=self.p["revisions"][0]["candidate_sha256"]
        got=self.paper()["render"]
        self.assertFalse(got["candidate_changed"])
        self.assertEqual(got["retained"],"修訂段仍待核對")

    def test_bad_reading_sequence(self):
        self.g["reading"][0],self.g["reading"][1]=self.g["reading"][1],self.g["reading"][0]
        with self.assertRaisesRegex(ValueError,"graph.json.*seq order"):
            self.t08()

    def test_paper_closed(self):
        self.p["branches"][1]="rendered"
        self.assertEqual(self.paper()["render"]["abandoned"],"rendered")

    def test_unchecked_and_secondary(self):
        self.e["cases"]["unchecked"].append("f")
        self.assertEqual(self.evidence()["states"]["unchecked"],["pending",True,["secondary","unreviewed"]])

    def test_original_permission(self):
        self.r["rights"]["states"]=["full"]*3
        self.r["rights"]["levels"]["south"]="summary"
        self.assertIn("summary:south",claims.review(self.r)["export"]["reasons"])
        self.r["rights"]["uses"][2]["use"]="derived"
        self.assertNotIn("summary:south",claims.review(self.r)["export"]["reasons"])

    def test_mismatched_reference(self):
        self.r["rights"]["uses"][0]["ref"]["version"]+=1
        with self.assertRaisesRegex(ValueError,"review.json.*uses.ref"):
            claims.review(self.r)

    def test_reveal_required(self):
        self.r["rights"]["levels"]["south"]="full"
        self.r["rights"]["states"]=["full","neutral","full"]
        self.assertIn("neutral",claims.review(self.r)["export"]["reasons"])

    def test_revoke_required(self):
        self.r["rights"]["levels"]["south"]="full"
        self.r["rights"]["states"]=["full","full","revoked"]
        self.assertIn("revoked",claims.review(self.r)["export"]["reasons"])

    def test_r_call(self):
        self.assertEqual(impact.classify("R",'x <- "eval(s)"','x <- "eval(s)" # eval(x)'),"cosmetic")
        self.assertEqual(impact.classify("R","x <- eval(s)","x <- eval(s) # note"),"undecided")

    def test_stata_keep(self):
        self.assertEqual(impact.classify("do","keep if a==1","keep if a==2"),"sample")
        self.assertEqual(impact.classify("do",'local x "keep"','local x "keep" // keep if x'),"cosmetic")


    def test_ancestors_pair(self):
        versions=[x["ancestor"] for x in self.p["incoming"]]
        self.assertEqual(versions,[self.p["base"]]*2)
        self.p["incoming"][1]["ancestor"]["sha256"]="f"*64
        with self.assertRaisesRegex(ValueError,"paper.json.*ancestor"):
            self.paper()

    def test_only_grant(self):
        attempts=[("outside","their",True),("parent","own",False),("late","own",True)]
        self.assertEqual(impact.selection("own",attempts),"late")

    def test_assign_missing(self):
        self.assertEqual(impact.assign(self.g["inputs"],self.g["pending"],{}),"source_missing")

    def test_rebase(self):
        got=revision.rebase(["first","another statement."],["first","another statement!"])
        self.assertEqual([x["decision"] for x in got],["inherited","needs_reconfirm"])

    def test_word_boundaries(self):
        with self.assertRaisesRegex(ValueError,"span number"):
            revision.span("變化−1.50%",[3,7])

    def test_lcs_threshold(self):
        self.assertEqual(revision.sim("Ａbcdefgh","abcdefgi")*5,3)

    def test_rights_expansion(self):
        self.assertEqual(claims.expand({"A":["X","B"],"B":["Y"]},"A"),{"X","Y"})

    def test_suppressed_category(self):
        self.assertEqual(claims.access(["full","neutral"],"效應顯著"),"依據已受限")

    def test_bad_locations(self):
        self.e["mentions"][2]["span"][0]=1
        with self.assertRaisesRegex(ValueError,"mentions.2"):
            self.evidence()

    def test_duplicate_grant(self):
        self.g["plan"]["grants"].append(self.g["plan"]["grants"][0])
        with self.assertRaisesRegex(ValueError,"graph.json.plan.grants"):
            self.fold()


    def test_orphan_authorization(self):
        plan=self.g["plan"]
        plan["owner"]="absent"
        with self.assertRaisesRegex(ValueError,"graph.json.*owner"):
            self.fold()

    def test_retry_without_grant(self):
        plan=self.g["plan"]
        plan["events"]=plan["retry"][:2]
        plan["events"][-1]["authorization"]="unknown"
        with self.assertRaisesRegex(ValueError,"graph.json.*retry authorization"):
            self.fold()

    def test_duplicated_rights_source(self):
        uses=self.r["rights"]["uses"]
        uses[1]["ref"]=uses[0]["ref"]
        with self.assertRaisesRegex(ValueError,"review.json.*rights.*(coverage|duplicate)"):
            claims.review(self.r)

    def test_repeated_ready(self):
        log=self.g["races"]["after"]["events"]
        i=next(i for i,r in enumerate(log) if r["op"]=="ready")
        log.insert(i,dict(log[i]))
        for seq,r in enumerate(log,1):
            r["seq"]=seq
        with self.assertRaisesRegex(ValueError,"graph.json.races.*ready"):
            impact.race(self.g["races"]["after"])

    def test_own_preview_for_replacement(self):
        for r in self.g["plan"]["receipts"]:
            self.assertEqual(impact.verify_receipt(self.g["preview"],r),"verified",r["run"])

    def test_switch_is_not_permission(self):
        self.g["switch"]["run"]="A2"
        out=check.reruns(self.g,check.panel(ROOT,"old"),check.panel(ROOT,"new"),ROOT)
        self.assertEqual(set(out[0]["replacement"]["generations"].values()),{1})


    def test_withdraw_settles(self):
        self.p["decisions"][2]["spans"][0]["settles"]=self.p["keys"][:1]
        with self.assertRaisesRegex(ValueError,"paper.json.*withdraw.*settles"):
            self.paper()

    def test_not_an_event(self):
        self.g["plan"]["events"][0]["seq"]=True
        with self.assertRaisesRegex(ValueError,"graph.json.*seq"):
            self.fold()

    def test_cell_without_status(self):
        with self.assertRaisesRegex(ValueError,"comparison.*status"):
            claims.compare_cell({"cells":[dict(cell="Z",n=1)]},dict(table="cells",key="Z",field="n"))

    def test_duplicate_ancestor_line(self):
        a,b=self.p["incoming"]
        b["id"]=a["id"]
        with self.assertRaisesRegex(ValueError,"paper.json.*incoming.*identity"):
            self.paper()


    def test_mark_in_docx(self):
        from zipfile import ZipFile
        with tempfile.TemporaryDirectory() as tmp:
            path=Path(tmp)/"paper.docx"
            for name in ("paper.md","paper.tex"):
                shutil.copyfile(ROOT/name,path.parent/name)
            with ZipFile(ROOT/path.name) as src, ZipFile(path,"w") as dest:
                for name in src.namelist():
                    data=src.read(name)
                    if name=="word/document.xml":
                        old=b'<w:footnoteReference w:id="1"'
                        self.assertIn(old,data)
                        data=data.replace(old,b'<w:footnoteReference w:id="2"')
                    dest.writestr(name,data)
            with self.assertRaisesRegex(ValueError,"paper.docx.*footnote"):
                revision.read_docs(path.parent)

    def test_changed_identity_binding(self):
        data=copy.deepcopy(self.inputs)
        data["review"]["binding"]["step"]="other"
        with self.assertRaisesRegex(ValueError,"review.json.binding"):
            check.linked(ROOT,data)

    def test_false_preview_value(self):
        with self.assertRaisesRegex(ValueError,"absolute tolerance"):
            check.compare(0.215,0.216,"receipt.estimate")

    def test_decimal_token(self):
        with self.assertRaisesRegex(ValueError,"decimal token"):
            claims.number("1_0")

    def test_utc_only(self):
        with self.assertRaisesRegex(ValueError,"UTC"):
            claims.utc("2026-01-01T12:00:00+08:00")

    def test_non_ascii_case(self):
        self.assertEqual(revision.norm(" ＩÉ "),"iÉ")


    def test_sidecar_bytes(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp)
            for name in ("old","new"):
                (root/name).mkdir()
                shutil.copyfile(ROOT/(name+".csv"),root/(name+".csv"))
                raw=check.read(ROOT/name/"measurement.json")
                (root/name/"measurement.json").write_bytes(canonical(raw))
            pair=check.changeset(root)
            self.assertEqual(pair[1]["old_sha256"],sha((root/"old/measurement.json").read_bytes()))
            self.assertNotEqual(pair[1]["sha256"],self.g["replace"][1]["sha256"])

    def test_render_cut_conflict(self):
        self.p["order"].reverse()
        self.assertEqual(self.paper()["render"]["cross_cut"],"cut_conflict")


    def test_partial_hex_token(self):
        self.assertEqual(impact.classify("py","keep=x>0X","keep=x>1"),"undecided")

    def test_encoding_literal(self):
        self.assertEqual(impact.classify("py",'s="# coding: utf-8"','s="# coding: latin-1"'),"value")

    def test_eval_literal(self):
        self.assertEqual(impact.classify("py",'s="eval(x)"','s="eval(x)" # tail'),"cosmetic")

    def test_keep_comment(self):
        self.assertEqual(impact.classify("py","x=0 # keep","x=1 # keep"),"value")


if __name__=="__main__":
    unittest.main()
