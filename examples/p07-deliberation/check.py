"""Offline oracle for synthetic collaborations. No adapter or model code is loaded."""
import csv
from datetime import datetime, timedelta
from hashlib import sha256
from itertools import combinations
import json
from pathlib import Path
import re
import sys
import unicodedata

ROOT = Path(__file__).resolve().parent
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


def question(q):
    need(q["schema"]=="ariadne.question/v1" and q["study"]==dict(id="p07-app",synthetic=True)
         and q["study"]["synthetic"] is True and q["protected"] is True and q["hide_researcher_history"] is True,"protected study")
    need(q["direction_terms"]==["變號成立","變號不成立"] and
         all(text and all(word not in text for word in q["direction_terms"])
             for text in [q["goal"],*q["stop"],*(c["prompt"] for c in q["checks"])]),"neutral question")
    need([c["layer"] for c in q["checks"]]==list(LAYERS) and
         [c["id"] for c in q["checks"]]==["c1","c2","c3","c4"] and q["checks"][1]["answer"]["type"]=="text","layers")
    need([c["code"] for c in q["conclusions"]]==["credible","not_credible","undetermined"],"conclusions")
    need(q["seats"]==[dict(seat="s"+str(i),channel="fake-"+k) for i,k in enumerate("abc",1)],"seats")
    need(q["prohibited"] and q["stop"] and q["delivery"]=="file" and
         set(q["requires"])=={"read_files","explain","write_file","verifiable"} and
         canonical(q["budget"])==canonical(dict(max_cost=0,max_minutes=20)),"requirements budget")
    base,sample,target = q["evidence"]
    need(base["kind"]=="run_output" and base["path"]=="outputs/out/model.json" and
         q["object"]==dict(branch="base",run=base["run"],run_sha256=base["run_sha256"],selection=None)
         and sample["kind"]=="record_set" and sample["path"]=="outputs/out/frame.csv" and sample["key"]=="unit"
         and sample["run"]!=base["run"] and target["kind"]=="frame" and target["id"]==q["coverage"]["frame"]
         and target["key"]=="unit" and target["group"]=="developer" and digest(target["path"])==target["sha256"],"evidence")
    need([m["id"] for m in q["evidence"]]==["m1","m2","m3"] and
         [base["run"],base["run_sha256"],base["sha256"],sample["run"],sample["run_sha256"],sample["sha256"]]
         ==["$base","$base_sha","$report_sha","$biased","$biased_sha","$sample_sha"],"binding")
    frame = table(target["path"])
    visible = table("support/biased.csv")
    need({u:r["developer"] for u,r in frame.items()}==
         {f"a{i:02}-2025-{m:02}":f"dev{(i+2)//3}" for i in range(1,13) for m in range(1,9)},"target frame")
    excluded = {u for u,r in frame.items() if r["developer"]=="dev2"}
    need(visible.keys()==frame.keys()-excluded-{"a12-2025-08"},"dev2 sample")
    return frame,set(visible),excluded


def validate(q,who,answer,visible):
    need(answer["schema"]=="ariadne.judgment/v1" and answer["question_sha256"]=="$question_sha","question binding")
    need(answer["reasons"] and answer["title"] and answer["conclusion"] in {c["code"] for c in q["conclusions"]},"conclusion")
    checks = answer["checks"]
    need(checks.keys()=={c["id"] for c in q["checks"]},"checks")
    keys,sources = set(),set()
    for rule in q["checks"]:
        item = checks[rule["id"]]
        spec = rule["answer"]
        need(item["answer"] and (spec["type"]=="text" or item["answer"] in spec["values"]),rule["id"])
        for ref in item["evidence"]:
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
                diff.append(dict(id=k,layer=rule["layer"],a=u,b=v))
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
            gaps[group] = dict(sample_excluded=len(units&excluded),unknown=len(units-excluded))
    need(gaps=={"dev2":{"sample_excluded":24,"unknown":0}},"common_gap")
    return dict(before=before,after=after,coverage=coverage,common_gap=gaps,
                answer_sha256={k:checksum(v) for k,v in ans.items()},
                sources={k:sorted(v) for k,v in sources.items()},effective={k:v["conclusion"] for k,v in ans.items()})


def identity(c):
    e = c["executor"]
    return e["tool"]["name"],e["model"]["vendor"],e["model"]["name"]


def agents(q,script):
    assistants = script["scenarios"]
    rounds = script["rounds"]
    start = stamp(script["start"])
    deadline = min(stamp(q["deadline"]),start+timedelta(minutes=q["budget"]["max_minutes"]))
    expected = {"fake-"+k for k in ("a","b","c","d","e","text","offline","slow")}
    need(set(assistants)==expected and script["synthetic"] is True,"assistants")
    status = {}
    for name,c in assistants.items():
        need(type(c["delay"]) is int and c["delay"]>=0 and type(c["exit"]) is int,"integer delay/exit")
        status[name] = "absent" if c["exit"] else "late" if start+timedelta(seconds=c["delay"])>deadline else "sealed"
        need(c["executor"]["kind"]=="fake" and identity(c)[0]==name and c["answer"] in "abc","executor")
        if name=="fake-text":
            need(not c["changes"] and c["delivery"]=="message" and "python" in script["code"],"text only")
        elif status[name]!="absent":
            need(c["delivery"]=="file" and c["changes"]==[dict(path="out/judgment.json",op="add")],"file")
    need(status=={k:"late" if k=="fake-slow" else "absent" if k=="fake-offline" else "sealed" for k in assistants},"offline/slow")
    active = rounds["independent"]
    need(active==[s["channel"] for s in q["seats"]] and [assistants[k]["answer"] for k in active]==list("abc"),"independent")
    need(rounds["missing"]==active[:2]+["fake-offline"] and rounds["join"]==dict(seat="s3",answer="late"),"absent")
    models = {name:identity(c)[1:] for name,c in assistants.items()}
    need(len({models[k] for k in active+[rounds["replacement"]]})==4 and rounds["replacement"]=="fake-e","fresh reviewer")
    same = [k for k in active if models[k]==models[rounds["same_model"]]]
    need(same==["fake-b"] and rounds["same_model"]=="fake-d","same_model")
    return dict(status=status,independence={k:"independent" for k in active},same_model=same+["fake-d"],
                blind_review=rounds["replacement"],missing=dict(status="incomplete",effective=["me","a","b"]))


def revisions(q,book,script,visible):
    materials = {m["id"]:m for m in script["materials"]}
    need(set(materials)=={"summary","new","researcher_history"} and
         all(digest(m["path"])==m["sha256"] for m in materials.values()),"materials")
    available = {("additional/"+Path(m["path"]).name,m["sha256"]) for k,m in materials.items() if k!="summary"}
    old = {m["sha256"] for m in q["evidence"]}|{materials["summary"]["sha256"]}
    results = {}
    current = book["discussion"]
    for name,answer in current.items():
        who = {"late":"c","pattern":"a","c":"c"}.get(name,"b")
        validate(q,who,answer,visible)
        if name=="late":
            need(answer["revises"] is None and answer["changes"]==[],"late_join")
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
        if sorted(d["target"] for d in changes)!=sorted(diff):
            reason = "changes"
        for d in changes:
            k = d["target"]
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
    risk, = current["pattern"]["risk_notes"]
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
    src = {k:validate(q,k,v,visible)[1] for k,v in final.items()}
    src["b"].add("file:"+materials["new"]["sha256"])
    return dict(results=results,answer_sha256={k:checksum(v) for k,v in current.items()},risk=dict(kind="reminder",downgraded=missing),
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


def leaks(q,answers,script):
    baseline = "|".join([normalized(canonical(q))]+[normalized((ROOT/"support"/name).read_text())
                        for name in ("report.json","biased.csv","frame.csv")])
    cases = read("leaks.json")["cases"]
    orders = dict(summary=["seal-a","send-b"],retro=["send-b","seal-b","seal-a"],code=["send-b"],
                  history=["open","update"],rename=["force","rename","redispatch"])
    need([c["id"] for c in cases]==list(orders),"leak cases")
    result = {}
    for c in cases:
        name = c["id"]
        need(c["order"]==orders[name],"order "+name)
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
                    need(c["text"]==(ROOT/c["path"]).read_text(),"history material")
                    state = dict(status="refused",reason="researcher_history")
            elif op=="force":
                hits = scan(q,baseline,c,sealed)
                if hits:
                    exposed.add(identity(script["scenarios"][c["channel"]]))
                    state = dict(hits=hits,detected_by="scan_forced")
            elif op=="rename":
                need(not scan(q,baseline,dict(c,path=c["renamed"]),sealed),"rename clean")
            elif op=="redispatch":
                if identity(script["scenarios"][c["retry_channel"]]) in exposed:
                    state["judgment"] = "exposed"
        if name in ("summary","retro","code"):
            kind = "name" if name=="code" else "content"
            need(any(h["kind"]==kind and h["field"]=="text" for h in state.get("hits",[])),"leak "+name)
        elif name=="history":
            need(state.get("status")=="refused","history recheck")
        else:
            need(state.get("judgment")=="exposed" and any(h["field"]=="path" and h["kind"]=="name"
                 for h in state["hits"]),"rename exposure")
        state["path"] = c["path"]
        state["material_sha256"] = sha256(c["text"].encode()).hexdigest()
        result[name] = state
    return result


def reopen():
    case = read("reasoning.json")
    decisions = case["decisions"]
    rejects = {r["id"]:r for r in decisions if r["kind"]=="reject"}
    withdrawn = {r["target_decision"] for r in decisions if r["kind"]=="withdraw"}
    need(set(rejects)=={"r1","r2"} and withdrawn=={"r2"},"withdrawn rejection")
    for r in decisions:
        stamp(r["at"])
        need(r["study"]==dict(id="p07-app",synthetic=True) and r["study"]["synthetic"] is True,"decision study")
    reasons = case["reasons"]
    binding = case["reason_binding"]
    need(binding["decision"]=="r1" and binding["decision_sha256"]==checksum(rejects["r1"]) and
         binding["scope"]=={k:rejects["r1"][k] for k in ("target","claim_sha256","impact")},"reason version")
    need([r["id"] for r in reasons]==["short","shared"] and all(r["resolve_condition"] and r["text"] for r in reasons),"two reasons")
    evidence,works = {},{}
    for item in case["evidence"]:
        key = item["id"]
        stamp(item["at"])
        h = digest(item["file"]["path"])
        need(h==item["file"]["sha256"] and key not in evidence,"evidence sha "+key)
        evidence[key] = h
        work = item["work"].get("id","file:"+h)
        need(works.setdefault(h,work)==work,"work identity")
    need(evidence["paper"]==evidence["copy"] and len(works)==5,"renamed material")
    need(len({works[evidence[k]] for k in ("pre","paper","intro","v2")})==1 and
         works[evidence["data"]]=="file:"+evidence["data"],"work identity")
    need([m["work"]["version"] for m in case["evidence"]]==
         ["preprint","published","commentary","published","published","dataset"],"publication versions")
    prior = {evidence[i] for i in case["considered"]}
    known = {works[h] for h in prior}
    used = set(prior)
    results = []
    for request in case["requests"]:
        decision = request["decision"]
        need(decision in rejects,"reject")
        if decision in withdrawn:
            results.append(dict(status="rejection_withdrawn"))
            continue
        fresh,duplicates,same = set(),[],[]
        for row in request["addresses"]:
            need(row["reason"] in ("short","shared") and row["argument"] and row["evidence"],"reason binding")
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
    need([row["reason"] for row in case["requests"][0]["addresses"]]==["short","shared"] and
         case["requests"][0]["addresses"][1]["evidence"]==["data"],"reopen materials by reason")
    need([r.get("materials") for r in results]==[3,0,1,None] and results[0]["studies"]==2 and
         results[0]["duplicate_material"]==["pre","copy"] and results[2]["same_work_as_considered"]==["v2"],"reopen materials")
    return results


def compute():
    q,book,script = [read(f) for f in ("question.json","answers.json","assist/scenarios.json")]
    frame,visible,excluded = question(q)
    return dict(synthetic=True,question_sha256=checksum(q),initial=initial(q,book,frame,visible,excluded),agents=agents(q,script),
                discussion=revisions(q,book,script,visible),leaks=leaks(q,book["answers"],script),reopen=reopen())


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
