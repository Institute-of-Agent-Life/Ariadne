"""Per-use synthetic views over independent P04 workspaces."""
import json
from pathlib import Path
import subprocess
import tempfile

from check import canonical, digest, need, read
from records import reference, resolve
from sharing import decide, SUMMARY


def catalog_for(d,extra,routes=True):
    catalog = dict(d["objects"])
    catalog["甲K1"]=dict(study="甲",kind="construct",id="K",version=1,content=dict(construct="補救"))
    catalog["甲J1"]=dict(study="甲",kind="judgment_event",id="J",version=0,
                        content=dict(title="重試",fragment="必須重試"))
    if extra:
        for key in ("甲R1","甲A1","甲K1","甲J1"):
            catalog["丁"+key[1:]]=dict(catalog[key],study="丁")
    if routes:
        from contract import RULES
        for study in "甲乙丙戊己":
            for route,row in RULES["operations"].items():
                if "operation" in row:
                    continue
                path,kind=resource(route,row)
                identifier=subject_id(route,kind)
                body={"title":kind,"state":"active"}
                if path=="share/grants":
                    body.update({"from":"甲","to":"乙"})
                if path=="share/links":
                    body.update(a=reference(catalog["甲A1"]),b=reference(catalog["乙B1"]))
                if path=="share/incoming":
                    body["target_id"]=digest([study,identifier])[:40]
                if path.endswith("/changes"):
                    body=dict(at=d["at"],seq=1,cell="near",**{"from":"untried","to":"running"})
                if path.endswith("/cells"):
                    body=dict(state="untried",combinations=["near"])
                if path.endswith("/needs"):
                    body=dict(arm="natural",need="comment",source="raw",date="2026-01-02",
                              kind="collection",state="raised")
                body["operation"]=route
                catalog[study+identifier+"1"]=dict(study=study,kind=kind,id=identifier,version=1,content=body)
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
            return digest(node) not in stack and permitted(node,"text") and authorized(
                content,stack+[digest(node)])
        if "ref" in node and "fields" in node:
            body = resolve(d,node["ref"],"sources")
            link=digest(node["ref"])
            return (link not in stack and node["fields"] and all(f in body and permitted(node["ref"],f)
                    and authorized(body[f],stack+[link]) for f in node["fields"])
                    and authorized(body.get("sources",[]),stack+[link])
                    and all(authorized(v,stack) for k,v in node.items() if k not in ("fields","ref")))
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


class View(dict):
    """Only the public mapping is serialized. The request index remains private."""
    def __init__(self,doc,catalog,viewer,**body):
        super().__init__(body)
        self.doc=dict(doc,objects=catalog)
        self.subjects={o["content"].get("operation"):reference(o) for o in catalog.values()
                       if o["study"]==viewer and isinstance(o["content"],dict) and "operation" in o["content"]}


def projections(d,extra,events=None,viewer="甲",catalog=None):
    if catalog is None:
        catalog = catalog_for(d,extra)
    error = dict(status=404,headers={"Content-Type":"application/json"},error="not_found")
    def detail(key):
        return project(d,viewer,catalog[key],"see") or error if key in catalog else error
    def listing(use):
        studies={g["from"] for g in d["grants"] if g["to"]==viewer
                 and any(use in it["uses"] for it in g["items"])}
        return [result for key in sorted(catalog) if key in d["objects"] and catalog[key]["study"] in studies-{viewer}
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
    return View(d,catalog,viewer,runnable=runnable,direct=detail("丁R1"),missing=detail("absent"),detail=detail("乙B1" if viewer=="甲" else "甲A1"),
                outbound=project(d,"乙",catalog["甲A1"],"see") or {"fields":{}},
                list=dict(items=public),similar=listing("similar"),count=len(public),decision=cut,retro=dict(cut=cut),
                snapshot=dict(items=public,cut=cut),export=listing("export"),events=stream,
                citations=listing("cite"),comparison=listing("compare"),borrow=listing("borrow"),run=listing("run"))


def resource(route,row):
    path = row.get("operation",route).split("/v1/")[1]
    root = path.split("/")[0]
    name = path.split("/")[1] if root=="share" else root
    kind = dict(maps="map",papers="paper_structure",retro="retro",explorations="exploration",
                links="link",borrows="borrow",incoming="target",propagations="propagation").get(name,name)
    for part,specific in (("mechanisms","mechanism_option"),("needs","need"),("suggestions","explore_suggestion"),
                          ("snapshots","map_snapshot"),("universes","universe"),("arms/","retro_arm")):
        if part in path:
            kind=specific
    return path,kind


def subject_id(operation,kind):
    return kind+"-"+digest(operation)[:16]


def dependency(path,study,use):
    if path.startswith("share/incoming/") and use in ("borrow","run"):
        return "甲R2",use
    if path.startswith("share/propagations") and use=="compare":
        return "乙B1",use
    if path.startswith(("share/links","share/borrows")):
        return ("乙B1" if study=="甲" else "甲A1"),use
    return None


def payload(route,row,v,study):
    path,kind = resource(route,row)
    operation=row.get("operation",route)
    ref=v.subjects.get(operation)
    body=resolve(v.doc,ref,route,kind)
    need(ref["study"]==study and ref["id"]==subject_id(operation,kind)
         and body.get("operation")==operation,route+" request object")
    if row["view"]=="source" and study!="甲" or row["view"]=="target" and study not in v.doc["adoptions"]:
        return v["missing"]
    dep=dependency(path,study,row["use"])
    if dep:
        key,use=dep
        other=reference(v.doc["objects"][key])
        if not decide(v.doc,study,other,use,"title"):
            return {"items":[]} if row["shape"]=="list" else v["missing"]
    shape=row["shape"]
    if row["use"]=="run":
        return dict(run=ref["id"]) if "incoming" not in path or v["runnable"] else v["missing"]
    if shape=="detail":
        return dict(ref=ref,version=ref["version"],latest=ref["version"],body=body,state=body["state"],basis=[])
    if shape=="list":
        fields=row["responses"]["admin" if row["view"]=="admin" else "study"]
        values=dict(body,ref=ref,version=ref["version"],cause=ref,basis=[ref])
        item={k[8:]:values[k[8:]] for k in fields if k.startswith("items/*/")}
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
    schema=row["responses"]["admin" if row["view"]=="admin" else "study"]
    def typed(value,t):
        if t.endswith("?") and value is None:
            return True
        if t=="Ref":
            return (isinstance(value,dict) and set(value)=={"study","id","kind","version","sha256"}
                    and all(type(value[k]) is str and value[k] for k in ("study","id","kind","sha256")) and type(value["version"]) is int and len(value["sha256"])==64)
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
            try:
                return bool(utc(value))
            except ValueError:
                return False
        return type(value) is str and bool(value)
    need(type(body) is dict,route+" response object")
    if row["shape"]=="list":
        need(type(body.get("items")) is list,route+" items array")
        local={k[8:]:t for k,t in schema.items() if k.startswith("items/*/")}
        for item in body["items"]:
            need(type(item) is dict and item,route+" list object")
            ref=item.get("ref")
            cross=(row["view"]!="admin" and isinstance(ref,dict) and ref.get("study")!=study)
            if cross:
                allowed=dict(row["responses"]["cross"],ref="Ref")
                need(set(item)<=set(allowed),route+" cross list fields")
                fields={k:allowed[k] for k in item}
            else:
                fields=local
                need(set(item)==set(fields),route+" list fields "+str(set(fields)^set(item)))
            for k,t in fields.items():
                need(typed(item[k],t),route+" items/*/"+k+" "+t)
    if schema:
        if "next" in body and "next" in schema:
            need(typed(body["next"],schema["next"]),route+" next")
        need((set(body)-({"next"} if "next" in schema else set()))=={k for k in schema if "/" not in k and k!="next"},route+" response shape")
        for key,t in schema.items():
            if key=="next":
                continue
            if not key.startswith("items/*/"):
                need(typed(body[key],t),route+" "+key+" "+t)


def response(route,row,view,study):
    from copy import deepcopy
    body=deepcopy(payload(route,row,view,study))
    error=body==view["missing"]
    if route.startswith("ariadne "):
        return dict(exit=2 if error else 0,stdout=None if error else body,stderr=body if error else "")
    return dict(status=404 if error else 200,headers={"Content-Type":"application/json"},json=body)


def validate(route,row,view,study,actual):
    operation=row.get("operation",route)
    path=operation.split("/v1/")[1]
    _,kind=resource(route,row)
    doc=view.doc
    obj=doc["objects"][study+subject_id(operation,kind)+"1"]
    ref=reference(obj)
    need(ref==view.subjects.get(operation) and obj["content"]["operation"]==operation,
         route+" request object")
    local=obj["content"]
    denied=(row["view"]=="source" and study!="甲" or
            row["view"]=="target" and study not in doc["adoptions"])
    subject=None
    if path.startswith(("share/borrows","share/links")):
        subject="甲A1" if study!="甲" else "乙B1"
    elif path.endswith("/compare") and path.startswith("share/"):
        subject="乙B1"
    elif path.startswith("share/incoming/") and path.endswith(("/preview","/accept","/rerun")):
        subject="甲R2"
    filtered=False
    if subject:
        other=reference(doc["objects"][subject])
        use=row["use"]
        if not decide(doc,study,other,use,"title"):
            if row["shape"]=="list":
                filtered=True
            else:
                denied=True
        if path.endswith("/rerun") and not doc["adoptions"].get(study,{}).get("authorized"):
            denied=True
    if route.startswith("ariadne "):
        need(set(actual)=={"exit","stdout","stderr"} and actual["exit"]==(2 if denied else 0) and
             actual["stderr"]==(view["missing"] if denied else ""),route+" CLI response")
        body=actual["stdout"]
        if denied:
            need(body is None,route+" CLI error")
            return
    else:
        need(set(actual)=={"status","headers","json"} and actual["headers"]=={"Content-Type":"application/json"}
             and actual["status"]==(404 if denied else 200),route+" headers/status")
        body=actual["json"]
        if denied:
            need(body==view["missing"],route+" not_found")
            return
    validate_fields(route,row,body,study)
    def inspect(node):
        if isinstance(node,list):
            for item in node:
                inspect(item)
        elif isinstance(node,dict):
            if "sha256" in node:
                resolve(doc,node,route)
                need(decide(doc,study,node,row["use"],"title"),route+" unauthorized Ref")
            else:
                for v in node.values():
                    inspect(v)
    inspect(body)
    shape=row["shape"]
    if row["use"]=="run":
        need(body=={"run":ref["id"]},route+" run")
    elif shape=="list":
        need("next" not in body and len(body["items"])==int(not filtered),route+" list count")
        for item in body["items"]:
            for f,value in item.items():
                if f in ("ref","cause"):
                    need(value==ref,route+" "+f)
                elif f=="basis":
                    need(value==[ref],route+" basis")
                elif f=="version":
                    need(value==ref["version"],route+" version")
                else:
                    need(local.get(f)==value,route+" list "+f)
    elif shape=="detail":
        need(body["ref"]==ref and body["version"]==body["latest"]==ref["version"] and
             body["state"]==local["state"] and body["body"]==local and not body["basis"],route+" detail")
    elif shape=="replay":
        need(body==view["decision"],route+" cursor")
    elif shape=="comparison":
        if path.startswith("share/"):
            need(all(v==ref for v in body.values()),route+" comparison Ref")
        else:
            need(body["first_divergence"]==body["first_choice_divergence"]=="sample" and
                 body["category"]=="choice" and body["human_change"]=="change:14" and
                 body["first_data_divergence"] is body["first_result_divergence"] is None,route+" divergence")
    elif shape=="report":
        need(body["basis"]==[ref] and body["untested"]==["near"] and not body["excluded"] and
             body["reopen_when"]=="new batch",route+" report")
    elif shape=="reopen":
        need(body["decision"]==ref and body["reason"]=="missing" and not body["data"]
             and not body["needs_review"],route+" reopen")
    elif shape=="preview":
        need(body["preview_sha256"]==digest(ref),route+" preview")
    else:
        need(body==dict(ref=ref),route+" request object")


def readable(d,study,use,value,visited=()):
    """Independent closure audit over the returned fields, including sibling sources."""
    if isinstance(value,list):
        return all(readable(d,study,use,x,visited) for x in value)
    if not isinstance(value,dict):
        return True
    if "sha256" in value:
        r=value
        selected=None
    elif "ref" in value and "fields" in value:
        r=value["ref"]
        selected=value["fields"]
        if not selected or not all(readable(d,study,use,x,visited)
                                   for k,x in value.items() if k not in ("ref","fields")):
            return False
    else:
        return all(readable(d,study,use,x,visited) for x in value.values())
    if r in visited:
        return False
    obj=resolve(d,r,use)
    if selected is None:
        return bool(decide(d,study,r,use,"text")) and readable(d,study,use,obj,visited+(r,))
    return all(k in obj and decide(d,study,r,use,k) and readable(d,study,use,obj[k],visited+(r,))
               for k in selected) and readable(d,study,use,obj.get("sources"),visited+(r,))


def check_projection(d,study,use,items,objects):
    index={}
    for obj in objects:
        ref=reference(obj)
        valid=set()
        body=obj["content"]
        if use=="run" or not readable(d,study,use,body.get("sources")):
            continue
        for field,value in body.items():
            if field in ("confirmed","sources") or not decide(d,study,ref,use,field):
                continue
            if field=="excerpt" and body.get("confirmed") is not True:
                continue
            allowed={"compare":{"estimates","definitions"},"similar":SUMMARY|{"excerpt"},
                     "search":SUMMARY,"cite":{"location","conclusion_status"}}
            if field in allowed.get(use,body) and readable(d,study,use,value):
                valid.add(field)
        if valid:
            index[digest(ref)]=valid
    for result in items:
        need(isinstance(result,dict) and set(result)=={"ref","fields"},use+" cross fields")
        key=digest(result["ref"])
        original=resolve(d,result["ref"],use)
        need(index.pop(key,None)==set(result["fields"]),use+" projection fields excerpt or sources")
        for f,v in result["fields"].items():
            need(v==original[f] and readable(d,study,use,v),use+" unauthorized "+f)
    need(not index,use+" projection missing excerpt or object")


def validate_view(d,study,view,catalog):
    need(view["direct"]==view["missing"] and view["missing"]["error"]=="not_found","direct not_found")
    need(set(view["list"])=={"items"} and view["count"]==len(view["list"]["items"]),"list count")
    d=dict(d,objects=catalog)
    objects=[o for o in catalog.values() if o["study"]!=study and "operation" not in o["content"]]
    for key,use in (("list","search"),("similar","similar"),("comparison","compare"),("borrow","borrow"),
                    ("run","run"),("export","export"),("citations","cite")):
        check_projection(d,study,use,view["list"]["items"] if key=="list" else view[key],objects)
    detail=view["detail"]
    check_projection(d,study,"see",[] if detail==view["missing"] else [detail],
                     [catalog["乙B1" if study=="甲" else "甲A1"]])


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
