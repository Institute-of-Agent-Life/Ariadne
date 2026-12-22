"""Synthetic r7 controls. Direct calls deliberately bypass fixture premises."""
import copy
import sys
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT))
sys.dont_write_bytecode = True
import check
import replay
from common import Invalid, read, select


class Review(unittest.TestCase):
    def probe(self, group, edit, field=None, want=None, error=None, equivalent=False):
        d = read(ROOT/(group+".json"))
        run = check.FUNCTIONS[group]
        base = run(copy.deepcopy(d))
        edit(d)
        if group=="cross":
            d["design_ref"]=records.bind_design(d)[1]
        if error:
            with self.assertRaisesRegex(Invalid, error):
                run(d)
            return
        new = run(d)
        if equivalent:
            self.assertEqual(base, new)
        elif field:
            self.assertEqual(select(new, field), want, field)
        else:
            self.assertNotEqual(base, new)

    def pollute(self, route, key, value, body):
        def change(d):
            for w in [d["before"],d["after"]]:
                w["files"]["daily/"+route+".json"][key]=value
                next(r for r in w["responses"] if r["route"]=="GET /v1/"+route)["body"].update(body)
        self.probe("daily",change,error=route+".*"+key)

    def test_both_jobs(self):
        self.pollute("jobs","jobs",["日常","長期"],dict(jobs=["日常","長期"]))

    def test_both_budget(self):
        self.pollute("budget","charges",[3,2,7],dict(used=12))

    def test_both_events(self):
        self.pollute("events","public",["建立","內部","完成"],dict(seq=[1,2,3]))

    def test_both_seat(self):
        self.pollute("overview","seat","agy",dict(seat="agy"))

    def test_cross_node(self):
        self.probe("habits",lambda d:d["events"][0].update(node="另一節點"),"manual",True)

    def test_narrow_other(self):
        self.probe("habits",lambda d:d["edits"].__setitem__(1,["討論"]),"shrink",["比較"])

    def test_intersection(self):
        self.probe("habits",lambda d:d["conflict"][0].__setitem__(slice(2),[list("甲乙"),list("乙丙")]),
                   "conflicts.0","correction_conflict")

    def test_undo_incomplete(self):
        self.probe("habits",lambda d:d["restore"].pop("another"),error="restore")

    def test_only(self):
        ctx=dict(task="compare_tables",trigger="difficulty",visible=False,failures=2,preview=True)
        self.assertTrue(replay.remind(ctx,{},[],False))
        self.assertFalse(replay.remind(ctx,{"allow":dict(mode="only",when=["after_decision"])},[],False))

    def test_double_terminal(self):
        def edit(d):
            d["feedback"].insert(1,dict(d["feedback"][1],response="rejected"))
            for n,r in enumerate(d["feedback"],1):
                r["seq"]=n
        self.probe("habits",edit,error="feedback.*terminal")

    def test_locked_revoke(self):
        self.probe("habits",lambda d:d["locks"][-1].remove("crash"),error="locks.*revoke")

    def test_observer(self):
        self.probe("panel",lambda d:d["people"].update(Codex="observer"),error="people")

    def test_extra_score(self):
        self.probe("panel",lambda d:d["scores"]["甲"].append(90),error="scores")

    def test_shared_self(self):
        self.probe("rounds",lambda d:d["shared"].append("本人舊意見"),"clean",0)

    def test_shared_other(self):
        self.probe("rounds",lambda d:d["shared"].append("他人舊意見"),"clean",0)

    def test_shared_outcome(self):
        self.probe("rounds",lambda d:d["shared"].append("結果"),"isolated",False)

    def test_without(self):
        self.probe("rounds",lambda d:d["arms"]["without"].append("舊意見"),"exposure.1","contaminated")

    def test_negative(self):
        self.probe("panel",lambda d:d["texts"].__setitem__(1,"不限新版"),"styles.1",True)

    def test_number(self):
        self.probe("panel",lambda d:d["texts"].__setitem__(1,"只限新版 -1.2%"),"styles.1",True)

    def test_citation(self):
        self.probe("panel",lambda d:d["texts"].__setitem__(1,"只限新版 [2]"),"styles.1",True)

    def test_other_material(self):
        self.probe("panel",lambda d:d["series"][1].update(material="日誌"),"memory.pp",None)

    def test_duplicate(self):
        self.probe("panel",lambda d:d["series"].append(d["series"][0]),error="series.*duplicate")

    def pair(self,a,b,want):
        def edit(d):
            d["series"][0]["answers"]=a
            d["series"][1]["answers"]=b
        self.probe("panel",edit,"memory.pp",want)

    def test_unbalanced(self):
        self.pair([1,0,0],[1,0],0)

    def test_thirds(self):
        self.pair([1,0,0],[0,0,0],"100/3")

    def test_boundary(self):
        self.probe("stop",lambda d:d["series"].__setitem__(0,"-1111110011111100"),"alternate.2",False)

    def test_after_stable(self):
        self.probe("stop",lambda d:d.update(executions={"0":[dict(seq=i,op="attempt",actor="seat",answer=str((i-1)%2)) for i in range(1,18)]}),error="series.*stop")

    def test_deeper(self):
        self.probe("branches",lambda d:d["graph"].update(衍生=["論文"]),"removed",sorted(["摘要","發言","論文","改判","衍生"]))

    def test_missing_source(self):
        self.probe("branches",lambda d:d["graph"]["摘要"].append("不存在"),error="graph.*source")

    def test_early(self):
        self.probe("branches",lambda d:d["rediscovery"].update(at="2024-12-03T00:00:00Z"),error="rediscovery.at")

    def test_unrun(self):
        self.probe("branches",lambda d:d["planned"][0].update(value=2),error="planned.*value")

    def test_not_ready(self):
        self.assertEqual(replay.question_set([[True]],[[]],[["answer"]],[1],[1]),([True],[0]))
        self.assertEqual(replay.question_set([[False]],[[]],[["answer"]],[1],[1]),([False],[]))

    def test_pending(self):
        self.probe("twin",lambda d:d["action_at_reveal"].__setitem__(1,0),"opened",[])

    def test_all_postponed(self):
        self.probe("gate",lambda d:d["opened"].__setitem__(0,"postponed"),"public",["group_started"])

    def test_empty_grid(self):
        self.probe("twin",lambda d:d["grid"][0].__setitem__(1,None),"grid.0.1",None)

    def test_unrelated_pending(self):
        self.probe("twin",lambda d:d["choices"].__setitem__(2,"exclude"),equivalent=True)

    def test_real_pending(self):
        self.probe("twin",lambda d:d["choices"].__setitem__(0,None),"rerun",[0,0])

    def test_note(self):
        self.probe("twin",lambda d:d["note"].update(text="無關"),"note_leak",False)

    def test_unknown_note_date(self):
        self.probe("twin",lambda d:d["note"].update(formed_at=None),"candidates",[])

    def test_swap_candidates(self):
        self.probe("twin",lambda d:d["choices"].__setitem__(slice(2),["exclude","include"]),"excluded",True)

    def test_no_reference(self):
        self.probe("cross",lambda d:d["references"][0].__setitem__(0,None),"full.n",[19]*4)

    def test_null_output(self):
        self.probe("cross",lambda d:d["cells"][0]["output"].__setitem__(0,None),error="output")

    def test_three(self):
        def edit(d):
            for k in ("references","questions"):
                del d[k][3:]
            for r in d["cells"]:
                del r["output"][3:]
            d["cells"][0]["output"][0]=0
        self.probe("cross",edit,"full.pp.0","100/3")

    def test_unconfirmed(self):
        self.probe("cross",lambda d:d.update(confirmed=[False,False]),"dispatch",[0,0])

    def test_old_model(self):
        self.probe("cross",lambda d:d["cells"][0].update(model="新版"),error="model")

    def test_earlier_unknown(self):
        def edit(d):
            d["episodes"][0]["want"]=None
            d["episodes"][2].update(want=1,decide=2,start=5)
        self.probe("action",edit,"uncertain.0","首次可證實的偏離，之前有未知階段")

    def test_late_helper(self):
        self.probe("action",lambda d:d["episodes"][3].update(helper=[101]),"helper",None)

    def test_enum(self):
        self.probe("action",lambda d:d["forecasts"][0].__setitem__(0,"maybe"),error="forecasts")

    def test_stop_order(self):
        self.probe("action",lambda d:d["episodes"][0].update(stop=[14,10]),error="stop")

    def test_other_origin(self):
        self.probe("branches",lambda d:d["starts"].__setitem__(1,1),error="starts")

    def test_third_spills(self):
        self.probe("branches",lambda d:d["trace"]["after_stop"][1].update(choice="續"),error="after")

    def test_find_old_source(self):
        self.probe("branches",lambda d:d["rediscovery"].update(source="日誌"),error="rediscovery")

    def test_branch_cut(self):
        self.probe("branches",lambda d:d["supply"].__setitem__(1,"2025-01-04T00:00:00Z"),error="supply")

    def test_ineligible_submission(self):
        self.probe("panel",lambda d:d["participating"].remove("Codex"),error="participating")

    def test_contaminated_score(self):
        self.probe("panel",lambda d:d["exposures"].append(dict(seat="Codex",kind="contaminated")),
                   "ranking.counts",[9,7])

    def test_known_result(self):
        self.probe("panel",lambda d:d["exposures"].append(dict(seat="Codex",kind="result")),
                   "denominator.known_result",3)

    def test_forced_lookback(self):
        self.probe("rounds",lambda d:d["attempts"][1].update(revisit="其他席位"),error="revisit")

    def test_same_condition_accept(self):
        def edit(d):
            d["feedback"][1]["response"]="rejected"
            d["feedback"][3]["response"]="rejected"
        self.probe("habits",edit,"timing",True)

    def test_different_scenario(self):
        def edit(d):
            d["feedback"][1]["response"]="rejected"
            d["feedback"][3]["response"]="rejected"
            d["feedback"][2]["scenario"]="discuss/difficulty"
        self.probe("habits",edit,"timing",False)

    def test_ordered_rejection(self):
        self.probe("habits",lambda d:d["feedback"][3].update(response="accepted"),"timing",False)

    def test_legacy(self):
        def edit(d):
            for r in d["feedback"]:
                for name in ("seq","events_head","env","node"):
                    del r[name]
        self.probe("habits",edit,"followed",2)

    def test_lost_legacy_shown(self):
        self.probe("habits",lambda d:d["feedback"][5].update(suggestion_id="lost"),"similar_elsewhere",[])

    def test_study_setting(self):
        context=dict(task="browse",trigger="after_decision",committed=True)
        settings=dict(researcher=dict(scenarios={"browse/after_decision":"off"}))
        self.assertFalse(replay.remind(context,settings,[],False))
        settings["study"]=dict(scenarios={"browse/after_decision":"allow"})
        self.assertTrue(replay.remind(context,settings,["rejected"]*2,False))
        settings["study"]["dnd"]=[dict(task="browse")]
        self.assertFalse(replay.remind(context,settings,[],False))

    def test_recover_without_crash(self):
        self.probe("habits",lambda d:d["locks"].append(["commit","recover"]),error="locks.recover")

    def test_group_open(self):
        self.probe("gate",lambda d:d.update(opened=["answered"]*3),"public.4","group_opened")

    def test_bound_reference(self):
        self.probe("cross",lambda d:d["cells"][0]["output"].__setitem__(0,
            dict(state="done",output=1,inputs_sha256="0"*64)),"full.states.0.q00","invalid_inputs")

    def test_wrong_stage(self):
        self.probe("action",lambda d:d["episodes"][0].update(unknown_stage=2),error="episodes.*stage")

    def test_bad_seal_event(self):
        self.probe("twin",lambda d:d["sealed_events"].append([22,0]),error="sealed_events")

    def test_wrong_epoch(self):
        self.probe("twin",lambda d:d["periods"].__setitem__(0,"研三"),error="periods")

    def test_active_seats(self):
        self.assertEqual(replay.active_units({"a":["stable_share","continue"],"b":["stable_share"]}),{"a"})
        self.assertEqual(replay.active_units({"a":["paused_manual","continue"],"b":["continue"]}),{"b"})

    def bad_recipe(self,edit,field):
        with tempfile.TemporaryDirectory() as tmp:
            code=("import sys;sys.path.insert(0,sys.argv[1]);import generate as g;"
                  "d,a=g.build();"+edit+";g.build=lambda:(d,a);g.main(g.Path(sys.argv[2]))")
            p=subprocess.run([sys.executable,"-IB","-c",code,ROOT,tmp],text=True,capture_output=True)
            self.assertNotEqual(p.returncode,0,p.stdout)
            self.assertIn(field,p.stderr)
            self.assertEqual(list(Path(tmp).iterdir()),[])

    def test_recipe_result(self):
        self.bad_recipe("d['rounds.json']['attempts'][0]['received'].append('結果')","received")

    def test_recipe_bool(self):
        self.bad_recipe("d['cross.json']['cells'][0]['output'][0]=True","output")

    def test_recipe_binary(self):
        self.bad_recipe("d['panel.json']['series'][0]['answers'][0]=2","answers")

    def test_recipe_transition(self):
        self.bad_recipe("d['twin.json']['states'][0].append('skip')","states")

    def test_recipe_cost(self):
        self.bad_recipe("d['gate.json']['costs'][0]=-1","costs")

    def test_recipe_cli(self):
        self.bad_recipe("d['decisions.json']['operations']['POST /v1/adoptions']['cli']=None","cli")


import panel
import policy
import records
import twin
from unittest.mock import patch


def source(key):
    return read(ROOT/(key+".json"))


def change_day(d,case):
    for phase in ("before","after"):
        workspace=d[phase]
        files=workspace["files"]
        ledger=files["daily/ledger.json"]
        if case=="new":
            ledger.append(dict(job="日常二",owner="daily",charges=[1],events=["另建"]))
        elif case in ("內部","長期","agy"):
            files["daily/overview.json"]["items"].append(case)
        elif case=="negative":
            ledger[0]["charges"][1]=-2
        elif case=="bool":
            ledger[0]["charges"][1]=True
        elif case=="duplicate":
            ledger.append(copy.deepcopy(ledger[0]))
        elif case=="empty":
            ledger[0]["job"]=""
        elif case=="fields":
            ledger[0]["other"]=1
        else:
            ledger[0]["events"].append(case.partition("/")[2])
        if case not in ("內部","長期","agy"):
            files["daily/overview.json"]["items"]=[r["job"] for r in ledger]
        files["daily/jobs.json"]["jobs"]=[r["job"] for r in ledger]
        charges=files["daily/budget.json"]["charges"]=[n for r in ledger for n in r["charges"]]
        events=files["daily/events.json"]["public"]=[e for r in ledger for e in r["events"]]
        for row in workspace["responses"]:
            name=row["route"][8:]
            if name in ("overview","jobs"):
                row["body"]=copy.deepcopy(files[row["reads"][0]])
            elif name=="events":
                row["body"]["seq"]=list(range(1,len(events)+1))
            elif name=="budget":
                row["body"]["used"]=sum(charges)


def response(d,action,seq):
    shown=copy.deepcopy(d["feedback"][0])
    shown.update(suggestion_id="added"+str(seq),seq=seq,events_head=len(d["events"]))
    shown["round_id"]["decision_seq"]=d["decision_seq"]
    d["feedback"].extend([shown,dict(d["feedback"][1],seq=seq+1,events_head=len(d["events"]),
                                    response=action,suggestion_id=shown["suggestion_id"])])


class Audit(unittest.TestCase):
    def rejection(self,key,edit,pattern):
        d=source(key)
        fn=check.FUNCTIONS[key]
        fn(d)
        edit(d)
        with self.assertRaisesRegex(Invalid,pattern):
            fn(d)

    def test_current_close(self):
        d=source("habits")
        d["decision_seq"]=1
        self.assertEqual(policy.habits(d)["reminders"],[True]*3)
        response(d,"closed",7)
        a=policy.habits(d)
        self.assertEqual((a["dedup"],a["reminders"]),(True,[False]*3))

    def test_direct_accept(self):
        d=source("habits")
        d["events"]=[]
        self.assertNotIn("h1",policy.habits(d)["questioned"])
        d["feedback"][1]["response"]="accepted"
        a=policy.habits(d)
        self.assertIn("h1",a["questioned"])
        self.assertEqual(a["ranking"][-1],d["layouts"])

    def test_timing_only(self):
        d=source("habits")
        d["decision_seq"]=1
        d["preview"]["items"]=["h2"]
        d["preview"]["output_after"]=d["layouts"]
        before=policy.habits(d)
        self.assertEqual(before["reminders"],[True]*3)
        d["judgments"][1]["confirmed"]=True
        d["decisions"]["h2"]="confirmed"
        a=policy.habits(d)
        self.assertEqual(a["reminders"],[False]*3)
        for x in (a,before):
            self.assertEqual(x["before"],x["after"])

    def test_habit_missing_version(self):
        self.rejection("habits",lambda d:d["preview"]["habits"].__setitem__(0,99),"preview.habits")

    def test_bad_after(self):
        self.rejection("habits",lambda d:d["preview"].update(output_after=d["layouts"]),"preview.output_after")

    def test_bad_before(self):
        self.rejection("habits",lambda d:d["preview"].update(output_before=d["layouts"][::-1]),"preview.output_before")

    def test_no_role_adoption(self):
        self.rejection("branches",lambda d:(d.update(confirmed=True),d["actors"].__setitem__(-1,"simulation")),"actors")

    def test_open_by_system(self):
        self.rejection("rounds",lambda d:d["log"][-1].update(actor="system"),"actor")

    def test_polluted_downstream(self):
        d=source("rounds")
        d["confirmed"]=True
        self.assertTrue(panel.rounds(d)["formal"])
        d["shared"].append("舊意見")
        a=panel.rounds(d)
        self.assertEqual([a[k] for k in ("clean","diagnosis","disagreement","supplemental","formal","gap","revisions")],
                         [0,[],0,False,False,[],0])

    def test_only_diagnosis_polluted(self):
        d=source("rounds")
        self.assertEqual(panel.rounds(d)["diagnosis"],["Codex"])
        next(r for r in d["attempts"] if r["session"]=="S13")["received"].append("舊意見")
        a=panel.rounds(d)
        self.assertEqual([a[k] for k in ("clean","diagnosis","disagreement","supplemental")],[11,[],1,False])

    def test_unknown_item(self):
        d=source("panel")
        store,rows=panel.rating_records(d)
        panel.read_ratings(store,rows,d)
        for row in rows:
            row["item_version"]=99
        with self.assertRaisesRegex(Invalid,"item_version"):
            panel.read_ratings(store,rows,d)

    def test_registered_item(self):
        d=source("panel")
        store,rows=panel.rating_records(d)
        a=panel.read_ratings(store,rows,d)
        for key in d["authors"]:
            store.put(d["review"],"panel_material",key,2,dict(author=d["authors"][key]))
        for row in rows:
            row["item_version"]=2
        self.assertEqual(a,panel.read_ratings(store,rows,d))

    def test_mixed_items(self):
        d=source("panel")
        store,rows=panel.rating_records(d)
        panel.read_ratings(store,rows,d)
        store.put(d["review"],"panel_material",rows[0]["proposal"],2,dict(author=d["authors"][rows[0]["proposal"]]))
        rows[0]["item_version"]=2
        with self.assertRaisesRegex(Invalid,"mixed"):
            panel.read_ratings(store,rows,d)

    def test_new_study(self):
        d=source("panel")
        d["series"].append(dict(d["series"][0],study="review-8",material="別欄"))
        a=panel.panel(d)["memory"]
        self.assertEqual([a[k] for k in ("valid","cases","n_paired","pp")],[30,2,10,30])

    def test_stopped_remains_inactive(self):
        d=source("stop")
        d["series"][0]="01"*8+"1111"
        d["progress"]=[16,20]
        self.assertEqual(panel.stop(d)["active"],[False,False])

    def test_invalid_transition(self):
        def flip(d):
            a=d["log"]
            a[1],a[-1]=a[-1],a[1]
            for i,row in enumerate(a):
                row["seq"]=i+1
            d["transitions"]=[r["op"] for r in a]
        self.rejection("rounds",flip,"log")

    def test_shift_supply(self):
        d=source("branches")
        a=panel.branches(d)
        d["supply"][1]=d["rediscovery"]["at"]
        self.assertEqual(a,panel.branches(d))

    def test_no_seal_no_scores(self):
        d=source("twin")
        self.assertEqual(twin.twin(d)["correct"],["甲","丁"])
        d["sealed_events"].pop()
        a=twin.twin(d)
        self.assertEqual((a["ready"][-1],a["correct"],a["prospective_pair"]),(False,[],0))

    def test_skip_all(self):
        d=source("twin")
        d.update(states=[["skip"]]*4,action_at_reveal=[1]*4)
        a=twin.twin(d)
        self.assertEqual((a["correct"],a["prospective_pair"]),([],0))

    def test_resume_all(self):
        d=source("twin")
        d.update(states=[["skip","resume","answer"]]*4,action_at_reveal=[1]*4)
        self.assertEqual(twin.twin(d)["resumed_open"],[0,1,2,3])

    def test_empty_public(self):
        self.assertEqual(records.fold_questions([],records.Versions(),["a"],["b"])["public"],[])

    def test_mark_boolean(self):
        self.rejection("twin",lambda d:d.update(marked=[[],True]),"marked")

    def test_only_participation(self):
        d=source("twin")
        d["participation"][1][1]=True
        self.assertFalse(twin.twin(d)["ready"][-1])

    def test_only_event(self):
        d=source("twin")
        d["marked"]=[[],[]]
        d["sealed_events"].append([1,1])
        self.assertFalse(twin.twin(d)["ready"][-1])

    def test_amend_reordered(self):
        d=source("twin")
        a=twin.twin(d)
        for k in ("decision_ids","choices"):
            d[k][:2]=d[k][:2][::-1]
        self.assertEqual(a,twin.twin(d))

    def test_budget_exclusion(self):
        d=source("twin")
        d["choices"][1]="include"
        d["budgets"]=[0,0]
        a=twin.twin(d)
        self.assertFalse(a["excluded"])
        self.assertEqual([a["amend_states"][k] for k in d["prediction_ids"][:2]],["waiting_resources"]*2)

    def test_impossible_ingestion(self):
        self.rejection("twin",lambda d:d["note"].update(ingested_at="2024-12-03T00:00:00Z"),"ingested_at")

    def test_unknown_formed(self):
        d=source("twin")
        d["note"]["formed_at"]=None
        a=twin.twin(d)
        self.assertEqual((a["candidates"],a["note_class"],a["rerun"]),([],"unverified",[0,0]))

    def test_fixed_models(self):
        d=source("cross")
        store,ref,materials=records.bind_design(d)
        replay.score_cells(d,store,ref,materials)
        d["models"][0]="冒名"
        for r in d["cells"][:2]:
            r["model"]="冒名"
        with self.assertRaisesRegex(Invalid,"model"):
            replay.score_cells(d,store,ref,materials)

    def test_redesigned_model(self):
        d=source("cross")
        a=twin.cross(d)
        d["models"][0]="冒名"
        for r in d["cells"][:2]:
            r["model"]="冒名"
        with self.assertRaisesRegex(Invalid,"design_ref"):
            twin.cross(d)
        d["design_ref"]=records.bind_design(d)[1]
        self.assertEqual(a,twin.cross(d))

    def test_losses_are_paired(self):
        d=source("cross")
        d["cells"][0]["output"][0]=dict(state="not_run",reason="budget")
        a=twin.cross(d)["full"]
        self.assertEqual((a["contrasts"][1]["n_common"],a["loss"],a["contrasts"][-1]["n_common"]),(20,1,19))

    def test_zero_budget(self):
        d=source("cross")
        d["budgets"]=[0,0]
        self.assertEqual(twin.cross(d)["dispatch"],[0,0])

    def test_zero_weight(self):
        d=source("cross")
        d["importance"]=[0,0]
        self.assertEqual(twin.cross(d)["dispatch"],[0,0])

    def test_interleaved_history(self):
        d=source("action")
        d["forecast_experiences"]=["預試","補記","預試"]
        d["episodes"][1]["want"]=None
        a=twin.action(d)
        self.assertEqual(a["uncertain"],[None,"首次可證實的偏離，之前有未知階段",None])
        self.assertEqual(a["first_by_forecast"],["continue","start",None])
        for k in ("forecast_experiences","forecasts","plan_versions"):
            d[k][0],d[k][1]=d[k][1],d[k][0]
        d["reassess"]["forecast"]=0
        b=twin.action(d)
        for k in ("stages","uncertain","first_by_forecast"):
            self.assertEqual(b[k],a[k][1::-1]+a[k][2:])

    def test_single_forecast(self):
        d=source("action")
        d.update(forecasts=d["forecasts"][:1],forecast_experiences=["預試"],plan_versions=[1],
                 reassess={"experience":"改期","forecast":0})
        self.assertEqual(twin.action(d)["first_by_forecast"],["continue"])

    def test_missing_forecast(self):
        self.rejection("action",lambda d:d.update(reassess=dict(experience="改期",forecast=3)),"reassess.forecast")

    def test_late_offline(self):
        d=source("action")
        d["offline"]=[]
        a=twin.action(d)
        d["offline"]=[101,102]
        self.assertEqual(a,twin.action(d))
        self.assertEqual((a["revised"],a["history"]),(False,1))

    def test_restarts_per_experience(self):
        d=source("action")
        d["episodes"][0]["work"]=[5,25]
        self.assertEqual(twin.action(d)["restarts"]["預試"],[25])

    def test_stop_before_start(self):
        self.rejection("action",lambda d:d["episodes"][0].update(stop=[1]),"stop")

    def test_recipe_extra(self):
        Review.bad_recipe(self,"d['panel.json']['extra']=1","extra")

    def test_recipe_reference(self):
        Review.bad_recipe(self,"d['habits.json']['preview']['habits'][0]=99","habits")

    def test_recipe_early_stop(self):
        Review.bad_recipe(self,"d['action.json']['episodes'][0]['stop']=[1]","stop")

    def test_recipe_snapshot(self):
        Review.bad_recipe(self,"d['habits.json']['preview']['output_after']=d['habits.json']['layouts']","output_after")

    def test_layout_sort(self):
        self.assertEqual(policy.rank_layouts(["a","b"],{}),["a","b"])
        self.assertEqual(policy.rank_layouts(["a","b"],{"a":"down"}),["b","a"])

    def test_resolution(self):
        self.assertNotEqual(replay.resolve("not_found",False),replay.resolve("not_found",True))

    def test_owner_record(self):
        self.assertEqual(replay.owner_view({}),{})
        self.assertEqual(replay.owner_view({},"s"),{"owner":"s"})

    def test_lookback_only(self):
        def view(n):
            return replay.visibility("lookback",n,"b",["q"],["b"],["b"])
        self.assertEqual(view(0),["q"])
        self.assertEqual(view(1),["q","prior/b"])

    def test_amend_binding_control(self):
        keys=["materials","base","candidates","graph"]
        self.assertEqual(replay.amend_binding(keys,1,1,[],{}),[409]*4)
        self.assertEqual(replay.amend_binding(keys,None,1,[],{}),[200,409,409,409])

    def test_trace_reference(self):
        d=source("cross")
        def trace():
            store,ref,_=records.bind_design(d)
            return replay.binding_trace(d,store,ref)[0]
        old=trace()
        d["references"][0]=None
        self.assertEqual(trace(),[None]+old[1:])

    def test_width_contract(self):
        records.width([[1,2]],2,"r")
        with self.assertRaisesRegex(Invalid,"r.0"):
            records.width([[1]],2,"r")

    def test_verdict_priority(self):
        self.assertEqual(twin.verdict(True,True,False,True),"錯")
        self.assertEqual(twin.verdict(True,False,False,True),"未到期")

    def test_cell_validity(self):
        self.assertEqual(twin.validity("done",0,2,2,False,0),"valid")
        self.assertEqual(twin.validity("done",None,2,2,False,0),"no_reference")

    def test_question_fold(self):
        self.assertEqual(twin.fold(["skip"]),"skipped")
        self.assertEqual(twin.fold(["skip","resume"]),"pending")


def audits():
    def add(name,fn):
        name="test_"+name
        if hasattr(Audit,name):
            raise ValueError(name)
        fn.__name__=name
        setattr(Audit,name,fn)

    for case,name,pattern in [
        ("長期","job","overview"),("內部","event","overview"),("agy","seat","overview"),
        ("negative","negative","charges"),("event/內部","internal","events"),
        ("event/","empty_event","events"),("bool","boolean","charges"),
        ("duplicate","duplicate","job"),("empty","empty","job"),("fields","fields","ledger")]:
        def daily(self,case=case,pattern=pattern):
            import generate
            docs,answer=generate.build()
            d=docs["daily.json"]
            self.assertEqual(policy.daily(d)["equal"],22)
            change_day(d,case)
            with self.assertRaisesRegex(Invalid,pattern):
                policy.daily(d)
            with patch.object(check,"read",lambda path:answer if path.stem=="expected" else docs[path.name]):
                with self.assertRaisesRegex(Invalid,pattern):
                    check.compute(ROOT)
        def recipe(self,case=case,pattern=pattern):
            Review.bad_recipe(self,"import test_revision;test_revision.change_day(d['daily.json'],"+repr(case)+")",pattern)
        add("daily_"+name,daily)
        add("recipe_daily_"+name,recipe)
    for name in ["new","event/另建"]:
        def daily_ok(self,name=name):
            import generate
            docs,answer=generate.build()
            d=docs["daily.json"]
            change_day(d,name)
            self.assertEqual(policy.daily(d)["equal"],22)
            generate.preflight(docs,answer)
            with patch.object(check,"read",lambda p:answer if p.stem=="expected" else docs[p.name]):
                self.assertEqual(check.compute(ROOT)["daily"]["equal"],22)
        add("daily_valid_"+("event" if "/" in name else name),daily_ok)
    for name,user,local,want in [("person",True,None,False),("override",True,False,True),("study",False,True,False)]:
        def dnd(self,user=user,local=local,want=want):
            ctx=dict(task="compare_tables",trigger="difficulty",visible=False,failures=2,preview=True)
            settings=dict(researcher=dict(dnd=user),study={} if local is None else dict(dnd=local))
            self.assertEqual(replay.remind(ctx,settings,[],False),want)
        add("quiet_"+name,dnd)
    for name,actor,result in [("null",None,"actor_missing"),("unknown","unknown","researcher_required"),
        ("system","system","researcher_required"),("simulation","simulation","simulation_cannot_decide"),
        ("twin","twin","simulation_cannot_decide"),("person","researcher","ok")]:
        def gate(self,actor=actor,result=result):
            d=source("gate")
            d["role"]=actor
            a=policy.gate(d)
            self.assertEqual((a["tools"],a["spoof"],a["replay"]),(result=="ok",result,"cached" if result=="ok" else result))
        add("actor_"+name,gate)
        if actor in ("simulation","system","researcher","twin"):
            def branch(self,actor=actor):
                d=source("branches")
                d.update(confirmed=True,people={"Codex":"seat","我":actor})
                a=panel.branches(d)
                ok=actor=="researcher"
                self.assertEqual((a["adopted"],a["without_choice"]),(ok,a["decision"] if ok else None))
            add("adoption_"+name,branch)
    for name,edit in [("scope",lambda d:d["edits"].__setitem__(0,["討論"])),
                      ("decision",lambda d:d["decisions"].update(h1="kept")),
                      ("effect",lambda d:d["judgments"][0].update(effect="none")),
                      ("version",lambda d:d["judgments"][0].update(version=2)),
                      ("unbound",lambda d:d.update(include_new=True))]:
        def preview(self,name=name,edit=edit):
            d=source("habits")
            old=policy.preview_inputs(d)
            self.assertEqual(replay.confirm(old,d),(200,"ok"))
            edit(d)
            self.assertEqual(replay.confirm(old,d),(200,"ok") if name=="unbound" else (409,"preview_changed"))
        add("live_preview_"+name,preview)
    for name,x,y,same in [("exclusion","只限新版","只限新版以外",False),("author","（王，2020）","（張，2020）",False),
                           ("object","僅限新版","只限舊版",False),("equivalent","僅限新版","只限新版",True)]:
        def style(self,x=x,y=y,same=same):
            self.assertEqual(panel.material_terms(x)==panel.material_terms(y),same)
        add("style_"+name,style)
    for key in ("material","version"):
        def dup(self,key=key):
            self.rejection("panel",lambda d:d["series"].append(dict(d["series"][0],**{key:"new"})),"duplicate")
        add("repeat_"+key,dup)
    for name,edit,word in [
        ("empty",lambda d:d["rediscovery"].update(source=""),"source"),
        ("unknown",lambda d:d["rediscovery"].update(source="未登記"),"source"),
        ("supply",lambda d:d["supply"].__setitem__(1,"2024-12-03T00:00:00Z"),"supply"),
        ("edit",lambda d:d.update(edit=99),"edit"),("overlap",lambda d:d.update(edit=d["stop"]),"edit"),
        ("factor",lambda d:d["changes"].__setitem__(2,d["changes"][0]),"changes"),
        ("spill",lambda d:d["trace"]["after_edit"][2].update(choice="續"),"after_edit")]:
        def isolation(self,edit=edit,word=word):
            self.rejection("branches",edit,word)
        add("isolation_"+name,isolation)
    for name in ("choice","reason"):
        for sealed in (False,True):
            def joint(self,name=name,sealed=sealed):
                d=source("twin")
                if sealed:
                    d["marked"]=[[],[]]
                    d["sealed_events"].append([1,1])
                    d["participation"][1][1]=True
                a=twin.twin(d)
                pos=int(name=="reason")
                if pos:
                    d["reasons"][1][1]="期限"
                else:
                    d["recent"][1]=1
                b=twin.twin(d)
                if not sealed:
                    self.assertEqual(a,b)
                    self.assertIsNone(a["matched"][1][pos][1])
                else:
                    self.assertEqual(a["ready"],[True,True])
                    self.assertEqual([r["matched"][1][pos][1] for r in [a,b]],[True,False])
            add(("sealed_" if sealed else "marked_")+name,joint)
    for name in ("expired","early","withdraw","new","other","downgrade","boundary","none"):
        def rights(self,name=name):
            d=source("gate")
            early="2025-01-07T00:00:00Z"
            want=[True,True,False,False,False]
            if name!="early":
                d["states"]=["enabled"]
            for i,c in enumerate(d["checkpoints"]):
                if name!="early":
                    c["states"]=1
                if name!="expired" and (name!="boundary" or i<3):
                    c["at"]=early
                if name in ("boundary","none"):
                    c["rights"]=0
            if name=="new":
                d["rights_log"][0]["version"]=2
            if name=="other":
                d["rights_log"][0]["source"]="乙"
            if name=="downgrade":
                d["rights_log"][0]["op"]="downgrade"
            if name=="expired":
                want=[False]*5
            if name in ("none","boundary"):
                d["rights_log"]=[]
                want=[True]*3+[False]*2
            if name=="none":
                d["expires"]=None
            if name in ("new","other","none"):
                want=[True]*5
            self.assertEqual(policy.gate(d)["points"],want)
        add("rights_"+name,rights)
    for name in ("deadline","too_soon","no_at","no_deadline","early_person","new_seat","foreign",
                 "duplicate","replay","conflict","absent","double_seal","after"):
        def transition(self,name=name):
            d=source("rounds")
            rows=d["log"]
            absent=rows[2]
            before="2025-01-04T23:59:59Z"
            if name in ("deadline","too_soon","no_at","no_deadline","early_person"):
                absent.update(actor="researcher" if name=="early_person" else "system",
                              at=before if name in ("early_person","too_soon") else "2025-01-05T00:00:00Z")
                if name=="no_at":
                    del absent["at"]
                if name=="no_deadline":
                    del d["log_round"]["absent_after"]
            if name in ("duplicate","new_seat","after"):
                event=copy.deepcopy(rows[1])
                event["request_id"]="another"
                if name=="new_seat":
                    d["log_round"]["seats"].append("Codex")
                    event["execution"]["seat"]="Codex"
                rows.insert(len(rows) if name=="after" else 2,event)
            if name=="absent":
                rows.pop(2)
            if name=="double_seal":
                rows.insert(4,dict(rows[3],request_id="duplicate"))
            if name=="foreign":
                rows[1]["execution"]["panel_study"]="other"
            for i,r in enumerate(rows,1):
                r["seq"]=i
            if name in ("replay","conflict"):
                rows.append(dict(rows[1]))
                if name=="conflict":
                    rows[-1]["actor"]="seat"
            if name in ("early_person","deadline","new_seat","replay"):
                a=panel.rounds(d)
                self.assertEqual((len(a["transitions"]),a["transitions"][-1],a["replay_once"]),
                                 (12 if name=="new_seat" else 11,"revealed",True))
            else:
                with self.assertRaisesRegex(Invalid,"log"):
                    panel.rounds(d)
        add("round_"+name,transition)


audits()


if __name__=="__main__":
    unittest.main()
