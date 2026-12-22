"""Version lookup and relationships shared by the synthetic P12 readers."""
from hashlib import sha256
from decimal import Decimal
import re

from check import require, same


def fields(row,keys,path,optional=""):
    require(isinstance(row,dict),path+" object")
    missing = set(keys.split())-row.keys()
    extra = row.keys()-set(keys.split())-set(optional.split())
    require(not (missing or extra),path+" fields "+str(sorted(missing|extra)))


def distinct(rows,path):
    require(isinstance(rows,list) and rows and all(isinstance(k,str) and k.strip() for k in rows)
            and len(rows)==len(set(rows)),path+" nonempty unique keys")


def decision(*reasons):
    return dict(allowed=not any(reasons),reasons=[r for r in reasons if r])


# Every reference field of a document kind and the object kinds it may name. A
# trailing question mark allows null. The holder decides, never the reference.
REFERENCES = {kind:[(path.split("."),target.rstrip("?"),target.endswith("?")) for path,target in
                    (rule.split(":") for rule in rules.split())] for kind,rules in dict(
    analysis="design:design? measures.*:measure exclusions.*:exclusion_rules",
    design="mechanisms.*:model material:material predictions.*.measure:measure?",
    launch="design:design analysis:analysis materials.*:material",
    received="launch:launch",pilot="material:material",
    unit_domain="sources.*.source:dataset|pilot",
    research_decision="target:unit_domain|pilot basis.*:dataset|unit_domain",
    dataset="batches.*:batch schemas.*:schema products.*:product joins.*:join",
    snapshot="source:dataset",sealed_sets="snapshot:snapshot",
    simulation="analysis:analysis",trials="plan:simulation",
    simulation_result="analysis:analysis plan:simulation",
    experiment="launch:launch received:received alignment:alignment_map domain:unit_domain source:dataset "
               "pilot:pilot confirmation:research_decision decision:research_decision decisions.*:research_decision",
    protocol="origin.exploration.*:run hypothesis:hypothesis design:design? arms.*.analysis:analysis "
             "arms.*.simulation_result:simulation_result data.snapshot:snapshot launch:launch? received:received? "
             "pilot_overlap.*.source:dataset|pilot pilot_overlap.*.domain:unit_domain "
             "pilot_overlap.*.decision:research_decision? reveal.required.*.round:round amends:protocol?",
    authorization="protocol:protocol snapshot:snapshot analysis:analysis",
    run_report="analysis:analysis snapshot:snapshot",
    story="protocol:protocol authorization:authorization *.*.authorization:authorization "
          "*.*.report:run_report? reveal_log.*.round:round revision.result.*:run_report?").items()}


class Registry:
    """The flat fixture catalog can be replaced with another study's immutable objects."""
    def __init__(self,data,raw,study,catalog):
        self.data,self.raw,self.study,self.catalog = data,raw,study,catalog
        self.objects = {}
        self.deep = True

    def resolve(self,ref,kind,path):
        fields(ref,"id version kind study sha256",path)
        name = ref["id"]
        require(isinstance(name,str) and name in self.catalog and name in self.data,path+".id missing target "+str(name))
        require(ref["study"]==self.study and type(ref["study"]["synthetic"]) is bool,path+".study mismatch")
        expected,version = self.catalog[name]
        require(type(ref["version"]) is int and ref["version"]==version,path+".version mismatch")
        require(ref["kind"]==expected and expected in kind.split("|"),path+".kind mismatch expected "+kind)
        blob = self.raw.get(name+".json")
        require(blob and sha256(blob).hexdigest()==ref["sha256"],path+".sha256 reference "+name+".json")
        if blob not in self.objects:
            from check import decode
            obj = decode(blob)
            # An object is usable only once its own references hold as well. The census
            # looks at one document at a time and turns this off.
            if self.deep:
                self.walk(obj,name+".json")
            self.objects[blob] = obj
        return self.objects[blob]

    def walk(self,row,path,rules=None):
        """Resolve each declared reference field, complete or not, and refuse undeclared ones."""
        if rules is None:
            name = path[:-5]
            rules = REFERENCES.get(self.catalog.get(name,(name,))[0],())
        for keys,kind,nullable in rules:
            if not keys:
                if row is not None or not nullable:
                    self.resolve(row,kind,path)
                return
        if isinstance(row,dict):
            require(not {"study","sha256","kind"}<=row.keys(),path+" undeclared reference")
        elif not isinstance(row,list):
            return
        for key,value in row.items() if isinstance(row,dict) else enumerate(row):
            self.walk(value,path+"."+str(key),
                      [(keys[1:],kind,nullable) for keys,kind,nullable in rules if keys[0] in ("*",key)])


def fixture_registry(data,raw):
    catalog = {k:(k,1) for k in "analysis design material launch received protocol simulation pilot hypothesis".split()}
    catalog.update(authorization=("authorization",0),alternative=("analysis",1),alt_plan=("simulation",1),domain=("unit_domain",1),
                   alignment=("alignment_map",1),source=("dataset",0),snapshot=("snapshot",0),blind=("round",0))
    for names,kind,v in [("authorization_alt authorization_retry","authorization",0),
                         ("main_report alt_report","run_report",0),("sealed_sets","sealed_sets",0),
                         ("analysis_impute","analysis",1),("recruit pay domain_confirmed overlap","research_decision",0),
                         ("warm skill","model",1),("simulation_result alt_result","simulation_result",0)]:
        catalog.update({k:(kind,v) for k in names.split()})
    return Registry(data,raw,dict(id="speed",synthetic=True),catalog)


def check_analysis(a,d,path):
    fields(a,"schema design measures exclusions decl primary comparisons missing manifest",path)
    require(a["schema"]=="ariadne.analysis/v1" and a["missing"] in ("complete_case","impute"),path+" schema/missing")
    m,base,p = a["manifest"],a["decl"]["base"],a["primary"]
    fields(p,"outcome contrast test sides direction equivalence",path+".primary")
    for i,col in enumerate(("term_field","estimate_field","se_field"),1):
        pos = m["extract"]["estimate"].get(col)
        require(type(pos) is int and pos==i,path+" manifest.extract.estimate."+col)
    term = p["contrast"]["term"]
    require(p["outcome"]==base["outcome"] and term in base["terms"] and
            (d is None or term==d["primary"]) and m["target"]["term"]==term and
            m["extract"]["estimate"]["term_field"]>0 and
            any(re.search(pattern,term+" ") and not re.search(pattern,"unrelated ") for pattern in m["extract"]["block"]["require"]),
            path+" primary outcome/contrast.term decl design manifest.extract")
    eq = p["equivalence"]
    require(type(p["sides"]) is int and p["sides"] in (1,2) and
            ((p["test"]=="difference" and p["direction"] in ("positive","negative") and eq is None)
             or (p["test"]=="equivalence" and p["direction"]=="zero" and isinstance(eq,list) and
                 len(eq)==2 and eq[0]<eq[1])),path+" primary test direction sides equivalence")


def summary_ok(summary,plan,analysis,ref,path,data):
    import simulate
    fields(summary,"analysis plan scenarios verdict cells",path,"simulated")
    require(summary["analysis"]==plan["analysis"]==ref,path+" analysis binding")
    simulate.check_plan(plan,summary["plan"]["id"]+".json")
    rows = plan["scenarios"]
    require(simulate.admissible(rows,analysis["primary"]),path+" gates truth mode min_share")
    ids = [r["id"] for r in rows]
    distinct(ids,path+" plan scenarios")
    keys = [r["id"] for r in summary["scenarios"]]
    distinct(keys,path+" scenarios")
    require(set(keys)==set(ids),path+" scenarios incomplete")
    indexed = {r["id"]:r for r in summary["scenarios"]}
    statuses = []
    for row in rows:
        s = indexed[row["id"]]
        fields(s,"id kind verdict power mc_se reps stop",path+".scenarios","valid")
        require(s["kind"]==row["kind"] and type(s["reps"]) is int and
                0<=s["reps"]<=min(5000,plan["caps"]["reps"]),path+" kind/reps")
        if s["verdict"]=="pass":
            simulate.credible(row,plan,analysis["primary"],dict(executed=s["reps"],valid=s.get("valid",s["reps"]),
                              stop=s["stop"],rate=s["power"],mc_se=s["mc_se"]),path+" "+row["id"]+" ")
        statuses.append(s["verdict"])
    require(simulate.overall(rows,statuses)==summary["verdict"]=="pass",path+" gate verdict")
    cells = summary["cells"]
    require(isinstance(cells,list) and cells and
            len({(c["condition"],c["mechanism"]) for c in cells})==len(cells),path+" cells coverage")
    for cell in cells:
        fields(cell,"condition mechanism valid right wrong undecided rate ci threshold",path+".cells")
        require(cell["valid"]==cell["right"]+cell["wrong"]+cell["undecided"]>0,path+" cells denominator")
        same(cell["right"]/cell["valid"],cell["rate"],path+" cells rate")
        bounds = simulate.interval(cell["right"],cell["valid"])
        same(bounds,cell["ci"],path+" cells ci")
        threshold = float(plan["discriminate_min"])
        require(cell["threshold"]==("above" if bounds[0]>threshold else "below" if bounds[1]<threshold else "undecided"),
                path+" cells threshold")


    results,_ = simulate.run_scenarios(plan,analysis["primary"])
    simulate.verify_summary(summary,results,plan,path[:-5],data)


def bound_files(raw,launch,received=None):
    from check import csv_rows
    file = launch["assignment"].get("file")
    require(isinstance(file,str) and file in raw and
            list(next(iter(csv_rows(raw[file]).values())))==["assign_unit","group"],
            "launch.json assignment.file assign_unit group")
    for name,obj,paths in (("launch",launch,{file,"units.csv"}),
                           ("received",received,{"received.csv","attrition.csv"})):
        if obj is not None:
            require(isinstance(obj.get("hashes"),dict) and set(obj["hashes"])==paths and
                    all(k in raw and sha256(raw[k]).hexdigest()==obj["hashes"][k] for k in paths),
                    name+".json hashes file coverage")


def experiment_sources(experiment,p,snapshot,launch):
    """The experiment page and the protocol must name the same launch, exposure and data."""
    for key,used in (("launch",launch),("received",p.get("received")),("source",snapshot["source"])):
        require(not used or experiment[key]==used,"experiment.json "+key+" differs from protocol.json")


def lockable(p,registry,seen,bind=(),for_authorization=False):
    """Resolve each arm and recompute coverage, even when a summary claims pass."""
    from design import align
    from verify import utc,prior_samples
    resolve = registry.resolve
    reasons = []
    independence = "unverified"
    def reject_override(obj):
        if isinstance(obj,dict):
            require("primary" not in obj,"protocol.json primary override")
            for v in obj.values():
                reject_override(v)
        if isinstance(obj,list):
            for v in obj:
                reject_override(v)
    try:
        reject_override(p)
        fields(p,"schema origin hypothesis design arms stop_rule revision_criteria data caps reveal amends pilot_overlap",
               "protocol.json","launch received assignment")
        require(p["schema"]=="ariadne.protocol/v1" and p["stop_rule"].strip(),"protocol.json schema stop_rule")
        fields(p["origin"],"exploration branch reason","protocol.json origin")
        require(p["origin"]["branch"] and p["origin"]["reason"].strip(),"protocol.json origin branch reason")
        require(isinstance(p["origin"]["exploration"],list),"protocol.json origin exploration")
        registry.walk(p,"protocol.json")
        locked = utc(registry.data["story"]["revision"]["locked"])
        experiment = registry.data["experiment"]
        registry.walk(experiment,"experiment.json")
        confirmation = resolve(experiment["confirmation"],"research_decision","experiment.json confirmation")
        require(utc(confirmation["at"])<=locked,"domain_confirmed.json at after lock")
        require(confirmation["by"]=="researcher" and confirmation["target"]==experiment["domain"] and
                confirmation["kind"]=="unit_domain_confirmed" and confirmation["value"] is True,
                "experiment.json confirmation domain")
        fields(p["caps"],"attempts cost_micros minutes","protocol.json caps")
        require(all(type(v) is int and v>=int(k!="cost_micros") for k,v in p["caps"].items()),"protocol.json caps domain")
        fields(p["data"],"snapshot published_n","protocol.json data")
        snap = resolve(p["data"]["snapshot"],"snapshot","protocol.json snapshot")
        fields(snap,"source keys_sha256 files","snapshot.json")
        source = resolve(snap["source"],"dataset","snapshot.json source")
        from check import csv_rows
        from verify import digest
        distinct([f["path"] for f in snap["files"]],"snapshot.json files")
        for file in snap["files"]:
            content = registry.raw.get(file["path"])
            require(content and file["size"]==len(content) and file["sha256"]==digest(content),
                    "snapshot.json files size sha256")
        keys = sorted(csv_rows(registry.raw[snap["files"][0]["path"]]))
        require(digest(keys)==snap["keys_sha256"] and len(keys)==source["n"],"snapshot.json keys_sha256")
        require(all(sorted(item["formal_keys"])==keys for item in seen),"snapshot.json seen keys binding")
        # A caller may know less about a sealed pilot sample, never leave it out.
        require(all(any(all(item.get(k)==v or (k,item.get(k)) in (("domain",None),("complete",False))
                            for k,v in row.items()) for item in seen) for row in prior_samples(registry.data)),
                "pilot.json seen samples omit the sealed pilot")
        d = resolve(p["design"],"design","protocol.json design") if p["design"] else None
        require(1<=len(p["arms"])<=2,"protocol.json arms count")
        ids = [a["id"] for a in p["arms"]]
        distinct(ids,"protocol.json arms")
        for arm in p["arms"]:
            fields(arm,"id analysis simulation_result","protocol.json arms")
            a = resolve(arm["analysis"],"analysis","protocol.json analysis")
            require(a["design"]==p["design"],"protocol.json design analysis binding")
            check_analysis(a,d,arm["analysis"]["id"]+".json")
            ref = arm["simulation_result"]
            summary = resolve(ref,"simulation_result","protocol.json simulation_result")
            plan = resolve(summary["plan"],"simulation",ref["id"]+".json plan")
            summary_ok(summary,plan,a,arm["analysis"],ref["id"]+".json",registry.data)
        distinct([r["id"] for r in p["revision_criteria"]],"protocol.json revision_criteria")
        for r in p["revision_criteria"]:
            fields(r,"id arm comparison kind test evidence would_change","protocol.json revision_criteria")
            if r["kind"]=="mechanical":
                fields(r["test"],"metric op value","protocol.json revision_criteria.test")
                require(r["test"]["metric"] in ("estimate","se","ci_low","ci_high","n") and
                        r["test"]["op"] in ("<","<=",">",">="),"protocol.json revision_criteria test operator metric")
                checked_number(r["test"]["value"],"protocol.json revision_criteria test.value")
            else:
                require(r["test"] is None,"protocol.json judgment test")
            require(r["arm"] in ids and r["comparison"]=="primary" and r["evidence"] and r["would_change"]
                    and r["kind"] in ("mechanical","judgment"),"protocol.json revision_criteria arm comparison")
        rule = p["reveal"]
        fields(rule,"when at required absent absent_after","protocol.json reveal")
        require(rule["when"] in ("manual","all_judged","at") and rule["absent"] in ("wait","proceed_after"),
                "protocol.json reveal when absent")
        require((rule["when"]=="at")==bool(rule["at"]),"protocol.json reveal.at")
        require((rule["absent"]=="proceed_after")==bool(rule["absent_after"]),"protocol.json reveal.absent_after")
        if rule["when"]=="at":
            utc(rule["at"])
        if rule["absent"]=="proceed_after":
            utc(rule["absent_after"])
        if rule["when"]=="all_judged":
            require(rule["required"],"protocol.json reveal required")
        for r in rule["required"]:
            fields(r,"round seats","protocol.json reveal.required")
            round_doc = resolve(r["round"],"round","protocol.json reveal.required")
            distinct(r["seats"],"protocol.json reveal seats")
            require(set(r["seats"])<=set(round_doc["seats"]),"protocol.json reveal seat reference")
        launch_ref = None
        if d is not None:
            require(len(bind)<=1 and not (bind and p.get("launch")),"protocol.json bind_launch only once")
            launch_ref = bind[0] if bind else p.get("launch")
            if not launch_ref:
                assignment = p.get("assignment",{})
                require(assignment.get("unit") and assignment.get("seed") and assignment.get("method"),
                        "protocol.json launch or locked assignment required")
            if launch_ref:
                launch = resolve(launch_ref,"launch","protocol.json launch")
                bound_files(registry.raw,launch)
                if p.get("assignment"):
                    frozen = p["assignment"]
                    require(all(launch["assignment"].get(k)==v for k,v in frozen.items()),
                            "protocol.json bind_launch assignment seed")
                require(launch["design"]==p["design"] and launch["analysis"] in [a["analysis"] for a in p["arms"]],
                        "protocol.json launch design analysis")
            if for_authorization or p.get("received"):
                require(launch_ref and p.get("received"),"protocol.json launch received required")
                received = resolve(p["received"],"received","protocol.json received")
                bound_files(registry.raw,launch,received)
                require(received["launch"]==launch_ref,"received.json launch mismatch")
        experiment_sources(experiment,p,snap,launch_ref)
        overlaps = []
        independence = "new"
        for item in seen:
            keys = align(item["domain"],item["formal_domain"],item["normalize"],item["keys"],item["formal_keys"])
            if keys is None or not item["complete"]:
                independence = "unverified"
            elif keys:
                if independence!="unverified":
                    independence = "overlap"
                overlaps.append((item["source"],item["domain"],len(keys)))
        require(len(overlaps)==len(p["pilot_overlap"]),"protocol.json pilot_overlap coverage")
        for row in p["pilot_overlap"]:
            require((row["source"],row["domain"],row["count"]) in overlaps,"protocol.json pilot_overlap keys")
            overlaps.remove((row["source"],row["domain"],row["count"]))
            if not row.get("decision"):
                reasons.append("pilot_overlap decision")
            else:
                evidence = resolve(row["decision"],"research_decision","protocol.json pilot_overlap decision")
                require(row["decision"]==experiment["decision"],"experiment.json decision differs from protocol.json")
                require(utc(evidence["at"])<=locked,"overlap.json at after lock")
                require(evidence["target"]==row["source"] and evidence["value"] is True and evidence["by"]=="researcher"
                        and evidence["kind"]=="review" and row["domain"] in evidence["basis"],"protocol.json pilot_overlap researcher")
    except ValueError as exc:
        reasons.append(str(exc))
    except (TypeError,KeyError,AttributeError,IndexError,re.error) as exc:
        reasons.append("protocol.json invalid required field "+str(exc))
    return dict(decision(*reasons),independence=independence)


def validate_inputs(data,raw):
    """Only interface constraints and consistency checks. No fixed fixture answers."""
    from verify import digest,utc
    from simulate import random64,check_plan
    registry = fixture_registry(data,raw)
    for name in ("simulation","alt_plan"):
        check_plan(data[name],name+".json")
    for name,row in data.items():
        if not name.endswith(".csv"):
            registry.walk(row,name+".json")
    bound_files(raw,data["launch"],data["received"])
    for file,columns in (("units","observe_unit assign_unit"),
                         ("received","assign_unit received at reason"),("attrition","observe_unit stage reason"),
                         *((key,"observe_unit y") for key in ("simulation","failed","formal","independent"))):
        rows = data[file+".csv"]
        require(rows and all(list(r)==columns.split() for r in rows.values()),file+".csv header")
        if " y" in columns:
            from check import number
            for row in rows.values():
                if row["y"]:
                    checked_number(row["y"],file+".csv y")
    require(not any(r["y"] for r in data["failed.csv"].values()),"failed.csv low quality no valid responses")
    units = data["units.csv"]
    for file in ("formal.csv","simulation.csv","failed.csv"):
        require(units.keys()==data[file].keys(),file+" observe_unit population keys")
    relationships(data,raw)
    snap = data["snapshot"]
    require(snap["files"],"snapshot.json files empty")
    for f in snap["files"]:
        require(f["path"] in raw and f["size"]==len(raw[f["path"]]) and f["sha256"]==digest(raw[f["path"]]),
                "snapshot.json files path size sha256")
    source = registry.resolve(snap["source"],"dataset","snapshot.json source")
    require(snap["keys_sha256"]==digest(sorted(units)) and source["n"]==len(units),"snapshot.json keys_sha256 source.n")
    require(source["items_sha256"]==snap["files"][0]["sha256"],"source.json items_sha256")
    for name in ("launch","received"):
        for path,key in data[name]["hashes"].items():
            require(path in raw and key==digest(raw[path]),name+".json hashes "+path)
    launch = data["launch"]
    require(launch["assignment"]["file"] in launch["hashes"] and not launch["missing"] and
            launch["review"]["state"] in ("not_needed","approved") and launch["review"]["by"]=="researcher"
            and launch["handling"].strip(),"launch.json assignment file / review readiness")
    teams = data[data["launch"]["assignment"]["file"]]
    seed = launch["assignment"]["seed"]
    require(len(seed)==2 and all(type(x) is int and 0<=x<2**64 for x in seed),"launch.json seed")
    rng = random64(*seed)
    order = sorted(teams,key=lambda t:next(rng))
    groups = sorted({r["group"] for r in teams.values()})
    require(len(groups)==2 and all(teams[k]["group"]==groups[int(i>=len(teams)//2)] for i,k in enumerate(order)),
            "assignment.csv group seed ordering")
    require(data["received"]["protocol_version"]==data["story"]["protocol"]["version"],
            "received.json protocol_version")
    d = data["design"]
    require({m["id"] for m in d["mechanisms"]}==set(d["predictions"][0]["expected"]),"design.json mechanisms")
    for r in d["predictions"]:
        require(r["expected"].keys()==d["predictions"][0]["expected"].keys() and
                set(r["expected"].values())<={"+","-","0","unspecified"} and 0<r["alpha"]<1,
                "design.json predictions expected alpha")
    distinct([r["report_term"] for r in d["predictions"]],"design.json report_term")
    require(d["order"] and set(d["order"])==set("assign present check trust mediator outcome follow".split())
            and len(d["order"])==len(set(d["order"])),"design.json order")
    for file in ("analysis","alternative",*(["analysis_impute"] if "analysis_impute" in data else [])):
        a = data[file]
        path = file+".json"
        check_analysis(a,d,path)
        m,decl = a["manifest"],a["decl"]
        spec = m["reference"]
        require(m["schema"]=="ariadne.baseline/v1" and m["synthetic"] is True and
                spec["spec"]==m["spec"] and spec["kind"]=="output" and m["confirmation"] is None,
                path+" manifest spec reference")
        for step in m["steps"]:
            require(spec["commands"].get(step["name"])=={k:step[k] for k in ("workdir","pipeline")}
                    and m["extract"]["block"]["file"]==step["stdout"] and step["stdout"] in spec["files"]
                    and {m["extract"]["sample"]["file"],decl["output"]}<=set(step["outputs"]),
                    path+" manifest steps commands extract")
        for entry in m["files"]:
            if entry["role"]=="script":
                require(entry["path"] in raw and entry["sha256"]==digest(raw[entry["path"]]),path+" manifest script sha256")
            else:
                require(entry["role"]=="input" and entry["sha256"] is None and entry["rows"]["format"]=="csv",
                        path+" manifest files input")
        require(decl["schema"]=="ariadne.model-decl/v1" and decl["base"]["engine"] in decl["engines"] and
                decl["base"]["sample"] in decl["samples"],path+" decl schema engine sample")
        for engine in decl["engines"].values():
            require(any(r["name"]==engine["probe"] and r["argv"]==engine["argv"] for r in m["env_probes"])
                    and set(engine["files"])<={e["path"] for e in m["files"] if e["role"]=="script"},
                    path+" decl engines probe files")
    trial = data["trials"]
    script = trial["bad_script"]
    require(script["file"] in raw and digest(raw[script["file"]])==script["sha256"],"trials.json bad_script sha256")
    require(trial["controls"] and all(len(pair)==2 and type(pair[1]) is int and pair[1]>0 for pair in trial["controls"]),
            "trials.json controls seed identity")
    resume = trial["interrupted"]
    require(len(set(resume["completed"]))==len(resume["completed"]) and all(0<i<=resume["through"] for i in resume["completed"]),
            "trials.json interrupted completed")
    for name in ("simulation","alt_plan"):
        p = data[name]
        for r in p["scenarios"]:
            require(r["kind"] in {"null_effect","known_effect","missing","low_quality","misunderstood","imbalance","custom"}
                    and r["truth"]==r["params"]["effect"],name+".json scenarios kind truth")
    for name in ("simulation_result","alt_result"):
        v = data[name]
        require(v["simulated"] is True,name+".json simulated")
    for name in ("pay","recruit"):
        row = data[name]
        require(row["scope"]==registry.study["id"] and row["action"] in ("pay","recruit"),name+".json scope action")
    for name in ("domain_confirmed","overlap"):
        row = data[name]
        require(row["by"]=="researcher" and row["basis"] and row["reason"].strip() and row["value"] is True and
                utc(row["at"])<=utc(data["story"]["revision"]["locked"]),name+".json researcher decision basis time")
    require(data["domain"]["normalize"] in ("exact","trim","casefold"),"domain.json normalize")
    for row in data["alignment"]["findings"]:
        require(row["outcome_kind"] in ("intention","behaviour") and row["supports"].strip()
                and row["direction"] in ("+","-","0"),"alignment.json outcome_kind direction supports")
    require(data["pilot"]["issue"] in ("comprehension","manipulation","presentation","sample","scale"),
            "pilot.json issue")


def checked_number(text,path):
    from check import number
    try:
        return number(text)
    except ValueError as exc:
        raise ValueError(path+" decimal") from exc


def relationships(d,raw):
    """Cross-file relationships for the flat synthetic inputs, independent of premise values."""
    from verify import utc
    design,story,p = d["design"],d["story"],d["protocol"]
    exp = d["experiment"]
    require(all(x["assign_unit"] in d[d["launch"]["assignment"]["file"]] for x in d["units.csv"].values()),"units.csv assign_unit target")
    require(all(d[ref["id"]].get("action") in ("recruit","pay") for ref in exp["decisions"]),"experiment.json decisions action")
    require(len(exp["swap"])==2 and set(exp["swap"])<=d[d["launch"]["assignment"]["file"]].keys(),"experiment.json swap teams")
    require(d["launch"]["materials"] and design["material"] in d["launch"]["materials"] and
            d["launch"]["assignment"]["unit"] in ("team","person"),"launch.json materials or assignment unit")
    require(d["launch"]["review"]["document_sha256"] is None or
            d["launch"]["review"]["state"]=="approved","launch.json review document_sha256")
    require(len(d["alignment"]["findings"])==2,"alignment.json comparison requires two findings")
    require(d["blind"]["study"]==story["protocol"]["study"] and type(d["blind"]["study"]["synthetic"]) is bool,
            "blind.json study binding")
    require(d["hypothesis"]["synthetic"] is True and d["hypothesis"]["direction"] in ("positive","negative","zero")
            and d["hypothesis"]["statement"].strip(),"hypothesis.json synthetic direction statement")
    require(d["source"]["count_basis"] in ("captures","versions","latest") and
            d["source"]["deleted"] in ("include","exclude") and utc(d["source"]["as_of"])<=utc(story["revision"]["locked"]),
            "source.json count_basis deleted as_of")
    for k in ("domain_confirmed","overlap"):
        require(d[k]["supersedes"] is None or d[k]["supersedes"] in d,k+".json supersedes target")
    require(all(x["columns"] and set(x["columns"])<=set(next(iter(d["formal.csv"].values()))) for x in d["domain"]["sources"]),
            "domain.json sources columns")
    require(d["pilot"]["next_version"]>d["pilot"]["material"]["version"] and d["pilot"]["batch"] and
            d["pilot"]["change"].strip(),"pilot.json next_version change batch")
    require(d["domain"]["id"].strip(),"domain.json id")
    for key in ("analysis","alternative",*(["analysis_impute"] if "analysis_impute" in d else [])):
        a = d[key]
        path = key+".json "
        require(all(isinstance(x,dict) and "id" in x for x in a["comparisons"]),path+"comparisons reference")
        check_analysis(a,design,path)
        dec,m = a["decl"],a["manifest"]
        base = dec["base"]
        require(m["steps"] and 0<=dec["stage"]["step"]<len(m["steps"]) and
                0<=dec["stage"]["stage"]<len(m["steps"][dec["stage"]["step"]]["pipeline"]),path+"decl stage")
        variables = dec["variables"]
        needed = base["terms"]+[base["outcome"]]+base["fixed_effects"]
        require(set(needed)<=variables.keys() and (base["weights"] is None or base["weights"] in variables) and
                base["inference"]["se_type"] in ("cluster","iid","hc1") and
                base["products"] in ("original","reselect"),path+"decl base variables inference")
        require(all(k in ("--spec","--sample","--engine","--joint","--products","--vcov") for k in dec["flags"]),
                path+"decl flags")
        for var in variables.values():
            name = {"input":"formal.csv","assignment":d["launch"]["assignment"]["file"]}.get(
                var["source"],var["source"]+".csv")
            require(name in d and var["column"] in next(iter(d[name].values())),path+"decl variables source column")
        for spec in dec["samples"].values():
            require(set(spec["require"])<=variables.keys(),path+"decl samples.require")
        require(base["sample"] in dec["samples"],path+"decl sample")
        require(base["inference"]["cluster"]==d["launch"]["assignment"]["unit"] and
                (a["missing"]!="complete_case" or base["outcome"] in dec["samples"][base["sample"]]["require"]),
                path+"cluster unit / complete case outcome")
        for engine in dec["engines"].values():
            require(engine["files"],path+"decl engine files")
            try:
                match = re.fullmatch(engine["version"],m["reference"]["env"][engine["probe"]])
            except (KeyError,re.error):
                match = None
            require(match and len(match.groups())==1 and match[1]==match[0],path+"engine version env")
        require(m["study"].strip() and m["target"]["label"].strip() and
                all(type(s["timeout_seconds"]) is int and s["timeout_seconds"]>0 for s in m["steps"]+m["env_probes"]),
                path+"manifest study target timeout_seconds")
        files = {x["path"] for x in m["files"] if x["role"]=="input"}
        require({n+".csv" for n in [x["source"] for x in variables.values()]}<=files and
                files-{"input.csv","assignment.csv"}<=d.keys(),path+"manifest input source")
        require(all(x["role"] in ("original","support") and any(y.endswith("population.csv") for y in x["outputs"])
                    for x in m["steps"]),path+"steps role outputs")
        e = m["extract"]
        # The extractor must select the actual columns in the emitted estimate block.
        from check import block
        lines = block(dict(keys=["u"],estimate=1,se=.1)).splitlines()
        b = e["block"]
        try:
            start = [i for i,x in enumerate(lines) if re.search(b["start"],x)]
            end = [i for i,x in enumerate(lines) if re.search(b["end"],x)]
            require(len(start)>=b["start_occurrence"] and end and start[b["start_occurrence"]-1]<end[-1]
                    and all(any(re.search(pattern,x) for x in lines) for pattern in b["require"]),
                    path+"manifest.extract block start/end/require")
            require(e["n"]["occurrence"]==1 and re.search(e["n"]["line"],lines[0]) and e["n"]["field"]==2 and
                    e["estimate"]==dict(occurrence=1,term_field=1,estimate_field=2,se_field=3),
                    path+"manifest.extract estimate or n field")
        except re.error as exc:
            raise ValueError(path+"extract regex") from exc
        require(e["sample"]["key_cols"] and set(e["sample"]["key_cols"])<=next(iter(d["formal.csv"].values())).keys()
                and all(isinstance(x,dict) for x in e["fit"]),path+"extract sample key_cols fit")
        require(all(checked_number(x,path+"tolerance")>=0 for x in m["tolerance"].values()),path+"tolerance decimal")
        require(not m["reference"]["file_sha256"] and m["reference"]["values"] is None and
                m["reference"]["image"] is None,path+"reference template output")
    require(all(r["reason"] or r["received"]==d[d["launch"]["assignment"]["file"]][key]["group"]
                for key,r in d["received.csv"].items() if key in d[d["launch"]["assignment"]["file"]]),"received.csv deviation reason")
    require(all(d[k]["by"]=="researcher" and d[k]["amount_micros"]>=0 and d[k]["reason"].strip()
                for k in ("pay","recruit")),"experiment.json pay/recruit amount and reason")
    require(d["recruit"]["amount_micros"]==0 and d["pay"]["amount_micros"]<=
            len(d["units.csv"])*design["groups"]["price_micros"],"experiment.json recruit/pay budget")
    require(exp["notice"] and "不會執行" in exp["notice"],"experiment.json notice")
    require(len(d["material"]["versions"])>=3 and d["material"]["tone"]["by"] in ("researcher","assistant"),
            "material.json versions or tone.by")
    for row in d["material"]["versions"]:
        require(set(row["order"])=={"notice","time"} and len(row["order"])==2,"material.json display order")
    distinct(design["path"],"design.json path")
    nodes = {n for ref in design["mechanisms"] for n in d[ref["id"]]["nodes"]}
    require(design["target"]==design["path"][-1] and set(design["interventions"])<=nodes and
            {f["node"] for f in design["factors"] if f["kind"]=="manipulated"}==set(design["interventions"]),
            "design.json target interventions")
    for f in design["factors"]:
        require(f["levels"] and all(isinstance(x,dict) and x.get("operation","").strip() for x in f["levels"]),
                "design.json levels operation")
    for ref in design["mechanisms"]:
        m = d[ref["id"]]
        require(m["nodes"][0]==design["path"][0] and m["nodes"][-1]==design["target"] and
                m["mediator"] in m["nodes"] and m["edges"]==[a+"-"+b for a,b in zip(design["path"],design["path"][1:])],
                ref["id"]+".json nodes edges path")
    require(set(design["measures"])=={x["item"] for x in design["predictions"]} and
            all(x in nodes for x in design["controls"]+design["gaps"]),"design.json measures items or path controls")
    require(all(f["kind"] in ("measured","manipulated") for f in design["factors"]),"design.json factors kind")
    require({r["observation"] for r in design["predictions"]}>={"shared","unique"},"design.json observation references")
    for r in design["predictions"]:
        require(r["direction"] in ("two_sided","positive","negative","zero") and
                (r["measure"] is None or isinstance(r["measure"],dict)) and
                r["report_term"]==r["column"],"design.json prediction report_term measure direction")
    require(design["groups"]["exclude"]=="none" and design["groups"]["replace"]=="none" or
            bool(d["analysis"]["exclusions"]),"design.json groups exclude replace rules")
    for r in design["predictions"]:
        if r["equivalence"] is not None:
            require(len(r["equivalence"])==2 and r["equivalence"][0]<r["equivalence"][1],"design.json equivalence")
    require(d["variants"]["duplicate"]["source"] in {x["column"] for x in design["predictions"]},
            "variants.json duplicate source")
    t = d["trials"]
    require(len(t["equivalence"]["limits"])==2,"trials.json equivalence limits")
    require(t["vector"]["condition"] in {c["id"] for c in t["conditions"]},"trials.json vector condition")
    for name in ("simulation","alt_plan"):
        plan = d[name]
        require(plan["generator"]["kind"]=="team" and plan["caps"]["reps"]<=5000,name+".json generator caps")
        for s in plan["scenarios"]:
            ratio = s["params"].get("ratio")
            require(ratio is None or len(ratio)==len(design["factors"][0]["levels"]),name+".json ratio arms")
            expect = s["expected"]
            fields(expect,"mode class flag min_share sign",name+".json expected")
            allowed = {"estimates":set(),"fails":{"class","min_share"},"biased":{"sign","min_share"},
                       "flags":{"flag","min_share"}}
            require(expect["mode"] in allowed and {k for k,x in expect.items() if x is not None and k!="mode"}
                    ==allowed[expect["mode"]],name+".json expected mode")
    require(p["data"]["published_n"]==d["twins"]["published_n"],"protocol.json published_n")
    require(len(p["arms"])==len(story["revision"]["result"]),"protocol.json arms revision result")
    for k in p["revision_criteria"]:
        if k["test"]:
            test = k["test"]
            require(test["op"] in (">",">=","<","<=") and test["metric"] in ("estimate","se","ci_low","ci_high","n"),
                    "protocol.json revision_criteria test op metric")
            checked_number(test["value"],"protocol.json test value")
    checked_number(story["changes"]["threshold"],"story.json changes threshold")
    require((p["reveal"]["when"]=="at")==bool(p["reveal"]["at"]) and
            (p["reveal"]["absent"]=="proceed_after")==bool(p["reveal"]["absent_after"]),"protocol.json reveal timing")
    ids = {a["id"] for a in p["arms"]}
    require(story["correction"]["reason"].strip(),"story.json correction reason")
    require(all(story["correction"][key] in ids for key in ("selected","used")),"story.json correction arm")
    require(story["peek"]["scope"] in ("result","status") and story["peek"]["via"] in story["views"] and
            set(story["views"].values())<=d.keys() and all(story["changes"][k] in raw for k in ("code","data")),
            "story.json peek views changes reference")
    for r in story["requests"]:
        require(r["authorization"]==story["authorization"] and r["version"]==story["protocol"]["version"] and r["arm"] in ids,"story.json requests arm version")
    ops = story["operations"]
    for key,wanted in (("status","preview expose read_status"),("late_peek","done peek acknowledge reveal"),
                       ("copy_revoke","copy revoked start")):
        require(ops[key]==wanted.split(),"story.json "+key+" causal sequence")
    require(len(story["requests"])>=3 and story["requests"][0]==story["requests"][1] and story["requests"][2]!=story["requests"][0],
            "story.json requests idempotent retry and second id")
    require(story["candidate"]["entry"]=="baseline run" and story["candidate"]["field"] in ("confirm","simulated"),
            "story.json candidate baseline entry")
    require(all(type(a["window"]) is int and a["window"]>=0 and a["name"].strip() for a in story["actors"]),
            "story.json actors name window")
    require(all(x["label"] in ("blind","seen") for x in story["actors"]),"story.json actors label")
    require(story["rounds"]["submitted"] and all(len(x)==2 for x in story["rounds"]["submitted"]),"story.json rounds submitted pairs")
    for w in story["recovery"].values():
        require(all(e["arm"] in ids for e in w["events"]),"story.json recovery arm")
    twin = d["twins"]
    require(twin["token"].strip(),"twins.json token")
    require(len(twin["elapsed"])==2 and set(twin["statuses"])=={"succeeded","failed"} and
            set(twin["protected"])<={"sealed_round","sealed_set","protocol","validation"} and
            twin["published_n"]==p["data"]["published_n"],"twins.json elapsed statuses protected published_n")
    require(len({r["slot"] for pair in twin["pairs"].values() for r in pair["inputs"]})==1,
            "twins.json pairs slot")
    channels = set("color size order notification note arrow count judgment role log".split())
    require({x["channel"] for x in twin["pairs"].values()}==channels and all(len(x["inputs"])==2 and
            {r["direction"] for r in x["inputs"]}=={-1,1} for x in twin["pairs"].values()),"twins.json pairs channel inputs")
