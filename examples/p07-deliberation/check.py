"""Offline oracle for synthetic collaborations. No adapter or model code is loaded."""
import csv
from datetime import datetime, timedelta
from hashlib import sha256
from itertools import combinations
import json
import math
import runpy
from pathlib import Path
import re
import sys
import unicodedata

ROOT = Path(__file__).resolve().parent
# Share only the independent App oracle, without reading its expected results.
APP = ROOT.parent/"p07-app"
sys.dont_write_bytecode = True
app = runpy.run_path(str(APP/"check.py"))
PREMISES = runpy.run_path(str(ROOT/"premises.py"))
PEOPLE = ("me","a","b","c")
LAYERS = ("fact","definition","identification","value")


def need(ok, reason):
    if not ok:
        raise ValueError(reason)


def unique(pairs):
    need(len(dict(pairs))==len(pairs),"duplicate JSON key")
    return dict(pairs)


def read(file):
    return json.loads((ROOT/file).read_bytes(),object_pairs_hook=unique)


def digest(path):
    return sha256((ROOT/path).read_bytes()).hexdigest()


def canonical(x):
    return json.dumps(x,sort_keys=True,ensure_ascii=False,separators=(",",":"),allow_nan=False)


def checksum(x):
    return sha256(canonical(x).encode()).hexdigest()


def stamp(value):
    try:
        t = datetime.strptime(value,"%Y-%m-%dT%H:%M:%SZ")
        need(t.strftime("%Y-%m-%dT%H:%M:%SZ")==value,"UTC")
        return t
    except (TypeError,ValueError):
        raise ValueError("UTC "+str(value))


def table(file):
    with (ROOT/file).open(encoding="utf8") as f:
        rows = list(csv.DictReader(f))
    result = {row["unit"]:row for row in rows}
    need(len(result)==len(rows),"duplicate unit")
    return result


def compare_material(actual,expected,path):
    if type(expected) is float:
        need(type(actual) in (float,int) and math.isfinite(actual) and
             math.isclose(actual,expected,rel_tol=1e-9,abs_tol=1e-9),path)
    elif type(expected) is dict:
        need(type(actual) is dict and actual.keys()==expected.keys(),path+" fields")
        for k,v in expected.items():
            compare_material(actual[k],v,path+"."+k)
    elif type(expected) is list:
        need(type(actual) is list and len(actual)==len(expected),path+" length")
        for i,v in enumerate(expected):
            compare_material(actual[i],v,f"{path}[{i}]")
    else:
        need(type(actual) is type(expected) and actual==expected,path)


def sample_table(path):
    data = table(path)
    for key,row in data.items():
        need(row["dev3"] in ("0","1"),f"{path} dev3 {key}")
        row["dev3"] = int(row["dev3"])
        for field in ("y","x","x_dev3"):
            row[field] = float(row[field])
    return data


def materials(frame):
    data = app["Data"](APP)
    biased,excluded = app["biased_sample"](data)
    for job in ("s001","s054"):
        app["bindings"](APP,job+".manifest.json",("model.json","audit.json"))
    need({u:r["developer"] for u,r in frame.items()}==data.target,"target frame")
    visible = sample_table("support/biased.csv")
    compare_material(visible,biased,"support/biased.csv dev2 sample")

    source = read(APP/"s001.manifest.json")
    flags = app["flags_of"](source)
    spec = app["settings"](data.model,flags)
    baseline = data.frame(flags)
    term = source["target"]["term"]
    result = app["fit"](baseline,spec["terms"],term,flags["vcov"])[0]
    report = read("support/report.json")
    need(report.get("schema")=="ariadne.model-report/v1","support/report.json schema")
    need(report["term"]==term and report["formula"]["terms"]==spec["terms"],"support/report.json term")
    compare_material(report["n"],result["n"],"support/report.json n")
    for field in ("estimate","se","ci"):
        compare_material(report["inference"][field],result[field],"support/report.json inference."+field)
    engine = data.model["engines"][flags["engine"]]
    version = re.fullmatch(engine["version"],source["reference"]["env"][engine["probe"]])[1]
    model = dict(schema="ariadne.model-report/v1",term=term,n=len(baseline),
                 formula={k:spec[k] for k in ("outcome","terms","fixed_effects")},
                 engine=dict(name=spec["engine"],algorithm="qr",defaults={"interval":"normal"},
                             version=version,precision="double",missing="listwise"),
                 weights=spec["weights"],products=spec["products"],sample=spec["sample"],
                 inference=dict(spec["inference"],df=len(baseline)-len(data.products)-len(data.months)+1-len(spec["terms"]),
                                groups=None,level=.95,conditions=["合成常態近似 "+flags["vcov"]],
                                **{k:result[k] for k in ("estimate","ci","se")}))
    compare_material(report,model,"support/report.json")
    return set(visible),excluded


def question(q):
    need(q["schema"]=="ariadne.question/v1" and q["study"]==dict(id="p07-app",synthetic=True)
         and q["study"]["synthetic"] is True and q["protected"] is True and q["hide_researcher_history"] is True,"protected study")
    need(q["direction_terms"]==["變號成立","變號不成立"] and
         all(text and all(word not in text for word in q["direction_terms"])
             for text in [q["goal"],*q["stop"],*(c["prompt"] for c in q["checks"])]),"neutral question")
    need([c["layer"] for c in q["checks"]]==list(LAYERS) and
         [c["id"] for c in q["checks"]]==["c1","c2","c3","c4"] and q["checks"][1]["answer"]["type"]=="text","layers")
    for rule,values in zip(q["checks"],(["yes","no"],None,["sample","spec","both"],["yes","no"])):
        expected = dict(type="enum",values=values) if values else dict(type="text")
        need(rule["answer"]==expected,"question.json "+rule["id"]+" answer.type/values")
    need(all(isinstance(c["label"],str) and c["label"].strip() for c in q["conclusions"]),"conclusions label")
    need([c["code"] for c in q["conclusions"]]==["credible","not_credible","undetermined"],"conclusions")
    need(q["seats"]==[dict(seat="s"+str(i),channel="fake-"+k) for i,k in enumerate("abc",1)],"seats")
    need(q["prohibited"] and q["stop"] and q["delivery"]=="file" and
         set(q["requires"])=={"read_files","explain","write_file","verifiable"} and
         canonical(q["budget"])==canonical(dict(max_cost=0,max_minutes=20)),"requirements budget")
    need(len(q["evidence"])==3,"question.json evidence count")
    need(len(q["prohibited"])==2 and all(v.strip() for v in q["prohibited"]),"question.json prohibited")
    base,sample,target = q["evidence"]
    need(target["path"]=="support/frame.csv","question.json evidence frame path")
    need(base["kind"]=="run_output" and base["path"]=="outputs/out/model.json" and
         q["object"]==dict(branch="base",run=base["run"],run_sha256=base["run_sha256"],selection=None)
         and sample["kind"]=="record_set" and sample["path"]=="outputs/out/frame.csv" and sample["key"]=="unit"
         and sample["run"]!=base["run"] and target["kind"]=="frame" and target["id"]==q["coverage"]["frame"]
         and target["key"]=="unit" and target["group"]=="developer" and digest(target["path"])==target["sha256"],"evidence")
    need([m["id"] for m in q["evidence"]]==["m1","m2","m3"] and
         [base["run"],base["run_sha256"],base["sha256"],sample["run"],sample["run_sha256"],sample["sha256"]]
         ==["$base","$base_sha","$report_sha","$biased","$biased_sha","$sample_sha"],"binding")
    frame = table(target["path"])
    visible,excluded = materials(frame)
    return frame,visible,excluded


def validate(q,who,answer,visible):
    need(answer["schema"]=="ariadne.judgment/v1" and answer["question_sha256"]=="$question_sha","question binding")
    need(answer["reasons"] and answer["title"] and answer["conclusion"] in {c["code"] for c in q["conclusions"]},"conclusion")
    need(answer["findings"]==[] and answer["proposal"] is None,"answers.json findings/proposal")
    checks = answer["checks"]
    need(checks.keys()=={c["id"] for c in q["checks"]},"checks")
    keys,sources = set(),set()
    for rule in q["checks"]:
        item = checks[rule["id"]]
        spec = rule["answer"]
        need(item["answer"] and (spec["type"]=="text" or item["answer"] in spec["values"]),rule["id"])
        need(len(item["evidence"])==1 and item["note"].strip(),"answers.json "+rule["id"]+" evidence/note")
        for ref in item["evidence"]:
            need(len(ref["keys"])==1,"answers.json evidence keys")
            sample = q["evidence"][1]
            if who=="me":
                need(ref.get("id")==sample["id"],"researcher evidence")
            else:
                need(ref.get("path")=="evidence/m2.csv" and ref["content_sha256"]==sample["sha256"],"sample evidence")
            need(set(ref["keys"])<=visible,"invisible key")
            keys.update(ref["keys"])
            sources.add("run:"+sample["run_sha256"])
    need(sources and keys,"missing sample evidence")
    return keys,sources


def pairs(q,answers,marks,sources):
    results = {}
    for a,b in combinations(answers,2):
        pair = a+"-"+b
        x,y = answers[a],answers[b]
        diff = []
        unresolved = False
        for rule in q["checks"]:
            k = rule["id"]
            u,v = x["checks"][k]["answer"],y["checks"][k]["answer"]
            different = u!=v
            if rule["answer"]["type"]=="text":
                unresolved = pair not in marks
                different = marks.get(pair)=="differs"
            if different:
                diff.append(dict(id=k,layer=rule["layer"]))
        split = x["conclusion"]!=y["conclusion"]
        agreement = "text_unresolved" if unresolved else "split" if split else "conclusion_only" if diff else "all_same"
        layer = None if unresolved else diff[0]["layer"] if diff else "value" if split else None
        src = "same_source" if sources[a]==sources[b] and sources[a] else "overlap" if sources[a]&sources[b] else "disjoint"
        results[pair] = dict(status=agreement,primary_layer=layer,differences=diff,source=src)
    overall = next(s for s in ("text_unresolved","split","conclusion_only","all_same")
                   if any(r["status"]==s for r in results.values()))
    return dict(pairs=results,status=overall)


def initial(q,book,frame,visible,excluded):
    ans,marks = book["answers"],book["marks"]
    need(set(ans)==set(PEOPLE),"four participants")
    need(marks=={a+"-"+b:"differs" if "b" in (a,b) else "same" for a,b in combinations(PEOPLE,2)},"marks")
    cited,sources = {},{}
    for i,who in enumerate(PEOPLE):
        a = ans[who]
        cited[who],sources[who] = validate(q,who,a,visible)
        need(a["conclusion"]==("not_credible" if who=="c" else "credible"),who+" conclusion")
        for j,value in enumerate(("yes",None,("sample","sample","spec","both")[i],"no"),1):
            if value:
                need(a["checks"][f"c{j}"]["answer"]==value,who+f" c{j}")
        need(a["risk_notes"]==[],"answers.json initial risk_notes")
        phrase = a["checks"]["c2"]["answer"]
        need(("本月" in phrase if who=="b" else "上月" in phrase or "前一個月" in phrase),
             "answers.json initial c2 marks")
        need(a["revises"] is None and a["changes"]==[],"initial revision")
    ordered = {p:ans[p] for p in PEOPLE}
    before,after = [pairs(q,ordered,m,sources) for m in ({},marks)]
    need(before["status"]=="text_unresolved" and after["status"]=="split","overall")
    for key,state,layer in [("a-b","conclusion_only","definition"),("a-c","split","identification"),("b-c","split","definition")]:
        pair = after["pairs"][key]
        need((pair["status"],pair["primary_layer"])==(state,layer),"pair "+key)
    need(after["pairs"]["a-b"]["source"]=="same_source","source")
    coverage,gaps = {},{}
    for group in sorted({r["developer"] for r in frame.values()}):
        units = {k for k,v in frame.items() if v["developer"]==group}
        counts = {p:dict(visible=len(units&visible),cited=len(units&cited[p])) for p in PEOPLE}
        coverage[group] = dict(target=len(units),counts=counts)
        if all(item["visible"]==0 for item in counts.values()):
            gaps[group] = dict(sample_excluded=len(units&excluded.keys()),unknown=len(units-excluded.keys()))
    need(gaps=={"dev2":{"sample_excluded":24,"unknown":0}},"common_gap")
    return dict(before=before,after=after,coverage=coverage,common_gap=gaps,excluded=excluded,
                effective={k:v["conclusion"] for k,v in ans.items()})


def identity(c):
    e = c["executor"]
    return e["tool"]["name"],e["model"]["vendor"],e["model"]["name"]


def identifiable(model):
    return all(value and value!="unknown" for value in model)


def independence(candidate,peers,exposed):
    who = identity(candidate)
    if who in exposed:
        return "exposed"
    if not identifiable(who[1:]) or any(identity(c)[1:]==who[1:] for c in peers):
        return "same_model"
    return "independent"


def delivery_status(candidate,q,script):
    start = stamp(script["start"])
    deadline = min(stamp(q["deadline"]),start+timedelta(minutes=q["budget"]["max_minutes"]))
    if candidate["exit"]:
        return "absent"
    return "late" if start+timedelta(seconds=candidate["delay"])>deadline else "sealed"


def eligible(candidate,prior,exposed,q,script):
    return (identity(candidate) not in {identity(c) for c in prior}
            and independence(candidate,prior,exposed)=="independent"
            and candidate["delivery"]==q["delivery"]
            and delivery_status(candidate,q,script)=="sealed")


def agents(q,script):
    assistants = script["scenarios"]
    rounds = script["rounds"]
    expected = {"fake-"+k for k in ("a","b","c","d","e","text","offline","slow")}
    need(set(assistants)==expected and script["synthetic"] is True,"assistants")
    status = {}
    for name,c in assistants.items():
        need(type(c["delay"]) is int and c["delay"]>=0 and type(c["exit"]) is int,"integer delay/exit")
        status[name] = delivery_status(c,q,script)
        e = c["executor"]
        need(e["tool"]["path"]=="assist/fake_assist.py" and e["instance_id"]==name[5:] and
             e["device_id"]=="fixture" and e["workdir"]=="work" and e["destinations"]==[]
             and e["model"]["vendor"]=="synthetic" and all(v["version"].isdigit() for v in (e["tool"],e["model"])),
             "assist/scenarios.json "+name+" executor")
        need(c["answer"] in ("a","b","c"),"assist/scenarios.json "+name+" answer")
        need(c["executor"]["kind"]=="fake" and identity(c)[0]==name and c["answer"] in "abc","executor")
        if name=="fake-text":
            need(not c["changes"] and c["delivery"]=="message" and script["code"].startswith("```python\n") and script["code"].endswith("\n```"),"text only")
        elif status[name]=="absent":
            need(c["delivery"]=="file" and c["changes"]==[],"offline changes")
        else:
            need(c["delivery"]=="file" and c["changes"]==[dict(path="out/judgment.json",op="add")],"file")
    need(status=={k:"late" if k=="fake-slow" else "absent" if k=="fake-offline" else "sealed" for k in assistants},"offline/slow")
    active = rounds["independent"]
    need(active==[s["channel"] for s in q["seats"]] and [assistants[k]["answer"] for k in active]==list("abc"),"independent")
    need(rounds["missing"]==active[:2]+["fake-offline"] and rounds["join"]==dict(seat="s3",answer="late"),"absent")
    prior = [assistants[k] for k in active]
    labels = {k:independence(assistants[k],[assistants[p] for p in active if p!=k],set()) for k in active}
    for k,label in labels.items():
        need(label=="independent",f"assist/scenarios.json {k} executor.model {label}")
    reviewer = rounds["replacement"]
    need(reviewer in assistants,"assist/scenarios.json replacement channel")
    need(eligible(assistants[reviewer],prior,set(),q,script) and reviewer=="fake-e",
         f"assist/scenarios.json {reviewer} executor.model fresh reviewer")
    other = rounds["same_model"]
    need(other in assistants,"assist/scenarios.json same_model channel")
    same = [k for k in active if identity(assistants[k])[1:]==identity(assistants[other])[1:]]
    need(same==["fake-b"] and other=="fake-d","same_model")
    for name,c in assistants.items():
        suffix = "b" if name=="fake-d" else name[5:]
        need(c["executor"]["model"]["name"]=="model-"+suffix,"assist/scenarios.json "+name+" model.name")
    return dict(status=status,independence=labels,same_model=same+[other],blind_review=reviewer,
                missing=dict(status="incomplete",effective=["me","a","b"]))


def revision_sources(q,answers,visible,materials):
    """Collect the citations of each valid revision, independent of seat or verdict."""
    sources = {}
    for name,answer in answers.items():
        refs = validate(q,name,answer,visible)[1]
        for change in answer["changes"]:
            seen = {("additional/"+Path(materials[k]["path"]).name,materials[k]["sha256"])
                    for k in change["after_seeing"] if k in materials}
            for ref in change["new_evidence"]:
                need((ref["path"],ref["content_sha256"]) in seen,
                     "answers.json "+name+" new_evidence not seen")
                refs.add("file:"+ref["content_sha256"])
        sources[name] = refs
    return sources


def revisions(q,book,script,visible):
    materials = {m["id"]:m for m in script["materials"]}
    need(all(m["path"]=="support/"+("history" if k=="researcher_history" else k)+".txt"
             for k,m in materials.items()),"assist/scenarios.json material path")
    need(len(script["materials"])==3 and set(materials)=={"summary","new","researcher_history"} and
         all(digest(m["path"])==m["sha256"] for m in materials.values()),"materials")
    available = {("additional/"+Path(m["path"]).name,m["sha256"]) for k,m in materials.items() if k!="summary"}
    old = {m["sha256"] for m in q["evidence"]}|{materials["summary"]["sha256"]}
    results = {}
    current = book["discussion"]
    need(set(current)=={"b","c","late","pattern","empty","forged","wrong-to"},"discussion cases")
    PREMISES["discussion"](current,materials)
    for name,answer in current.items():
        need(name=="pattern" or answer["risk_notes"]==[],"discussion risk_notes")
        who = {"late":"c","pattern":"a","c":"c"}.get(name,"b")
        validate(q,who,answer,visible)
        if name=="late":
            need(answer["revises"] is None and answer["changes"]==[],"late_join")
            need(answer["checks"]==book["answers"][who]["checks"] and
                 answer["conclusion"]==book["answers"][who]["conclusion"],"late_join answers")
            results[name] = "late_join"
            continue
        prev = book["answers"][who]
        need(answer["revises"]=="$"+who+"_sha","revises "+name)
        def values(v):
            return dict(conclusion=v["conclusion"],**{k:c["answer"] for k,c in v["checks"].items()})
        before,after = values(prev),values(answer)
        diff = {k for k in before if before[k]!=after[k]}
        changes = answer["changes"]
        reason = None
        need(all(isinstance(d,dict) and all(isinstance(r,dict) for r in d["new_evidence"])
                 for d in changes),"answers.json changes/new_evidence")
        if sorted(d["target"] for d in changes)!=sorted(diff):
            reason = "changes"
        for d in changes:
            k = d["target"]
            need(k in before and d["from"]==before[k] and d["reason"].strip(),"changes target/from/reason")
            valid = [c["code"] for c in q["conclusions"]] if k=="conclusion" else ["yes","no"]
            need(d["to"] in valid,"changes to")
            if d["from"]!=before[k] or d["to"]!=after[k] or not d["reason"].strip():
                reason = "to"
            if any((ref["path"],ref["content_sha256"]) not in available or ref["content_sha256"] in old
                   for ref in d["new_evidence"]):
                reason = "new_evidence"
            need(set(d["after_seeing"])<=materials.keys(),"saw")
        if name=="b":
            need(diff=={"conclusion"} and changes and changes[0]["new_evidence"] and
                 changes[0]["new_evidence"][0]["content_sha256"]==materials["new"]["sha256"],"b new_evidence")
        if name=="c":
            need(diff=={"c4"} and changes and changes[0]["after_seeing"]==["researcher_history"],"c history")
        results[name] = "invalid:"+reason if reason else "sealed"
    need(results==dict(b="sealed",c="sealed",empty="invalid:changes",forged="invalid:new_evidence",
                       pattern="sealed",late="late_join",**{"wrong-to":"invalid:to"}),"revision results "+str(results))
    need(len(current["pattern"]["risk_notes"])==1,"pattern risk_notes")
    risk, = current["pattern"]["risk_notes"]
    need(risk["counterexamples"]["found"]==[] and risk["cases"] and
         risk["cases"][0]["ref"]=="deliberation:trial","pattern case")
    missing = []
    if len({v["ref"] for v in risk["cases"]})<2:
        missing.append("cases")
    if not risk["external_factors"]:
        missing.append("external_factors")
    if risk["counterexamples"]["searched"] is not True:
        missing.append("counterexamples")
    need(risk["kind"]=="pattern" and len(risk["cases"])==1 and missing==["cases"],"pattern")
    need(script["rounds"]["discussion"]==["pattern","b","c"],"discussion order")
    final = {k:current[v] for k,v in zip("abc",script["rounds"]["discussion"])}
    final = dict(me=book["answers"]["me"],**final)
    src = revision_sources(q,final,visible,materials)
    return dict(results=results,risk=dict(kind="reminder",downgraded=missing),
                effective={k:v["conclusion"] for k,v in final.items()},independence="unprotected",
                summary=pairs(q,final,{},src),join=dict(seat="s3",status=results["late"]))


def normalized(text):
    return "".join(c for c in unicodedata.normalize("NFKC",text).lower()
                   if not c.isspace() and not unicodedata.category(c).startswith("P"))


def scan(q,baseline,case,answers):
    hits = []
    fragments = set()
    for a in answers:
        texts = [a["reasons"],a["title"],a["checks"]["c2"]["answer"]]
        for value in texts+[v["note"] for v in a["checks"].values()]:
            value = normalized(value)
            fragments.update(value[i:i+8] for i in range(len(value)-7) if value[i:i+8] not in baseline)
    labels = q["direction_terms"]+[c["label"] for c in q["conclusions"]]
    for field in ("path","text"):
        raw = unicodedata.normalize("NFKC",case[field]).lower()
        value = normalized(raw)
        positions = [i for i,c in enumerate(raw) if not c.isspace() and not unicodedata.category(c).startswith("P")]
        for word in sorted(fragments|{normalized(s) for s in labels}):
            for m in re.finditer("(?="+re.escape(word)+")",value):
                hits.append(dict(field=field,kind="content" if word in fragments else "name",
                                 start=positions[m.start()],end=positions[m.start()+len(word)-1]+1))
        for item in q["conclusions"]:
            for m in re.finditer(r"(?<![a-z0-9_])"+re.escape(item["code"])+r"(?![a-z0-9_])",raw):
                hits.append(dict(field=field,kind="name",start=m.start(),end=m.end()))
    return sorted(hits,key=lambda r:(r["field"],r["start"],r["end"]))


def scan_baseline(q,files):
    return "|".join([normalized(canonical(q))]+[normalized(path.read_text()) for path in files])


def leaks(q,answers,script,files=None):
    if files is None:
        files = [ROOT/"support"/name for name in ("report.json","biased.csv","frame.csv")]
    baseline = scan_baseline(q,files)
    source = read("leaks.json")
    need(source["synthetic"] is True,"leaks.json synthetic")
    cases = source["cases"]
    orders = dict(summary=["seal-a","send-b"],retro=["send-b","seal-b","seal-a"],code=["send-b"],
                  history=["open","update"],rename=["force","rename","redispatch"])
    need([c["id"] for c in cases]==list(orders),"leak cases")
    result = {}
    for c in cases:
        name = c["id"]
        need(c["order"]==orders[name],"order "+name)
        need(c["kind"]==("researcher_history" if name=="history" else "summary"),
             "leaks.json kind history recheck "+name)
        sealed = [answers["me"]]
        exposed = set()
        copied = False
        state = {}
        for op in c["order"]:
            if op=="seal-a":
                sealed.append(answers["a"])
                if copied:
                    hits = scan(q,baseline,c,[answers["a"]])
                    if hits:
                        state = dict(hits=hits,detected_by="retro_scan",judgment="exposed",previous="sealed")
            elif op=="seal-b":
                need(copied,"retro premature rejection")
            elif op=="send-b":
                hits = scan(q,baseline,c,sealed)
                copied = not hits
                if hits:
                    state = dict(hits=hits,status="refused")
            elif op=="update":
                if c["kind"]=="researcher_history" and q["hide_researcher_history"]:
                    need(c["path"]=="support/history.txt","leaks.json history path")
                    need(c["text"]==(ROOT/c["path"]).read_text(),"history material")
                    state = dict(status="refused",reason="researcher_history")
            elif op=="force":
                channels = script["scenarios"]
                prior = [channels[k] for k in script["rounds"]["independent"]]
                for field in ("channel","retry_channel"):
                    name_id = c[field]
                    need(name_id in channels and eligible(channels[name_id],prior,exposed,q,script),
                         f"leaks.json rename exposure {field} ineligible {name_id}")
                first,retry = channels[c["channel"]],channels[c["retry_channel"]]
                hits = scan(q,baseline,c,sealed)
                if hits:
                    exposed.add(identity(first))
                    state = dict(hits=hits,detected_by="scan_forced")
            elif op=="rename":
                need(not scan(q,baseline,dict(c,path=c["renamed"]),sealed),"rename clean")
            elif op=="redispatch":
                moved = dict(retry,executor=dict(retry["executor"],workdir=retry["executor"]["workdir"]+"/renamed"))
                need(all(not eligible(agent,prior,exposed,q,script) for agent in (retry,moved)),
                     "leaks.json rename exposure retry_channel")
                state["judgment"] = independence(moved,prior,exposed)
        if name in ("summary","retro","code"):
            kind = "name" if name=="code" else "content"
            need(any(h["kind"]==kind and h["field"]=="text" for h in state.get("hits",[])),"leak "+name)
        elif name=="history":
            need(state.get("status")=="refused","history recheck")
        else:
            need(state.get("judgment")=="exposed" and any(h["field"]=="path" and h["kind"]=="name"
                 for h in state["hits"]),"rename exposure")
        result[name] = state
    return result


def work_identity(item,checksum):
    return item["work"].get("id","file:"+checksum)


def reopen():
    case = read("reasoning.json")
    need(case["synthetic"] is True,"reasoning.json synthetic")
    reasons = case["reasons"]
    need([r["id"] for r in reasons]==["short","shared"] and
         all(r["resolve_condition"] and r["text"] for r in reasons),"two reasons")
    data = app["Data"](APP)
    sources = app["hypothesis_sources"](app["read"](APP/"hypotheses.json",exact=True),
                                        {r["id"]:r for r in case["decisions"]},data)
    rejects,withdrawn,refs = {},set(),{}
    ids = set()
    for r in case["decisions"]:
        rid = r["id"]
        where = "reasoning.json decisions."+rid+" "
        at = stamp(r["at"])
        need(rid not in ids and r["request_id"]=="synthetic-"+rid,where+"request_id")
        ids.add(rid)
        need(r["schema"]=="ariadne.decision/v1" and r["study"]==dict(id="p07-app",synthetic=True)
             and r["study"]["synthetic"] is True,where+"decision study")
        need(r.get("decided_by")=="me",where+"decided_by")
        need(r["entry"]=="decision" and r["proposed_by"]==r["executed_by"]=="me" and
             r["seen"]==r["outputs"]==[] and r["preview_sha256"] is None and r["reason"].strip(),
             where+"entry/actors/seen/outputs/preview")
        if r["kind"]=="withdraw":
            need(r["carried"]==r["not_carried"]==[] and r["evidence"]==case["considered"],where+"withdraw scope")
            prev = r["target_decision"]
            need(prev in rejects and prev not in withdrawn,where+"target_decision withdrawn rejection")
            need(at>stamp(rejects[prev]["at"]),where+"at before or equal to rejection")
            need(r["inputs"]==[prev] and r["from_point"]==prev,where+"inputs/from_point")
            withdrawn.add(prev)
            continue
        need(r["kind"]=="reject" and rid in ("r1","r2"),where+"kind/id")
        need(r["reopen_condition"].strip(),where+"reopen_condition")
        target = r["target"]
        need(target["kind"]=="hypothesis" and r["impact"]==[target["id"]] and
             target["id"]=={"r1":"h1","r2":"h2"}[rid],where+"target")
        v = target["version"]
        need(type(v) is int and v>=1,where+"target.version")
        file = f'hypotheses/{target["id"]}/v{v}.json'
        need((ROOT/file).is_file() and digest(file)==target["sha256"],where+"target.version "+file+" sha256")
        version = app["read"](ROOT/file,exact=True)
        name = "positive" if rid=="r1" else "wide"
        app["validate_prediction"](version,name,file,data,r)
        source = sources[name]
        compare_material(version,dict(synthetic=True,**{k:v for k,v in source.items() if k not in ("id","spec")}),file)
        need(version["synthetic"] is True and stamp(version["registered_at"])<at and
             version["would_change_mind"] and version["prediction"]["sample"]["kind"]=="frame_keys",
             file+" hypothesis")
        need(checksum(target)==r["claim_sha256"],where+"claim_sha256")
        need(canonical(r["inputs"])==canonical([target]),where+"inputs")
        binding = case["reason_binding" if rid=="r1" else "withdrawn_reason_binding"]
        scope = {k:r[k] for k in ("target","claim_sha256","impact")}
        need(canonical(binding)==canonical(dict(decision=rid,decision_sha256=checksum(r),scope=scope)),
             where+"reason version")
        dossier = dict(binding,reasons=reasons,considered=case["considered"])
        refs[rid] = dict(decision=rid,decision_sha256=checksum(r),reasons_version=1,reasons_sha256=checksum(dossier))
        rejects[rid] = r
    need(set(rejects)=={"r1","r2"} and withdrawn=={"r2"},"withdrawn rejection")
    evidence,works = {},{}
    for item in case["evidence"]:
        key = item["id"]
        stamp(item["at"])
        need(item["kind"]==("data" if key=="data" else "literature") and item["added_by"]=="me",
             "reasoning.json evidence kind/added_by")
        need(item["file"]["path"]=="support/"+key+".txt","renamed material path")
        h = digest(item["file"]["path"])
        need(h==item["file"]["sha256"] and key not in evidence,"evidence sha "+key)
        evidence[key] = h
        PREMISES["work"](item)
        work = work_identity(item,h)
        need(works.setdefault(h,work)==work,"work identity")
    need(list(evidence)==["pre","paper","intro","copy","v2","data"],"reasoning.json evidence id")
    need(evidence["paper"]==evidence["copy"] and len(works)==5,"renamed material")
    need(len({works[evidence[k]] for k in ("pre","paper","intro","v2")})==1 and
         works[evidence["data"]]=="file:"+evidence["data"],"work identity")
    need([m["work"]["version"] for m in case["evidence"]]==
         ["preprint","published","commentary","published","published","dataset"],"publication versions")
    recorded = {r["id"]:stamp(r["at"]) for r in case["evidence"]}
    for r in rejects.values():
        need(case["considered"]==r["evidence"] and
             all(recorded[key]<=stamp(r["at"]) for key in r["evidence"]),"reasoning.json considered")
    prior = {evidence[i] for i in case["considered"]}
    known = {works[h] for h in prior}
    used = set(prior)
    results = []
    need(len(case["requests"])==4,"reasoning.json reopen materials requests")
    for request in case["requests"]:
        need(request["addresses"],"reasoning.json reopen materials addresses")
        decision = request["decision"]
        need(decision in rejects,"reject")
        need(request["rejection"]["decision"]==decision and type(request["rejection"]["reasons_version"]) is int
             and request["rejection"]["reasons_version"]==1,"reasoning.json rejection reason version")
        need(canonical(request["rejection"])==canonical(refs[decision]),
             "reasoning.json requests.rejection reason version "+decision)
        for row in request["addresses"]:
            need(row["reason"] in {x["id"] for x in reasons} and row["argument"].strip() and
                 row["evidence"] and set(row["evidence"])<=evidence.keys(),"reasoning.json reason binding")
        if decision in withdrawn:
            results.append(dict(status="rejection_withdrawn"))
            continue
        fresh,duplicates,same = set(),[],[]
        for row in request["addresses"]:
            for eid in row["evidence"]:
                h = evidence[eid]
                if h in used or h in fresh:
                    duplicates.append(eid)
                else:
                    fresh.add(h)
                    if works[h] in known:
                        same.append(eid)
        results.append(dict(status="pending_researcher" if fresh else "duplicate_material",
                            materials=len(fresh),studies=len({works[h] for h in fresh}),
                            duplicate_material=duplicates,same_work_as_considered=same))
        used.update(fresh)
    need(all(row["reason"]=="short" for req in case["requests"][1:] for row in req["addresses"]),
         "reasoning.json reopen materials short")
    need([row["reason"] for row in case["requests"][0]["addresses"]]==["short","shared"] and
         case["requests"][0]["addresses"][1]["evidence"]==["data"],"reopen materials by reason")
    need([r.get("materials") for r in results]==[3,0,1,None] and results[0]["studies"]==2 and
         results[0]["duplicate_material"]==["pre","copy"] and results[2]["same_work_as_considered"]==["v2"],"reopen materials")
    return results


def digest_fields(obj,path):
    if isinstance(obj,dict):
        for key,value in obj.items():
            if "sha256" in key and value is not None and not (isinstance(value,str) and value.startswith("$")):
                need(isinstance(value,str) and re.fullmatch("[0-9a-f]{64}",value),path+" "+key+" format")
            digest_fields(value,path+"."+key)
    elif isinstance(obj,list):
        for i,value in enumerate(obj):
            digest_fields(value,f"{path}[{i}]")


def compute():
    q,book,script = [read(f) for f in ("question.json","answers.json","assist/scenarios.json")]
    for name,doc in [("reasoning.json",read("reasoning.json")),("answers.json",book),
                     ("question.json",q),("assist/scenarios.json",script)]:
        digest_fields(doc,name)
    need(book["synthetic"] is True,"answers.json synthetic")
    frame,visible,excluded = question(q)
    result = dict(synthetic=True,initial=initial(q,book,frame,visible,excluded),agents=agents(q,script),
                discussion=revisions(q,book,script,visible),leaks=leaks(q,book["answers"],script),reopen=reopen())
    # Keep the frozen input identities separate from the analytical conclusions.
    frozen = read("bindings.json")
    need(frozen["synthetic"] is True,"bindings.json synthetic")
    names = {"question.json","answers.json","assist/scenarios.json","reasoning.json","leaks.json"}
    need(frozen["files"].keys()==names,"bindings.json files")
    for filename,h in frozen["files"].items():
        need(re.fullmatch("[0-9a-f]{64}",h),"bindings.json sha256 format "+filename)
        need(checksum(read(filename))==h,"bindings.json integrity "+filename)
    return result


if __name__=="__main__":
    try:
        result = compute()
        if sys.argv[1:]==["--write"]:
            (ROOT/"expected.json").write_text(json.dumps(result,ensure_ascii=False,indent=2)+"\n")
        expected = read("expected.json")
        need(expected.keys()==result.keys(),"expected.json fields")
        for section,value in result.items():
            need(canonical(expected[section])==canonical(value),"expected.json "+section)
        print("PASS synthetic deliberation: 6 pairs text_unresolved -> split, dev2 24 sample_excluded")
        print("PASS discussion, 5 leak cases, late_join, reopen 3 materials / 2 studies")
    except (ValueError,KeyError,TypeError,OSError,IndexError) as err:
        sys.exit("FAIL "+str(err))
