"""Rebuild only the synthetic fixture. No network or timestamps."""
import csv
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT))
PYTHON = "/usr/bin/python3"
TARGET = "speed:urgency"


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def save(path, value):
    p = ROOT/path
    p.parent.mkdir(parents=True, exist_ok=True)
    if isinstance(value, list) and p.suffix == ".csv":
        with p.open("w", newline="") as f:
            w = csv.DictWriter(f, value[0].keys(), lineterminator="\n")
            w.writeheader()
            w.writerows(value)
    elif isinstance(value, bytes):
        p.write_bytes(value)
    else:
        p.write_text(json.dumps(value, ensure_ascii=False, indent=2, allow_nan=False)+"\n")


def data():
    rows, people = [], []
    for i in range(36):
        person = "p%02d" % i
        speed, urgency = i % 2, i//2 % 2
        trust = (i*7+i//3)%9+1
        resp = 5+2*speed+speed*urgency+trust+(i*i+3*i)%7
        warmth = (3*i+i//4)%11
        ability = (i*i+2*i+1)%13
        rows.append(dict(unit=person+"-01", person=person, month="2026-01", record="r"+person,
                         text="合成回信"+person, seq=i+1, speed=speed, urgency=urgency, trust=trust,
                         resp=resp, warmth=warmth, ability=ability, intent=resp+warmth+ability+i%5,
                         copy=warmth, linear=20-2*warmth, inside="" if i == 4 else i%7,
                         outside="" if i == 35 else i%5))
        people.append(dict(person=person, included=int(i < 34), score=36-i))
    save("data/panel.csv", rows)
    save("data/products.csv", people)
    save("data/shuffled.csv", [dict(unit=r["unit"], copy=r["copy"]) for r in rows[::-1]])
    return rows, people


def declarations(rows, people):
    terms = ["speed", "urgency", TARGET, "trust", "speed:trust"]
    variants = {"full":terms, "reduced":terms[:3], "missing":[t for t in terms if t != "trust"]}
    probe = [PYTHON, "-c", "import sys; print(sys.version.split()[0])"]
    settings = dict(outcome="resp", terms=terms, fixed_effects=[], weights=None, sample="original",
                    inference=dict(se_type="iid", cluster=None), engine="python", products="original")
    model = dict(schema="ariadne.model-decl/v1", output="out/model.json", stage=dict(step=0, stage=0),
                 base=settings, flags={"--spec":{k:dict(terms=v) for k, v in variants.items()}},
                 engines=dict(python=dict(probe="python_version", argv=probe,
                                          version=r"^([0-9]+\.[0-9]+\.[0-9]+)$", files=["estimate.py"])),
                 products=dict(table="data/products.csv", key="person",
                               lists=dict(original=dict(column="included"), reselect=dict(rank_by="score", top=30))),
                 variables={k:dict(source="panel", column=k) for k in list(rows[0])[6:]},
                 samples=dict(original=dict(require=[])))
    save("model.json", model)
    save("audit.json", dict(schema="ariadne.audit/v1",
         time=dict(column="month", format="YYYY-MM", range=["2026-01", "2026-01"]),
         candidates=dict(table="data/panel.csv", key="unit", entity="person", time="month"),
         sources=[dict(id="panel", table="data/panel.csv", key=["person", "month"])],
         frame=dict(file="out/frame.csv", key="unit")))
    save("levers.json", dict(schema="ariadne.levers/v1", study="p10-literature", step="estimate",
         stage=0, gap_exit=3, preview=dict(append=["--preview"], outputs=["out/membership.csv",
         "out/units.csv", "out/sample.csv"]), levers=[dict(id="spec", kind="model", flag="--spec",
         default="full", values={k:dict(argv=[k]) for k in variants})]))
    labels = dict(speed="回覆速度", resp="預期未來響應性", warmth="溫暖感", ability="能力感",
                  intent="錄用意願", urgency="招聘緊迫性", trust="信任感")
    nodes = [dict(id=k, label=v, kind="moderator" if k in ("urgency", "trust") else
                  "mediator" if k in ("resp", "warmth", "ability") else "construct") for k,v in labels.items()]
    edges = [{"id":a+"-"+b, "from":a, "to":b, "kind":"mediation", "term":a}
             for a,b in (("speed","resp"), ("resp","warmth"), ("resp","ability"),
                         ("warmth","intent"), ("ability","intent"))]
    edges.extend({"id":"w-"+k, "from":k, "to":"speed-resp", "kind":"moderation", "term":"speed:"+k}
                 for k in ("urgency","trust"))
    member = "kept reason_code reason weight in_numerator group representative rule rule_version label_version"
    levels = dict(sample=dict(file="outputs/out/sample.csv", key="unit"),
                  unit=dict(file="outputs/out/units.csv", key="unit",
                            columns=dict(product="person", time="month", value="fast", numerator="numerator",
                                         denominator="denominator", status="status", in_sample="in_sample")),
                  membership=dict(file="outputs/out/membership.csv", key="record", unit="unit",
                                  columns={k:k for k in member.split()}),
                  record=dict(file="evidence/files/data/panel.csv", key="record", unit="unit",
                              columns=dict(text="text", account="person", order="seq")))
    decl = dict(schema="ariadne.lineage/v1", synthetic=True,
                study=dict(id="p10-literature", question="合成回覆速度如何影響預期未來響應性？"),
                branch=dict(id="base", label="合成 T05", parent=None, purpose="合成招募情境"),
                coefficient=dict(term=TARGET, label="速度與緊迫性交互"),
                rules=dict(all=dict(label="單次回信", dedupe="保留全部", weights="等權",
                                    missing="完整個案", threshold="無", restore="無")),
                levels=levels, theory=dict(nodes=nodes, edges=edges),
                flow=dict(nodes=[dict(id="panel", kind="input", label="合成資料",
                                      file="evidence/files/data/panel.csv", key="unit"),
                                 dict(id="fit", kind="estimate", label="OLS", terms=terms)],
                          edges=[{"id":"fit-data", "from":"panel", "to":"fit"}]),
                binds=[dict(theory="w-urgency", flow="fit", relation="estimated_by")])
    save("t05.lineage.json", decl)
    for spec in ("reduced","missing"):
        active = [e for e in edges if spec!="reduced" or e["id"]!="w-trust"]
        moderators = {e["from"] for e in active if e["kind"]=="moderation"}
        roles = [dict(n,kind="construct") if n["kind"]=="moderator" and n["id"] not in moderators
                 else n for n in nodes]
        flow = dict(decl["flow"], nodes=[decl["flow"]["nodes"][0],
                    dict(decl["flow"]["nodes"][1], terms=variants[spec])])
        save(spec+".lineage.json",dict(decl,theory=dict(nodes=roles,edges=active),flow=flow))
    return model, decl


def manifests(cli, model, decl):
    files = []
    for name in ("data/panel.csv", "data/products.csv", "data/shuffled.csv", "estimate.py",
                 "model.json", "t05.lineage.json", "audit.json", "levers.json"):
        entry = dict(path=name, sha256=sha(ROOT/name), role="support")
        if name.endswith(".csv"):
            entry.update(role="input", rows=dict(format="csv"))
        elif name.endswith(".py"):
            entry.update(role="script")
        files.append(entry)
    engine = model["engines"]["python"]
    version = subprocess.check_output(engine["argv"], text=True).strip()
    for spec, fields in model["flags"]["--spec"].items():
        lineage = "t05.lineage.json" if spec=="full" else spec+".lineage.json"
        for f in files:
            if f["path"].endswith(".lineage.json"):
                f.update(path=lineage, sha256=sha(ROOT/lineage))
        argv = [PYTHON, "estimate.py", "--spec", spec]
        cmd = dict(workdir=".", pipeline=[argv])
        info = dict(sample="original", model="resp ~ "+" + ".join(fields["terms"]), parameters="合成 iid")
        out = "out/estimate.txt"
        ref = dict(kind="output", files={out:"reference/"+spec+".txt"}, sample_file="reference/"+spec+".csv",
                   spec=info, commands=dict(estimate=cmd), file_sha256={f["path"]:f["sha256"] for f in files},
                   env={engine["probe"]:version}, values=None, image=None)
        m = dict(schema="ariadne.baseline/v1", study=decl["study"]["question"], synthetic=True,
                 confirmation=None, target=decl["coefficient"], spec=info, files=files,
                 env_probes=[dict(name=engine["probe"], argv=engine["argv"], timeout_seconds=30)],
                 steps=[dict(name="estimate", role="original", **cmd, stdout=out, timeout_seconds=60,
                             outputs=["out/"+n for n in ("sample.csv","frame.csv","membership.csv","units.csv","model.json")])],
                 extract=dict(block=dict(file=out, start="^N= ", start_occurrence=1, end="^END MODEL$",
                                         require=["^term estimate se$", "^"+TARGET+r"\s"]),
                              estimate=dict(occurrence=1, term_field=1, estimate_field=2, se_field=3),
                              n=dict(line="^N= ", occurrence=1, field=2), fit=[],
                              sample=dict(file="out/sample.csv", key_cols=["unit"])),
                 tolerance=dict(estimate_abs="1e-9", se_abs="1e-9", block_abs="1e-9"), reference=ref)
        with tempfile.TemporaryDirectory() as td:
            work = Path(td)
            for entry in files:
                dest = work/entry["path"]
                dest.parent.mkdir(exist_ok=True)
                shutil.copyfile(ROOT/entry["path"], dest)
            save(ref["files"][out], subprocess.check_output(argv, cwd=work))
            save(ref["sample_file"], (work/"out/sample.csv").read_bytes())
            save("reference/"+spec+".json", json.loads((work/"out/model.json").read_bytes()))
            draft = work/"draft.json"
            save(draft, m)
            checksum = subprocess.check_output([cli, "baseline", "digest", "-manifest", draft], text=True).strip()
        m["confirmation"] = dict(by="synthetic-fixture", digest=checksum)
        save(spec+".manifest.json", m)

def pdf(lines):
    """One page, either Helvetica Tj lines or a monochrome scan of a 7."""
    def stream(header, body):
        return (b"<< "+header+b" /Length "+str(len(body)).encode()+b" >>\nstream\n"
                +body+b"\nendstream")

    objects = [b"<< /Type /Catalog /Pages 2 0 R >>", b"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
               b"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 600 800] /Contents 4 0 R "
               b"/Resources << /Font << /F1 5 0 R >> /XObject << /Scan 6 0 R >> >> >>"]
    content = (b"BT /F1 12 Tf 40 730 Td 24 TL\n"+
               b"".join(b"("+line.encode("ascii")+b") Tj T*\n" for line in lines)+b"ET"
               if lines else b"q 80 0 0 80 240 360 cm /Scan Do Q")
    objects.extend([stream(b"", content), b"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
                    stream(b"/Type /XObject /Subtype /Image /Width 8 /Height 8 /ColorSpace /DeviceGray "
                           b"/BitsPerComponent 1 /Interpolate false", bytes.fromhex("ff81fdfbf7efefff"))])
    buf = b"%PDF-1.4\n% Synthetic\n"
    offsets = []
    for n, obj in enumerate(objects, 1):
        offsets.append(len(buf))
        buf += ("%d 0 obj\n" % n).encode()+obj+b"\nendobj\n"
    pos = len(buf)
    buf += b"xref\n0 7\n0000000000 65535 f \n"
    for offset in offsets:
        buf += ("%010d 00000 n \n" % offset).encode()
    return buf+("trailer\n<< /Size 7 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n" % pos).encode()


def literature():
    common = "Synthetic hiring study."
    base = [common, "Delay coefficient 0.42.", "Response scale: expected reply.", "Same population."]
    survey = "β = −0.21，95% CI [−0.37, −0.05]"
    table = [("短期","−0.21"), ("長期","−0.21")]
    lines = dict(s1=[common,"Delay coefficient 0.44.","Response scale: reply.",base[3]], s2=base,
                 s3=["Synthetic replication with the same participants."],
                 s4=[common, "Delay coefficient 0.24.", *base[2:]],
                 s5=["合成調查只報告相關。",survey], s6=["合成訪談","我從來不在意回覆速度。"],
                 s7=[], s8=["合成問卷","同頁同時測量，固定先問溫暖，再問能力。"])
    sources = {}
    for sid, text in lines.items():
        ext = "pdf" if sid in ("s1","s7") else "html" if sid == "s5" else "txt"
        name = "sources/"+sid+"."+ext
        if ext == "pdf":
            raw = pdf(text)
        elif ext == "html":
            raw = ('<!doctype html><meta charset="utf-8">'+''.join("<p>"+p+"</p>" for p in text)
                   +'<table><tr><th>期間</th><th>相關</th></tr>'
                   +''.join("<tr><th>%s</th><td>%s</td></tr>" % row for row in table)+"</table>").encode()
        else:
            raw = ("\n".join(text)+"\n").encode()
        save(name, raw)
        sources[sid] = dict(path=name, sha256=sha(ROOT/name),
                            edition={"s1":"preprint","s4":"correction"}.get(sid,"published"),
                            data_id="d1" if sid in ("s1","s2","s3","s4") else "d"+sid[1:])
    links = [["s1","published_as","s2"], ["s3","shares_data","s2"], ["s4","corrects","s2"]]
    quotes = {}
    for key, sid, n in [("coef","s2",2), ("scale","s2",3), ("other","s2",4), ("survey","s5",2),
                         ("interview","s6",2), ("scan","s7",1), ("order","s8",2)]:
        line = lines[sid][n-1] if lines[sid] else "7"
        quotes[key] = dict(source=sid, page=1, paragraph=n, quote=line, span=[0,len(line)],
                           corrected=None if lines[sid] else dict(text=line))
    claims = dict(effect=dict(support=["coef"], background=[]),
                  mixed=dict(support=["coef","scale","other"], background=[]),
                  stable=dict(support=["other"], background=["coef"]))
    for claim in claims.values():
        claim["relation"] = "theoretical"
    claims["survey"] = dict(support=["survey"], background=[], relation="association")
    uses = dict(path=["effect"], construct=["mixed"], measure=["construct","scale"],
                fork=["coef"], experiment=["path","measure","coef"])
    doc = dict(synthetic=True, sources=sources, links=links, quotes=quotes,
               cell=dict(table=1,row=1,col=1,row_header=table[0][0], col_header="相關",text=table[0][1]),
               stat=dict(kind="corr",value="−0.21",unit="raw",interval=["−0.37","−0.05"],
                         passage="survey",value_span=[4,9],interval_span=[17,len(survey)]),
               claims=claims, uses=uses, corrections=[dict(source="s2",by_diff="s4",reason="係數誤植"),
                                                      dict(source="s2",passages=["scale"],reason="量表說明撤回",
                                                           status="retracted",passage_sha256=hashlib.sha256(
                                                               lines["s2"][2].encode()).hexdigest())],
               reviews=[dict(settles=[1],keep=["other"]),dict(settles=[2],keep=["other"])],
               interview=dict(refutes="所有應聘者都在意回覆速度", form="universal",
                                                            inference_scope="僅此受訪者", statistics=[]))
    save("literature.json", doc)
    # Producer uses the authoring text, never the checker or an extraction cache.
    versions = {a:[n for n,pair in enumerate(zip(lines[a],lines[b]),1) if pair[0]!=pair[1]]
                for a,relation,b in links if relation!="shares_data"}
    work = {k:k for k in sources}
    for a, _, b in links:
        old = work[a], work[b]
        work = {k:min(old) if v in old else v for k,v in work.items()}
    changes = []
    for change in doc["corrections"]:
        if "by_diff" in change:
            affected = {k for k,q in quotes.items() if q["source"]==change["source"]
                        and q["paragraph"] in versions[change["by_diff"]]}
        else:
            affected = set(change["passages"])
        states, hints, reached = {}, [], set(affected)
        for k,c in claims.items():
            lost = affected.intersection(c["support"])
            states[k] = ("needs_review" if lost==set(c["support"]) else
                         "partly_affected" if lost else "unchanged")
            if lost:
                reached.add(k)
            if affected.intersection(c["background"]):
                hints.append(k)
        direct = []
        for k,deps in uses.items():
            if reached.intersection(deps):
                reached.add(k)
            if affected.intersection(deps):
                direct.append(k)
        changes.append(dict(passages=sorted(affected),status=states,hints=hints,direct=sorted(direct),
                            indirect=sorted(reached.intersection(uses)-set(direct)),impact=sorted(reached)))
    opened = {i for i,c in enumerate(changes,1) if c["status"]["mixed"]!="unchanged"}
    for review in doc["reviews"]:
        opened.difference_update(review["settles"])
        for seq in review["settles"]:
            changes[seq-1].update(unsettled=len(opened),kept=sorted(set(review["keep"]) &
                                  set(claims["mixed"]["support"])-set.union(*(set(c["passages"]) for c in changes))))
    stat = doc["stat"]
    quoted = lines[quotes[stat["passage"]]["source"]][quotes[stat["passage"]]["paragraph"]-1]
    span = lambda limits: quoted[limits[0]:limits[1]]
    valid = span(stat["value_span"])==stat["value"] and span(stat["interval_span"])=="["+", ".join(stat["interval"])+"]"
    return dict(articles=len(lines), independent=len(set(work.values())), work=work, changed=versions,
                quotes={k:"ok" if (lines[q["source"]] or [q["corrected"]["text"]])[q["paragraph"]-1]
                        [slice(*q["span"])]==q["quote"] else "quote_mismatch" for k,q in quotes.items()},
                scan="text" if lines["s7"] else "none",statistic="ok" if valid else "value_mismatch",
                cell_verified=table[doc["cell"]["row"]-1][0]==doc["cell"]["row_header"],
                causal="待檢驗" if doc["claims"]["survey"]["relation"]=="association" else "unknown",
                prevalence=bool(doc["interview"]["statistics"]), changes=changes, manuscripts=[])


def story(model,claims):
    people = dict(author=dict(role="researcher", participates=True), bot=dict(role="assistant", participates=True))
    starts = dict(question=dict(original="回覆會影響錄用嗎？",
                                question=dict(subject=None,comparison=None,expected_difference=None,
                                              time_order=None,missing_evidence=None)),
                  phenomenon=dict(original="有人抱怨被代選。",scene=None,falsifiers=[]),
                  literature=dict(sources=["s5","s6"]), empty={})
    direction = dict(scene="選擇頁", falsifiers=["自行選擇也抱怨"], explanations=["自主感下降","等待成本增加"],
                     predictions={"恢復選擇後抱怨減少":["+","-"]}, evidence=[], measured=["代選紀錄"],
                     next_test="恢復選擇後抱怨減少", stop_when="無法取得選擇紀錄")
    query = dict(library="fixture", discipline="psychology", query="reply", request="2026-10-01T12:00:00Z",
                 reply="2026-10-01T12:01:00Z", lookup="supported", lost=False, access=["full","abstract","none"])
    searches = [query,dict(query,discipline="finance",reply=None,access=[]),
                dict(query,lost=True),dict(query,lost=True,lookup="unsupported",reply=None,access=[]),
                dict(query,query="no hits",access=[])]
    rec = dict(theory="理論推演", claim="mixed", edge="speed-resp", indicator="trust", time=0,
               competitor="招聘時間壓力", test="固定緊迫性後比較", node="trust", expected="+",
               opposite="信任較高時減弱", draft="measured")
    query_claim = "survey"
    candidates = [rec,dict(rec,claim=query_claim),dict(rec,node="信賴"),dict(rec,expected="-"),dict(rec,theory=None)]
    slow = dict(id="slow",operation="隔日回信",element="speed")
    fast = dict(id="fast",operation="立刻回信",element="speed")
    low = dict(id="low",operation="一個月後到職",element="urgency")
    high = dict(id="high",operation="翌日到職",element="urgency")
    # The initial assistant submission and two edits describe the three draft versions.
    factors = [dict(node="speed",kind="manipulated",levels=[slow,fast]),
               dict(node="urgency",kind="measured",levels=[])]
    groups = [a["id"]+"-"+b["id"] for a in (slow,fast) for b in (low,high)]
    contrasts = [dict(id=b["id"], elements=["speed-resp"],failure="快速組不較高",
                      weights={a["id"]+"-"+b["id"]:w for a,w in ((slow,-1),(fast,1))}) for b in (low,high)]
    contrasts.append(dict(id="interaction",elements=["w-urgency"],failure="兩差相同",
                          weights=dict(zip(groups,[1,-1,-1,1]))))
    draft = dict(id="experiment", by="bot", model="full", n=None, factors=factors,
                 planned_contrasts=[dict(id="speed",elements=["speed-resp"],
                                    weights=dict(slow=-1,fast=1),failure="快速組不較高")],
                 order_conditions=[["warmth","ability"],["ability","warmth"]],
                 rule=dict(text="先查區分效度與時序",on_missing="undetermined",
                           discriminant="untested",order_evidence="unreviewed"),
                 columns=["speed","urgency"],edges=["speed-resp"])
    edits = [dict(node="urgency",kind="manipulated",levels=[low,high],planned_contrasts=contrasts),
             dict(remove_group=groups[-1])]
    submissions = [dict(by="bot",patch=dict(n=312)),dict(by="bot",patch=dict(discriminant="pass")),
                   dict(by="bot",patch=dict(order_evidence="sufficient")),
                   dict(by="author",patch=dict(discriminant="pass"),basis=[])]
    # These are selectors in the scenario, not run receipts or activity records.
    views = dict(tree=dict(surface="tree",run="current",object="run"),
                 coefficient=dict(surface="coefficient",run="current",object=TARGET),
                 older=dict(surface="tree",run="legacy",object="run"))
    catalog = dict(current="full",legacy=None)
    link = dict(run="current",edge="speed-resp")
    events = dict(tree=["coverage_started","tree","set",link],
                  coefficient=["coverage_started","coefficient","set",link],
                  before=["coverage_started","set","tree",link],
                  late=["coverage_started","older","set",dict(run="legacy",edge="speed-resp")],
                  gap=["set","tree"])
    preview = dict(model="full",element="speed-resp",before=[],added=[draft["id"]])
    libraries = dict(fixture=["psychology"],offline=["psychology"])
    searches[3]["library"]="offline"
    searches.append(dict(query,library="other",reply=None,access=[]))
    for i,q in enumerate(searches):
        q["id"] = "q"+str(i)
        if q["lost"] and q["lookup"]=="supported":
            q["verification"] = dict(client_token=q["id"],at=q["reply"],state="found")
    s = dict(synthetic=True,people=people,starts=starts,direction=direction,searches=searches,
             libraries=libraries,candidates=candidates,aliases={"信賴":"trust"},draft=draft,
             display_n=312,submissions=submissions,draft_edits=edits,runs=catalog,views=views,events=events,
             setter="author",preview=preview)
    save("story.json",s)
    clusters, reasons = {}, {}
    for i,c in enumerate(candidates):
        if not c["theory"]:
            reasons[str(i)] = "missing_fields"
        elif claims[c["claim"]]["relation"]=="association":
            reasons[str(i)] = "association_only"
        else:
            clusters.setdefault((c["edge"],s["aliases"].get(c["node"],c["node"]),c["expected"]),[]).append(i)
    timing,initial = {},{}
    for key,seq in events.items():
        past = seq[:seq.index("set")]
        seen = {views[e]["run"] for e in past if e in views}
        used = {factor for run in seen if catalog[run] for term in model["flags"]["--spec"][catalog[run]]["terms"]
                for factor in term.split(":")}
        initial[key] = ("after" if used.intersection(draft["columns"]) else
                        "unknown" if any(catalog[r] is None for r in seen) or "coverage_started" not in past else "before")
        linked = any(isinstance(a,dict) and a["run"] in seen and a["edge"] in draft["edges"] for a in seq)
        timing[key] = "after" if linked else initial[key]
    predicted = direction["predictions"][direction["next_test"]]
    distinct = len(set(predicted))>1 and "?" not in predicted
    evidence = direction["evidence"] if distinct else []
    versions = []
    current = {f["node"]:f for f in factors}
    deleted = set()
    tests = draft["planned_contrasts"]
    for op in [{},*edits]:
        if "node" in op:
            current[op["node"]] = op
            tests = op["planned_contrasts"]
        elif op:
            deleted.add(op["remove_group"])
        cells = [""]
        for f in current.values():
            if f["kind"]=="manipulated":
                cells = [(a+"-"+l["id"]).lstrip("-") for a in cells for l in f["levels"]]
        versions.append(dict(groups=[c for c in cells if c not in deleted],
                             missing=[c["id"] for c in tests if deleted.intersection(c["weights"])],
                             incomplete_factorial=bool(deleted.intersection(cells))))
    refusals = []
    for submission in submissions:
        field, = submission["patch"]
        if people[submission["by"]]["role"]=="assistant":
            refusals.append("sample.n" if field=="n" else field)
        elif not submission["basis"]:
            refusals.append("basis")
    outcomes = []
    for q in searches:
        if q["discipline"] not in libraries.get(q["library"],[]):
            result = "denied"
        elif q.get("verification",{}).get("client_token")==q["id"]:
            result = "recovered"
        elif q["lost"]:
            result = "unverified"
        else:
            result = ["僅摘要" if a=="abstract" else "未取得" if a=="none" else "全文"
                      for a in q["access"]] or "not_found"
        outcomes.append(result)
    return dict(initial_timing=initial,timing=timing,starts={k:bool(v) for k,v in starts.items()},
                autonomy="pending" if "自主感" not in direction["measured"] else "measured",
                direction=dict(distinguishes=distinct,supported=evidence,both=not evidence),
                search=outcomes,candidates=list(clusters.values()),clues=reasons,
                drafts=versions,rejections=refusals,order=draft["rule"]["on_missing"],
                preview="preview_stale" if draft["id"] in preview["added"] and
                preview["element"] in draft["edges"] else "valid")


def graph(rows, people, model):
    times = dict(speed=0, resp=2, warmth=3, ability=3, intent=5, urgency=0, trust=0,
                 inside=-1, outside=-1, blank=None, scale=1)
    items = dict(warmth="關懷程度", ability="工作能力", copy="關懷程度", linear="反向評價")
    graph = dict(synthetic=True, time=times, items=items, initial=["speed-resp","resp-intent"],
                 focal="resp", steps=[], order="fixed",
                 mapping=dict(full="full",reduced="drop_other",missing="full"))
    graph["measurements"] = {k:dict(source="panel",column=k,table="data/panel.csv",
                                         file_sha256=sha(ROOT/"data/panel.csv"))
                             for k in ("speed","urgency","trust","resp")}
    graph["dictionary"] = dict(blank=dict(definition=None,measure=None),
                               scale=dict(definition="原文量表",measure="scale"))
    graph["layout"] = [dict(node="trust",x=10,y=30),dict(node="trust",x=40,y=50),dict(undo=True)]
    selected = {p["person"] for p in people if p["included"]}
    valid = {r["unit"]:r for r in rows if r["person"] in selected}
    history, samples = {}, {}
    target = model["base"]["outcome"]
    specs = model["flags"]["--spec"]
    direct = {"speed-resp","resp-intent"}
    branches = [set("resp-warmth warmth-intent resp-ability ability-intent".split()),
                set("resp-warmth warmth-ability ability-intent".split()),
                set("resp-ability ability-warmth warmth-intent".split())]
    parallel = {"speed-resp"} | branches[0]
    both = {"trust","urgency"}

    def snapshot(key, parent, op, edges, mods=(), controls=(), pending=(), joint=False,
                 blocked=(), retime=(), replace=None):
        if parent:
            graph["steps"].append(dict(id=key,parent=parent,op=op))
        parts = set(edges) | {"w-"+m for m in mods} | {"ctl-"+c for c in controls}
        waiting = [dict(id="w-"+m,moderator=m,target=None,was="speed-resp",status="pending")
                   for m in sorted(pending)]
        parts.update(m["id"] for m in waiting)
        if joint:
            parts.add("joint")
        before = elements.get(parent,set())
        elements[key] = parts
        eq = {}
        lhs, rhs = set(), set()
        for edge in sorted(edges):
            a,b = edge.split("-")
            lhs.add(b)
            rhs.add(a)
            eq.setdefault(b,set()).add((replace or {}).get(a,a))
        for m in mods:
            eq[target].update([m,"speed:"+m])
        if joint:
            eq[target].update(["trust:urgency","speed:trust:urgency"])
        if controls:
            eq[target].update(controls)
        columns = set(":".join(eq.get(target,[])).split(":")) - {""}
        sample = {k for k,r in valid.items() if all(r.get(c) not in ("",None) for c in columns)}
        if target not in eq:
            sample = set()
        samples[key] = sample
        old = samples.get(parent,sample)
        options = sorted(k for k,v in specs.items() if set(v["terms"]) == eq.get(target,set()))
        state = ("not_executable" if blocked else "target_removed" if TARGET not in eq.get(target,set())
                 else "no_change" if "full" in options else "ready" if options else "spec_gap")
        gap = (dict(missing_terms=sorted(eq[target]-set(specs["full"]["terms"])),
                    extra_terms=sorted(set(specs["full"]["terms"])-eq[target]))
               if state=="spec_gap" else None)
        history[key] = dict(gap=gap,added=sorted(parts-before),removed=sorted(before-parts),
                            pending=waiting, unresolved={m["id"]:"pending" for m in waiting},
                            equations={k:sorted(v) for k,v in eq.items()},
                            roles=dict(mediator=sorted(lhs & rhs),moderator=sorted(mods),control=sorted(controls)),
                            blocked=sorted(blocked),retime=sorted(retime),proposal=state,
                            options=options if state=="ready" else [],before=len(old),after=len(sample),
                            excluded=sorted(old-sample),readmitted=sorted(sample-old))

    elements = {}
    snapshot("base",None,None,direct)
    for name, paths, downstream in zip(("parallel","serial_a","serial_b"),branches,((),["ability"],["warmth"])):
        snapshot(name,"base",dict(kind="fork_order",edge="resp-intent",mediators=["warmth","ability"],
                                  keep_direct=False,branch=name),paths|{"speed-resp"},retime=downstream)
    snapshot("keep","base",dict(kind="insert_mediator",edge="resp-intent",node="warmth",keep_direct=True),
             direct|{"resp-warmth","warmth-intent"})
    snapshot("one","parallel",dict(kind="add_moderation",node="urgency",edge="speed-resp"),parallel,["urgency"])
    snapshot("full","one",dict(kind="add_moderation",node="trust",edge="speed-resp"),parallel,both)
    snapshot("drop_other","full",dict(kind="remove_moderation",moderation="w-trust"),parallel,["urgency"])
    snapshot("drop_target","full",dict(kind="remove_moderation",moderation="w-urgency"),parallel,["trust"])
    snapshot("joint","full",dict(kind="add_joint",moderations=["w-urgency","w-trust"]),parallel,both,joint=True)
    snapshot("converted","full",{"kind":"to_mediator","moderation":"w-trust","node":"trust",
             "from":"speed","to":"resp","keep_direct":True},parallel|{"speed-trust","trust-resp"},
             ["urgency"],retime=["trust"])
    snapshot("restored","converted",dict(kind="to_moderator",node="trust",in_edge="speed-trust",
             out_edge="trust-resp",target="speed-resp"),parallel,both)
    snapshot("reverse","full",dict(kind="reverse_edge",edge="speed-resp"),
             branches[0]|{"resp-speed"},pending=both,blocked=["time_reversed"])
    snapshot("cycle","full",dict(kind="add_edge",edge="intent-resp"),parallel|{"intent-resp"},both,
             blocked=["cycle","time_reversed"])
    snapshot("early","serial_a",dict(kind="set_time",node="ability",time=-1),branches[1]|{"speed-resp"},
             blocked=["time_reversed"])
    snapshot("linear","full",dict(kind="redefine",element="ability",column="linear"),parallel,both,
             blocked=["collinear"],replace={"ability":"linear"})
    for c in ("inside","outside"):
        snapshot(c,"full",dict(kind="add_control",node=c,outcomes=["resp"],reason="事前特徵"),
                 parallel,both,[c])
    snapshot("uncontrol","inside",dict(kind="remove_control",node="inside"),parallel,both)
    for node, reasons in [("blank",["no_definition","no_measure"]),("scale",["not_a_column"])]:
        snapshot(node,"full",dict(kind="add_edge",edge=node+"-intent"),parallel|{node+"-intent"},both,
                 blocked=reasons)
    save("graph.json", graph)
    comparisons = {}
    for k,v in specs.items():
        want = set(history["drop_other" if k == "reduced" else "full"]["equations"][target])
        got = set(v["terms"])
        comparisons[k] = dict(state="match" if want==got else "partial",
                              missing=sorted(want-got),extra=sorted(got-want))
    measurements = {}
    for column in ("ability","copy","shuffled","linear"):
        name = "copy" if column=="shuffled" else column
        pairs = {(r["warmth"],r[name]) for r in valid.values()}
        # Exact integer affine test, independently of the correlation/rank audit.
        affine = len(pairs)==len({x for x,y in pairs})
        if affine:
            a,b,*tail = sorted(pairs)
            affine = all((x-a[0])*(b[1]-a[1])==(y-a[1])*(b[0]-a[0]) for x,y in tail)
        measurements[column] = "no" if affine or items[name]==items["warmth"] else "yes"
    history_layout = []
    for move in graph["layout"]:
        if move.get("undo"):
            history_layout.pop()
        else:
            history_layout.append(move)
    return dict(layout=dict(current=history_layout[-1],runs=[]),
                models=history,match=comparisons,independent=measurements)


def main():
    rows, people = data()
    model, decl = declarations(rows, people)
    with tempfile.TemporaryDirectory() as tmp:
        cli = Path(tmp)/"ariadne"
        subprocess.run(["go","build","-o",cli,"./cmd/ariadne"],check=True)
        manifests(cli, model, decl)
    library = literature()
    claims = json.loads((ROOT/"literature.json").read_bytes())["claims"]
    answer = dict(synthetic=True, literature=library, story=story(model,claims), **graph(rows,people,model))
    save("expected.json", answer)
    print("PASS synthetic P10 sources, scenarios, T05 manifests and expected.json")


if __name__ == "__main__":
    main()
