"""Synthetic regression pairs. Reject malformed inputs, vary legal inputs or compare equivalents."""
from copy import deepcopy
from pathlib import Path
import re
import sys
import unittest
from unittest.mock import patch

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT))
import check
import contract
import exploration
import live
import replay
import sharing
import twins
from records import add, reference, resolve
from test_census import sync


def data(name):
    return check.read(ROOT/(name+".json"))


class Projection(unittest.TestCase):
    def setUp(self):
        self.d = data("share")

    def use(self,use):
        obj=self.d["objects"]["乙B1"]
        obj["content"]["location"]="p1"
        sync("share",self.d,("objects","乙B1","content"))
        item=self.d["grants"][8]["items"][0]
        item["uses"]=[use]
        def visible():
            ref=reference(obj)
            if use=="run":
                return bool(sharing.decide(self.d,"甲",ref,use,"text"))
            return bool(twins.project(self.d,"甲",obj,use))
        self.assertTrue(visible())
        item["uses"]=["run" if use!="run" else "see"]
        self.assertFalse(visible())

    def test_vary_cite(self):
        self.use("cite")

    def test_vary_export(self):
        self.use("export")

    def test_vary_compare(self):
        self.use("compare")

    def test_vary_borrow(self):
        self.use("borrow")

    def test_vary_run(self):
        self.use("run")

    def test_vary_similar(self):
        self.use("similar")

    def test_vary_search(self):
        self.use("search")

    def test_vary_see(self):
        self.use("see")

    def test_reject_wrong_request(self):
        name="GET /v1/maps/{id}"
        row=contract.RULES["operations"][name]
        view=twins.projections(self.d,False)
        view.subjects[name]=view.subjects["GET /v1/retro/{id}"]
        with self.assertRaisesRegex(ValueError,re.escape(name)):
            twins.response(name,row,view,"甲")

    def test_reject_shared_bad_payload(self):
        key = "GET /v1/maps/{id}"
        row = contract.RULES["operations"][key]
        v = twins.projections(self.d, True)
        body = twins.payload(key, row, v, "甲")
        body["body"]["leak"] = reference(self.d["objects"]["丙D1"])
        with patch.object(twins, "payload", return_value=body):
            for extra in (False, True):
                v = twins.projections(self.d, extra)
                with self.assertRaisesRegex(ValueError, re.escape(key)):
                    twins.validate(key, row, v, "甲", twins.response(key, row, v, "甲"))

    def test_reject_cross_list(self):
        route="GET /v1/maps"
        row=contract.RULES["operations"][route]
        remote=reference(self.d["objects"]["乙B1"])
        value={"ref":remote,"title":"核對"}
        twins.validate_fields(route,row,{"items":[value]},"甲")
        with self.assertRaisesRegex(ValueError,route):
            twins.validate_fields(route,row,{"items":[dict(value,body={})]},"甲")

    def test_reject_other_subject(self):
        key = "GET /v1/maps/{id}"
        row = contract.RULES["operations"][key]
        v = twins.projections(self.d, True)
        actual = twins.response(key, row, v, "甲")
        actual["json"]["ref"] = reference(self.d["objects"]["甲R1"])
        with self.assertRaisesRegex(ValueError, re.escape(key)):
            twins.validate(key, row, v, "甲", actual)

    def test_vary_sibling_sources(self):
        main = self.d["objects"]["甲A1"]["content"]
        r = reference(self.d["objects"]["甲R1"])
        main["paragraph"] = dict(ref=r, fields=["steps"], sources=[r], text="derived")
        def fields():
            sync("share", self.d, ("objects","甲A1","content"))
            return twins.project(self.d,"乙",self.d["objects"]["甲A1"],"borrow")["fields"]
        self.assertIn("paragraph", fields())
        main["paragraph"]["sources"] = [main["nested"]]
        self.assertEqual(fields(), {"title":"更新"})

    def test_reject_sibling_leak_validator(self):
        main = self.d["objects"]["甲A1"]["content"]
        main["paragraph"] = dict(ref=reference(self.d["objects"]["甲R1"]), fields=["steps"],
                                 sources=[main["nested"]], text="derived")
        sync("share",self.d,("objects","甲A1","content"))
        v = twins.projections(self.d, True, viewer="乙")
        next(x for x in v["borrow"] if x["ref"]["id"]=="A")["fields"]["paragraph"]=main["paragraph"]
        with self.assertRaisesRegex(ValueError,"borrow"):
            twins.validate_view(self.d,"乙",v,twins.catalog_for(self.d,True))

    def denied(self, key, study="乙"):
        row = contract.RULES["operations"][key]
        def status():
            v = twins.projections(self.d, True, viewer=study)
            actual = twins.response(key,row,v,study)
            twins.validate(key,row,v,study,actual)
            return actual.get("status",actual.get("exit"))
        self.assertIn(status(),(0,200))
        self.d["grants"].clear()
        self.assertIn(status(),(2,404))

    def list_case(self, key, row, fault):
        study = "乙" if row["view"]=="target" else "甲"
        for extra in (False,True):
            v = twins.projections(self.d,extra,viewer=study)
            actual = twins.response(key,row,v,study)
            twins.validate(key,row,v,study,actual)
            body = actual["stdout" if key.startswith("ariadne") else "json"]
            twins.validate_fields(key,row,{"items":[]},study)
            item = body["items"][0]
            if fault=="scalar":
                body["items"]=[23]
            elif fault=="empty":
                item.clear()
            elif fault=="missing":
                item.pop(next(iter(item)))
            elif fault=="type":
                item[next(iter(item))]=False
            else:
                hidden=reference(self.d["objects"]["丙D1"])
                field=next((k for k in ("ref","cause","basis") if k in item),"ref")
                item[field]=[hidden] if field=="basis" else hidden
            with self.assertRaisesRegex(ValueError,re.escape(key)):
                twins.validate(key,row,v,study,actual)
            if fault!="hidden":
                with self.assertRaisesRegex(ValueError,re.escape(key)):
                    twins.validate_fields(key,row,body,study)


def register_routes():
    for key,row in contract.RULES["operations"].items():
        suffix = re.sub("[^a-zA-Z0-9]+","_",key).strip("_")
        if row["shape"]=="list":
            for fault in ("scalar","empty","missing","type","hidden"):
                def invalid(self, key=key, row=row, fault=fault):
                    self.list_case(key,row,fault)
                setattr(Projection,"test_reject_"+fault+"_"+suffix,invalid)
        path=row.get("operation",key)
        if (path.startswith(("POST /v1/share/borrows","POST /v1/share/links")) or
                path.startswith("POST /v1/share/incoming") and not path.endswith("/keep") or
                path.endswith("propagations/{id}/compare")):
            def permissions(self,key=key,path=path):
                self.denied(key,"甲" if "propagations" in path else "乙")
            setattr(Projection,"test_vary_grants_"+suffix,permissions)


register_routes()


class Rights(unittest.TestCase):
    def setUp(self):
        self.d=data("share")

    def foreign(self,kind):
        ref=self.d["copies"][kind]
        local=self.d["objects"].pop("甲"+ref["id"]+"1")
        local["study"]=ref["study"]="丙"
        self.d["objects"]["丙"+ref["id"]+"1"]=local
        with self.assertRaisesRegex(ValueError,"copies."+kind):
            sharing.borrow(self.d,kind)

    def test_reject_definition(self):
        self.foreign("definition")

    def test_reject_ruleset(self):
        self.foreign("ruleset")

    def test_reject_script(self):
        self.foreign("script")

    def test_reject_measure(self):
        self.foreign("measure")

    def test_reject_claim(self):
        self.foreign("claim")

    def test_reject_judgment(self):
        self.foreign("judgment_event")

    def test_reject_source(self):
        copy=resolve(self.d,self.d["copies"]["claim"],"copy")
        copy["source"]=self.d["borrows"]["measure"]["source"]
        sync("share",self.d,("objects","甲copy-claim1","content"))
        with self.assertRaisesRegex(ValueError,"source binding"):
            sharing.borrow(self.d,"claim")

    def test_reject_batch_sibling(self):
        self.d["batch"][0]["private"]=reference(self.d["objects"]["丙D1"])
        self.assertEqual(sharing.batch(self.d,"甲",self.d["batch"]),"not_found")

    def keep(self,use):
        g=self.d["grants"][7]
        g["after_revoke"]="keep"
        item=g["items"][0]
        item["uses"]=[use]
        ref=item["select"]["ref"]
        self.assertTrue(sharing.decide(self.d,"乙",ref,use,"title"))
        self.assertFalse(sharing.decide(self.d,"乙",ref,use,"title",True,True))

    def test_reject_keep_borrow(self):
        self.keep("borrow")

    def test_reject_keep_export(self):
        self.keep("export")

    def archive(self,**changes):
        grant=live.script_grant(self.d,dict(id="run-a",study="乙"),ROOT)
        ref=grant["items"][0]["select"]["ref"]
        live.authorize_script(self.d,grant,ref)
        with self.assertRaisesRegex(ValueError,"archive"):
            live.authorize_script(self.d,grant,dict(ref,**changes))

    def test_reject_before_binding(self):
        ref=self.d["copies"]["definition"]
        resolve(self.d,ref,"copy")["before"]["name"]="other"
        sync("share",self.d,("objects","甲copy-definition1","content"))
        with self.assertRaisesRegex(ValueError,"source binding"):
            sharing.borrow(self.d,"definition")

    def test_reject_wrong_run(self):
        self.archive(id="run-b/estimate.py")

    def test_reject_wrong_bytes(self):
        self.archive(sha256=check.digest("other"))

    def exchanged(self,kind):
        a,b=self.d[kind]
        a["study"],b["study"]=b["study"],a["study"]
        with self.assertRaisesRegex(ValueError,kind+".study"):
            sharing.interrupted(self.d,kind)

    def test_reject_refusal_swap(self):
        self.exchanged("refusal")

    def test_reject_sweep_swap(self):
        self.exchanged("sweep")

    def test_equal_reordered(self):
        before=check.share(self.d)
        self.d["refusal"].reverse()
        self.d["sweep"].reverse()
        self.assertEqual(check.share(self.d),before)

    def test_reject_repeat_may(self):
        for row in self.d["targets"][2:]:
            row["target"]["scope"]["window"]="may"
        self.d["objects"]["乙june1"]["content"]["window"]="may"
        sync("share",self.d,("objects","乙june1","content"))
        with self.assertRaisesRegex(ValueError,"targets.*(product|dataset)"):
            check.share(self.d)

    def test_reject_repeat_merge(self):
        self.d["objects"]["乙fork11"]["content"]["steps"]=["merge"]
        sync("share",self.d,("objects","乙fork11","content"))
        with self.assertRaisesRegex(ValueError,"targets.*(product|fork)"):
            check.share(self.d)

    def test_reject_swap_runs(self):
        a,b=[resolve(self.d,t["events"][-1]["receipt"],"receipt") for t in self.d["targets"][:2]]
        a["rerun"],b["rerun"]=b["rerun"],a["rerun"]
        for key in ("乙outcome-may00","乙outcome-may10"):
            sync("share",self.d,("objects",key,"content"))
        with self.assertRaisesRegex(ValueError,"targets.*rerun"):
            check.share(self.d)

    def interrupt(self,ops):
        row=self.d["targets"][0]
        log=row["events"]
        start=next(i for i,e in enumerate(log) if e["op"]=="commit")
        del log[start:]
        for op in ops:
            log.append(dict(seq=len(log)+1,op=op,actor="researcher",
                            request_id=f"p:{check.digest(row['target'])[:40]}:{op}:v2"))
        self.assertEqual(check.share(self.d)["target_results"],["not_run"]+["changed"]*3)

    def test_vary_void(self):
        self.interrupt(["recover"])

    def test_vary_block(self):
        self.interrupt(["commit","publish","revoke","dispatch"])

    def recovery(self,ops):
        state=sharing.recovery(ops)
        self.assertEqual(state,("published",1,"撤回前已提交","blocked"))

    def test_equal_published_recover(self):
        self.recovery("prepare commit publish revoke dispatch recover".split())

    def test_equal_published_commit(self):
        self.recovery("prepare commit publish revoke dispatch commit".split())

    def test_equal_unpublished_recover(self):
        self.recovery("prepare commit revoke dispatch recover recover".split())


class Plans(unittest.TestCase):
    def setUp(self):
        self.d=data("explore")

    def early(self,name):
        rows=self.d["actions"]
        moved=[e for e in rows if e.get("proposal",{}).get("id")=="proposal-"+name]
        other=[e for e in rows if e not in moved]
        rows[:]=other[:7]+moved+other[7:]
        for i,e in enumerate(rows,1):
            e["seq"]=i
        with self.assertRaisesRegex(ValueError,"actions.*plan_version"):
            check.explore(self.d)

    def test_vary_stop_before_discovery(self):
        self.d["actions"]=[dict(e,seq=i) for i,e in enumerate(self.d["actions"][-2:],1)]
        out=check.explore(self.d)
        self.assertFalse(out["changed"])
        self.assertFalse(out["retained"])
        self.assertEqual(out["adaptive"],[])

    def test_reject_early_af(self):
        self.early("af")

    def test_reject_early_ae(self):
        self.early("ae")

    def test_reject_proposal_base(self):
        p=resolve(self.d,self.d["proposals"][0],"proposal")
        p["base"]=add(self.d,"baseline_input","other",dict(lever="dedupe",value="all"))
        sync("explore",self.d,("objects","甲proposal-ab1","content"))
        with self.assertRaisesRegex(ValueError,"actions.*base"):
            check.explore(self.d)

    def test_reject_no_evidence(self):
        self.d["discovery"]["evidence"]=""
        with self.assertRaisesRegex(ValueError,"discovery.*evidence"):
            check.explore(self.d)

    def wrong(self,value):
        self.d["objects"]["甲t011"]["content"]["value"]=value
        p=self.d["objects"]["甲all1"]["content"]
        p["old"]=self.d["challenge"]["test"]["combination"]["old"]=value
        sync("explore",self.d,("objects","甲t011","content"))
        self.assertEqual(exploration.proposal(self.d,self.d["challenge"]),"rejected")

    def test_vary_user_base(self):
        self.wrong("user")

    def test_vary_unknown_base(self):
        self.wrong("unknown")

    def test_vary_restore_selection(self):
        t=self.d["challenge"]["test"]
        p=resolve(self.d,t["proposal"],"proposal")
        for selection,expected in (("c00650","direct"),(None,"needs_setup")):
            p.clear()
            p.update(base=t["combination"]["base"],lever="restore_record",
                     add=["c00650"],selection=selection,parent=None)
            t["combination"]=deepcopy(p)
            sync("explore",self.d,("objects","甲all1","content"))
            self.assertEqual(exploration.proposal(self.d,self.d["challenge"]),expected)

    def test_vary_removed_selection(self):
        t=self.d["challenge"]["test"]
        p=resolve(self.d,t["proposal"],"proposal")
        p.clear()
        p.update(base=self.d["baseline"],lever="restore_record",add=["c00650"],parent=None)
        t["combination"]=deepcopy(p)
        sync("explore",self.d,("objects","甲all1","content"))
        result=check.derive("explore",self.d)
        self.assertEqual((result["challenge_state"],result["challenge_next"]),("needs_setup","先選一條記錄"))

    def test_vary_bad_parent(self):
        test=self.d["challenge"]["test"]
        p=resolve(self.d,test["proposal"],"proposal")
        p["parent"]=self.d["proposals"][0]
        test["combination"]=deepcopy(p)
        sync("explore",self.d,("objects","甲all1","content"))
        self.assertEqual(exploration.proposal(self.d,self.d["challenge"]),"rejected")

    def test_vary_unrelated(self):
        self.d["challenge"]["test"]["proposal"]=self.d["proposals"][1]
        self.assertEqual(exploration.proposal(self.d,self.d["challenge"]),"rejected")


class Paths(unittest.TestCase):
    def setUp(self):
        self.d=data("retro")

    def v2(self,name):
        return add(self.d,"material",name,self.d["sources"]["late"],2)

    def test_reject_late_parent(self):
        self.d["sources"]["summary"][4]=[self.v2("comment")]
        sync("retro",self.d,("sources","summary"))
        with self.assertRaisesRegex(ValueError,"then.*(available|sources)"):
            replay.fold(self.d,"then")

    def test_reject_fixed_new_base(self):
        self.d["natural_fixed"][0]["inputs"]=[self.v2("base")]
        with self.assertRaisesRegex(ValueError,"natural_fixed inputs"):
            check.retro(self.d)

    def test_vary_two_receipts(self):
        log=self.d["natural"]
        at=self.d["end"]
        rows=deepcopy(log[:4])
        late=self.d["materials"]["late"]
        judge=add(self.d,"judgment","later",dict(at=at,arm="natural",arm_version=1,batch=2))
        info=resolve(self.d,rows[1]["need"],"need")
        need=add(self.d,"need","later-need",dict(info,source="lab",items=[late]))
        for i,row in enumerate(rows,5):
            row.update(seq=i,at=at,batch=2)
            if "need" in row:
                row["need"]=need
            if "judgment" in row:
                row["judgment"]=judge
        rows[-1]["inputs"]=[late]
        log.extend(rows)
        out=check.retro(self.d)
        self.assertEqual((out["natural"],out["scored"]),([[],["comment"],["late"]],[False,False]))

    def technical(self,**change):
        material=self.d["materials"]
        step=dict(key="tech",role="technical",status="executed",op="replace",
                  inputs=[material["base"]],output=material["base"])
        for arm in self.d["paths"]:
            self.d["paths"][arm].insert(1,dict(step,**(change if arm=="then" else {})))
        return replay.paths(self.d)[0][0]

    def test_vary_technical_inputs(self):
        diff=self.technical(inputs=[self.d["materials"]["comment"]])
        self.assertEqual((diff["first"],diff["first_data_divergence"]),("tech","tech"))

    def test_equal_technical_op(self):
        diff=self.technical(op="restore")
        self.assertEqual(diff["first"],"sample")
        self.assertIsNone(diff["first_data_divergence"])

    def test_vary_technical_output(self):
        self.assertEqual(self.technical(output=self.d["materials"]["comment"])["first"],"tech")

    def test_vary_null_change(self):
        step=self.d["paths"]["then"][0]
        step.update(output=None,status="awaiting_authorization")
        out=check.retro(self.d)
        self.assertEqual(out["unknown_steps"]["then"],[step["key"]])
        self.assertFalse(out["same_change"])

    def test_vary_null_output(self):
        diff=self.technical(status="awaiting_authorization",output=None)
        self.assertEqual(diff["unknown"],["tech"])
        self.assertIn("未知",diff["note"])

    def test_vary_missing_model_step(self):
        self.d["model_step"]["change"]="m"
        with self.assertRaisesRegex(ValueError,"natural_fixed model"):
            check.retro(self.d)

    def test_reject_positive_pair(self):
        for item in self.d["traces"][:2]:
            values=resolve(self.d,item["estimate"],"estimate")["values"]
            values.update(dict.fromkeys(values,1))
            resolve(self.d,item["sentence"],"sentence")["text"]=f"樣本 {len(values)}，正例 {len(values)}"
            for k in ("estimate","sentence"):
                sync("retro",self.d,("objects","甲"+item[k]["id"]+"1","content"))
        with self.assertRaisesRegex(ValueError,"traces.*(estimate|values)"):
            check.retro(self.d)

    def test_reject_member(self):
        item=self.d["traces"][0]
        self.assertIn("sample",item)
        s=resolve(self.d,item["sample"],"sample")
        s["members"][0]="other"
        sync("retro",self.d,("objects","甲origin-sample1","content"))
        with self.assertRaisesRegex(ValueError,"sample.*members"):
            check.retro(self.d)

    def test_reject_one_value(self):
        item=self.d["traces"][4]
        resolve(self.d,item["estimate"],"input")["values"]["0"]=1
        sync("retro",self.d,("objects","甲v104-merge-estimate1","content"))
        with self.assertRaisesRegex(ValueError,"traces.estimate"):
            check.retro(self.d)

    def test_reject_same_study_receipts(self):
        a,b=self.d["traces"][:2]
        self.assertIn("receipt",a)
        a["receipt"],b["receipt"]=b["receipt"],a["receipt"]
        with self.assertRaisesRegex(ValueError,"traces.*receipt"):
            check.retro(self.d)

    def test_equal_time(self):
        before=check.retro(self.d)
        obj="甲then-result1"
        self.d["objects"][obj]["content"]["at"]=self.d["end"]
        sync("retro",self.d,("objects",obj,"content"))
        self.assertEqual(check.retro(self.d),before)


class Opinions(unittest.TestCase):
    def setUp(self):
        self.d=data("paper")
        self.log=self.d["rounds"][0]

    def test_reject_seat_opens_round(self):
        self.d["rounds"][0][6]["actor"]="Codex"
        with self.assertRaisesRegex(ValueError,"rounds.open actor"):
            check.paper(self.d)

    def test_reject_third_seat(self):
        self.log[8].update(actor="agy",seat="agy")
        with self.assertRaisesRegex(ValueError,"rounds.*(seat|own_opinion)"):
            check.paper(self.d)

    def test_reject_other_opinion(self):
        self.log[8]["own_opinion"]=self.log[4]["opinions"][0]
        with self.assertRaisesRegex(ValueError,"rounds.*own_opinion"):
            check.paper(self.d)

    def test_reject_old_pair(self):
        self.log[8]["pair"]=add(self.d,"structure_pair","previous",resolve(self.d,self.d["pair"],"pair"),0)
        with self.assertRaisesRegex(ValueError,"rounds.*pair"):
            check.paper(self.d)

    def action(self,action):
        before=check.paper(self.d)
        row=self.log[8]
        row["action"]=action
        out=check.paper(self.d)
        self.assertNotEqual(out,before)
        self.assertEqual(out["opinions"][0][0]["history"],["initial",action])
        self.assertEqual(out["opinions"][0][0]["original"],"total")

    def test_vary_withdraw(self):
        self.action("withdraw")

    def test_vary_retain(self):
        self.action("retain")


class Required(unittest.TestCase):
    def missing(self,name,path):
        from test_cases import field
        doc=data(name)
        parent,key=path.rsplit(".",1)
        del field(doc,parent)[key]
        with self.assertRaisesRegex(ValueError,re.escape(name+".json "+path)+" required"):
            check.derive(name,doc)

    def test_reject_sentence(self):
        self.missing("retro","traces.0.sentence")

    def test_reject_grant(self):
        self.missing("explore","actions.0.grant")

    def test_reject_receipt(self):
        last=len(data("share")["targets"][0]["events"])-1
        self.missing("share",f"targets.0.events.{last}.receipt")

    def test_reject_on(self):
        self.missing("paper","rounds.0.7.on")


if __name__=="__main__":
    import harness
    harness.main()
