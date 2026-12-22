"""Independent semantic counterexamples, including equivalent permutations."""
from copy import deepcopy
from pathlib import Path
import sys
import unittest

sys.dont_write_bytecode = True
ROOT=Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
import check
import contract
import exploration
import replay
import sharing
import twins
from harness import Isolated
from records import reference, resolve
from test_census import sync


class Maps(Isolated,unittest.TestCase):
    def test_below_interval_crosses_zero(self):
        data=check.read(ROOT/"atlas.json")
        self.assertEqual(check.atlas(data)["intervals"][4],"below")
        data["targets"][4]["results"][0]=[1,-1,1]
        self.assertEqual(check.derive("atlas",data)["intervals"][4],"contains_zero")
        self.mutate("atlas",["targets",4,"results",0],[1,-1,1],"targets.4","interval")

    def test_unregistered_interval_touches_zero(self):
        data=check.read(ROOT/"atlas.json")
        self.assertEqual(check.atlas(data)["intervals"][11],"unregistered")
        data["targets"][11]["results"][0]=[1,0,1]
        self.assertEqual(check.derive("atlas",data)["intervals"][11],"contains_zero")
        self.mutate("atlas",["targets",11,"results",0],[1,0,1],"targets.11","interval")

    def test_cells_partition(self):
        data=check.read(ROOT/"atlas.json")
        result=check.atlas(data)
        self.assertTrue(set(result["states"])<=set(result["cell"]))
        self.assertEqual(result["combination_states"][14],"mixed")
        self.assertEqual(result["cell"][16],"mixed")
        self.assertEqual(result["cell"][13:16],["not_applicable","not_applicable","protected"])

    def test_duplicate_cell(self):
        data=check.read(ROOT/"atlas.json")
        data["cells"][0].append(1)
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(data)

    def test_nonzero_not_supported_below_threshold(self):
        self.assertEqual(check.target([[1,1,3]],[],[],5),"unresolved")
        self.assertEqual(check.target([[1,1,3]],[],[],1),"supported")

    def test_unregistered(self):
        self.assertEqual(check.target([[1,11,12]],[],[]),"unresolved")
        self.assertEqual(check.target([[1,11,12]],[],[],5),"supported")


class Sharing(unittest.TestCase):
    def setUp(self):
        self.d=check.read(ROOT/"share.json")
        self.catalog=twins.catalog_for(self.d,True)

    def view(self,s="甲"):
        return twins.projections(self.d,True,viewer=s,catalog=self.catalog)

    def route(self,key,study="甲",change=None):
        row=contract.RULES["operations"][key]
        v=self.view(study)
        reply=twins.response(key,row,v,study)
        twins.validate(key,row,v,study,reply)
        if change:
            change(reply)
            with self.assertRaises(ValueError) as err:
                twins.validate(key,row,v,study,reply)
            self.assertIn(key,str(err.exception))
        return reply

    def test_subject(self):
        self.assertNotEqual(self.route("GET /v1/maps/{id}"),self.route("GET /v1/retro/{id}"))

    def test_dispatch(self):
        self.assertEqual(set(self.route("POST /v1/explorations/{id}/dispatch","乙")["json"]),{"run"})

    def test_rerun(self):
        self.assertEqual(set(self.route("POST /v1/share/incoming/{target_id}/rerun","乙")["json"]),{"run"})

    def test_hidden_field(self):
        self.route("GET /v1/maps/{id}",change=lambda r:r["json"].update(extra="丁"))

    def test_hidden_header(self):
        self.route("GET /v1/maps",change=lambda r:r["headers"].update(extra="丁"))

    def test_hidden_count(self):
        self.route("GET /v1/retro",change=lambda r:r["json"].update(restricted=1))

    def test_hidden_error(self):
        self.route("GET /v1/share/incoming",change=lambda r:r["json"].update(error="丁"))

    def test_hidden_vs_missing(self):
        v=self.view()
        self.assertEqual(v["direct"],v["missing"])
        v["direct"]=dict(v["direct"],error="hidden")
        with self.assertRaisesRegex(ValueError,"direct"):
            twins.validate_view(self.d,"甲",v,self.catalog)

    def test_derived_source(self):
        body=self.d["objects"]["甲A1"]["content"]
        body.update(sources=[body["nested"]],text="restricted")
        sync("share",self.d,("objects","甲A1","content"))
        self.assertNotIn("restricted",str(self.view("乙")["detail"]))
        self.assertNotIn("丙",str(self.view("乙")["detail"]))

    def test_nested_paragraph(self):
        body=self.d["objects"]["甲A1"]["content"]
        body.update(paragraph=dict(sources=[body["nested"]],text="restricted"))
        sync("share",self.d,("objects","甲A1","content"))
        self.assertEqual(self.view("乙")["detail"]["fields"],{"title":"更新"})

    def test_search_without_excerpt(self):
        self.assertNotIn("excerpt",str(self.view()["list"]))

    def test_compare_only(self):
        self.assertEqual(set(self.view()["comparison"][0]["fields"]),{"estimates","definitions"})

    def test_remove_confirmed(self):
        v=self.view("戊")
        del v["similar"][0]["fields"]["excerpt"]
        with self.assertRaisesRegex(ValueError,"excerpt"):
            twins.validate_view(self.d,"戊",v,self.catalog)

    def test_unconfirmed(self):
        v=self.view("戊")
        self.d["objects"]["乙B1"]["content"]["confirmed"]=False
        sync("share",self.d,("objects","乙B1","content"))
        v["similar"][0]["ref"]=reference(self.d["objects"]["乙B1"])
        with self.assertRaisesRegex(ValueError,"excerpt"):
            twins.validate_view(self.d,"戊",v,self.catalog)

    def test_ungranted_excerpt(self):
        v=self.view("戊")
        self.d["grants"][10]["items"][0]["level"]="summary"
        with self.assertRaisesRegex(ValueError,"excerpt"):
            twins.validate_view(self.d,"戊",v,self.catalog)

    def test_remove_claim_borrow(self):
        for g in self.d["grants"]:
            item=g["items"][0]
            if item["select"]["ref"]["kind"]=="claim" and "borrow" in item["uses"]:
                item["uses"].remove("borrow")
        self.assertIsNone(check.share(self.d)["borrow"]["claim"]["copy"])

    def test_no_ji_binding(self):
        self.d["adoptions"]["己"]["run"]=self.d["adoptions"]["乙"]["run"]
        with self.assertRaisesRegex(ValueError,"己.*binding"):
            check.share(self.d)

    def test_prepared_interruption(self):
        self.assertEqual(check.recover(["prepare","recover"]),"void")

    def test_recommit_after_revoke(self):
        self.assertEqual(sharing.recovery(["prepare","commit","publish","revoke","commit","recover"]),
                         ("published",1,"撤回前已提交","blocked"))

    def test_recovery_after_revoke(self):
        self.assertEqual(sharing.recovery(["prepare","commit","revoke","recover","recover"]),
                         ("published",1,"撤回前已提交","blocked"))

    def test_unwritable(self):
        ops=["prepare","commit","io_error"]
        self.assertEqual(check.recover(ops),"pending")
        self.assertEqual(sharing.recovery(ops+["recover","recover"]),("published",1,None,"allowed"))

    def test_recheck_before_commit(self):
        self.assertEqual(check.recover(["prepare","revoke","commit"]),"void")

    def test_second_fork_retry(self):
        self.retry_target(1)

    def test_second_dataset_retry(self):
        self.retry_target(2)

    def test_second_dataset_fork_retry(self):
        self.retry_target(3)

    def test_target_retry(self):
        self.retry_target(0)

    def retry_target(self,index):
        rows=self.d["targets"]
        statuses=check.share(self.d)["propagation"]
        expected=sharing.targets(self.d,statuses)
        rows[index]["events"].append(dict(rows[index]["events"][-1],seq=len(rows[index]["events"])+1))
        self.assertEqual(sharing.targets(self.d,statuses),expected)
        self.assertEqual(len(expected),4)

    def test_other_fork_receipt(self):
        row=self.d["targets"][1]
        row["events"][-1]["request_id"]=self.d["targets"][0]["events"][-1]["request_id"]
        with self.assertRaisesRegex(ValueError,"targets.request_id"):
            check.share(self.d)

    def test_refusal_deleted_study(self):
        del self.d["refusal"][0]["study"]
        with self.assertRaisesRegex(ValueError,"refusal.study"):
            check.share(self.d)

    def test_sweep_deleted_study(self):
        del self.d["sweep"][0]["study"]
        with self.assertRaisesRegex(ValueError,"sweep.study"):
            check.share(self.d)

    def test_missing_and_unseen_batch(self):
        row=self.d["batch"][0]["items"][1]
        row["ref"]=reference(self.d["objects"]["丙D1"])
        self.assertEqual(sharing.batch(self.d,"甲",self.d["batch"]),"not_found")
        row["ref"]["id"]="absent"
        self.assertEqual(sharing.batch(self.d,"甲",self.d["batch"]),"not_found")


class Explore(unittest.TestCase):
    def setUp(self):
        self.d=check.read(ROOT/"explore.json")
        self.chosen=["ab","ac","ad","af","ae","df","B"]

    def test_unknown_grant(self):
        self.d["actions"][0]["grant"]["id"]="unknown"
        with self.assertRaisesRegex(ValueError,"actions.grant not_found"):
            check.explore(self.d)

    def test_other_proposal(self):
        self.d["actions"][0]["grant"]=self.d["actions"][4]["grant"]
        with self.assertRaisesRegex(ValueError,"grant wrong proposal"):
            check.explore(self.d)

    def test_two_grants_one_slot(self):
        result=exploration.dispatch(self.d,self.chosen,self.d["actions"][:2])
        self.assertEqual(result["results"],["registered","occupied"])
        self.assertEqual(result["spent"],[1,6,2])

    def test_stop_without_execution(self):
        self.d["actions"]=[dict(r,seq=i+1) for i,r in enumerate(self.d["actions"][-2:])]
        result=check.explore(self.d)
        self.assertEqual(result["registrations"],0)
        self.assertEqual(result["counts"],[0,15])
        self.assertIsNone(result["override"][-1])

    def test_ten_two_sixes(self):
        log=exploration.dispatch(self.d,self.chosen,self.d["caps_actions"],dict(runs=2,cost=10,minutes=4))
        self.assertEqual(log["results"],["registered","exploration_budget"])
        self.assertEqual(log["available"],[1,4,2])

    def test_refund(self):
        first=self.d["actions"][0]
        log=exploration.dispatch(self.d,self.chosen,[first,dict(seq=2,op="void",actor="researcher",
                                                                proposal=first["proposal"])])
        self.assertEqual(log["spent"],[0,0,0])

    def test_void_after_override(self):
        dispatch=self.d["actions"][-5]
        out=exploration.dispatch(self.d,self.chosen,[dict(dispatch,seq=1),
            dict(seq=2,op="void",actor="researcher",proposal=dispatch["proposal"])])
        self.assertEqual(out["spent"],[0,0,0])
        self.assertEqual(out["override_balance"],[6,36,12])

    def test_minutes(self):
        log=exploration.dispatch(self.d,self.chosen,self.d["caps_actions"],dict(runs=2,cost=12,minutes=3))
        self.assertEqual(log["registrations"],1)

    def test_run_seen(self):
        self.d["attention"][4][2]="days"
        out=check.explore(self.d)
        self.assertEqual(out["attention"][0],"already_seen")
        self.assertEqual(out["hits"],[[5,"Claude","run"]])

    def test_no_judgment(self):
        self.d["attention"][0][1]="filter"
        self.assertEqual(check.explore(self.d)["attention"][0],"cannot_verify")

    def test_discontinuous(self):
        self.d["record_seq"][-1]+=1
        self.assertEqual(check.explore(self.d)["attention"][0],"cannot_verify")

    def test_no_test(self):
        self.d["challenge"]["test"]=None
        self.assertFalse(check.explore(self.d)["challenge"])

    def test_other_proposal_reference(self):
        self.d["challenge"]["test"]["proposal"]=self.d["proposals"][0]
        self.assertFalse(check.explore(self.d)["challenge"])

    def test_selection_reason_independent(self):
        self.d["setup"]["selection"]="record"
        self.restore_without_selection()
        self.assertIsNone(check.explore(self.d)["setup_reason"])

    def test_restore_without_selection(self):
        self.restore_without_selection()

    def restore_without_selection(self):
        t=self.d["challenge"]["test"]
        p=resolve(self.d,t["proposal"],"proposal")
        p.clear()
        p.update(lever="restore_record",base=self.d["baseline"],selection="c00650",add=["c00650"],parent=None)
        t["combination"]=p
        sync("explore",self.d,("objects","甲all1","content"))
        self.assertEqual(exploration.proposal(self.d,self.d["challenge"]),"direct")
        p["selection"]=None
        sync("explore",self.d,("objects","甲all1","content"))
        self.assertEqual(exploration.proposal(self.d,self.d["challenge"]),"needs_setup")
        out=check.explore(self.d)
        self.assertEqual(out["challenge_state"],"needs_setup")
        self.assertEqual(out["challenge_next"],"先選一條記錄")


class Replay(unittest.TestCase):
    def setUp(self):
        self.d=check.read(ROOT/"retro.json")

    def test_now_order(self):
        result=check.retro(self.d)
        self.d["now"][-1]["inputs"].reverse()
        self.assertEqual(check.retro(self.d),result)

    def test_now_second(self):
        log=self.d["now"]
        log.extend([dict(e,seq=e["seq"]+3,batch=2) for e in log])
        with self.assertRaisesRegex(ValueError,"now.*only one"):
            replay.fold(self.d,"now")

    def test_now_without_comment(self):
        self.d["now"][-1]["inputs"].remove(self.d["materials"]["comment"])
        with self.assertRaisesRegex(ValueError,"now.*inputs"):
            replay.fold(self.d,"now")

    def test_now_revoked(self):
        self.d["access"]["comment"]=False
        with self.assertRaisesRegex(ValueError,"now.*inputs"):
            replay.fold(self.d,"now")

    def test_now_foreign(self):
        self.d["owners"]["comment"]="then"
        with self.assertRaisesRegex(ValueError,"now.*foreign_arm"):
            replay.fold(self.d,"now")

    def test_natural_other_parent(self):
        self.d["sources"]["comment"][4].append(self.d["materials"]["slow"])
        self.d["owners"]["slow"]="now"
        sync("retro",self.d,("sources","comment"))
        with self.assertRaisesRegex(ValueError,"natural.*sources"):
            replay.fold(self.d,"natural")

    def test_reused_need(self):
        log=self.d["natural"]
        from records import add
        judge=dict(log[0],seq=5,batch=2,at=log[-1]["at"])
        judge["judgment"]=add(self.d,"judgment","later",dict(arm="natural",arm_version=1,
                                                              batch=2,at=judge["at"]))
        log.extend([judge,dict(log[1],seq=6,batch=2,at=judge["at"]),
                    dict(log[2],seq=7,batch=2,at=judge["at"]),
                    dict(log[3],seq=8,batch=2,judgment=judge["judgment"])])
        with self.assertRaisesRegex(ValueError,"natural.*need"):
            replay.fold(self.d,"natural")

    def test_natural_repeat(self):
        log=self.d["natural"]
        judge=dict(log[0],seq=5,batch=2,at=log[-1]["at"])
        from records import add
        judge["judgment"]=add(self.d,"judgment","later",dict(arm="natural",arm_version=1,
                                                              batch=2,at=judge["at"]))
        log.extend([judge,dict(log[-1],seq=6,batch=2,judgment=judge["judgment"])])
        with self.assertRaisesRegex(ValueError,"natural.*need"):
            replay.fold(self.d,"natural")

    def combined(self):
        log=self.d["natural"]
        info=resolve(self.d,log[1]["need"],"need")
        info["items"].append(self.d["materials"]["summary"])
        sync("retro",self.d,("objects","甲raw-request1","content"))
        log[-1]["inputs"]=list(reversed(info["items"]))
        log[-1]["at"]="2026-01-02T05:00:00Z"
        self.assertEqual(replay.fold(self.d,"natural"),([["comment","summary"]],[False]))

    def test_one_need_no_forecast(self):
        self.combined()

    def test_natural_missing_source(self):
        self.combined()
        self.d["natural"][-1]["inputs"].remove(self.d["materials"]["comment"])
        with self.assertRaisesRegex(ValueError,"need_mismatch"):
            replay.fold(self.d,"natural")

    def test_natural_foreign(self):
        self.combined()
        self.d["owners"]["comment"]="then"
        with self.assertRaisesRegex(ValueError,"not_released"):
            replay.fold(self.d,"natural")

    def test_natural_revoked(self):
        self.combined()
        self.d["access"]["comment"]=False
        with self.assertRaisesRegex(ValueError,"not_released"):
            replay.fold(self.d,"natural")

    def fixed_reject(self,key):
        self.d["natural_fixed"][0][key]=1
        with self.assertRaisesRegex(ValueError,"natural_fixed"):
            check.retro(self.d)

    def test_fixed_forecast(self):
        self.fixed_reject("forecast")

    def test_fixed_release(self):
        self.fixed_reject("batch")

    def test_fixed_score(self):
        self.fixed_reject("score")

    def test_fixed_data(self):
        self.d["natural_fixed"][0]["inputs"].append(self.d["materials"]["comment"])
        with self.assertRaisesRegex(ValueError,"natural_fixed inputs"):
            check.retro(self.d)

    def test_fixed_setup(self):
        self.d["model_step"]["required_field"]="comment"
        self.assertEqual(check.retro(self.d)["fixed"],"needs_setup")

    def test_insert(self):
        diff=check.divergence([["change",1],["result",0]],[["change",2],["insert",1],["result",1]])
        self.assertEqual(diff["first"],"insert")
        self.assertEqual(diff["first_result_divergence"],"result")

    def test_numbered_human(self):
        diff=check.divergence([["change:14",1]],[["change:14",2]])
        self.assertEqual(diff["human_change"],["change:14"])
        self.assertFalse(diff["choice"])

    def test_unfinished(self):
        diff=check.divergence([["a",1],["b",0]],[["b",1]],finished=False)
        self.assertEqual(diff["unknown"],["a"])
        self.assertIn("未知",diff["note"])

    def test_missing(self):
        diff=check.divergence([["a",1]],[["a",1],["b",2]],missing=["b"])
        self.assertEqual(diff["unknown"],["b"])
        self.assertNotIn("first",diff)

    def test_skip(self):
        diff=check.divergence([["a",1],["b",0]],[["b",0]],finished=False,skip=["a"])
        self.assertEqual(diff["first"],"a")

    def technical(self,value):
        left=[dict(key="tech",role="technical",status="executed",output={"value":1}),
              dict(key="model",role="choice",status="executed",output={"value":"a"})]
        right=deepcopy(left)
        right[0].update(operation="other",output={"value":value})
        right[1]["output"]["value"]="b"
        return check.divergence(left,right)

    def test_technical_first(self):
        diff=self.technical(2)
        self.assertEqual((diff["first"],diff["category"]),("tech","data"))
        self.assertEqual(diff["first_choice_divergence"],"model")

    def test_technical_equivalent(self):
        diff=self.technical(1)
        self.assertEqual(diff["first"],"model")
        self.assertIsNone(diff["first_data_divergence"])

    def test_result_time(self):
        row=dict(key="result",role="result",status="executed",output={"value":1,"at":"01:00"})
        other=dict(row,output={"value":1,"at":"04:00"})
        self.assertNotIn("first",check.divergence([row],[other]))

    def test_other_trace(self):
        d=check.read(ROOT/"retro.json")
        d["traces"][0],d["traces"][4]=d["traces"][4],d["traces"][0]
        with self.assertRaisesRegex(ValueError,"retro.json traces.*binding"):
            check.derive("retro",d)

    def test_wrong_estimate(self):
        self.d["traces"][0]["estimate"]=self.d["traces"][4]["estimate"]
        with self.assertRaisesRegex(ValueError,"traces.estimate"):
            check.retro(self.d)


class Paper(unittest.TestCase):
    def setUp(self):
        self.d=check.read(ROOT/"paper.json")

    def test_absent_codex(self):
        self.d["rounds"][1][2].update(op="absent",opinions=[])
        with self.assertRaisesRegex(ValueError,"rounds.on"):
            check.paper(self.d)

    def test_absent_with_reply(self):
        self.d["rounds"][1][7].update(actor="agy",seat="agy",structure=self.d["rounds"][1][5]["structure"])
        with self.assertRaisesRegex(ValueError,"reply absent"):
            check.paper(self.d)

    def test_absent_opinion(self):
        self.d["rounds"][1][5]["opinions"]=self.d["rounds"][0][5]["opinions"]
        with self.assertRaisesRegex(ValueError,"absent opinions"):
            check.paper(self.d)

    def test_unknown_opinion(self):
        self.d["rounds"][0][7]["on"]["id"]="missing"
        with self.assertRaisesRegex(ValueError,"on opinion"):
            check.paper(self.d)

    def test_assistant_mechanism(self):
        self.d["decisions"][0]["actor"]="Codex"
        with self.assertRaisesRegex(ValueError,"decisions.*actor"):
            check.paper(self.d)

    def test_stale_pair(self):
        from records import add
        pair=deepcopy(resolve(self.d,self.d["pair"],"pair"))
        pair["deadline"]="2026-07-20T12:00:00Z"
        self.d["history"]["review_pair"]=add(self.d,"structure_pair","revised",pair,0)
        with self.assertRaisesRegex(ValueError,"review_pair stale"):
            check.paper(self.d)


class Schema(unittest.TestCase):
    def remove(self,key,section,field):
        row=deepcopy(contract.RULES["operations"][key])
        if section=="request":
            del row["request"][field]
        else:
            del row["responses"][section][field]
        with self.assertRaises(ValueError) as exc:
            contract.operation(key,row)
        self.assertIn(field,str(exc.exception))
        self.assertIn(key,str(exc.exception))

    def test_forecast_batch(self):
        self.remove("POST /v1/retro/{id}/arms/{arm}/forecast","request","body:/batch")

    def test_divergence_category(self):
        self.remove("GET /v1/retro/{id}/compare","study","category")

    def test_divergence(self):
        self.remove("ariadne retro compare","study","first_divergence")

    def test_changes_cause(self):
        self.remove("GET /v1/maps/{id}/changes","study","items/*/cause")

    def test_changes_at(self):
        self.remove("GET /v1/maps/{id}/changes","study","items/*/at")

    def test_changes_seq(self):
        self.remove("GET /v1/maps/{id}/changes","study","items/*/seq")

    def test_changes_cell(self):
        self.remove("GET /v1/maps/{id}/changes","study","items/*/cell")

    def test_changes_from(self):
        self.remove("GET /v1/maps/{id}/changes","study","items/*/from")

    def test_changes_to(self):
        self.remove("GET /v1/maps/{id}/changes","study","items/*/to")

    def test_study(self):
        self.remove("POST /v1/views","request","body:/study")

    def test_selector(self):
        self.remove("POST /v1/share/grants","request","body:/items/*/select/ref")

    def test_ruleset(self):
        self.remove("POST /v1/share/propagations/{id}/replacement","request","body:/ruleset")

    def test_received(self):
        self.remove("POST /v1/retro/{id}/arms/natural/needs/{nid}/receive","request","body:/refs/*")

    def test_every_field(self):
        for key,row in contract.RULES["operations"].items():
            for section,fields in dict(row["responses"],request=row["request"]).items():
                for field in fields:
                    self.remove(key,section,field)


    def test_missing_cell_0(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][0]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_1(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][1]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_2(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][2]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_3(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][3]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_4(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][4]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_5(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][5]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_6(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][6]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_7(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][7]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_8(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][8]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_9(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][9]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_10(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][10]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_11(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][11]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_12(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][12]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_13(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][13]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_14(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][14]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_15(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][15]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)

    def test_missing_cell_16(self):
        doc=check.read(ROOT/"atlas.json")
        del doc["cells"][16]
        with self.assertRaisesRegex(ValueError,"cells"):
            check.atlas(doc)


if __name__=="__main__":
    import harness
    harness.main()
