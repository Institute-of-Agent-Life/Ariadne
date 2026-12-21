"""Per-use synthetic views over independent P04 workspaces."""
import json
from pathlib import Path
import subprocess
import tempfile

from check import canonical, digest, need, read
from records import reference, resolve
from sharing import decide, SUMMARY


def catalog_for(d,extra):
    catalog = dict(d["objects"])
    catalog["甲K1"]=dict(study="甲",kind="construct",id="K",version=1,content=dict(construct="補救"))
    catalog["甲J1"]=dict(study="甲",kind="judgment_event",id="J",version=0,
                        content=dict(title="重試",fragment="必須重試"))
    if extra:
        for key in ("甲R1","甲A1","甲K1","甲J1"):
            catalog["丁"+key[1:]]=dict(catalog[key],study="丁")
    return catalog


def project(d,viewer,obj,use):
    ref = reference(obj)
    def permitted(r,field):
        return decide(d,viewer,r,use,field)

    def authorized(node,stack):
        if isinstance(node,list):
            return all(authorized(x,stack) for x in node)
        if not isinstance(node,dict):
            return True
        if "sha256" in node:
            content = resolve(d,node,"sources")
            return node["sha256"] not in stack and permitted(node,"text") and authorized(
                content,stack+[node["sha256"]])
        if "ref" in node and "fields" in node:
            body = resolve(d,node["ref"],"sources")
            return node["fields"] and all(f in body and permitted(node["ref"],f)
                                           and authorized(body[f],stack) for f in node["fields"])
        return all(authorized(value,stack) for value in node.values())

    if use=="run":
        return {}
    fields = {}
    body = obj["content"]
    for name,value in body.items():
        if name in ("confirmed","sources") or not permitted(ref,name):
            continue
        if use in ("search","similar") and name not in SUMMARY:
            if use!="similar" or name!="excerpt" or body.get("confirmed") is not True:
                continue
        if name=="excerpt" and not body.get("confirmed"):
            continue
        if use=="compare" and name not in ("estimates","definitions"):
            continue
        if use=="cite" and name not in ("location","conclusion_status"):
            continue
        if body.get("sources") and not authorized(body["sources"],[]):
            continue
        if authorized(value,[]):
            fields[name]=value
    return dict(ref=ref,fields=fields) if fields else {}


def projections(d,extra,events=None,viewer="甲",catalog=None):
    if catalog is None:
        catalog = catalog_for(d,extra)
    error = dict(status=404,headers={"Content-Type":"application/json"},error="not_found")
    def detail(key):
        return project(d,viewer,catalog[key],"see") or error if key in catalog else error
    def listing(use):
        studies={g["from"] for g in d["grants"] if g["to"]==viewer
                 and any(use in it["uses"] for it in g["items"])}
        return [result for key in sorted(catalog) if catalog[key]["study"] in studies-{viewer}
                for result in [project(d,viewer,catalog[key],use)] if result]
    public = listing("search")
    owners = {e["task_id"]:e["data"]["study"] for e in events or [] if e["type"]=="task"}
    stream = []
    for e in events or []:
        if owners.get(e["task_id"])==viewer:
            stream.append(dict(id="1-"+str(len(stream)+1),at=d["at"],event=e["type"]))
    cut = dict(cut_id="cut-14",at=d["at"],view_cursor="1-"+str(len(stream)))
    authorized = d["adoptions"].get(viewer,{}).get("authorized")
    runnable=bool(authorized and decide(d,viewer,reference(catalog["甲R2"]),"run","text"))
    return dict(runnable=runnable,direct=detail("丁R1"),missing=detail("absent"),detail=detail("乙B1" if viewer=="甲" else "甲A1"),
                outbound=project(d,"乙",catalog["甲A1"],"see") or {"fields":{}},
                list=dict(items=public),similar=listing("similar"),count=len(public),decision=cut,retro=dict(cut=cut),
                snapshot=dict(items=public,cut=cut),export=listing("export"),events=stream,
                comparison=listing("compare"),borrow=listing("borrow"),run=listing("run"))


def resource(route,row,study):
    path = row.get("operation",route).split("/v1/")[1]
    root = path.split("/")[0]
    name = path.split("/")[1] if root=="share" else root
    kind = dict(maps="map",papers="paper_structure",retro="retro",explorations="exploration",
                links="link",borrows="borrow",incoming="target",propagations="propagation").get(name,name)
    for part,specific in (("mechanisms","mechanism_option"),("needs","need"),("suggestions","explore_suggestion"),
                          ("snapshots","map_snapshot"),("universes","universe"),("arms/","retro_arm")):
        if part in path:
            kind=specific
    # Deterministic ids model a local request against a specific subject.
    subject = path.replace("{id}",kind+"-1").replace("{arm}","then").replace("{target_id}","target-1")
    return path,dict(study=study,kind=kind,id=subject,version=1,content={"title":kind})


def payload(route,row,v,study):
    path,obj = resource(route,row,study)
    ref=reference(obj)
    if row["view"]=="source" and study!="甲" or row["view"]=="target" and study not in "乙丙戊己":
        return v["missing"]
    shape=row["shape"]
    if row["use"]=="run":
        return dict(run=ref["id"]) if "incoming" not in path or v["runnable"] else v["missing"]
    if shape=="detail":
        return dict(ref=ref,version=1,latest=1,body=obj["content"],state="active",basis=[])
    if shape=="list":
        item = obj["content"]
        if path.endswith("/changes"):
            item = dict(at=v["decision"]["at"],seq=1,cell="near",cause=ref,**{"from":"untried","to":"running"})
        elif path.endswith("/cells"):
            item = dict(state="untried",combinations=["near"])
        elif path.endswith("/needs"):
            item = dict(arm="natural",need="comment",basis=[ref],source="raw",date="2026-01-02",
                        kind="collection",state="raised")
        return dict(items=[item])
    if shape=="replay":
        return v["decision"]
    if shape=="comparison":
        if path.startswith("share"):
            return {key:ref for key in row["response"]}
        return dict(human_change="change:14",first_data_divergence=None,first_choice_divergence="sample",
                    first_result_divergence=None,first_divergence="sample",category="choice")
    if shape=="report":
        return dict(excluded=[],basis=[ref],untested=["near"],reopen_when="new batch")
    if shape=="reopen":
        return dict(reason="missing",decision=ref,data=[],needs_review=[])
    if shape=="preview":
        return dict(preview_sha256=digest(ref))
    return dict(ref=ref)


def validate_fields(route,row,body,study):
    schema=row["responses"]["study"]
    def typed(value,t):
        if t.endswith("?") and value is None:
            return True
        if t=="Ref":
            return (isinstance(value,dict) and set(value)=={"study","id","kind","version","sha256"}
                    and value["study"]==study and type(value["version"]) is int and len(value["sha256"])==64)
        if t=="Ref[]":
            return isinstance(value,list) and all(typed(v,"Ref") for v in value)
        if t=="int":
            return type(value) is int
        if t=="array":
            return type(value) is list
        if t=="object":
            return type(value) is dict
        if "|" in t:
            return value in t.split("|") or value is None and "null" in t
        if t=="utc":
            from check import utc
            return bool(utc(value))
        return type(value) is str and bool(value)
    if schema:
        need(set(body)=={k for k in schema if "/" not in k and k!="next"},route+" response shape")
        for key,t in schema.items():
            if key=="next":
                continue
            if key.startswith("items/*/"):
                for item in body["items"]:
                    need(typed(item.get(key[8:]),t),route+" "+key+" "+t)
            else:
                need(typed(body[key],t),route+" "+key+" "+t)


def response(route,row,view,study):
    from copy import deepcopy
    body=deepcopy(payload(route,row,view,study))
    error=body==view["missing"]
    if route.startswith("ariadne "):
        return dict(exit=2 if error else 0,stdout=None if error else body,stderr=body if error else "")
    return dict(status=404 if error else 200,headers={"Content-Type":"application/json"},json=body)


def validate(route,row,view,study,actual):
    expected = payload(route,row,view,study)
    error = expected==view["missing"]
    if route.startswith("ariadne "):
        need(actual==dict(exit=2 if error else 0,stdout=None if error else expected,
                          stderr=expected if error else ""),route+" CLI response")
    else:
        need(actual==dict(status=404 if error else 200,headers={"Content-Type":"application/json"},
                          json=expected),route+" headers/status/body")
    if error:
        return
    validate_fields(route,row,expected,study)
    schema = row["responses"]["study"]
    if schema:
        need(set(expected)=={k for k in schema if "/" not in k and k!="next"},route+" response shape")
        for item in expected.get("items",[]):
            keys = {k.split("/")[-1] for k in schema if "/" in k}
            need(not keys or set(item)==keys,route+" list fields")
    if row["use"]=="run":
        need(set(expected)=={"run"},route+" run")
    if "ref" in expected:
        _,obj=resource(route,row,study)
        need(expected["ref"]==reference(obj),route+" request object")


def validate_view(d,study,view,catalog):
    need(view["direct"]==view["missing"] and view["missing"]["error"]=="not_found","direct not_found")
    for key,use in (("list","search"),("similar","similar"),("comparison","compare"),("borrow","borrow"),
                    ("run","run"),("export","export")):
        items = view["list"]["items"] if key=="list" else view[key]
        if key=="list":
            need(set(view["list"])=={"items"} and view["count"]==len(items),"list count")
        for result in items:
            need(set(result)=={"ref","fields"},key+" fields")
            body=resolve(d,result["ref"],key)
            for f,value in result["fields"].items():
                need(body.get(f)==value and decide(d,study,result["ref"],use,f),key+" unauthorized "+f)
                if use in ("search","similar"):
                    need(f in SUMMARY or use=="similar" and f=="excerpt" and body.get("confirmed"),
                         key+" excerpt")
        if use=="similar":
            for obj in catalog.values():
                if obj["study"]==study or "excerpt" not in obj["content"]:
                    continue
                r=reference(obj)
                expected=bool(obj["content"].get("confirmed") and decide(d,study,r,use,"excerpt"))
                need(any(v["ref"]==r and "excerpt" in v["fields"] for v in items)==expected,"similar excerpt")
        need(items==[p for k in sorted(catalog) if catalog[k]["study"]!=study
                     for p in [project(d,study,catalog[k],use)] if p],key+" projection")
    if "fields" in view["detail"]:
        obj=view["detail"]
        content=resolve(d,obj["ref"],"detail")
        for field,value in obj["fields"].items():
            need(decide(d,study,obj["ref"],"see",field) and value==content[field],"detail fields "+field)
        need(set(view["detail"])=={"ref","fields"},"detail cross fields")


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
                validate_view(d,study,view,catalog)
                need(view["direct"]==view["missing"],"丁 not_found headers")
                for surface,value in view.items():
                    (out/(study+surface)).write_bytes(canonical(value))
                responses = {}
                for route,row in contract["operations"].items():
                    if row["view"]=="admin":
                        continue
                    responses[route]=response(route,row,view,study)
                    validate(route,row,view,study,responses[route])
                (out/(study+"routes")).write_bytes(canonical(responses))
            outputs.append({p.name:p.read_bytes() for p in out.iterdir()})
        need(outputs[0] and outputs[0].keys()==outputs[1].keys(),"丁 non-admin inventory")
        for file,raw in outputs[0].items():
            if file.endswith("routes"):
                left,right=map(json.loads,(raw,outputs[1][file]))
                for route,entry in left.items():
                    need(canonical(entry)==canonical(right.get(route)),route+" 丁 bytes "+file)
            need(raw==outputs[1][file],"丁 non-admin bytes "+file)
        print("PASS synthetic twins",len(responses)*5,"non-admin projections, P04 tasks 2/3, void/recover x2")
