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
    "branches.waiting.2":("choices.2","wait_me"),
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


class Scenarios(unittest.TestCase):
    def verify(self,item):
        field=item["input"]
        key,tail=field.split(".",1)
        data=copy.deepcopy(DOCS[item["source"]])
        run=check.FUNCTIONS[key]
        original=run(data)
        self.assertEqual(encode(select(original,tail)),encode(item["expect"]),field+" control")
        if tail.startswith("preview.") or tail=="mismatch":
            name=tail.split(".")[-1] if tail!="mismatch" else "input"
            self.bound(data,name)
            return
        path,value,*error=pair_for(item)
        if "." in path or path in data:
            self.assertNotEqual(select(data,path),value,path+" stimulus")
        replace(data,path,value)
        if error:
            with self.assertRaisesRegex(Invalid,error[0],msg=field+" not rejected"):
                run(data)
        else:
            result=run(data)
            changed=select(result,tail)
            self.assertNotEqual(encode(changed),encode(item["expect"]),field+" unchanged")
            if item["id"] in EFFECTS or field in EFFECTS:
                self.assertEqual(encode(changed),encode(EFFECTS.get(item["id"],EFFECTS.get(field))),field)
            if field=="panel.memory":
                self.assertEqual((changed["cases"],changed["n_paired"],changed["pp"]),(2,0,None))
            if field=="panel.hundred":
                self.assertEqual(changed["inclusive"],["乙","甲","丙"])
            if field=="panel.details":
                self.assertTrue(changed["Codex"]["reviewed"])
            if item["id"]=="NB/13#5":
                self.assertEqual([changed["q00"],changed["q01"]],["leaked","unscored"])

    def bound(self,data,name):
        before=policy.preview_inputs(data)
        after=policy.revisions(before)[name]
        self.assertEqual([k for k in before if before[k]!=after[k]],[name])
        self.assertEqual(replay.check_bound(before,before),200)
        self.assertEqual(replay.confirm(before,after),(409,"preview_changed"),name)


def method(item,test):
    def scenario(self):
        if ":fixture:" in test["id"]:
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
