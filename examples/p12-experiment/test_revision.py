"""Direct synthetic P12 controls. No premises, expected.json, generator or CLI fallback."""
from copy import deepcopy
from pathlib import Path
import json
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
import contracts
import design
import simulate as sim
import verify as v
from test_census import changed, encoded, rebind


class Revision(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.raw = check.inputs()
        cls.original = check.parse(cls.raw)

    def setUp(self):
        self.d = deepcopy(self.original)
        self.p = self.d["protocol"]
        self.t = self.d["story"]
        self.plan = self.d["simulation"]
        self.primary = self.d["analysis"]["primary"]
        self.rules = self.p["reveal"]
        self.submitted = [("blind","first")]
        self.ratio = self.d["power"]["ratio"]
        self.trial = self.d["trials"]
        self.variant = self.d["variants"]
        self.pred = self.d["design"]["predictions"]

    def edit(self,file,path,value):
        name = file+".json"
        obj = changed(json.loads(self.raw[name]),path.split(".") if isinstance(path,str) else path,value)
        raw = rebind(self.raw,name,encoded(obj))
        return check.parse(raw),raw

    def lock(self,p=None,docs=None,**args):
        d,raw = docs or (self.d,self.raw)
        return contracts.lockable(p or d["protocol"],contracts.fixture_registry(d,raw),v.prior_samples(d),**args)

    def denied(self,result,rule):
        self.assertFalse(result["allowed"],"expected refusal "+rule)
        self.assertIn(rule," ".join(result["reasons"]))

    def test_lock(self):
        self.assertTrue(self.lock()["allowed"])
        p = deepcopy(self.p)
        p["pilot_overlap"][0]["decision"] = None
        self.denied(self.lock(p),"pilot_overlap decision")

    def test_two_lock_scenarios(self):
        result = v.workflow(self.d,self.raw,{})
        self.assertTrue(result["lock_allowed"])
        self.denied(result["unconfirmed"],"pilot_overlap decision")
        self.assertNotIn("pilot_lock",design.population(self.d))

    def test_overlap_coverage(self):
        self.assertTrue(self.lock()["allowed"])
        self.denied(self.lock(dict(self.p,pilot_overlap=[])),"coverage")

    def test_unknown_domain_lock(self):
        seen = v.prior_samples(self.d)
        seen[0]["domain"] = None
        result = contracts.lockable(dict(self.p,pilot_overlap=[]),contracts.fixture_registry(self.d,self.raw),seen)
        self.assertTrue(result["allowed"])
        self.assertEqual(result["independence"],"unverified")

    def test_summary(self):
        self.assertTrue(self.lock()["allowed"])
        rows = json.loads(self.raw["simulation_result.json"])["scenarios"]
        self.denied(self.lock(docs=self.edit("simulation_result","scenarios",rows[:1])),"scenarios incomplete")

    def test_override(self):
        self.assertTrue(self.lock()["allowed"])
        self.denied(self.lock(dict(self.p,primary="slow")),"primary override")

    def test_arm_override(self):
        self.assertTrue(self.lock()["allowed"])
        self.p["arms"][1]["primary"] = self.primary
        self.denied(self.lock(),"primary override")

    def test_term(self):
        self.assertTrue(self.lock()["allowed"])
        self.denied(self.lock(docs=self.edit("analysis","primary.contrast.term","slow")),"primary outcome")

    def test_extract_term(self):
        self.assertTrue(self.lock()["allowed"])
        self.denied(self.lock(docs=self.edit("analysis","manifest.target.term","slow")),"manifest.extract")

    def test_design_term(self):
        self.assertTrue(self.lock()["allowed"])
        self.denied(self.lock(docs=self.edit("design","primary","slow")),"design")

    def test_analysis_swap(self):
        self.assertTrue(self.lock()["allowed"])
        self.p["arms"][1]["simulation_result"]=self.p["arms"][0]["simulation_result"]
        self.denied(self.lock(),"analysis binding")

    def test_launch_binding(self):
        self.assertTrue(self.lock(for_authorization=True)["allowed"])
        self.p.pop("launch")
        self.denied(self.lock(for_authorization=True),"launch")
        self.assertTrue(self.lock(bind=[self.d["experiment"]["launch"]],for_authorization=True)["allowed"])

    def test_bind_once(self):
        self.denied(self.lock(bind=[self.p["launch"]]),"only once")

    def test_received_binding(self):
        self.assertTrue(self.lock(for_authorization=True)["allowed"])
        self.p.pop("received")
        self.denied(self.lock(for_authorization=True),"received")

    def renamed(self,n):
        p = deepcopy(self.p)
        p["arms"] = p["arms"][:n]
        p["revision_criteria"] = p["revision_criteria"][:n]
        for i,arm in enumerate(p["arms"]):
            p["revision_criteria"][i]["arm"] = arm["id"] = "branch"+str(i)
        p["caps"]["attempts"] = 3
        return p

    def test_single(self):
        self.assertTrue(self.lock(self.renamed(1))["allowed"])

    def test_dual(self):
        self.assertTrue(self.lock(self.renamed(2))["allowed"])

    def test_missing_schema(self):
        self.p.pop("schema")
        self.denied(self.lock(),"schema")

    def test_extra_field(self):
        self.denied(self.lock(dict(self.p,unplanned=True)),"unplanned")

    def test_bad_version(self):
        self.p["hypothesis"]["version"] = True
        self.denied(self.lock(),"version")

    def test_bad_ref(self):
        self.p["hypothesis"]["id"] = "absent"
        self.denied(self.lock(),"missing target")

    def test_bad_digest(self):
        self.p["hypothesis"]["sha256"] = "0"*64
        self.denied(self.lock(),"sha256")

    def test_snapshot_source(self):
        self.assertTrue(self.lock()["allowed"])
        self.d["snapshot"].pop("source")
        self.denied(self.lock(),"source")

    def test_cells(self):
        self.assertTrue(self.lock()["allowed"])
        self.d["alt_result"].pop("cells")
        self.denied(self.lock(),"cells")

    def test_kind(self):
        self.d["alt_result"]["scenarios"][0].pop("kind")
        self.denied(self.lock(),"kind")

    def test_decider(self):
        self.denied(self.lock(docs=self.edit("overlap","by","assistant")),"researcher")

    def case(self):
        case = v.binding_case(self.t["protocol"],self.p,self.t["requests"][0],v.digest(self.t["revision"]["result"]),
                              self.t["authorization"])
        self.assertTrue(v.confirmed(**case)["allowed"])
        return case

    def test_confirm(self):
        c = self.case()
        c["manifest"]["confirm"] = dict(request_id="first")
        c["receipt"]["confirm_sha256"] = v.digest(c["manifest"]["confirm"])
        self.denied(v.confirmed(**c),"confirm.protocol")

    def test_simulated(self):
        c = self.case()
        c["manifest"] = dict(simulated=dict(plan=self.trial["plan"],scenario="zero",rep=1))
        self.denied(v.confirmed(**c),"confirm exclusive")

    def change_confirm(self,key):
        c = self.case()
        x = c["manifest"]["confirm"]
        x[key] = "unissued" if key=="authorization" else dict(x[key],sha256="0"*64)
        c["receipt"]["confirm_sha256"] = v.digest(x)
        self.denied(v.confirmed(**c),"confirm."+key)

    def test_auth_ref(self):
        self.change_confirm("authorization")

    def test_protocol_ref(self):
        self.change_confirm("protocol")

    def test_analysis_ref(self):
        self.change_confirm("analysis")

    def test_snapshot_ref(self):
        self.change_confirm("snapshot")

    def test_auth_actor(self):
        c = self.case()
        c["authorization"]["by"]="assistant"
        self.denied(v.confirmed(**c),"researcher")

    def test_archive(self):
        c = self.case()
        self.denied(v.confirmed(**dict(c,verified=False)),"archive")

    def test_request_content(self):
        c = self.case()
        c["request"]["version"] += 1
        self.denied(v.confirmed(**c),"request binding")

    def test_receipt(self):
        c = self.case()
        c["receipt"]["run"]="other"
        self.denied(v.confirmed(**c),"receipt run")

    def test_settlement(self):
        c = self.case()
        c["settled"]["state"]="reserved"
        self.denied(v.confirmed(**c),"settled")

    def test_allocate(self):
        ledger = {}
        req = self.t["requests"][0]
        first = v.allocate(ledger,req,1)
        self.assertEqual(v.allocate(ledger,req,1,False),first)
        self.denied(v.allocate(ledger,dict(req,version=2),1),"request_conflict")

    def test_exhausted(self):
        ledger = {}
        a,_,b = self.t["requests"]
        self.assertTrue(v.allocate(ledger,a,1)["allowed"])
        self.denied(v.allocate(ledger,b,1),"attempts_exhausted")

    def test_identity(self):
        seq = self.t["events"]
        self.assertEqual(v.fold(self.p,seq)["phase"],"completed")
        seq[0]["by"]="assistant"
        with self.assertRaisesRegex(ValueError,"by identity"):
            v.fold(self.p,seq)

    def recovery(self,name,**extra):
        return v.recover(dict(self.t["recovery"][name],**extra),100)

    def test_interrupt_remove(self):
        self.assertEqual(self.recovery("consume")["state"],"released")
        with self.assertRaisesRegex(ValueError,"events required"):
            self.recovery("consume",events=[])

    def test_interrupt_reverse(self):
        self.assertTrue(self.recovery("copy")["copied"])
        with self.assertRaisesRegex(ValueError,"order"):
            self.recovery("copy",events=self.t["recovery"]["copy"]["events"][::-1])

    def test_reserve(self):
        self.assertEqual(self.recovery("reserve"),dict(state="released",charged=0,cost=0,copied=False,reason="not_started"))

    def test_consume(self):
        self.assertFalse(self.recovery("consume")["copied"])
        self.assertEqual(self.recovery("consume")["cost"],0)

    def test_copy(self):
        self.assertTrue(self.recovery("copy")["copied"])
        self.assertEqual(self.recovery("copy")["charged"],0)

    def test_dead(self):
        self.assertEqual(self.recovery("dead"),dict(state="settled",charged=1,cost=100,copied=True,reason="interrupted"))

    def test_live(self):
        self.assertEqual(self.recovery("copy")["state"],"released")
        self.assertEqual(self.recovery("copy",live=True)["state"],"consumed")

    def test_held_lock(self):
        self.assertEqual(self.recovery("reserve",lock_free=False)["state"],"reserved")

    def test_revoke(self):
        events = self.t["recovery"]["copy"]["events"]
        revoked = events+[dict(events[-1],seq=4,op="revoked")]
        self.assertEqual(self.recovery("copy",events=revoked)["reason"],"revoked")

    def test_reconcile(self):
        ledger = {}
        a,_,b = self.t["requests"]
        v.allocate(ledger,a,1)
        for _ in range(2):
            ledger["first"].update(self.recovery("copy"))
        self.assertEqual(ledger["first"]["cost"],0)
        self.assertTrue(v.allocate(ledger,b,1)["allowed"])

    def now(self,minute):
        return v.utc("2026-01-02T%02d:%02d:00Z"%(12+minute//60,minute%60))

    def replay(self,events=None):
        return v.fold(self.p,self.t["events"] if events is None else events)

    def show(self,minute=14,events=None,**args):
        state = self.replay(events)
        return v.reveal_allowed(state,self.rules,self.now(minute),args.pop("submitted",self.submitted),**args)

    def test_retry(self):
        events = self.t["retry"]
        self.assertEqual(self.replay(events)["attempts"],2)
        with self.assertRaisesRegex(ValueError,"not_yet"):
            self.replay(events[:3]+[dict(events[6],seq=4,at=events[0]["at"].replace("12:00","12:04"))])

    def test_no_peek(self):
        state = self.replay(self.t["retry"][:3])
        self.denied(v.entry(state,"main","dispatch",self.now(13),self.rules),"status_protected")
        self.assertEqual(state["attempts"],1)

    def test_other_arm(self):
        self.assertEqual(self.replay(self.t["events"][:3])["branches"]["alt"]["state"],"authorized")

    def slot_guard(self,op,status):
        seq = self.t["retry"][:9]
        seq[-1]["op"]=status
        state = self.replay(seq)
        before = deepcopy(state)
        self.denied(v.entry(state,"main",op,self.now(27),self.rules),"status_protected")
        self.assertEqual(state,before)
        extra = [dict(r,seq=r["seq"]+6,at="2026-01-02T12:27:00Z",slot="main-2") for r in seq[3:6]]
        updated = self.replay(seq+extra)
        self.assertEqual(updated["seen"],{"main-1","main-2"})
        self.assertEqual(v.entry(updated,"main",op,self.now(27),self.rules)["allowed"],status=="fail")

    def test_slot_failed_authorize(self):
        self.slot_guard("authorize","fail")

    def test_slot_done_authorize(self):
        self.slot_guard("authorize","done")

    def test_slot_failed_retry(self):
        self.slot_guard("dispatch","fail")

    def test_slot_done_retry(self):
        self.slot_guard("dispatch","done")

    def test_running(self):
        self.assertTrue(self.show()["allowed"])
        self.denied(self.show(events=self.t["events"][:-1]),"unsettled")

    def test_shown(self):
        self.denied(self.show(13),"not_yet")
        self.assertTrue(self.show(14)["allowed"])

    def test_ack(self):
        self.assertNotIn("reveal",v.acknowledge("new","overlap","researcher"))
        self.denied(self.show(changed=True),"eligibility_changed")

    def test_wrong_seat(self):
        self.denied(self.show(submitted=[("blind","second")]),"required seats")

    def test_unrelated(self):
        self.denied(self.show(submitted=self.t["rounds"]["submitted"]),"required seats")

    def test_round(self):
        self.denied(self.show(sealed=["sealed_round"]),"sealed_round")

    def test_sealed(self):
        self.denied(self.show(sealed=["sealed_set"]),"sealed_set")

    def test_never_dispatched(self):
        seq = self.t["abandon"]
        self.assertIsNone(self.replay(seq)["branches"]["alt"]["publish_at"])
        self.assertTrue(self.show(12,seq)["allowed"])

    def test_no_result(self):
        self.assertTrue(self.show()["allowed"])
        ok = v.wire(self.show())
        self.t["events"][-1]["op"]="fail"
        self.assertEqual(ok,v.wire(self.show()))

    def released(self,live=False):
        seq = self.t["events"]
        window = dict(self.t["recovery"]["consume"],live=live)
        window["events"] = [dict(e,arm="alt",at=seq[3]["at"]) for e in window["events"]]
        seq[-1].update(op="release",window=window)
        return seq+[dict(seq[-2],seq=7,arm="alt",op="abandon",by="researcher",reason="cancel",at=seq[-1]["at"])]

    def test_release_abandon(self):
        seq = self.released()
        self.assertTrue(self.show(14,seq)["allowed"])
        self.denied(self.show(13,seq),"not_yet")

    def test_release_missing_abandon(self):
        self.denied(self.show(14,self.released()[:-1]),"unsettled")

    def test_no_live_release(self):
        with self.assertRaisesRegex(ValueError,"no release evidence"):
            self.show(14,self.released(True))

    def test_reveal_at(self):
        self.rules.update(when="at",at="2026-01-02T13:00:00Z")
        self.denied(self.show(15),"reveal.at")
        self.assertTrue(self.show(60)["allowed"])

    def test_reveal_manual(self):
        self.rules["when"]="manual"
        self.assertTrue(self.show()["allowed"])
        self.denied(self.show(actor="assistant"),"manual researcher")

    def test_wait(self):
        self.denied(self.show(61,submitted=[]),"required seats")

    def test_absent_after(self):
        self.rules.update(absent="proceed_after",absent_after="2026-01-02T13:00:00Z")
        self.denied(self.show(60,submitted=[]),"required seats")
        self.assertEqual(self.show(61,submitted=[])["absent"],self.submitted)
        self.denied(self.show(61,submitted=[],sealed=["sealed_round"]),"sealed_round")

    def test_empty(self):
        self.assertEqual(v.revision(["before"],True),"criteria_met")
        self.assertEqual(v.revision([],True),"undetermined")

    def test_previously_exposed(self):
        self.assertEqual(v.phase("authorized",False),"authorized")
        self.assertEqual(v.phase("authorized",True),"ready")

    def test_after_completed(self):
        self.assertEqual(v.phase("done",True),"done")
        self.assertEqual(v.phase("completed",True),"completed")

    def test_revision_kind(self):
        self.assertEqual(v.revision(["before"],True),"criteria_met")
        self.assertEqual(v.revision(["after"],True),"criteria_added")

    def test_revision_both(self):
        self.assertEqual(v.revision(["before","after"],True),"both")

    def test_clock_gap(self):
        t = self.now(14)
        self.assertEqual(v.order(t,self.now(15)),"before")
        self.assertEqual(v.order(t,self.now(15),False),"unverified")

    def test_delayed_import(self):
        self.assertEqual(v.order(self.now(14),self.now(14)),"after")
        self.assertEqual(v.order(self.now(14),self.now(15)),"before")

    def test_criterion_analysis(self):
        k = self.p["revision_criteria"][0]
        self.assertNotEqual(v.criterion("root",self.primary,{},k),
                            v.criterion("root",self.d["alternative"]["primary"],{},k))

    def test_criterion_threshold(self):
        k = self.p["revision_criteria"][0]
        a = v.criterion("root",self.primary,{},k)
        k["test"]["value"]="0"
        self.assertNotEqual(a,v.criterion("root",self.primary,{},k))

    def test_mechanical(self):
        k = self.p["revision_criteria"][0]
        self.assertTrue(v.test_metric(k,{"estimate":2}))
        self.assertFalse(v.test_metric(k,{"estimate":-2}))

    def judgment(self,alter=None):
        k = dict(self.p["revision_criteria"][0],kind="judgment",test=None)
        protocol = self.t["protocol"]
        item = dict(criterion=k,primary=self.primary,comparison={},root=protocol["id"],
                    protocol=protocol,version=protocol["version"],locked=self.now(0))
        sha = v.criterion(item["root"],self.primary,{},k)
        cite = dict(id=k["id"],version=item["version"],criterion_sha256=sha)
        ref = dict(protocol,kind="criterion",id="/".join((protocol["id"],k["arm"],k["id"])),sha256=sha)
        decisions = [] if alter is None else [dict(kind="criterion_confirmed",target=alter(ref),by="researcher")]
        return v.revise([cite],[item],self.now(15),{},decisions)["kind"]

    def test_judgment(self):
        self.assertEqual(self.judgment(),"undetermined")
        self.assertEqual(self.judgment(lambda ref:ref),"criteria_met")

    def test_unbound_confirmation(self):
        self.assertEqual(self.judgment(lambda ref:ref["sha256"]),"undetermined")
        self.assertEqual(self.judgment(lambda ref:ref),"criteria_met")

    def test_other_criterion_arm(self):
        self.assertEqual(self.judgment(lambda ref:ref),"criteria_met")
        self.assertEqual(self.judgment(lambda ref:dict(ref,id=ref["id"].replace("/main/","/alt/"))),
                         "undetermined")

    def test_adopt(self):
        target = dict(self.t["protocol"],kind="revision",id="rev",sha256=v.digest([]))
        d = dict(kind="revision_adopted",by="researcher",target=target)
        self.assertTrue(v.revise([],[],self.now(15),{},target=target,adopt=d)["adopted"])
        self.assertFalse(v.revise([],[],self.now(15),{},target=target,adopt=dict(d,by="assistant"))["adopted"])

    def context(self,**changes):
        a = dict(identity="person",snapshot="s",outcome="y",term="fast",keys=["T01-1"],domain="people",normalize="casefold")
        return v.affected(a,dict(a,**changes),self.t["participants"])

    def test_content(self):
        self.assertEqual(self.context(),"overlap")
        self.assertEqual(self.context(outcome="z",keys=["x"]),"new")

    def test_casefold(self):
        self.assertEqual(self.context(snapshot=None,keys=["t01-1"]),"overlap")
        self.assertEqual(self.context(snapshot=None,keys=["t02-1"]),"new")

    def test_same_outcome(self):
        self.assertEqual(self.context(sides=1,equivalence=[-1,1],keys=["other"]),"overlap")

    def test_participant(self):
        with self.assertRaisesRegex(ValueError,"participants"):
            self.context(identity="outsider")

    def test_incomplete_log(self):
        self.assertEqual(self.context(complete=False),"unverified")

    def test_unknown_domain(self):
        self.assertEqual(self.context(domain="other"),"unverified")

    def test_viewer_only(self):
        self.assertEqual(self.context(snapshot="other",keys=["Y"]),"new")

    def test_rename(self):
        self.assertEqual(self.context(name="renamed"),"overlap")

    def test_window(self):
        self.assertEqual(self.context(window="new"),"overlap")

    def test_reset(self):
        self.assertEqual(self.context(label="blind"),"overlap")

    def pair(self,op):
        for minute in (3,13):
            results = []
            for status in ("done","fail"):
                events = deepcopy(self.t["retry"][:3])
                events[-1]["op"]=status
                state = self.replay(events)
                before = deepcopy(state)
                args = dict(before="new",after="overlap",by="researcher") if op=="acknowledge" else {}
                result = v.entry(state,"main",op,self.now(minute),self.rules,**args)
                self.assertEqual(before,state)
                if op in ("abandon","dispatch","authorize"):
                    self.denied(result,"not_yet" if minute==3 else "status_protected")
                if op=="acknowledge":
                    self.assertEqual(set(result),{"changes","eligibility_sha256"})
                results.append(v.wire(result))
            self.assertEqual(*results)

    def test_entry_reveal(self):
        self.pair("reveal")

    def test_entry_retry(self):
        self.pair("dispatch")

    def test_entry_authorize(self):
        self.pair("authorize")

    def test_entry_abandon(self):
        self.pair("abandon")

    def test_entry_acknowledge(self):
        self.pair("acknowledge")

    def test_entry_stop(self):
        self.pair("stop")

    def test_entry_query(self):
        self.pair("query")

    def leak(self,channel,field,value):
        view = v.public_view
        def altered(row,now,*args):
            out = view(row,now,*args)
            if args[-1]==channel and (row.get(field)==value if field!="now" else now==value):
                out["surface"]="leak"
            return out
        self.assertTrue(v.twins(self.d["twins"])["success_failure"])
        with patch.object(v,"public_view",altered),self.assertRaisesRegex(ValueError,channel):
            v.twins(self.d["twins"])

    def test_early_notice(self):
        self.leak("notification","now",0)

    def test_internal_digest(self):
        view = v.public_view
        with patch.object(v,"public_view",lambda *a:dict(view(*a),sha256="internal")),self.assertRaisesRegex(ValueError,"public fields"):
            v.twins(self.d["twins"])

    def corrupt_events(self,index,field):
        original = v.public_events
        def injected(events,revealed=False):
            rows = original(events,revealed)
            if revealed:
                rows[index].pop(field)
            return rows
        with patch.object(v,"public_events",injected),self.assertRaisesRegex(ValueError,"pub backfill"):
            v.twins(self.d["twins"])

    def test_public_gap(self):
        self.corrupt_events(1,0)

    def test_backfill_time(self):
        self.corrupt_events(-1,2)

    def test_backfill_flag(self):
        self.corrupt_events(-1,3)

    def test_outcome_color(self):
        self.leak("color","outcome","failed")

    def test_elapsed_color(self):
        self.leak("color","elapsed",601)

    def test_outcome_size(self):
        self.leak("size","outcome","failed")

    def test_elapsed_size(self):
        self.leak("size","elapsed",601)

    def test_outcome_order(self):
        self.leak("order","outcome","failed")

    def test_elapsed_order(self):
        self.leak("order","elapsed",601)

    def test_outcome_notification(self):
        self.leak("notification","outcome","failed")

    def test_elapsed_notification(self):
        self.leak("notification","elapsed",601)

    def test_outcome_note(self):
        self.leak("note","outcome","failed")

    def test_elapsed_note(self):
        self.leak("note","elapsed",601)

    def test_outcome_arrow(self):
        self.leak("arrow","outcome","failed")

    def test_elapsed_arrow(self):
        self.leak("arrow","elapsed",601)

    def test_outcome_count(self):
        self.leak("count","outcome","failed")

    def test_elapsed_count(self):
        self.leak("count","elapsed",601)

    def test_outcome_judgment(self):
        self.leak("judgment","outcome","failed")

    def test_elapsed_judgment(self):
        self.leak("judgment","elapsed",601)

    def test_outcome_role(self):
        self.leak("role","outcome","failed")

    def test_elapsed_role(self):
        self.leak("role","elapsed",601)

    def test_outcome_log(self):
        self.leak("log","outcome","failed")

    def test_elapsed_log(self):
        self.leak("log","elapsed",601)

    def stats(self,df="normal",precision=.02,n=400):
        plan = dict(self.plan,precision=dict(self.plan["precision"],mc_se_power=precision))
        reports = [dict(estimate=int(i<20)*2,se=1,level=check.decode("0.95"),ci=[-4,4],df=df) for i in range(n)]
        return sim.verdict(plan["scenarios"][0],plan,reports,self.primary)

    def test_interrupted(self):
        self.assertEqual(self.stats()["verdict"],"pass")
        row = self.stats(precision=.001)
        self.assertEqual((row["stop"],row["verdict"]),("interrupted","inconclusive"))

    def test_interrupted_lock(self):
        self.assertTrue(self.lock()["allowed"])
        self.denied(self.lock(docs=self.edit("simulation_result",("scenarios",0,"stop"),"interrupted")),"stop")

    def test_cap(self):
        self.plan["caps"]["reps"] = 401
        rows,_ = sim.run_scenarios(self.plan,self.primary)
        self.assertEqual((rows["bad"]["executed"],rows["bad"]["stop"],rows["bad"]["verdict"]),(400,"cap","inconclusive"))
        self.assertEqual(sim.overall(self.plan["scenarios"],[r["verdict"] for r in rows.values()]),"inconclusive")

    def test_precision_cap(self):
        self.plan["caps"]["reps"]=400
        self.assertEqual(self.stats(precision=.001)["verdict"],"inconclusive")

    def test_threshold(self):
        self.plan["scenarios"][3]["expected"]["min_share"]=0
        with self.assertRaisesRegex(ValueError,"min_share"):
            sim.run_scenarios(self.plan,self.primary)

    def test_min_valid(self):
        self.plan["precision"]["min_valid"]=1
        self.assertEqual(self.stats(n=200)["verdict"],"inconclusive")

    def test_400_fails(self):
        row = self.plan["scenarios"][3]
        for n,expected in ((400,"inconclusive"),(600,"pass")):
            self.assertEqual(sim.verdict(row,self.plan,[dict(error="low_quality")]*n)["verdict"],expected)

    def test_all_fails(self):
        rows = self.plan["scenarios"]
        self.assertTrue(sim.admissible(rows,self.primary))
        self.assertFalse(sim.admissible([dict(r,expected=rows[3]["expected"]) for r in rows],self.primary))

    def test_mixed(self):
        rows = self.plan["scenarios"]
        statuses = ["pass"]*len(rows)
        self.assertEqual(sim.overall(rows,statuses),"pass")
        self.assertEqual(sim.overall(rows+[dict(rows[1],id="b")],statuses+["fail"]),"fail")

    def test_missing_gate(self):
        rows = self.plan["scenarios"]
        self.assertEqual(sim.overall(rows,["pass"]*len(rows)),"pass")
        rows[2]["gate"]=False
        self.assertEqual(sim.overall(rows,["pass"]*len(rows)),"inconclusive")

    def test_df(self):
        self.assertEqual(self.stats()["rate"],.05)
        self.assertEqual(self.stats(1)["rate"],0)
        self.assertEqual(self.stats(1)["verdict"],"fail")

    def test_decimal(self):
        row = self.plan["scenarios"][1]
        a = sim.report(self.plan,row,1)
        row["truth"] = row["params"]["effect"] = check.decode("0.75")
        self.assertAlmostEqual(sim.report(self.plan,row,1)["estimate"],a["estimate"]-.25)
        self.assertEqual(sim.run_scenarios(self.plan,self.primary)[0]["known"]["verdict"],"pass")

    def test_level(self):
        r = dict(estimate=1,se=1,level=check.decode("0.95"),df=1)
        self.assertTrue(sim.valid(r,.95))
        self.assertFalse(sim.valid(r,.9))

    def test_one_boundary(self):
        p = dict(self.primary,test="equivalence",equivalence=[-.2,.2])
        rows = [dict(kind=k,truth=x,params=dict(effect=x),gate=True,expected=dict(mode="estimates"))
                for k,x in [("null_effect",-.2),("null_effect",.2),("known_effect",0)]]
        self.assertTrue(sim.admissible(rows,p))
        rows[0]["gate"]=False
        self.assertFalse(sim.admissible(rows,p))

    def test_equivalence(self):
        self.assertEqual(sim.classify(.05,.01,.05,[-.2,.2]),"0")
        self.assertEqual(sim.classify(.05,.01,.05,None),"+")

    def test_negative(self):
        p = dict(self.primary,sides=1,direction="negative")
        self.assertTrue(sim.rejected(-1.8,1,.05,p))
        self.assertFalse(sim.rejected(-1.8,1,.05,p,1))

    def test_seeds(self):
        self.assertNotEqual(sim.seeds(42,"x1",2),sim.seeds(42,"x",12))

    def test_resume(self):
        self.assertTrue(sim.can_resume(self.plan,dict(self.plan,caps={})))
        self.assertFalse(sim.can_resume(self.plan,dict(self.plan,seed=41)))

    def test_swap(self):
        a = design.evaluate(self.d)
        self.d["design"]["factors"].reverse()
        self.assertEqual(a,design.evaluate(self.d))

    def test_duplicate_level(self):
        f = self.d["design"]["factors"][0]
        f["levels"].append(f["levels"][0])
        with self.assertRaisesRegex(ValueError,"duplicate"):
            design.evaluate(self.d)

    def test_duplicate_observation(self):
        self.pred.append(self.pred[0])
        with self.assertRaisesRegex(ValueError,"duplicate observation"):
            design.evaluate(self.d)

    def copied(self,**replacement):
        self.assertTrue(design.evaluate(self.d)["unique"]["distinguishable"])
        self.pred[0].update(replacement)
        self.assertFalse(design.evaluate(self.d)["unique"]["distinguishable"])

    def test_copy_item(self):
        self.copied(item="intention")

    def test_copy_src(self):
        self.pred[1]["source"]="shared"
        self.assertFalse(design.evaluate(self.d)["unique"]["distinguishable"])

    def test_copy_column(self):
        self.copied(column="shared")

    def test_copy_values(self):
        self.pred[2]["values"]=[2,3]
        self.copied(values=[2,3])

    def test_discriminant(self):
        self.d["design"]["discriminant"]="fail"
        self.assertFalse(design.evaluate(self.d)["unique"]["distinguishable"])

    def test_shared(self):
        self.assertEqual(design.prediction(["+","+"])["kind"],"shared")
        self.assertEqual(design.prediction(["+","-"])["kind"],"differs")

    def test_neither(self):
        self.assertEqual(design.prediction(["+","-"])["results"]["0"],"supports_neither")
        self.assertEqual(design.prediction(["+","0"])["results"]["0"],"distinguishes")

    def test_unspecified(self):
        self.assertEqual(design.prediction(["+","unspecified"])["kind"],"undetermined")

    def test_measured(self):
        row = self.d["design"]
        args = row["factors"],row["groups"],None
        self.assertEqual(design.groups(*args)[0]["groups"],2)
        row["factors"][1]["kind"]="manipulated"
        self.assertEqual(design.groups(*args)[0]["groups"],4)

    def test_deleted_cell(self):
        d = self.d["design"]
        d["factors"][1]["kind"]="manipulated"
        args = d["factors"],d["groups"],None
        self.assertTrue(design.groups(*args)[0]["complete"])
        row = design.groups(*args,self.variant["delete"])[0]
        self.assertFalse(row["complete"])
        self.assertEqual(row["cost"],400)

    def test_planned(self):
        self.assertIsNone(design.evaluate(self.d)["cross"]["planned_n"])
        self.d["design"]["planned_n"]=self.variant["graph_n"]
        with self.assertRaisesRegex(ValueError,"planned_n"):
            design.evaluate(self.d)

    def test_tone(self):
        a,b,c = [r["text"] for r in self.d["material"]["versions"]]
        self.assertFalse(design.material(a,b,"快點！")["unintended"])
        self.assertTrue(design.material(a,c,"快點！")["unintended"])

    def test_quote(self):
        self.d["material"]["tone"]["quote"]="快"
        with self.assertRaisesRegex(ValueError,"tone.quote"):
            design.evaluate(self.d)

    def test_prompt(self):
        row = self.d["design"]["order"]
        row[2],row[5] = row[5],row[2]
        self.assertFalse(design.evaluate(self.d)["prompt"])

    def test_recall(self):
        row = self.d["design"]["order"]
        row[1],row[3] = row[3],row[1]
        self.assertFalse(design.evaluate(self.d)["recall"])

    def vector(self,**edits):
        return sim.distinguish(dict(self.trial["vector"],**edits),self.pred,.05,.8)

    def test_subset(self):
        self.assertEqual(self.vector()["right"],360)
        with self.assertRaisesRegex(ValueError,"terms"):
            self.vector(terms=["unique"],reports=[[1,400]])

    def test_extra_term(self):
        with self.assertRaisesRegex(ValueError,"terms"):
            self.vector(terms=["unique","second","shared"])

    def test_duplicate_term(self):
        with self.assertRaisesRegex(ValueError,"terms"):
            self.vector(terms=["unique","second","unique"])

    def test_missing_report(self):
        with self.assertRaisesRegex(ValueError,"reports terms"):
            self.vector(reports=[[1,400]])

    def test_vector_alpha(self):
        self.assertEqual(self.vector(reports=[[.2,-1,400]])["right"],400)
        self.pred[0]["alpha"]=.01
        self.assertEqual(self.vector(reports=[[.2,-1,400]])["right"],0)

    def test_min(self):
        with self.assertRaisesRegex(ValueError,"min_units"):
            design.power(dict(self.ratio,min_units=1,delta=2))

    def test_max(self):
        out = design.power(dict(self.ratio,delta=.001,budget=650))
        self.assertFalse(out["forward"]["feasible"])
        r = out["reverse"]
        self.assertEqual((r["q"],r["recruit"],r["cost"]),(10,[10,20],650))

    def test_inverse(self):
        p = design.power(self.ratio)
        self.assertEqual(p["forward"]["q"],27)
        self.assertEqual(p["reverse"]["q"],27)
        self.assertEqual(design.power(dict(self.ratio,budget=1669))["reverse"]["q"],26)

    def test_free(self):
        self.assertEqual(design.power(dict(self.ratio,team=0,person=0))["reverse"]["q"],50)

    def test_tight(self):
        r = design.power(dict(self.ratio,budget=649))["reverse"]
        self.assertFalse(r["feasible"])
        self.assertEqual(r["minimum_cost"],650)

    def test_low_formula(self):
        self.assertEqual(design.power(dict(self.ratio,delta=2))["choices"],["minimum","simulation"])

    def test_variance(self):
        self.assertAlmostEqual(design.variance(10,5,1,.2),.036)
        self.assertAlmostEqual(design.variance(10,5,1,0),.02)

    def test_team_loss(self):
        self.assertEqual(design.power(self.d["power"]["loss"])["forward"]["recruit"],[40,60])

    def test_extra_team(self):
        self.d["received.csv"]["T99"]=dict(self.d["received.csv"]["T01"],assign_unit="T99")
        with self.assertRaisesRegex(ValueError,"received.csv assign_unit"):
            design.population(self.d)

    def test_missing_team(self):
        self.d["received.csv"].pop("T01")
        with self.assertRaisesRegex(ValueError,"received.csv assign_unit"):
            design.population(self.d)

    def test_extra_member(self):
        self.d["attrition.csv"]["T99-2"]=dict(self.d["attrition.csv"]["T01-1"],observe_unit="T99-2")
        with self.assertRaisesRegex(ValueError,"attrition.csv observe_unit"):
            design.population(self.d)

    def test_missing_member(self):
        self.d["attrition.csv"].pop("T01-1")
        with self.assertRaisesRegex(ValueError,"attrition.csv observe_unit"):
            design.population(self.d)

    def submit(self):
        d = self.d
        report = check.estimate(d["formal.csv"],d["assignment.csv"],d["units.csv"])["population"]
        d["analysis"]["missing"]="impute"
        report["T02-2"].update(included="1",excluded_by="",imputed="1")
        out = dict(population=report,config=dict(seed=23,draws=2),
                   imputations=[dict(observe_unit="T02-2",draw=i,value=7) for i in (1,2)])
        self.assertEqual(design.population(d,out)["imputed"],["T02-2"])
        return out

    def test_impute(self):
        m = self.submit()
        m["population"]["T02-2"]["imputed"]="0"
        with self.assertRaisesRegex(ValueError,"primary_not_as_assigned"):
            design.population(self.d,m)

    def test_imputation_seed(self):
        m = self.submit()
        del m["config"]["seed"]
        with self.assertRaisesRegex(ValueError,"seed"):
            design.population(self.d,m)

    def test_imputation_unit(self):
        m = self.submit()
        m["imputations"]=[]
        with self.assertRaisesRegex(ValueError,"observe_unit"):
            design.population(self.d,m)

    def test_imputation_draw(self):
        m = self.submit()
        m["imputations"].pop()
        with self.assertRaisesRegex(ValueError,"draw"):
            design.population(self.d,m)

    def test_received_primary(self):
        m = self.submit()
        for k,r in m["population"].items():
            r["group"]=self.d["received.csv"][k[:3]]["received"]
        with self.assertRaisesRegex(ValueError,"primary_not_as_assigned"):
            design.population(self.d,m)

    def test_swap_teams(self):
        m = self.submit()
        for k,r in m["population"].items():
            if k[:3] in self.d["experiment"]["swap"]:
                r["group"]="fast" if r["group"]=="slow" else "slow"
        with self.assertRaisesRegex(ValueError,"primary_not_as_assigned"):
            design.population(self.d,m)

    def test_ignore_exclusion(self):
        before = design.population(self.d)
        self.d["experiment"]["submitted_exclusion"]="T01"
        after = design.population(self.d)
        self.assertNotEqual(before["ignored"],after["ignored"])
        self.assertEqual(before["itt"],after["itt"])

    def test_identical(self):
        x = self.d["alignment"]["findings"][0]
        self.assertFalse(design.compare_findings(x,x)["contradiction"])
        self.assertTrue(design.compare_findings(x,dict(x,direction="+"))["contradiction"])

    def test_alignment_notice(self):
        a,b = self.d["alignment"]["findings"]
        self.assertEqual(design.compare_findings(a,b)["notice"],"一項是行為，一項是意願，不構成直接矛盾")
        self.assertIsNone(design.compare_findings(a,a)["notice"])

    def test_intention(self):
        x = self.d["alignment"]["findings"][0]
        self.assertFalse(design.compare_findings(x,dict(x,direction="+",outcome_kind="intention"))["contradiction"])

    def test_pilot(self):
        self.assertEqual(design.population(self.d)["pilot"],"redo_material")
        self.d["pilot"]["issue"]="scale"
        self.assertEqual(design.population(self.d)["pilot"],"redo_measure")

    def test_auto_decision(self):
        with self.assertRaisesRegex(ValueError,"decision"):
            design.launch_actions([dict(self.d["pay"],automatic=True)],"approved",True,True)

    def test_assistant_decision(self):
        with self.assertRaisesRegex(ValueError,"decision"):
            design.launch_actions([dict(self.d["pay"],by="assistant")],"approved",True,True)

    def test_single_decision(self):
        self.assertEqual(design.launch_actions([],"approved",True,True),[])
        self.assertEqual(design.launch_actions([self.d["pay"]],"approved",True,True),["pay"])

    def test_same_size(self):
        self.assertTrue(v.prestart(b"aa",b"aa")["started"])
        self.assertEqual(v.prestart(b"aa",b"ab")["reason"],"snapshot_changed")

    def test_wrong_version(self):
        row = dict(analysis="A",visible=["person"])
        self.assertEqual(v.correct("B",row)["preserved"],row)
        with self.assertRaisesRegex(ValueError,"wrong"):
            v.correct("A",row)

    def auth_edit(self,field):
        a = self.d["authorization"]
        self.assertTrue(v.authorized(a,a,True)["allowed"])
        self.denied(v.authorized(a,dict(a,**{field:"different"}),True),"authorization_stale "+field)

    def test_stale_data(self):
        self.auth_edit("snapshot")

    def test_stale_code(self):
        self.auth_edit("analysis")

    def test_stale_budget(self):
        self.auth_edit("caps")

    def test_lock_edit(self):
        self.assertTrue(v.authorized(self.p,self.p,True)["allowed"])
        self.denied(v.authorized(self.p,dict(self.p,stop_rule="twice"),True),"stop_rule")

    def test_new_exposure(self):
        self.denied(v.authorized(self.p,self.p,False),"eligibility_changed")

    def test_peek_not_durable(self):
        self.assertEqual(v.peek_status(True,True)["retry"],"check_remaining")
        self.assertEqual(v.peek_status(True,False)["retry"],"status_protected")

    def test_copy_revoke(self):
        self.assertTrue(v.advance("consumed",["copy","start"])["started"])
        self.assertFalse(v.advance("consumed",["copy","revoked","start"])["started"])

    def test_exposure_source(self):
        self.assertNotEqual(v.exposure_id("log",{},1),v.exposure_id("log",{},2))

    def test_distinguish_correlation(self):
        self.assertTrue(design.distinguish(self.pred,True,True)["distinguishable"])
        self.assertFalse(design.distinguish(self.pred,True,False)["distinguishable"])

    def test_cells_missing_report(self):
        conditions = self.trial["conditions"]
        conditions[0]["reports"][0].pop(0)
        with self.assertRaisesRegex(ValueError,"reports terms"):
            sim.cells(conditions,self.trial["vector"],self.pred,.05,.8)

    def test_power_design_effect(self):
        self.assertAlmostEqual(design.power_cases(self.d["power"])["variance"],.036)
        self.ratio["rho"]=0
        with self.assertRaisesRegex(ValueError,"design effect"):
            design.power_cases(self.d["power"])

    def test_status_leak(self):
        a = v.public_view(dict(slot="a"),599,660,"K",20,"notification")
        b = v.public_view(dict(slot="a"),660,660,"K",20,"notification")
        self.assertIsNone(a["surface"])
        self.assertEqual(b["surface"],"slot_ended")

    def test_hidden_log(self):
        events = [dict(seq=1,op="done",at=3,protected=True)]
        self.assertEqual(v.public_events(events),[])
        self.assertEqual(v.public_events(events,True),[[1,"done",3,True]])

    def test_restricted_actor(self):
        v.acknowledge("new","overlap","researcher")
        with self.assertRaisesRegex(ValueError,"researcher"):
            v.acknowledge("new","overlap","agent")

    def test_trial_change(self):
        baseline = sim.evaluate(self.d)
        self.trial["short"] += 1
        self.assertNotEqual(baseline["short_reps"],sim.evaluate(self.d)["short_reps"])

    def test_workflow_causality(self):
        result = v.workflow(self.d,self.raw,{})
        self.assertTrue(result["lock_allowed"])
        self.t["revision"]["shown"]="2026-01-02T12:00:01Z"
        with self.assertRaisesRegex(ValueError,"revision.shown"):
            v.workflow(self.d,self.raw,{})

    def test_compute(self):
        before = check.compute(self.raw,False)
        _,raw = self.edit("design","groups.price_micros",11)
        self.assertNotEqual(before["design"]["cross"]["cost"],check.compute(raw,False)["design"]["cross"]["cost"])

    def test_estimate(self):
        args = self.d["formal.csv"],self.d["assignment.csv"],self.d["units.csv"]
        value = check.estimate(*args)["estimate"]
        self.d["formal.csv"]["T01-1"]["y"]="100"
        self.assertNotEqual(value,check.estimate(*args)["estimate"])

    def test_impute_values(self):
        groups = dict(a="t",b="t")
        self.assertEqual(design.impute(dict(a="",b="2"),groups,1,2)[0]["value"],2)
        self.assertEqual(design.impute(dict(a="",b="3"),groups,1,2)[0]["value"],3)

    def test_align(self):
        args = "person","person","casefold",["X"],["x"]
        self.assertEqual(design.align(*args),{"x"})
        self.assertEqual(design.align("person","person","exact",["X"],["x"]),set())

    def test_precision_stop(self):
        self.assertIsNone(sim.stop(self.plan,"estimates",400,400,200))
        self.assertEqual(sim.stop(self.plan,"estimates",800,800,400),"precision")

    def test_interval(self):
        self.assertLess(sim.interval(400,400)[0],.99)
        self.assertGreater(sim.interval(600,600)[0],.99)

    def test_critical(self):
        self.assertAlmostEqual(sim.critical(.025,"normal"),1.95996398)
        self.assertAlmostEqual(sim.critical(.025,1),12.70620474)

    def test_eligibility(self):
        self.assertEqual(v.eligibility(["x"],["x"],"y","y",True),"overlap")
        self.assertEqual(v.eligibility(["x"],["b"],"y","y",True),"new")

    def test_generated_ranks(self):
        self.assertNotEqual(sim.ranks(42,"case",0),sim.ranks(43,"case",0))

    def test_raw_color(self):
        self.assertNotEqual(v.raw_channel("color",dict(direction=1)),v.raw_channel("color",dict(direction=-1)))

    def test_ledger_authority(self):
        self.assertEqual(design.decisions([self.d["pay"]]),["pay"])
        self.assertEqual(design.decisions([dict(self.d["pay"],by="agent")]),[])

    def test_vector_terms(self):
        base = self.vector()
        changed = self.vector(reports=[[1,1,400]])
        self.assertNotEqual(base["right"],changed["right"])

    def test_assignment_rows(self):
        args = {"x":"a"},{"a":"fast"},{"a":"slow"},{"x":""},set()
        self.assertNotEqual(design.population_rows(*args,"complete_case"),design.population_rows(*args,"impute"))

    def test_fast_gate(self):
        self.assertEqual(v.guarded(1,2),"not_yet")
        self.assertEqual(v.guarded(2,2),"status_protected")

    def test_domain_delta(self):
        with self.assertRaisesRegex(ValueError,"delta"):
            design.power(dict(self.ratio,delta=-1))

    def test_domain_variance(self):
        with self.assertRaisesRegex(ValueError,"variance"):
            design.power(dict(self.ratio,variance=-1))

    def test_domain_rho(self):
        with self.assertRaisesRegex(ValueError,"rho"):
            design.power(dict(self.ratio,rho=-1))

    def test_domain_team_loss(self):
        with self.assertRaisesRegex(ValueError,"team_loss"):
            design.power(dict(self.ratio,team_loss=-1))

    def test_domain_person_loss(self):
        with self.assertRaisesRegex(ValueError,"person_loss"):
            design.power(dict(self.ratio,person_loss=-1))

    def test_domain_alpha(self):
        with self.assertRaisesRegex(ValueError,"alpha"):
            design.power(dict(self.ratio,alpha=-1))

    def test_domain_power(self):
        with self.assertRaisesRegex(ValueError,"power"):
            design.power(dict(self.ratio,power=-1))

    def missing_scenario(self,kind):
        self.assertTrue(self.lock()["allowed"])
        rows = json.loads(self.raw["simulation_result.json"])["scenarios"]
        self.denied(self.lock(docs=self.edit("simulation_result","scenarios",
                                            [r for r in rows if r["kind"]!=kind])),"scenarios incomplete")

    def test_null_required(self):
        self.missing_scenario("null_effect")

    def test_known_required(self):
        self.missing_scenario("known_effect")

    def test_missing_required(self):
        self.missing_scenario("missing")

    def test_quality_required(self):
        self.missing_scenario("low_quality")

    def test_invalid_cell_rate(self):
        self.assertTrue(self.lock()["allowed"])
        self.denied(self.lock(docs=self.edit("simulation_result",("cells",0,"rate"),0)),"cells rate")

    def test_missing_cells(self):
        self.assertTrue(self.lock()["allowed"])
        self.denied(self.lock(docs=self.edit("simulation_result","cells",[])),"cells")

    def test_lock_file_digest(self):
        self.assertTrue(self.lock()["allowed"])
        self.denied(self.lock(docs=self.edit("snapshot",("files",0,"sha256"),"0"*64)),"files")

    def test_lock_keys_digest(self):
        self.assertTrue(self.lock()["allowed"])
        self.denied(self.lock(docs=self.edit("snapshot","keys_sha256","0"*64)),"keys_sha256")

    def test_confirm_shape(self):
        c = self.case()
        self.assertEqual(set(c["manifest"]["confirm"]["snapshot"]),{"id","sha256"})
        self.assertEqual(set(c["manifest"]["confirm"]["protocol"]),{"id","version","sha256"})
        c["manifest"]["confirm"]["extra"]=True
        c["receipt"]["confirm_sha256"]=v.digest(c["manifest"]["confirm"])
        self.denied(v.confirmed(**c),"fields")

    def test_confirm_purpose(self):
        c = self.case()
        c["authorization"]["purpose"]="explore"
        self.denied(v.confirmed(**c),"purpose")

    def test_auth_digest(self):
        c = self.case()
        c["authorization"]["caps"]["minutes"]+=1
        self.denied(v.confirmed(**c),"authorization.sha256")

    def test_mismatched_request_auth(self):
        c = self.case()
        c["request"]["authorization"]=dict(self.t["authorization"],version=2)
        c["settled"]["request_sha256"]=v.digest(c["request"])
        self.denied(v.confirmed(**c),"request binding")

    def test_wrong_lineage(self):
        k = self.p["revision_criteria"][0]
        root = dict(criterion=k,primary=self.primary,comparison={},root="a",version=1,locked=self.now(0))
        next_version = dict(root,version=2,locked=self.now(15),amends=1)
        cite = dict(id=k["id"],version=2,criterion_sha256=v.criterion("a",self.primary,{},k))
        def kind(parent):
            return v.revise([cite],[root,dict(next_version,amends=parent)],self.now(14),{"main":{"estimate":2}})["kind"]
        self.assertEqual(kind(1),"criteria_met")
        self.assertEqual(kind(None),"criteria_added")

    def test_transformed_report(self):
        vector = self.trial["vector"]
        sim.distinguish(vector,self.pred,.05,.8)
        self.pred[0]["source"]=self.pred[2]["column"]
        with self.assertRaisesRegex(ValueError,"differs"):
            sim.distinguish(vector,self.pred,.05,.8)

    def test_report_term(self):
        vector = self.trial["vector"]
        old = sim.distinguish(vector,self.pred,.05,.8)
        self.pred[0]["report_term"]="custom"
        with self.assertRaisesRegex(ValueError,"terms"):
            sim.distinguish(vector,self.pred,.05,.8)
        self.assertEqual(sim.distinguish(dict(vector,terms=["custom","second"]),self.pred,.05,.8),old)

    def test_entry_side_effect(self):
        original = v.entry
        def leak(state,*args,**kwargs):
            answer = original(state,*args,**kwargs)
            if state["branches"]["main"]["state"]=="done":
                state["attempts"]+=1
            return answer
        v.twins(self.d["twins"])
        with patch.object(v,"entry",leak),self.assertRaisesRegex(ValueError,"twins.json.*side effect"):
            v.twins(self.d["twins"])

    def test_exposure_before_peek(self):
        seq = self.t["retry"]
        self.assertEqual(self.replay(seq)["attempts"],2)
        seq[4],seq[5] = dict(seq[5],seq=5),dict(seq[4],seq=6)
        with self.assertRaisesRegex(ValueError,"exposure required"):
            self.replay(seq)

    def test_recovery_foreign_arm(self):
        self.assertTrue(self.show()["allowed"])
        seq = deepcopy(self.t["events"])
        seq[-1].update(op="release",window=self.t["recovery"]["copy"])
        with self.assertRaisesRegex(ValueError,"release.*arm"):
            self.replay(seq)

    def test_order_gap(self):
        self.assertEqual(v.workflow(self.d,self.raw,{})["original"],"criteria_met")
        self.t["order"][1]["seq"]+=1
        with self.assertRaisesRegex(ValueError,"order.*seq"):
            v.workflow(self.d,self.raw,{})

    def test_view_history(self):
        self.assertEqual(v.workflow(self.d,self.raw,{})["manual"],"overlap")
        self.t["exposures"][0]["identity"]="unregistered"
        with self.assertRaisesRegex(ValueError,"exposures.*identity"):
            v.workflow(self.d,self.raw,{})

    def test_missing_actor(self):
        event = self.t["events"][0]
        del event["by"]
        with self.assertRaisesRegex(ValueError,"events.*by"):
            self.replay()

    def test_missing_status_slot(self):
        seq = self.t["retry"]
        del seq[3]["slot"]
        with self.assertRaisesRegex(ValueError,"slot"):
            self.replay(seq)

    def test_absent_rule(self):
        rule = dict(self.rules,absent="proceed_after",absent_after=None)
        self.denied(self.lock(dict(self.p,reveal=rule)),"absent_after")

    def test_no_protocol_decisions(self):
        k = self.p["revision_criteria"][0]
        cite = dict(id=k["id"],version=1,criterion_sha256=v.criterion("a",self.primary,{},k))
        item = dict(criterion=k,primary=self.primary,comparison={},root="a",version=1,locked=self.now(0))
        target = dict(self.t["protocol"],kind="revision",id="r1",sha256=v.digest([cite]))
        d = dict(kind="revision_adopted",by="researcher",target=target)
        def revised(value):
            return v.revise([cite],[item],self.now(15),{"main":{"estimate":2}},adopt=value,target=target)
        self.assertTrue(revised(d)["adopted"])
        self.assertFalse(revised(dict(d,target=self.t["protocol"]))["adopted"])

    def test_unverified_domain(self):
        self.assertEqual(self.context(complete=False),"unverified")
        self.assertEqual(self.context(domain=None),"unverified")

    def test_all_gates_stop(self):
        self.plan["precision"]["mc_se_power"]=.001
        rows = [sim.verdict(row,self.plan,[sim.report(self.plan,row,i) for i in
                range(1,601 if row["expected"]["mode"]=="fails" else 401)],self.primary)
                for row in self.plan["scenarios"]]
        self.assertEqual([r["verdict"] for r in rows[:3]],["inconclusive"]*3)
        self.assertEqual(sim.overall(self.plan["scenarios"],[r["verdict"] for r in rows]),"inconclusive")

    def test_empty_summary_power(self):
        self.denied(self.lock(docs=self.edit("simulation_result",("scenarios",0,"power"),None)),"power")

    def test_wrong_ci(self):
        self.denied(self.lock(docs=self.edit("simulation_result",("cells",0,"ci",0),.1)),"cells ci")

    def test_no_launch_method(self):
        self.p.pop("launch")
        self.p.pop("received")
        self.denied(self.lock(),"launch")


    def generation(self,mutation,rule):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for file in ("generate.py","analyze.py","inflated.py"):
                shutil.copyfile(ROOT/file,root/file)
            script = root/"generate.py"
            source = script.read_text()
            script.write_text(source.replace("    validate_sources()", "    "+mutation+"\n    validate_sources()"))
            p = subprocess.run([sys.executable,"-I",script],text=True,capture_output=True)
            self.assertEqual(p.returncode,1)
            self.assertIn(rule,p.stderr)
            self.assertEqual(list(root.glob("*.json"))+list(root.glob("*.csv")),[])
            script.write_text(source)
            subprocess.run([sys.executable,"-I",script],check=True,capture_output=True)
            for f in root.iterdir():
                self.assertEqual(f.read_bytes(),(ROOT/f.name).read_bytes())

    def test_generation_actor(self):
        self.generation("""FILES["story.json"]=FILES["story.json"].replace(b'"by": "researcher"',b'"by": "assistant"',1)""",
                        "story.json events")

    def test_generation_missing_step(self):
        self.generation("""FILES["story.json"]=FILES["story.json"].replace(b'"op": "consume"',b'"op": "start"',1)""",
                        "story.json recovery")

    def test_generation_direction(self):
        self.generation("""FILES["twins.json"]=FILES["twins.json"].replace(b'"direction": -1',b'"direction": 1',1)""",
                        "twins.json")

    def test_gate(self):
        self.generation("""FILES["simulation.json"]=FILES["simulation.json"].replace(b'"gate": true',b'"gate": false',1)""",
                        "simulation.json")

    def test_duplicate(self):
        self.generation("""FILES["story.json"]=b'{"requests":[],'+FILES["story.json"][1:]""","duplicate key")

    def test_ref(self):
        self.generation("""FILES["story.json"]=FILES["story.json"].replace(b'"id": "protocol"',b'"id": "missing"')""","Ref")

    def test_cause(self):
        self.generation("""FILES["story.json"]=FILES["story.json"].replace(b'12:01:',b'11:01:')""","causal order")


if __name__=="__main__":
    import timing
    timing.main()
