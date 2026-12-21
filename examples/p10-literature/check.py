"""Reconstruct synthetic P10 results from the source files, scripts and declarations."""
import csv
from datetime import datetime, timezone
import hashlib
from html.parser import HTMLParser
from itertools import product, zip_longest
import json
import math
from pathlib import Path
import re
import sys

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))
from numbers_check import matches
import replay

EPS = 1e-9


def need(ok, why):
    if not ok:
        raise ValueError(why)


def unique(pairs):
    need(len(pairs) == len(dict(pairs)), "duplicate JSON key")
    return dict(pairs)


def read(path):
    return json.loads(path.read_bytes(), object_pairs_hook=unique)


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def canonical(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, ensure_ascii=False,
                                     separators=(",",":"), allow_nan=False).encode()).hexdigest()


def equal(actual, wanted, path):
    if isinstance(wanted, float):
        need(type(actual) in (int,float) and math.isclose(actual,wanted,rel_tol=0,abs_tol=EPS), path)
        return
    need(type(actual) is type(wanted), path+" type")
    if isinstance(actual, dict):
        need(actual.keys()==wanted.keys(), path+" keys "+str(actual.keys() ^ wanted.keys()))
        for k,v in actual.items():
            equal(v, wanted[k], path+"."+k)
    elif isinstance(actual, list):
        need(len(actual)==len(wanted), path+" length")
        for i,v in enumerate(actual):
            equal(v,wanted[i],f"{path}[{i}]")
    else:
        need(actual == wanted, f"{path}: {actual!r} != {wanted!r}")


class Article(HTMLParser):
    def __init__(self):
        super().__init__()
        self.lines = []
        self.tables = []
        self.text = ""

    def handle_starttag(self, tag, attrs):
        if tag == "table":
            self.tables.append([])
        if tag == "tr":
            self.tables[-1].append([])
        if tag in ("p","th","td"):
            self.text = ""

    def handle_data(self, data):
        self.text += data

    def handle_endtag(self, tag):
        if tag == "p":
            self.lines.append(self.text)
        if tag in ("td","th"):
            self.tables[-1][-1].append(self.text)


def parse(path):
    if path.suffix==".html":
        page = Article()
        page.feed(path.read_text())
        page.close()
        return page.lines, page.tables
    if path.suffix==".pdf":
        data = path.read_bytes()
        off = int(re.search(rb"startxref\n([0-9]+)\n%%EOF",data)[1])
        need(data[off:].startswith(b"xref\n"), "PDF xref")
        # Fixture subset: one indirect content stream, literal Tj operands or Scan Do.
        obj = re.search(rb"/Contents (\d+) 0 R",data)[1]
        body = re.search(rb"\n"+obj+rb" 0 obj\n.*?stream\n(.*?)\nendstream",data,re.S)[1]
        lines = re.findall(r"^\(([^()]*)\) Tj T\*$",body.decode("ascii"),re.M)
        need(lines or (b"/Scan Do" in body and b"/Subtype /Image" in data), "scan image")
        return lines, []
    return path.read_text().splitlines(), []


def literature(root, doc):
    sources = doc["sources"]
    pages, tables, joins = {}, {}, {}
    for sid, s in sources.items():
        path = root/s["path"]
        need(path.parent.resolve()==(root/"sources").resolve() and path.stem==sid, sid+" file")
        pages[sid], tables[sid] = parse(path)
        joins[sid] = set()
    changed = {}
    for a, kind, b in doc["links"]:
        need(sources[a]["data_id"]==sources[b]["data_id"], "data_id "+a)
        joins[a].add(b)
        joins[b].add(a)
        if kind=="shares_data":
            continue
        need((sources[a]["edition"],kind,sources[b]["edition"]) in
             [("preprint","published_as","published"),("correction","corrects","published")], "edition "+a)
        changed[a] = [n for n,(u,v) in enumerate(zip_longest(pages[a],pages[b]),1) if u!=v]
    work = {}
    for k in joins:
        seen, todo = set(), [k]
        while todo:
            cur = todo.pop()
            seen.add(cur)
            todo.extend(joins[cur]-seen)
        work[k] = min(seen)
    need(len(set(work.values()))==5, "independent components")
    checks = {}
    for k,p in doc["quotes"].items():
        lines = pages[p["source"]]
        need(type(p["page"]) is int and p["page"]==1 and type(p["paragraph"]) is int
             and p["paragraph"]>=1, k+" page/paragraph")
        if not lines:
            lines = p["corrected"]["text"].splitlines()
            need(len(lines)==1 and lines[0]==p["quote"],"scan quote_mismatch")
        else:
            need(p["corrected"] is None,k+" corrected")
        line = lines[p["paragraph"]-1]
        i,j = p["span"]
        need(type(i) is type(j) is int and 0 <= i < j <= len(line) and j-i <= 300
             and line[i:j]==p["quote"], k+" quote_mismatch")
        checks[k] = "ok"
    stat = doc["stat"]
    quote = doc["quotes"][stat["passage"]]
    need(stat["kind"]=="corr" and matches(quote["quote"], stat), "survey value_mismatch")
    cell = doc["cell"]
    grid = tables[quote["source"]][cell["table"]-1]
    row, col = cell["row"],cell["col"]
    need(all(type(cell[k]) is int and cell[k]>0 for k in ("row","col","table")), "table integer")
    need(grid[row][0]==cell["row_header"], "table row_header")
    need(grid[0][col]==cell["col_header"] and grid[row][col]==cell["text"]==stat["value"], "table cell")
    need(len({r[0] for r in grid[1:] if r[col]==cell["text"]})>=2,"duplicate values")
    affected = []
    for c in doc["corrections"]:
        if "by_diff" in c:
            affected.append({k for k,q in doc["quotes"].items() if q["source"]==c["source"]
                             and q["paragraph"] in changed[c["by_diff"]]})
        else:
            affected.append(set(c["passages"]))
        need(affected[-1] and all(doc["quotes"][k]["source"]==c["source"] for k in affected[-1]),
             "correction passages")
    impact, states, hints = affected[0].copy(), {}, []
    for k,c in doc["claims"].items():
        need(c["support"] and set(c["support"]+c["background"]) <= checks.keys(), k+" references")
        removed = affected[0].intersection(c["support"])
        states[k] = ("unchanged" if not removed else "needs_review" if not set(c["support"])-removed
                     else "partly_affected")
        if removed:
            impact.add(k)
        if affected[0].intersection(c["background"]):
            hints.append(k)
    while True:
        more = {k for k,uses in doc["uses"].items() if impact.intersection(uses)}-impact
        if not more:
            break
        impact.update(more)
    mixed = set(doc["claims"]["mixed"]["support"])
    opened = [i for i,parts in enumerate(affected,1) if parts & mixed]
    remaining = []
    for review in doc["reviews"]:
        for seq in review["settles"]:
            need(type(seq) is int and opened and seq==opened.pop(0), "settles order")
        keep = set(review["keep"])
        need(keep and keep <= mixed-set.union(*affected),"keep affected")
        remaining.append(len(opened))
    need(not opened, "unsettled reviews")
    interview = doc["interview"]
    need(interview["form"]=="universal" and interview["refutes"].startswith("所有") and
         interview["inference_scope"] and not interview["statistics"], "interview share")
    result = dict(catalog={k:[sources[k]["edition"],sources[k]["data_id"]] for k in work},
                  reasons=[c["reason"] for c in doc["corrections"]],
                  dependencies=sorted([ref,user] for user in doc["uses"] for ref in doc["uses"][user]),
                  support={k:c["support"] for k,c in doc["claims"].items()},
                  interview=[interview["refutes"],interview["inference_scope"]],
                  articles=len(pages), independent=len(set(work.values())), work=work, changed=changed,
                  quotes=checks, scan="none" if not pages["s7"] else "text", statistic="ok",
                  cell=grid[row][0], causal="待檢驗" if doc["survey_relation"]=="association" else "unknown",
                  prevalence=bool(interview["statistics"]), impact=sorted(impact), manuscripts=[],
                  status=states,hints=hints,open_after_review=remaining)
    need(result["articles"]==8,"eight articles")
    need(len(changed["s1"])==2 and len(changed["s4"])==1 and pages["s1"]
         and not pages["s7"] and "同時" in "".join(pages["s8"]), "versions/scan/order")
    for sid,s in sources.items():
        need(sha(root/s["path"])==s["sha256"], sid+" source sha256")
    return result


def utc(s):
    need(re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z",s), "UTC "+s)
    return datetime.strptime(s,"%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)


def search(q, allowed):
    sent = utc(q["request"])
    if q["discipline"] not in allowed:
        need(q["reply"] is None and not q["access"], "denied search sent")
        return "denied"
    if q["lost"] and q["lookup"]=="unsupported":
        need(q["reply"] is None and not q["access"],"unsupported recovery")
        return "unverified"
    need(utc(q["reply"]) >= sent, "reply precedes request")
    need(set(q["access"]) <= {"full","abstract","none"}, "access")
    if q["lost"]:
        need(q["lookup"]=="supported" and q["access"],"lookup evidence")
        return "recovered"
    return q["access"] or "not_found"


def story(s, lit, runs, relations):
    starts = {}
    for k,v in s["starts"].items():
        starts[k] = bool(v.get("original") or v.get("sources"))
    obs = s["starts"]["phenomenon"]
    need(not s["starts"]["empty"] and all(v is None for v in s["starts"]["question"]["question"].values()),
         "empty/question")
    need(obs["scene"] is None and not obs["falsifiers"], "observation note")
    need(set(s["starts"]["literature"]["sources"]) <= lit.keys(), "start literature")
    d = s["direction"]
    need(d["scene"] and d["falsifiers"] and d["stop_when"],"direction complete")
    preds = d["predictions"][d["next_test"]]
    need(len(preds)==len(d["explanations"]),"predictions")
    distinguishes = "?" not in preds and len(set(preds))>1
    support = [e for e in d["evidence"] if e["observation"]==d["next_test"] and distinguishes]
    direction = dict(distinguishes=distinguishes,supported=support,both=not support)
    autonomy = "supported" if "自主感" in d["measured"] and support else "pending"
    need("代選紀錄" in d["measured"] and "自主感" not in d["measured"], "autonomy measurement")
    need(set(preds)=={"+","-"} and not support,"opposite predictions")
    groups, clues = {}, []
    for i,c in enumerate(s["candidates"]):
        fields = ("theory","claim","edge","indicator","competitor","test","draft","opposite")
        if (not all(c.get(k) for k in fields) or c["time"] is None or
                relations[c["claim"]]=="association"):
            clues.append(i)
            continue
        key = (s["aliases"].get(c["node"],c["node"]),c["edge"],c["expected"])
        groups.setdefault(key,[]).append(i)
    need(any(len(m)>1 for m in groups.values()) and {v[-1] for v in groups}=={"+","-"} and clues,
         "candidates")
    draft = s["draft"]
    author = s["people"][s["setter"]]
    need(author["role"]=="researcher" and author["participates"],"researcher ineligible")
    actor = s["people"][draft["by"]]
    need(actor["participates"] and actor["role"]=="assistant" and draft["n"] is None,"sample.n")
    need(type(s["display_n"]) is type(s["assistant_n"]) is int and s["display_n"]==s["assistant_n"],"assistant n")
    need(len(draft["order_conditions"])==2,"order_conditions")
    first,second = draft["order_conditions"]
    need(first==second[::-1] and first!=second,"order_conditions")
    levels = []
    measured = []
    for f in draft["factors"]:
        need(f["kind"] in ("manipulated","measured"),"factor kind")
        ids = [l["id"] for l in f["levels"] if l["element"]==f["node"] and l["operation"]]
        need(len(ids)==len(f["levels"]),"operation")
        levels.append(ids)
        if f["kind"]=="manipulated":
            measured.append(ids)
    crossed = ["-".join(p) for p in product(*levels)]
    remaining = set(crossed)-set(draft["removed"])
    missing = []
    for contrast in draft["planned_contrasts"]:
        need(contrast["failure"] and contrast["elements"],"failure criterion")
        need(all(type(v) is int and abs(v)<=1 for v in contrast["weights"].values()),"contrast integer")
        used = {k for k,v in contrast["weights"].items() if v}
        need(used <= set(crossed) and sum(contrast["weights"].values())==0,"weights")
        if not used <= remaining:
            missing.append(contrast["id"])
    need(len(crossed)==4 and missing, "T05 factorial")
    rule = draft["rule"]
    need(rule["on_missing"]=="undetermined" and rule["text"],"judgment_rule")
    timing,initial = {},{}
    for name,events in s["events"].items():
        covered, frozen, seen, linked = False, None, [], set()
        for action in events:
            if action=="coverage_started":
                need(not seen and frozen is None,"coverage order")
                covered = True
            elif action=="set":
                need(frozen is None,"duplicate set")
                frozen = seen.copy()
            elif action=="link":
                need(frozen is not None and seen,"link order")
                linked.add(seen[-1])
            else:
                view = s["views"][action]
                need(view["surface"] in ("tree","coefficient"),"surface")
                seen.append(view["spec"])
        need(frozen is not None and seen and (not covered or events[-1]=="link"),"events "+name)
        initial[name] = "before" if covered else "unknown"
        for spec in frozen:
            if spec is None:
                initial[name] = "unknown"
                continue
            report = runs[spec][2]["formula"]
            if set(draft["columns"]) & (replay.columns_for(report["terms"]) | {report["outcome"]}):
                initial[name] = "after"
                break
        timing[name] = "after" if draft["edges"] and linked.intersection(frozen) else initial[name]
    need(set(initial.values())=={"before","after","unknown"} and
         any(initial[k]=="unknown" and v=="after" for k,v in timing.items()),"timing coverage")
    return dict(initial_timing=initial,views=s["views"],
                start_text={k:v["original"] for k,v in s["starts"].items() if "original" in v},
                start_sources=s["starts"]["literature"]["sources"],
                direction_sha256=canonical(d),requests=list(map(canonical,s["searches"])),
                suggestions=list(map(canonical,s["candidates"])), design_sha256=canonical(draft),
                displayed=s["display_n"],refused_n=s["assistant_n"],
                snapshots=[canonical(s["preview"][k]) for k in ("before","after")],
                starts=starts,direction=direction,autonomy=autonomy,candidates=list(groups.values()),clues=clues,
                search=[search(q,s["disciplines"]) for q in s["searches"]],
                sample_n=draft["n"],assistant="rejected" if s["assistant_n"] is not None else "candidate",
                groups=dict(measured=["-".join(p) for p in product(*measured)],crossed=crossed),
                incomplete_factorial=len(remaining)<len(crossed),missing=missing,
                order="reviewed" if rule["discriminant"]=="pass" and rule["order_evidence"]=="sufficient"
                else "undetermined",timing=timing,
                preview="valid" if canonical(s["preview"]["before"])==canonical(s["preview"]["after"])
                else "preview_stale")


def records(path, key):
    with path.open(newline="") as f:
        data = list(csv.DictReader(f))
    grouped = {r[key]:r for r in data}
    need(len(grouped)==len(data) and all(grouped), path.name+" duplicate key")
    return grouped


def table(root, model, audit):
    candidates = audit["candidates"]
    need(audit["frame"]["key"]==candidates["key"] and audit["frame"]["file"]=="out/frame.csv",
         "frame key")
    sources = {s["id"]:s for s in audit["sources"]}
    for column,source in model["variables"].items():
        need(source["column"]==column and sources[source["source"]]["table"]==candidates["table"],
             "measurement source "+column)
    roster = model["products"]
    people = records(root/roster["table"],roster["key"])
    rows = records(root/candidates["table"],candidates["key"])
    selected = {k for k,p in people.items() if p[roster["lists"][model["base"]["products"]]["column"]]=="1"}
    required = model["samples"][model["base"]["sample"]]["require"]+[model["base"]["outcome"]]
    for r in rows.values():
        need(r[candidates["entity"]] in people and r["speed"] in ("0","1"),"candidate")
    valid = {k:r for k,r in rows.items() if r[candidates["entity"]] in selected and all(r[c] for c in required)}
    need(len(rows)>len(valid)>10, "eligibility")
    need(all(r["warmth"]==r["copy"] for r in valid.values()),"copy keyed values")
    for field,inside in [("inside",True),("outside",False)]:
        missing = [k for k,r in rows.items() if not r[field]]
        need(len(missing)==1 and (missing[0] in valid)==inside, field+" missing")
    shuffled = records(root/"data/shuffled.csv",audit["frame"]["key"])
    need(set(shuffled)==set(rows) and all(shuffled[k]["copy"]==r["copy"] for k,r in rows.items()),
         "shuffled copy")
    return valid,{k:v for k,v in shuffled.items() if k in valid}


def check_manifest(m,lineage,step,probe,spec):
    need(m["schema"]=="ariadne.baseline/v1" and m["study"]==lineage["study"]["question"],spec+" study")
    need(m["confirmation"]["by"]=="synthetic-fixture",spec+" confirmation by")
    for f in m["files"]:
        path = Path(f["path"])
        need(not path.is_absolute() and ".." not in path.parts,spec+" path")
        role = {".csv":"input",".py":"script",".json":"support"}[path.suffix]
        need(f["role"]==role and (role!="input" or f["rows"]=={"format":"csv"}),f["path"]+" role")
    outputs = {"out/"+n for n in ("membership.csv","units.csv","frame.csv","model.json","sample.csv")}
    need(step["role"]=="original" and step["stdout"]==m["extract"]["block"]["file"] and
         set(step["outputs"])==outputs, spec+" outputs")
    need(type(step["timeout_seconds"]) is type(probe["timeout_seconds"]) is int
         and min(step["timeout_seconds"],probe["timeout_seconds"])>0,spec+" timeout")
    ref = m["reference"]
    need(ref["kind"]=="output" and ref["values"] is None and ref["image"] is None and
         ref["files"]=={step["stdout"]:"reference/"+spec+".txt"} and
         ref["sample_file"]=="reference/"+spec+".csv", spec+" reference")


def ols(rows, terms, target):
    # Gauss-Jordan on augmented normal equations, independent of the script's QR.
    design = [[1]+[math.prod(int(r[f]) for f in t.split(":")) for t in terms] for r in rows]
    y = [int(r["resp"]) for r in rows]
    k, n = len(terms)+1,len(y)
    cross = [[sum(x[i]*x[j] for x in design) for j in range(k)] +
             [int(i==j) for j in range(k)] + [sum(x[i]*v for x,v in zip(design,y))] for i in range(k)]
    for i in range(k):
        best = max(range(i,k),key=lambda j:abs(cross[j][i]))
        cross[i],cross[best] = cross[best],cross[i]
        cross[i] = [v/cross[i][i] for v in cross[i]]
        for j in range(k):
            if j!=i:
                cross[j] = [a-cross[j][i]*b for a,b in zip(cross[j],cross[i])]
    ss = sum((v-sum(c[-1]*t for t,c in zip(x,cross)))**2 for x,v in zip(design,y))
    idx = terms.index(target)+1
    return cross[idx][-1],math.sqrt(ss/(n-k)*cross[idx][k+idx]),n-k


def check_report(report,setting,target,valid,version):
    b,se,df = ols(list(valid.values()),setting["terms"],target)
    expected = dict(schema="ariadne.model-report/v1",term=target,
                    engine=dict(name=setting["engine"],version=version,algorithm="modified_gram_schmidt",
                                precision="double",missing="listwise",defaults=dict(interval="normal")),
                    formula={k:setting[k] for k in ("outcome","terms","fixed_effects")},
                    weights=setting["weights"],sample=setting["sample"],products=setting["products"],n=len(valid),
                    inference=dict(**setting["inference"],groups=None,df=df,level=.95,estimate=b,se=se,
                                   ci=[b-1.96*se,b+1.96*se],conditions=["合成常態近似 iid"]))
    equal(report,expected,"out/model.json")
    return b,se


def manifests(root, data, reports, valid):
    model = data["model"]
    result = {}
    limits = set()
    for spec, setting in model["flags"]["--spec"].items():
        path = spec+".manifest"
        m = data[path]
        need(m["synthetic"] is True and not m.get("derivation"),path+" synthetic")
        confirm = canonical({k:m[k] for k in ("target","spec","tolerance","extract")})
        need(m["confirmation"]["digest"]==confirm, path+" confirmation")
        ref = m["reference"]
        stage = model["stage"]
        step = m["steps"][stage["step"]]
        argv = step["pipeline"][stage["stage"]]
        need(argv[2:]==["--spec",spec], path+" --spec")
        equal(ref["commands"],{step["name"]:{k:step[k] for k in ("workdir","pipeline")}},path+" commands")
        equal(ref["spec"],m["spec"],path+" spec")
        equal(ref["file_sha256"],{f["path"]:f["sha256"] for f in m["files"]},path+" file_sha256")
        need(all(type(x) is int for x in stage.values()),"integer stage")
        probe, = m["env_probes"]
        eng = model["engines"][model["base"]["engine"]]
        need(probe["name"]==eng["probe"] and probe["argv"]==eng["argv"] and
             re.fullmatch(eng["version"], ref["env"][probe["name"]]), path+" probe")
        lineage, = [data[f["path"][:-5]] for f in m["files"] if f["path"].endswith(".lineage.json")]
        equal(lineage["coefficient"],m["target"],path+" target")
        formula = dict(outcome=model["base"]["outcome"], terms=setting["terms"],
                       fixed_effects=model["base"]["fixed_effects"])
        check_manifest(m,lineage,step,probe,spec)
        limits.add((step["timeout_seconds"],probe["timeout_seconds"]))
        report = reports[spec] if reports else read(root/"reference"/(spec+".json"))
        equal(report["formula"],formula,spec+" report formula")
        version = ref["env"][probe["name"]]
        b,se = check_report(report,dict(model["base"],**setting),m["target"]["term"],valid,version)
        text = (root/ref["files"][step["stdout"]]).read_text().splitlines()
        term,point,error = text[2].split()
        equal([text[0],text[1],term,float(point),float(error),text[3:]],
              ["N= "+str(len(valid)),"term estimate se",m["target"]["term"],b,se,["END MODEL"]],spec+" reference")
        result[spec] = (m["target"]["term"],lineage["theory"],report)
    need(len(limits)==1,"inconsistent timeouts")
    return result


def compute(root, data, reports=None):
    for name in ("story","graph","literature"):
        need(data[name]["synthetic"] is True, name+" synthetic")
    model, lever = data["model"],data["levers"]["levers"][0]
    need(model["stage"]==dict(step=0,stage=0) and type(data["levers"]["stage"]) is int and
         data["levers"]["stage"]==model["stage"]["stage"],"stage")
    need(lever["kind"]=="model" and lever["flag"]=="--spec" and
         set(lever["values"])==set(model["flags"]["--spec"]), "model lever")
    valid,shuffled = table(root,model,data["audit"])
    lit = literature(root,data["literature"])
    runs = manifests(root,data,reports,valid)
    relations = {k:"theory" for k in data["literature"]["claims"]}
    relations[data["literature"]["stat"]["passage"]] = data["literature"]["survey_relation"]
    story_result = story(data["story"],lit["work"],runs,relations)
    result = replay.replay(data["graph"],model,lever,valid,shuffled,runs)
    equal(dict(literature=lit,story=story_result,synthetic=True,**result),data["expected"],"expected.json")
    for key,m in data.items():
        if key.endswith(".manifest"):
            for f in m["files"]:
                need(sha(root/f["path"])==f["sha256"], key+" "+f["path"]+" sha256")
            ref = m["reference"]
            need(set(records(root/ref["sample_file"],"unit"))==set(valid), key+" reference sample")
    return result


def documents(root):
    return {p.stem:read(p) for p in root.glob("[a-z]*.json")}


def main(root=ROOT):
    try:
        compute(root,documents(root))
    except (OSError, ValueError, KeyError, TypeError, IndexError, AttributeError, StopIteration,
            ZeroDivisionError, re.error) as exc:
        print("FAIL",exc,file=sys.stderr)
        return 1
    print("PASS synthetic P10 literature, search, graph, sample, Match, ToProposal, drafts")
    return 0


if __name__=="__main__":
    sys.exit(main())
