"""Synthetic views over real P04 logs. P14 routing stays simulated."""
import json
from pathlib import Path
import subprocess
import tempfile

from check import canonical, digest, grants_for, need, read



def catalog_for(d,extra):
    catalog = dict(d["objects"])
    # Same case, same construct and same R1 in the unshared study. No access
    # table is copied. A search that forgets filtering changes count or content.
    catalog["甲K1"]=dict(study="甲",kind="construct",id="K",version=1,content=dict(construct="補救"))
    catalog["甲J1"]=dict(study="甲",kind="judgment_event",id="J",version=0,
                        content=dict(title="重試",fragment="必須重試"))
    if extra:
        for key in ("甲R1","甲A1","甲K1","甲J1"):
            catalog["丁"+key[1:]]=dict(catalog[key],study="丁")
    return catalog


def projections(d,extra,events=None,viewer="甲",catalog=None):
    if catalog is None:
        catalog = catalog_for(d,extra)
    def fields(key,use):
        if key not in catalog:
            return {}
        obj = catalog[key]
        ref = {k:v for k,v in obj.items() if k!="content"}
        ref["sha256"] = digest(obj["content"])
        def allowed(f):
            if obj["study"]==viewer:
                return True
            if use in ("search","similar") and f not in ("title","construct","conclusion_status","excerpt"):
                return False
            return bool(grants_for(d,viewer,ref,use,f))
        fs = {}
        for f,v in obj["content"].items():
            if not allowed(f):
                continue
            if f=="nested" and v["study"]!=viewer and not grants_for(d,viewer,v,use,"text"):
                continue
            fs[f]=v
        if not fs:
            return {}
        return dict(ref=ref,fields=fs)
    def detail(key):
        return fields(key,"see") or dict(status=404,headers={"Content-Type":"application/json"},error="not_found")
    def listing(use):
        return [v for v in (fields(k,use) for k in sorted(catalog)) if v]
    public = listing("search")
    owners = {e["task_id"]:e["data"]["study"] for e in events or [] if e["type"]=="task"}
    stream = []
    for e in events or []:
        if owners.get(e["task_id"])==viewer:
            stream.append(dict(id="1-"+str(len(stream)+1),at=d["at"],event=e["type"]))
    cut = dict(cut_id="cut-14",at=d["at"],view_cursor="1-"+str(len(stream)))
    return dict(direct=detail("丁R1"),missing=detail("absent"),detail=detail("乙B1" if viewer=="甲" else "甲A1"),
                list=dict(items=public),similar=listing("similar"),count=len(public),decision=cut,retro=dict(cut=cut),
                snapshot=dict(items=public,cut=cut),export=listing("export"),events=stream,
                comparison=listing("compare"),borrow=listing("borrow"),run=listing("run"))


def response(route,row,view,study):
    # Compare each synthetic transport representation including errors and headers.
    if row["view"]=="source" and study!="甲" or row["view"]=="target" and study in ("甲","丁"):
        body = view["missing"]
    elif row["use"]=="search":
        body = view["list"]
    elif row["use"]=="compare":
        body = view["comparison"]
    elif row["use"] in ("borrow","run"):
        body = view[row["use"]]
    elif row["shape"]=="replay":
        body = view["retro"]
    elif "snapshot" in route:
        body = view["snapshot"]
    else:
        body = view["detail"]
    error = isinstance(body,dict) and "error" in body
    if route.startswith("ariadne "):
        return dict(exit=2 if error else 0,stdout=None if error else body,stderr=body if error else "")
    return dict(status=404 if error else 200,headers={"Content-Type":"application/json"},json=body)


def verify(root):
    d = read(root/"share.json")
    with tempfile.TemporaryDirectory() as tmp:
        dirs = [Path(tmp)/name for name in ("absent","present")]
        for path in dirs:
            path.mkdir()
        subprocess.run(["go","run",root/"events.go",*dirs],check=True)
        contract = read(root/"contract.json")
        outputs = []
        for i,path in enumerate(dirs):
            events = [json.loads(row) for row in (path/"events.jsonl").read_bytes().splitlines()]
            need(sum(e["type"]=="task" for e in events)==2+i,"丁 extra event")
            need(sum(e["type"]=="abandoned" for e in events)==2,"void both jobs")
            (path/"objects.json").write_bytes(canonical(catalog_for(d,i)))
            catalog = read(path/"objects.json")
            need(("丁K1" in catalog)==bool(i),"丁 construct")
            out = path/"public"
            out.mkdir()
            for study in "甲乙丙戊己":
                view = projections(d,i,events,study,catalog)
                need(view["direct"]==view["missing"],"丁 not_found headers")
                for surface,value in view.items():
                    (out/(study+surface)).write_bytes(canonical(value))
                responses = {}
                for route,row in contract["operations"].items():
                    if row["view"]=="admin":
                        continue
                    responses[route]=response(route,row,view,study)
                (out/(study+"routes")).write_bytes(canonical(responses))
            outputs.append({p.name:p.read_bytes() for p in out.iterdir()})
        need(outputs[0] and outputs[0].keys()==outputs[1].keys(),"丁 non-admin inventory")
        for file,raw in outputs[0].items():
            need(raw==outputs[1][file],"丁 non-admin bytes "+file)
        print("PASS synthetic twins",len(responses)*5,"non-admin projections, P04 tasks 2/3, void/recover x2")
