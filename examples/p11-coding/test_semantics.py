"""Synthetic inputs only. Direct calls bypass the scenario premise table.
reject = invalid input, change = legal variant, same = equivalent variant.
"""
from copy import deepcopy
from decimal import Decimal
from pathlib import Path
import json
import sys
import unittest

ROOT=Path(__file__).resolve().parent
sys.dont_write_bytecode=True
sys.path.insert(0,str(ROOT))
import check
import sampling
from report import tests


def read(name):
    return json.loads((ROOT/(name+".json")).read_bytes())


class PublicFrame(unittest.TestCase):
    def setUp(self):
        self.doc=read("sample")
        self.private=read("protected/draws")
        self.held=self.private["draws"][0]["items"]
        check.public_sample(self.doc)
        check.verify_draws(self.doc,self.private)

    def reject(self,path):
        with self.assertRaisesRegex(check.Invalid,"sample.json.*"+path):
            check.public_sample(self.doc)

    def test_reject_stratum_items(self):
        self.doc["strata"][0]["items"]=self.held
        self.reject("strata.*items")

    def test_reject_account_list(self):
        self.doc["accounts"]["a"]=self.held
        self.reject("accounts.a")

    def test_reject_joined_account(self):
        self.doc["accounts"]["a"]=",".join(self.held)
        check.public_sample(self.doc)
        with self.assertRaisesRegex(check.Invalid,"sample.json.*accounts.a.*private"):
            check.verify_draws(self.doc,self.private)

    def test_reject_hidden_key(self):
        self.doc["accounts"][self.held[0]]="i"
        check.public_sample(self.doc)
        with self.assertRaisesRegex(check.Invalid,"sample.json.*accounts.*private"):
            check.verify_draws(self.doc,self.private)

    def test_reject_seed_type(self):
        self.doc["seed"]=False
        self.reject("seed")

    def test_reject_random_n_type(self):
        self.doc["random_n"]=4.0
        self.reject("random_n")

    def test_reject_stratum_count(self):
        self.doc["strata"][0]["n"]="1"
        self.reject("strata.*n")

    def test_reject_translation(self):
        self.doc["translations"]["j"]="missing"
        self.reject("translations")

    def test_reject_duplicate_member(self):
        self.doc["strata"][0]["members"].append("b")
        self.reject("members")

    def test_reject_bool_zero(self):
        self.doc["zero"][1]=False
        self.reject("zero")

    def test_reject_missing_field(self):
        del self.doc["strata"][0]["n"]
        self.reject("strata.*n")


class Adoption(unittest.TestCase):
    def setUp(self):
        self.d=read("rules")
        self.first=self.d["manual"][0]["dataset"]
        self.rule=dict(mode="rule",scope=dict(dataset=self.first),ruleset=self.d["ruleset"])
        self.lock=dict(item="m3",dataset=self.first)
        self.assertEqual(check.rules(self.d)["accepted"],self.d["manual"])

    def test_same_manual_hit(self):
        self.d["comments"]["m1"]="補"
        self.assertEqual(check.revise(self.d,self.d["accept"])["accepted"],self.d["manual"])

    def test_reject_manual_conflict(self):
        self.d["comments"]["m1"]="補好"
        with self.assertRaisesRegex(check.Invalid,"rules.json.*m1.*conflict"):
            check.rules(self.d)

    def test_reject_manual_miss(self):
        self.d["comments"]["m1"]="無"
        with self.assertRaisesRegex(check.Invalid,"rules.json.*m1.*no_match"):
            check.revise(self.d,self.d["accept"])

    def locked(self,text):
        self.d["comments"]["m3"]=text
        result=check.revise(self.d,self.d["accept"])
        self.assertNotIn(self.lock,result["accepted"])
        return result["conflicts"]

    def test_same_locked_hit(self):
        self.assertEqual(self.locked("補"),[self.d["locked"]])

    def test_change_locked_conflict(self):
        self.assertEqual(self.locked("補好"),[dict(self.d["locked"],labels=self.d["exclusive"])])

    def test_change_locked_miss(self):
        self.assertEqual(self.locked("無"),[])

    def test_reject_locked_metadata(self):
        self.d["manual"].append(self.d["locked"])
        self.d["accept"]["items"].append(self.d["locked"])
        with self.assertRaisesRegex(check.Invalid,"rules.json.manual.*fields"):
            check.revise(self.d,self.d["accept"])

    def test_reject_locked_target(self):
        self.d["manual"].append(self.lock)
        self.d["accept"]["items"].append(self.lock)
        with self.assertRaisesRegex(check.Invalid,"rules.json.*m3.*locked"):
            check.revise(self.d,self.d["accept"])

    def test_reject_extra_accept_field(self):
        self.d["accept"]["items"][0]["by"]="researcher"
        with self.assertRaisesRegex(check.Invalid,"rules.json.accept.items.*fields"):
            check.revise(self.d,self.d["accept"])

    def later(self,text):
        self.d["comments"]["new"]=text
        self.d["later"][0]["dataset"]=self.first
        return check.revise(self.d,self.rule)

    def test_change_later_hit(self):
        self.assertEqual(self.later("補")["next_batch"],self.d["later"])

    def test_change_later_conflict(self):
        result=self.later("補好")
        self.assertEqual(result["next_batch"],[])
        self.assertIn(dict(self.d["later"][0],labels=self.d["exclusive"]),result["conflicts"])

    def test_change_later_miss(self):
        result=self.later("無")
        self.assertEqual(result["next_batch"],[])
        self.assertEqual(result["conflicts"],[self.d["locked"]])

    def test_same_other_dataset(self):
        self.d["later"][0]["item"]="m3"
        self.assertEqual(check.revise(self.d,self.rule)["next_batch"],[])

    def test_change_correction(self):
        self.d["corrections"]["jia"]="accept_correction"
        self.assertEqual(check.corrections(self.d)["corrected"],["jia","yi"])


class FormalEvents(unittest.TestCase):
    def setUp(self):
        self.d=read("journal")
        a=self.d["attempts"]
        self.ops=[a[0],a[2],a[7]]
        self.events,_=check.simulate(self.ops,self.d)
        self.assertEqual(check.fold(self.events,self.d)[0]["1"]["v"]["seq"],3)

    def reject(self,field):
        with self.subTest(layer="formal"), self.assertRaisesRegex(check.Invalid,"journal.json.*"+field):
            check.fold(self.events,self.d)
        with self.subTest(layer="request"), self.assertRaisesRegex(check.Invalid,"journal.json.*"+field):
            check.simulate(self.ops,self.d)

    def test_reject_repeat_return(self):
        self.ops[2]=dict(self.ops[1],request_id="again",prev=2)
        self.events[2]=dict(self.events[1],request_id="again",prev=2,seq=3)
        self.reject("returned.*judge_first")

    def test_reject_missing_judged_prev(self):
        del self.ops[0]["prev"],self.events[0]["prev"]
        self.reject("prev")

    def test_reject_missing_returned_prev(self):
        del self.ops[1]["prev"],self.events[1]["prev"]
        self.reject("prev")

    def test_reject_wrong_set(self):
        self.ops[0]["set"]=self.events[0]["set"]="other"
        self.reject("set")

    def bad_child(self,key,value):
        self.ops[2]["items"][0][key]=value
        self.events[2]["events"][0][key]=value
        self.reject(key)

    def test_reject_child_author(self):
        self.bad_child("by","assistant")

    def test_reject_child_time(self):
        self.bad_child("at",self.ops[0]["at"])

    def test_reject_child_seq(self):
        self.bad_child("seq",3)

    def test_reject_child_set(self):
        self.bad_child("set",None)

    def test_reject_child_request(self):
        self.bad_child("request_id","q7")

    def test_reject_batch_partial_write(self):
        retry=dict(deepcopy(self.ops[-1]),request_id="retry",delivery="normal")
        retry["items"][0]["prev"]=3
        rows,results=check.simulate(self.ops+[retry],self.d)
        self.assertEqual(len(rows),3)
        self.assertEqual(results[-1]["latest"],[dict(item="w",definition=1,seq=3)])

    def test_reject_batch_extra(self):
        self.events[-1]["prev"]=0
        with self.assertRaisesRegex(check.Invalid,"journal.json.*prev"):
            check.fold(self.events,self.d)

    def test_change_all_conflicts(self):
        retry=dict(deepcopy(self.ops[-1]),request_id="retry",delivery="normal")
        rows,results=check.simulate(self.ops+[retry],self.d)
        self.assertEqual(rows,self.events)
        self.assertEqual(results[-1]["outcome"],"conflict")
        self.assertEqual(results[-1]["latest"],[dict(item=k,definition=1,seq=3) for k in "vw"])

    def test_reject_stale_batch_event(self):
        self.events.append(dict(self.events[-1],request_id="retry",seq=4))
        with self.assertRaisesRegex(check.Invalid,"journal.json.*prev.*v.*w"):
            check.fold(self.events,self.d)

    def test_change_single_conflict(self):
        result=check.journal(dict(self.d,attempts=self.d["attempts"][:2]))
        self.assertEqual(result["requests"][-1]["latest"],[dict(item="u",definition=1,seq=1)])


class Evidence(unittest.TestCase):
    def setUp(self):
        self.d=read("labels")
        self.assertEqual(check.t02(self.d)["timeline"],["persisting","resolved"])

    def test_reject_truncated_negation(self):
        self.d["captures"]["c2"]="還沒修好"
        self.d["timeline"][1]["basis"]=dict(span=[2,4],quote="修好")
        with self.assertRaisesRegex(check.Invalid,"labels.json.timeline.*quote.*complete"):
            check.t02(self.d)

    def test_reject_truncated_question(self):
        self.d["captures"]["c2"]="修好了嗎？還沒。"
        with self.assertRaisesRegex(check.Invalid,"labels.json.timeline.*quote.*complete"):
            check.t02(self.d)

    def test_change_complete_capture(self):
        self.d["captures"]["c2"]="還沒修好"
        self.d["timeline"][1].update(state="persisting",basis=dict(span=[0,4],quote="還沒修好"))
        self.assertEqual(check.t02(self.d)["timeline"],["persisting","persisting"])


class Chronology(unittest.TestCase):
    def setUp(self):
        self.data=check.documents(ROOT)
        self.doc=self.data["raw.json"]
        self.rows=self.doc["batches"]

    def swap(self,a,b):
        history=self.data["history/measurement-v1.json"]
        before=check.canonical(history)
        answer=check.raw(self.doc,self.data)
        ids=[r["id"] for r in self.rows]
        i,j=ids.index(a),ids.index(b)
        self.rows[i],self.rows[j]=self.rows[j],self.rows[i]
        result=check.raw(self.doc,self.data)
        self.assertEqual(result,answer)
        self.assertEqual((result["new_share"],result["latest_added"]),("1/4",["2"]))
        self.assertTrue(result["replay_equal"])
        self.assertEqual(check.canonical(history),before)

    def test_same_fail_late(self):
        self.swap("fail","late")

    def test_same_may_edit(self):
        self.swap("may","edit")

    def test_reject_frozen_after_cutoff(self):
        self.rows[0]["arrived_at"]="2025-06-01T00:00:00Z"
        with self.assertRaisesRegex(check.Invalid,"raw.json.*arrived_at"):
            check.raw(self.doc,self.data)


class Continuity(unittest.TestCase):
    def series(self,errors=(),pending=True):
        d=read("audit")
        rows=d["large"][:3]+[d["large"][4]]
        if pending:
            rows[2]["judgments"].pop()
        else:
            for j in rows[2]["judgments"]:
                j["outcome"]="unknown"
        for j in rows[3]["judgments"]:
            if j["position"] in errors:
                j["outcome"]="error"
        result=check.audit_series(d["policy"],d["baseline"],rows)
        self.assertEqual([r["n"] for r in result],[40]*4)
        self.assertEqual(result[2]["state"],"pending" if pending else "no_evidence")
        self.assertEqual(result[2]["action"],"hold")
        self.assertEqual(result[-1]["effective"],40)
        return result[-1]

    def test_same_unknown_gap(self):
        row=self.series(pending=False)
        self.assertEqual(row["action"],"lower")
        self.assertAlmostEqual(float(row["upper"]),0.03102027,places=7)

    def test_change_pending_clean(self):
        row=self.series()
        self.assertEqual((row["action"],row["upper"]),("hold",None))

    def test_change_pending_threshold(self):
        row=self.series((1,2))
        self.assertEqual((row["action"],row["upper"]),("hold",None))

    def test_same_pending_raise(self):
        self.assertEqual(self.series((1,2,21))["action"],"raise")


class GeneralInputs(unittest.TestCase):
    def test_change_groups(self):
        doc=read("sample")
        doc["accounts"]["h"]="i"
        frame,_,_,excluded=check.groups(doc)
        self.assertEqual(frame,list("abcdefg"))
        self.assertEqual(excluded,list("hij"))

    def test_change_upper(self):
        self.assertAlmostEqual(check.upper(1,1),Decimal(1),places=20)

    def test_change_sample(self):
        doc=read("sample")
        doc["random_n"]=8
        private=read("protected/draws")
        for i,(public,row) in enumerate(zip(doc["public"],private["draws"]),1):
            row["items"]=[f"held-{i}-{k}" for k in "abcdefgh"]
            public["items_seal"]=check.digest((row["salt"]+":"+",".join(row["items"])).encode())
        check.verify_draws(doc,private)
        result=check.sample(doc)
        self.assertEqual(set(result["main"]["pi"].values()),{"1"})
        self.assertEqual(result["main"]["estimate"],"1/2")
        with self.assertRaisesRegex(check.Invalid,"sample"):
            check.design_sample(result)

    def test_change_audit(self):
        doc=read("audit")
        doc["large"]=doc["large"][:2]
        result=check.audit(doc)
        self.assertEqual([(r["n"],r["action"]) for r in result["large"]],[(40,"hold")]*2)
        with self.assertRaisesRegex(check.Invalid,"audit"):
            check.design_audit(result)

    def test_change_bounds(self):
        doc=read("bounds")
        doc["cases"]=[r for r in doc["cases"] if r["id"]!="free"]
        result=check.t03(doc)
        self.assertEqual(set(result),{"paired","fixA","fixB"})
        self.assertEqual(result["paired"],[16,16,0,0,20,20])
        with self.assertRaisesRegex(check.Invalid,"T03"):
            check.design_t03(result)

    def test_change_routes(self):
        doc=read("rules")
        doc["rows"][5]["text"]="補"
        result=check.rules(doc)
        self.assertEqual(result["destinations"]["applied"],["both","ok"])
        self.assertNotIn("conflict",result["destinations"])
        with self.assertRaisesRegex(check.Invalid,"rules.*destinations"):
            check.design_rules(result)

    def test_change_order(self):
        doc=read("rules")
        doc["swap"][1]["rank"]=-1
        result=check.rules(doc)
        self.assertTrue(result["order"]["same"])
        self.assertEqual(result["order"]["original"],["B"])
        with self.assertRaisesRegex(check.Invalid,"rules.*order"):
            check.design_rules(result)

    def test_change_leak(self):
        doc=read("leak")
        doc["history"]["rank"][1]["arrived_at"]="2025-05-04T00:00:00Z"
        self.assertEqual(check.leak(doc)[0]["reasons"]["rank"],[])


class Derivations(unittest.TestCase):
    """Additional changed-input controls for the calculations behind the reports."""
    def test_change_measure(self):
        d=read("labels")
        labels=dict(d["versions"][0],r1="negative")
        self.assertEqual(check.measure(labels,d["group"],"keep")["share"],"2/8")

    def test_change_destinations(self):
        d=read("rules")
        d["rows"][6]["text"]="補好"
        self.assertEqual(check.destinations(d)["conflict"],["both","ok"])

    def test_change_trial(self):
        self.assertEqual(check.trial(read("rules"),3),[])

    def test_change_execute_order(self):
        d=read("rules")
        self.assertEqual(check.execute_order(d["swap"],["filter:B"])[0],["A","C"])

    def test_change_alignment(self):
        self.assertEqual(check.align("原句。補句。","原句。"),["equal","deleted"])

    def test_change_coverage(self):
        self.assertEqual(check.coverage(2,[],False,[1,2]),"failed")

    def test_change_asof(self):
        history=[dict(record="a",time=(1,2,0,1,"first"),batch="first"),
                 dict(record="a",time=(2,4,0,1,"late"),batch="late")]
        self.assertEqual(check.asof(history,["first","late"],3),{"a":history[0]})

    def test_change_metrics(self):
        row=dict(unit="u",rank="A",target=0,text="未命中")
        self.assertEqual(check.metrics([row])["accuracy"],0)

    def test_change_probability(self):
        self.assertEqual(check.probability(1,2,1,2),Decimal(".75"))

    def test_change_draw(self):
        d=read("sample")
        d["random_n"]=8
        self.assertEqual(sampling.draw(d,d["seed"])[0],list("abcdefgh"))

    def test_change_permutation(self):
        self.assertEqual(sorted(check.perm(3,1,0)),[0,1,2])

    def test_change_risk_limit(self):
        d=read("audit")
        self.assertEqual(sampling.high_risk(d["large"][0],0,{}),[])


if __name__=="__main__":
    tests(__file__)
