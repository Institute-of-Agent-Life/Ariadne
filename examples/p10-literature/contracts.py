"""Semantic checks for the synthetic T05 declarations and pipeline I/O."""
import re


class Invalid(ValueError):
    """An explicit contract violation, distinct from a parser or programming error."""


def need(ok, reason):
    if not ok:
        raise Invalid(reason)


def nonempty(value):
    return type(value) is str and bool(value.strip())


def require_ols(setting):
    for field, expected in (("weights",None),("fixed_effects",[]),("sample","original"),
                            ("products","original"),("inference.se_type","iid"),("inference.cluster",None)):
        value = setting
        for key in field.split("."):
            value = value[key]
        need(value==expected,"model.json base."+field+" 不支援的模型設定")


def declarations(model, audit, levers):
    need(model["schema"]=="ariadne.model-decl/v1","model.schema")
    need(model["output"]=="out/model.json","model.output")
    need(audit["schema"]=="ariadne.audit/v1","audit.schema")
    need(levers["schema"]=="ariadne.levers/v1","levers.schema")
    need(levers["study"]=="p10-literature","levers.study")
    need(len(levers["levers"])==1,"model lever required")
    lever = levers["levers"][0]
    need(lever["id"]=="spec" and lever["default"]=="full","model lever default")
    need(type(levers["gap_exit"]) is int and 1<=levers["gap_exit"]<=255,"levers.gap_exit")
    outputs = levers["preview"]["outputs"]
    required = {"out/"+n+".csv" for n in ("units","membership","sample")}
    need(levers["preview"]["append"]==["--preview"] and
         len(outputs)==len(required) and set(outputs)==required,
         "levers.json preview.outputs unique")
    need(set(model["flags"])=={"--spec"} and set(model["flags"]["--spec"])=={"full","reduced","missing"},
         "model.flags --spec")
    specs = model["flags"]["--spec"]
    for spec,fields in specs.items():
        need(set(fields)=={"terms"} and len(set(fields["terms"]))==len(fields["terms"]),spec+" terms")
    need(model["base"]["terms"]==specs["full"]["terms"],"model.base.terms")
    need(model["base"]["products"]=="original" and model["base"]["sample"]=="original" and
         model["samples"]["original"]["require"]==[],"model sample eligibility")
    need(model["base"]["engine"]=="python" and "python" in model["engines"],"model engine")
    engine = model["engines"]["python"]
    need(engine["files"]==["estimate.py"] and engine["probe"]=="python_version","engine.files/probe")
    need(engine["version"]==r"^([0-9]+\.[0-9]+\.[0-9]+)$","engine version grammar")
    return lever


def audit_rows(model, audit, rows, people):
    candidates = audit["candidates"]
    time = audit["time"]
    need(time["format"]=="YYYY-MM" and candidates["time"]==time["column"]=="month","audit time column")
    need(len(time["range"])==2 and all(re.fullmatch(r"\d{4}-(?:0[1-9]|1[012])",x)
                                       for x in time["range"]),"audit time range")
    start,end = time["range"]
    need(all(start<=r[time["column"]]<=end and re.fullmatch(r"\d{4}-(?:0[1-9]|1[012])",r["month"])
             for r in rows.values()),"audit time range coverage")
    source_keys = [candidates["entity"],candidates["time"]]
    need(audit["sources"] and len({x["id"] for x in audit["sources"]})==len(audit["sources"]),
         "audit sources")
    for src in audit["sources"]:
        keys = src["key"]
        need(src["table"]==candidates["table"] and keys==source_keys and len(set(keys))==len(keys),
             "audit source key mapping")
        tuples = [tuple(row.get(k) for k in keys) for row in rows.values()]
        need(all(all(values) for values in tuples) and len(set(tuples))==len(rows),"audit source key unique")
    prod = model["products"]["lists"]
    need(prod["original"]["column"]=="included" and all(r["included"] in ("0","1") for r in people.values()),
         "products original")
    ranking = prod["reselect"]
    need(type(ranking["top"]) is int and 0<ranking["top"]<=len(people) and
         all(ranking["rank_by"] in r and r[ranking["rank_by"]].isdigit() for r in people.values()),
         "products reselect")
    need({r["person"] for r in rows.values()}==people.keys(),"candidate roster")
    need(len({r["record"] for r in rows.values()})==len(rows) and
         len({r["seq"] for r in rows.values()})==len(rows),"record/seq uniqueness")
    for r in rows.values():
        need(r["text"] and r["record"] and r["seq"].isdigit(),"record fields")
        for k in model["variables"]:
            need(k in r and (re.fullmatch(r"-?\d+",r[k]) or (not r[k] and k in ("inside","outside"))),
                 "measurement column "+k)
        need(r["urgency"] in ("0","1"),"urgency levels")


def lineage(decl, manifest, spec, terms):
    need(decl["synthetic"] is True,spec+" lineage.synthetic")
    need(decl["schema"]=="ariadne.lineage/v1" and decl["study"]["id"]=="p10-literature",spec+" lineage study")
    need(decl["branch"]["id"]=="base" and decl["branch"]["parent"] is None,spec+" base branch")
    need(set(decl["rules"]["all"])=={"label","dedupe","weights","missing","threshold","restore"}
         and all(nonempty(x) for x in decl["rules"]["all"].values()),spec+" rules.all membership rules")
    # Expected columns are those emitted by estimate.py and independently rebuilt by live.py.
    columns = {"unit":dict(product="person",time="month",value="fast",numerator="numerator",
                           denominator="denominator",status="status",in_sample="in_sample"),
               "record":dict(text="text",account="person",order="seq"),
               "membership":{v:v for v in ("kept reason_code reason weight in_numerator group "
                                            "representative rule rule_version label_version").split()}}
    for level,file in (("record","evidence/files/data/panel.csv"),("unit","outputs/out/units.csv"),
                       ("membership","outputs/out/membership.csv"),("sample","outputs/out/sample.csv")):
        item = decl["levels"][level]
        detail = level in ("membership","record")
        need(item["file"]==file and item["key"]==("record" if detail else "unit") and
             (not detail or item["unit"]=="unit") and item.get("columns")==columns.get(level),
             spec+" levels."+level)
    theory = decl["theory"]
    nodes = {n["id"]:n["kind"] for n in theory["nodes"]}
    edges = {e["id"]:e for e in theory["edges"]}
    need(len(nodes)==len(theory["nodes"]) and len(edges)==len(theory["edges"]) and
         not nodes.keys() & edges.keys(),spec+" theory projection ids")
    incoming, outgoing, moderators = set(),set(),set()
    for e in edges.values():
        a,b = e["from"],e["to"]
        need(a in nodes,spec+" theory.edges match node")
        if e["kind"]=="moderation":
            need(b in edges and e["term"]==edges[b]["from"]+":"+a,spec+" theory.edges match moderation target")
            moderators.add(a)
        else:
            need(b in nodes and e["term"]==a and e["kind"] in ("mediation","effect"),spec+" theory.edges match edge")
            incoming.add(b)
            outgoing.add(a)
    for key,role in nodes.items():
        want = "moderator" if key in moderators else "mediator" if key in incoming & outgoing else "construct"
        need(role==want,spec+" theory.nodes role "+key)
    flow = decl["flow"]
    by_id = {n["id"]:n for n in flow["nodes"]}
    inputs = {n["id"] for n in flow["nodes"] if n["kind"]=="input"}
    fit = {n["id"] for n in flow["nodes"] if n["kind"]=="estimate"}
    need(inputs and fit and len(by_id)==len(flow["nodes"]) and
         all(by_id[i]["file"]==decl["levels"]["record"]["file"] and by_id[i]["key"]=="unit" for i in inputs),
         spec+" flow input")
    need(all(by_id[i]["terms"]==terms for i in fit),spec+" flow terms")
    edge_ids = {e["id"] for e in flow["edges"]}
    need(len(edge_ids)==len(flow["edges"]) and edge_ids.isdisjoint(by_id),
         spec+" flow.edges.id must be unique across nodes and edges")
    need(all(e["from"] in inputs and e["to"] in fit for e in flow["edges"]),spec+" flow.edges input to estimate")
    connected = {e["to"] for e in flow["edges"]}
    need(decl["binds"] and all(b["theory"] in edges and b["flow"] in connected and b["relation"]=="estimated_by"
         and edges[b["theory"]]["term"]==manifest["target"]["term"] for b in decl["binds"]),
         spec+" binds.flow requires connected estimate for target")
    need(connected==fit,spec+" flow.nodes estimate without input "+str(sorted(fit-connected)))


def extraction(m, spec):
    ext = m["extract"]
    block = ext["block"]
    need(block["file"]==m["steps"][0]["stdout"]=="out/estimate.txt" and
         block["start"]=="^N= " and block["end"]=="^END MODEL$" and
         block["require"]==["^term estimate se$","^"+m["target"]["term"]+r"\s"],spec+" extract block")
    indexes = [block["start_occurrence"],ext["n"]["occurrence"],ext["n"]["field"]]
    indexes.extend(ext["estimate"][k] for k in ("occurrence","term_field","estimate_field","se_field"))
    need(all(type(v) is int for v in indexes) and indexes==[1,1,2,1,1,2,3] and
         ext["n"]["line"]==block["start"] and not ext["fit"],spec+" extract fields")
    need(ext["sample"]==dict(file="out/sample.csv",key_cols=["unit"]),spec+" extract sample")
    need(set(m["tolerance"])=={"estimate_abs","se_abs","block_abs"}
         and all(type(v) is str and v=="1e-9" for v in m["tolerance"].values()),spec+".manifest.json tolerance")
