"""Synthetic P14 product scenarios. One collected method per fault."""
from pathlib import Path
import sys
import unittest

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
from harness import Isolated


class Cases(Isolated,unittest.TestCase):
    def test_R04_14_visible(self):
        self.fault('share.visible', [])

    def test_R06_15_other_label(self):
        self.fault('share.other_label', 'invalid')

    def test_R07_15_propagation(self):
        self.fault('share.propagation', {'乙': 'changed', '戊': 'unchanged', '己': 'unchanged', '丙': 'restricted'})

    def test_R08_14_similar(self):
        self.fault('share.similar', [True, True])

    def test_R15_01_presets(self):
        self.fault('atlas.presets', 4)

    def test_R15_02_dynamic(self):
        self.fault('atlas.dynamic', ['included'])

    def test_R15_03_states(self):
        self.fault('atlas.states', ['not_comparable', 'conflicting', 'supported', 'not_supported', 'unresolved', 'running', 'awaiting', 'failed', 'cancelled', 'insufficient_data', 'untried', 'unresolved', 'not_supported'])

    def test_R15_04_coverage(self):
        self.fault('atlas.coverage', [9, 16])

    def test_R15_05_locked(self):
        self.fault('explore.locked', False)

    def test_R15_06_excess(self):
        self.fault('explore.excess', 2)

    def test_R15_07_reads(self):
        self.fault('explore.reads', 1)

    def test_R15_08_untestable(self):
        self.fault('explore.untestable', True)

    def test_R15_09_late(self):
        self.fault('retro.late', [False])

    def test_R15_10_first(self):
        self.fault('retro.first', ['sample', 'model'])

    def test_R15_11_natural(self):
        self.fault('retro.natural', [['comment'], ['comment']])

    def test_R15_12_verdicts(self):
        self.fault('retro.verdicts', ['supported', 'unanswered'])

    def test_R15_13_report(self):
        self.fault('explore.report', False)

    def test_R15_14_allocation(self):
        self.fault('explore.allocation', [3, 2])

    def test_R17_01_after(self):
        self.fault('share.after', [])

    def test_R17_02_distinguish(self):
        self.fault('paper.distinguish', True)

    def test_R17_03_decide_by(self):
        self.fault('paper.decide_by', ['2026-08-01T10:10:00Z'])

    def test_R17_04_reopen(self):
        self.fault('paper.reopen', False)

    def test_V93_01_first(self):
        self.fault('explore.first', ['ab', 'ac'])

    def test_V93_02_changed(self):
        self.fault('explore.changed', False)

    def test_V93_03_adaptive(self):
        self.fault('explore.adaptive', ['af'])

    def test_V93_04_freedom(self):
        self.fault('explore.freedom', 'invalid')

    def test_V93_05_counts(self):
        self.fault('explore.counts', [6])

    def test_V93_06_branch(self):
        self.fault('explore.branch', False)

    def test_V93_07_retained(self):
        self.fault('explore.retained', False)

    def test_V95_01_percent(self):
        self.fault('explore.percent', [40, 30, 20])

    def test_V95_02_uniform(self):
        self.fault('explore.uniform', [25, 25, 25])

    def test_V95_03_pool(self):
        self.fault('explore.pool', False)

    def test_V95_04_draws(self):
        self.fault('explore.draws', [[9832686616, 5696495146, 4834681464, 4147880349]])

    def test_V95_05_override(self):
        self.fault('explore.override', ['B', 'B'])

    def test_V97_01_repeat(self):
        self.fault('atlas.repeat', [20, 6, 0])

    def test_V97_02_overlap(self):
        self.fault('atlas.overlap', 'invalid')

    def test_V97_03_threshold_round(self):
        self.fault('atlas.threshold_round', 9)

    def test_V97_04_raw(self):
        self.fault('atlas.raw', 'invalid')

    def test_V97_05_disputed(self):
        self.fault('atlas.disputed', False)

    def test_V97_06_previous(self):
        self.fault('atlas.previous', False)

    def test_V98_01_entries(self):
        self.fault('atlas.entries', False)

    def test_V98_02_takeover(self):
        self.fault('atlas.takeover', False)

    def test_V98_03_saved(self):
        self.fault('atlas.saved', ['cleaning', 'platform', 'edge', 'state'])

    def test_V99_included(self):
        self.fault('atlas.included', 2)

    def test_V100_01_monthly(self):
        self.fault('explore.monthly', False)

    def test_V100_02_days(self):
        self.fault('explore.days', [0])

    def test_V100_03_challenge(self):
        self.fault('explore.challenge', False)

    def test_V100_04_authorized(self):
        self.fault('explore.authorized', [True])

    def test_V100_05_back(self):
        self.fault('explore.back', False)

    def test_V100_06_modified(self):
        self.fault('explore.modified', False)

    def test_V100_07_draft(self):
        self.fault('explore.draft', False)

    def test_V101_01_layers(self):
        self.fault('atlas.layers', ['trial', 'pending', 'unknown', 'branch'])

    def test_V101_02_isolated(self):
        self.fault('atlas.isolated', False)

    def test_V101_03_hidden(self):
        self.fault('atlas.hidden', False)

    def test_V102_01_changes(self):
        self.fault('atlas.changes', ['trial', 'question', 'resolved'])

    def test_V102_02_at_one(self):
        self.fault('atlas.at_one', ['closed'])

    def test_V102_03_changes(self):
        self.fault('atlas.changes', ['trial', 'question', 'resolved'])

    def test_V102_04_resume(self):
        self.fault('atlas.resume', False)

    def test_V103_01_same_change(self):
        self.fault('retro.same_change', False)

    def test_V103_02_then(self):
        self.fault('retro.then', [['comment', 'summary', 'slow'], []])

    def test_V103_03_now(self):
        self.fault('retro.now', ['base', 'comment', 'late', 'slow'])

    def test_V103_04_saved(self):
        self.fault('retro.saved', False)

    def test_V104_01_counts(self):
        self.fault('retro.counts', [9])

    def test_V104_02_trace(self):
        self.fault('retro.trace', ['sample', 'method'])

    def test_V104_03_endings(self):
        self.fault('retro.endings', [True])

    def test_V104_04_gaps(self):
        self.fault('retro.gaps', ['absent', 'absent'])

    def test_V104_05_revision(self):
        self.fault('retro.revision', False)

    def test_V105_01_then(self):
        self.fault('retro.then', [['comment', 'summary', 'slow'], []])

    def test_V105_02_now(self):
        self.fault('retro.now', ['base', 'comment', 'late', 'slow'])

    def test_V105_03_natural(self):
        self.fault('retro.natural', [['comment'], ['comment']])

    def test_V105_04_natural(self):
        self.fault('retro.natural', [['comment'], ['comment']])

    def test_V105_05_expensive(self):
        self.fault('retro.expensive', 'invalid')

    def test_V105_06_takeover(self):
        self.fault('retro.takeover', False)

    def test_V106_01_evidence(self):
        self.fault('retro.evidence', [10, 10, False])

    def test_V106_02_method(self):
        self.fault('retro.method', False)

    def test_V106_03_model(self):
        self.fault('retro.model', [1])

    def test_V106_04_findings(self):
        self.fault('retro.findings', [1, 1])

    def test_V106_05_original(self):
        self.fault('retro.original', False)

    def test_V107_01_modes(self):
        self.fault('retro.modes', 4)

    def test_V107_02_initial(self):
        self.fault('retro.initial', ['甲'])

    def test_V107_03_prediction_first(self):
        self.fault('retro.prediction_first', False)

    def test_V107_04_grouped(self):
        self.fault('retro.grouped', 3)

    def test_V107_05_read_later(self):
        self.fault('retro.read_later', True)

    def test_V108_01_verdicts(self):
        self.fault('retro.verdicts', ['supported', 'unanswered'])

    def test_V108_02_verdicts(self):
        self.fault('retro.verdicts', ['supported', 'unanswered'])

    def test_V108_03_unknown(self):
        self.fault('retro.unknown', 2)

    def test_V108_04_isolation(self):
        self.fault('retro.isolation', False)

    def test_V108_05_branch(self):
        self.fault('retro.branch', False)

    def test_V108_06_remaining(self):
        self.fault('retro.remaining', False)

    def test_V110_01_distinguish(self):
        self.fault('paper.distinguish', True)

    def test_V110_02_retained(self):
        self.fault('paper.retained', 4)

    def test_V110_03_destinations(self):
        self.fault('paper.destinations', ['extension'])

    def test_V110_04_waiting(self):
        self.fault('paper.waiting', False)

    def test_V110_05_defer(self):
        self.fault('paper.defer', False)

    def test_V111_01_reviews(self):
        self.fault('paper.reviews', 7)

    def test_V111_02_sealed(self):
        self.fault('paper.sealed', False)

    def test_V111_03_reply(self):
        self.fault('paper.reply', False)

    def test_V111_04_absent(self):
        self.fault('paper.absent', 2)

    def test_V111_05_unsupported(self):
        self.fault('paper.unsupported', [])

    def test_V111_06_changed(self):
        self.fault('paper.changed', False)

    def test_V111_07_old(self):
        self.fault('paper.old', False)

    def test_V112_stale(self):
        self.fault('paper.stale', False)

    def test_V219_01_other_label(self):
        self.fault('share.other_label', 'invalid')

    def test_V219_02_after(self):
        self.fault('share.after', [])

    def test_V219_03_figures(self):
        self.fault('paper.figures', [2])

    def test_V219_04_leak(self):
        self.fault('paper.leak', True)

    def test_V219_05_reopen(self):
        self.fault('paper.reopen', False)

    def test_V219_06_placeholder(self):
        self.fault('paper.placeholder', False)

    def test_V292_units(self):
        self.fault('paper.units', ['min'])

    def test_V294_reopen(self):
        self.fault('paper.reopen', False)

    def test_C01_owner(self):
        self.fault('share.owner', ['甲'])

    def test_C02_detail(self):
        self.fault('share.detail', ['ref', 'fields', 'body'])

    def test_C03_requests(self):
        self.fault('share.requests', 3)

    def test_C04_fields(self):
        self.fault('share.fields', [2])

    def test_C05_locks(self):
        self.fault('share.locks', ['coding', 'share'])

    def test_C06_old_only(self):
        self.fault('share.old_only', True)

    def test_C07_summary(self):
        self.fault('share.summary', 'invalid')

    def test_C08_cell(self):
        self.fault('atlas.cell', ['supported', 'mixed', 'not_applicable', 'protected'])

    def test_C09_start(self):
        self.fault('retro.start', [])

    def test_C10_cost(self):
        self.fault('explore.cost', 'registered')

    def test_C11_dropped(self):
        self.fault('explore.dropped', False)

    def test_C12_first(self):
        self.fault('retro.first', ['sample', 'model'])

    def test_C13_attention(self):
        self.fault('explore.attention', ['confirmed', 'confirmed', 'confirmed'])

    def test_C14_saved(self):
        self.fault('retro.saved', False)

    def test_C15_matched(self):
        self.fault('retro.matched', ['one'])

    def test_C16_split_opinions(self):
        self.fault('paper.split_opinions', 7)

    def test_D_same_request_id_dispatch_void_recover_requests(self):
        self.fault('share.requests', 3)

    def test_D_refusal_and_sweep_interrupted_owner_owner(self):
        self.fault('share.owner', ['甲'])

    def test_D_only_similar_similar(self):
        self.fault('share.similar', [True, True])

    def test_D_ding_extra_event_private_equal(self):
        self.fault('share.private_equal', False)

    def test_D_share_revoked_after_approval_effects(self):
        self.fault('share.effects', ['published', 'published', 'blocked', 'published'])

    def test_D_rule_on_two_datasets_and_two_forks_targets(self):
        self.fault('share.targets', 5)

    def test_D_six_borrow_kinds_1_copy_definition(self):
        self.fault('share.borrow.definition.copy', ['definition:parent'])

    def test_D_six_borrow_kinds_2_edit_definition(self):
        self.fault('share.borrow.definition.edit', 'invalid')

    def test_D_six_borrow_kinds_3_stop_definition(self):
        self.fault('share.borrow.definition.stop', ['no_auto'])

    def test_D_six_borrow_kinds_4_copy_ruleset(self):
        self.fault('share.borrow.ruleset.copy', ['ruleset'])

    def test_D_six_borrow_kinds_5_edit_ruleset(self):
        self.fault('share.borrow.ruleset.edit', 'invalid')

    def test_D_six_borrow_kinds_6_stop_ruleset(self):
        self.fault('share.borrow.ruleset.stop', ['no_run'])

    def test_D_six_borrow_kinds_7_copy_measure(self):
        self.fault('share.borrow.measure.copy', ['scale'])

    def test_D_six_borrow_kinds_8_edit_measure(self):
        self.fault('share.borrow.measure.edit', 'invalid')

    def test_D_six_borrow_kinds_9_stop_measure(self):
        self.fault('share.borrow.measure.stop', ['no_measure'])

    def test_D_six_borrow_kinds_10_copy_judgment_event(self):
        self.fault('share.borrow.judgment_event.copy', ['borrowed_case'])

    def test_D_six_borrow_kinds_11_edit_judgment_event(self):
        self.fault('share.borrow.judgment_event.edit', 'invalid')

    def test_D_six_borrow_kinds_12_stop_judgment_event(self):
        self.fault('share.borrow.judgment_event.stop', ['disabled'])

    def test_D_six_borrow_kinds_13_copy_script(self):
        self.fault('share.borrow.script.copy', ['script_copy'])

    def test_D_six_borrow_kinds_14_edit_script(self):
        self.fault('share.borrow.script.edit', 'invalid')

    def test_D_six_borrow_kinds_15_stop_script(self):
        self.fault('share.borrow.script.stop', ['no_proposal'])

    def test_D_six_borrow_kinds_16_copy_claim(self):
        self.fault('share.borrow.claim.copy', ['borrowed_claim'])

    def test_D_six_borrow_kinds_17_edit_claim(self):
        self.fault('share.borrow.claim.edit', 'invalid')

    def test_D_six_borrow_kinds_18_stop_claim(self):
        self.fault('share.borrow.claim.stop', ['restricted'])

    def test_D_supported_plus_insufficient_partial(self):
        self.fault('atlas.partial', [1])

    def test_D_late_arrived_at_at_one(self):
        self.fault('retro.at_one', [])

    def test_D_one_slot_two_grants_registrations(self):
        self.fault('explore.registrations', 2)

    def test_D_restore_record_without_selection_setup(self):
        self.fault('explore.setup', 'invalid')

    def test_D_original_decision_not_deletion_human(self):
        self.fault('retro.human', 'deleted')

    def test_D_missed_judgment_in_scope_scope(self):
        self.fault('explore.scope', 'invalid')

    def test_D_no_opening_judgment_opening(self):
        self.fault('retro.opening', True)

    def test_D_other_arm_summary_received_foreign(self):
        self.fault('retro.foreign', True)

    def test_D_two_destinations_in_sequence_destinations(self):
        self.fault('paper.destinations', ['extension'])

    def test_D_pair_after_deadline_change_reuse(self):
        self.fault('paper.reuse', True)


if __name__ == "__main__":
    sys.path.insert(0,str(Path(__file__).resolve().parent))
    import harness
    harness.main()
