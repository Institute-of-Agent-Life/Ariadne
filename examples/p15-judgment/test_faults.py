"""Synthetic boundary cases. Compare actual reducers on two inputs, never a stored claim."""
from copy import deepcopy
from pathlib import Path
import sys
import unittest

ROOT=Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
sys.dont_write_bytecode=True
import check
import policy
import replay
import records
from common import Invalid,read,encode,digest

DATA={k:read(ROOT/(k+".json")) for k in check.FUNCTIONS}


def run(key, edit=None):
    d=deepcopy(DATA[key])
    if edit:
        edit(d)
    return check.FUNCTIONS[key](d)


class Faults(unittest.TestCase):
    def test_future_unrelated_sentence(self):
        self.assertTrue(run("branches")["hidden"])
        with self.assertRaisesRegex(Invalid,"reads.copy.*cut"):
            run("branches",lambda d:d["reads"]["copy"].append(d["chronological"][-2]))

    def test_branch_node_aliases(self):
        def edit(d):
            alias={k:"renamed-"+k for k in d["graph"]}
            d["graph"]={alias[k]:[alias[x] for x in v] for k,v in d["graph"].items()}
            d["chronological"]=[alias[x] for x in d["chronological"]]
            for p in d["planned"]:
                p["evidence"]=alias[p["evidence"]]
            d["origin"]=alias[d["origin"]]
            for r in d["materials"].values():
                r["evidence"]=alias[r["evidence"]]
            d["rediscovery"]["evidence"]=alias[d["rediscovery"]["evidence"]]
            for name,material in d["reads"].items():
                d["reads"][name]=[alias[x] for x in material]
            d["intervention"]=[[alias.get(x,x) for x in a] for a in d["intervention"]]
        initial=run("branches")
        changed=run("branches",edit)
        self.assertEqual(changed["arms"],initial["arms"])
        self.assertEqual(changed["trace"],["renamed-"+t for t in initial["trace"]])

    def test_per_channel_digest(self):
        self.assertTrue(run("branches")["hidden"])
        with self.assertRaisesRegex(Invalid,"reads.copy.*sha256"):
            run("branches",lambda d:d.update(received_refs={"copy":[dict(
                study="research",kind="panel_material",id="欄義",version=1,sha256="a"*64)]}))

    def test_rating_wrong_version(self):
        import panel
        data=deepcopy(DATA["panel"])
        store,rows=panel.rating_records(data)
        self.assertEqual(panel.read_ratings(store,rows,data)["甲"]["Codex"],80)
        rows[0]["rubric"]["version"]+=50
        with self.assertRaisesRegex(Invalid,"rubric.*missing version"):
            panel.read_ratings(store,rows,data)

    def test_rating_known_from_exposure(self):
        import panel
        data=deepcopy(DATA["panel"])
        store,rows=panel.rating_records(data)
        self.assertEqual(panel.read_ratings(store,rows,data)["乙"]["agy"],79)
        rows[0]["known_result"]=True
        with self.assertRaisesRegex(Invalid,"known_result.*exposure"):
            panel.read_ratings(store,rows,data)

    def test_rating_repeated_identity(self):
        import panel
        data=deepcopy(DATA["panel"])
        store,rows=panel.rating_records(data)
        self.assertEqual(panel.read_ratings(store,rows,data)["乙"]["agy"],79)
        with self.assertRaisesRegex(Invalid,"rating.*duplicate"):
            panel.read_ratings(store,rows+[rows[0]],data)

    def test_overview_items_seat(self):
        data=deepcopy(DATA["daily"])
        self.assertEqual(policy.daily(data)["equal"],22)
        for phase in ("before","after"):
            work=data[phase]
            work["files"]["daily/overview.json"]["items"].append({"seat":"agy"})
            entry=next(r for r in work["responses"] if r["route"]=="GET /v1/overview")
            entry["body"]=deepcopy(work["files"]["daily/overview.json"])
        with self.assertRaisesRegex(Invalid,"GET /v1/overview.*seat"):
            policy.daily(data)

    def test_snapshot_selection_alias(self):
        data=deepcopy(DATA["habits"])
        row=data["judgments"][1]
        data["decisions"]["renamed"]=data["decisions"].pop(row["id"])
        row["id"]="renamed"
        p=policy.preview_inputs(data)
        change=policy.revisions(data)["items"]["preview"]
        self.assertEqual(change["items"],p["items"]+["renamed"])

    def test_alternate_correction_ids(self):
        def rename(d):
            for k in ("effective","supersedes","restore"):
                d[k]={"alias-"+name:scope for name,scope in d[k].items()}
        self.assertEqual(run("habits",rename),run("habits"))

    def test_selected_judgment_order(self):
        def reverse(d):
            d["judgments"].reverse()
        self.assertEqual(run("habits",reverse)["ranking"],run("habits")["ranking"])

    def test_observer_bad_score(self):
        self.assertEqual(run("panel")["ranking"]["counts"],[12,9])
        def change(d):
            d["exposures"].append({"seat":"Codex","kind":"result"})
            d["scores"]["甲"][d["invited"].index("Codex")]=False
        with self.assertRaisesRegex(Invalid,"scores.*integer"):
            run("panel",change)

    def test_unknown_action_trigger(self):
        context=dict(task="discuss",trigger="pause")
        self.assertFalse(replay.remind(context,dict(allow=dict(mode="only",when=["pause"])),[],False))

    def test_dagger_no_entry(self):
        route="POST /v1/habits/corrections/{id}/scope"
        self.assertEqual(run("decisions")["matrix"][route][1],"reject")
        with self.assertRaisesRegex(Invalid,"scope.*cli"):
            run("decisions",lambda d:d["operations"][route].update(cli=None))

    def test_dagger_kept_undecided(self):
        self.assertEqual(records.decide("researcher","habit decide"),"preview_requires_desktop")
        self.assertEqual(records.decide("researcher","habit decide",("kept","undecided")),"ok")
        self.assertEqual(records.decide("simulation","habit decide",("kept","undecided")),"simulation_cannot_decide")

    def test_dagger_wrong_error(self):
        self.assertEqual(records.decide("simulation","habit edit"),"simulation_cannot_decide")
        self.assertEqual(run("decisions")["dagger"][:2],
                         ["simulation_cannot_decide","preview_requires_desktop"])
        with self.assertRaisesRegex(Invalid,"edit.*simulation_cannot_decide"):
            run("decisions",lambda d:d["operations"]["POST /v1/habits/corrections/{id}/edit"].update(
                principals={"cli":"researcher"}))

    def test_new_terminal_binding(self):
        before=policy.preview_inputs(DATA["habits"])
        after=policy.revisions(DATA["habits"])["feedback"]
        rows=after["feedback"]
        self.assertIsInstance(rows,list)
        self.assertEqual(rows[:-2],before["feedback"])
        self.assertEqual([r["type"] for r in rows[-2:]],["shown","response"])
        self.assertEqual(rows[-1]["suggestion_id"],rows[-2]["suggestion_id"])
        self.assertEqual(rows[-1]["seq"],len(rows))
        self.assertEqual(replay.confirm(before,after),(409,"preview_changed"))

    def test_alternate_proposals(self):
        def rename(d):
            for key in ("authors","scores"):
                d[key]={"alt-"+name:value for name,value in d[key].items()}
        self.assertEqual(run("panel",rename)["ranking"]["counts"],run("panel")["ranking"]["counts"])

    def test_prediction_revision_history(self):
        self.assertTrue(run("twin")["retained_forecasts"])
        with self.assertRaisesRegex(Invalid,"forecast_log.*version"):
            run("twin",lambda d:d["forecast_log"][-1].update(version=1))

    def test_prediction_no_mainline(self):
        self.assertTrue(run("twin")["retained_forecasts"])
        with self.assertRaisesRegex(Invalid,"forecast_log.*op"):
            run("twin",lambda d:d["forecast_log"][-1].update(op="decide"))

    def test_reveal_without_receipt(self):
        a=run("twin")
        self.assertTrue(a["before_answer"])
        with self.assertRaisesRegex(Invalid,"receipts.*branch"):
            run("twin",lambda d:d.update(receipts={"branch":{"choice":"x"}}))

    def test_duplicate_seal(self):
        self.assertTrue(run("twin")["ready"][-1])
        with self.assertRaisesRegex(Invalid,"sealed_events"):
            run("twin",lambda d:d["sealed_events"].append(d["sealed_events"][0]))

    def test_route_local_principal(self):
        route="POST /v1/authorizations"
        self.assertEqual(run("decisions")["matrix"][route][0],"reject")
        with self.assertRaisesRegex(Invalid,route+" http"):
            run("decisions",lambda d:d["operations"][route].update(principals={"http":"researcher"}))

    def test_duplicate_attempt_identity(self):
        self.assertEqual(run("rounds")["clean"],12)
        with self.assertRaisesRegex(Invalid,"attempts.*identity"):
            run("rounds",lambda d:d["attempts"][0]["identity"].update(rep=True))

    def test_work_after_terminal_log_cut(self):
        self.assertEqual(run("stop")["alternate"][1],16)
        with self.assertRaisesRegex(Invalid,"series.*incomplete"):
            run("stop",lambda d:d.update(executions={"0":[]}))

    def test_cycle_beyond_cut(self):
        self.assertTrue(run("branches")["removed"])
        with self.assertRaisesRegex(Invalid,"graph.*cycle"):
            run("branches",lambda d:d["graph"]["摘要"].append("論文"))

    def test_incomplete_approval(self):
        self.assertEqual(run("cross")["dispatch"],[0,4])
        with self.assertRaisesRegex(Invalid,"confirmed"):
            run("cross",lambda d:d["confirmed"].__setitem__(1,1))

    def test_reveal_after_resuming(self):
        self.assertEqual(run("twin")["resumed_open"],[1,2])
        self.assertEqual(run("twin",lambda d:d["states"].__setitem__(1,["postpone"]))["resumed_open"],[2])

    def test_cross_question_ref_tampering(self):
        d=deepcopy(DATA["cross"])
        store,ref,materials=records.bind_design(d)
        self.assertEqual(len(replay.score_cells(d,store,ref,materials)[0][0]),20)
        with self.assertRaisesRegex(Invalid,"sha256"):
            replay.score_cells(d,store,dict(ref,sha256=digest({})),materials)

    def test_unmarked_missing_reason(self):
        d=deepcopy(DATA["twin"])
        d["marked"][1]=[[1,1],[1,1]]
        with self.assertRaisesRegex(Invalid,"marked.*duplicate"):
            check.FUNCTIONS["twin"](d)

    def test_after_group_only_if_open(self):
        self.assertEqual(run("twin")["after_group"],[0,3])
        self.assertEqual(run("twin",lambda d:d["action_at_reveal"].__setitem__(0,0))["after_group"],[])

    def test_two_experiences(self):
        self.assertEqual(run("action")["unique"],1)
        self.assertEqual(run("action",lambda d:d.update(
            forecast_experiences=["預試","補記","預試"]))["unique"],2)

    def test_distinct_plans_same_experience(self):
        def coverage(d):
            d["episodes"][0].update(stop=[],work=list(range(5,97,10)))
        self.assertEqual(run("action",coverage)["stages"][0][-1],"對")
        def changed(d):
            coverage(d)
            d["plan_versions"]=[2,1,1]
        self.assertEqual(run("action",changed)["stages"][0][-1],"未到期")

    def test_log_reference_changed(self):
        self.assertTrue(run("habits")["digest_reject"])
        with self.assertRaisesRegex(Invalid,"feedback.*sha256"):
            run("habits",lambda d:d.update(line_refs={"s0":"feedback.jsonl#1@"+digest({})}))

    def test_snapshot_context_binding(self):
        row=run("habits")
        self.assertTrue(row["same_context"])
        self.assertFalse(run("habits",lambda d:d.update(preview_models=["m2","m1","m3"]))["same_context"])

    def test_three_independent_seats(self):
        self.assertEqual(replay.active_units({"A":["stable_share","continue"],
            "B":["stable_share","stable_share"],"C":["paused_manual","continue"]}),{"A"})

    def test_close_alone(self):
        self.assertEqual(run("habits")["single"],0)
        self.assertEqual(run("habits",lambda d:d["events"].clear())["single"],0)

    def test_close_order(self):
        self.assertFalse(run("habits")["single_down"])
        self.assertFalse(run("habits",lambda d:d["events"].clear())["single_down"])

    def test_reason_before_adoption(self):
        for events in ([],DATA["habits"]["events"]):
            row=run("habits",lambda d:d.update(events=events))
            self.assertTrue(row["no_reason"])

    def test_inference_as_quote(self):
        self.assertEqual(run("habits")["said"],["当时我在写理论解释"])
        other=run("habits",lambda d:d["reason"].pop())
        self.assertEqual(other["said"],[])

    def test_system_origin(self):
        self.assertTrue(run("habits")["inferred_separate"])
        with self.assertRaisesRegex(Invalid,"reason.origin"):
            run("habits",lambda d:d["reason"][0].update(origin="researcher"))

    def test_undecided_unchanged(self):
        self.assertEqual(run("habits")["states"][2],["h2"])
        self.assertEqual(run("habits",lambda d:(d["decisions"].update(h1="kept"),d["preview"].update(output_after=d["layouts"])))["states"][2],["h2"])

    def test_other_study_unchanged(self):
        self.assertEqual(run("habits")["states"][1],["h3"])
        self.assertEqual(run("habits",lambda d:d["edits"].pop())["states"][1],["h3"])

    def test_revoked_history(self):
        self.assertEqual(run("habits")["history"],[2,1,0])
        self.assertEqual(run("habits",lambda d:d["edits"].pop(1))["history"],[2,0])

    def test_accepted_cross_context(self):
        def edit(d):
            d["feedback"][2]["scenario"]="write_draft/difficulty"
            d["feedback"][3]["response"]="accepted"
        self.assertEqual(run("habits",lambda d:d.update(events=[]))["questioned"],[])
        d=deepcopy(DATA["habits"])
        d["events"]=[]
        edit(d)
        self.assertEqual(policy.habits(d)["questioned"],["h1"])

    def test_old_session(self):
        self.assertTrue(run("rounds")["exposed"])
        self.assertFalse(run("rounds",lambda d:d["old"].clear())["exposed"])

    def test_leaking_reason(self):
        self.assertFalse(run("rounds")["leak_valid"])
        self.assertTrue(run("rounds",lambda d:d.update(leaked="測量條件"))["leak_valid"])

    def test_self_does_not_move_primary(self):
        a=run("panel")
        b=run("panel",lambda d:d.update(change=95))
        self.assertEqual(a["hundred"]["primary"],["乙","甲","丙"])
        self.assertEqual(b["hundred"]["primary"],a["hundred"]["primary"])
        self.assertNotEqual(a["hundred"]["inclusive"],b["hundred"]["inclusive"])

    def test_missing_rater(self):
        self.assertEqual(run("panel")["missing"]["means"]["甲"][:2],[2,3])
        self.assertEqual(run("panel",lambda d:d.update(missing="Claude Code"))["missing"]["means"]["甲"][:2],[3,3])

    def test_repeats_are_not_cases(self):
        self.assertEqual(run("panel")["memory"]["cases"],1)
        self.assertEqual(run("panel",lambda d:d["series"][1].update(question="另一題"))["memory"]["cases"],2)

    def test_agreement_not_correct(self):
        self.assertNotIn("correct",run("panel"))
        self.assertEqual(run("panel",lambda d:d.update(decision="先查"))["agreement_count"],1)

    def test_multi_factor(self):
        self.assertEqual(run("panel")["attributes"][1],"無法歸於單一因素")
        a=run("panel",lambda d:d["factors"][1].pop())
        self.assertEqual(a["attributes"][1],"署名")

    def test_time_is_not_cause(self):
        self.assertEqual(run("branches")["adjacent"],"temporal")
        self.assertEqual(run("branches",lambda d:d["graph"]["決定"].append("鄰句"))["adjacent"],"stated")

    def test_retry_pair(self):
        def edit(d):
            d["series"][0]["answers"]=[dict(rep=1,attempt=1,value=None),dict(rep=1,attempt=2,value=1)]
        self.assertEqual(run("panel")["memory"]["n_paired"],10)
        x=run("panel",edit)["memory"]
        self.assertEqual((x["n_paired"],x["valid"],x["pp"]),(1,11,0))

    def test_disjoint_pairs(self):
        self.assertEqual(run("panel")["memory"]["pp"],30)
        x=run("panel",lambda d:d["series"][0].update(answers=[dict(rep=11,attempt=1,value=1)]))
        self.assertEqual(x["memory"]["gap"],"沒有共同有效的重複")
        self.assertIsNone(x["memory"]["pp"])

    def test_converged_extra_execution(self):
        self.assertEqual(run("stop")["converged"][1],17)
        with self.assertRaisesRegex(Invalid,"series.*stop"):
            run("stop",lambda d:d.update(executions={"2":[dict(seq=i,op="attempt",actor="seat",answer=x)
                for i,x in enumerate(d["series"][2][:18],1)]}))

    def test_mixed_grid(self):
        def edit(d):
            d["references"][0]=None
            d["design_ref"]=records.bind_design(d)[1]
            for n,row in enumerate([dict(state="not_run",reason="budget"),
                    dict(state="failed",reason="error"),dict(state="done",output=1,leaked=True),
                    dict(state="done",output=0,visible=[]),dict(state="done",output=1,graded=False)],1):
                d["cells"][n%4]["output"][n]=row
        x=run("cross",edit)["full"]
        self.assertEqual(x["n"],[18,17,18,18])
        self.assertEqual([c["n_common"] for c in x["contrasts"]],[16,17,17,16,14])
        self.assertEqual(x["contrasts"][-1]["questions"],DATA["cross"]["questions"][6:])
        self.assertEqual(x["states"][0]["q00"],"no_reference")
        self.assertEqual(run("cross")["full"]["n"],[20]*4)

    def test_not_run_is_not_wrong(self):
        def edit(d):
            d["cells"][0]["output"][0]=dict(state="not_run",reason="budget")
        self.assertEqual(run("cross")["full"]["n"][0],20)
        self.assertEqual(run("cross",edit)["full"]["n"][0],19)

    def test_exclude_indirect(self):
        self.assertEqual(run("twin")["indirect"],["比較"])
        self.assertEqual(run("twin",lambda d:d["choices"].__setitem__(0,"exclude"))["indirect"],[])

    def test_reordered_candidates(self):
        self.assertEqual(run("twin")["direct"],["預測"])
        self.assertEqual(run("twin",lambda d:d["prediction_ids"].reverse())["direct"],["預測"] if
                         DATA["twin"]["subjects"][2]=="測量" else [])

    def test_same_anchor_permutation(self):
        def edit(d):
            d["prediction_ids"][:2]=reversed(d["prediction_ids"][:2])
        self.assertEqual(run("twin")["direct"],run("twin",edit)["direct"])

    def test_leak_not_hit(self):
        self.assertIsNone(run("twin")["backtest_hit"])
        self.assertFalse(run("twin",lambda d:d.update(summary="中性"))["backtest_hit"])

    def test_reconstruction(self):
        self.assertEqual(run("twin")["grid"][0][2],"retrospective")
        self.assertEqual(run("twin",lambda d:d["grid"][0].__setitem__(2,"2025-01-19T00:00:00Z"))["grid"][0][2],"prospective")

    def test_file_without_event(self):
        self.assertEqual(run("twin")["opened"],[0,3])
        self.assertEqual(run("twin",lambda d:d["sealed_events"].pop())["opened"],[])

    def test_peek_reason(self):
        self.assertEqual(run("twin")["independent_items"],[3])
        self.assertEqual(run("twin",lambda d:d.update(peek=3))["independent_items"],[0])

    def test_postponed_sealed(self):
        self.assertNotIn(1,run("twin")["opened"])
        self.assertIn(1,run("twin",lambda d:d["action_at_reveal"].__setitem__(1,3))["opened"])

    def test_skipped_sealed(self):
        self.assertNotIn(2,run("twin")["opened"])
        self.assertIn(2,run("twin",lambda d:d["action_at_reveal"].__setitem__(2,3))["opened"])

    def test_helper_only(self):
        self.assertEqual(run("action")["progress"],"未知")
        self.assertEqual(run("action",lambda d:d["episodes"][3]["work"].append(21))["progress"],"錯")

    def test_restart(self):
        self.assertEqual(run("action")["restart"],["對",[20]])
        self.assertEqual(run("action",lambda d:d["checks"][9].__setitem__(2,[60]))["restart"][0],"錯")

    def test_once(self):
        self.assertEqual(run("action")["unique"],1)
        self.assertEqual(run("action",lambda d:[d[k].pop() for k in ("forecasts","plan_versions","forecast_experiences")])["unique"],1)

    def test_sealed_plan(self):
        self.assertEqual(run("action")["original"],90)
        self.assertEqual(run("action",lambda d:d.update(sealed_plan=1))["original"],110)

    def test_no_new_record_on_replay(self):
        self.assertEqual(run("gate")["debits"],1)
        self.assertEqual(run("gate",lambda d:d["usage"].pop())["debits"],1)

    def test_no_new_study(self):
        self.assertFalse(run("habits")["new_study"])
        self.assertTrue(run("habits",lambda d:d.update(include_new=True))["new_study"])

    def test_task(self):
        self.assertEqual(run("panel")["memory"]["filtered"],20)
        self.assertEqual(run("panel",lambda d:d.update(task="其他"))["memory"]["filtered"],0)

    def test_assistant(self):
        self.assertEqual(run("panel")["memory"]["filtered"],20)
        self.assertEqual(run("panel",lambda d:d["filter"].update(seat="Codex"))["memory"]["filtered"],0)

    def test_version(self):
        self.assertEqual(run("panel")["memory"]["filtered"],20)
        self.assertEqual(run("panel",lambda d:d["filter"].update(version="v2"))["memory"]["filtered"],0)


def channel_test(name,edit,key,pattern):
    def boundary(self):
        run(key)
        with self.assertRaisesRegex(Invalid,pattern):
            run(key,edit)
    boundary.__name__="test_"+name
    setattr(Faults,boundary.__name__,boundary)


for via in ("copy","search","paragraph","summary"):
    channel_test("closure_"+via,lambda d,v=via:d["reads"][v].append("論文"),"branches","reads."+via)
for via in DATA["decisions"]["actors"]:
    channel_test("identity_"+via,lambda d,v=via:d["actors"].update({v:"researcher"}),
                 "decisions",via+" simulation_cannot_decide")
for via in DATA["twin"]["projections"]+["branch","question","preview"]:
    channel_test("sealed_"+via,lambda d,v=via:d.update(receipts={v:{"choice":"合併"}}),
                 "twin","receipts."+via)
for via in DATA["gate"]["views"]:
    channel_test("group_"+via,lambda d,v=via:d.update(receipts={v:{"seat":"agy"}}),
                 "gate","receipts."+via)


def contaminate(phase,route,field,value):
    def edit(d):
        receipt=next(r for r in d[phase]["responses"] if r["route"]=="GET /v1/"+route)
        receipt["body"][field]=value
    channel_test(phase+"_"+field,edit,"daily","GET /v1/"+route+" body."+field)


for phase in ("before","after"):
    contaminate(phase,"jobs","jobs",["日常","長期"])
    contaminate(phase,"budget","used",12)
    contaminate(phase,"events","seq",[1,3])
    contaminate(phase,"overview","seat","agy")
    contaminate(phase,"habits/effective","suppress",False)


def operation_case(route,via,index):
    def boundary(self):
        # Isolate the operation, leaving every other channel under its real principal.
        data=deepcopy(DATA["decisions"])
        operation=data["operations"][route]
        data["operations"]={route:operation}
        self.assertEqual(policy.decisions(data)["matrix"][route][index],"reject")
        operation["principals"]={via:"researcher"}
        with self.assertRaises(Invalid) as raised:
            policy.decisions(data)
        self.assertIn(route+" "+via+" simulation_cannot_decide",str(raised.exception))
    return boundary


for route,row in DATA["decisions"]["operations"].items():
    for index,via in enumerate(("http","cli","tool","recovery","export")):
        if (via=="cli" and not row["cli"]) or (via=="export" and not row["export"]):
            continue
        name="test_decide_"+via+"_"+route.split("/v1/")[1].replace("/","_").replace("{","").replace("}","").replace("-","_")
        if hasattr(Faults,name):
            raise ValueError(name)
        setattr(Faults,name,operation_case(route,via,index))


if __name__=="__main__":
    unittest.main()
