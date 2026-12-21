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
                    MUTATIONS["replay"].append((test["name"],"    return 200 if digest(binding)",
                        f"    binding=dict(binding); new=dict(new)\n    binding.pop({field!r}); new.pop({field!r})\n    return 200 if digest(binding)"))
        for name,tests in MUTATIONS.items():
            for method,before,after in tests:
                source=ROOT/(name+".py")
                text=source.read_text()
                if text.count(before)!=1:
                    raise ValueError(method+" ambiguous mutation")
                target=path/source.name
                target.write_text(text.replace(before,after))
                failure=execute(path,method)
                if method not in failure["failures"] or failure["errors"]:
                    raise ValueError(method+" survived "+str(failure))
                print("FAULT",method,failure["failures"][method][:120],flush=True)
                shutil.copyfile(source,target)


MUTATIONS={
    "policy":[
        ("test_dagger_no_entry",'need(row["cli"]=="habit "+action','need(True'),
        ("test_system_origin",'not (origin=="researcher" and system)','True'),
        ("test_overview_items_seat",'need(all(type(item) is str','need(True or all(type(item) is str'),
        ("test_close_alone","single=int(","single=1+int("),
        ("test_close_order","single_down=preference","single_down=True or preference"),
        ("test_reason_before_adoption","no_reason=first","no_reason=not later[first] and first"),
        ("test_inference_as_quote","said=heard","said=heard+[helper['statement']]"),
        ("test_undecided_unchanged","states=states,","states=[states[0],states[1],[]],"),
        ("test_other_study_unchanged","states=states,","states=[states[0],[],states[2]],"),
        ("test_revoked_history","**versioned,undo","**dict(versioned,history=versioned['history'][1:]),undo"),
        ("test_both_jobs",'need(source=={k:v}', 'need(name=="jobs" or source=={k:v}'),
        ("test_both_budget",'need(source=={k:v}', 'need(name=="budget" or source=={k:v}'),
        ("test_both_events",'need(source=={k:v}', 'need(name=="events" or source=={k:v}'),
        ("test_both_seat",'need(set(source)=={"items"}','need(True'),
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
        ("test_V133_03_panel_track_back",'track_back=bool(memory["origins"])','track_back=True'),
    ],
    "twin":[
        ("test_leak_not_hit",'prior if d["today"] not in d["summary"] else None',"prior"),
        ("test_reconstruction","classify(utc(t)<utc(due),False)","classify(True,False)"),
        ("test_helper_only","progress=changes[0][-1]","progress=changes[1][-1]"),
        ("test_once",'len(set(ids))',"len(stages)"),
        ("test_restart",'right=stop is not None and stop<=limit','right=stop is not None and stop<=limit and not any(t>stop for t in times)'),
    ],
    "records":[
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
    ("test_old_model",'model=d["models"][n//len(d["sources"])]','model=record["model"]'),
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
    if sys.argv[1:2]==["--suite"]:
        suite(sys.argv[2:])
    else:
        audit()
