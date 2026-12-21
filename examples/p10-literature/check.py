"""Reconstruct synthetic P10 results from the source files, scripts and declarations."""
import csv
from decimal import Decimal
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
from numbers_check import matches, whole_span
import replay
import premises
import contracts
from contracts import need

EPS = 1e-9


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
    if isinstance(wanted,float) and re.fullmatch(
            r"out/model\.json\.inference\.(?:estimate|se|level|ci\[[01]\])|(?:out/estimate\.txt|\w+ reference)\[[34]\]",path):
        need(type(actual) in (int,float) and math.isclose(actual,wanted,rel_tol=0,abs_tol=EPS), path)
        return
    need(type(actual) is type(wanted), path+" type")
    if isinstance(actual, dict):
        need(actual.keys()==wanted.keys(), path+" keys "+str(sorted(actual.keys() ^ wanted.keys())))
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


def passage_impact(doc, source, positions):
    # Each source id denotes a single edition. Resolve locations before following aliases.
    checks = doc["quotes"]
    affected = {name for name,q in checks.items()
                if q["source"]==source and (q["page"],q["paragraph"]) in positions}
    states, hints = {}, []
    for k,claim in doc["claims"].items():
        support = set(claim["support"])
        need(support and support.union(claim["background"])<=checks.keys(),k+" references")
        states[k] = ("unchanged" if support.isdisjoint(affected) else
                     "partly_affected" if support-affected else "needs_review")
        if affected.intersection(claim["background"]):
            hints.append(k)
    reverse = {}
    uses = doc["uses"]
    for user,refs in uses.items():
        need(refs and set(refs)<=checks.keys()|states.keys()|uses.keys(),"impact reference "+user)
        for ref in refs:
            reverse.setdefault(ref,set()).add(user)
    direct = set().union(*(reverse.get(k,set()) for k in affected))
    todo = list(affected)+[k for k,v in states.items() if v!="unchanged"]
    reached = set()
    while todo:
        ref = todo.pop()
        if ref not in reached:
            reached.add(ref)
            todo.extend(reverse.get(ref,()))
    return dict(passages=sorted(affected),status=states,hints=hints,direct=sorted(direct),
                indirect=sorted((reached & uses.keys())-direct),impact=sorted(reached))


def retainable(doc, claim, changes):
    return set(doc["claims"][claim]["support"]).difference(*(c["passages"] for c in changes))


def literature(root, doc):
    sources = doc["sources"]
    pages, tables, joins = {}, {}, {}
    for sid, s in sources.items():
        path = root/s["path"]
        need(path.parent.resolve()==(root/"sources").resolve() and path.stem==sid and path.is_file(), sid+" file")
        need(s["edition"] in ("published","preprint","correction","other") and contracts.nonempty(s["data_id"]),
             sid+" edition/data_id")
        pages[sid], tables[sid] = parse(path)
        joins[sid] = set()
    changed = {}
    for link in doc["links"]:
        need(len(link)==3 and link[0] in sources and link[2] in sources,"source links")
        a, kind, b = link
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
    need(len({s["data_id"] for s in sources.values()})==len(set(work.values())),"source data components")
    checks, paragraphs = {}, {}
    for k,p in doc["quotes"].items():
        need(p["source"] in pages,k+" quote source")
        lines = pages[p["source"]]
        need(type(p["page"]) is int and p["page"]==1 and type(p["paragraph"]) is int
             and p["paragraph"]>=1, k+" page/paragraph")
        if not lines:
            lines = p["corrected"]["text"].splitlines()
            need(len(lines)==1 and lines[0]==p["quote"],"scan quote_mismatch")
        else:
            need(p["corrected"] is None,k+" corrected")
        need(p["paragraph"]<=len(lines) and len(p["span"])==2,k+" paragraph/span")
        line = lines[p["paragraph"]-1]
        i,j = p["span"]
        need(type(i) is type(j) is int and 0 <= i < j <= len(line) and j-i <= 300
             and line[i:j]==p["quote"], k+" quote_mismatch")
        need(whole_span(line,p["span"]), "literature.json quotes."+k+".span incomplete numeric token")
        paragraphs[k] = line
        checks[k] = "ok"
    stat = doc["stat"]
    need(stat.get("interval") and stat.get("interval_span"),"survey interval")
    need(stat["passage"] in checks,"stat passage")
    survey = doc["claims"]["survey"]
    need(survey["relation"]=="association" and stat["passage"] in survey["support"],
         "literature.json claims.survey support "+stat["passage"]+" survey association")
    quote = doc["quotes"][stat["passage"]]
    need(stat["kind"]=="corr" and matches(paragraphs[stat["passage"]],stat,quote["span"]),
         "literature.json stat.value_span/interval_span survey value_mismatch")
    cell = doc["cell"]
    row, col = cell["row"],cell["col"]
    need(all(type(cell[k]) is int and cell[k]>0 for k in ("row","col","table")), "table integer")
    need(cell["table"]<=len(tables[quote["source"]]),"table index")
    grid = tables[quote["source"]][cell["table"]-1]
    need(row<len(grid) and all(col<len(r) for r in grid),"table row/col")
    need(grid[row][0]==cell["row_header"], "table row_header")
    need(grid[0][col]==cell["col_header"] and grid[row][col]==cell["text"]==stat["value"], "table cell")
    need(len({r[0] for r in grid[1:] if r[col]==cell["text"]})>=2,"duplicate values")
    changes = []
    corrections = doc["corrections"]
    need(len(corrections)==2, "correction and withdrawal")
    for i,c in enumerate(corrections):
        need(c.get("source") in sources and c.get("reason"), "correction source/reason")
        if i==0:
            new = c.get("by_diff")
            need(new in changed and [new,"corrects",c["source"]] in doc["links"],"coefficient correction")
            positions = {(1,n) for n in changed[new]}
            coef = doc["quotes"]["coef"]
            need(coef["source"]==c["source"] and positions=={(coef["page"],coef["paragraph"])},
                 "coefficient passage")
            n = doc["quotes"]["coef"]["paragraph"]-1
            values = []
            for sid in (c["source"],new):
                found = re.fullmatch(r"Delay coefficient ([+−-]?\d+\.\d+)[.!]*",pages[sid][n])
                need(found,"coefficient number")
                values.append(Decimal(found[1].replace("−","-")))
            need(values[0]!=values[1],"coefficient unchanged")
        else:
            q = doc["quotes"]["scale"]
            need(c.get("status")=="retracted" and c.get("passages")==["scale"]
                 and c["source"]==q["source"] and "by_diff" not in c,"withdraw scale")
            line = pages[c["source"]][q["paragraph"]-1]
            need(line.startswith("Response scale:") and
                 hashlib.sha256(line.encode()).hexdigest()==c.get("passage_sha256"),"withdraw scale identity")
            positions = {(q["page"],q["paragraph"])}
        changes.append(passage_impact(doc,c["source"],positions))
    opened = [i for i,c in enumerate(changes,1) if c["status"]["mixed"]!="unchanged"]
    available = retainable(doc,"mixed",changes)
    for review in doc["reviews"]:
        need(len(review["settles"])==1,"settles individually")
        seq = review["settles"][0]
        need(type(seq) is int and opened and seq==opened.pop(0),"settles order")
        keep = set(review["keep"])
        need(keep and keep<=available,"literature.json reviews.keep affected")
        changes[seq-1].update(unsettled=len(opened),kept=sorted(keep))
    need(not opened and all("kept" in c for c in changes),"unsettled reviews")
    interview = doc["interview"]
    need(interview["form"]=="universal" and interview["refutes"].startswith("所有") and
         interview["inference_scope"] and not interview["statistics"],"interview share")
    result = dict(articles=len(pages), independent=len(set(work.values())), work=work, changed=changed,
                  quotes=checks, scan="none" if not pages["s7"] else "text", statistic="ok",
                  cell_verified=True, causal="待檢驗" if doc["claims"]["survey"]["relation"]=="association" else "unknown",
                  prevalence=bool(interview["statistics"]), changes=changes, manuscripts=[])
    need(result["articles"]==8,"eight articles")
    need("s1" in changed and "s4" in changed and len(changed["s1"])==2 and len(changed["s4"])==1 and pages["s1"]
         and not pages["s7"] and "同時" in "".join(pages["s8"]), "versions/scan/order")
    for sid,s in sources.items():
        need(sha(root/s["path"])==s["sha256"], sid+" source sha256")
    return result


def utc(s):
    need(type(s) is str and re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z",s), "UTC "+str(s))
    try:
        return datetime.strptime(s,"%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)
    except ValueError:
        need(False,"UTC date "+s)


def search(q, allowed):
    sent = utc(q["request"])
    need(type(q["lost"]) is bool and q["lookup"] in ("supported","unsupported")
         and contracts.nonempty(q["query"]), "search query/lost/lookup")
    proof = q.get("verification")
    if q["discipline"] not in allowed.get(q["library"],[]):
        need(q["reply"] is None and not q["access"] and not proof and not q["lost"], "denied search sent")
        return "denied"
    if q["lost"] and q["lookup"]=="unsupported":
        need(q["reply"] is None and not q["access"] and not proof,"unsupported recovery")
        return "unverified"
    need(q["reply"] and utc(q["reply"]) >= sent, "reply precedes request")
    labels = dict(full="全文",abstract="僅摘要",none="未取得")
    need(set(q["access"]) <= labels.keys(), "search access")
    if q["lost"]:
        need(proof and proof["client_token"]==q["id"] and proof["state"]=="found" and
             utc(proof["at"])==utc(q["reply"]) and q["access"],"lookup request evidence")
        return "recovered"
    need(proof is None,"unexpected lookup")
    return [labels[a] for a in q["access"]] or "not_found"


def submission(people, by, patch, basis):
    need(by in people and people[by]["participates"] is True,"submission identity")
    researcher = people[by]["role"]=="researcher"
    need(set(patch)<={"n","discriminant","order_evidence"},"submission fields")
    n = patch.get("n")
    if n is not None:
        need(type(n) is int and n>0,"sample.n integer")
        if not researcher:
            return "sample.n"
        if not basis:
            return "basis"
    for field, default, values in (("discriminant","untested",("pass","fail")),
                                    ("order_evidence","unreviewed",("sufficient","insufficient"))):
        decision = patch.get(field,default)
        if decision != default:
            need(decision in values,"judgment "+field)
            if not researcher:
                return field
            if not basis:
                return "basis"


def drafts(s, nodes, edges):
    draft = s["draft"]
    need(draft["by"] in s["people"] and s["people"][draft["by"]]["role"]=="assistant","draft assistant")
    rule = draft["rule"]
    need(rule["on_missing"]=="undetermined" and contracts.nonempty(rule["text"]),"judgment_rule")
    why = submission(s["people"],draft["by"],dict(n=draft["n"],discriminant=rule["discriminant"],
                     order_evidence=rule["order_evidence"]),[])
    need(not why,"assistant draft "+str(why))
    need(type(s["display_n"]) is int and s["display_n"]>0,"display n")
    refusals = []
    for request in s["submissions"]:
        patch = request["patch"]
        need(len(patch)==1 and patch.get("n",s["display_n"])==s["display_n"],"sample.n from display")
        basis = request.get("basis",[])
        # No researcher decisions are registered in this scenario.
        need(not basis,"unresolved basis")
        refusals.append(submission(s["people"],request["by"],patch,basis))
    need(all(p["patch"].get("discriminant","pass")=="pass" and
             p["patch"].get("order_evidence","sufficient")=="sufficient" for p in s["submissions"]),
         "submission pass/sufficient")
    need(set(refusals)=={"sample.n","discriminant","order_evidence","basis"},"submission rejections")
    need(len(draft["order_conditions"])==2,"order_conditions")
    first,second = draft["order_conditions"]
    need(first==second[::-1] and first!=second and set(first)=={"warmth","ability"}<=nodes,"order_conditions")
    need(draft["edges"] and set(draft["edges"])<=edges.keys(),"draft edges")
    factors = {f["node"]:f for f in draft["factors"]}
    need(set(factors)==set(draft["columns"])=={"speed","urgency"}<=nodes and
         len(factors)==len(draft["factors"]),"draft columns")
    need(factors["speed"]["kind"]=="manipulated" and factors["urgency"]["kind"]=="measured",
         "T05 initial factors")
    tests = draft["planned_contrasts"]
    removed = set()
    versions = []
    for op in [None]+s["draft_edits"]:
        if op and "node" in op:
            node = op["node"]
            need(node in factors and factors[node]["kind"]=="measured" and op["kind"]=="manipulated",
                 "draft conversion")
            factors[node] = op
            tests = op["planned_contrasts"]
        elif op is not None:
            need("remove_group" in op and op["remove_group"] in versions[-1]["groups"],"draft remove_group")
            removed.add(op["remove_group"])
        levels = []
        for key,f in factors.items():
            if f["kind"]=="measured":
                need(not f["levels"],"measured levels")
                continue
            operations = [" ".join(v["operation"].split()) for v in f["levels"]]
            need(all(operations) and len(set(operations))==len(operations),
                 "story.json "+key+" levels.operation must be nonempty and distinct")
            ids = [v["id"] for v in f["levels"] if v["element"]==key]
            need(f["kind"]=="manipulated" and len(ids)==len(set(ids))==len(f["levels"]) and ids,"factor operation")
            levels.append(ids)
        cells = ["-".join(x) for x in product(*levels)]
        missing = []
        for c in tests:
            need(contracts.nonempty(c["failure"]),"failure criterion")
            need(c["elements"] and all(e in edges and (e in draft["edges"] or
                 edges[e]["to"] in draft["edges"]) for e in c["elements"]),"contrast element")
            weights = c["weights"]
            need(set(weights)<=set(cells) and all(type(w) is int and abs(w)<=1 for w in weights.values())
                 and sum(weights.values())==0 and any(weights.values()),"contrast weights")
            if any(weights.get(k) for k in removed):
                missing.append(c["id"])
        need(tests and len({t["id"] for t in tests if contracts.nonempty(t["id"])})==len(tests),"planned contrasts")
        versions.append(dict(groups=[c for c in cells if c not in removed],missing=missing,
                             incomplete_factorial=bool(removed)))
    need([len(v["groups"]) for v in versions]==[2,4,3] and versions[-1]["missing"],"T05 factorial conversion")
    return versions,refusals


def exposure(s, runs):
    draft = s["draft"]
    catalog = s["runs"]
    need(all(v is None or v in runs for v in catalog.values()),"run identity")
    initial, timing = {}, {}
    for name,events in s["events"].items():
        covered, frozen, seen, linked = False, None, [], set()
        for action in events:
            if action=="coverage_started":
                need(not covered and not seen and frozen is None,"coverage order")
                covered = True
            elif action=="set":
                need(frozen is None,"duplicate set")
                frozen = seen.copy()
            elif isinstance(action,dict):
                need(frozen is not None and any(r==action.get("run") for r,_ in seen)
                     and action.get("edge") in draft["edges"], "link order/run/edge")
                linked.add(action["run"])
            else:
                need(action in s["views"],"view surface")
                view = s["views"][action]
                run = view["run"]
                need(run in catalog,"view run")
                spec = catalog[run]
                surface = view["surface"]
                need((surface=="tree" and view["object"]=="run") or
                     (surface=="coefficient" and spec and view["object"]==runs[spec][0]),"surface object")
                seen.append((run,surface))
        need(frozen is not None,"events "+name)
        unknown, relevant = not covered, False
        for run,surface in frozen:
            spec = catalog[run]
            if spec is None:
                unknown = True
            else:
                formula = runs[spec][2]["formula"]
                if set(draft["columns"]) & (replay.columns_for(formula["terms"]) | {formula["outcome"]}):
                    relevant = True
        initial[name] = "after" if relevant else "unknown" if unknown else "before"
        timing[name] = "after" if any(r in linked for r,_ in frozen) else initial[name]
    return initial,timing


def preview(p, draft, edges):
    need(p.get("model")==draft["model"] and p.get("element") in edges,"preview model element")
    need(set(p["before"]+p["added"])<={draft["id"]},"preview references")
    affected = p["element"] in draft["edges"] and draft["id"] in set(p["added"])-set(p["before"])
    return "preview_stale" if affected else "valid"


def group_candidates(candidates, aliases, claims, edges, nodes, times, evidence):
    groups, clues = {}, {}
    for i,c in enumerate(candidates):
        fields = ("theory","indicator","competitor","test","draft","opposite")
        need(c.get("claim") in claims,"candidate claim")
        claim = claims[c["claim"]]
        need(claim["support"] and all(k in evidence for k in claim["support"]),"candidate support")
        need(c.get("edge") in edges and edges[c["edge"]]["kind"]!="moderation","candidate edge")
        node = aliases.get(c["node"],c["node"])
        need(node in nodes and c["indicator"]==node and type(c["time"]) is int and
             c["expected"] in ("+","-") and c["draft"] in ("measured","manipulated"),"candidate node/time")
        need(c["time"]==times[node],"candidate time")
        if all(evidence[k]=="association" for k in claim["support"]):
            clues[str(i)] = "association_only"
        elif not all(contracts.nonempty(c.get(k)) for k in fields):
            clues[str(i)] = "missing_fields"
        elif claim["relation"]=="association":
            clues[str(i)] = "association_only"
        else:
            groups.setdefault((node,c["edge"],c["expected"]),[]).append(i)
    return list(groups.values()), clues


def story(s, lit, runs, claims, times, evidence):
    starts = {k:bool(v.get("original") or v.get("sources")) for k,v in s["starts"].items()}
    obs = s["starts"]["phenomenon"]
    need(not s["starts"]["empty"] and all(v is None for v in s["starts"]["question"]["question"].values()),
         "empty/question")
    need(obs["scene"] is None and not obs["falsifiers"], "observation note")
    need(len(set(s["starts"]["literature"]["sources"]))>=2 and set(s["starts"]["literature"]["sources"])<=lit.keys(),
         "start literature")
    d = s["direction"]
    need(d["scene"] and d["falsifiers"] and d["stop_when"],"direction complete")
    need(d["next_test"] in d["predictions"],"next_test")
    preds = d["predictions"][d["next_test"]]
    need(len(preds)==len(d["explanations"]) and not d["evidence"],"predictions without evidence")
    distinguishes = "?" not in preds and len(set(preds))>1
    direction = dict(distinguishes=distinguishes,supported=[],both=not d["evidence"])
    autonomy = "measured" if "自主感" in d["measured"] else "pending"
    need("代選紀錄" in d["measured"] and autonomy=="pending","autonomy measurement")
    need(set(preds)=={"+","-"},"opposite predictions")
    need(all(contracts.nonempty(v["original"]) for v in s["starts"].values() if "original" in v)
         and all(contracts.nonempty(text) for text in d["explanations"]+d["falsifiers"])
         and len(set(d["explanations"]))==len(preds),"start or direction wording")
    need(all(type(actor["participates"]) is bool for actor in s["people"].values()),"participates boolean")
    author = s["people"].get(s["setter"])
    need(author and author["role"]=="researcher" and author["participates"],"researcher ineligible")
    draft = s["draft"]
    need(draft["model"] in runs,"draft model")
    theory = runs[draft["model"]][1]
    edges = {e["id"]:e for e in theory["edges"]}
    nodes = {n["id"] for n in theory["nodes"]}
    groups, clues = group_candidates(s["candidates"],s["aliases"],claims,edges,nodes,times,evidence)
    versions,refusals = drafts(s,nodes,edges)
    initial,timing = exposure(s,runs)
    status = preview(s["preview"],draft,edges)
    need(status=="preview_stale","preview reference unaffected")
    queries = s["searches"]
    need(len({q["id"] for q in queries if contracts.nonempty(q["id"])})==len(queries),"search request identity")
    outcomes = [search(q,s["libraries"]) for q in queries]
    for q,result in zip(queries,outcomes):
        if result=="recovered":
            need(any(x["library"]==q["library"] and x["discipline"]==q["discipline"] and
                     x["query"]==q["query"] and not x["lost"] and x["access"]==q["access"] for x in queries),
                 "lookup results for original query")
    need(all(any(good["query"]==q["query"] and good["discipline"] in
                     s["libraries"].get(good["library"],[]) and not good["lost"] and good["access"]
                     for good in queries) for q,outcome in zip(queries,outcomes)
             if outcome in ("denied","unverified")),"search query control")
    need(any(q["library"] in s["libraries"] and q["discipline"] not in s["libraries"][q["library"]]
             for q in queries) and any(q["library"] not in s["libraries"] and
             any(q["discipline"] in ds for ds in s["libraries"].values()) for q in queries),
         "denied library and discipline controls")
    need(all(x in outcomes for x in ("recovered","unverified","not_found","denied"))
         and any(isinstance(x,list) and set(x)=={"全文","僅摘要","未取得"} for x in outcomes),"search coverage")
    return dict(initial_timing=initial,starts=starts,direction=direction,autonomy=autonomy,
                candidates=groups,clues=clues,search=outcomes,drafts=versions,
                rejections=refusals,order=rule_order(draft["rule"]),timing=timing,preview=status)


def rule_order(rule):
    return ("reviewed" if rule["discriminant"]=="pass" and rule["order_evidence"]=="sufficient"
            else "undetermined")


def records(path, key):
    label = path.parent.name+"/"+path.name
    with path.open(newline="") as f:
        reader = csv.reader(f,strict=True)
        try:
            header = next(reader,[])
            rows = list(reader)
        except csv.Error as exc:
            raise contracts.Invalid(f"{label} CSV row {reader.line_num} {exc}") from exc
        need(header and all(c.strip() for c in header),label+" empty header")
        need(len(set(header))==len(header),label+" duplicate column")
        data = []
        for n,row in enumerate(rows,2):
            need(len(row)==len(header),label+" width row "+str(n))
            data.append(dict(zip(header,row)))
    need(data and all(key in r for r in data),path.name+" key "+key)
    grouped = {r[key]:r for r in data}
    need(len(grouped)==len(data) and all(grouped), path.name+" duplicate key")
    return grouped


def table(root, model, audit):
    candidates = audit["candidates"]
    need(audit["frame"]["key"]==candidates["key"] and audit["frame"]["file"]=="out/frame.csv",
         "frame key")
    need(candidates["table"]=="data/panel.csv" and candidates["key"]=="unit" and
         candidates["entity"]=="person","audit candidates")
    sources = {s["id"]:s for s in audit["sources"]}
    need(set(model["variables"])==set("speed urgency trust resp warmth ability intent copy linear inside outside".split()),
         "measurement columns")
    for column,source in model["variables"].items():
        need(source["source"] in sources and source["column"]==column and sources[source["source"]]["table"]==candidates["table"],
             "measurement source "+column)
    roster = model["products"]
    need(roster["table"]=="data/products.csv" and roster["key"]=="person","products table/key")
    people = records(root/roster["table"],roster["key"])
    rows = records(root/candidates["table"],candidates["key"])
    contracts.audit_rows(model,audit,rows,people)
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
        role = {".csv":"input",".py":"script",".json":"support"}.get(path.suffix)
        need(f["role"]==role and (role!="input" or f["rows"]=={"format":"csv"}),f["path"]+" role")
    need(step["workdir"]=="." and len(step["pipeline"])==1 and step["pipeline"][0][:2]==
         ["/usr/bin/python3","estimate.py"],spec+" pipeline")
    contracts.extraction(m,spec)
    outputs = {"out/"+n for n in ("membership.csv","units.csv","frame.csv","model.json","sample.csv")}
    need(step["role"]=="original" and step["stdout"]==m["extract"]["block"]["file"] and
         len(step["outputs"])==len(outputs) and set(step["outputs"])==outputs, spec+".manifest.json steps.outputs unique")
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
    contracts.require_ols(setting)
    b,se,df = ols(list(valid.values()),setting["terms"],target)
    expected = dict(schema="ariadne.model-report/v1",term=target,
                    engine=dict(name=setting["engine"],version=version,algorithm="modified_gram_schmidt",
                                precision="double",missing="listwise",defaults=dict(interval="normal")),
                    formula=dict(outcome=setting["outcome"],terms=setting["terms"],fixed_effects=[]),
                    weights=None,sample="original",products="original",n=len(valid),
                    inference=dict(se_type="iid",cluster=None,groups=None,df=df,level=.95,estimate=b,se=se,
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
        need(len(m["steps"])==1 and len(m["env_probes"])==1,spec+" steps/probes")
        need(m["steps"][0]["name"]==data["levers"]["step"],"levers.step")
        name = ("t05" if spec=="full" else spec)+".lineage.json"
        paths = {f["path"] for f in m["files"]}
        need(len(paths)==len(m["files"]) and paths=={"data/panel.csv","data/products.csv","data/shuffled.csv",
             "estimate.py","audit.json","model.json","levers.json",name},spec+" manifest files/lineage")
        confirm = canonical({k:m[k] for k in ("target","spec","tolerance","extract")})
        need(m["confirmation"]["digest"]==confirm, path+" confirmation")
        ref = m["reference"]
        stage = model["stage"]
        step = m["steps"][stage["step"]]
        need(step["pipeline"],spec+" pipeline")
        argv = step["pipeline"][stage["stage"]]
        need(argv[2:]==["--spec",spec], path+" --spec")
        equal(ref["commands"],{step["name"]:{k:step[k] for k in ("workdir","pipeline")}},path+" commands")
        equal(ref["spec"],m["spec"],path+" spec")
        outcome, separator, terms = m["spec"]["model"].partition("~")
        need(separator and outcome.strip()==model["base"]["outcome"] and
             sorted(t.strip() for t in terms.split("+"))==sorted(setting["terms"]),path+" spec model")
        need(m["spec"]["sample"]==model["base"]["sample"] and
             m["spec"]["parameters"]=="合成 "+model["base"]["inference"]["se_type"],path+" spec settings")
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
        contracts.lineage(lineage,m,name,setting["terms"])
        premises.fit_flow(lineage,name)
        limits.add((step["timeout_seconds"],probe["timeout_seconds"]))
        report = reports[spec] if reports else read(root/"reference"/(spec+".json"))
        equal(report["formula"],formula,spec+" report formula")
        version = ref["env"][probe["name"]]
        b,se = check_report(report,dict(model["base"],**setting),m["target"]["term"],valid,version)
        text = (root/ref["files"][step["stdout"]]).read_text().splitlines()
        need(len(text)==4 and len(text[2].split())==3,spec+" estimate text")
        term,point,error = text[2].split()
        need(all(re.fullmatch(r"[+\-0-9.eE]+",x) for x in (point,error)),spec+" estimate values")
        equal([text[0],text[1],term,float(point),float(error),text[3:]],
              ["N= "+str(len(valid)),"term estimate se",m["target"]["term"],b,se,["END MODEL"]],spec+" reference")
        measures = {}
        tables = {s["id"]:s["table"] for s in data["audit"]["sources"]}
        for factor,binding in data["graph"]["measurements"].items():
            source = model["variables"].get(factor)
            need(source and binding["source"] in tables,"measurement source "+factor)
            table_name = tables[source["source"]]
            measures[factor] = (binding["source"]==source["source"] and binding["column"]==source["column"]
                                and binding["table"]==table_name and
                                binding["file_sha256"]==sha(root/table_name))
        result[spec] = (m["target"]["term"],lineage["theory"],report,measures)
    need(len(limits)==1,"inconsistent timeouts")
    return result


def derive(root, data, reports=None):
    premises.validate(data)
    for name in ("story","graph","literature"):
        need(data[name]["synthetic"] is True, name+" synthetic")
    model = data["model"]
    lever = contracts.declarations(model,data["audit"],data["levers"])
    need(model["base"]["outcome"] in model["variables"],"model outcome")
    primary = data["t05.lineage"]
    for key in ("reduced.lineage","missing.lineage"):
        other = data[key]
        for field in ("branch","rules","levels"):
            equal(other[field],primary[field],key+" "+field)
        for section in ("theory","flow"):
            for group in ("nodes","edges"):
                # Same T05 graph and pipeline identities, except for the removed moderator.
                def labels(doc):
                    return {e["id"]:e.get("label") for e in doc[section][group]
                            if e["id"]!="w-trust" or key!="reduced.lineage" or section!="theory"}
                equal(labels(other),labels(primary),key+" "+section+" "+group)
    need(model["stage"]==dict(step=0,stage=0) and type(data["levers"]["stage"]) is int and
         data["levers"]["stage"]==model["stage"]["stage"],"stage")
    need(lever["kind"]=="model" and lever["flag"]=="--spec" and
         set(lever["values"])==set(model["flags"]["--spec"]), "model lever")
    valid,shuffled = table(root,model,data["audit"])
    lit = literature(root,data["literature"])
    runs = manifests(root,data,reports,valid)
    claims = data["literature"]["claims"]
    evidence = premises.support_types(data["literature"])
    premises.candidates(data["story"],claims)
    need(all(c["relation"] in ("theoretical","causal","association","definition","descriptive") for c in claims.values()),
         "claim relation")
    story_result = story(data["story"],lit["work"],runs,claims,data["graph"]["time"],evidence)
    premises.verdicts(story_result)
    result = replay.replay(data["graph"],model,lever,valid,shuffled,runs)

    for key,m in data.items():
        if key.endswith(".manifest"):
            for f in m["files"]:
                need(sha(root/f["path"])==f["sha256"], key+" "+f["path"]+" sha256")
            ref = m["reference"]
            need(set(records(root/ref["sample_file"],"unit"))==set(valid), key+" reference sample")
    return dict(literature=lit,story=story_result,synthetic=True,**result)


def compute(root,data,reports=None):
    result = derive(root,data,reports)
    equal(result,data["expected"],"expected.json")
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
