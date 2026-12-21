"""P11 synthetic r8 controls. Call the derivations without the scenario premises."""
from copy import deepcopy
from pathlib import Path
import json
import secrets
import sys
import unittest

ROOT=Path(__file__).resolve().parent
sys.dont_write_bytecode=True
sys.path.insert(0,str(ROOT))
import check
from report import tests


def read(name):
    return json.loads((ROOT/(name+".json")).read_bytes())


def seal(salt,items):
    return check.digest((salt+":"+",".join(items)).encode())


class Isolation(unittest.TestCase):
    def setUp(self):
        self.d=read("sample")

    def reseal(self,seed=None,salt=None):
        private=read("protected/draws")
        draw=private["draws"][0]
        if seed is not None:
            draw["seed"]=seed
            draw["items"]=self.draw(seed)
        if salt is not None:
            draw["salt"]=salt
        self.d["public"][0]["items_seal"]=seal(draw["salt"],draw["items"])
        check.public_sample(self.d)
        check.verify_draws(self.d,private)
        self.assertEqual(check.sample(self.d),read("expected")["sample"])

    def draw(self,seed):
        frame,members,_,_=check.groups(self.d)
        chosen={frame[j] for j in check.perm(len(frame),seed,0)[:self.d["random_n"]]}
        for i,row in enumerate(self.d["strata"],1):
            pool=members[row["id"]]
            chosen.update(pool[j] for j in check.perm(len(pool),seed,i)[:row["n"]])
        return ["held-1-"+k for k in sorted(chosen)]

    def test_private_only_after_open(self):
        check.public_sample(self.d)
        hidden=read("protected/draws")
        self.assertEqual(len(hidden["draws"]),2)
        for i,row in enumerate(hidden["draws"],1):
            items=[s.replace("held-1-",f"held-{i}-") for s in self.draw(row["seed"])]
            self.assertEqual(items,row["items"])
            self.assertEqual(seal(row["salt"],items),self.d["public"][i-1]["items_seal"])

    def test_independent_same_items(self):
        match=self.draw(self.d["seed"]+1)
        start=0x8ADCBBAEDC781123
        self.reseal(next(s for s in range(start,start+10000) if self.draw(s)==match))

    def test_random_salt(self):
        self.reseal(salt=secrets.token_hex(32))

    def test_other_private_parameters(self):
        self.reseal(seed=0xFBBEFFCCABABDE13,salt=secrets.token_hex(32))

    def test_predictable_seed_only(self):
        with self.assertRaisesRegex(check.Invalid,"draws.json.*seed"):
            self.reseal(seed=self.d["seed"]+1)

    def test_predictable_salt_only(self):
        with self.assertRaisesRegex(check.Invalid,"draws.json.*salt"):
            self.reseal(salt=check.digest(b"fixture salt 1"))

    def test_public_string_salt(self):
        with self.assertRaisesRegex(check.Invalid,"draws.json.*salt"):
            self.reseal(salt=check.digest(b"check"))

    def projection(self,key,value):
        self.d["public"][0][key]=value
        with self.assertRaisesRegex(check.Invalid,"sample.json.public"):
            check.public_sample(self.d)

    def test_projection_seed(self):
        self.projection("seed",3)

    def test_projection_salt(self):
        self.projection("salt","fixture salt 1")

    def test_projection_excluded(self):
        self.projection("excluded",["i","j"])

    def test_projection_items(self):
        self.projection("items",["a"])

    def test_projection_probabilities(self):
        self.projection("pi",{"a":"1"})

    def test_projection_counts(self):
        self.projection("counts",[2,0,1])

    def test_projection_names(self):
        self.projection("names",["a","b","c"])

    def test_public_seed_field(self):
        self.d["private_seed"]=22
        with self.assertRaisesRegex(check.Invalid,"sample.json"):
            check.public_sample(self.d)


class Journal(unittest.TestCase):
    def setUp(self):
        self.d=read("journal")
        self.a=self.d["attempts"]
        self.expected=read("expected")["journal"]

    def test_revision_group(self):
        base=check.journal(self.d)
        self.assertEqual(base["conflict"],["u"])
        self.assertEqual(base["used"],dict(correct=1,n=1))
        self.assertEqual(base["unused"],dict(correct=1,n=2))
        self.a[9]["label"]="positive"
        new=check.journal(self.d)
        self.assertEqual(new["used"],dict(correct=0,n=1))
        self.assertEqual(new["conflict"],base["conflict"])
        self.assertEqual(new["states"]["1"],base["states"]["1"])
        with self.assertRaisesRegex(check.Invalid,"used.correct"):
            check.equal(new["used"],base["used"],"journal.used")

    def test_missing_revised_judgment(self):
        self.a.pop(9)
        out=check.journal(self.d)
        self.assertEqual(out["not_covered"],["u"])
        self.assertEqual(out["used"]["n"],0)

    def test_missing_revised_suggestion(self):
        self.d["suggestions"].pop()
        out=check.journal(self.d)
        self.assertEqual(out["not_covered"],["w"])
        self.assertEqual(out["unused"],dict(correct=1,n=1))

    def caller(self,index):
        self.a[index]["caller"]="bot"
        with self.assertRaisesRegex(check.Invalid,"journal.json.*caller.*researcher"):
            check.journal(self.d)

    def test_batch_author(self):
        self.caller(7)

    def test_seen_author(self):
        self.caller(5)

    def test_judgment_author(self):
        self.caller(0)

    def test_return_author(self):
        self.caller(2)

    def test_other_caller(self):
        self.d["callers"]["C"]=dict(id="third",role="researcher")
        for i in (0,5,7,8):
            self.a[i]["caller"]="C"
        self.assertEqual(check.journal(self.d),self.expected)

    def test_seen_after_return(self):
        del self.a[4]
        with self.assertRaisesRegex(check.Invalid,"journal.json.*judge_first"):
            check.journal(self.d)

    def test_seen_wrong_version(self):
        self.a[5].update(definition=2,suggestion="u2")
        with self.assertRaisesRegex(check.Invalid,"journal.json.*judge_first"):
            check.journal(self.d)

    def test_seen_two_versions(self):
        self.a.append(dict(self.a[5],definition=2,suggestion="u2",request_id="show",at=self.a[-1]["at"]))
        events,_=check.simulate(self.a,self.d)
        self.assertEqual(events[-1]["body"]["suggestion"]["sha256"],
                         check.digest(check.canonical(self.d["suggestions"][3])))
        self.assertEqual(check.fold(events,self.d)[1],[dict(item="u",definition=1,seq=4),
                                                      dict(item="u",definition=2,seq=9)])

    def test_seen_survives_later_return(self):
        self.a.append(dict(self.a[2],request_id="return",at=self.a[-1]["at"],prev=3))
        self.assertEqual(check.journal(self.d)["seen"],[dict(item="u",definition=1,seq=4)])

    def test_stale_window_winner(self):
        original=check.journal(self.d)
        self.a[3]["prev"]=2
        new=check.journal(self.d)
        self.assertNotEqual(new,original)
        self.assertEqual([r["outcome"] for r in new["requests"][3:5]],["accepted","conflict"])
        self.assertEqual(new["requests"][4]["latest"],[dict(item="u",definition=1,seq=3)])

    def test_normal_ack(self):
        original=check.journal(self.d)
        for i in (7,8):
            self.a[i].pop("delivery",None)
        changed=check.journal(self.d)
        self.assertNotEqual(original,changed)
        self.assertEqual(changed["requests"][7]["outcome"],"accepted")

    def test_lost_ack_retry(self):
        self.a[8]["at"]=self.a[9]["at"]
        rows=check.journal(self.d)["requests"]
        self.assertEqual([(r["outcome"],r["seq"]) for r in rows[7:9]],[("lost_ack",5),("replayed",5)])

    def test_retry_different_content(self):
        self.a[8]["items"][0]["label"]="negative"
        out=check.journal(self.d)
        self.assertEqual(out["requests"][8]["outcome"],"content_differs")
        self.assertEqual(out["states"],self.expected["states"])

    def test_torn_batch(self):
        events,results=check.simulate(self.a[:7],self.d)
        self.assertEqual(results[-1]["outcome"],"torn")
        self.assertEqual(len(events),4)
        self.assertNotIn("v",check.fold(events,self.d)[0]["1"])

    def test_fold_single(self):
        event=check.event_line(self.a[0],1,self.d)
        states,_=check.fold([event],self.d)
        self.assertEqual(states["1"]["u"]["seq"],1)

    def test_fold_batch(self):
        event=check.event_line(self.a[7],1,self.d)
        states,_=check.fold([event],self.d)
        self.assertEqual(set(states["1"]),{"v","w"})
        self.assertNotEqual(states["1"]["v"]["event"],states["1"]["w"]["event"])

    def test_fold_recovery(self):
        events,results=check.simulate(self.a,self.d)
        self.assertEqual(check.fold(events,self.d),(self.expected["states"],self.expected["seen"]))
        self.assertEqual(results,self.expected["requests"])

    def test_formal_seen_without_judgment(self):
        row=check.event_line(self.a[5],1,self.d)
        with self.assertRaisesRegex(check.Invalid,"journal.json.*judge_first"):
            check.fold([row],self.d)

    def test_invalid_formal_event(self):
        row=check.event_line(self.a[0],1,self.d)
        del row["type"]
        with self.assertRaisesRegex(check.Invalid,"journal.json.*type"):
            check.fold([row],self.d)

    def test_invalid_formal_reference(self):
        events,_=check.simulate(self.a,self.d)
        events[3]["body"]["suggestion"]["sha256"]="x"
        with self.assertRaisesRegex(check.Invalid,"journal.json.*suggestion"):
            check.fold(events,self.d)


class Rules(unittest.TestCase):
    def setUp(self):
        self.d=read("rules")
        self.actions=self.d["actions"]

    def test_same_name_other_dataset(self):
        self.d["later"][0]["item"]="m1"
        mode=self.d["accept"]
        self.assertEqual(check.revise(self.d,mode)["next_batch"],[])

    def test_rule_scope(self):
        first=self.d["manual"][0]["dataset"]
        outside=self.d["later"][0]
        inside=dict(outside,dataset=first)
        self.d["later"].append(inside)
        result=check.revise(self.d,dict(mode="rule",scope=dict(dataset=first),ruleset=self.d["ruleset"]))
        self.assertEqual(result["next_batch"],[inside])
        self.assertNotIn(outside,result["next_batch"])

    def test_unknown_mode(self):
        with self.assertRaisesRegex(check.Invalid,"rules.json.*mode"):
            check.revise(self.d,dict(mode="any"))

    def test_missing_mode(self):
        with self.assertRaisesRegex(check.Invalid,"rules.json.*mode"):
            check.revise(self.d,{})

    def test_locked_agreement(self):
        self.d["locked"]["label"]="negative"
        out=check.revise(self.d,self.d["accept"])
        self.assertEqual(out["conflicts"],[])
        self.assertEqual(out["accepted"],self.d["manual"])

    def test_locked_opposite(self):
        out=check.revise(self.d,self.d["accept"])
        self.assertEqual(out["conflicts"],[self.d["locked"]])
        self.assertEqual(out["accepted"],self.d["manual"])

    def test_commit_without_prepare(self):
        seq=self.actions[:2]+[dict(self.actions[2],op="commit"),self.actions[-1]]
        with self.assertRaisesRegex(check.Invalid,"rules.json.*prepare"):
            check.effect(seq)

    def test_source_withdrawn(self):
        seq=self.actions[:-1]+[dict(self.actions[2],op="commit")]
        with self.assertRaisesRegex(check.Invalid,"rules.json.*rule_withdrawn"):
            check.effect(seq)
        self.assertEqual(check.effect(self.actions),[])

    def test_duplicate_recovery(self):
        seq=self.actions[:3]+[dict(self.actions[2],op="commit")]+self.actions[3:]+self.actions[-1:]
        out=check.effect(seq)
        self.assertEqual(len(out),1)
        self.assertEqual(out[0]["study"],"yi")
        self.assertEqual(out[0]["effect_seq"],self.actions[1]["effect_seq"])
        self.assertEqual(out[0]["status"],"撤回前已處理")

    def test_missing_adopter_approval(self):
        with self.assertRaisesRegex(check.Invalid,"rules.json.*approval"):
            check.effect(self.actions[:1]+self.actions[2:])

    def test_outside_prepare(self):
        self.actions[2]["scope"]=self.actions[0]["scope"]
        with self.assertRaisesRegex(check.Invalid,"rules.json.*scope"):
            check.effect(self.actions)

    def test_outside_commit(self):
        seq=self.actions[:3]+[dict(self.actions[2],op="commit",scope=self.actions[0]["scope"])]
        with self.assertRaisesRegex(check.Invalid,"rules.json.*scope"):
            check.effect(seq)

    def test_wrong_version_commit(self):
        step=deepcopy(self.actions[2])
        step["op"]="commit"
        step["ruleset"]["version"]+=1
        with self.assertRaisesRegex(check.Invalid,"rules.json.*ruleset"):
            check.effect(self.actions[:3]+[step])


class Evidence(unittest.TestCase):
    def setUp(self):
        self.l=read("labels")
        self.b=read("bounds")

    def identity(self,**values):
        j=self.l["judgments"][0]
        j["answers"].update(values)
        self.l["group"]["judgments"][0]["sha256"]=check.digest(check.canonical(j))
        return check.t02(self.l)

    def test_same_event(self):
        self.assertEqual(self.identity(duplicate_capture="no",same_event="yes"),read("expected")["t02"])

    def test_other_members(self):
        self.l["group"]["members"][1]="r3"
        quote=self.l["records"]["r3"]
        self.l["judgments"][0]["evidence"][1].update(item="r3",quote=quote,span=[0,len(quote)])
        changed=self.identity(duplicate_capture="no",same_event="yes")
        self.assertEqual(changed["merge2"]["gap"],["r2"])
        self.assertNotEqual(changed["merge2"],read("expected")["t02"]["merge2"])

    def test_only_account(self):
        with self.assertRaisesRegex(check.Invalid,"labels.json.*merge basis"):
            self.identity(duplicate_capture="no",same_event="no",same_account="yes")

    def test_identity_author(self):
        self.l["judgments"][0]["by"]="assistant"
        with self.assertRaisesRegex(check.Invalid,"labels.json.*researcher"):
            self.identity()

    def test_identity_version(self):
        self.l["judgments"][0]["evidence"][0]["version"]+=1
        with self.assertRaisesRegex(check.Invalid,"labels.json.*version"):
            self.identity()

    def test_identity_quote(self):
        self.l["judgments"][0]["evidence"][0]["quote"]="假"
        with self.assertRaisesRegex(check.Invalid,"labels.json.*quote"):
            self.identity()

    def test_unresolved_text(self):
        self.l["captures"]["c2"]="還沒修好"
        with self.assertRaisesRegex(check.Invalid,"labels.json.*quote"):
            check.t02(self.l)

    def basis(self,why):
        self.b["cases"][3]["constraints"][0]["basis"]=why
        with self.assertRaisesRegex(check.Invalid,"bounds.json.*basis.*0.13"):
            check.t03(self.b)

    def test_same_record(self):
        self.basis("same_record")

    def test_same_issue(self):
        self.basis("same_issue")

    def test_same_account(self):
        self.basis("same_account")

    def test_opposite_states(self):
        self.b["text"].update(a3="仍閃退",b3="已修好")
        with self.assertRaisesRegex(check.Invalid,"bounds.json.*basis"):
            check.t03(self.b)

    def test_pair_versions(self):
        self.b["definitions"]["b3"]=self.b["versions"][1]
        with self.assertRaisesRegex(check.Invalid,"bounds.json.*definition"):
            check.t03(self.b)

    def decision(self,why,**values):
        row=self.b["decisions"]["a1"]
        row.update(values)
        self.b["cases"][1]["constraints"][0]["event"]["sha256"]=check.digest(check.canonical(row))
        with self.assertRaisesRegex(check.Invalid,"bounds.json.*"+why):
            check.t03(self.b)

    def test_nonresearcher(self):
        self.decision("researcher",by="assistant")

    def test_old_coding(self):
        self.decision("coding",coding=dict(self.b["coding"],version=2))

    def test_old_definition(self):
        self.decision("definition",definition=self.b["versions"][1])

    def test_wrong_label(self):
        self.decision("label",label="unrelated")

    def test_missing_quote(self):
        self.decision("quote",quote="")

    def test_wrong_quote(self):
        self.decision("quote",quote="錯")

    def test_missing_event(self):
        self.b["cases"][1]["constraints"][0].pop("event")
        with self.assertRaisesRegex(check.Invalid,"bounds.json.*event"):
            check.t03(self.b)


class History(unittest.TestCase):
    def setUp(self):
        self.data=check.documents(ROOT)
        self.d=self.data["raw.json"]

    def test_replay_wrong_schema(self):
        self.d["frozen"]["schema"]=2
        self.d["frozen"]["schema_sha256"]=check.digest(check.canonical(self.d["schemas"][1]))
        with self.assertRaisesRegex(check.Invalid,"measurement-v1.json.*schema"):
            check.raw(self.d,self.data)

    def test_replay_wrong_batch(self):
        self.d["frozen"]["batches"].append("late")
        with self.assertRaisesRegex(check.Invalid,"measurement-v1.json.*batches"):
            check.raw(self.d,self.data)

    def alter(self,field,**changes):
        self.data["history/measurement-v1.json"]["binding"].update(changes)
        with self.assertRaisesRegex(check.Invalid,"measurement-v1.json.*"+field):
            check.raw(self.d,self.data)

    def test_history_cutoff(self):
        self.alter("as_of",as_of="2025-05-30T00:00:00Z")

    def test_history_schema(self):
        self.alter("schema",schema=2,schema_sha256=check.digest(check.canonical(self.d["schemas"][1])))

    def test_history_batch(self):
        files=dict(self.d["frozen"]["files"])
        files["late.csv"]=check.digest((ROOT/"late.csv").read_bytes())
        self.alter("batches",batches=["may","late"],files=files)

    def test_history_replay(self):
        original=(ROOT/"history/measurement-v1.json").read_bytes()
        out=check.raw(self.d,self.data)
        self.assertTrue(out["replay_equal"])
        self.assertEqual((out["old_share"],out["new_share"]),("1/3","1/4"))
        self.assertEqual(original,check.canonical(self.data["history/measurement-v1.json"])+b"\n")

    def test_history_content(self):
        self.data["history/measurement-v1.json"]["records"]["001"]["missing"]="not_visible"
        with self.assertRaisesRegex(check.Invalid,"measurement-v1.json.*missing"):
            check.raw(self.d,self.data)

    def test_raw_source(self):
        self.d["source"]="new"
        with self.assertRaisesRegex(check.Invalid,"raw.json.*source"):
            check.raw(self.d,self.data)


class Threshold(unittest.TestCase):
    def setUp(self):
        self.w=read("windows")

    def test_pre_filter(self):
        before=check.windows(self.w)
        self.w["threshold"]["count_basis"]="pre_filter"
        after=check.windows(self.w)
        self.assertNotEqual(before,after)
        self.assertTrue(after["eligible"]["y"])
        self.assertFalse(before["eligible"]["y"])
        self.assertEqual(after["dropped"],[])

    def test_key_order(self):
        old=check.windows(self.w)
        self.w["units"]=dict(reversed(list(self.w["units"].items())))
        self.assertEqual(check.windows(self.w),old)

    def test_right_row_key(self):
        self.w["right"][2][2]=1
        with self.assertRaisesRegex(check.Invalid,"windows.json.right.*unique"):
            check.windows(self.w)

    def test_timezone(self):
        self.w["tz"]="local"
        with self.assertRaisesRegex(check.Invalid,"windows.json.tz"):
            check.windows(self.w)

    def test_precision(self):
        self.w["threshold"]["precision"]=1
        with self.assertRaisesRegex(check.Invalid,"windows.json.threshold.precision"):
            check.windows(self.w)

    def test_rounding(self):
        self.w["threshold"]["rounding"]="before"
        with self.assertRaisesRegex(check.Invalid,"windows.json.threshold.rounding"):
            check.windows(self.w)


class Audit(unittest.TestCase):
    def setUp(self):
        self.d=read("audit")
        self.b=self.d["large"][0]

    def run_series(self):
        return check.audit_series(self.d["policy"],self.d["baseline"],self.d["large"])

    def test_duplicate_position(self):
        self.b["judgments"].extend([self.b["judgments"][0]]*2)
        with self.assertRaisesRegex(check.Invalid,"audit.json.*duplicate"):
            self.run_series()

    def test_contradiction(self):
        self.b["judgments"].append(dict(position=1,outcome="error"))
        with self.assertRaisesRegex(check.Invalid,"audit.json.*position"):
            self.run_series()

    def test_ineligible(self):
        self.b["judgments"][0]["position"]=41
        with self.assertRaisesRegex(check.Invalid,"audit.json.*position"):
            self.run_series()

    def test_invalid_outcome(self):
        self.b["judgments"][0]["outcome"]="invalid"
        with self.assertRaisesRegex(check.Invalid,"audit.json.*outcome"):
            self.run_series()

    def test_raise_quantity(self):
        base=self.run_series()
        self.d["policy"]["high_risk"]["on_raise"]=5
        new=self.run_series()
        self.assertNotEqual(base,new)
        self.assertEqual(base[:4],new[:4])
        self.assertEqual(len(new[-1]["high_risk"]),5)
        self.assertEqual(len(base[-1]["high_risk"]),2)

    def test_base_quantity(self):
        self.d["policy"]["high_risk"]["base"]=3
        self.assertEqual(len(self.run_series()[0]["high_risk"]),3)

    def test_accepted_overlap(self):
        result=self.run_series()
        risk=result[0]["high_risk"][0]
        self.assertEqual(risk["by"],"assistant")
        self.assertEqual(result[0]["random"][0],risk["item"])
        self.assertEqual(risk["judgment"],result[0]["random_judgments"][0])
        self.assertEqual(result[0]["effective"],40)
        self.assertEqual(result[2]["upper"],check.upper(0,120))

    def disposition(self,value):
        before=self.run_series()
        c=self.b["candidates"][0]
        c["review"]=dict(c["review"],decision=value) if value else None
        after=self.run_series()
        self.assertEqual(after[0]["high_risk"][0]["by"],"core")
        self.assertEqual(after[0]["high_risk"][0]["reason"],"near")
        self.assertEqual(before[0]["effective"],after[0]["effective"])
        self.assertEqual(before[2]["upper"],after[2]["upper"])

    def test_unreviewed_candidate(self):
        self.disposition(None)

    def test_rejected_candidate(self):
        self.disposition("reject")

    def test_self_accepted_candidate(self):
        self.b["candidates"][0]["review"]["by"]="assistant"
        with self.assertRaisesRegex(check.Invalid,"audit.json.*researcher"):
            self.run_series()

    def test_wrong_candidate_digest(self):
        self.b["candidates"][0]["review"]["candidate_sha256"]="0"*64
        with self.assertRaisesRegex(check.Invalid,"audit.json.*candidate_sha256"):
            self.run_series()


if __name__=="__main__":
    tests(__file__)
