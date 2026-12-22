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
import reviews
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

    def reply(self,key,study="乙",subject=None,extra=True,catalog=None):
        """Status and body of an operation that passed the independent audit."""
        row=contract.RULES["operations"][key]
        view=twins.projections(self.d,extra,viewer=study,catalog=catalog)
        actual=twins.response(key,row,view,study,subject)
        twins.validate(key,row,view,study,actual,subject)
        return actual["status"],actual["json"]

    def incoming(self):
        return {key.split("}")[-1]:self.reply(key)[0] for key in contract.RULES["operations"]
                if "/v1/share/incoming/" in key}

    def withdraw(self,use,name="R",version=2,to="乙"):
        """Take one use of one version away and leave every other grant alone."""
        for grant in self.d["grants"]:
            for item in grant["items"]:
                ref=item["select"]["ref"]
                if grant["to"]==to and (ref["id"],ref["version"])==(name,version) and use in item["uses"]:
                    item["uses"].remove(use)

    def test_equal_target_identities(self):
        status,body=self.reply("GET /v1/share/incoming")
        wanted={check.digest(t["target"])[:40]:t for t in self.d["targets"]}
        self.assertEqual((status,{i["target_id"] for i in body["items"]}),(200,set(wanted)))
        for tid,row in wanted.items():
            detail=self.reply("GET /v1/share/incoming/{target_id}",subject=tid)[1]
            self.assertEqual({k:detail["body"][k] for k in row["target"]},row["target"])
            for name in ("accept","keep"):
                self.assertEqual(self.reply("POST /v1/share/incoming/{target_id}/"+name,subject=tid)[1]["ref"],
                                 detail["ref"])
            self.assertEqual(self.reply("POST /v1/share/incoming/{target_id}/preview",subject=tid)[0],200)
            run=self.reply("POST /v1/share/incoming/{target_id}/rerun",subject=tid)[1]["run"]
            self.assertEqual(run,next(e["run"]["id"] for e in row["events"] if e["op"]=="rerun"))

    def test_vary_incoming_no_grants(self):
        self.assertEqual(set(self.incoming().values()),{200})
        self.d["grants"].clear()
        self.assertEqual(self.reply("GET /v1/share/incoming"),(200,{"items":[]}))
        self.assertEqual(set(self.incoming().values()),{404})

    def test_vary_incoming_no_borrow(self):
        self.withdraw("borrow")
        self.assertEqual(check.share(self.d)["target_results"],["restricted"]*4)
        self.assertEqual(len(self.reply("GET /v1/share/incoming")[1]["items"]),4)
        self.assertEqual(self.incoming(),{"":200,"/keep":200,"/preview":404,"/accept":404,"/rerun":404})

    def test_vary_incoming_no_run(self):
        self.withdraw("run")
        self.assertEqual(check.share(self.d)["target_results"],["restricted"]*4)
        self.assertEqual(self.incoming(),{"":200,"/keep":200,"/preview":200,"/accept":200,"/rerun":404})

    def test_vary_incoming_unauthorized(self):
        self.d["adoptions"]["乙"]["authorized"]=False
        self.assertEqual(self.incoming()["/rerun"],404)

    def test_reject_unregistered_target(self):
        # The same wrong identity sits in both directories, so comparing them finds nothing.
        for extra in (False,True):
            catalog=twins.catalog_for(self.d,extra)
            key=min(k for k,o in catalog.items() if o["kind"]=="target")
            planted=dict(catalog.pop(key),id="0"*40)
            catalog["乙"+"0"*40+"1"]=planted
            for name in ("GET /v1/share/incoming","GET /v1/share/incoming/{target_id}",
                         "POST /v1/share/incoming/{target_id}/accept","POST /v1/share/incoming/{target_id}/keep"):
                with self.assertRaisesRegex(ValueError,re.escape(name)):
                    self.reply(name,extra=extra,catalog=catalog)

    def test_vary_absent_target(self):
        for key in contract.RULES["operations"]:
            if "/v1/share/incoming/" in key:
                self.assertEqual(self.reply(key,subject="0"*40)[0],404)

    def test_reject_ignored_grants(self):
        real=twins.addressed
        full=deepcopy(self.d)
        self.d["grants"].clear()
        def ungated(view,route,row,study):
            view=twins.projections(full,True,viewer=study)
            return real(view,route,row,study)
        with patch.object(twins,"addressed",ungated):
            for key in ("GET /v1/share/incoming","GET /v1/share/incoming/{target_id}",
                        "POST /v1/share/incoming/{target_id}/keep","POST /v1/share/incoming/{target_id}/rerun"):
                with self.assertRaisesRegex(ValueError,re.escape(key)):
                    self.reply(key)

    COMPARE="GET /v1/share/propagations/{id}/compare"

    def test_reject_compare_roles(self):
        status,body=self.reply(self.COMPARE,"甲")
        self.assertEqual((status,[r["kind"] for r in body.values()]),(200,["borrow","rerun","target_result"]))
        for a,b in (("original_decision","original_result"),("original_result","corrected_result"),
                    ("original_decision","corrected_result")):
            swapped=dict(body)
            swapped[a],swapped[b]=body[b],body[a]
            with patch.object(twins,"compared",return_value=swapped):
                with self.assertRaisesRegex(ValueError,re.escape(self.COMPARE)+" "+a+" role"):
                    self.reply(self.COMPARE,"甲")

    def test_vary_compare_each_grant(self):
        items=self.d["grants"][-1]["items"]
        self.assertEqual(check.derive("share",self.d)["comparison"],[True]*3)
        for i in range(3):
            held=items.pop(i)
            self.assertEqual(check.derive("share",self.d)["comparison"],[k!=i for k in range(3)])
            self.assertEqual(self.reply(self.COMPARE,"甲")[0],404)
            items.insert(i,held)
        self.assertEqual(self.reply(self.COMPARE,"甲")[0],200)

    def test_vary_borrow_source(self):
        def kinds():
            return {i["ref"]["id"] for i in self.reply("GET /v1/share/borrows","甲")[1]["items"]}
        self.assertEqual(kinds(),{r["id"] for r in self.d["copies"].values()})
        self.withdraw("borrow","definition",1,"甲")
        self.assertEqual(kinds(),{r["id"] for k,r in self.d["copies"].items() if k!="definition"})
        self.assertEqual(self.reply("GET /v1/share/borrows/{id}","甲","copy-definition")[0],404)
        self.assertEqual(self.reply("GET /v1/share/borrows/{id}","甲","copy-claim")[0],200)

    def paragraph(self,**change):
        """Only this node differs. The legal node beside it lists R1.steps and stays readable."""
        main=self.d["objects"]["甲A1"]["content"]
        legal=dict(ref=reference(self.d["objects"]["甲R1"]),fields=["steps"],text="derived")
        for node,shown in ((legal,True),(dict(legal,**change),False)):
            main["paragraph"]=node
            sync("share",self.d,("objects","甲A1","content"))
            catalog=twins.catalog_for(self.d,True)
            view=twins.projections(self.d,True,viewer="乙",catalog=catalog)
            twins.validate_view(self.d,"乙",view,catalog)
            self.assertEqual("derived" in str(view["borrow"]),shown)
            self.assertNotIn("'丙'",str(view["borrow"]))
        # A producer that returned the node anyway is refused by the audit.
        next(x for x in view["borrow"] if x["ref"]["id"]=="A")["fields"]["paragraph"]=node
        with self.assertRaisesRegex(ValueError,"borrow"):
            twins.validate_view(self.d,"乙",view,catalog)

    def malformed(self,fields):
        self.paragraph(fields=fields)
        with self.assertRaisesRegex(ValueError,"objects.甲A1.content.paragraph.fields must list"):
            check.derive("share",self.d)

    def test_reject_fields_mapping(self):
        self.malformed({"steps":[self.d["objects"]["甲A1"]["content"]["nested"]]})

    def test_reject_fields_nested(self):
        self.malformed(["steps",[self.d["objects"]["甲A1"]["content"]["nested"]]])

    def test_reject_fields_text(self):
        self.malformed("steps")

    def test_vary_fields_sources(self):
        self.paragraph(sources=[self.d["objects"]["甲A1"]["content"]["nested"]])

    def test_vary_nested_sources(self):
        self.paragraph(note=[[dict(sources=[self.d["objects"]["甲A1"]["content"]["nested"]])]])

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

    def history(self,ops):
        """Rebuild the first target's log from operation names, keeping its receipts and request keys."""
        row=self.d["targets"][0]
        known={e["op"]:e for e in row["events"]}
        tid=check.digest(row["target"])[:40]
        row["events"]=[dict(known.get(op) or dict(op=op,actor="researcher",request_id=f"p:{tid}:{op}:v2"),seq=i)
                       for i,op in enumerate(ops.split(),1)]
        results=check.derive("share",self.d)["target_results"]
        effects=[op for op in ops.split() if op not in "preview check approve rerun result".split()]
        return sharing.recovery(effects)[:2],results

    PLAN="preview check approve prepare commit "

    def test_equal_recovered_target(self):
        straight=self.history(self.PLAN+"publish dispatch rerun result")
        self.assertEqual(straight,(("published",1),["changed"]*4))
        self.assertEqual(self.history(self.PLAN+"io_error recover dispatch rerun result"),straight)

    def test_equal_recovered_resend(self):
        self.assertEqual(self.history(self.PLAN+"io_error recover recover dispatch dispatch rerun result"),
                         (("published",1),["changed"]*4))

    def test_vary_recovered_revoked(self):
        self.assertEqual(self.history(self.PLAN+"io_error recover revoke dispatch"),
                         (("published",1),["not_run"]+["changed"]*3))

    def test_reject_recovered_revoked_rerun(self):
        with self.assertRaisesRegex(ValueError,"targets.rerun blocked"):
            self.history(self.PLAN+"io_error recover revoke dispatch rerun result")

    def test_reject_unpublished_dispatch(self):
        for ops in ("dispatch rerun result","io_error dispatch rerun result"):
            with self.assertRaisesRegex(ValueError,"targets.events order dispatch before publish"):
                self.history(self.PLAN+ops)

    def test_reject_skipped_plan_step(self):
        with self.assertRaisesRegex(ValueError,"targets.events order approve"):
            self.history("preview approve prepare commit publish dispatch rerun result")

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

    def exchange(self,a,b):
        """Exchange the whole event groups of two proposals and renumber the log."""
        rows=self.d["actions"]
        def group(name):
            return [e for e in rows[:-1] if e.get("proposal",{}).get("id")=="proposal-"+name]
        left,right=group(a),group(b)
        at=rows.index(left[0])
        rest=[e for e in rows if e not in left+right]
        rows[:]=[dict(e,seq=i) for i,e in enumerate(rest[:at]+right+left+rest[at:],1)]
        return next(e for e in rows if e["op"]=="discovery")

    def test_equal_original_order(self):
        out=check.derive("explore",self.d)
        self.assertEqual((out["first"],out["adaptive"],out["freedom"],out["counts"]),
                         (["ab","ac","ad"],["af","ae"],"df",[6,9]))
        self.assertEqual(out["order"],dict.fromkeys(("planned","dispatched","completed"),
                                                    ["ab","ac","ad","af","ae","df"]))

    def test_reject_stale_discovery_order(self):
        self.exchange("ac","ad")
        with self.assertRaisesRegex(ValueError,"actions.discovery first results in completion order"):
            check.derive("explore",self.d)

    def test_reject_stale_discovery_after(self):
        found=self.exchange("ac","ad")
        found["receipts"]=[found["receipts"][i] for i in (0,2,1)]
        with self.assertRaisesRegex(ValueError,"actions.discovery after last first result"):
            check.derive("explore",self.d)

    def test_vary_first_order(self):
        found=self.exchange("ac","ad")
        found["receipts"]=[found["receipts"][i] for i in (0,2,1)]
        self.d["discovery"]["after"]="ac"
        out=check.derive("explore",self.d)
        self.assertEqual((out["first"],out["counts"]),(["ab","ad","ac"],[6,9]))
        self.assertEqual(out["order"]["planned"][:3],["ab","ac","ad"])
        self.assertEqual(out["order"]["completed"][:3],["ab","ad","ac"])

    def test_vary_adaptive_order(self):
        self.exchange("af","ae")
        out=check.derive("explore",self.d)
        self.assertEqual(out["adaptive"],["ae","af"])
        self.assertEqual((out["order"]["planned"][3:5],out["order"]["dispatched"][3:5]),(["af","ae"],["ae","af"]))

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

    def test_reject_fixed_model_pair(self):
        self.assertEqual(check.retro(self.d)["fixed"],"matched")
        self.d["model_step"]["change"]=self.d["natural_fixed"][0]["change"]="n"
        with self.assertRaisesRegex(ValueError,"natural_fixed model binding.*paths.natural.model"):
            check.retro(self.d)

    def unfinished(self,key):
        step=next(s for s in self.d["paths"]["natural"] if s["key"]==key)
        step.update(status="awaiting_authorization",output=None)
        out=check.retro(self.d)
        self.assertEqual((out["fixed"],out["unknown_steps"]["natural"]),("unknown",[key]))

    def test_vary_fixed_model_awaiting(self):
        self.unfinished("model")

    def test_vary_fixed_sample_missing(self):
        self.unfinished("sample")

    def test_equal_fixed_later_step(self):
        self.d["paths"]["natural"][4].update(status="awaiting_authorization",output=None)
        self.assertEqual(check.retro(self.d)["fixed"],"matched")

    def test_reject_fixed_required_field(self):
        self.d["model_step"]["required_field"]="late"
        with self.assertRaisesRegex(ValueError,"model_step required_field"):
            check.retro(self.d)

    def versioned(self,name,**content):
        """Give only the later path a second version of one technical input."""
        obj=self.d["objects"]["甲"+name+"1"]
        other=add(self.d,obj["kind"],obj["id"],dict(deepcopy(obj["content"]),**content),2)
        step=dict(key="tech",role="technical",status="executed",op="replace",output=reference(obj))
        for arm,path in self.d["paths"].items():
            path.insert(1,dict(step,inputs=[other if arm=="then" else reference(obj)]))
        diff=replay.paths(self.d)[0][0]
        return diff["first"],diff["first_data_divergence"]

    def test_equal_technical_input_time(self):
        self.assertEqual(self.versioned("origin-result",at=self.d["end"]),("sample",None))

    def test_equal_technical_nested_time(self):
        result=self.d["objects"]["甲origin-result1"]["content"]
        later=add(self.d,"path_result","origin-result",dict(result,at=self.d["end"]),2)
        receipt=self.d["objects"]["甲origin-receipt0"]
        self.d["objects"]["甲origin-receipt1"]=dict(receipt,version=1)
        self.assertEqual(self.versioned("origin-receipt",result=later),("sample",None))

    def test_vary_technical_input_value(self):
        self.assertEqual(self.versioned("origin-result",value="1"),("tech","tech"))

    def test_vary_technical_input_estimand(self):
        self.assertEqual(self.versioned("origin-result",estimand="count"),("tech","tech"))

    def test_vary_technical_input_members(self):
        members=self.d["objects"]["甲origin-sample1"]["content"]["members"]
        self.assertEqual(self.versioned("origin-sample",members=["other"]+members[1:]),("tech","tech"))

    def relabel(self,path,role,**change):
        """Move one member to another identity. Its content and every outer digest stay valid."""
        item=self.d["traces"][list(self.d["paths"]).index(path)]
        ref=dict(item[role] if role in item else resolve(self.d,item["estimate"],"estimate")[role])
        obj=self.d["objects"].pop(ref["study"]+ref["id"]+str(ref["version"]))
        moved=dict(obj,**change)
        self.d["objects"][moved["study"]+moved["id"]+str(moved["version"])]=moved
        def replace(node):
            if isinstance(node,list):
                return any([replace(v) for v in node])
            if isinstance(node,dict):
                if node==ref:
                    node.update(reference(moved))
                    return True
                return any([replace(v) for v in node.values()])
            return False
        for key,holder in list(self.d["objects"].items()):
            if replace(holder["content"]):
                sync("retro",self.d,("objects",key,"content"))
        replace([self.d["traces"],self.d["paths"]])
        check.check_refs(self.d)
        with self.assertRaisesRegex(ValueError,r"retro.json traces."+role+" paths."+path+" "+
                                    {"study":"study","kind":"kind","id":"binding"}[next(iter(change))]):
            check.derive("retro",self.d)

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
        self.d["model_step"]["change"]="n"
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


def register_chains():
    names=list(data("retro")["paths"])
    for i,name in enumerate(names):
        suffix=name.replace("-","_")
        other=names[(i+1)%len(names)]
        for case,role,change in (("receipt_study","receipt",dict(study="丙")),
                                 ("model_kind","model",dict(kind="path_data")),
                                 ("model_path","model",dict(id=other+"-model",version=2)),
                                 ("estimate_path","estimate",dict(id=other+"-estimate",version=2))):
            def misplaced(self,name=name,role=role,change=change):
                self.relabel(name,role,**change)
            setattr(Paths,"test_reject_"+case+"_"+suffix,misplaced)


register_chains()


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

    def answer_agy(self):
        """Codex and agy sealed the same item. Only the identity of the opinion separates them."""
        codex,agy=self.log[2]["opinions"][0],self.log[4]["opinions"][0]
        self.assertEqual(*[resolve(self.d,r,"opinion")["item"] for r in (codex,agy)])
        self.log[7].update(on=agy,evidence=resolve(self.d,agy,"opinion")["evidence"])
        return codex,agy

    def test_reject_repointed_reply(self):
        self.answer_agy()
        with self.assertRaisesRegex(ValueError,"rounds.reply identity"):
            check.derive("paper",self.d)

    def test_vary_new_reply(self):
        before=check.derive("paper",self.d)["opinions"][0]
        codex,agy=self.answer_agy()
        row=self.log[7]
        self.log[8]["reply"]=row["id"]=reviews.reply_id(row)
        after=check.derive("paper",self.d)["opinions"][0]
        self.assertEqual((before[0]["reply"]["on"],after[0]["reply"]["on"]),(codex,agy))
        self.assertNotEqual(before[0]["reply"]["id"],after[0]["reply"]["id"])
        self.assertEqual(after[0]["reply"],dict(id=row["id"],on=agy,evidence=row["evidence"],
                                                pair=self.d["pair"],structure=row["structure"]))
        for out in (before,after):
            self.assertEqual((out[0]["opinion"],out[0]["original"],out[0]["current"]),
                             (self.log[0]["opinions"][0],"total","draft"))
        self.assertEqual(before[1:],after[1:])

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
