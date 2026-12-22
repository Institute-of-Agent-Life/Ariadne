"""Direct P11 controls without premises. reject = invalid, change = legal change,
same = equivalent result. Trial controls also run the independent rule script.
"""
from copy import deepcopy
import json
from pathlib import Path
import subprocess
import sys
import unittest

ROOT=Path(__file__).resolve().parent
sys.dont_write_bytecode=True
sys.path.insert(0,str(ROOT))
import check
import events
import sampling
from report import tests


def read(name):
    return json.loads((ROOT/(name+".json")).read_bytes())


class Frame(unittest.TestCase):
    def setUp(self):
        self.d=read("sample")
        self.private=read("protected/draws")
        self.first=self.private["draws"][0]

    def reject(self,field):
        check.public_sample(self.d)
        with self.assertRaisesRegex(check.Invalid,"sample.json.accounts.*private.*"+field):
            check.verify_draws(self.d,self.private)

    def test_reject_decimal_account(self):
        self.d["accounts"]["a"]=str(self.first["seed"])
        self.reject("seed")

    def test_reject_salt_account(self):
        self.d["accounts"]["a"]="account-"+self.first["salt"]
        self.reject("salt")

    def test_reject_hex_account(self):
        self.d["accounts"]["a"]="user-"+format(self.first["seed"],"X")
        self.reject("seed")

    def test_reject_seed_key(self):
        self.excluded_key("user-"+str(self.private["draws"][1]["seed"]))
        self.reject("seed")

    def test_reject_salt_key(self):
        self.excluded_key(self.private["draws"][1]["salt"].upper())
        self.reject("salt")

    def excluded_key(self,key):
        self.d["accounts"][key]="i"
        for row in self.private["draws"]:
            row["excluded"]=sorted(row["excluded"]+[key])

    def reseal(self):
        check.public_sample(self.d)
        for i,(p,r) in enumerate(zip(self.d["public"],self.private["draws"]),1):
            r["items"]=[f"held-{i}-{k}" for k in sampling.draw(self.d,r["seed"])[0]]
            p["items_seal"]=check.digest((r["salt"]+":"+",".join(r["items"])).encode())
        check.verify_draws(self.d,self.private)
        return check.sample(self.d)["main"]

    def test_same_independent_parameters(self):
        self.d["accounts"]["a"]="account-17"
        self.first.update(seed=0xAF99DDFC1BA89452,salt=check.digest(b"independent control"))
        self.assertEqual(self.reseal()["estimate"],"35/53")

    def allocate(self,n,counts):
        self.d["random_n"]=n
        for s,count in zip(self.d["strata"],counts):
            s["n"]=count
        for p in self.d["public"]:
            p["counts"]=counts
        main=self.reseal()
        self.assertEqual((main["selected"],main["both"]),sampling.draw(self.d,self.d["seed"]))
        return main

    def test_change_missing_y(self):
        main=self.allocate(0,[1,0,1])
        self.assertEqual([main["pi"][k] for k in "de"],["0","0"])
        self.assertIsNone(main["estimate"])
        self.assertIs(main["estimable"],False)
        self.assertEqual(main["missing"],["Y"])

    def test_change_random_covers_y(self):
        main=self.allocate(4,[1,0,1])
        self.assertEqual([main["pi"][k] for k in "de"],["1/2","1/2"])
        self.assertIsNotNone(main["estimate"])
        self.assertIs(main.get("estimable"),True)
        self.assertEqual(main["missing"],[])

    def test_change_empty_selection(self):
        main=self.allocate(0,[0,0,0])
        self.assertEqual((main["selected"],main["both"]),([],[]))
        self.assertIsNone(main["estimate"])
        self.assertIs(main["estimable"],False)
        self.assertEqual(main["missing"],["X","Y","Z"])


class Eligibility(unittest.TestCase):
    def setUp(self):
        self.d=read("rules")
        self.first=self.d["manual"][0]["dataset"]
        self.rule=dict(mode="rule",scope=dict(dataset=self.first),ruleset=self.d["ruleset"])
        self.manual=self.d["manual"][0]
        self.new=self.d["later"][0]
        self.other=self.new["dataset"]
        self.new["dataset"]=self.first

    def ambiguous(self,target):
        self.d["rows"][4].update(target)

    def reject(self,mode,item,reason):
        self.d["accept"]=mode
        with self.assertRaisesRegex(check.Invalid,"rules.json.*"+item+".*"+reason):
            check.rules(self.d)

    def test_reject_exception_items(self):
        self.d["exceptions"].append(self.manual)
        self.reject(self.d["accept"],"m1","exception")

    def test_reject_exception_rule(self):
        self.d["exceptions"].append(self.manual)
        self.reject(self.rule,"m1","exception")

    def test_reject_ambiguous_items(self):
        self.ambiguous(self.manual)
        self.reject(self.d["accept"],"m1","ambiguous")

    def test_reject_ambiguous_rule(self):
        self.ambiguous(self.manual)
        self.reject(self.rule,"m1","ambiguous")

    def test_reject_exception_new_items(self):
        self.d["exceptions"].append(self.new)
        self.d["accept"]["items"].append(self.new)
        self.reject(self.d["accept"],"new","exception")

    def test_reject_ambiguous_new_items(self):
        self.ambiguous(self.new)
        self.d["accept"]["items"].append(self.new)
        self.reject(self.d["accept"],"new","ambiguous")

    def held(self,reason):
        result=check.revise(self.d,self.rule)
        self.assertEqual(result["next_batch"],[])
        self.assertEqual(result.get("held"),[dict(self.new,reason=reason)])
        self.assertEqual(result["accepted"],self.d["manual"])
        self.assertEqual(check.classifier(self.d)(self.new,"later"),(reason,set()))

    def test_change_exception_new_rule(self):
        self.d["exceptions"].append(self.new)
        self.held("exception")

    def test_change_ambiguous_new_rule(self):
        self.ambiguous(self.new)
        self.held("ambiguous")

    def test_reject_filtered_manual(self):
        self.d["comments"]["m1"]="略補"
        self.reject(self.rule,"m1","filtered")

    def test_reject_merged_manual(self):
        for r in (self.d["rows"][3],self.d["rows"][6]):
            r["dataset"]=self.first
        self.d["rows"][3].update(self.manual)
        self.reject(self.rule,"m1","merged")

    def test_reject_language_manual(self):
        self.d["rows"][0].update(self.manual)
        self.reject(self.d["accept"],"m1","out_of_scope")

    def test_reject_invalid_dataset(self):
        self.d["rows"][6]["dataset"]=dict(self.first,version=2)
        with self.assertRaisesRegex(check.Invalid,"rules.json.*dataset"):
            check.rules(self.d)

    def test_same_exception_elsewhere(self):
        other=self.d["rows"][1]
        other.update(item="m1",dataset=self.other)
        self.d["exceptions"]=[dict(dataset=self.other,item="m1")]
        self.assertEqual(check.rules(self.d)["accepted"],self.d["manual"])
        self.assertEqual(check.revise(self.d,self.rule)["next_batch"],[self.new])

    def test_same_ambiguity_elsewhere(self):
        self.d["rows"][4]["item"]="m1"
        self.assertEqual(check.rules(self.d)["accepted"],self.d["manual"])
        self.assertEqual(check.revise(self.d,self.rule)["accepted"],self.d["manual"])


class Trial(unittest.TestCase):
    def setUp(self):
        self.d=read("rules")
        self.rows=self.d["rows"]

    def compare(self,applied,merged,ambiguous,conflict,miss,authority,changed):
        result=check.rules(self.d)
        run=subprocess.run([sys.executable,"-I",ROOT/"rule_trial.py"],input=json.dumps(self.d),
                           text=True,capture_output=True,check=True)
        actual=json.loads(run.stdout)
        expected=dict(out_of_scope=["out"],exception=["except"],filtered=["drop"],
                      applied=applied,merged=merged,ambiguous=ambiguous,conflict=conflict,no_match=miss)
        self.assertEqual(result["destinations"],{k:v for k,v in expected.items() if v})
        self.assertEqual(actual,authority)
        self.assertEqual(sorted(set(actual)^set(applied)),changed)
        self.assertEqual(result["script"],dict(authoritative=actual,changed=changed,same=not changed))

    def test_change_conflicting_winner(self):
        self.rows[6]["text"]="補好"
        self.compare([],["dup"],["maybe"],["both","ok"],["none"],["none"],["none"])

    def test_change_equal_scores(self):
        self.rows[6]["score"]=1
        self.compare(["dup"],["ok"],["maybe"],["both"],["none"],["dup","none"],["none"])

    def test_same_reordered_tie(self):
        self.rows[6]["score"]=1
        self.rows[3],self.rows[6]=self.rows[6],self.rows[3]
        self.compare(["dup"],["ok"],["maybe"],["both"],["none"],["dup","none"],["none"])

    def test_change_zero_before_null(self):
        self.rows[4]["group"]="n"
        self.rows[7]["score"]=self.d["script"]["min_score"]=0
        self.compare(["ok"],["dup","maybe"],[],["both"],["none"],["none","ok"],["none"])

    def test_change_only_null(self):
        self.rows[7].update(group="m",score=None)
        self.compare(["ok"],["dup","none"],["maybe"],["both"],[],["ok"],[])

    def test_change_exception_before_group(self):
        self.d["exceptions"].append(dict(dataset=self.d["later"][0]["dataset"],item="ok"))
        self.rows[6]["dataset"]=self.d["later"][0]["dataset"]
        self.rows[3]["dataset"]=self.rows[6]["dataset"]
        out=check.rules(self.d)
        self.assertEqual(out["destinations"]["applied"],["dup"])
        self.assertEqual(out["destinations"]["exception"],["except","ok"])


class Batch(unittest.TestCase):
    def setUp(self):
        self.d=read("journal")
        self.a=self.d["attempts"]
        self.batch=dict(deepcopy(self.a[7]),delivery="normal")

    def reject_request(self,request,field):
        before=deepcopy(request)
        with self.assertRaisesRegex(check.Invalid,"journal.json.*"+field):
            check.simulate([request],self.d)
        self.assertEqual(request,before)

    def bad_child(self,key,value):
        self.batch["items"][1][key]=value
        self.reject_request(self.batch,key)

    def test_reject_child_caller(self):
        self.bad_child("caller","bot")

    def test_reject_child_definition(self):
        self.bad_child("definition",2)

    def test_reject_child_by(self):
        self.bad_child("by","assistant")

    def test_reject_child_extra(self):
        self.bad_child("other",True)

    def test_reject_child_missing_label(self):
        del self.batch["items"][1]["label"]
        self.reject_request(self.batch,"label")

    def test_reject_single_extra(self):
        self.reject_request(dict(self.a[0],other=True),"other")

    def test_reject_single_seen_prev(self):
        with self.assertRaisesRegex(check.Invalid,"journal.json.*prev"):
            check.simulate([self.a[0],dict(self.a[5],prev=1)],self.d)

    def test_reject_return_extra(self):
        with self.assertRaisesRegex(check.Invalid,"journal.json.*suggestion"):
            check.simulate([self.a[0],dict(self.a[2],suggestion="u1")],self.d)

    def reject_formal(self,rows,field):
        before=deepcopy(rows)
        prefix=check.fold(rows[:-1],self.d)
        with self.assertRaisesRegex(check.Invalid,"journal.json.*"+field):
            check.fold(rows,self.d)
        self.assertEqual(rows,before)
        self.assertEqual(check.fold(rows[:-1],self.d),prefix)

    def formal(self):
        return check.simulate([self.batch],self.d)[0]

    def test_reject_body_by(self):
        rows=self.formal()
        rows[0]["events"][1]["body"]["by"]="assistant"
        self.reject_formal(rows,"by")
        with self.assertRaisesRegex(check.Invalid,"journal.json.*by"):
            events.body_definition(rows[0]["events"][1],self.d)

    def test_reject_body_missing_reason(self):
        rows=self.formal()
        del rows[0]["events"][1]["body"]["reason"]
        self.reject_formal(rows,"reason")

    def test_reject_label_extra(self):
        rows=self.formal()
        rows[0]["events"][1]["body"]["labels"][0]["by"]="assistant"
        self.reject_formal(rows,"by")

    def test_reject_label_missing_count(self):
        rows=self.formal()
        del rows[0]["events"][1]["body"]["labels"][0]["count"]
        self.reject_formal(rows,"count")

    def test_reject_roles_author(self):
        rows=self.formal()
        rows[0]["events"][1]["body"]["labels"][0]["roles"]["by"]="assistant"
        self.reject_formal(rows,"by")

    def test_reject_return_body(self):
        rows=check.simulate([self.a[0],self.a[2]],self.d)[0]
        rows[-1]["body"]["by"]="assistant"
        self.reject_formal(rows,"by")

    def test_reject_seen_link(self):
        rows=check.simulate([self.a[0],self.a[5]],self.d)[0]
        rows[-1]["body"]["suggestion"]["by"]="assistant"
        self.reject_formal(rows,"by")

    def test_reject_nested_author(self):
        rows=self.formal()
        rows[0]["events"][0]["body"]["reason"]={"by":"assistant"}
        self.reject_formal(rows,"reason")

    def test_reject_seen_extra(self):
        self.batch["items"][1]=dict(type="seen",item="u",suggestion="u1",caller="bot")
        with self.assertRaisesRegex(check.Invalid,"journal.json.*caller"):
            check.simulate([self.a[0],self.batch],self.d)

    def test_reject_returned_definition(self):
        self.batch["items"][1]=dict(type="returned",item="u",prev=1,label=None,quote="補",definition=2)
        with self.assertRaisesRegex(check.Invalid,"journal.json.*definition"):
            check.simulate([self.a[0],self.batch],self.d)

    def test_reject_mixed_judgments(self):
        rows=self.formal()
        rows[0]["events"][1]["body"]["definition"]=events.definition(self.d,2)
        self.reject_formal(rows,"definition")

    def test_reject_mixed_seen(self):
        # Both versions already have a judgment for u, so either suggestion can open alone.
        batch=dict(self.batch,at=self.a[9]["at"])
        batch["items"][1]=dict(item="u",type="seen",suggestion="u1")
        rows=check.simulate([self.a[0],self.a[9],batch],self.d)[0]
        self.assertEqual(check.fold(rows,self.d)[1],[dict(item="u",definition=1,seq=3)])
        other=events.suggestion(self.d,"u2")
        rows[-1]["events"][1]["body"]["suggestion"]=dict(id="u2",sha256=check.digest(check.canonical(other)))
        self.reject_formal(rows,"definition")

    def test_same_all_v1(self):
        rows,results=check.simulate([self.batch],self.d)
        self.assertEqual(results,[dict(request_id="q7",outcome="accepted",seq=1)])
        self.assertEqual(set(check.fold(rows,self.d)[0]["1"]),{"v","w"})

    def test_change_all_v2(self):
        self.batch["definition"]=2
        rows=self.formal()
        states,seen=check.fold(rows,self.d)
        self.assertEqual(list(states),["2"])
        self.assertEqual(set(states["2"]),{"v","w"})
        self.assertFalse(seen)

    def test_same_retry(self):
        rows,results=check.simulate(self.a[7:9],self.d)
        self.assertEqual(rows,self.formal())
        self.assertEqual([(r["seq"],r["outcome"]) for r in results],[(1,"lost_ack"),(1,"replayed")])


class Timeline(unittest.TestCase):
    def setUp(self):
        self.d=read("labels")
        self.rows=self.d["timeline"]

    def reject(self,field="capture"):
        with self.assertRaisesRegex(check.Invalid,"labels.json.*"+field):
            check.t02(self.d)

    def test_reject_duplicate_capture(self):
        self.rows[1].update(capture="c1",basis=self.rows[0]["basis"])
        self.d["captures"]["c2"]="還沒修好"
        self.reject()

    def test_reject_missing_capture(self):
        self.rows.pop()
        self.reject()

    def test_reject_unknown_capture(self):
        self.rows[1]["capture"]="c3"
        self.reject()

    def test_reject_swapped_evidence(self):
        a,b=self.rows
        for key in ("capture","basis"):
            a[key],b[key]=b[key],a[key]
        self.reject()

    def test_reject_capture_zero(self):
        self.d["captures"]["c0"]=self.d["captures"].pop("c1")
        self.rows[0]["capture"]="c0"
        self.reject()

    def test_reject_author(self):
        self.rows[1]["by"]="assistant"
        self.reject("by")

    def test_reject_missing_by(self):
        self.rows[1].pop("by",None)
        self.reject("by")

    def test_reject_extra_field(self):
        self.rows[0]["author"]="assistant"
        self.reject("author")

    def test_same_numeric_order(self):
        self.d["captures"]={"c10":"修好了","c2":"閃退"}
        self.rows[0]["capture"],self.rows[1]["capture"]="c2","c10"
        self.assertEqual(check.t02(self.d)["timeline"],["persisting","resolved"])

    def test_change_researcher_state(self):
        self.d["captures"]["c2"]="還沒修好"
        self.rows[1].update(state="persisting",basis=dict(quote="還沒修好",span=[0,4]))
        self.assertEqual(check.t02(self.d)["timeline"],["persisting","persisting"])


class Replay(unittest.TestCase):
    def setUp(self):
        self.data=check.documents(ROOT)
        self.d=self.data["raw.json"]
        self.b={b["id"]:b for b in self.d["batches"]}

    def reject(self):
        with self.assertRaisesRegex(check.Invalid,"raw.json.*late.*arrived_at"):
            check.raw(self.d,self.data)

    def test_reject_equal_cutoff(self):
        self.b["late"]["arrived_at"]=self.d["frozen"]["as_of"]
        self.reject()

    def test_reject_before_original(self):
        self.b["may"]["arrived_at"]="2025-05-20T00:00:00Z"
        self.b["late"]["arrived_at"]="2025-05-10T00:00:00Z"
        self.reject()

    def replay(self):
        history="history/measurement-v1.json"
        before=(ROOT/history).read_bytes()
        result=check.raw(self.d,self.data)
        self.assertTrue(result["replay_equal"])
        self.assertEqual(before,check.canonical(self.data[history])+b"\n")
        self.assertEqual((result["old_share"],result["new_share"]),("1/3","1/4"))
        self.assertEqual(result["latest_added"],["2"])
        self.assertLessEqual(result["old_missing"].keys(),result["new_missing"].keys())

    def test_same_valid_late(self):
        self.b["late"]["arrived_at"]="2025-05-31T00:00:01Z"
        self.replay()

    def test_same_swap_fail_late(self):
        rows=self.d["batches"]
        rows[4],rows[5]=rows[5],rows[4]
        self.replay()

    def test_same_swap_may_edit(self):
        rows=self.d["batches"]
        rows[0],rows[2]=rows[2],rows[0]
        self.replay()


class Baseline(unittest.TestCase):
    def setUp(self):
        self.path="before/reference.txt"
        self.lines=(ROOT/self.path).read_text().splitlines()
        self.rows=check.csv_rows((ROOT/"before/features.csv").read_bytes(),"before/features.csv")
        self.m=read("before/manifest")
        self.script=(ROOT/"before/metrics.py").read_bytes()

    def test_reject_sample_size(self):
        self.lines[0]="N= 8"
        with self.assertRaisesRegex(check.Invalid,"reference.txt.* / n"):
            check.estimate(self.lines,self.rows,self.path)

    def test_reject_standard_error(self):
        self.lines[2]=self.lines[2].rsplit(" ",1)[0]+" 0"
        with self.assertRaisesRegex(check.Invalid,"reference.txt.se"):
            check.estimate(self.lines,self.rows,self.path)

    def test_reject_input_digest(self):
        self.m["files"][0]["sha256"]="0"*64
        with self.assertRaisesRegex(check.Invalid,"manifest.json.files.0.sha256"):
            check.manifest(self.m,self.rows,self.script,"before/manifest.json")

    def test_reject_script_identity(self):
        self.script+=b"\n"
        self.m["files"][1]["sha256"]=self.m["reference"]["file_sha256"]["metrics.py"]=check.digest(self.script)
        with self.assertRaisesRegex(check.Invalid,"manifest.json.metrics.py.*reviewed script"):
            check.manifest(self.m,self.rows,self.script,"before/manifest.json")


class Direct(unittest.TestCase):
    def test_reject_projection(self):
        projection=read("sample")["public"][0]
        projection["seed"]=1
        with self.assertRaisesRegex(check.Invalid,"sample.json.public.*seed"):
            check.public_projection(projection)

    def test_reject_t02_design(self):
        doc=read("labels")
        doc["versions"][0]["r3"]="negative"
        result=check.t02(doc)
        with self.assertRaisesRegex(check.Invalid,"T02.cells"):
            check.design_t02(result)

    def test_reject_derive_late(self):
        data=check.documents(ROOT)
        raw=data["raw.json"]
        raw["batches"][-1]["arrived_at"]=raw["frozen"]["as_of"]
        with self.assertRaisesRegex(check.Invalid,"raw.json.*late.*arrived_at"):
            check.derive(data,premises=False)

    def test_reject_conclusions_author(self):
        data=check.documents(ROOT)
        data["labels.json"]["timeline"][1]["by"]="assistant"
        with self.assertRaisesRegex(check.Invalid,"labels.json.*by"):
            check.conclusions(data)

    def test_change_definition(self):
        doc=read("journal")
        doc["definitions"][0]["statement"]="新判準"
        binding=events.definition(doc,1)
        self.assertEqual(binding["sha256"],check.digest(check.canonical(doc["definitions"][0])))

    def test_reject_suggestion(self):
        with self.assertRaisesRegex(check.Invalid,"suggestion.*unique"):
            events.suggestion(read("journal"),"unknown")

    def test_reject_event_line(self):
        doc=read("journal")
        bad=dict(doc["attempts"][0],extra=1)
        with self.assertRaisesRegex(check.Invalid,"journal.json.*extra"):
            check.event_line(bad,1,doc)

    def test_reject_changes(self):
        doc=read("journal")
        batch=check.event_line(doc["attempts"][7],1,doc)
        batch["events"][1]["body"]["by"]="assistant"
        states={}
        with self.assertRaisesRegex(check.Invalid,"journal.json.*by"):
            events.changes(batch,doc,states)
        self.assertEqual(states,{})

    def test_change_matching(self):
        self.assertEqual(check.matches(read("rules"),"補好"),{"negative","positive"})
        self.assertEqual(check.matches(read("rules"),"無"),set())

    def test_reject_group(self):
        doc=read("labels")
        doc["group"]["representative"]="absent"
        with self.assertRaisesRegex(check.Invalid,"labels.json.group"):
            check.identity_group(doc)

    def test_reject_quote(self):
        with self.assertRaisesRegex(check.Invalid,"timeline.quote"):
            check.evidence("閃退",dict(span=[0,2],quote="修好"),"timeline")

    def test_change_deletion(self):
        self.assertEqual(check.deletions({"a","b"},{"a"},"full_snapshot","complete","complete"),{"b"})

    def test_change_similarity(self):
        self.assertEqual(check.sim("abcde","abcdf"),0)
        self.assertEqual(check.sim("abcde","abcde"),1)

    def test_change_normalization(self):
        self.assertEqual(check.norm(" Ｘ １２ "),"x 12")

    def test_change_export(self):
        self.assertEqual(check.export([dict(unit="a",text="ok",rank="B",target=0)]),
                         b"unit,text,rank,target\na,ok,B,0\n")

    def test_change_core_bounds(self):
        d=read("bounds")
        payload=dict(schema="ariadne.bounds/v1",synthetic=True,groups=d["groups"],cases=[d["cases"][0]])
        self.assertEqual([r["id"] for r in check.core_bounds(check.canonical(payload))],["free"])


if __name__=="__main__":
    tests(__file__)
