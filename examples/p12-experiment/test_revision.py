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
        self.registry = contracts.fixture_registry(self.d,self.raw)
        self.t = self.d["story"]
        self.plan = self.d["simulation"]
        self.primary = self.d["analysis"]["primary"]
        self.rules = self.p["reveal"]
        self.submitted = [("blind","first")]
        self.ratio = self.d["power"]["ratio"]
        self.trial = self.d["trials"]
        self.variant = self.d["variants"]
        self.pred = self.d["design"]["predictions"]

    def edit(self,file,path,value,raw=None):
        name = file+".json"
        obj = changed(json.loads((raw or self.raw)[name]),path.split(".") if isinstance(path,str) else path,value)
        raw = rebind(raw or self.raw,name,encoded(obj))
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
        obj = json.loads(self.raw["snapshot.json"])
        obj.pop("source")
        raw = rebind(self.raw,"snapshot.json",encoded(obj))
        self.denied(self.lock(docs=(check.parse(raw),raw)),"source")

    def test_cells(self):
        self.assertTrue(self.lock()["allowed"])
        obj = json.loads(self.raw["alt_result.json"])
        obj.pop("cells")
        raw = rebind(self.raw,"alt_result.json",encoded(obj))
        self.denied(self.lock(docs=(check.parse(raw),raw)),"cells")

    def test_kind(self):
        obj = json.loads(self.raw["alt_result.json"])
        obj["scenarios"][0].pop("kind")
        raw = rebind(self.raw,"alt_result.json",encoded(obj))
        self.denied(self.lock(docs=(check.parse(raw),raw)),"kind")

    def test_decider(self):
        self.denied(self.lock(docs=self.edit("overlap","by","assistant")),"researcher")

    def case(self):
        case = v.binding_case(self.t["protocol"],self.p,self.t["requests"][0],v.digest(self.t["revision"]["result"]),
                              self.t["authorization"])
        case["registry"] = self.registry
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
        self.reauthorize(c,by="assistant")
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
        self.assertEqual(self.replay(seq)["phase"],"completed")
        seq[0]["by"]="assistant"
        with self.assertRaisesRegex(ValueError,"by identity"):
            self.replay(seq)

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
        return v.fold(self.p,self.t["events"] if events is None else events,self.registry)

    def show(self,minute=14,events=None,**args):
        state = self.replay(events)
        log = deepcopy(self.t["reveal_log"])
        if "submitted" in args:
            rows = args.pop("submitted")
            if not rows or rows[0][0]!="blind":
                log.pop(0)
            else:
                log[0]["seat"]=rows[0][1]
        for key in args.pop("sealed",[]):
            op = "round_opened" if key=="sealed_round" else "set_unsealed"
            log = [e for e in log if e["op"]!=op]
        if args.pop("changed",False):
            log.pop()
        return v.reveal_allowed(state,self.rules,self.now(minute),[dict(e,seq=i) for i,e in enumerate(log,1)],**args)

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
        if status=="fail":
            seq[-1].pop("report")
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
        self.t["events"][-1].pop("report")
        self.assertEqual(ok,v.wire(self.show()))

    def released(self,live=False):
        seq = self.t["events"]
        window = dict(self.t["recovery"]["consume"],live=live)
        window["events"] = [dict(e,arm="alt",at=seq[3]["at"]) for e in window["events"]]
        seq[-1].pop("report")
        seq[-1].update(op="release",window=window)
        return seq+[dict(seq=7,arm="alt",op="abandon",by="researcher",reason="cancel",at=seq[-1]["at"])]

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

    def judgment(self,alter=None,reports=None):
        k = dict(self.p["revision_criteria"][0],kind="judgment",test=None)
        protocol = self.t["protocol"]
        item = dict(criterion=k,primary=self.primary,comparison={},root=protocol["id"],
                    protocol=protocol,version=protocol["version"],locked=self.now(0))
        sha = v.criterion(item["root"],self.primary,{},k)
        cite = dict(id=k["id"],version=item["version"],criterion_sha256=sha)
        ref = dict(protocol,kind="criterion",id="/".join((protocol["id"],k["arm"],k["id"])),sha256=sha)
        decisions = [] if alter is None else [dict(kind="criterion_confirmed",target=alter(ref),by="researcher",value=True)]
        return v.revise([cite],[item],self.now(15),reports or {"main":{"estimate":2}},decisions)["kind"]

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
        self.assertTrue(self.adoption())
        self.assertFalse(self.adoption(by="assistant"))

    def adoption(self,by="researcher",value=True,cited=True,**change):
        """The target and the decision always agree. Only the record they name can differ."""
        k = self.p["revision_criteria"][0]
        item = dict(criterion=k,primary=self.primary,comparison={},root="a",version=1,locked=self.now(0),
                    protocol=self.t["protocol"])
        cites = [dict(id=k["id"],version=1,criterion_sha256=v.criterion("a",self.primary,{},k))] if cited else []
        target = dict(dict(self.t["protocol"],kind="revision",id="rev",sha256=v.digest(cites)),**change)
        d = dict(kind="revision_adopted",by=by,target=target,value=value)
        return v.revise(cites,[item],self.now(15),{"main":{"estimate":2}},target=target,adopt=d)["adopted"]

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
                if status=="done":
                    events[-1]["report"]=self.t["revision"]["result"]["main"]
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
        if not hasattr(self.__class__,"control"):
            self.__class__.control = v.twins(self.d["twins"])
        self.assertTrue(self.control["success_failure"])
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
        r = dict(estimate=1,se=1,level=check.decode("0.95"),df=1,ci=[0,2])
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
        return sim.distinguish(dict(self.trial["vector"],**edits),self.d,.05,.8)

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
            sim.cells(conditions,self.trial["vector"],self.d,.05,.8)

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
        self.reauthorize(c,purpose="explore")
        self.denied(v.confirmed(**c),"purpose")

    def test_auth_digest(self):
        c = self.case()
        c["authorization"]["sha256"]="0"*64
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
        sim.distinguish(vector,self.d,.05,.8)
        self.pred[0]["source"]=self.pred[2]["column"]
        with self.assertRaisesRegex(ValueError,"differs"):
            sim.distinguish(vector,self.d,.05,.8)

    def test_report_term(self):
        vector = self.trial["vector"]
        old = sim.distinguish(vector,self.d,.05,.8)
        self.pred[0]["report_term"]="custom"
        with self.assertRaisesRegex(ValueError,"terms"):
            sim.distinguish(vector,self.d,.05,.8)
        self.assertEqual(sim.distinguish(dict(vector,terms=["custom","second"]),self.d,.05,.8),old)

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
        seq[-1].pop("report")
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
        item = dict(criterion=k,primary=self.primary,comparison={},root="a",version=1,locked=self.now(0),
                    protocol=self.t["protocol"])
        target = dict(self.t["protocol"],kind="revision",id="r1",sha256=v.digest([cite]))
        d = dict(kind="revision_adopted",by="researcher",target=target,value=True)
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
        self.first_write("story","obj['events'][0]['by']='assistant'","story.json events")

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


    # Replayed without premises. These checks bind all outer references.
    def rerun(self,raw=None):
        return check.compute(raw or self.raw,False)

    def summary_change(self,index,**kw):
        rows = json.loads(self.raw["simulation_result.json"])["scenarios"]
        rows[index].update(kw)
        return self.edit("simulation_result","scenarios",rows)

    def test_zero_all_rejected(self):
        self.assertTrue(self.lock()["allowed"])
        self.denied(self.lock(docs=self.summary_change(0,power=1,mc_se=0)),"power")

    def test_invalid_share(self):
        self.denied(self.lock(docs=self.summary_change(1,reps=600,valid=400)),"valid")

    def test_five_cells_missing(self):
        self.denied(self.lock(docs=self.edit("simulation_result","cells",
                        json.loads(self.raw["simulation_result.json"])["cells"][:1])),"cells")

    def test_stop_contradiction(self):
        summary = self.d["simulation_result"]
        result,_ = sim.run_scenarios(self.plan,self.primary)
        sim.verify_summary(summary,result,self.plan,"simulation_result",self.d)
        result["zero"]["stop"]=summary["scenarios"][0]["stop"]="interrupted"
        with self.assertRaisesRegex(ValueError,"stop"):
            sim.verify_summary(summary,result,self.plan,"simulation_result",self.d)

    def binding_rule(self,file,path,value,rule):
        docs = self.edit(file,path,value)
        self.denied(self.lock(docs=docs),rule)
        with self.assertRaisesRegex(ValueError,rule):
            self.rerun(docs[1])

    def test_received_hashes(self):
        self.binding_rule("received","hashes",{},"received.json hashes")

    def test_units_hash(self):
        self.binding_rule("launch","hashes",{"assignment.csv":self.d["launch"]["hashes"]["assignment.csv"]},"launch.json hashes")

    def test_assignment_pointer(self):
        self.binding_rule("launch","assignment.file","units.csv","launch.json assignment.file")

    def test_partial_exploration(self):
        self.binding_rule("protocol","origin.exploration",[{"sha256":v.digest("run")}],"exploration")

    def test_extract_term_column(self):
        self.binding_rule("analysis","manifest.extract.estimate.term_field",2,"term_field")

    def test_extract_se_column(self):
        self.binding_rule("analysis","manifest.extract.estimate.se_field",2,"se_field")

    def test_extract_value_column(self):
        self.binding_rule("analysis","manifest.extract.estimate.estimate_field",3,"estimate_field")

    def test_overlap_after_lock(self):
        self.binding_rule("overlap","at",self.t["revision"]["shown"],"overlap.json")

    def test_domain_after_lock(self):
        self.binding_rule("domain_confirmed","at",self.t["revision"]["shown"],"domain_confirmed.json")

    def test_run_absent(self):
        c = self.case()
        c["settled"].pop("run")
        c["receipt"].pop("run")
        self.denied(v.confirmed(**dict(c,run=None)),"run")

    def test_blank_request(self):
        c = self.case()
        c["request"]["request_id"]=c["settled"]["request_id"]=c["manifest"]["confirm"]["request_id"]=""
        c["settled"]["request_sha256"]=v.digest(c["request"])
        c["receipt"]["confirm_sha256"]=v.digest(c["manifest"]["confirm"])
        self.denied(v.confirmed(**c),"request_id")

    def auth_variation(self,**change):
        c = self.case()
        self.reauthorize(c,**change)
        self.denied(v.confirmed(**c),"caps")

    def reauthorize(self,c,**change):
        auth = json.loads(self.raw["authorization.json"])
        auth.update(change)
        raw = rebind(self.raw,"authorization.json",encoded(auth))
        data = check.parse(raw)
        c["registry"] = contracts.fixture_registry(data,raw)
        ref = data["story"]["authorization"]
        c["authorization"]=c["settled"]["authorization"]=c["request"]["authorization"]=ref
        c["settled"]["request_sha256"]=v.digest(c["request"])

    def test_auth_empty_caps(self):
        self.auth_variation(caps={})

    def test_auth_expanded(self):
        self.auth_variation(caps=dict(self.p["caps"],attempts=2))

    def test_auth_version(self):
        c = self.case()
        c["authorization"]["version"]=11
        c["settled"]["request_sha256"]=v.digest(c["request"])
        self.denied(v.confirmed(**c),"version")

    def test_auth_order(self):
        self.order_only("authorization","authorization_retry")

    def test_before_lock(self):
        events = self.t["events"]
        events[0]["at"]=events[1]["at"]="2026-01-02T11:58:00Z"
        with self.assertRaisesRegex(ValueError,"locked"):
            self.replay(events)

    def test_dispatch_collision(self):
        seq = self.t["events"]
        seq[3]["request_id"]=seq[1].get("request_id","first")
        with self.assertRaisesRegex(ValueError,"request_conflict"):
            self.replay(seq)

    def test_repeat_auth(self):
        seq = self.t["retry"]
        for i in (6,7):
            seq[i]["authorization"]=self.t["authorization"]
        with self.assertRaisesRegex(ValueError,"attempts_exhausted"):
            self.replay(seq)

    def test_other_arm_request(self):
        self.t["requests"][2]["arm"] = "alt"
        self.denied(v.workflow(self.d,self.raw,{})["cost_retry"],"authorization_stale")

    def test_request_reason(self):
        first,_,last=self.t["requests"]
        last.update(request_id=first["request_id"],arm="alt")
        self.assertEqual(v.workflow(self.d,self.raw,{})["cost_retry"],dict(allowed=False,reasons=["request_conflict"]))

    def test_branch_slots(self):
        ledger = {}
        a=self.t["requests"][0]
        b=dict(a,request_id="different",arm="alt",authorization=dict(a["authorization"],id="authorization_alt"))
        self.assertEqual(v.allocate(ledger,a,1)["slot"],"main-1")
        self.assertEqual(v.allocate(ledger,b,2)["slot"],self.replay()["branches"]["alt"]["slot"])

    def test_live_null(self):
        self.assertEqual(self.recovery("consume",live=None)["state"],"unknown")

    def test_copy_live_null(self):
        self.assertEqual(self.recovery("copy",live=None)["charged"],1)

    def test_lock_non_boolean(self):
        with self.assertRaisesRegex(ValueError,"lock_free"):
            self.recovery("copy",lock_free=1)

    def test_readable_non_boolean(self):
        with self.assertRaisesRegex(ValueError,"readable"):
            self.recovery("copy",readable="yes")

    def test_consume_absent(self):
        self.t["recovery"]["consume"]["events"].pop()
        with self.assertRaisesRegex(ValueError,"consume"):
            v.workflow(self.d,self.raw,{})

    def test_receipt_cost_negative(self):
        self.t["recovery"]["receipt"]["events"][-1]["cost_actual"]=-1
        with self.assertRaisesRegex(ValueError,"cost_actual"):
            self.recovery("receipt")

    def test_unknown_release(self):
        with self.assertRaisesRegex(ValueError,"release evidence"):
            self.replay(self.released(None))

    def remove_proof(self,index,rule):
        if "reveal_log" in self.t:
            rows=self.t["reveal_log"]
            rows.pop(index)
            for i,e in enumerate(rows,1):
                e["seq"]=i
        else:
            self.t["rounds"]["submitted"]=[]
        with self.assertRaisesRegex(ValueError,rule):
            v.workflow(self.d,self.raw,{})

    def test_missing_submission(self):
        self.remove_proof(0,"required seats")

    def test_missing_open(self):
        self.remove_proof(1,"sealed_round")

    def test_missing_judgments(self):
        self.remove_proof(2,"judgments")

    def test_missing_labels(self):
        self.remove_proof(3,"labels")

    def test_missing_ack(self):
        self.remove_proof(4,"eligibility_changed")

    def failed_report(self,arm,index):
        event=self.t["events"][index]
        event["op"]="fail"
        if "report" in event:
            event.pop("report")
            self.t["revision"]["result"][arm]=None
        answer=v.workflow(self.d,self.raw,{})
        self.assertIsNone(answer["mechanical"][arm])
        if arm=="main":
            self.assertEqual(answer["original"],"undetermined")
        return answer

    def test_failure_main(self):
        self.failed_report("main",4)

    def test_failure_alt(self):
        self.failed_report("alt",5)

    def test_workflow_unsettled(self):
        self.t["events"].pop()
        with self.assertRaisesRegex(ValueError,"unsettled"):
            v.workflow(self.d,self.raw,{})

    def test_false_confirmation(self):
        k=dict(self.p["revision_criteria"][0],kind="judgment",test=None)
        sha=v.criterion("a",self.primary,{},k)
        item=dict(criterion=k,primary=self.primary,comparison={},root="a",protocol=self.t["protocol"],version=1,locked=self.now(0))
        ref=dict(self.t["protocol"],kind="criterion",id="protocol/main/k1",sha256=sha)
        cite=dict(version=1,id=k["id"],criterion_sha256=sha)
        negative=dict(kind="criterion_confirmed",target=ref,by="researcher",value=False)
        report={"main":{"estimate":2}}
        self.assertEqual(v.revise([cite],[item],self.now(15),report,[dict(negative,value=True)])["kind"],"criteria_met")
        self.assertEqual(v.revise([cite],[item],self.now(15),report,[negative])["kind"],"undetermined")

    def test_false_adoption(self):
        self.assertTrue(self.adoption())
        self.assertFalse(self.adoption(value=False))

    def test_partial_adoption(self):
        target=dict(kind="revision")
        d=dict(kind="revision_adopted",by="researcher",value=True,target=target)
        self.assertFalse(v.revise([],[],self.now(15),{},adopt=d,target=target)["adopted"])

    def test_judgment_workflow(self):
        self.p["revision_criteria"][0].update(kind="judgment",test=None)
        self.assertEqual(v.workflow(self.d,self.raw,{})["original"],"undetermined")

    def test_se_missing(self):
        self.p["revision_criteria"][1]["test"]["metric"]="se"
        answer=v.workflow(self.d,self.raw,{})
        self.assertIsNone(answer["mechanical"]["alt"])
        self.assertIn("se",str(answer))

    def test_no_domains(self):
        a=dict(identity="person",term="fast",outcome="y",keys=["X"],domain=None,snapshot=None)
        self.assertEqual(v.affected(a,a),"unverified")

    def test_domain_source_column(self):
        d,raw=self.edit("domain",("sources",0,"columns",0),"y")
        self.assertFalse(v.prior_samples(d)[0]["complete"])

    def test_confirmation_target(self):
        self.d["experiment"]["confirmation"]=self.d["experiment"]["decision"]
        with self.assertRaisesRegex(ValueError,"confirmation"):
            v.prior_samples(self.d)

    def test_contrast_identity(self):
        a=dict(identity="person",term="fast",outcome="y",keys=["X"],domain="p",snapshot="s",
               contrast=dict(term="fast",weights=[1,-1]))
        b=dict(a,keys=["Y"],contrast=dict(term="fast",weights=[-1,1]))
        self.assertEqual(v.affected(a,b),"new")

    def test_status_only(self):
        self.t["peek"]["scope"]="status"
        self.assertEqual(v.workflow(self.d,self.raw,{})["peek"],"已知執行狀態，未見估計")

    def test_unknown_corrector(self):
        self.t["correction"]["viewed_by"]=["other"]
        with self.assertRaisesRegex(ValueError,"viewed_by"):
            v.workflow(self.d,self.raw,{})

    def test_notify_minus_one(self):
        self.leak("notification","now",659)

    def inject_internal(self,channel,condition,rule):
        original=v.public_view
        def altered(row,now,*args):
            view=original(row,now,*args)
            if args[-1]==channel and condition(row,now):
                view["surface"]="slot_ended" if channel=="notification" else "red"
            return view
        with patch.object(v,"public_view",altered),self.assertRaisesRegex(ValueError,rule):
            v.twins(self.d["twins"])

    def test_failure_notice_658(self):
        self.inject_internal("notification",lambda r,n:n==658 and r.get("outcome")=="failed","notification.*failed.*658")

    def test_failure_with_time(self):
        self.inject_internal("color",lambda r,n:r.get("outcome")=="failed" and "elapsed" in r,"color")

    def test_count_bytes(self):
        original = v.public_view
        def altered(row,now,*args):
            view = original(row,now,*args)
            if args[-1]=="count" and row["outcome"]=="failed" and now==658:
                view["surface"] = float(view["surface"])
            return view
        with patch.object(v,"public_view",altered), self.assertRaisesRegex(ValueError,"count.*658"):
            v.twins(self.d["twins"])

    def test_prefix_visible(self):
        original=v.public_events
        def altered(events,*args):
            out=original(events,*args)
            if events[-1]["at"]<660 and any(e["protected"] for e in events):
                out.append([99,"finished",599])
            return out
        with patch.object(v,"public_events",altered),self.assertRaisesRegex(ValueError,"public"):
            v.twins(self.d["twins"])

    def test_prefix_400(self):
        self.assertEqual(self.stats(precision=.01109,n=400)["verdict"],"inconclusive")

    def test_prefix_401(self):
        self.assertEqual(self.stats(precision=.01109,n=401)["verdict"],"inconclusive")

    def test_prefix_600(self):
        self.assertEqual(self.stats(precision=.01109,n=600)["stop"],"precision")

    def test_prefix_800(self):
        with self.assertRaisesRegex(ValueError,"停止後追加"):
            self.stats(precision=.01109,n=800)

    def test_append_bad(self):
        row=self.plan["scenarios"][3]
        reports=[dict(error=row["expected"]["class"])]*600
        self.assertEqual(sim.verdict(row,self.plan,reports)["verdict"],"pass")
        with self.assertRaisesRegex(ValueError,"停止後追加"):
            sim.verdict(row,self.plan,reports+[dict(error="other")]*200)

    def test_missing_ci(self):
        self.assertFalse(sim.valid(dict(estimate=2,se=1,level=.95,df="normal"),.95))

    def test_null_min_share(self):
        self.denied(self.lock(docs=self.edit("simulation",("scenarios",3,"expected","min_share"),None)),"min_share")

    def observing(self,predictions):
        return dict(self.d,design=dict(self.d["design"],predictions=predictions))

    def duplicate_proof(self,**change):
        r=self.pred
        r[0].update(change)
        r[0]["expected"]=r[1]["expected"]
        vector=dict(self.trial["vector"],terms=[r[1]["report_term"]],reports=[[1,400]])
        for observations in (r,r[::-1]):
            self.assertFalse(design.distinguish(observations,True,True)["distinguishable"])
            with self.assertRaisesRegex(ValueError,"independent"):
                sim.distinguish(vector,self.observing(observations),.05,.8)

    def test_group_item(self):
        self.duplicate_proof(item=self.pred[1]["item"])

    def test_group_column(self):
        self.duplicate_proof(column=self.pred[1]["column"])

    def test_group_values(self):
        self.pred[1]["values"]=[0,1]
        self.duplicate_proof(values=[0,1])

    def test_group_transform(self):
        self.duplicate_proof(source=self.pred[1]["column"])

    def test_group_order(self):
        row=dict(self.pred[0],observation="zcopy",report_term="zcopy",source=self.pred[0]["column"])
        rows=self.pred+[row]
        def evaluate(r):
            return sim.distinguish(self.trial["vector"],self.observing(r),.05,.8)
        self.assertEqual(evaluate(rows),evaluate(rows[::-1]))

    def test_power_low(self):
        with self.assertRaisesRegex(ValueError,"power.json power"):
            design.power(dict(self.ratio,power=.01))

    def test_power_equal_two(self):
        with self.assertRaisesRegex(ValueError,"power.json power"):
            design.power(dict(self.ratio,power=.025,sides=2))

    def test_power_low_one(self):
        with self.assertRaisesRegex(ValueError,"power.json power"):
            design.power(dict(self.ratio,power=.04,sides=1))

    def test_power_equal_one(self):
        with self.assertRaisesRegex(ValueError,"power.json power"):
            design.power(dict(self.ratio,power=.05,sides=1))

    def test_draw_order(self):
        m=self.submit()
        expected=design.population(self.d,m)
        m["imputations"].reverse()
        self.assertEqual(design.population(self.d,m),expected)

    def test_complete_extras(self):
        m=check.estimate(self.d["formal.csv"],self.d["assignment.csv"],self.d["units.csv"])
        with self.assertRaisesRegex(ValueError,"imputations.csv"):
            design.population(self.d,dict(population=m["population"],imputations=[dict(observe_unit="T99",draw=1,value=7)]))

    def test_impute_old_result(self):
        with self.assertRaisesRegex(ValueError,"main_report.json n"):
            self.rerun(self.edit("analysis","missing","impute")[1])

    def test_exposure_after_reveal(self):
        raw=rebind(self.raw,"received.csv",self.raw["received.csv"].replace(b"2026-01-01T12:00:00Z",b"2026-01-02T12:15:00Z",1))
        with self.assertRaisesRegex(ValueError,"received.csv.*at"):
            self.rerun(raw)

    def first_write(self,file,mutation,rule):
        self.generation("obj=json.loads(FILES['%s.json']); %s; FILES['%s.json']=(json.dumps(obj,ensure_ascii=False,indent=2)+'\\n').encode()"%(file,mutation,file),rule)

    def test_generation_alt_time(self):
        self.first_write("story","obj['events'][3]['at']='2026-01-02T12:04:00Z'","publish_at")

    def test_generation_retry_time(self):
        self.first_write("story","obj['retry'][1]['at']='2026-01-02T12:02:00Z'","publish_at")

    def test_generation_reason(self):
        self.first_write("story","obj['abandon'][2].pop('reason')","reason")

    def test_generation_recovery_time(self):
        self.first_write("story","obj['recovery']['consume']['events'][0]['at']='2026-01-02T12:02:00Z'","recovery")

    def test_generation_revealer(self):
        self.first_write("story","obj['order'][1]['by']='assistant'","order")

    def test_generation_outcomes(self):
        self.first_write("twins","obj['statuses'][0]=obj['statuses'][1]","statuses")

    def test_generation_status_order(self):
        self.first_write("story","obj['operations']['status'].reverse()","status")

    def test_null_lock(self):
        self.assertEqual(self.recovery("consume",lock_free=None)["state"],"unknown")

    def test_null_readable(self):
        self.assertEqual(self.recovery("consume",readable=None)["state"],"unknown")

    def test_blank_job(self):
        c=self.case()
        c["settled"]["job"]=c["receipt"]["job"]=" "
        self.denied(v.confirmed(**c),"job")

    def test_summary_invalid(self):
        result,_=sim.run_scenarios(self.plan,self.primary)
        result["known"].update(executed=600,invalid=200)
        summary=self.d["simulation_result"]
        summary["scenarios"][1]["reps"]=600
        with self.assertRaisesRegex(ValueError,"invalid"):
            sim.verify_summary(summary,result,self.plan,"simulation_result",self.d)

    def test_summary_nominal(self):
        result,_=sim.run_scenarios(self.plan,self.primary)
        result["zero"].update(rate=1.0,mc_se=0.0,ci=sim.interval(400,400))
        summary=self.d["simulation_result"]
        summary["scenarios"][0].update(power=1.0,mc_se=0.0)
        with self.assertRaisesRegex(ValueError,"power"):
            sim.verify_summary(summary,result,self.plan,"simulation_result",self.d)

    def test_bad_share(self):
        summary=self.d["simulation_result"]
        result,_=sim.run_scenarios(self.plan,self.primary)
        result["bad"].update(share=.9,ci=sim.interval(540,600))
        with self.assertRaisesRegex(ValueError,"min_share"):
            sim.verify_summary(summary,result,self.plan,"simulation_result",self.d)

    def test_legal_pay(self):
        self.assertEqual(self.rerun(),self.rerun(self.edit("pay","amount_micros",200)[1]))

    def test_legal_reason(self):
        self.assertEqual(self.rerun(),self.rerun(self.edit("pay","reason","另一筆預算說明")[1]))

    def test_ci_reversed(self):
        self.assertFalse(sim.valid(dict(estimate=1,se=1,level=.95,df=5,ci=[3,0]),.95))


    def test_cells_without_evidence(self):
        results,_=sim.run_scenarios(self.plan,self.primary)
        summary=self.d["simulation_result"]
        with self.assertRaisesRegex(ValueError,"cells"):
            sim.verify_summary(dict(summary,cells=summary["cells"][:1]),results,self.plan,"simulation_result")

    def test_partial_summary_cells(self):
        summary=self.d["simulation_result"]
        results,_=sim.run_scenarios(self.plan,self.primary)
        sim.verify_summary(summary,results,self.plan,"simulation_result",self.d)
        with self.assertRaisesRegex(ValueError,"cells"):
            sim.verify_summary(dict(summary,cells=summary["cells"][:1]),results,self.plan,"simulation_result",self.d)

    def test_lock_interrupted(self):
        self.denied(self.lock(docs=self.summary_change(0,stop="interrupted")),"stop")

    def test_cap_contradiction(self):
        results,_=sim.run_scenarios(self.plan,self.primary)
        results["known"]["stop"]="cap"
        self.d["simulation_result"]["scenarios"][1]["stop"]="cap"
        with self.assertRaisesRegex(ValueError,"stop"):
            sim.verify_summary(self.d["simulation_result"],results,self.plan,"simulation_result",self.d)

    def test_status_observer(self):
        self.t["exposures"][0]["identity"]="outsider"
        self.t["peek"]["scope"]="status"
        with self.assertRaisesRegex(ValueError,"exposures.*identity"):
            v.workflow(self.d,self.raw,{})

    def test_payment_above_limit(self):
        with self.assertRaisesRegex(ValueError,"budget"):
            self.rerun(self.edit("pay","amount_micros",241)[1])

    def test_exposure_after_ack(self):
        log=self.t["exposures"]
        log[-1]["at"]="2026-01-02T12:13:00Z"
        self.t["reveal_log"][-1]["eligibility_sha256"]=v.digest(log)
        with self.assertRaisesRegex(ValueError,"eligibility_changed"):
            v.workflow(self.d,self.raw,{})

    def test_sealed_overlap(self):
        self.assertTrue(self.show()["allowed"])
        self.d["sealed_sets"]["sets"][-1]["items"]=["T01-2"]
        self.denied(self.show(),"elsewhere")

    def test_alt_fabricated_se(self):
        with self.assertRaisesRegex(ValueError,"synthetic estimate only"):
            self.rerun(self.edit("alt_report","se",1)[1])

    def test_bad_fixed_count(self):
        for key in ("simulation_result","alt_result"):
            summary=self.d[key]
            plan=self.d[summary["plan"]["id"]]
            results,_=sim.run_scenarios(plan,self.d[summary["analysis"]["id"]]["primary"])
            self.assertEqual(results["bad"]["valid"],0)
            sim.verify_summary(summary,results,plan,key,self.d)
        self.assertTrue(self.lock()["allowed"])

    def test_fixed_share_lock(self):
        original=sim.report
        def wrong(plan,row,i,*args):
            if row["kind"]=="low_quality" and i<=60:
                return dict(error="other")
            return original(plan,row,i,*args)
        with patch.object(sim,"report",wrong):
            self.denied(self.lock(),"bad")

    def test_assignment_rename(self):
        launch=json.loads(self.raw["launch.json"])
        launch["assignment"]["file"]="allocation.csv"
        launch["hashes"]["allocation.csv"]=launch["hashes"].pop("assignment.csv")
        raw=rebind(self.raw,"launch.json",encoded(launch))
        raw["allocation.csv"]=raw.pop("assignment.csv")
        self.assertTrue(self.lock(docs=(check.parse(raw),raw))["allowed"])
        self.assertEqual(self.rerun(raw),self.rerun())

    def test_auth_retry_order(self):
        self.order_only("authorization_retry","authorization")

    def order_only(self,key,other):
        name=key+".json"
        doc=dict(reversed(list(json.loads(self.raw[name]).items())))
        raw=rebind(self.raw,name,encoded(doc))
        from test_census import check_siblings
        check_siblings(raw,name)
        self.assertEqual(raw[other+".json"],self.raw[other+".json"])
        def refs(source):
            matching=[]
            json.loads(source["story.json"],object_hook=lambda x:matching.append(x) or x if x.get("id")==other else x)
            return encoded(matching)
        self.assertNotEqual(refs(raw),encoded([]))
        self.assertEqual(refs(raw),refs(self.raw))
        self.assertEqual(self.rerun(raw),self.rerun())

    def test_global_hash_collision(self):
        from test_census import check_siblings
        raw=dict(self.raw)
        old=raw["authorization.json"]
        new=raw["authorization.json"]=encoded(dict(reversed(list(json.loads(old).items()))))
        raw["story.json"]=raw["story.json"].replace(v.digest(old).encode(),v.digest(new).encode())
        with self.assertRaisesRegex(AssertionError,"non-target reference.*authorization_retry"):
            check_siblings(raw,"authorization.json")

    def test_wrong_authority_arm(self):
        seq=self.t["events"]
        seq[0]["authorization"]=seq[2]["authorization"]
        with self.assertRaisesRegex(ValueError,"arm"):
            self.replay(seq)

    def test_unknown_authority(self):
        self.t["events"][0]["authorization"]["id"]="unknown"
        with self.assertRaisesRegex(ValueError,"missing target"):
            self.replay()

    def test_unrebound_authority(self):
        raw=dict(self.raw)
        raw["authorization.json"]=encoded(dict(json.loads(raw["authorization.json"]),caps={}))
        with self.assertRaisesRegex(ValueError,"authorization.sha256"):
            v.fold(self.p,self.t["events"],contracts.fixture_registry(check.parse(raw),raw))

    def test_retry_no_grant(self):
        seq=self.t["retry"][:6]+[dict(self.t["retry"][7],seq=7)]
        with self.assertRaisesRegex(ValueError,"not authorized"):
            self.replay(seq)

    def test_grants_separate(self):
        state=self.replay(self.t["retry"])
        rows=list(state["ledger"].values())
        self.assertEqual([r["authorization"]["id"] for r in rows],["authorization","authorization_retry"])
        self.assertEqual([r["receipt"]["slot"] for r in rows],["main-1","main-2"])
        self.assertEqual([r["state"] for r in rows],["settled","settled"])

    def test_bad_set(self):
        self.t["reveal_log"][3]["set"]="typo"
        with self.assertRaisesRegex(ValueError,"unknown set"):
            v.workflow(self.d,self.raw,{})

    def test_unrelated_set(self):
        self.t["reveal_log"][3]["set"]="elsewhere"
        with self.assertRaisesRegex(ValueError,"sealed_set labels"):
            v.workflow(self.d,self.raw,{})

    def test_alt_rebound(self):
        _,raw=self.edit("alt_report","estimate",2)
        self.assertTrue(self.rerun(raw)["protocol"]["mechanical"]["alt"])

    def test_alt_digest(self):
        raw=dict(self.raw)
        raw["alt_report.json"]=encoded(dict(json.loads(raw["alt_report.json"]),estimate=2))
        with self.assertRaisesRegex(ValueError,"sha256.*alt_report"):
            self.rerun(raw)

    def test_swap_reports(self):
        refs=self.t["revision"]["result"]
        refs["main"],refs["alt"]=refs["alt"],refs["main"]
        for e in self.t["events"][-2:]:
            e["report"]=refs[e["arm"]]
        with self.assertRaisesRegex(ValueError,"arm"):
            v.workflow(self.d,self.raw,{})

    def test_unsettled_report(self):
        state=self.replay(self.t["events"][:-1])
        self.assertFalse(state["branches"]["alt"]["settled"])
        refs=dict(self.t["revision"]["result"],alt=None)
        self.assertIsNone(v.reports_for(state,self.p,refs,self.registry)["alt"])

    def test_alt_revision_without_result(self):
        k=self.p["revision_criteria"][1]
        item=dict(criterion=k,primary=self.primary,comparison={},root="root",version=1,locked=self.now(0))
        cite=dict(version=1,id=k["id"],criterion_sha256=v.criterion("root",self.primary,{},k))
        self.assertEqual(v.revise([cite],[item],self.now(14),{"alt":None})["kind"],"undetermined")

    def test_report_on_failure(self):
        self.t["events"][-1]["op"]="fail"
        self.t["events"][-1].pop("report")
        with self.assertRaisesRegex(ValueError,"revision.result alt"):
            v.workflow(self.d,self.raw,{})

    def test_positive_one(self):
        self.assertGreater(design.power(dict(self.ratio,sides=1,power=.06))["reverse"]["detectable"],0)

    def test_positive_two(self):
        self.assertGreater(design.power(dict(self.ratio,sides=2,power=.03))["reverse"]["detectable"],0)

    def test_draw_duplicate(self):
        m=self.submit()
        m["imputations"][1]["draw"]=1
        with self.assertRaisesRegex(ValueError,"T02-2"):
            design.population(self.d,m)

    def test_draw_extra(self):
        m=self.submit()
        m["imputations"].append(dict(observe_unit="T99",draw=1,value=7))
        with self.assertRaisesRegex(ValueError,"T99"):
            design.population(self.d,m)

    def test_draw_value(self):
        m=self.submit()
        m["imputations"][0]["value"]+=1
        with self.assertRaisesRegex(ValueError,"T02-2"):
            design.population(self.d,m)

    def imputed_version(self,borrow,**report):
        raw=dict(self.raw)
        obj=json.loads(raw["analysis.json"])
        obj["missing"]="impute"
        obj["decl"]["base"]["sample"]="imputed"
        obj["decl"]["samples"]={"imputed":{"require":[]}}
        obj["manifest"]["spec"]["sample"]=obj["manifest"]["reference"]["spec"]["sample"]="imputed"
        raw["analysis_impute.json"]=encoded(obj)
        target=dict(self.p["arms"][0]["analysis"],id="analysis_impute",sha256=v.digest(raw["analysis_impute.json"]))
        for name in ["launch","simulation","simulation_result","protocol","authorization","authorization_retry"]:
            key=name+".json"
            doc=json.loads(raw[key])
            (doc["arms"][0] if name=="protocol" else doc)["analysis"]=target
            raw=rebind(raw,key,encoded(doc))
        if borrow:
            raw=rebind(raw,"main_report.json",encoded(dict(json.loads(raw["main_report.json"]),analysis=target,**report)))
        else:
            story=json.loads(raw["story.json"])
            story["revision"]["result"]["main"]=None
            for key in ("events","retry","abandon"):
                for e in story[key]:
                    if e["op"]=="done" and e["arm"]=="main":
                        e["report"]=None
            raw["story.json"]=encoded(story)
            self.assertEqual(self.raw["main_report.json"],raw["main_report.json"])
        self.assertEqual(self.raw["analysis.json"],raw["analysis.json"])
        from test_census import check_siblings
        check_siblings(raw,None)
        return raw

    def test_main_complete(self):
        answer=self.rerun()
        self.assertEqual(answer["population"]["main_analysis"],dict(missing="complete_case",included=23,imputed=[]))
        self.assertEqual(answer["protocol"]["original"],"criteria_met")

    def test_main_imputed(self):
        answer=self.rerun(self.imputed_version(False))
        self.assertEqual(answer["population"]["main_analysis"],dict(missing="impute",included=24,imputed=["T02-2"]))
        self.assertIsNone(answer["protocol"]["mechanical"]["main"])
        self.assertEqual(answer["protocol"]["original"],"undetermined")

    def test_main_borrowed(self):
        with self.assertRaisesRegex(ValueError,"main_report.json n 23 expected 24"):
            self.rerun(self.imputed_version(True))

    # Closing replay. Each method changes one record and rebinds every reference to it.
    def pilot_ref(self,field):
        self.binding_rule("experiment",field,self.d["experiment"]["pilot"],"experiment.json."+field+".kind mismatch")

    def test_page_launch(self):
        self.pilot_ref("launch")

    def test_page_received(self):
        self.pilot_ref("received")

    def test_page_alignment(self):
        self.pilot_ref("alignment")

    def test_page_decision(self):
        self.pilot_ref("decision")

    def test_page_other_decision(self):
        self.binding_rule("experiment","decision",self.d["experiment"]["confirmation"],"experiment.json decision differs")

    def test_page_action(self):
        _,raw = self.edit("experiment","decisions",[self.d["experiment"]["decision"]])
        with self.assertRaisesRegex(ValueError,"experiment.json decisions action"):
            self.rerun(raw)

    def partial_source(self,field):
        self.binding_rule("source",field,[{"sha256":"0"*64}],"source.json."+field+".0 fields")

    def test_source_batches(self):
        self.partial_source("batches")

    def test_source_schemas(self):
        self.partial_source("schemas")

    def test_source_products(self):
        self.partial_source("products")

    def test_source_joins(self):
        self.partial_source("joins")

    def test_omitted_pilot(self):
        result = contracts.lockable(dict(self.p,pilot_overlap=[]),self.registry,[])
        self.denied(result,"omit the sealed pilot")
        self.assertEqual(result["independence"],"unverified")

    def test_disjoint_pilot(self):
        _,raw = self.edit("pilot","keys",["T99-1"])
        docs = self.edit("protocol","pilot_overlap",[],raw)
        result = self.lock(docs=docs)
        self.assertEqual((result["allowed"],result["independence"]),(True,"new"))

    def receipt_request(self,rule,**change):
        c = self.case()
        c["receipt"].update(change)
        self.denied(v.confirmed(**c),rule)

    def test_receipt_no_request(self):
        c = self.case()
        del c["receipt"]["request_id"]
        self.denied(v.confirmed(**c),"request_id required")

    def test_receipt_blank_request(self):
        self.receipt_request("request_id required",request_id="")

    def test_receipt_other_request(self):
        self.receipt_request("receipt request_id mismatch",request_id="second")

    def test_verified_text(self):
        self.denied(v.confirmed(**dict(self.case(),verified="false")),"archive")

    def released_retry(self):
        seq = self.t["retry"]
        window = dict(self.t["recovery"]["consume"])
        window["events"] = [dict(e,at=seq[1]["at"]) for e in window["events"]]
        seq[2].update(op="release",window=window)
        return seq

    def test_released_same_request(self):
        seq = self.released_retry()
        for e in seq[6:8]:
            e["authorization"] = seq[0]["authorization"]
        for e in seq[7:9]:
            e["request_id"] = seq[1]["request_id"]
        with self.assertRaisesRegex(ValueError,"dispatch request_id already reserved"):
            self.replay(seq)

    def test_released_new_request(self):
        state = self.replay(self.released_retry())
        self.assertEqual([(r["state"],r["receipt"]["slot"]) for r in state["ledger"].values()],
                         [("released","main-1"),("settled","main-2")])

    def test_release_other_request(self):
        seq = self.released_retry()
        seq[2]["request_id"] = seq[8]["request_id"]
        with self.assertRaisesRegex(ValueError,"release request_id settlement"):
            self.replay(seq)

    def exchange_grants(self,key):
        story = json.loads(self.raw["story.json"])
        first,second = story["authorization"],story["retry"][6]["authorization"]
        for e in story[key]:
            if e["arm"]=="main" and "authorization" in e:
                e["authorization"] = second if e["authorization"]==first else first
        with self.assertRaisesRegex(ValueError,"first authorization is not story.json authorization"):
            self.replay(story[key])
        with self.assertRaisesRegex(ValueError,"first authorization is not story.json authorization"):
            self.rerun(dict(self.raw,**{"story.json":encoded(story)}))

    def test_exchanged_retry_grants(self):
        self.exchange_grants("retry")

    def test_exchanged_main_grant(self):
        self.exchange_grants("events")

    def test_exchanged_abandon_grant(self):
        self.exchange_grants("abandon")

    def viewed_at(self,time,**peek):
        """Move the first view, keep its acknowledgment bound to it, and rerun everything."""
        story = json.loads(self.raw["story.json"])
        story["exposures"][0]["at"] = "2026-01-02T12:"+time+"Z"
        story["peek"].update(peek)
        return self.rerun(rebind(self.raw,"story.json",encoded(story)))["protocol"]

    def test_view_before_dispatch(self):
        with self.assertRaisesRegex(ValueError,"main dispatch .*eligibility_changed"):
            self.viewed_at("00:30")

    def test_view_at_dispatch(self):
        with self.assertRaisesRegex(ValueError,"main dispatch .*eligibility_changed"):
            self.viewed_at("01:00")

    def test_view_after_dispatch(self):
        self.assertEqual(self.viewed_at("01:30"),self.rerun()["protocol"])

    def test_status_before_dispatch(self):
        self.assertEqual(self.viewed_at("00:30",scope="status")["stagger"],dict(phase="completed",attempts=2))

    def test_disjoint_before_dispatch(self):
        self.assertEqual(self.viewed_at("00:30",via="C")["stagger"],dict(phase="completed",attempts=2))

    def test_changed_no_reservation(self):
        ledger = {}
        self.denied(v.allocate(ledger,self.t["requests"][0],1,eligible=False),"eligibility_changed")
        self.assertEqual(ledger,{})

    def regrant(self,ref):
        """Authorize, view the result, authorize again and dispatch."""
        seq = self.t["events"][:2]
        self.t["exposures"][0]["at"] = "2026-01-02T12:00:30Z"
        again = dict(seq[0],seq=2,at="2026-01-02T12:00:40Z",authorization=ref)
        return self.replay([seq[0],again,dict(seq[1],seq=3,authorization=ref)])["branches"]["main"]

    def test_view_new_grant(self):
        branch = self.regrant(self.t["retry"][6]["authorization"])
        self.assertEqual((branch["state"],branch["slot"]),("running","main-1"))

    def test_view_same_grant(self):
        with self.assertRaisesRegex(ValueError,"authorize authorization_stale eligibility_changed"):
            self.regrant(self.t["authorization"])

    def spent(self,name,value,rule):
        _,raw = self.edit("story",("recovery",name,"events",3 if name=="dead" else 4,"cost_actual"),value)
        with self.assertRaisesRegex(ValueError,rule):
            self.rerun(raw)

    def test_start_cost(self):
        self.spent("dead",-1,"cost_actual requires receipt")

    def test_start_cost_fraction(self):
        self.spent("dead",1.5,"cost_actual requires receipt")

    def test_receipt_cost_fraction(self):
        self.spent("receipt",1.5,"cost_actual nonnegative")

    def test_receipt_cost(self):
        window = self.t["recovery"]["receipt"]
        window["events"][-1]["cost_actual"] = 40
        self.assertEqual([v.recover(window,100)["cost"] for _ in range(2)],[40,40])
        self.assertEqual(self.recovery("dead")["cost"],100)

    def unsealed(self,item,labels):
        """Seal one unit as the labels set and choose whether the reveal log releases it."""
        _,raw = self.edit("sealed_sets",("sets",1,"items"),[item])
        story = json.loads(raw["story.json"])
        rows = [e for e in story["reveal_log"] if labels or e.get("set")!="labels"]
        story["reveal_log"] = [dict(e,seq=i) for i,e in enumerate(rows,1)]
        return self.rerun(dict(raw,**{"story.json":encoded(story)}))["protocol"]["original"]

    def test_sealed_same_case(self):
        with self.assertRaisesRegex(ValueError,"sealed_set labels"):
            self.unsealed("T04-2",False)

    def test_sealed_other_case(self):
        with self.assertRaisesRegex(ValueError,"sealed_set labels"):
            self.unsealed("t04-2",False)
        self.assertEqual(self.unsealed("t04-2",True),"criteria_met")

    def test_sealed_outside(self):
        self.assertEqual(self.unsealed("T99-1",False),"criteria_met")

    def test_sealed_unknown_domain(self):
        self.assertTrue(self.show()["allowed"])
        self.d["domain"]["sources"][0]["columns"] = ["y"]
        self.denied(self.show(),"sealed_set elsewhere")

    def test_imputed_count(self):
        with self.assertRaisesRegex(ValueError,"main_report.json basis real_run was never executed"):
            self.rerun(self.imputed_version(True,n=24))

    def test_imputed_synthetic(self):
        with self.assertRaisesRegex(ValueError,"main_report.json basis synthetic"):
            self.rerun(self.imputed_version(True,basis="synthetic",se=None,ci_low=None,ci_high=None,n=None))

    def real_alt(self,raw,n,rule):
        report = dict(json.loads(raw["alt_report.json"]),basis="real_run",estimate=2,se=1,ci_low=0,ci_high=4,n=n)
        with self.assertRaisesRegex(ValueError,"alt_report.json "+rule):
            self.rerun(rebind(raw,"alt_report.json",encoded(report)))

    def test_alt_borrowed_count(self):
        self.real_alt(self.imputed_version(False),24,"n 24 expected 23")

    def test_alt_real_run(self):
        self.real_alt(self.raw,23,"basis real_run was never executed")

    def test_judgment_no_report(self):
        self.assertEqual(self.judgment(lambda ref:ref),"criteria_met")
        self.assertEqual(self.judgment(lambda ref:ref,{"alt":{"estimate":2}}),"undetermined")

    def test_judgment_failed_arm(self):
        self.assertEqual(self.judgment(lambda ref:ref,{"main":None}),"undetermined")

    def refused_adoption(self,**change):
        self.assertTrue(self.adoption())
        self.assertFalse(self.adoption(**change))

    def test_adopt_no_study(self):
        self.refused_adoption(study=None)

    def test_adopt_other_study(self):
        self.refused_adoption(study=dict(id="other",synthetic=True))

    def test_adopt_other_content(self):
        self.refused_adoption(sha256=v.digest(["another revision"]))

    def test_adopt_uncited(self):
        self.refused_adoption(cited=False)

    def peeked(self,**change):
        story = json.loads(self.raw["story.json"])
        story["peek"].update(change)
        return self.rerun(rebind(self.raw,"story.json",encoded(story)))["protocol"]

    def test_status_keeps_wrong_version(self):
        answer = self.peeked(scope="status")
        self.assertEqual((answer["wrong_version"],answer["manual"],answer["B"]),("overlap","overlap","authorized"))

    def test_peek_disjoint(self):
        answer = self.peeked(via="C")
        self.assertEqual((answer["peek"],answer["wrong_version"],answer["manual"]),("new","overlap","overlap"))
        self.assertTrue(answer["completed"]["acknowledged"])

    def test_peek_same_data(self):
        self.assertEqual(self.peeked(via="B"),self.rerun()["protocol"])

    def test_comparison_only(self):
        self.assertEqual(self.context(snapshot="other",outcome="z"),"overlap")
        self.assertEqual(self.context(snapshot="other",outcome="z",term="slow"),"new")
        self.assertEqual(self.context(snapshot="other",outcome="z",keys=["T99-1"]),"new")

    def test_needless_acknowledgment(self):
        self.denied(self.show(changed=True),"eligibility_changed")
        self.t["peek"]["via"] = "C"
        self.t["external"]["outcome"] = "z"
        self.assertTrue(self.show(changed=True)["allowed"])

    def late_failure(self,channel):
        self.inject_internal(channel,lambda r,n:n==658 and r["outcome"]=="failed" and r["elapsed"]==601,
                             channel+" failed elapsed 601 .*658")

    def test_late_failure_color(self):
        self.late_failure("color")

    def test_late_failure_notice(self):
        self.late_failure("notification")

    def altered_known(self,rule,**change):
        """Report and recomputation agree with each other, so only their own content can be wrong."""
        summary = self.d["simulation_result"]
        result,_ = sim.run_scenarios(self.plan,self.primary)
        sim.verify_summary(summary,result,self.plan,"simulation_result",self.d)
        result["known"].update(change)
        summary["scenarios"][1].update(reps=result["known"]["executed"],valid=result["known"]["valid"])
        with self.assertRaisesRegex(ValueError,"simulation_result.json known "+rule):
            sim.verify_summary(summary,result,self.plan,"simulation_result",self.d)

    def test_summary_early_stop(self):
        self.altered_known("stop precision at 200",executed=200,valid=200)

    def test_summary_coverage(self):
        self.altered_known("coverage bias",coverage=0)

    def test_summary_bias(self):
        self.altered_known("coverage bias",bias=100,bias_se=0)

    def test_negative_min_valid(self):
        self.binding_rule("simulation","precision.min_valid",-1,"simulation.json min_valid domain")

    def test_boolean_min_valid(self):
        self.binding_rule("simulation","precision.min_valid",True,"simulation.json min_valid domain")

    def test_no_teams(self):
        self.binding_rule("simulation","generator.params.teams",0,"simulation.json teams domain")

    def test_empty_precision(self):
        self.binding_rule("alt_plan","precision.mc_se_power",None,"alt_plan.json mc_se_power domain")

    def test_fixed_min_valid(self):
        self.plan["precision"]["min_valid"] = 800
        row,right = self.plan["scenarios"][3],dict(error="low_quality")
        self.assertEqual(sim.verdict(row,self.plan,[right]*600)["verdict"],"pass")
        self.assertEqual(sim.verdict(row,self.plan,[dict(error="other")]*600)["verdict"],"fail")

    def mediators(self,value):
        self.assertEqual(self.vector()["right"],360)
        summary = self.d["simulation_result"]
        result,_ = sim.run_scenarios(self.plan,self.primary)
        self.d["skill"]["mediator"] = value
        self.assertFalse(design.evaluate(self.d)["unique"]["distinguishable"])
        for call in (self.vector,lambda:sim.verify_summary(summary,result,self.plan,"simulation_result",self.d)):
            with self.assertRaisesRegex(ValueError,"design.json independent"):
                call()

    def test_mediator_repeated(self):
        self.mediators("warmth")

    def test_mediator_missing(self):
        self.mediators(None)

    def test_rate_needs_manipulation(self):
        self.assertEqual(self.vector()["right"],360)
        for f in self.d["design"]["factors"]:
            f["kind"] = "measured"
        with self.assertRaisesRegex(ValueError,"design.json independent"):
            self.vector()

    def barely_powered(self,sides,limit):
        def solve(text):
            return design.power(dict(self.ratio,sides=sides,power=check.number(text),budget=650))["reverse"]
        for text in (limit,limit[:-1]+str(int(limit[-1])-1)+"9"):
            with self.assertRaisesRegex(ValueError,"power.json power"):
                solve(text)
        found = [solve(limit+tail) for tail in ("00000000000001","0000000000000001","000001","01")]
        for row in found:
            self.assertEqual((row["q"],row["recruit"],row["cost"]),(10,[10,20],650))
        gaps = [found[1]["detectable"],found[0]["detectable"],found[2]["detectable"],found[3]["detectable"]]
        self.assertGreater(gaps[0],0)
        self.assertEqual(gaps,sorted(gaps))

    def test_power_above_one(self):
        self.barely_powered(1,"0.05")

    def test_power_above_two(self):
        self.barely_powered(2,"0.025")

    def test_generation_late_peek(self):
        self.first_write("story","obj['operations']['late_peek'].reverse()","late_peek")

    def test_generation_seat(self):
        self.first_write("story","obj['reveal_log'][0]['seat']='second'","required seats")

    def test_generation_set(self):
        self.first_write("story","obj['reveal_log'][3]['set']='elsewhere'","sealed_sets")

    def test_generation_grant(self):
        self.first_write("story","[obj['retry'][i].update(authorization=obj['retry'][0]['authorization']) for i in (6,7)]",
                         "retry authorization attempts")

    def test_generation_request(self):
        self.first_write("story","[obj['retry'][i].update(request_id=obj['retry'][1]['request_id']) for i in (7,8)]",
                         "retry request_id reused")

    def test_generation_copy_arm(self):
        self.first_write("story","obj['recovery']['copy']['events'][-1].update(arm='alt')","recovery copy")


if __name__=="__main__":
    import timing
    timing.main()
