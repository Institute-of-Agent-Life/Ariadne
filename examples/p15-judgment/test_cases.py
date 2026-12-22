"""Synthetic scenario pairs. No premises or answer file in the mutation path."""
import copy
import json
from pathlib import Path
import sys
import unittest

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))
import check
import panel
import twin
import records
from unittest.mock import patch
import policy
import replay
from common import Invalid, read, select, encode

# Each entry gives the input field, alternate value and optional named refusal.
PAIRS = {}


def group(name, **pairs):
    for keys, change in pairs.items():
        for key in keys.split("__"):
            PAIRS[name+"."+key.replace("_at_",".")] = change


group("panel",
    ranking=("scores.甲.0",0), hundred=("change",95), missing=("missing","我"),
    blind=("blind.known","Codex"), controls__styles=("texts.1","不限新版"),
    attributes=("factors.1",["署名"]), agreement__agreement_count=("opinions.0","先查"),
    follow=("permissions.0",True), follow_origin=("opinions.0","先查"),
    details=("reasons.1","混記"), verifiable__follow_checks=("predictions.1","混記"),
    from_review=("review","invalid"), memory=("series.1.material","資料乙"),
    paused_paper=("paper.1","停止"), track_back=("filter.version","v2"),
    rubric_groups=("rubrics.1","準確","rubrics"), self_unchanged=("labels.2","Claude Code","labels"),
    supported=("finding","顯著"), unsupported=("reasons.1","混記"),
    hidden=("reveal","2025-01-02T00:00:00Z","submit"),
    original=("scores.甲.1",101,"scores"), mainline=("opinions",[],"opinions|reasons"))

group("rounds",
    blind__isolated=("shared",["問題","舊意見"]),
    exposure__matched__valid_arms=("arms.without",["問題","舊意見"]),
    extra_invalid=("extras.0","問題"), exposed=("old",[]),
    formal=("confirmed",True), diagnosis__supplemental=("supplement",[]),
    dialogue=("response.2","已有證據"), direction_only=("opposite.1.1","僅新版"),
    confounded=("extra","問題"), other_rounds=("other",["open"]),
    default=("requested",["limited"]), leak__leak_valid=("leaked","理由"),
    no_history__own_only=("attempts.1.revisit","他人的判斷","revisit"),
    history_sizes=("conditions.0",["理由"]), reconsider=("attempts.11.revised","推廣"),
    parallel=("triggers.0","一般"), paused_others=("paused",None),
    separated__no_overwrite=("preference.2","甲"), disagreement=("attempts.7.revised","限新"),
    unchanged=("other.0","outcome"), export_isolated=("opposite.0.0","實際"),
    clean=("attempts.0.received",["問題","證據","結果"]),
    receipts=("attempts.0.received",["問題","結果"]),
    discussions__isolated_modes=("modes.1","free","modes"),
    discussion_hidden=("discussion_reads.1.read",True,"discussion_reads"),
    transitions__distinct__replay_once=("log.1.op","seal","log"),
    causal=("attempts.1.session","S00","session"),
    contaminated=("arms.without",["問題","舊意見"]))

group("stop",
    active=("progress.1",15), alternate=("series.0","01"*7),
    volatile=("series.1","0"*24), converged=("series.2","0"*20),
    budget=("budgets.0",4), continuing=("series.4","-----"),
    failures=("series.3","0----"), pairs=("pair.0.0",0),
    paused_both=("paused.1",False), resumed=("modes.1","fixed"),
    unpaired=("pair.0.2",1), priority=("window",0,"window"),
    counts=("series.3","0----"))

group("branches",
    adjacent=("graph.決定",["欄義","鄰句"]), adopted__missing__without_choice=("confirmed",True),
    alternatives=("planned.0.executed",True), arms=("intervention.0",["先查"]),
    attribution_versions__versions=("links",["stated"]), temporal=("links",["stated"]),
    comparable=("evidence.2.1","鬆"), counter=("explanations.0.against",[]),
    decision=("positions.3","甲"), divergence=("paths.1.0","甲"),
    disputed_steps=("paths.1.0","甲"), convergence=("paths.1.2","甲"), early=("opposite","2025-01-06T00:00:00Z"),
    edit_isolated=("edit",0), factors=("changes.0.0",0),
    hidden=("reads.copy",["論文"],"reads.copy"),
    joint=("explanations",[]), matched=("intervention.3",["先查"],"intervention"),
    numbers=("planned.1.value",2,"planned.value"),
    original=("supply.0","2025-01-02T00:00:00Z"),
    origins=("origin_types.0","event"), real_cases=("after.1.choice","停","after"),
    rediscovered=("rediscovery.at","2024-12-03T00:00:00Z","rediscovery.at"),
    removed=("graph.論文",["欄義"]), same_start=("starts.2",1,"starts"),
    tone=("tone.1","請用新版"), trace=("graph.決定.0","日誌"),
    traceable=("planned.1.evidence","鄰句"), unaffected=("after.0.state","stopped","after"),
    uncertain=("clocks.0",2), unresolved=("paths.1.1","乙","paths"),
    waiting=("choices.0","explore"))

group("habits",
    admin_error=("views.4","full"), admin_only=("views.2","full"),
    after__reopened=("edits.0",["討論"]), auto_restore=("supersedes.old",[]),
    cache=("cache.now.0","2025-01-04T00:00:00Z"),
    cli_allowed=("cli.0","edit","cli"), cli_block=("cli.1","revoke","cli"),
    confirmed_disabled=("judgments.0.confirmed",False),
    dedup=("decision_seq",1), difference=("feedback.4.layout_id","inline"),
    digest_reject=("line_refs",{"s0":"feedback.jsonl#1@"+"0"*64},"feedback.s0 line sha256"),
    direct=("judgments.1.cites.0","s1"), fallback=("cache.timeout",3),
    fallback_order=("layouts.0","top","preview.candidates"), followed=("events",[]),
    history=("edits.1",[]), inferred_separate=("judgments.0.statement","当时我在写理论解释"),
    legacy_system=("legacy.note","我選擇"), lock=("locks.0",["confirm","revoke"]),
    manual=("finished","2025-01-09T00:00:00Z"), missing=("legacy.orphan","s0"),
    moved=("history.0.2","ignored"), new_study=("include_new",True),
    no_dnd=("settings.dnd",True), no_reason=("feedback.1.response","rejected"),
    old_node=("legacy.node","討論"), old_suppression=("legacy.responses.1","accepted"),
    ordered=("feedback.1.seq",1,"feedback.seq"), p09=("history.0.2","invalid","history"),
    partial=("supersedes.old",["乙"]), questioned=("events",[]),
    recompute=("rules",[2]), recovered_restricted=("locks.2",["commit","crash","recover"]),
    refresh=("settings.scenario","write_draft/difficulty"),
    reminders=("decision_seq",1), restricted=("judgments.2.cites.0","s1"),
    revoked=("views.3","none"), said=("reason.1.origin","system"),
    same_context=("preview_models",["m2","m1","m3"]), shrink=("edits.1",["討論"]),
    signals=("signals.0","unknown","signals"), similar_elsewhere=("feedback.4.layout_id","inline"),
    similar_here__study_visible=("feedback.2.layout_id","inline"),
    single=("initial_feedback",["rejected","rejected"]), states=("decisions.h2","kept"),
    stored=("preview.output_before",["side","inline","bottom"]), summary=("views.1","full"),
    summary_effect=("views.1","none"), this_only=("modes",["review"]),
    unblocked=("history.0.0","invalid","history"), undo=("edits.2",["比較"]),
    unknown=("feedback.2.at","2025-01-02T00:00:00Z"), unregistered=("rules",[1,2]))

group("gate",
    absent=("owner","invalid","owner"), affected=("revoke","乙"), allowed=("operations.1","read"),
    automatic=("identities.3","researcher","identities"), debits=("usage.1.1","u2"),
    disabled=("operations.7","settle"), downgrade=("grants.0.1",2,"grants"),
    expired=("now","2025-01-07T00:00:00Z"), group=("modes.0","seat"),
    idempotent=("batch.0","cancelled"), inherited__replay__spoof__tools=("role","researcher"),
    internal=("internal.0","item_opened"), interrupt=("handoff.3.1",1),
    invalid=("token_valid",True), invalidated=("states.1","enabled"),
    lookup=("lookup.0","not_found"), missing=("guard.2","approve","guard"),
    opened__public=("opened.1","answered"), own=("outputs.1","approve"),
    owner_denied=("access.0","grant","access"), points=("states.1","enabled"),
    protection=("protects.0.1",True), recovered=("registered",[],"registered"),
    remaining=("cancel",1), renewed=("grants.1.1",1,"grants"), resolve=("operations.6","blocked"),
    sealed=("protects.0.1",True), settled=("states.1","enabled"),
    unknown=("resolver","requery"), unrelated=("grants.2",["甲",1]), waiting=("batch.0","cancelled"))

group("action",
    conflict=("deadline",20), helper=("episodes.3.helper",[101]), history=("offline",[]),
    not_due=("plan.1",90), original=("sealed_plan",1), reassessment__revised=("offline",[]),
    restart=("checks.9.2",[60]), resumed=("checks.9.1",[1]),
    stages=("episodes.0.stop",[60]), uncertain=("episodes.0.want",None),
    unknown=("episodes.2.stop",[8]), progress=("episodes.3.stop",[12]),
    first=("episodes.1.start",7), unique=("forecast_experiences",["預試","補記","預試"]),
    priority=("forecasts.0.0","other","forecasts"))

group("cross",
    full=("cells.0.output.0",0), history=("versions.1",1,"versions"),
    inputs_different=("cells.1.visible",["研一"]), interaction=("joint.1.1",0),
    not_run=("available.0",True), pair=("joint.1.0",0),
    plan=("confirmed.0",True), dispatch=("confirmed.1",False),
    raw_warning=("joint.1.1",0), same_design=("cells.1.output",[],"output"),
    selected=("selected",4,"selected"), unavailable=("available.0",True),
    usage=("budgets.1",16), valid_only=("joint.1.1",0),
    empty=("sparse.0",1), redesign=("versions.1",1,"versions"),
    version_missing=("versions.1",1,"versions"),
    personal=("early_answer",1), statuses=("cells.0.output.0",None,"output"))

group("twin",
    resumed_open=("states.1",["postpone"]),grid_n=("grid.1.0",None),
    after_group=("action_at_reveal.1",3), blank=("blank",5,"blank"),
    blocked=("states.0",["answer","skip"],"states"), candidates=("subjects.1","期限"),
    chronological__late=("schedule.3","2025-01-01T00:00:00Z","schedule"),
    correct__matched=("early.0",1), different=("early.1",0),
    direct__indirect__rerun=("choices.0","exclude"), excluded=("choices.1","include"),
    excluded_unknown=("unknown","2025-01-01T00:00:00Z"),
    future=("forecast.1","研一","forecast_log.period"), grid=("grid.0.1",None),
    hidden__readings=("projections.2","leak","projections"),
    history=("schedule.5","2025-01-01T00:00:00Z","schedule"),
    leaked=("summary","沒有答案"), note_leak=("note.text","沒有答案"),
    legal=("states.1",["postpone"]), new_set=("versions.1",1,"version"),
    old_intact__late_found=("note.ingested_at","2025-01-01T00:00:00Z"),
    opened=("action_at_reveal.1",0), orphan=("orphan_event",True),
    peek=("reasons_shared.1","期限"), pending=("choices.0",None),
    preview_versions=("binding.0","other","binding"),
    prospective_pair=("schedule.1","2025-01-09T00:00:00Z","schedule"),
    reason_pair=("reasons.0.0","測量"), recorded=("grid.0.2","2025-01-19T00:00:00Z"),
    remaining=("budgets.0",4), reset=("before_start_edit",False),
    retained_forecasts=("forecast_log.2.version",1,"forecast_log.version"),
    forecast_changes=("forecast_log.1.choice",0),
    before_answer=("before_routes.2","choice","before_routes"),due_sealed=("due_routes.2","choice","due_routes"), stale=("binding.1","other","binding"),
    trace=("today","合併"), unanswered=("unanswered","合併"),
    visible=("cutoffs.1","2025-01-04T00:00:00Z"))

group("decisions",matrix=("actors.http","researcher","simulation_cannot_decide"),
      dagger=("actors.cli","researcher","simulation_cannot_decide"))


def indexed(group, name, changes):
    for n, change in enumerate(changes):
        PAIRS[f"{group}.{name}.{n}"]=change


indexed("habits","cache",[PAIRS["habits.cache"],("cache.stream.1",True),("cache.last","2025-01-01T00:00:00Z")])
indexed("habits","conflicts",[("conflict.0.1","甲"),("conflict.1.3","down"),("conflict.2.3","up")])
indexed("habits","remaining",[("counts.0",3),("counts.1",2)])
indexed("habits","updates",[("versions.0.1","none"),("versions.1.1","down")])
indexed("habits","base_only",[("transitions.0.1","confirmed"),None,("transitions.2.0","undecided")])
indexed("habits","revoke",[("restore.old","leave_empty"),("restore.another","restore")])
indexed("habits","ranking",[("judgments.0.confirmed",False),("in_scope",True),("events",[])])
indexed("gate","budget",[("budgets.0.0",5),("budgets.1.1",5),("budgets.2.1",4)])
indexed("gate","released",[("handoff.0.0",True),("handoff.1.1",2),("handoff.2.1",1)])
indexed("gate","protection",[("protects.0.1",True),("protects.1.1",True)])
indexed("gate","lookup",[None]*3+[("guaranteed.3",False),("guaranteed.4",True),("lookup.5","finished")])
indexed("action","checks",[
    ("checks.0.3",None),("checks.1.1",[]),("checks.2.3",14),
    ("checks.3.1.1",16),("checks.4.2",[]),("checks.5.2",[8]),
    ("checks.6.2",[60]),("checks.7.1",[1]),("checks.8.2",[10]),None,
    ("checks.10.1.1",15),("checks.11.2",[10])])
indexed("twin","classes",[("classification.0.0",True),("classification.1.1",False),None,
                           ("classification.3.0",True)])
indexed("twin","ready",[("marked.0",[[1,1]]),("marked.1",[])])
for i in range(4):
    PAIRS[f"branches.factors.{i}"]=(f"changes.{i}.{i%3}",0)
    indexed("twin",f"matched.{i}",[(f"early.{i}",[1,0,1,0][i]),(f"reasons.0.{i}","測量"),
                                  (f"recent.{i}",[1,1,0,0][i])])

PAIRS.update({
    "habits.lock.2":("locks.2",["commit","revoke","recover"],"locks.revoke"),
    "cross.usage.0":("budgets.0",4),
    "panel.memory.filtered":("task","other"),
    "panel.memory.unknown":("series.2.version","v2"),
    "panel.memory.cases":("series.1.material","another"),
    "panel.attributes.0":("factors.0",["證據"]),
    "panel.attributes.1":("factors.1",["署名"]),
    "panel.ranking.counts":("exposures",[dict(seat="Codex",kind="result")]),
    "panel.follow.1":("permissions.1",False),
    "V152/01":("cells.0.output.0",dict(state="done",output=1,leaked=True)),
    "V152/02":("cells.0.output.0",dict(state="done",output=1,leaked=True)),
    "NA/15#4":("cells.0.output.0",dict(state="done",output=1,visible=[])),
    "NB/13#1":("references.0.0",None),
    "NB/13#4":("cells.0.output.0",dict(state="done",output=1,inputs_sha256="0"*64)),
    "NB/13#5":("cells.0.output", [dict(state="done",output=1,leaked=True),dict(state="done",output=1,graded=False)]+[1]*9+[0]*9),
    "NB/13#6":("cells.0.output.0",dict(state="failed",reason="interrupted")),
    "V141/02":("receipts",{"branch":{"choice":"先核查"}},"receipts.branch"),
    "V154/02":("receipts",{"preview":{"choice":"先核查"}},"receipts.preview"),
    "NA/16#64":("receipts",{"list":{"choice":"先核查"}},"receipts.list"),
    "NA/08#1":("receipts",{"show":{"answer":"先核查"}},"receipts.show"),
    "NA/08#2":("receipts",{"stream":{"answer":"先核查"}},"receipts.stream"),
    "NA/08#3":("receipts",{"cost":{"answer":"先核查"}},"receipts.cost"),
    "NA/08#4":("receipts",{"notice":{"answer":"先核查"}},"receipts.notice"),
    "NA/08#5":("receipts",{"export":{"answer":"先核查"}},"receipts.export"),
    "cross.full.common":("references.0.0",None),
    "branches.waiting.1":("choices.1","wait_me"),
    "branches.waiting.2":("choices.2","fix_original"),
    "rounds.contaminated":("arms.without",["問題","舊意見"]),
    "rounds.receipts":("attempts.0.received",["問題","證據","結果"]),
})


indexed("habits","suppression",[("history.0.2","accepted"),("history.1.2","accepted"),("history.2.2","manual_apply")])
PAIRS.update({"N0/07#5":("actors.export","researcher","simulation_cannot_decide"),
              "NA/16#92":("actors.tool","researcher","simulation_cannot_decide")})


# Expected effects on the changed input. These are independent of the oracle
# for the unmodified input. Paths here address the returned result, not a file.
EFFECTS = {
    "habits.single":1, "habits.single_down":False,"habits.same_context":False,
    "habits.said":[],"habits.followed":0,"habits.direct":["h1"],
    "habits.states":[["h1"],["h2","h3"],[]],"habits.history":[2,0,0],
    "habits.reopened":["討論"],"habits.shrink":["比較"],"habits.undo":False,
    "habits.partial":[["甲"],["丁"]],"habits.revoke.0":["乙"],"habits.revoke.1":["丁","丙"],
    "habits.conflicts.0":"correction_conflict","habits.conflicts.1":"correction_conflict",
    "habits.conflicts.2":"ok","habits.ranking.1":["inline","bottom","side"],
    "habits.ranking.2":["inline","bottom","side"],"habits.recovered_restricted":False,
    "habits.reminders":[True]*3,"habits.manual":False,"habits.no_reason":False,
    "panel.ranking.counts":[9,7],"panel.memory.filtered":0,"panel.memory.cases":2,
    "panel.memory.unknown":1,"panel.paused_paper":False,"panel.track_back":False,
    "panel.agreement":["乙"],"panel.supported":["乙"],"panel.unsupported":[],
    "panel.verifiable":[True,True],"panel.follow_checks":[False,True,False,True],
    "panel.styles":[False,True,True],"panel.attributes.0":"證據","panel.attributes.1":"署名",
    "rounds.disagreement":1,"rounds.exposed":False,"rounds.isolated":False,
    "rounds.leak_valid":True,"rounds.valid_arms":2,"rounds.exposure":["treatment","contaminated","treatment"],
    "rounds.default":["limited"],"rounds.separated":["乙","甲","甲"],
    "stop.volatile":["stable_share",16,False],"stop.converged":["stable_share",16,False],
    "stop.budget.0":"continue","stop.alternate":["continue",14,False],
    "stop.failures":["continue",5],"stop.pairs":[1,-1],"stop.resumed":4,
    "branches.adjacent":"stated","branches.divergence":1,"branches.disputed_steps":[1,2],
    "branches.convergence":1,"branches.without_choice":"丙","branches.adopted":True,
    "twin.ready.0":True,"twin.ready.1":False,"twin.resumed_open":[2],"twin.opened":[],
    "twin.grid_n":8,"twin.forecast_changes":[False,False],"twin.pending":True,
    "twin.rerun":[0,0],"twin.excluded":False,"twin.note_leak":False,
    "twin.correct":["丁"],"twin.different":["丙"],"twin.indirect":[],"twin.direct":[],
    "cross.full.correct":[10,13,15,18],"cross.full.pp":[15,15,25,25,0],
    "cross.plan":[4,4],"cross.dispatch":[0,0],"cross.pair":[1,-100],
    "cross.usage.0":[1,4],"cross.usage.1":[4,16],"cross.empty":0,
    "action.unique":2,"action.progress":"對","action.helper":None,"action.reassessment":[None,None],
    "action.uncertain":"首次可證實的偏離，之前有未知階段","action.restart":["錯",[]],
    "NB/13#1":"no_reference","NB/13#4":"invalid_inputs","NA/15#4":"invalid_inputs",
    "NB/13#6":19,"V152/01":"leaked","V152/02":19,
}
for i in range(4):
    EFFECTS[f"twin.matched.{i}.0"]=[i in (1,2),True]
    EFFECTS[f"twin.matched.{i}.1"]=[True,True]
    EFFECTS[f"twin.matched.{i}.2"]=[False,False]


def pair_for(item):
    field=item["input"]
    return PAIRS.get(item["id"],PAIRS.get(field, PAIRS.get(".".join(field.split(".")[:2]))))


def replace(d, path, value):
    keys=path.split(".")
    for part in keys[:-1]:
        d=d[int(part)] if isinstance(d,list) else d[part]
    d[int(keys[-1]) if isinstance(d,list) else keys[-1]]=copy.deepcopy(value)


DOCS={k+".json":read(ROOT/(k+".json")) for k in check.FUNCTIONS}



# Explicit legal controls. A broken contract remains a separate negative case.
REFUSALS={k:v for k,v in PAIRS.items() if v and len(v)==3}
PAIRS.update({
    "action.unknown":("episodes.2.work",list(range(1,92,10))),
    "branches.rediscovered":("rediscovery.at","2025-01-04T00:00:00Z"),

    "branches.numbers":("planned.1",dict(model="估計",sample="僅新",evidence="欄義",executed=True,value=2)),
    "cross.history":("versions",[1]),
    "gate.absent":("original_owner","甲"),
    "gate.downgrade":("rights_log.0.source","乙"),
    "gate.renewed":("rights_log.0.version",2),
    "gate.unrelated":("grants.2",["甲",1]),
    "gate.owner_denied":("owner",None),
    "gate.recovered":("batch",["waiting"]),
    "habits.fallback_order":("layouts",["bottom","inline","side"]),
    "habits.lock.2":("locks.2",["revoke","confirm"]),
    "habits.unblocked":("feedback",["rejected","rejected"]),
    "panel.track_back":("series",["追查","版本"]),
    "panel.rubric_groups":("rubrics",["準確"]),
    "rounds.discussions":("modes",["free","limited","swap"]),
    "rounds.transitions":("log","skip materials"),
    "rounds.own_only":("rounds","omit outcome"),
    "rounds.no_history":("rounds","omit outcome"),
    "twin.retained_forecasts":("forecast_log","omit last"),
    "twin.prospective_pair":("states","skip all"),
    "twin.future":("forecast",["研一"]),
    "twin.blocked":("states","skip reveal"),
    "twin.matched.1.2":("early.1",0),
    "N0/14#1":("rubric","準確"),
    "NA/15#2":("selected",1),
})
for i in range(4):
    PAIRS["branches.factors."+str(i)]=("changes",[i,(i+1)%4])
PAIRS["branches.factors"]=("changes",[0,1])
for i in (0,1,2,4):
    PAIRS["gate.points."+str(i)]=("checkpoints",i)
for i in (0,3,6,7,10):
    PAIRS["NA/08#"+str([0,3,6,7,10].index(i)+1)]=("protects.0.1",True)

# Invariants have no contrary valid value. Exercise a defect at its producer
# with the same valid input, retaining any separate malformed-input test.
INVARIANTS={
    "action.priority":("verdict","precedence"),
    "stop.priority":("stopping","precedence"),
    "branches.hidden":("branches",'removed.isdisjoint(names)','removed.isdisjoint(names+[origin])'),
    "branches.matched":("branches","arms[1]+arms[2]==arms[3]","arms[2]+arms[1]==arms[3]"),
    "branches.edit_isolated":("fork",'return True','return before==after'),
    "branches.unaffected":("fork",'return True','return before==after'),
    "branches.real_cases":("fork",'dict(simulated=True,arm=row)','dict(simulated=False,arm=row)'),
    "branches.same_start":("fork",'r["start"]==week','r["start"]==week+1'),
    "branches.unresolved":("branches","paths[0]!=paths[1]","paths[0][-1]!=paths[1][-1]"),
    "cross.same_design":("cross","set(column)==set(questions)","set(column)==set(questions[1:])"),
    "cross.selected":("cross","len(refs)==len(questions)","len(refs[1:])==len(questions)"),
    "cross.version_missing":("binding_trace",'version=max(d["versions"])+1','version=min(d["versions"])'),
    "decisions.dagger":("decisions",'decide("simulation","habit edit")','decide("researcher","habit edit")'),
    "decisions.matrix":("decisions","if exists else","if exists and via!=CHANNEL else"),
    "gate.automatic":("gate",'decide("system")','decide("researcher")'),
    "gate.missing":("gate","decide(None,op)","decide('system',op)"),
    "habits.cli_allowed":("habits",'len(set(d["cli"]))','len(set(d["cli"])-{"attach"})'),
    "habits.cli_block":("habits",'decide("researcher","habit edit")','decide("researcher","habit list")'),
    "habits.digest_reject":("habits","!=digest(terminal[k])","!=digest(shown[k])"),
    "habits.ordered":("habits","records==reorder","records==reorder[::-1]"),
    "habits.p09":("p09","rejects+=1","rejects+=0"),
    "habits.signals":("habits",'len(set(d["signals"]))','len(set(d["signals"])-{"revoke"})'),
    "habits.stored":("habits",'encode(original)==encode(preview["output_before"])',
                     'encode(advised(edits[0]))==encode(preview["output_before"])'),
    "panel.hidden":("panel",'hidden=[utc(t)<utc(d["reveal"])','hidden=[utc(t)<utc(d["submit"][-1])'),
    "panel.mainline":("panel",'unchanged=original==encode([scores,d["decision"]])',
                      'unchanged=original==encode([scores,d["opinions"][-1]])'),
    "panel.original":("panel","unchanged=original==encode([scores","unchanged=original==encode([altered"),
    "panel.self_unchanged":("panel",'authors[target]!=d["labels"][-1]','authors[target]!=d["labels"][1]'),
    "rounds.causal":("rounds",'causal=len(reconsider)>1 and len(set(exposure))==1',
                     'causal=bool(reconsider)'),
    "rounds.discussion_hidden":("rounds",'any(r["read"] for r in d["discussion_reads"]','any(not r["read"] for r in d["discussion_reads"]'),
    "rounds.distinct":("rounds","set(map(encode,writes.values()))","set(r['actor'] for r in writes.values())"),
    "rounds.isolated_modes":("experiments","not set(first)&set(second)","not set(first)&set(first)"),
    "rounds.no_history":("visibility",'if round_index and stage=="lookback"','if stage=="lookback"'),
    "rounds.replay_once":("write_round","retry"),
    "twin.before_answer":("twin",'before_answer=protected("before_routes",{"list","notice","branch"})',
                         'before_answer=protected("before_routes",{"list","notice","branch"}) and "choice" in channels["branch"]'),
    "twin.due_sealed":("twin",'due_sealed=protected("due_routes",{"question","notice","preview"})',
                      'due_sealed=protected("due_routes",{"question","notice","preview"}) and "choice" in channels["preview"]'),
    "twin.blank":("twin",'blank[d["blank"]]=None','blank[d["blank"]]=reasons[0][d["blank"]]'),
    "twin.chronological":("twin","times==sorted(times)","times[::-1]==sorted(times)"),
    "twin.hidden":("twin","hidden=times[2]<reveal","hidden=times[2]<times[1]"),
    "twin.history":("twin","history=times[-1]>reveal","history=times[1]>reveal"),
    "twin.late":("twin","late=times[-1]>times[2]","late=times[1]>times[2]"),
    "twin.new_set":("twin",'len(set(d["versions"]))>1','len(set(d["versions"][:1]))>1'),
    "twin.preview_versions":("twin","preview_versions=0","preview_versions=len(candidates)"),
    "twin.readings":("twin"," for row in sealed)"," for row in sealed[1:])"),
    "twin.stale":("amend_binding","dict(was,**{k:None})","was if k=='graph' else dict(was,**{k:None})"),
}

# Complete changed cells (remaining cells are checked against the control).
EFFECTS.update({
    "action.uncertain":["首次可證實的偏離，之前有未知階段",None,None],
    "action.conflict":False,"action.first":["continue",None,None],"action.history":1,
    "action.not_due":"未知","action.original":110,"action.resumed":[],"action.revised":False,
    "action.stages":[["對","對","對","錯"],["對","對","對","錯"],["對","未預測","未預測","未預測"]],
    "action.stages.1":["對","對","對","錯"],"action.unknown":"對",
    "branches.alternatives":["僅新"],"branches.arms":[[False,True],[True,False],[False,True],[True,True]],
    "branches.arms.0":[False,True],"branches.attribution_versions":1,"branches.comparable":False,
    "branches.counter":1,"branches.decision":"甲","branches.early":False,
    "branches.factors":[["時間"],["期限"],["協助"],["期限","時間","協助"]],
    "branches.joint":0,"branches.missing":"已核","branches.original":False,"branches.origins":3,
    "branches.removed":["摘要","改判","發言"],"branches.temporal":"有證","branches.tone":[True,True],
    "branches.trace":["日誌","發言","改判"],"branches.traceable":1,"branches.uncertain":False,
    "branches.versions":1,"branches.waiting":[2,"丙",2],"branches.waiting.0":2,
    "branches.waiting.1":"waiting_choice","branches.waiting.2":"丙",
    "branches.numbers":[2],"branches.rediscovered":["獨立核查",4],"branches.real_cases":5,
    "cross.history":False,"cross.full.common":["q%02d"%i for i in range(1,20)],
    "cross.inputs_different":False,"cross.interaction":2,"cross.not_run":[None,1,1,None],
    "cross.pair.1":-100,"cross.personal":"可比較","cross.raw_warning":False,
    "cross.unavailable":10,"cross.usage":[[2,8],[4,16]],"NA/15#2":[False,True,True],
    "N0/14#1":[True,False,True],
    "NB/13#5":{"q%02d"%i:("leaked" if not i else "unscored" if i==1 else "valid") for i in range(20)},
    "decisions.dagger":["preview_requires_desktop","preview_requires_desktop","ok"],
    "gate.affected":[False,True],"gate.allowed":["export","delete"],"gate.debits":2,
    "gate.disabled":[],"gate.inherited":"researcher","gate.internal":1,"gate.interrupt":"ready",
    "gate.invalid":"simulation_cannot_decide","gate.lookup":["released","running","finished","released","reserved","await"],
    "gate.lookup.3":"reserved","gate.lookup.4":"released","gate.lookup.5":"finished","gate.opened":[0,1],
    "gate.own":[True,False],"gate.protection":[True,False,True],"gate.public":["group_started","item_opened","item_opened"],
    "gate.released.0":0,"gate.released.1":0,"gate.released.2":5,"gate.remaining":2,
    "gate.replay":"cached","gate.settled":[2,True],"gate.spoof":"ok","gate.unknown":[5,True],
    "gate.waiting":1,"gate.owner_denied":0,"gate.recovered":[1,0],"gate.missing":["researcher_required"]*4,
    "habits.admin_error":None,"habits.after":["inline","side","bottom"],"habits.difference":["節點"],
    "habits.fallback":["習慣暫不可用"],"habits.lock":["published"]*3,"habits.lock.2":"restricted",
    "habits.missing":None,"habits.moved":[True,False,False,False,False],"habits.old_node":"討論",
    "habits.partial.0":["甲"],"habits.questioned":[],"habits.ranking.0":["inline","side","bottom"],
    "habits.recompute":["僅快照","僅快照","相同"],"habits.recompute.2":"相同",
    "habits.refresh":[False,False],"habits.restricted":[],"habits.revoked":None,"habits.similar_elsewhere":[],
    "habits.similar_here":[],"habits.study_visible":[],"habits.this_only":["h1","h2","h3"],
    "habits.unknown":[False,True],"habits.updates.0":"needs_review","habits.updates.1":"active",
    "habits.fallback_order":["bottom","inline","side"],"habits.cli_allowed":4,"habits.cli_block":"ok",
    "habits.signals":6,"panel.track_back":[["追查","版本"]],"panel.agreement_count":1,
    "panel.attributes":["署名","署名"],"panel.controls":3,"panel.follow":["混記","混記","推演"],
    "panel.follow.0":"混記","panel.follow.1":"缺口","panel.follow_origin":"甲","panel.supported.0":"乙",
    "panel.blind":dict(absent=1,cannot_judge=0,invalid=0,invited=4,known_result=1,valid=2),
    "panel.rubric_groups":1,"panel.hidden":[True,True,True,False],
    "rounds.confounded":[],"rounds.diagnosis":[],"rounds.extra_invalid":[False,True,True,True],
    "rounds.history_sizes":[1,1,1,1,2,4],"rounds.other_rounds":1,"rounds.parallel":[False,True,False],
    "rounds.paused_others":4,"rounds.receipts":[3,3,4,5]+[2,3,4,5]*2,"rounds.reconsider":None,
    "rounds.discussions":3,"rounds.own_only":6,"rounds.no_history":0,
    "rounds.transitions":"round initial absent sealed own anonymous revised discussion recommendation revealed".split(),
    "stop.active":[True,True],"stop.budget":["continue","continue"],
    "stop.counts":[[16,0],[24,0],[17,0],[1,4],[4,0]],"stop.unpaired":1,
    "twin.candidates":[0],"twin.classes.0":"prospective","twin.classes.1":"prospective","twin.classes.3":"prospective",
    "twin.legal":7,"twin.peek":[0],"twin.reason_pair":["測量","測量"],"twin.recorded":[2,19],
    "twin.remaining":0,"twin.reset":"ready","twin.trace":[False,True,True,2],"twin.unanswered":False,
    "twin.visible":[0,0,2],"twin.future":1,"twin.prospective_pair":0,"twin.blank":None,
    "twin.preview_versions":2,"twin.readings":7,"twin.stale":[409,409,409,200],
    "twin.retained_forecasts":[dict(period="研一",version=1,choice=0),dict(period="研二",version=1,choice=1)],
})
for i,v in enumerate(["未知","對","對","未知","未知","錯","錯","未知","對",None,"對","對"]):
    EFFECTS["action.checks."+str(i)]=v
for i,v in enumerate([["時間"],["協助"],["期限","時間","協助"],["期限"]]):
    EFFECTS["branches.factors."+str(i)]=v
for part,v in enumerate([[True,None],[True,None],[True,None]]):
    EFFECTS["twin.matched.1."+str(part)]=v

REFUSALS["branches.edit_isolated"]=("trace.after_edit.2.choice","續","trace.after_edit.2")
REFUSALS["habits.stored"]=("preview.output_before",["side","inline","bottom"],"preview.output_before")
# Boolean domains have exactly one other value. Spell out which direction
# applies, independent of the implementation.
for prefix,names in {
    "habits":"admin_only base_only.0 cache.0 cache.1 cache.2 confirmed_disabled dedup digest_reject inferred_separate legacy_system no_dnd old_suppression ordered p09 remaining.1 stored summary_effect suppression.0 suppression.1 unregistered unblocked",
    "rounds":"blind.0 blind.1 dialogue direction_only export_isolated leak matched no_overwrite supplemental unchanged discussion_hidden distinct isolated_modes replay_once",
    "panel":"from_review mainline original self_unchanged",
    "branches":"hidden matched edit_isolated same_start unaffected unresolved",
    "twin":"blocked chronological due_sealed excluded_unknown hidden history late late_found leaked new_set old_intact before_answer",
    "cross":"same_design selected version_missing",
    "gate":"absent automatic budget.2 downgrade expired group idempotent invalidated resolve sealed.0 sealed.3 sealed.6 sealed.7 sealed.10 unrelated",
    "stop":"paused_both",
}.items():
    for path in names.split():
        EFFECTS[prefix+"."+path]=False
for prefix,names in {
    "habits":"auto_restore base_only.2 new_study remaining.0 summary suppression.2",
    "rounds":"causal formal",
    "twin":"orphan trace.1",
    "gate":"budget.0 budget.1 points.0 points.1 points.2 points.4 protection.0 protection.1 renewed tools",
}.items():
    for path in names.split():
        EFFECTS[prefix+"."+path]=True


def wanted(item):
    key=item["input"]
    ident=item["id"]
    if ident in EFFECTS:
        return EFFECTS[ident]
    if key in EFFECTS:
        return EFFECTS[key]
    want=copy.deepcopy(item["expect"])
    if key=="panel.memory":
        want.update(cases=2,n_paired=0,pp=None,gap="沒有共同有效的重複")
    elif key=="panel.details":
        want["Codex"].update(reviewed=True,initial="混記")
    elif key in ("panel.hundred","panel.ranking","panel.missing"):
        if key=="panel.ranking":
            want["means"]["甲"]=[3,4,"54.33","64.50","10.17"]
            order=list("乙丙甲")
        elif key=="panel.hundred":
            want["means"]["甲"]=[3,4,"82.67","85.75","3.08"]
            order=list("乙甲丙")
        else:
            want["means"]["甲"]=[2,3,"81.50","86.00","4.50"]
            order=list("乙甲丙")
        for name in ("inclusive","primary"):
            want[name]=order
            want["ranks"][name]={k:n for n,k in enumerate(order,1)}
    elif key=="twin.grid":
        want[0][1]=None
    elif key=="twin.matched":
        want[0][0][0]=False
        want[0][2][0]=True
    elif key=="cross.full":
        want["correct"][0]=10
        want["pp"]=[15,15,25,25,0]
        for row,value in zip(want["contrasts"],want["pp"]):
            row["pp"]=value
    elif key=="decisions.matrix":
        for row in want.values():
            row[channel(item)]="no_entry"
    elif key=="habits.mismatch":
        return False
    elif key.startswith("habits.preview."):
        return 200
    elif key in ("action.priority","stop.priority"):
        want[0]=want[4]
    else:
        raise ValueError("missing outcome "+key)
    return want


def channel(item):
    return {"N0/07#1":0,"N0/07#5":4,"NA/16#92":2}[item["id"]]


def varied(data,item):
    key=item["input"]
    path,value,*error=pair_for(item)
    if key.startswith("branches.factors"):
        a,b=value
        data["changes"][a],data["changes"][b]=data["changes"][b],data["changes"][a]
        for rows in data["trace"].values():
            for r,c in zip(rows,data["changes"]):
                r["conditions"]=c
    elif key.startswith("gate.points."):
        data["rights_log"]=[]
        data["states"]=["enabled"]
        for n,c in enumerate(data["checkpoints"]):
            c.update(rights=0,states=1)
            if n<=value:
                c["at"]="2025-01-07T00:00:00Z"
    elif key=="gate.recovered":
        for col in ("batch","registered","costs"):
            data[col].pop()
    elif key=="panel.track_back":
        for r in data["series"][:2]:
            r["question"],r["material"]=value
    elif key=="habits.unblocked":
        from test_revision import response
        for act in value:
            response(data,act,len(data["feedback"])+1)
    elif key=="habits.fallback_order":
        data["layouts"]=value
        data["preview"].update(candidates=[dict(id=v,version=1) for v in value],
                               output_before=value,output_after=["side","bottom","inline"])
    elif key=="twin.blocked":
        data.update(states=[["answer","retake"]]*4,action_at_reveal=[1]*4)
    elif key=="twin.future":
        data.update(forecast=value,forecast_log=data["forecast_log"][:1])
    elif key=="twin.prospective_pair":
        data.update(states=[["skip"]]*4,action_at_reveal=[1]*4)
    elif key=="twin.retained_forecasts":
        data["forecast_log"].pop()
    elif key=="rounds.own_only":
        data["rounds"].pop()
        data["extras"].pop()
        data["attempts"]=[a for a in data["attempts"] if a["round"] in data["rounds"]]
    elif key=="rounds.discussions":
        data["discussion_reads"].pop()
        data["modes"]=value
    elif key=="rounds.transitions":
        data["transitions"].remove("materials")
        data["log"]=[r for r in data["log"] if r["op"]!="materials"]
        for i,r in enumerate(data["log"],1):
            r["seq"]=i
    else:
        if error:
            raise ValueError("missing legal control "+key)
        replace(data,path,value)
        if key.startswith("cross.") and path.startswith("references."):
            data["design_ref"]=records.bind_design(data)[1]
        if key in ("habits.after","habits.reopened"):
            data["preview"]["output_after"]=data["layouts"][:]


def alternate_impl(item):
    import inspect
    name,old,new=INVARIANTS[item["input"]]
    module=replay if hasattr(replay,name) else inspect.getmodule(check.FUNCTIONS[item["input"].split(".")[0]])
    fn=getattr(module,name)
    src=inspect.getsource(fn)
    if src.count(old)!=1:
        raise ValueError("ambiguous invariant injection "+old)
    if "CHANNEL" in new:
        new=new.replace("CHANNEL",repr(["http","cli","tool","recovery","export"][channel(item)]))
    namespace=vars(module).copy()
    exec(compile(src.replace(old,new),fn.__code__.co_filename,"exec"),namespace)
    return module,name,namespace[name]


def priority_fault(key,i):
    if key=="action":
        labels=["未預測","錯","未到期","對","未知"]
        def swapped(predicted,wrong,due,correct):
            flags=[not predicted,wrong,not due,correct,True]
            order=list(range(5))
            order[i],order[i+1]=order[i+1],order[i]
            return next(labels[n] for n in order if flags[n])
        return labels,patch.object(twin,"verdict",swapped)
    labels=["paused_manual","paused_budget","paused_failures","unstable","stable_share"]
    original=panel.stopping
    def swapped(seq,w,minimum,delta,cap,attempts,manual=False,budget=True):
        flags=[manual,not budget,seq.endswith("-----"),len(seq.replace("-",""))>=cap or len(seq)>=attempts,
               original(seq,w,minimum,delta,cap+len(seq)+1,attempts+len(seq)+1)=="stable_share"]
        if flags[i] and flags[i+1] and not any(flags[:i]):
            return labels[i+1]
        return original(seq,w,minimum,delta,cap,attempts,manual,budget)
    return labels,patch.object(panel,"stopping",swapped)


def output(run,data,**kwargs):
    return run(data,**kwargs)


class Scenarios(unittest.TestCase):
    def verify(self,item):
        field=item["input"]
        key,tail=field.split(".",1)
        data=copy.deepcopy(DOCS[item["source"]])
        run=check.FUNCTIONS[key]
        original=output(run,data)
        self.assertEqual(encode(select(original,tail)),encode(item["expect"]),field+" control")
        def verify_change(target=run,want=None,**kwargs):
            result=output(target,data,**kwargs)
            value=select(result,tail)
            self.assertNotEqual(encode(value),encode(item["expect"]),field+" unchanged")
            self.assertEqual(encode(value),encode(wanted(item) if want is None else want),field+" wrong cell")
            return result
        if tail.startswith("preview.") or tail=="mismatch":
            name=tail.split(".")[-1] if tail!="mismatch" else "input"
            self.bound(data,name)
            revisions=policy.revisions(data)
            revisions[name]=data
            with patch.object(policy,"revisions",return_value=revisions):
                verify_change()
            return
        fault=REFUSALS.get(item["id"],REFUSALS.get(field,REFUSALS.get(".".join(field.split(".")[:2]))))
        if fault is not None:
            path,value,reason=fault
            broken=copy.deepcopy(data)
            if path.startswith("after."):
                path="trace.after_stop"+path[5:]
                if path.endswith(".choice"):
                    value="續"
            replace(broken,path,value)
            if field=="branches.edit_isolated":
                # The spill persists, so only the comparison across the edit can see it.
                replace(broken,path.replace("after_edit","after_stop"),value)
            if field=="habits.fallback_order":
                broken["preview"].update(output_before=broken["layouts"],output_after=["side","top","bottom"])
            with self.assertRaisesRegex(Invalid,reason,msg=field+" not rejected"):
                run(broken)
        if field in INVARIANTS:
            if tail=="replay_once":
                write=panel.write_round
                for mode in ("append","rewrite"):
                    def retry(writes,event,*args):
                        ident=event["request_id"]
                        exists=ident in writes
                        saved=write(writes,event,*args)
                        if exists and mode=="append":
                            writes[ident+"-copy"]=saved
                        elif exists:
                            writes[ident]=dict(saved,actor="simulation")
                        return saved
                    with patch.object(panel,"write_round",retry):
                        verify_change()
            elif tail=="priority":
                for i,n in enumerate([0,4,7,9]):
                    labels,context=priority_fault(key,i)
                    self.assertEqual(item["expect"][n],labels[i])
                    with context:
                        want=item["expect"][:]
                        want[n]=labels[i+1]
                        verify_change(want=want)
            else:
                module,name,other=alternate_impl(item)
                if run.__name__==name:
                    verify_change(other)
                else:
                    with patch.object(module,name,other):
                        verify_change()
        elif tail=="redesign":
            # Compare the original design with a newly registered version;
            # compare the new version to itself as the equality control.
            bank,ref,_=records.bind_design(data)
            answers=replay.binding_trace(data,bank,ref)[0]
            other=copy.deepcopy(data)
            path,value=pair_for(item)
            replace(other,path,value)
            bank,ref,_=records.bind_design(other)
            other["design_ref"]=ref
            prior=[answers,None,None] if path=="selected" else [None,data["rubric"],None]
            self.assertEqual(output(run,other,alternatives=prior)[tail],[True]*3)
            data=other
            prior[0 if path=="selected" else 1]=replay.binding_trace(data,bank,ref)[0] if path=="selected" else other["rubric"]
            verify_change(alternatives=prior)
        else:
            varied(data,item)
            result=verify_change()
            if field=="habits.unblocked":
                from test_revision import response
                response(data,"accepted",len(data["feedback"])+1)
                self.assertTrue(output(run,data)["unblocked"])
            if field=="panel.track_back":
                self.assertEqual(result["original"],True)
                self.assertTrue(result["paused_paper"])
                self.assertEqual(data["paper"],DOCS[item["source"]]["paper"])

    def bound(self,data,name):
        before=policy.preview_inputs(data)
        after=policy.revisions(data)[name]
        current=policy.preview_inputs(after,verify=False)
        if name.startswith("output_"):
            current[name]=after["preview"][name]
        self.assertNotEqual(before[name],current[name])
        self.assertEqual(replay.check_bound(before,before),200)
        self.assertEqual(replay.confirm(before,after),(409,"preview_changed"),name)


def method(item,test):
    def scenario(self):
        if test["id"] in ("V127/01:fixture:seat","V127/01:fixture:version"):
            d=copy.deepcopy(DOCS[item["source"]])
            field=test["id"].split(":")[-1]
            self.assertEqual(output(panel.panel,d)["memory"]["filtered"],20)
            d["filter"][field]="Codex" if field=="seat" else "v2"
            self.assertEqual(output(panel.panel,d)["memory"]["filtered"],0)
        elif ":fixture:" in test["id"]:
            self.bound(read(ROOT/item["source"]),test["id"].split(":")[-1])
        else:
            self.verify(item)
    scenario.__name__=test["name"]
    scenario.__doc__=item["id"]+" "+test["assertion"]
    return scenario


def register():
    for plan in read(ROOT/"acceptance/scope.json").values():
        if plan["scope"]=="in_round":
            for case in plan.get("cases",[plan]):
                for t in case["tests"]:
                    if t["type"]=="fixture":
                        if hasattr(Scenarios,t["name"]):
                            raise ValueError("duplicate "+t["name"])
                        setattr(Scenarios,t["name"],method(case,t))


register()
if __name__=="__main__":
    unittest.main()
