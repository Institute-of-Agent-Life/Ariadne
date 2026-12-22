"""Synthetic mutation audit. Re-execute the edited definitions in isolated interpreters."""
import ast
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT=Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
sys.dont_write_bytecode=True


def suite(names):
    import test_cases, test_faults, test_revision
    loader=unittest.TestLoader()
    modules=[test_cases,test_faults,test_revision]
    tests=unittest.TestSuite(loader.loadTestsFromModule(m) for m in modules)
    def leaves(group):
        for test in group:
            if isinstance(test,unittest.TestSuite):
                yield from leaves(test)
            elif not names or test._testMethodName in names:
                yield test
    selected=list(leaves(tests))
    result=unittest.TestResult()
    unittest.TestSuite(selected).run(result)
    print(json.dumps(dict(run=[t._testMethodName for t in selected],
                          failures={t._testMethodName:next((s for s in e.splitlines() if "AssertionError" in s),e.splitlines()[-1]) for t,e in result.failures},
                          errors={t._testMethodName:e.splitlines()[-1] for t,e in result.errors})))
    return


def execute(path,*names):
    out=subprocess.run([sys.executable,"-IB",path/"mutations.py","--suite",*names],
                       cwd=path,check=True,text=True,capture_output=True)
    result=json.loads(out.stdout)
    if not result["run"] or names and set(names)!=set(result["run"]):
        raise ValueError("missing scenario "+str(names))
    return result


def suite_positions():
    """Give each registered position a result with the baseline cell, then one with a wrong cell."""
    import copy
    import test_cases as cases
    from common import encode,select
    pool={}
    def collect(value,group):
        if isinstance(value,(dict,list)):
            for item in value.values() if isinstance(value,dict) else value:
                collect(item,group)
        elif value is not None and type(value) is not bool:
            pool.setdefault((group,type(value)),{})[encode(value)]=value
    for group,answer in json.loads((ROOT/"expected.json").read_bytes()).items():
        collect(answer,group)
    def misplace(base,value,group):
        """Move the first change to the next cell, or take another registered value of its type."""
        if isinstance(base,dict) and isinstance(value,dict) and set(base)==set(value) or \
                isinstance(base,list) and isinstance(value,list) and len(base)==len(value):
            keys=list(base) if isinstance(base,dict) else list(range(len(base)))
            changed=[k for k in keys if encode(base[k])!=encode(value[k])]
            for k in changed:
                for other in keys:
                    wrong=copy.deepcopy(base)
                    wrong[other]=copy.deepcopy(value[k])
                    if other!=k and encode(wrong) not in (encode(base),encode(value)):
                        return wrong
            wrong=copy.deepcopy(base)
            wrong[changed[0]]=misplace(base[changed[0]],value[changed[0]],group)
            return wrong
        if bool in (type(base),type(value)):
            return not value if type(value) is bool else not base
        kind=type(base) if value is None else type(value)
        if kind in (list,dict):
            return kind() if value and base else [value,base]
        known=[v for k,v in sorted(pool.get((group,kind),{}).items()) if k not in (encode(base),encode(value))]
        return known[0] if known else None
    real=cases.output
    rows=[]
    for plan in json.loads((ROOT/"acceptance/scope.json").read_bytes()).values():
        for item in plan.get("cases",[plan]) if plan["scope"]=="in_round" else []:
            for test in item["tests"]:
                if test["type"]!="fixture" or ":fixture:" in test["id"] and not test["id"].startswith("V127/01:"):
                    continue
                key,tail=item["input"].split(".",1)
                row=dict(id=test["id"],name=test["name"],field=item["input"],invariant=item["input"] in cases.INVARIANTS,
                         binary=type(item["expect"]) is bool)
                for mode in ("baseline","wrong"):
                    seen=[]
                    def fake(run,data,**kwargs):
                        result=real(run,data,**kwargs)
                        value=select(result,tail)
                        flip=mode=="wrong" and row["binary"]
                        if tail=="redesign" and value==[True]*3:
                            return result
                        if flip:
                            # The only other value is the variant itself, so hold it from the control on.
                            cell=not item["expect"]
                        elif encode(value)==encode(item["expect"]):
                            return result
                        else:
                            cell=item["expect"] if mode=="baseline" else misplace(item["expect"],value,key)
                        seen.append([value,cell])
                        result=copy.deepcopy(result)
                        cases.replace(result,tail,cell)
                        return result
                    cases.output=fake
                    try:
                        outcome=unittest.TestResult()
                        cases.Scenarios(test["name"]).run(outcome)
                    finally:
                        cases.output=real
                    failed=[e.strip().splitlines()[-1] for _,e in outcome.failures]
                    row[mode]=dict(killed=bool(failed) and not outcome.errors and bool(seen),cell=seen[-1:],
                                   why=(failed+[e.strip().splitlines()[-1] for _,e in outcome.errors]+["passed"])[0][-160:])
                rows.append(row)
    print(json.dumps(rows,ensure_ascii=False))


def substitute(path,fn,answer):
    source=Path(fn.__code__.co_filename)
    text=source.read_text()
    node=next(n for n in ast.parse(text).body if isinstance(n,ast.FunctionDef) and n.name==fn.__name__)
    lines=text.splitlines(True)
    lines[node.lineno-1:node.end_lineno]=[f"def {fn.__name__}(d):\n    return {answer!r}\n"]
    target=path/source.name
    target.write_text("".join(lines))
    return target


def audit():
    import check
    from common import read
    with tempfile.TemporaryDirectory() as tmp:
        path=Path(tmp)
        for f in ROOT.glob("[a-z]*"):
            if f.is_file() and f.suffix in (".py",".json"):
                shutil.copyfile(f,path/f.name)
        (path/"acceptance").mkdir()
        shutil.copyfile(ROOT/"acceptance/scope.json",path/"acceptance/scope.json")
        clean=execute(path)
        if clean["errors"] or clean["failures"]:
            raise ValueError(clean["failures"] or clean["errors"])
        print("Original PASS",len(clean["run"]),flush=True)
        for name,fn in check.FUNCTIONS.items():
            target=substitute(path,fn,fn(read(ROOT/(name+".json"))))
            result=execute(path)
            killed=[(t,msg) for t,msg in result["failures"].items()
                    if t in clean["run"] and ("unchanged" in msg or "not raised" in msg)]
            if not killed:
                raise ValueError(name+" uncovered")
            print("FIXED",name,*killed[0],flush=True)
            shutil.copyfile(ROOT/target.name,target)
        out=subprocess.run([sys.executable,"-IB",path/"mutations.py","--positions"],
                           cwd=path,check=True,text=True,capture_output=True)
        rows=json.loads(out.stdout)
        if len(rows)!=POSITIONS:
            raise ValueError("positions "+str(len(rows)))
        alive=[(r["id"],r["field"],mode,r[mode]) for r in rows for mode in ("baseline","wrong") if not r[mode]["killed"]]
        if alive:
            raise ValueError("position survived "+str(alive))
        for kind,label in (("invariant","INVARIANT"),("binary","BINARY")):
            for r in rows:
                if r[kind] and not (kind=="binary" and r["invariant"]):
                    print(label,r["id"],r["field"],"baseline:",r["baseline"]["why"],"| other:",r["wrong"]["why"],flush=True)
        print("Positions",len(rows),"baseline killed",len(rows),"wrong cell or value killed",len(rows),
              "invariant",sum(r["invariant"] for r in rows),"binary",sum(r["binary"] for r in rows),flush=True)
        # Negative control: compare an edited answer only. Even unchanged reducers
        # pass this check, so it must never supply a semantic mutation kill.
        from common import Invalid
        original=read(ROOT/"expected.json")
        changed=json.loads(json.dumps(original))
        changed["panel"]["memory"]["pp"]+=1
        try:
            check.compare(original,changed,"expected")
        except Invalid:
            if set(clean["run"]) & {"test_semantics"}:
                raise ValueError("answer-only coverage counted")
            print("Answer-only coverage 0, uncovered",flush=True)
        else:
            raise ValueError("answer-only comparison failed")
        for plan in read(path/"acceptance/scope.json").values():
            for item in plan.get("cases",[plan]):
                if not item.get("input","").startswith("habits.preview."):
                    continue
                for test in item["tests"]:
                    if test["type"]!="fixture":
                        continue
                    field=test["id"].split(":")[-1] if ":fixture:" in test["id"] else item["input"].split(".")[-1]
                    # Drop the copy inside the advice input and whatever this field resolves to.
                    dropped=(field,RESOLVED.get(field,field))
                    MUTATIONS["replay"].append((test["name"],"    return 200 if digest(binding)",
                        "    binding,new=({k:{a:b for a,b in v.items() if a not in "+repr(dropped)+"} if k=='input' else v\n"
                        "                  for k,v in x.items() if k not in "+repr(dropped)+"} for x in (binding,new))\n"
                        "    return 200 if digest(binding)"))
        for name,tests in MUTATIONS.items():
            for method,*changes in tests:
                source=ROOT/(name+".py")
                text=source.read_text()
                # A defect guarded in several places takes several replacements, each matched once.
                for before,after in zip(changes[::2],changes[1::2]):
                    if text.count(before)!=1:
                        raise ValueError(method+" ambiguous mutation "+before)
                    text=text.replace(before,after)
                target=path/source.name
                target.write_text(text)
                failure=execute(path,method)
                if method not in failure["failures"] or failure["errors"]:
                    raise ValueError(method+" survived "+str(failure))
                print("FAULT",method,failure["failures"][method][:120],flush=True)
                shutil.copyfile(source,target)


def projected(name):
    """Trust one daily file instead of the ledger, and let longterm values through."""
    return ('blocked={v:key for','blocked={} and {v:key for',
            'need(encode(source)==encode({k:v}),',f'need(name=="{name}" or encode(source)==encode({{k:v}}),',
            'source=checks[name]',f'source=source if name=="{name}" else checks[name]')


# Positions of the ledger. The remaining fixture methods bind one preview field each.
POSITIONS=540
# A bound field that decides another bound field.
RESOLVED=dict(corrections="scope",habits="judgments",rule_version="rule_registered",scope="output_after",decisions="output_after")
MUTATIONS={
    "policy":[
        ("test_dagger_no_entry",'need(row["cli"]=="habit "+action','need(True'),
        ("test_system_origin",'not (origin=="researcher" and system)','True'),
        ("test_overview_items_seat",*projected("overview")),
        ("test_close_alone","single=int(","single=1+int("),
        ("test_close_order","single_down=preference","single_down=True or preference"),
        ("test_reason_before_adoption","no_reason=all(k in closed and","no_reason=all(not later[k] and k in closed and"),
        ("test_inference_as_quote","said=heard","said=heard+[selected[0]['statement']]"),
        ("test_undecided_unchanged","states=states,","states=[states[0],states[1],[]],"),
        ("test_other_study_unchanged","states=states,","states=[states[0],[],states[2]],"),
        ("test_revoked_history","**versioned,undo","**dict(versioned,history=versioned['history'][1:]),undo"),
        ("test_both_jobs",*projected("jobs")),
        ("test_both_budget",*projected("budget")),
        ("test_both_events",*projected("events")),
        ("test_both_seat",*projected("overview")),
        ("test_rights_boundary","points=checks","points=[checks[-1]]*5"),
        ("test_timing_only","suppress=any(","suppress=False and any("),
        ("test_N0_05_3_habits_unblocked","unblocked=not any(p09(acts) for _,acts in contexts)","unblocked=True"),
        ("test_selected_both",'selected=[j for j in d["judgments"] if j["id"] in d["preview"]["items"]]',
         'selected=[j for j in d["judgments"] if j["id"]==d["preview"]["items"][0]]',
         'need(len(selected)==len(d["preview"]["items"])','need(True'),
        ("test_accepted_citation_order","scoped(True,refuted)]","scoped(True,lambda j:bool(later[targets[0]]))]",),
        ("test_rule_withdrawn",'rule_registered=p["rule_version"] in d["rules"]','rule_registered=True'),
        ("test_recover_simulation_valid",'decide(actor,"recover")=="ok" and checks','checks'),
        ("test_recover_researcher_withdrawn",'decide(actor,"recover")=="ok" and checks[d["points"].index("recover")]','decide(actor,"recover")=="ok"'),
        ("test_disabled_before_registration",'life=d["states"][d["checkpoints"][0]["states"]-1:s]','life=d["states"][:s]'),
    ],
    "panel":[
        ("test_unrun",'need(p["executed"] or p["value"] is None','need(True'),
        ("test_observer",'    people=d["invited"]','    d["people"]={k:"seat" if v=="observer" else v for k,v in d["people"].items()}\n    people=d["invited"]'),
        ("test_future_unrelated_sentence",'need(set(names)<=set(timeline[:cut])','need(True'),
        ("test_without",'return "contaminated"','return "independent"'),
        ("test_old_session","exposed=bool(","exposed=False and bool("),
        ("test_leaking_reason","leak_valid=not leak","leak_valid=True"),
        ("test_self_does_not_move_primary","if who!=author:","if who!=author or score==100:"),
        ("test_missing_rater","score = rows.get(who)","score = rows.setdefault(who,0)"),
        ("test_repeats_are_not_cases","cases=len(groups)","cases=len(left)+len(right)"),
        ("test_agreement_not_correct","agreement_count=len(agree)","agreement_count=len(agree),correct=len(agree)"),
        ("test_multi_factor","if len(factors)==1","if len(factors)>=1"),
        ("test_time_is_not_cause",'else "temporal",','else "stated",'),
        ("test_task",'if all(row[k]==v','if all(k=="task" or row[k]==v'),
        ("test_V127_04_panel_paused_paper",'and d["paper"]==d["schedule"]',''),
        ("test_V133_03_panel_track_back","track_back=trace","track_back=[['核查','欄義']][:memory['filtered']]"),
        ("test_NA_09_5_rounds_replay_once","replay_once=saved==encode(writes)","replay_once=True"),
        ("test_polluted_history",'and not earlier',''),
        ("test_active_per_unit","for key,arms in units.items()","for key,arms in list(units.items())[:1]"),
        ("test_prepared_tail",'s="0"*d["cap"]','s=(d["series"][0]*d["cap"])[:d["cap"]]'),
    ],
    "twin":[
        ("test_shared_reason_revealed",'if shared[i]!=shared[d["peek"]]','if i!=d["peek"]'),
        ("test_unsealed_reasons","r[0] if 0 in v else None","r[0]"),
        ("test_resumed_independence",'and not group["seen"].get(i)',''),
        ("test_V155_03_twin_retained_forecasts","retained_forecasts=retained",
         'retained_forecasts=[dict(period="研一",version=1,choice=0),dict(period="研二",version=1,choice=1),dict(period="研二",version=2,choice=0)]'),
        ("test_N0_14_1_cross_redesign","redesign=list(map(revised,range(3)))","redesign=[True]*3"),
        ("test_NA_15_2_cross_redesign","redesign=list(map(revised,range(3)))","redesign=[True]*3"),
        ("test_NA_14_6_action_priority","priority=preference","priority=['未預測']*4+['錯']*3+['未到期']*2+['對']"),
        ("test_reordered_experiences",'if row["start"] is None]',"][-1:]"),
        ("test_offline_restart",'updated if row["id"]==name else row','row'),
        ("test_leak_not_hit",'prior if d["today"] not in d["summary"] else None',"prior"),
        ("test_reconstruction","classify(utc(t)<utc(due),False)","classify(True,False)"),
        ("test_helper_only","progress=changes[0][-1]","progress=changes[1][-1]"),
        ("test_once",'len(set(ids))',"len(stages)"),
        ("test_restart",'right=stop is not None and stop<=limit','right=stop is not None and stop<=limit and not any(t>stop for t in times)'),
    ],
    "records":[
        ("test_public_events",'public=(["group_started"] if started else [])+["item_opened"]*len(opened)+','public=[] and'),
        ("test_dagger_wrong_error",'return "simulation_cannot_decide"','return "preview_requires_desktop"'),
    ]+[
        ("test_"+k+"_sealed",'if states[q]=="answered"', 'if states[q] in ("answered","'+k+'")')
        for k in ("postponed","skipped")
    ],
}
MUTATIONS["policy"] += [
    ("test_identity_"+via,'need(code=="simulation_cannot_decide"',f'need(via=="{via}" or code=="simulation_cannot_decide"')
    for via in ("http","cli","tool","recovery","export")]
MUTATIONS["panel"] += [
    ("test_closure_"+via,'        names=d["reads"][channel]',f'        if channel=="{via}":\n            continue\n        names=d["reads"][channel]')
    for via in ("copy","search","paragraph","summary")]


MUTATIONS["panel"] += [
    ("test_shared_"+source,'or set(d["shared"])-set(allowed)','')
    for source in ("self","other","outcome")]


MUTATIONS["replay"]=[
    ("test_old_model",'model=requirement["model"]','model=record["model"]',
     'need(model==d["models"][n//len(d["sources"])]','need(True'),
    ("test_answered_still_sealed","if answered and revealed:","if answered:"),
    ("test_V139_04_branches_edit_isolated",'            need(encode(want)==encode(after[i])','            need(path=="trace.after_edit" or encode(want)==encode(after[i])'),
    ("test_partial_decision",'if by_ref.get(k)=="include"]','if by_ref.get(k)=="include" and not pending]'),
    ("test_public_recovery",'        result=fold_questions(log,registry,questions,twins)\n    number=',
     '        result=dict(fold_questions(log,registry,questions,twins),public=result["public"])\n    number='),
    ("test_no_reference",'if status[q]=="valid":','if status[q]=="no_reference": col[q]=0\n            if status[q]=="valid":'),
    ("test_not_run_is_not_wrong",'status[q]=state','status[q]=state; col[q]=0'),
]
MUTATIONS["twin"] += [
    ("test_sealed_"+via, "need(via in channels and", f'need(via=="{via}" or via in channels and')
    for via in json.loads((ROOT/"twin.json").read_bytes())["projections"]+["branch","question","preview"]]
MUTATIONS["policy"] += [
    ("test_group_"+via,"need(via in d[\"views\"] and", f'need(via=="{via}" or via in d["views"] and')
    for via in json.loads((ROOT/"gate.json").read_bytes())["views"]]


if __name__=="__main__":
    if sys.argv[1:2]==["--positions"]:
        suite_positions()
    elif sys.argv[1:2]==["--suite"]:
        suite(sys.argv[2:])
    else:
        audit()
