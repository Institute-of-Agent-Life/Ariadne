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
        self.assertEqual(replay.question_set([[True]],[False],[["answer"]],[1],[1]),([True],[0]))
        self.assertEqual(replay.question_set([[False]],[False],[["answer"]],[1],[1]),([False],[]))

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
        self.probe("twin",lambda d:d["choices"].__setitem__(slice(2),["exclude","include"]),"excluded",False)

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
        self.probe("action",edit,"uncertain","首次可證實的偏離，之前有未知階段")

    def test_late_helper(self):
        self.probe("action",lambda d:d["episodes"][3].update(helper=[101]),"helper",None)

    def test_enum(self):
        self.probe("action",lambda d:d["forecasts"][0].__setitem__(0,"maybe"),error="forecasts")

    def test_stop_order(self):
        self.probe("action",lambda d:d["episodes"][0].update(stop=[14,10]),error="stop")

    def test_other_origin(self):
        self.probe("branches",lambda d:d["starts"].__setitem__(1,1),error="starts")

    def test_third_spills(self):
        self.probe("branches",lambda d:d["after"][1].update(choice="停"),error="after")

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


if __name__=="__main__":
    unittest.main()
