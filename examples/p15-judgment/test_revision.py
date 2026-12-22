"""Synthetic r7 controls. Direct calls deliberately bypass fixture premises."""
import copy
from contextlib import redirect_stdout
import io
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


import generate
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


class Closing(unittest.TestCase):
    """Recipes must fail before the first write. Derivations read every relevant record."""
    def generated(self,*edits):
        docs,answer=generate.build()
        for key,edit in edits:
            edit(docs[key+".json"])
        with tempfile.TemporaryDirectory() as tmp:
            error=None
            with patch.object(generate,"build",lambda:(docs,answer)),redirect_stdout(io.StringIO()):
                try:
                    generate.main(Path(tmp))
                except Invalid as e:
                    error=str(e)
            return len(list(Path(tmp).iterdir())),error

    def result(self,key,edit=None):
        d=source(key)
        if edit:
            edit(d)
        return check.FUNCTIONS[key](d)

    def test_contract_types(self):
        for form,good,bad in [(generate.NAT,0,-1),(generate.POS,1,0),(generate.BIT,1,True),(generate.TEXT,"x",""),
                              (generate.DAY,"2025-01-05T00:00:00Z","2025-01-05"),(bool,False,0),([generate.NAT],[],[None]),
                              ({"a":bool,"b?":bool},{"a":True},{"b":True}),((None,"x"),None,"y")]:
            generate.shape(good,form,"p")
            with self.assertRaisesRegex(ValueError,"p"):
                generate.shape(bad,form,"p")

    def test_contract_sources(self):
        docs,answer=generate.build()
        generate.preflight(docs,answer)
        del docs["stop.json"]
        with self.assertRaisesRegex(Invalid,"file set"):
            generate.preflight(docs,answer)

    # Several selected judgments and several citations
    def selected(self,order,h1="confirmed",h2="confirmed"):
        d=source("habits")
        d["decision_seq"]=1
        d["decisions"].update(h1=h1,h2=h2)
        d["judgments"][0]["confirmed"]=h1=="confirmed"
        d["judgments"][1]["confirmed"]=h2=="confirmed"
        d["preview"]["items"]=order
        if h1!="confirmed":
            d["preview"]["output_after"]=d["layouts"]
        return policy.habits(d)

    def test_selected_both(self):
        a,b=self.selected(["h1","h2"]),self.selected(["h2","h1"])
        self.assertEqual((a["reminders"],a["after"]),([False]*3,["side","inline","bottom"]))
        for key in set(a)-{"preview"}:
            self.assertEqual(a[key],b[key],key)

    def test_selected_layout_only(self):
        for order in (["h1","h2"],["h2","h1"]):
            a=self.selected(order,h2="undecided")
            self.assertEqual((a["reminders"],a["after"]),([True]*3,["side","inline","bottom"]))

    def test_selected_timing_only(self):
        for order in (["h1","h2"],["h2","h1"]):
            a=self.selected(order,h1="kept")
            self.assertEqual((a["reminders"],a["after"]),([False]*3,["inline","side","bottom"]))

    def accepted(self,cites,action):
        d=source("habits")
        d["events"]=[]
        for r in d["feedback"]:
            r["events_head"]=0
        d["feedback"][1]["response"]=action
        d["judgments"][0]["cites"]=cites
        return policy.habits(d)

    def test_accepted_citation_order(self):
        for cites in (["s0","s1"],["s1","s0"]):
            a=self.accepted(cites,"accepted")
            self.assertEqual((a["questioned"],a["ranking"][-1]),(["h1"],["inline","side","bottom"]),cites)

    def test_closed_citation_order(self):
        for cites in (["s0","s1"],["s1","s0"]):
            a=self.accepted(cites,"closed")
            self.assertEqual((a["questioned"],a["ranking"][-1]),([],["inline","bottom","side"]),cites)

    def test_rule_withdrawn(self):
        d=source("habits")
        old=policy.preview_inputs(d)
        self.assertEqual(replay.confirm(old,d),(200,"ok"))
        d["rules"]=[1,2]
        self.assertEqual(replay.confirm(old,d),(200,"ok"))
        d["rules"]=[2]
        self.assertEqual(replay.confirm(old,d),(409,"preview_changed"))

    # Recovery
    def recovery(self,role,case="valid"):
        d=source("gate")
        d.update(role=role,expires=None,rights_log=[],states=["enabled"])
        for c in d["checkpoints"]:
            c.update(rights=0,states=1)
        n=d["points"].index("recover")
        if case=="expired":
            d["expires"]=d["checkpoints"][n]["at"]
        if case=="withdrawn":
            d["rights_log"]=source("gate")["rights_log"][:1]
            for c in d["checkpoints"][n:]:
                c["rights"]=1
        if case=="disabled":
            d["states"]=["enabled","disabled"]
            for c in d["checkpoints"][n:]:
                c["states"]=2
        seen={}
        original=replay.run_batch
        def follow(*args):
            return original(*args,trace=seen)
        with patch.object(replay,"run_batch",follow):
            a=policy.gate(d)
        return a["recovered"],a["idempotent"],seen["intents"],sorted(seen["receipts"])

    def test_recover_partial(self):
        # A registration interrupted after its first row is completed before any intent.
        for partial in ([True,True],[True,False],[False,False]):
            trace={}
            self.assertEqual(replay.run_batch([3,2],partial,["waiting"]*2,True,trace),([2,2],True))
            self.assertEqual(sorted(trace["receipts"].items()),[(0,(0,3)),(1,(1,2))])
            self.assertEqual(replay.run_batch([3,2],partial,["waiting"]*2,False,trace),([2,0],True))
            self.assertEqual((trace["intents"],trace["receipts"]),([],{}))

    def settings(self,states,first,later):
        d=source("gate")
        d.update(role="researcher",expires=None,rights_log=[],states=states)
        for i,c in enumerate(d["checkpoints"]):
            c.update(rights=0,states=later if i else first)
        a=policy.gate(d)
        return a["points"],a["invalidated"]

    def test_disabled_before_registration(self):
        self.assertEqual(self.settings(["disabled","enabled"],2,2),([True]*5,False))

    def test_disabled_after_registration(self):
        self.assertEqual(self.settings(["enabled","disabled","enabled"],1,3),([True]+[False]*4,True))

    # Contaminated history
    def revisited(self,polluted):
        def edit(d):
            rows={r["session"]:r for r in d["attempts"]}
            if polluted:
                rows["S22"]["received"]=rows["S22"]["received"]+["舊意見"]
            rows["S22"]["initial"]=rows["S23"]["revisit"]="須可比"
        a=self.result("rounds",edit)
        return a["contamination"],a["reconsider"],a["revisions"]

    def test_polluted_history(self):
        self.assertEqual(self.revisited(True),(["S22"],None,0))

    def test_clean_history(self):
        self.assertEqual(self.revisited(False),([],["限新","須可比","限新"],2))

    def test_polluted_history_kept(self):
        # The log still has to name the opinion that the seat really gave.
        def edit(d):
            rows={r["session"]:r for r in d["attempts"]}
            rows["S22"]["received"]=rows["S22"]["received"]+["舊意見"]
            rows["S22"]["initial"]="須可比"
        with self.assertRaisesRegex(Invalid,"attempts.revisit own prior only"):
            self.result("rounds",edit)

    # Active units and prepared answers
    def test_prepared_tail(self):
        base=self.result("stop")
        self.assertEqual((base["alternate"],base["active"]),(["stable_share",16,True],[True,False]))
        for tail in ("","-----","1111","0-0-0","1"*12):
            a=self.result("stop",lambda d:d["series"].__setitem__(0,"01"*8+tail))
            self.assertEqual(a,base,tail)

    def test_active_per_unit(self):
        d=source("stop")
        def judge(s):
            return panel.stopping(s,d["window"],d["minimum"],panel.ratio(d["delta"]),d["cap"],d["attempts"])
        settled,moving="01"*8,"0"*8+"1"*12
        units={("Codex","a"):[settled],("Claude Code","a"):[moving],("Codex","b"):[settled,moving]}
        at=panel.activity(units,[15,16,20],judge)
        self.assertEqual(at,[set(units),{("Claude Code","a"),("Codex","b")},{("Claude Code","a"),("Codex","b")}])
        units[("Claude Code","a")]=[settled]
        self.assertEqual(panel.activity(units,[16],judge),[{("Codex","b")}])

    def test_unit_assignment(self):
        self.assertEqual(self.result("stop",lambda d:d.update(units={"a":[0]}))["active"],[True,False])
        self.assertEqual(self.result("stop",lambda d:d.update(units={"a":[0],"b":[1]}))["active"],[True,True])

    # Question groups
    def test_unsealed_reasons(self):
        self.assertEqual([self.result("twin")[k] for k in ("reason_pair","legal")],[["期限","測量"],9])
        a=self.result("twin",lambda d:d["sealed_events"].pop())
        self.assertEqual((a["ready"],a["reason_pair"],a["legal"],a["independent_items"]),([False,False],[None,None],0,[]))

    def test_missing_cell_reason(self):
        def edit(text):
            def change(d):
                d["marked"]=[[],[[0,1],[1,1]]]
                d["participation"][0][1]=False
                d["sealed_events"].remove([0,1])
                d["reasons"][1][0]=text
            return change
        a,b=(self.result("twin",edit(t)) for t in ("測量","期限"))
        self.assertEqual(a,b)
        self.assertEqual((a["ready"][-1],a["reason_pair"]),(True,["期限",None]))
        self.assertEqual([row[1] for row in a["matched"][0]],[None]*3)

    def test_present_cell_reason(self):
        a,b=(self.result("twin",lambda d:d["reasons"][1].__setitem__(0,t))["reason_pair"] for t in ("測量","期限"))
        self.assertEqual((a,b),(["期限","測量"],["期限","期限"]))

    def test_skipped_reasons(self):
        a=self.result("twin",lambda d:d.update(states=[["skip"]]*4,action_at_reveal=[1]*4))
        self.assertEqual((a["opened"],a["reason_pair"],a["independent_items"],a["legal"]),([],[None,None],[],4))

    def resumed(self,peek,order=("skip","resume","answer")):
        return self.result("twin",lambda d:d.update(peek=peek,states=[list(order)]*4,action_at_reveal=[1]*4))

    def test_resumed_independence(self):
        # Question 0 is answered while nothing is open. Every later one follows a reveal.
        a=self.resumed(3)
        self.assertEqual((a["opened"],a["resumed_open"],a["independent_items"]),([],[0,1,2,3],[0]))

    def test_resumed_peeked(self):
        for peek in (0,1):
            self.assertEqual(self.resumed(peek)["independent_items"],[])

    def test_shared_reason_revealed(self):
        def edit(d,reason):
            d["reasons_shared"]=["欄義","別的","期限",reason]
        a=self.result("twin",lambda d:edit(d,"欄義"))
        self.assertEqual((a["opened"],a["independent_items"]),([0,3],[]))
        b=self.result("twin",lambda d:edit(d,"日誌"))
        self.assertEqual((b["opened"],b["independent_items"]),([0,3],[3]))

    def test_answered_still_sealed(self):
        record=dict(choice="甲")
        def view(*flags):
            return replay.sealed_question("group","q","due",record,*flags)
        sealed=dict(set="group",question="q",sealed=True,due="due")
        self.assertEqual([view(True,False),view(False,True),view(False,False)],[sealed]*3)
        self.assertEqual(view(True,True),record)
        self.assertIsNone(view(True,True,False))

    def opened(self,states,cut,participation=None):
        rows=participation or [[True]]*len(states)
        return replay.question_set(rows,[[]],states,cut,[1],detail=True)["public"]

    def test_public_events(self):
        self.assertEqual(self.opened([["answer"],["answer"]],[1,1]),["group_started","item_opened","item_opened","group_opened"])
        self.assertEqual(self.opened([["answer"],["postpone"]],[1,1]),["group_started","item_opened"])

    def test_public_recovery(self):
        states=[["answer"],["postpone","resume","answer"]]
        self.assertEqual(self.opened(states,[1,1]),["group_started","item_opened","item_opened","group_opened"])
        self.assertEqual(self.opened([states[0],["postpone","resume"]],[1,1]),["group_started","item_opened"])

    def test_public_not_ready(self):
        self.assertEqual(self.opened([["answer"],["answer"]],[1,1],[[True],[False]]),[])

    # Amendments
    def amended(self,choices,edit=None):
        def change(d):
            d["choices"]=choices
            if edit:
                edit(d)
        a=self.result("twin",change)
        return [a["amend_states"],a["direct"],a["indirect"],a["rerun"],a["pending"]]

    def test_partial_decision(self):
        self.assertEqual(self.amended(["include",None,None]),
            [{"預測":"waiting_resources","另案":"undecided","比較":"waiting_resources","無關":"unaffected"},["預測"],["比較"],[0,0],True])

    def test_partial_exclusion(self):
        a=self.amended(["exclude",None,None])
        self.assertEqual((a[0]["預測"],a[0]["另案"],a[1],a[3],a[4]),("excluded","undecided",[],[0,0],True))

    def test_partial_reordered(self):
        def swap(d):
            for k in ("decision_ids","choices"):
                d[k][:2]=d[k][:2][::-1]
        self.assertEqual(self.amended(["include",None,None],swap),self.amended(["include",None,None]))

    def test_decisions_completed(self):
        a=self.amended(["include","include",None])
        self.assertEqual((a[0]["預測"],a[0]["另案"],a[1],a[3],a[4]),("done","done",["預測","另案"],[1,3],False))
        b=self.amended(["include","exclude",None])
        self.assertEqual((b[0]["預測"],b[0]["另案"],b[4]),("done","excluded",False))

    # Experiences
    def test_reordered_experiences(self):
        base=self.result("action")
        self.assertEqual(base["unknown"],"未知")
        for order in ([2,1,0,3],[3,2,1,0],[1,2,3,0]):
            a=self.result("action",lambda d:d.update(episodes=[d["episodes"][i] for i in order]))
            for key in base:
                # These two list each experience by position, without the reassessed one.
                want=[base[key][i] for i in order if i<3] if key in ("observations","first") else base[key]
                self.assertEqual(a[key],want,key)

    def test_recorded_start(self):
        def edit(d):
            d["episodes"][2].update(start=5,work=[5])
        self.assertNotEqual(self.result("action",edit)["unknown"],"未知")

    def restarted(self,days,offline):
        def edit(d):
            row=next(r for r in d["episodes"] if r["id"]==d["reassess"]["experience"])
            row["stop"]=[14]
            if not offline:
                row["work"]+=days
            d["offline"]=days if offline else []
        return self.result("action",edit)["restarts"]["改期"]

    def test_offline_restart(self):
        self.assertEqual((self.restarted([15,25],True),self.restarted([15,25],False)),([15],[15]))
        self.assertEqual(self.restarted([],True),[])

    def test_late_offline_restart(self):
        self.assertEqual(self.restarted([101,102],True),self.restarted([],True))


def closures():
    def add(name,fn):
        name="test_"+name
        if hasattr(Closing,name):
            raise ValueError(name)
        fn.__name__=name
        setattr(Closing,name,fn)

    def refuse(name,key,edit,pattern,control=None):
        """The derivation and the generator refuse it, without a file. The control differs in that field only."""
        def derived(self):
            self.result(key,control)
            with self.assertRaisesRegex(Invalid,pattern[0]):
                self.result(key,edit)
        def recipe(self):
            self.assertEqual(self.generated((key,control or (lambda d:None))),(12,None))
            count,error=self.generated((key,edit))
            self.assertEqual(count,0)
            self.assertRegex(error or "accepted",key+r"\.json.*"+pattern[-1])
        if pattern[0]:
            add(name,derived)
        add("recipe_"+name,recipe)

    def factor(d,row):
        d["changes"][1]=row
        for rows in d["trace"].values():
            rows[1]["conditions"]=row
    refuse("forecast_version","twin",lambda d:d["forecast_log"][1].update(version=99),["forecast_log.version","forecast_log.1.version"])
    refuse("forecast_actor","twin",lambda d:d["forecast_log"][0].update(actor="researcher"),["forecast_log.0.actor"])
    refuse("rights_version","gate",lambda d:d["rights_log"][0].update(version=99),["rights_log"],
           lambda d:d["rights_log"][0].update(version=2))
    refuse("rights_time","gate",lambda d:d["checkpoints"][3].update(at="2025-01-07T00:00:00Z"),["checkpoints"],
           lambda d:d["checkpoints"][3].update(at=d["checkpoints"][4]["at"]))
    refuse("rights_point","gate",lambda d:d["checkpoints"].pop(),["points|checkpoints"])
    refuse("submit_attempt","rounds",lambda d:d["log"][1]["execution"].update(attempt=0),["attempt"],
           lambda d:d["log"][1]["execution"].update(attempt=2))
    refuse("execution_rep","rounds",lambda d:d["attempts"][0]["identity"].update(rep=3),["attempts.*identity"])
    refuse("sealed_mark","twin",lambda d:d["marked"][1].append([0,0]),["marked"])
    refuse("unknown_reassess","action",lambda d:d["reassess"].update(experience="未登記"),["reassess.experience"],
           lambda d:d["reassess"].update(experience="補記"))
    for key in ("plan_versions","forecast_experiences"):
        refuse("no_"+key,"action",lambda d,key=key:d.pop(key),[key])
    refuse("repeated_factor","branches",lambda d:factor(d,d["changes"][0]),["changes"])
    refuse("lost_participant","panel",lambda d:d.update(participating=d["participating"][:-1]),["participating"],
           lambda d:d.update(participating=d["participating"][::-1]))
    refuse("stop_window","stop",lambda d:d.update(window=0),["window"])
    refuse("stop_delta","stop",lambda d:d.update(delta="1_0"),["delta"],lambda d:d.update(delta="0.25"))
    refuse("stop_mode","stop",lambda d:d.update(modes=["fixed","later"]),["modes"],lambda d:d.update(modes=["auto","fixed"]))
    refuse("stop_budget","stop",lambda d:d.update(budgets=[-1,4]),["budgets"],lambda d:d.update(budgets=[0,4]))
    refuse("negative_budget","cross",lambda d:d.update(budgets=[0,-1]),["budgets"],lambda d:d.update(budgets=[0,0]))
    refuse("negative_sample","cross",lambda d:d.update(importance=[1,-1]),["importance"],lambda d:d.update(importance=[1,0]))
    refuse("zero_cost","cross",lambda d:d.update(cost=0),["cost"],lambda d:d.update(cost=1))
    refuse("negative_amendment","twin",lambda d:d.update(budgets=[1,-1]),["budgets"],lambda d:d.update(budgets=[1,0]))
    for key in ("branches","rounds"):
        for name,value in (("text","false"),("number",1),("null",None)):
            refuse(key+"_confirmed_"+name,key,lambda d,value=value:d.update(confirmed=value),["confirmed"],
                   lambda d:d.update(confirmed=True))
    refuse("judgment_confirmed","habits",lambda d:d["judgments"][0].update(confirmed="false"),["judgments.confirmed","judgments.0.confirmed"])
    for name,edit,path in [
        ("candidate",lambda d:d["preview"]["candidates"][0].update(version=99),"candidates"),
        ("settings",lambda d:d["preview"]["settings"].__setitem__(1,99),"settings"),
        ("researcher",lambda d:d["preview"].update(researcher_setting=99),"settings|researcher_setting"),
        ("correction",lambda d:d["preview"].update(corrections=[99]),"corrections"),
        ("preview",lambda d:d["preview"].update(version=99),"version|corrections")]:
        refuse("unregistered_"+name,"habits",edit,["preview.*("+path+")"])
    refuse("unregistered_rule","habits",lambda d:d.update(rules=[2]),[None,"rule_version"],lambda d:d.update(rules=[1,2]))

    def allow(name,key,edit,broken,pattern,want=None):
        """A legal recipe that differs from the bundled one, next to its illegal neighbour."""
        def legal(self):
            result=self.result(key,edit)
            for field,value in (want or {}).items():
                self.assertEqual(select(result,field),value,field)
            self.assertEqual(self.generated((key,edit)),(12,None))
        def illegal(self):
            count,error=self.generated((key,broken))
            self.assertEqual(count,0)
            self.assertRegex(error or "accepted",key+r"\.json.*"+pattern)
        add("recipe_"+name,legal)
        add("recipe_"+name+"_broken",illegal)

    def absence(at):
        return lambda d:d["log"][2].update(actor="system",at=at)
    allow("system_absence","rounds",absence("2025-01-05T00:00:00Z"),absence("2025-01-04T23:59:59Z"),"absence before the deadline")
    allow("seat_submission","rounds",lambda d:d["log"][1].update(actor="seat"),
          lambda d:d["log"][1].update(actor="simulation"),"operation role")
    allow("same_resend","rounds",lambda d:d["log"].append(dict(d["log"][1])),
          lambda d:d["log"].append(dict(d["log"][1],actor="seat")),"different retry",{"replay_once":True})
    def seal(d,event=True):
        d["marked"]=[[],[]]
        d["participation"][1][1]=True
        if event:
            d["sealed_events"].append([1,1])
    allow("late_seal","twin",seal,lambda d:seal(d,False),"pair coverage",{"ready":[True,True],"missing":0})
    def unrun(**extra):
        return lambda d:d["cells"][0]["output"].__setitem__(0,dict(state="not_run",reason="budget",**extra))
    allow("not_run","cross",unrun(),unrun(output=1),r"cells\.0\.output\.0")
    allow("sealed_order","twin",lambda d:d["sealed_events"].reverse(),
          lambda d:d["sealed_events"].append(d["sealed_events"][0]),"sealed_events",{"ready":[False,True]})

    for role in (None,"unknown","simulation","twin","system","researcher"):
        for case in ("valid","expired","withdrawn","disabled"):
            def recover(self,role=role,case=case):
                issued=[0,1] if role=="researcher" and case=="valid" else []
                self.assertEqual(self.recovery(role,case),([2,len(issued)],True,issued,issued))
            add("recover_"+(role or "nobody")+"_"+case,recover)


closures()


if __name__=="__main__":
    unittest.main()
