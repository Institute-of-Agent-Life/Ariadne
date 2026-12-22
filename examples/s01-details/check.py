"""Reconstruct synthetic S01 conclusions without importing generators or scripts."""
from functools import lru_cache
import json
import os
from pathlib import Path
import subprocess
import sys

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
from contracts import Invalid, csv_rows, digest, equal, parse, require
import inventory
import model_check
import premises
import scenarios


@lru_cache(maxsize=1)
def version():
    return subprocess.check_output(premises.PROBE,text=True).strip()


def documents(root):
    files,skipped = inventory.snapshot(root/"project")
    require(skipped==["outside","secrets"] and (root/"project/outside").is_symlink()
            and os.readlink(root/"project/outside")=="../story.json","project/outside","external link")
    data = {"project/"+k:(root/"project"/k).read_bytes() for k in files}
    require(inventory.snapshot(root/"project")== (files,skipped),"project","read-only scan")
    data["project/secrets/marker.txt"] = (root/"project/secrets/marker.txt").read_bytes()
    for k in ("operations.json","dispatch.json","story.json","tables.json","access.json","coverage.json","estimate.py"):
        data[k]=(root/k).read_bytes()
    for source in (root/"sources").iterdir():
        if not source.name.startswith("._"):
            data["sources/"+source.name] = source.read_bytes()
    for path in (root/"legacy").rglob("*"):
        if path.is_file() and not path.name.startswith("._"):
            data[str(path.relative_to(root))]=path.read_bytes()
    for folder in (root/"models").iterdir():
        if folder.name.startswith("._"):
            continue
        require(folder.is_dir() and folder.name in premises.CASES,str(folder),"case directory")
        for p in folder.iterdir():
            if not p.name.startswith("._"):
                data[str(p.relative_to(root))] = p.read_bytes()
    return data,skipped


def no_secrets(marker,outputs):
    require(marker and marker==b"SYNTHETIC-S01-PRIVATE-71F","project/secrets","synthetic marker")
    for path,raw in outputs.items():
        require(marker not in raw and digest(marker).encode() not in raw,path,"secrets content or digest")


@lru_cache(maxsize=256)
def decoded(name,body):
    return parse(body,name) if name.endswith(".json") else csv_rows(body,name)


@lru_cache(maxsize=32)
def validate_panel(case,items):
    premises.panel_rules(case,{name:decoded(name,body) for name,body in items})


@lru_cache(maxsize=32)
def case_result(case,items):
    raw = dict(items)
    prefix = "models/"+case+"/"
    require(raw.keys()==set(premises.INPUTS)|{"keys.csv","old.csv","manifest.json"},prefix,"source set")
    docs = {}
    for name,body in raw.items():
        if name.endswith(".json"):
            docs[name] = decoded(name,body)
            require(type(docs[name])==dict,prefix+name,"object")
        elif name.endswith(".csv"):
            docs[name] = decoded(name,body)
    premises.declarations(case,docs,raw,version())
    validate_panel('square' if case=='square' else 'panel',tuple((k,raw[k]) for k in ("records.csv","panel.csv","products.csv")))
    return docs


@lru_cache(maxsize=32)
def fit_result(case,items,op):
    docs = case_result(case,items)
    return model_check.derive(docs,dict(items),version(),parse(op,"operations.json"))


def compute(data,skipped):
    docs = {}
    for path in ("story.json","tables.json","access.json","coverage.json","operations.json","dispatch.json"):
        docs[path] = parse(data[path],path)
        require(type(docs[path])==dict,path,"object")
    story,access,coverage,tables = (docs[k+".json"] for k in ("story","access","coverage","tables"))
    dispatch = docs["dispatch.json"]
    premises.dispatch_rules(dispatch)
    premises.story_rules(story)
    premises.access_rules(access)
    premises.coverage_rules(coverage,data)
    raw = {k[8:]:v for k,v in data.items() if k.startswith("sources/")}
    events = premises.source_rules(raw,story,access)
    obligations = scenarios.source_items(raw)
    dispatch["pending"]=parse(raw["pending.json"],"sources/pending.json")
    access["usage"]=parse(raw[access["authorization"]["source"]],"sources/authorization-use.json")
    access["grant"]=parse(raw["authorization.json"],"sources/authorization.json")
    access["archives"]=parse(raw["archives.json"],"sources/archives.json")
    access["log"] = events
    operations = docs["operations.json"]
    equal(operations,{k:premises.intervention(k) for k in premises.CASES},"operations.json","isolated intervention")
    models = {}
    for case,op in operations.items():
        prefix = "models/"+case+"/"
        items = tuple(sorted((k[len(prefix):],v) for k,v in data.items() if k.startswith(prefix)))
        require(dict(items).get("estimate.py")==data["estimate.py"],prefix+"estimate.py","pipeline source")
        try:
            models[case],flow = fit_result(case,items,json.dumps(op,sort_keys=True))
        except Invalid as exc:
            raise Invalid(prefix+str(exc)) from exc
        if case=="base":
            base = case_result(case,items)
            main_flow = flow
    files = {k[8:]:v for k,v in data.items() if k.startswith("project/") and not k.startswith("project/secrets/")}
    require(set(files)=={"a/old.csv","b/old.csv","table.tex","scan.pbm","raw.dta","a/analyse.R","b/analyse.R","new.R"},
            "project","inventory files")
    marker = data["project/secrets/marker.txt"]
    no_secrets(marker,{k:v for k,v in data.items() if not k.endswith("marker.txt") and not k.endswith(".py")})
    original = data["models/base/old.csv"]
    require(files["a/old.csv"]==original,"project/a/old.csv","same file reference")
    require(files["b/old.csv"]==original.replace(b"N , 64",b"N , 65"),"project/b/old.csv","only N differs")
    require(files["a/analyse.R"]==b'read.csv("absent.csv")\nread.csv(variable)\n' and
            files["b/analyse.R"]==files["a/analyse.R"]+b"# revised\n" and files["new.R"]==files["a/analyse.R"],
            "project scripts","only revised or moved")
    require(files["raw.dta"]==b"synthetic opaque\n","project/raw.dta","opaque sentinel")
    _,cells,_ = model_check.parse_table(original,"models/base/old.csv")
    premises.tables_rules(tables,cells["A"],original,base["manifest.json"])
    legacy = {k[7:]:v for k,v in data.items() if k.startswith("legacy/")}
    inventory.verify_scripts(tables["scripts"],{k:v for k,v in legacy.items() if k.endswith(".R")})
    premises.history(legacy,base["manifest.json"])
    scan = inventory.inventory(files,skipped,tables)
    old = inventory.old_table(files,tables["columns"],base["manifest.json"],original,
                              dict(models["base"],n=len(base["keys.csv"])),base["audit.json"]["time"]["range"],tables["comparison"])
    result = dict(synthetic=True,models=models,flow=main_flow,tree=scenarios.tree(story,obligations,dispatch),
                  support={k:scenarios.distribution(group) for k,group in story["support"].items()},
                  coverage={k:scenarios.coverage(coverage,c) for k,c in coverage["cases"].items()},
                  access=scenarios.access(access),inventory=scan,old=old)
    return result


def check(root):
    data,skipped = documents(root)
    actual = compute(data,skipped)
    raw = (root/"expected.json").read_bytes()
    no_secrets(data["project/secrets/marker.txt"],{"expected.json":raw})
    equal(parse(raw,"expected.json"),actual,"expected.json")
    require(not actual["support"]["hole"]["common_support"] and not actual["support"]["near"]["common_support"]
            and actual["support"]["partial"]["common_support"],"support","common support design")
    require(actual["models"]["base"]["variation"]["w"]["within"]==0 and
            actual["models"]["base"]["variation"]["xw"]["remaining"]>0,"variation","interaction survives")
    require(actual["models"]["rank_drop"]["delete_a7"]["state"]=="not_estimable","rank_drop","loss of rank")
    require(actual["coverage"]["middle"]["worst_overall"]==-1 and
            actual["coverage"]["period"]["checked"]==3,"coverage","isolation")
    require(actual["access"]["rollback"] and not actual["access"]["june"],"access","expiry and capture")
    print("PASS synthetic S01",len(actual["models"]),"models, tree, inventory, old tables, flow, support, coverage, access")


if __name__=="__main__":
    try:
        check(ROOT)
    except (Invalid,OSError,ValueError,KeyError,TypeError,IndexError,AttributeError) as exc:
        sys.exit("FAIL S01 "+str(exc))
