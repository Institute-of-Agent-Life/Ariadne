"""Synthetic single-fault comparisons, with no premise checks on the variant."""
from copy import deepcopy
from pathlib import Path
import sys
import unittest

sys.dont_write_bytecode=True
ROOT=Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
import check
from records import reference
from test_census import sync, update


def parts(path):
    return tuple(int(x) if x.isdigit() else x for x in path.split("."))


def field(doc,path):
    for key in parts(path):
        doc=doc[key]
    return doc


class Cases(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.docs={k:check.read(ROOT/(k+".json")) for k in check.SOLVERS}
        cls.expected=check.read(ROOT/"expected.json")

    def change(self,name,path,value,rule,want=None):
        d=deepcopy(self.docs[name])
        before=check.derive(name,d)
        self.assertEqual(before,self.expected[name])
        if path=="combinations.12":
            d["combinations"].append([2])
            d["cells"][16].append(18)
            self.assertEqual(check.derive(name,d)["cell"][16],"mixed")
        if callable(value):
            value=value(d)
        dest=parts(path)
        if ".values." in path:
            dest=dest[:-1]+(str(dest[-1]),)
        update(d,dest,value)
        sync(name,d,dest)
        self.assertNotEqual(self.docs[name],d)
        if rule.startswith("!"):
            with self.assertRaisesRegex(ValueError,name+r"\.json .*"+rule[1:]):
                check.derive(name,d)
        else:
            result=check.derive(name,d)
            self.assertNotEqual(field(before,rule),field(result,rule))
            self.assertEqual(field(result,rule),want)

    def borrowing(self,kind,action):
        d=deepcopy(self.docs["share"])
        before=check.derive("share",d)["borrow"][kind]
        self.assertEqual(before,self.expected["share"]["borrow"][kind])
        grant=d["objects"]["乙grant-"+kind+"1"]["content"]
        item=grant["items"][0]
        selected=next(g for g in d["grants"] if g==grant)
        if action=="edit":
            d["edits"][kind]="text"
            with self.assertRaisesRegex(ValueError,"edits."+kind):
                check.derive("share",d)
            return
        if action=="stop":
            grant["after_revoke"]="keep"
        elif action=="summary":
            item["level"]="summary"
        elif action=="version":
            from records import add
            b=d["borrows"][kind]
            src=b["source"]
            # Add a separately resolvable version, leaving the grant pinned to the old one.
            key="乙"+kind+str(src["version"])
            b["source"]=add(d,kind,kind+"-alternative",d["objects"][key]["content"],
                            src["version"]+1 if src["version"] else 0,"乙")
        elif action=="revoked":
            grant["expires_at"]=d["at"]
        else:
            item["uses"]=["see"]
        selected.update(grant)
        sync("share",d,("objects","乙grant-"+kind+"1","content"))
        result=check.derive("share",d)["borrow"][kind]
        if action=="stop":
            self.assertEqual(result["stop"],["keep",True])
            self.assertNotEqual(result["stop"],before["stop"])
        else:
            self.assertIsNone(result["copy"])
            self.assertIsNone(result["edit"])
            self.assertTrue(result["stop"][1])


    def test_R04_14_visible(self):
        self.change('share', 'grants.8.items.0.uses', ['see', 'borrow', 'compare', 'similar'], 'visible', [])

    def test_R06_15_other_label(self):
        self.change('share', 'labels.甲', ['problem'], 'changed_labels', False)

    def test_R07_15_propagation(self):
        self.change('share', 'grants.1.items.0.uses', ['borrow'], 'propagation.乙', 'restricted')

    def test_R08_14_similar(self):
        self.change('share', 'grants.10.items.0.uses', ['see'], 'similar', [False, False])

    def test_R15_01_presets(self):
        self.change('atlas', 'presets.2.0', 'cleaning', 'unchanged', False)

    def test_R15_02_dynamic(self):
        self.change('atlas', 'policies.0', 'ask', 'dynamic', ['pending', 'pending'])

    def test_R15_03_states(self):
        self.change('atlas', 'targets.4.threshold', 1, 'states.4', 'supported')

    def test_R15_04_coverage(self):
        self.change('atlas', 'targets.9.results', [[1, 8, 10]], 'coverage', [10, 16])

    def test_R15_05_locked(self):
        self.change('explore', 'locked', ['ab'], '!eligible')

    def test_R15_06_excess(self):
        self.change('explore', 'quotas.0', 4, '!quotas')

    def test_R15_07_reads(self):
        class Blind(dict):
            def __getitem__(self,key):
                raise AssertionError("uniform read counts")
        self.assertEqual(check.draw(Blind(A=[1],B=[3]),14,True)[0]["weights"],[1,1])
        self.change('explore', 'candidates.A.0', 2, 'percent', [28, 35, 23, 11])

    def test_R15_08_untestable(self):
        self.change('explore', 'challenge.falsifier', '', 'challenge', False)

    def test_R15_09_late(self):
        self.change('retro', 'sources.late.2', '2026-01-02T00:30:00Z', '!then')

    def test_R15_10_first(self):
        self.change('retro', 'objects.甲now-model1.content.value', 'm', '!paths.now')

    def test_R15_11_natural(self):
        self.change('retro', 'natural.2.op', 'receive', '!need')

    def test_R15_12_verdicts(self):
        self.change('retro', 'forecasts.1.2', 2, 'verdicts.1', 'supported')

    def test_R15_13_report(self):
        self.change('explore', 'report.1', '', 'report', False)

    def test_R15_14_allocation(self):
        self.change('explore', 'quotas', [2, 3, 1], '!eligible')

    def test_R17_01_after(self):
        self.change('share', 'grants.11.after_revoke', 'stop', 'after', [])

    def test_R17_02_distinguish(self):
        self.change('paper', 'feelings.1.0', 0, 'distinguish', True)

    def test_R17_03_decide_by(self):
        self.change('paper', 'change', 60, 'decide_by', ['2026-08-01T10:10:00Z', '2026-08-01T09:10:00Z'])

    def test_R17_04_reopen(self):
        self.change('paper', 'restored', 'different', '!prerequisites')

    def test_V93_01_first(self):
        self.change('explore', 'first.0', 'bc', '!combination')

    def test_V93_02_changed(self):
        self.change('explore', 'discovery.after', 'ab', '!discovery')

    def test_V93_03_adaptive(self):
        self.change('explore', 'discovery.priority', 'ae', '!combination')

    def test_V93_04_freedom(self):
        d=deepcopy(self.docs["explore"])
        self.assertEqual(check.explore(d)["freedom"],"df")
        d["seed"]=18
        for key in ("甲proposal-df1","甲trial-df1"):
            d["objects"][key]["content"]["combination"]="bd"
            sync("explore",d,("objects",key,"content"))
        try:
            result=check.explore(d)
        except ValueError as exc:
            self.fail("V93 seed 18 must permit bd: "+str(exc))
        self.assertEqual(result["freedom"],"bd")

    def test_V93_05_counts(self):
        self.change('explore', 'actions.19.op', 'failed', 'counts', [5, 10])

    def test_V93_06_branch(self):
        self.change('explore', 'discovery.evidence', '', '!discovery evidence')

    def test_V93_07_retained(self):
        self.change('explore', 'review.plan.0', 'bc', 'retained', False)

    def test_V95_01_percent(self):
        self.change('explore', 'candidates.B.0', 3, 'percent', [44, 22, 22, 11])

    def test_V95_02_uniform(self):
        self.change('explore', 'candidates.E', [0, 0, 0], 'uniform', [20, 20, 20, 20, 20])

    def test_V95_03_pool(self):
        from unittest.mock import patch
        d=self.docs["explore"]
        self.assertTrue(check.explore(d)["pool"])
        real=check.draw
        def swapped(*args,**kwargs):
            if len(args)>2 and args[2] and kwargs.get("coordinates"):
                other=dict.fromkeys("ABCE")
                coords=dict(kwargs["coordinates"])
                coords["E"]={key:"E"+key for key in coords["D"]}
                return real(other,args[1],True,coordinates=coords)
            return real(*args,**kwargs)
        with patch.object(check,"draw",swapped):
            with self.assertRaisesRegex(ValueError,"V95.*pool"):
                check.explore(d)

    def test_V95_04_draws(self):
        self.change('explore', 'candidates.D.2', 0, 'draws', [[10324320947, 5696495146, 4834681464, 4147880349], 'DBCA'])

    def test_V95_05_override(self):
        self.change('explore', 'actions.22.op', 'failed', 'override.2', None)

    def test_V97_01_repeat(self):
        self.change('atlas', 'seeds.0', 6, 'repeat', [20, 1, 6])

    def test_V97_02_overlap(self):
        self.change('atlas', 'platforms.1.0', 'a', 'overlap', '0/2')

    def test_V97_03_threshold_round(self):
        self.change('atlas', 'minimum', 9, 'threshold_round', 7)

    def test_V97_04_raw(self):
        self.change('atlas', 'batches.7.0', 'r11', 'raw', 'r11')

    def test_V97_05_disputed(self):
        self.change('atlas', 'dispute', [], 'disputed', False)

    def test_V97_06_previous(self):
        self.change("atlas","review.1","researcher:duplicate","previous",False)
        result=check.atlas(self.docs["atlas"])
        self.assertEqual(result["judgments"],["duplicate","different"])

    def test_V97_06_actor(self):
        self.change("atlas","review.1","assistant:different","!review actor")

    def test_V98_01_entries(self):
        self.change('atlas', 'map_entries.0.0', 'assistant', 'entries', False)

    def test_V98_02_takeover(self):
        self.change('atlas', 'session.control.1', 'assistant', 'takeover', False)

    def test_V98_03_saved(self):
        self.change('atlas', 'session.reopened.0.y', 'group', '!reopened')

    def test_V99_included(self):
        self.change('atlas', 'incoming.1', 'edge', 'included', 2)

    def test_V100_01_monthly(self):
        self.change('explore', 'attention.4.2', 'days', 'monthly', False)

    def test_V100_02_days(self):
        self.change('explore', 'challenge.comments.1', '2026-01-03T00:00:00Z', 'days', [0, 2])

    def test_V100_03_challenge(self):
        self.change('explore', 'challenge.why', '', '!basis')

    def test_V100_04_authorized(self):
        self.change('explore', 'permissions.0', False, 'authorized', [False, False])

    def test_V100_05_back(self):
        self.change('explore', 'review.back', 'month', 'back', False)

    def test_V100_06_modified(self):
        self.change('explore', 'challenge.edit', 1, 'modified', False)

    def test_V100_07_draft(self):
        self.change('explore', 'review.actions.1', 'reject', 'draft', False)

    def test_V101_01_layers(self):
        self.change('atlas', 'layers.1', True, 'layers.1', 'reviewed')

    def test_V101_02_isolated(self):
        self.change('atlas', 'session.reopened.1.layers', ['reviewed'], '!reopened')

    def test_V101_03_hidden(self):
        self.change('atlas', 'locked', [], 'hidden', False)

    def test_V102_01_changes(self):
        self.change('atlas', 'history.0.0', '2026-01-02T01:30:00Z', '!history')

    def test_V102_02_at_one(self):
        self.change('atlas', 'history.1.0', '2026-01-02T04:00:00Z', '!history')

    def test_V102_03_changes(self):
        self.change('atlas', 'history.3.1', 'reopened', 'changes.2', 'reopened')

    def test_V102_04_resume(self):
        self.change('atlas', 'session.resumed', 'other', 'resume', False)

    def test_V103_01_same_change(self):
        self.change('retro', 'objects.甲then-change1.content.value', 'merge', '!sample members')

    def test_V103_02_then(self):
        self.change('retro', 'then.2.at', '2026-01-02T03:59:00Z', '!available_at')

    def test_V103_03_now(self):
        self.change('retro', 'owners.summary', 'then', '!now')

    def test_V103_04_saved(self):
        self.change('retro', 'then.5.judgment', None, '!judgment')

    def test_V104_01_counts(self):
        self.change('retro', 'objects.甲then-sample1.content.value', 999, '!sample')

    def test_V104_02_trace(self):
        self.change('retro', 'objects.甲origin-sentence1.content.text', '', '!sentence')

    def test_V104_03_endings(self):
        self.change('retro', 'objects.甲v104-split-estimate1.content.values.near#2', 0, '!estimate')

    def test_V104_04_gaps(self):
        self.change('retro', 'logs.1', [1, 2, 3], 'gaps.1', 'absent')

    def test_V104_05_revision(self):
        self.change('retro', 'retained.after.1', 2, 'revision', False)

    def test_V105_01_then(self):
        self.change('retro', 'then.5.at', '2026-01-02T04:59:00Z', '!available_at')

    def test_V105_02_now(self):
        self.change('retro', 'now.2.inputs', lambda d: [r for r in d["now"][2]["inputs"] if r["id"]!="comment"], '!now')

    def test_V105_03_natural(self):
        self.change('retro', 'natural.1.op', 'receive', '!need')

    def test_V105_04_natural(self):
        self.change('retro', 'objects.甲raw-request1.content.source', 'lab', '!need_mismatch')

    def test_V105_05_expensive(self):
        self.change('retro', 'expensive.3', 'executed', '!authorization')

    def test_V105_06_takeover(self):
        self.change('retro', 'exposure', [], 'takeover', False)

    def test_V106_01_evidence(self):
        self.change('retro', 'users.1', 'p', 'evidence.3', False)

    def test_V106_02_method(self):
        self.change('retro', 'methods.1.1', False, 'method', False)

    def test_V106_03_model(self):
        self.change('retro', 'models.1.1', 4, 'model', [1, 1])

    def test_V106_04_findings(self):
        self.change('retro', 'findings.1.1', True, '!evidence')

    def test_V106_05_original(self):
        self.change('retro', 'retained.origin', 'split', 'original', False)

    def test_V107_01_modes(self):
        self.change('retro', 'sessions', [['A'], ['B']], 'modes', 2)

    def test_V107_02_initial(self):
        self.change('retro', 'papers.0.2', '2026-01-03T00:00:00Z', 'initial', ['丙'])

    def test_V107_03_prediction_first(self):
        self.change('retro', 'sealed', '2026-07-03T01:00:00Z', 'prediction_first', False)

    def test_V107_04_grouped(self):
        self.change('retro', 'papers.3.0', '丁', '!sequence')

    def test_V107_05_read_later(self):
        self.change('retro', 'papers.3.3', True, '!historical')

    def test_V108_01_verdicts(self):
        self.change('retro', 'forecasts.1.2', 1, 'verdicts.1', 'supported')

    def test_V108_02_verdicts(self):
        self.change('retro', 'forecasts.2.2', 1, 'verdicts.2', 'supported')

    def test_V108_03_unknown(self):
        self.change('retro', 'papers.4.2', '2026-08-02T01:00:00Z', 'unknown', 0)

    def test_V108_04_isolation(self):
        self.change('retro', 'engine', 'researcher', 'isolation', False)

    def test_V108_05_branch(self):
        self.change('retro', 'retained.branch', 'alternative', 'branch', False)

    def test_V108_06_remaining(self):
        self.change('retro', 'retained.forecast.2.1', 2, 'remaining', False)

    def test_V110_01_distinguish(self):
        self.change('paper', 'feelings.1.1', 0, 'distinguish', True)

    def test_V110_02_retained(self):
        self.change('paper', 'mechanisms', ['effort', 'accuracy'], 'retained', 2)

    def test_V110_03_destinations(self):
        self.change('paper', 'destinations.0.kind', 'separate_study', 'destinations.0', 'separate_study')

    def test_V110_04_waiting(self):
        self.change('paper', 'confirmed', True, 'waiting', False)

    def test_V110_05_defer(self):
        self.change('paper', 'decisions.2.actor', 'assistant', '!actor')

    def test_V111_01_reviews(self):
        self.change('paper', 'rounds.0.1.op', 'absent', '!absent')

    def test_V111_02_sealed(self):
        self.change('paper', 'rounds.0.6.at', '2026-06-01T04:30:00Z', '!open')

    def test_V111_03_reply(self):
        self.change('paper', 'rounds.0.7.evidence', lambda d:d["rounds"][0][7]["on"], '!evidence')

    def test_V111_04_absent(self):
        self.change('paper', 'rounds.1.5.op', 'seal', '!missing')

    def test_V111_05_unsupported(self):
        self.change('paper', 'moved', 'total', 'unsupported', [])

    def test_V111_06_changed(self):
        self.change('paper', 'goals.1', 'speed', 'changed', False)

    def test_V111_07_old(self):
        self.change('paper', 'history.after.0', 2, 'old', False)

    def test_V112_stale(self):
        self.change('paper', 'moved', 'total', 'stale', False)

    def test_V219_01_other_label(self):
        self.change('share', 'labels.乙.0', 'fixed', 'other_label', 'fixed')

    def test_V219_02_after(self):
        self.change('share', 'grants.11.items.0.uses', [], 'after', [])

    def test_V219_03_figures(self):
        self.change('paper', 'figures.0', ['plot', 'other'], 'figures', [1, 1])

    def test_V219_04_leak(self):
        self.change('paper', 'structures.split.p1', ['draft', 'total'], 'leak', True)

    def test_V219_05_reopen(self):
        self.change('paper', 'history.original', 'current', 'reopen', False)

    def test_V219_06_placeholder(self):
        self.change('paper', 'history.draft', '', 'placeholder', False)

    def test_V292_units(self):
        self.change('paper', 'unit.1', 'hours', 'units', ['hours', 'hours'])

    def test_V294_reopen(self):
        self.change('paper', 'reopen.1', '2026-01-01T00:00:01Z', 'reopen', False)

    def test_C01_owner(self):
        self.change('share', 'refusal.0.study', '乙', '!refusal')

    def test_C02_detail(self):
        self.change('share', 'batch.0.items.1.ref', lambda d:reference(d["objects"]["丙D1"]), 'batch', 'not_found')

    def test_C03_requests(self):
        self.change('share', 'requests.1.0', '甲', '!study')

    def test_C04_fields(self):
        self.change('share', 'grants.11.items.0.level', 'full', 'fields', [2, 2])

    def test_C05_locks(self):
        self.change('share', 'phases.0.2.locks', ['access', 'coding', 'share'], '!locks')

    def test_C06_old_only(self):
        self.change('share', 'grants.6.items.0.select.ref', lambda d:reference(d["objects"]["甲R2"]), '!old')

    def test_C07_summary(self):
        self.change('share', 'adoptions.己.authorized', True, '!missing')

    def test_C08_cell(self):
        self.change('atlas', 'cells.16', [12, 13, 2], '!duplicate')

    def test_C09_start(self):
        self.change('retro', 'heads.raw', 0, '!then')

    def test_C10_cost(self):
        self.change('explore', 'caps.0', 12, 'cost', 'registered')

    def test_C11_dropped(self):
        self.change('explore', 'dropped', ['ad'], '!eligible')

    def test_C12_first(self):
        self.change('retro', 'paths.then.3.role', 'choice', '!role')

    def test_C13_attention(self):
        self.change('explore', 'attention.0.1', 'filter', 'attention.0', 'cannot_verify')

    def test_C14_saved(self):
        self.change('retro', 'then.2.forecast', None, '!forecast')

    def test_C15_matched(self):
        self.change('retro', 'sample_keys.1.2', 'insert', 'matched', ['one'])

    def test_C16_split_opinions(self):
        self.change('paper', 'rounds.0.1.opinions', lambda d:d["rounds"][0][1]["opinions"][:1], '!missing')

    def test_D_same_request_id_dispatch_void_recover_requests(self):
        self.change('share', 'requests.1.1', 'different', '!refusal')

    def test_D_refusal_and_sweep_interrupted_owner_owner(self):
        self.change('share', 'sweep.0.study', '乙', '!sweep')

    def test_D_only_similar_similar(self):
        self.change('share', 'grants.10.items.0.level', 'summary', 'excerpt', False)

    def test_D_ding_extra_event_private_equal(self):
        from twins import projections
        events=[dict(type="task",task_id="a",data=dict(study="甲"))]
        d=self.docs["share"]
        base=projections(d,False,events)
        events.append(dict(type="task",task_id="d",data=dict(study="丁")))
        other=projections(d,True,events)
        self.assertEqual(base["decision"]["view_cursor"],"1-1")
        self.assertEqual(check.canonical(base),check.canonical(other))

    def test_D_share_revoked_after_approval_effects(self):
        self.change('share', 'phases.2.2.op', 'recover', 'dispatch.2', 'running')

    def test_D_rule_on_two_datasets_and_two_forks_targets(self):
        self.change('share', 'targets.1.events.2.request_id', 'other', '!request_id')

    def test_D_supported_plus_insufficient_partial(self):
        self.change('atlas', 'targets.9.results', [[1, 8, 10]], 'partial', [])

    def test_D_late_arrived_at_at_one(self):
        self.change('retro', 'sources.slow.3', '2026-01-02T00:30:00Z', '!then')

    def test_D_one_slot_two_grants_registrations(self):
        self.change('explore', 'actions.1.grant', lambda d:d["actions"][0]["grant"], '!duplicate')

    def test_D_restore_record_without_selection_setup(self):
        import exploration
        from records import resolve
        d=deepcopy(self.docs["explore"])
        test=d["challenge"]["test"]
        proposal=resolve(d,test["proposal"],"challenge.test.proposal")
        proposal.clear()
        proposal.update(base=d["baseline"],lever="restore_record",add=["c00650"],
                        selection="c00650",parent=None)
        for status in ("direct","needs_setup"):
            test["combination"]=deepcopy(proposal)
            sync("explore",d,("objects","甲all1","content"))
            result=exploration.evidence(d)
            self.assertEqual(result["challenge_state"],status)
            if status=="direct":
                del proposal["selection"]
        self.assertEqual(result["challenge_next"],"先選一條記錄")

    def test_D_original_decision_not_deletion_human(self):
        self.change('retro', 'paths.origin.0.role', 'choice', '!role')

    def test_D_missed_judgment_in_scope_scope(self):
        self.change('explore', 'readable', False, 'attention.0', 'cannot_verify')

    def test_D_no_opening_judgment_opening(self):
        self.change('retro', 'now.2.judgment', None, '!judgment')

    def test_D_other_arm_summary_received_foreign(self):
        self.change('retro', 'owners.summary', 'now', '!then')

    def test_D_two_destinations_in_sequence_destinations(self):
        self.change('paper', 'decisions.0.destination', 'sep', 'destinations.0', 'separate_study')

    def test_D_pair_after_deadline_change_reuse(self):
        self.change('paper', 'change', 0, 'reuse', True)

    def test_V99_included_a(self):
        self.change('atlas', 'presets.0.0', 'model', '!source')

    def test_V99_included_b(self):
        self.change('atlas', 'presets.1.1', 'sample', 'unchanged', False)

    def test_V99_included_c(self):
        self.change('atlas', 'presets.2.1', 'sample', 'unchanged', False)

    def test_V99_included_axis(self):
        self.change('atlas', 'session.reopened.0.y', 'sample', '!reopened')

    def test_V99_included_filter(self):
        self.change('atlas', 'session.reopened.0.group', 'high', '!reopened')

    def test_V99_included_color(self):
        self.change('atlas', 'session.reopened.0.color', 'direction', '!reopened')

    def test_V99_included_size(self):
        self.change('atlas', 'session.reopened.0.size', 'runs', '!reopened')

    def test_V99_included_legend(self):
        self.change('atlas', 'session.legend', 'runs', '!legend')

    def test_V99_included_source(self):
        self.change('atlas', 'session.source', 'method', '!source')

    def test_V99_included_versions(self):
        self.change('atlas', 'session.versions.1', 1, '!versions')

    def test_V99_included_drag(self):
        self.change('atlas', 'session.runs.1', 1, '!versions')

    def test_V99_included_excluded(self):
        self.change('atlas', 'incoming.0', 'high', 'included', 0)

    def test_V100_07_draft_favorite(self):
        self.change('explore', 'review.after.0', 2, 'preserved.0', False)

    def test_V100_07_draft_main(self):
        self.change('explore', 'review.after.1', 2, 'preserved.1', False)

    def test_V100_06_modified_takeover(self):
        self.change('explore', 'review.control.1', 'assistant', 'modified', False)

    def test_V100_06_modified_veto(self):
        self.change('explore', 'review.decision', 'accept', 'veto', False)

    def test_V108_06_remaining_main(self):
        self.change('retro', 'retained.main.1', 2, 'remaining', False)

    def test_V108_05_branch_takeover(self):
        self.change('retro', 'retained.take', 'assistant', 'takeover', False)

    def test_V108_04_isolation_sealed(self):
        self.change('retro', 'sealed', '2026-08-01T00:00:00Z', 'prediction_first', False)

    def test_V104_05_revision_original(self):
        self.change('retro', 'retained.after.0', 2, 'revision', False)

    def test_V104_05_revision_draft(self):
        self.change('retro', 'retained.after.2', 2, 'revision', False)

    def test_V110_03_destinations_question(self):
        self.change('paper', 'destinations.0.core_question', '', '!question')

    def test_V110_03_destinations_overlap(self):
        self.change('paper', 'destinations.1.overlap', [], '!question')

    def test_V110_03_destinations_missing(self):
        self.change('paper', 'destinations.1.missing', '', '!missing')

    def test_V110_03_destinations_cost(self):
        self.change('paper', 'destinations.1.cost', 14, 'costs.1', 14)

    def test_V110_03_destinations_due(self):
        self.change('paper', 'destinations.0.due', '2027-01-01T00:00:00Z', '!due')

    def test_V112_stale_short(self):
        self.change('paper', 'history.constraints.0', 'long', '!constraints')

    def test_V112_stale_long(self):
        self.change('paper', 'history.constraints.1', 'short', '!constraints')

    def test_V112_stale_missing(self):
        self.change('paper', 'destinations.0.missing', '', '!missing')

    def test_V112_stale_cost(self):
        self.change('paper', 'destinations.0.cost', 9, 'costs.0', 9)

    def test_V112_stale_support(self):
        self.change('paper', 'moved', 'total', 'unsupported', [])

    def test_V112_stale_goal(self):
        self.change('paper', 'goals.1', 'speed', 'changed', False)

    def test_V112_stale_old(self):
        self.change('paper', 'history.after.1', 2, 'old', False)

    def test_V112_stale_reviews(self):
        self.change('paper', 'history.after.2', 2, 'old', False)

    def test_V112_stale_main(self):
        self.change('paper', 'history.after.0', 2, 'old', False)

    def test_V112_stale_schedule(self):
        self.change('paper', 'history.schedule.1', 2, 'old', False)

    def test_V292_units_figure(self):
        self.change('paper', 'figures.1', ['other', 'plot'], 'figures.1', 2)

    def test_V292_units_joint(self):
        self.change('paper', 'figures.0', ['plot'], 'figures.0', 1)

    def test_V292_units_synthesis(self):
        self.change('paper', 'structures.split.p2', ['check', 'total'], 'leak', True)

    def test_V294_reopen_restore(self):
        self.change('paper', 'restored', 'different', '!prerequisites')

    def test_V294_reopen_latest(self):
        self.change('paper', 'history.latest', 'old', 'reopen', False)

    def test_V294_reopen_original(self):
        self.change('paper', 'history.original', 'current', 'reopen', False)

    def test_V294_reopen_draft(self):
        self.change('paper', 'history.draft', '', 'placeholder', False)

    def test_V294_reopen_shelved(self):
        self.change('paper', 'history.reason', '', '!prerequisites')

    def test_V294_reopen_decision(self):
        self.change('paper', 'history.last', 'adopt', '!prerequisites')

    def test_V294_reopen_added(self):
        self.change('paper', 'history.added', '', '!prerequisites')

    def test_V294_reopen_review(self):
        self.change('paper', 'history.review', 'unknown', '!prerequisites')

    def test_C01_owner_sweep(self):
        self.change('share', 'sweep.0.study', '', '!study')

    def test_C02_detail_hidden(self):
        self.change('share', 'batch.0.items.0.ref', lambda d:reference(d["objects"]["丙D1"]), 'batch', 'not_found')

    def test_C08_cell_majority(self):
        self.change('atlas', 'combinations.12', [2], 'cell.16', 'supported')

    def test_C13_attention_run(self):
        self.change('explore', 'attention.4.2', 'days', 'attention.0', 'already_seen')

    def test_C13_attention_discussion(self):
        self.change('explore', 'attention.5.2', 'days', 'attention.0', 'already_seen')

    def test_C13_attention_filter(self):
        self.change('explore', 'attention.6.2', 'days', 'attention.0', 'already_seen')

    def test_C14_saved_reuse(self):
        self.change('retro', 'then.5.forecast', lambda d:d["then"][2]["forecast"], '!forecast')

    def test_C15_matched_insert(self):
        self.change('retro', 'sample_keys.1.0', 'extra', 'matched', ['two'])

    def test_C16_split_opinions_seat(self):
        self.change('paper', 'rounds.0.1.actor', 'researcher', '!actor')

    def test_D_rule_on_two_datasets_and_two_forks_targets_first(self):
        self.change('share', 'targets.0.events.5.request_id', 'wrong', '!request_id')

    def test_D_rule_on_two_datasets_and_two_forks_targets_third(self):
        self.change('share', 'targets.2.events.5.request_id', 'wrong', '!request_id')

    def test_D_rule_on_two_datasets_and_two_forks_targets_fourth(self):
        self.change('share', 'targets.3.events.5.request_id', 'wrong', '!request_id')

    def test_D_six_borrow_kinds_1_copy_definition(self):
        self.borrowing('definition', 'copy')

    def test_D_six_borrow_kinds_1_copy_definition_summary(self):
        self.borrowing('definition', 'summary')

    def test_D_six_borrow_kinds_1_copy_definition_version(self):
        self.borrowing('definition', 'version')

    def test_D_six_borrow_kinds_1_copy_definition_revoked(self):
        self.borrowing('definition', 'revoked')

    def test_D_six_borrow_kinds_2_edit_definition(self):
        self.borrowing('definition', 'edit')

    def test_D_six_borrow_kinds_3_stop_definition(self):
        self.borrowing('definition', 'stop')

    def test_D_six_borrow_kinds_4_copy_ruleset(self):
        self.borrowing('ruleset', 'copy')

    def test_D_six_borrow_kinds_4_copy_ruleset_summary(self):
        self.borrowing('ruleset', 'summary')

    def test_D_six_borrow_kinds_4_copy_ruleset_version(self):
        self.borrowing('ruleset', 'version')

    def test_D_six_borrow_kinds_4_copy_ruleset_revoked(self):
        self.borrowing('ruleset', 'revoked')

    def test_D_six_borrow_kinds_5_edit_ruleset(self):
        self.borrowing('ruleset', 'edit')

    def test_D_six_borrow_kinds_6_stop_ruleset(self):
        self.borrowing('ruleset', 'stop')

    def test_D_six_borrow_kinds_7_copy_measure(self):
        self.borrowing('measure', 'copy')

    def test_D_six_borrow_kinds_7_copy_measure_summary(self):
        self.borrowing('measure', 'summary')

    def test_D_six_borrow_kinds_7_copy_measure_version(self):
        self.borrowing('measure', 'version')

    def test_D_six_borrow_kinds_7_copy_measure_revoked(self):
        self.borrowing('measure', 'revoked')

    def test_D_six_borrow_kinds_8_edit_measure(self):
        self.borrowing('measure', 'edit')

    def test_D_six_borrow_kinds_9_stop_measure(self):
        self.borrowing('measure', 'stop')

    def test_D_six_borrow_kinds_10_copy_judgment_event(self):
        self.borrowing('judgment_event', 'copy')

    def test_D_six_borrow_kinds_10_copy_judgment_event_summary(self):
        self.borrowing('judgment_event', 'summary')

    def test_D_six_borrow_kinds_10_copy_judgment_event_version(self):
        self.borrowing('judgment_event', 'version')

    def test_D_six_borrow_kinds_10_copy_judgment_event_revoked(self):
        self.borrowing('judgment_event', 'revoked')

    def test_D_six_borrow_kinds_11_edit_judgment_event(self):
        self.borrowing('judgment_event', 'edit')

    def test_D_six_borrow_kinds_12_stop_judgment_event(self):
        self.borrowing('judgment_event', 'stop')

    def test_D_six_borrow_kinds_13_copy_script(self):
        self.borrowing('script', 'copy')

    def test_D_six_borrow_kinds_13_copy_script_summary(self):
        self.borrowing('script', 'summary')

    def test_D_six_borrow_kinds_13_copy_script_version(self):
        self.borrowing('script', 'version')

    def test_D_six_borrow_kinds_13_copy_script_revoked(self):
        self.borrowing('script', 'revoked')

    def test_D_six_borrow_kinds_14_edit_script(self):
        self.borrowing('script', 'edit')

    def test_D_six_borrow_kinds_15_stop_script(self):
        self.borrowing('script', 'stop')

    def test_D_six_borrow_kinds_16_copy_claim(self):
        self.borrowing('claim', 'copy')

    def test_D_six_borrow_kinds_16_copy_claim_summary(self):
        self.borrowing('claim', 'summary')

    def test_D_six_borrow_kinds_16_copy_claim_version(self):
        self.borrowing('claim', 'version')

    def test_D_six_borrow_kinds_16_copy_claim_revoked(self):
        self.borrowing('claim', 'revoked')

    def test_D_six_borrow_kinds_17_edit_claim(self):
        self.borrowing('claim', 'edit')

    def test_D_six_borrow_kinds_18_stop_claim(self):
        self.borrowing('claim', 'stop')


if __name__=="__main__":
    import harness
    harness.main()
