"""Exact cross-field rules for the semantic census. Keys include file and position."""
from collections import defaultdict

RULES = defaultdict(set)


def rule(message, prefix, paths):
    for path in paths.split():
        RULES[prefix+path].add(message)


rule('changes.json scenario scripts.R_literal string', 'changes.json.scripts.R_literal.', '1 2')
rule('changes.json scenario scripts.R_note comment', 'changes.json.scripts.R_note.', '1 2')
rule('changes.json scenario scripts.do_literal string', 'changes.json.scripts.do_literal.', '1 2')
rule('changes.json scenario scripts.do_note comment', 'changes.json.scripts.do_note.', '1 2')
rule('changes.json scenario scripts.dynamic isolated change', 'changes.json.scripts.dynamic.', '1 2')
rule('changes.json scenario scripts.encoding isolated change', 'changes.json.scripts.encoding.', '1 2')
rule('changes.json scenario scripts.py_note comment', 'changes.json.scripts.py_note.', '1 2')
rule('changes.json.citation fixed scenario', 'changes.json.citation.', '0.2 1.2')
rule('changes.json.edits.coordinates fixed scenario', 'changes.json.edits.coordinates.range.', '0 1')
rule('changes.json.edits.font fixed scenario', '', 'changes.json.edits.font.font')
rule('changes.json.edits.title fixed scenario', '', 'changes.json.edits.title.title')
rule('changes.json.edits.unit fixed scenario', '', 'changes.json.edits.unit.units')
rule('changes.json.figure.data digest', '', 'changes.json.figure.data.sha256')
rule('changes.json.figure.spec fixed scenario', 'changes.json.figure.spec.', """
direction note range.0 scale title units variables variables.0
""")
rule('changes.json.figure.style fixed scenario', '', 'changes.json.figure.style.font')
rule('changes.json.filter plot inputs', '', """
changes.json.edits.filter.script changes.json.figure.spec.groups changes.json.figure.spec.groups.0
changes.json.figure.spec.groups.1 changes.json.plot_inputs.after changes.json.plot_inputs.after.0
changes.json.plot_inputs.before changes.json.plot_inputs.before.0 changes.json.plot_inputs.before.1
plot.csv.1.0 plot.csv.2.0 plot.csv.rows
""")
rule('comparison cells field', 'numbers.json.', """
cell.locator.comparison.field cell.locator.comparison.table rounding.0.result.locator.comparison.field
rounding.0.result.locator.comparison.table rounding.1.result.locator.comparison.field
rounding.1.result.locator.comparison.table rounding.2.result.locator.comparison.field
rounding.2.result.locator.comparison.table
""")
rule('comparison cells key AX', 'numbers.json.rounding.', """
0.result.locator.comparison.key 1.result.locator.comparison.key 2.result.locator.comparison.key
""")
rule('comparison cells key DX', '', 'numbers.json.cell.locator.comparison.key')
rule('comparison-0.0001.json.cells A-D unique order', 'comparison-0.0001.json.output.', """
cells cells.0.cell cells.1.cell cells.2.cell cells.3.cell
""")
rule('comparison-0.0001.json.cells.0.ci type', '', 'comparison-0.0001.json.output.cells.0.ci')
rule('comparison-0.0001.json.cells.0.cluster type', '', 'comparison-0.0001.json.output.cells.0.cluster')
rule('comparison-0.0001.json.cells.0.estimate', '', 'comparison-0.0001.json.output.cells.0.estimate')
rule('comparison-0.0001.json.cells.0.groups type', '', 'comparison-0.0001.json.output.cells.0.groups')
rule('comparison-0.0001.json.cells.0.level type', '', 'comparison-0.0001.json.output.cells.0.level')
rule('comparison-0.0001.json.cells.0.missing length', '', 'comparison-0.0001.json.output.cells.0.missing')
rule('comparison-0.0001.json.cells.0.n', '', 'comparison-0.0001.json.output.cells.0.n')
rule('comparison-0.0001.json.cells.0.reason type', '', 'comparison-0.0001.json.output.cells.0.reason')
rule('comparison-0.0001.json.cells.0.run', '', 'comparison-0.0001.json.output.cells.0.run')
rule('comparison-0.0001.json.cells.0.run_sha256', '', 'comparison-0.0001.json.output.cells.0.run_sha256')
rule('comparison-0.0001.json.cells.0.se type', '', 'comparison-0.0001.json.output.cells.0.se')
rule('comparison-0.0001.json.cells.0.se_type type', '', 'comparison-0.0001.json.output.cells.0.se_type')
rule('comparison-0.0001.json.cells.0.status', '', 'comparison-0.0001.json.output.cells.0.status')
rule('comparison-0.0001.json.cells.1.ci type', '', 'comparison-0.0001.json.output.cells.1.ci')
rule('comparison-0.0001.json.cells.1.cluster type', '', 'comparison-0.0001.json.output.cells.1.cluster')
rule('comparison-0.0001.json.cells.1.estimate', '', 'comparison-0.0001.json.output.cells.1.estimate')
rule('comparison-0.0001.json.cells.1.groups type', '', 'comparison-0.0001.json.output.cells.1.groups')
rule('comparison-0.0001.json.cells.1.level type', '', 'comparison-0.0001.json.output.cells.1.level')
rule('comparison-0.0001.json.cells.1.missing length', '', 'comparison-0.0001.json.output.cells.1.missing')
rule('comparison-0.0001.json.cells.1.n', '', 'comparison-0.0001.json.output.cells.1.n')
rule('comparison-0.0001.json.cells.1.reason type', '', 'comparison-0.0001.json.output.cells.1.reason')
rule('comparison-0.0001.json.cells.1.run', '', 'comparison-0.0001.json.output.cells.1.run')
rule('comparison-0.0001.json.cells.1.run_sha256', '', 'comparison-0.0001.json.output.cells.1.run_sha256')
rule('comparison-0.0001.json.cells.1.se type', '', 'comparison-0.0001.json.output.cells.1.se')
rule('comparison-0.0001.json.cells.1.se_type type', '', 'comparison-0.0001.json.output.cells.1.se_type')
rule('comparison-0.0001.json.cells.1.status', '', 'comparison-0.0001.json.output.cells.1.status')
rule('comparison-0.0001.json.cells.2.ci type', '', 'comparison-0.0001.json.output.cells.2.ci')
rule('comparison-0.0001.json.cells.2.cluster type', '', 'comparison-0.0001.json.output.cells.2.cluster')
rule('comparison-0.0001.json.cells.2.estimate', '', 'comparison-0.0001.json.output.cells.2.estimate')
rule('comparison-0.0001.json.cells.2.groups type', '', 'comparison-0.0001.json.output.cells.2.groups')
rule('comparison-0.0001.json.cells.2.level type', '', 'comparison-0.0001.json.output.cells.2.level')
rule('comparison-0.0001.json.cells.2.missing length', '', 'comparison-0.0001.json.output.cells.2.missing')
rule('comparison-0.0001.json.cells.2.n', '', 'comparison-0.0001.json.output.cells.2.n')
rule('comparison-0.0001.json.cells.2.reason type', '', 'comparison-0.0001.json.output.cells.2.reason')
rule('comparison-0.0001.json.cells.2.run', '', 'comparison-0.0001.json.output.cells.2.run')
rule('comparison-0.0001.json.cells.2.run_sha256', '', 'comparison-0.0001.json.output.cells.2.run_sha256')
rule('comparison-0.0001.json.cells.2.se type', '', 'comparison-0.0001.json.output.cells.2.se')
rule('comparison-0.0001.json.cells.2.se_type type', '', 'comparison-0.0001.json.output.cells.2.se_type')
rule('comparison-0.0001.json.cells.2.status', '', 'comparison-0.0001.json.output.cells.2.status')
rule('comparison-0.0001.json.cells.D.ci type', '', 'comparison-0.0001.json.output.cells.3.ci')
rule('comparison-0.0001.json.cells.D.cluster type', '', 'comparison-0.0001.json.output.cells.3.cluster')
rule('comparison-0.0001.json.cells.D.estimate type', '', 'comparison-0.0001.json.output.cells.3.estimate')
rule('comparison-0.0001.json.cells.D.groups type', '', 'comparison-0.0001.json.output.cells.3.groups')
rule('comparison-0.0001.json.cells.D.level type', '', 'comparison-0.0001.json.output.cells.3.level')
rule('comparison-0.0001.json.cells.D.missing length', '', 'comparison-0.0001.json.output.cells.3.missing')
rule('comparison-0.0001.json.cells.D.missing.0', '', 'comparison-0.0001.json.output.cells.3.missing.0')
rule('comparison-0.0001.json.cells.D.n type', '', 'comparison-0.0001.json.output.cells.3.n')
rule('comparison-0.0001.json.cells.D.reason', '', 'comparison-0.0001.json.output.cells.3.reason')
rule('comparison-0.0001.json.cells.D.run type', '', 'comparison-0.0001.json.output.cells.3.run')
rule('comparison-0.0001.json.cells.D.run_sha256 type', '', 'comparison-0.0001.json.output.cells.3.run_sha256')
rule('comparison-0.0001.json.cells.D.se type', '', 'comparison-0.0001.json.output.cells.3.se')
rule('comparison-0.0001.json.cells.D.se_type type', '', 'comparison-0.0001.json.output.cells.3.se_type')
rule('comparison-0.0001.json.cells.D.status', '', 'comparison-0.0001.json.output.cells.3.status')
rule('comparison-0.0001.json.comparison identity', 'graph.json.comparisons.1.', 'ref ref.id ref.sha256')
rule('comparison-0.0001.json.estimate_abs declared tolerance', '', """
comparison-0.0001.json.request.estimate_abs graph.json.comparisons.0.path
graph.json.comparisons.1.estimate_abs
""")
rule('comparison-0.0001.json.new_spec.variables inconsistent with comparison-0.001.json', 'graph.json.comparisons.1.new_spec.', """
variables variables.0 variables.1
""")
rule('comparison-0.0001.json.request must name three distinct runs', 'comparison-0.0001.json.request.', 'common_new common_old')
rule('comparison-0.0001.json.request run group', 'comparison-0.0001.json.request.', """
common_new common_new.id common_new.kind common_new.sha256 common_new.study.id common_new.version
common_old common_old.id common_old.kind common_old.sha256 common_old.study.id common_old.version
original_old original_old.id original_old.kind original_old.sha256 original_old.study.id
original_old.version
""")
rule('comparison-0.0001.json.se_abs declared tolerance', '', """
comparison-0.0001.json.request.se_abs graph.json.comparisons.1.se_abs
""")
rule('comparison-0.0001.json.steps length', '', 'comparison-0.0001.json.output.steps')
rule('comparison-0.0001.json.steps.0.delta', '', 'comparison-0.0001.json.output.steps.0.delta')
rule('comparison-0.0001.json.steps.0.from', 'comparison-0.0001.json.output.', 'steps steps.0.from')
rule('comparison-0.0001.json.steps.0.kind', '', 'comparison-0.0001.json.output.steps.0.kind')
rule('comparison-0.0001.json.steps.0.to', '', 'comparison-0.0001.json.output.steps.0.to')
rule('comparison-0.0001.json.steps.1.delta', '', 'comparison-0.0001.json.output.steps.1.delta')
rule('comparison-0.0001.json.steps.1.from', '', 'comparison-0.0001.json.output.steps.1.from')
rule('comparison-0.0001.json.steps.1.kind', '', 'comparison-0.0001.json.output.steps.1.kind')
rule('comparison-0.0001.json.steps.1.to', '', 'comparison-0.0001.json.output.steps.1.to')
rule('comparison-0.0001.json.total.delta', '', 'comparison-0.0001.json.output.total.delta')
rule('comparison-0.001.json.cells A-D unique order', 'comparison-0.001.json.output.', """
cells cells.0.cell cells.1.cell cells.2.cell cells.3.cell
""")
rule('comparison-0.001.json.cells.0.ci type', '', 'comparison-0.001.json.output.cells.0.ci')
rule('comparison-0.001.json.cells.0.cluster type', '', 'comparison-0.001.json.output.cells.0.cluster')
rule('comparison-0.001.json.cells.0.estimate', '', """
comparison-0.001.json.output.cells.0.estimate receipts/A1/outputs/out/report.json.estimate
""")
rule('comparison-0.001.json.cells.0.groups type', '', 'comparison-0.001.json.output.cells.0.groups')
rule('comparison-0.001.json.cells.0.level type', '', 'comparison-0.001.json.output.cells.0.level')
rule('comparison-0.001.json.cells.0.missing length', '', 'comparison-0.001.json.output.cells.0.missing')
rule('comparison-0.001.json.cells.0.n', '', 'comparison-0.001.json.output.cells.0.n')
rule('comparison-0.001.json.cells.0.reason type', '', 'comparison-0.001.json.output.cells.0.reason')
rule('comparison-0.001.json.cells.0.run', '', 'comparison-0.001.json.output.cells.0.run')
rule('comparison-0.001.json.cells.0.run_sha256', '', 'comparison-0.001.json.output.cells.0.run_sha256')
rule('comparison-0.001.json.cells.0.se type', '', 'comparison-0.001.json.output.cells.0.se')
rule('comparison-0.001.json.cells.0.se_type type', '', 'comparison-0.001.json.output.cells.0.se_type')
rule('comparison-0.001.json.cells.0.status', '', 'comparison-0.001.json.output.cells.0.status')
rule('comparison-0.001.json.cells.1.ci type', '', 'comparison-0.001.json.output.cells.1.ci')
rule('comparison-0.001.json.cells.1.cluster type', '', 'comparison-0.001.json.output.cells.1.cluster')
rule('comparison-0.001.json.cells.1.estimate', '', """
comparison-0.001.json.output.cells.1.estimate receipts/A2/outputs/out/report.json.estimate
""")
rule('comparison-0.001.json.cells.1.groups type', '', 'comparison-0.001.json.output.cells.1.groups')
rule('comparison-0.001.json.cells.1.level type', '', 'comparison-0.001.json.output.cells.1.level')
rule('comparison-0.001.json.cells.1.missing length', '', 'comparison-0.001.json.output.cells.1.missing')
rule('comparison-0.001.json.cells.1.n', '', 'comparison-0.001.json.output.cells.1.n')
rule('comparison-0.001.json.cells.1.reason type', '', 'comparison-0.001.json.output.cells.1.reason')
rule('comparison-0.001.json.cells.1.run', '', 'comparison-0.001.json.output.cells.1.run')
rule('comparison-0.001.json.cells.1.run_sha256', '', 'comparison-0.001.json.output.cells.1.run_sha256')
rule('comparison-0.001.json.cells.1.se type', '', 'comparison-0.001.json.output.cells.1.se')
rule('comparison-0.001.json.cells.1.se_type type', '', 'comparison-0.001.json.output.cells.1.se_type')
rule('comparison-0.001.json.cells.1.status', '', 'comparison-0.001.json.output.cells.1.status')
rule('comparison-0.001.json.cells.2.ci type', '', 'comparison-0.001.json.output.cells.2.ci')
rule('comparison-0.001.json.cells.2.cluster type', '', 'comparison-0.001.json.output.cells.2.cluster')
rule('comparison-0.001.json.cells.2.estimate', '', """
comparison-0.001.json.output.cells.2.estimate receipts/A3/outputs/out/report.json.estimate
""")
rule('comparison-0.001.json.cells.2.groups type', '', 'comparison-0.001.json.output.cells.2.groups')
rule('comparison-0.001.json.cells.2.level type', '', 'comparison-0.001.json.output.cells.2.level')
rule('comparison-0.001.json.cells.2.missing length', '', 'comparison-0.001.json.output.cells.2.missing')
rule('comparison-0.001.json.cells.2.n', '', 'comparison-0.001.json.output.cells.2.n')
rule('comparison-0.001.json.cells.2.reason type', '', 'comparison-0.001.json.output.cells.2.reason')
rule('comparison-0.001.json.cells.2.run', '', 'comparison-0.001.json.output.cells.2.run')
rule('comparison-0.001.json.cells.2.run_sha256', '', 'comparison-0.001.json.output.cells.2.run_sha256')
rule('comparison-0.001.json.cells.2.se type', '', 'comparison-0.001.json.output.cells.2.se')
rule('comparison-0.001.json.cells.2.se_type type', '', 'comparison-0.001.json.output.cells.2.se_type')
rule('comparison-0.001.json.cells.2.status', '', 'comparison-0.001.json.output.cells.2.status')
rule('comparison-0.001.json.cells.D.ci type', '', 'comparison-0.001.json.output.cells.3.ci')
rule('comparison-0.001.json.cells.D.cluster type', '', 'comparison-0.001.json.output.cells.3.cluster')
rule('comparison-0.001.json.cells.D.estimate type', '', 'comparison-0.001.json.output.cells.3.estimate')
rule('comparison-0.001.json.cells.D.groups type', '', 'comparison-0.001.json.output.cells.3.groups')
rule('comparison-0.001.json.cells.D.level type', '', 'comparison-0.001.json.output.cells.3.level')
rule('comparison-0.001.json.cells.D.missing length', '', 'comparison-0.001.json.output.cells.3.missing')
rule('comparison-0.001.json.cells.D.missing.0', '', 'comparison-0.001.json.output.cells.3.missing.0')
rule('comparison-0.001.json.cells.D.n type', '', 'comparison-0.001.json.output.cells.3.n')
rule('comparison-0.001.json.cells.D.reason', '', """
comparison-0.001.json.output.cells.3.reason graph.json.comparisons.0.new_spec.variables.0
graph.json.comparisons.0.new_spec.variables.1
""")
rule('comparison-0.001.json.cells.D.run type', '', 'comparison-0.001.json.output.cells.3.run')
rule('comparison-0.001.json.cells.D.run_sha256 type', '', 'comparison-0.001.json.output.cells.3.run_sha256')
rule('comparison-0.001.json.cells.D.se type', '', 'comparison-0.001.json.output.cells.3.se')
rule('comparison-0.001.json.cells.D.se_type type', '', 'comparison-0.001.json.output.cells.3.se_type')
rule('comparison-0.001.json.cells.D.status', '', """
comparison-0.001.json.output.cells.3.status graph.json.comparisons.0.new_spec.variables
""")
rule('comparison-0.001.json.common_new run', 'comparison-0.001.json.request.common_new.', 'id sha256')
rule('comparison-0.001.json.common_new version/kind', '', 'comparison-0.001.json.request.common_new.kind')
rule('comparison-0.001.json.common_old run', 'comparison-0.001.json.request.common_old.', 'id sha256')
rule('comparison-0.001.json.common_old version/kind', '', 'comparison-0.001.json.request.common_old.kind')
rule('comparison-0.001.json.estimate_abs declared tolerance', '', """
comparison-0.001.json.request.estimate_abs graph.json.comparisons.0.estimate_abs
graph.json.comparisons.1.path
""")
rule('comparison-0.001.json.original_old run', 'comparison-0.001.json.request.original_old.', 'id sha256')
rule('comparison-0.001.json.original_old version/kind', '', 'comparison-0.001.json.request.original_old.kind')
rule('comparison-0.001.json.request must name three distinct runs', 'comparison-0.001.json.request.', 'common_new common_old')
rule('comparison-0.001.json.request.common_new run identity', 'comparison-0.001.json.request.common_new.', 'study.id version')
rule('comparison-0.001.json.request.common_old run identity', 'comparison-0.001.json.request.common_old.', 'study.id version')
rule('comparison-0.001.json.request.original_old run identity', 'comparison-0.001.json.request.original_old.', """
study.id version
""")
rule('comparison-0.001.json.se_abs declared tolerance', '', """
comparison-0.001.json.request.se_abs graph.json.comparisons.0.se_abs
""")
rule('comparison-0.001.json.steps length', '', 'comparison-0.001.json.output.steps')
rule('comparison-0.001.json.steps.0.delta', '', 'comparison-0.001.json.output.steps.0.delta')
rule('comparison-0.001.json.steps.0.from', 'comparison-0.001.json.output.', 'steps steps.0.from')
rule('comparison-0.001.json.steps.0.kind', '', 'comparison-0.001.json.output.steps.0.kind')
rule('comparison-0.001.json.steps.0.to', '', 'comparison-0.001.json.output.steps.0.to')
rule('comparison-0.001.json.steps.1.delta', '', 'comparison-0.001.json.output.steps.1.delta')
rule('comparison-0.001.json.steps.1.from', '', 'comparison-0.001.json.output.steps.1.from')
rule('comparison-0.001.json.steps.1.kind', '', 'comparison-0.001.json.output.steps.1.kind')
rule('comparison-0.001.json.steps.1.to', '', 'comparison-0.001.json.output.steps.1.to')
rule('comparison-0.001.json.total.delta', '', 'comparison-0.001.json.output.total.delta')
rule('evidence.json scenario four evidence per assertion', '', 'evidence.json.four.1.evidence.0.scope')
rule('evidence.json scenario four scope', 'evidence.json.four.', '1.wording.scope 2.wording.scope 3.wording.scope')
rule('evidence.json scenario sources.a.scope claims declared population', '', 'evidence.json.sources.a.scope')
rule('evidence.json scenario sources.b individual evidence', 'evidence.json.sources.b.', 'primary reviewed')
rule('evidence.json scenario sources.b.scope claims declared population', '', 'evidence.json.sources.b.scope')
rule('evidence.json scenario sources.d individual evidence', '', 'evidence.json.sources.d.primary')
rule('evidence.json scenario sources.d.scope claims declared population', '', 'evidence.json.sources.d.scope')
rule('evidence.json scenario sources.e claim identity', 'evidence.json.sources.e.ref.', 'study.id version')
rule('evidence.json scenario sources.e individual evidence', 'evidence.json.sources.e.', 'primary reviewed')
rule('evidence.json scenario sources.e.scope claims declared population', '', 'evidence.json.sources.e.scope')
rule('evidence.json scenario sources.f claim identity', 'evidence.json.sources.f.ref.', 'study.id version')
rule('evidence.json scenario sources.f.scope claims declared population', '', 'evidence.json.sources.f.scope')
rule('evidence.json scenario sources.g claim identity', 'evidence.json.sources.g.ref.', 'study.id version')
rule('evidence.json scenario sources.g individual evidence', '', 'evidence.json.sources.g.primary')
rule('evidence.json scenario sources.g.scope claims declared population', '', 'evidence.json.sources.g.scope')
rule('evidence.json scenario three evidence per assertion', 'evidence.json.three.', """
1.evidence.0.scope 2.evidence.0.primary 2.evidence.0.scope
""")
rule('evidence.json scenario three scope', 'evidence.json.three.', '1.wording.scope 2.wording.scope')
rule('evidence.json.aliases fixed scenario', 'evidence.json.aliases.', 'reply 回覆')
rule('evidence.json.assertions sentence coverage', '', 'evidence.json.sentence')
rule('evidence.json.assertions.0 text/span', 'evidence.json.assertions.0.', 'span.0 span.1 text')
rule('evidence.json.assertions.0 word_span', 'evidence.json.assertions.0.', 'word_span word_span.1')
rule('evidence.json.assertions.0 word_span whole assertion', '', 'evidence.json.assertions.0.word_span.0')
rule('evidence.json.assertions.1 text/span', 'evidence.json.assertions.1.', 'span.0 span.1 text')
rule('evidence.json.assertions.1 word_span', 'evidence.json.assertions.1.', 'word_span word_span.1')
rule('evidence.json.assertions.1 word_span whole assertion', '', 'evidence.json.assertions.1.word_span.0')
rule('evidence.json.assertions.2 text/span', 'evidence.json.assertions.2.', 'span.0 span.1 text')
rule('evidence.json.assertions.2 word_span', 'evidence.json.assertions.2.', 'word_span word_span.1')
rule('evidence.json.assertions.2 word_span whole assertion', '', 'evidence.json.assertions.2.word_span.0')
rule('evidence.json.assertions.3 text/span', 'evidence.json.assertions.3.', 'span.0 span.1 text')
rule('evidence.json.assertions.3 word_span', 'evidence.json.assertions.3.', 'word_span word_span.1')
rule('evidence.json.assertions.3 word_span whole assertion', '', 'evidence.json.assertions.3.word_span.0')
rule('evidence.json.captions fixed scenario', 'evidence.json.captions.', '0.0 0.1 1.0 1.1')
rule('evidence.json.cases.irrelevant source', '', 'evidence.json.cases.irrelevant.0')
rule('evidence.json.cases.negative source', '', 'evidence.json.cases.negative.0')
rule('evidence.json.cases.only_secondary source', '', 'evidence.json.cases.only_secondary.0')
rule('evidence.json.cases.partial source', '', 'evidence.json.cases.partial.0')
rule('evidence.json.cases.positive source', '', 'evidence.json.cases.positive.0')
rule('evidence.json.cases.secondary_partial source', 'evidence.json.cases.secondary_partial.', '0 1')
rule('evidence.json.cases.subgroup source', 'evidence.json.cases.subgroup.', '0 1')
rule('evidence.json.cases.supplement source', 'evidence.json.cases.supplement.', '0 1')
rule('evidence.json.cases.unchecked source', '', 'evidence.json.cases.unchecked.0')
rule('evidence.json.chain fixed scenario', '', 'evidence.json.chain.interaction.0')
rule('evidence.json.evidence.ref', 'evidence.json.', """
assertions.0.evidence.0.ref assertions.0.evidence.0.ref.id assertions.0.evidence.0.ref.sha256
assertions.0.evidence.0.ref.study.id assertions.0.evidence.0.ref.version assertions.1.evidence.0.ref
assertions.1.evidence.0.ref.id assertions.1.evidence.0.ref.sha256 assertions.1.evidence.0.ref.study.id
assertions.1.evidence.0.ref.version assertions.2.evidence.0.ref assertions.2.evidence.0.ref.id
assertions.2.evidence.0.ref.sha256 assertions.2.evidence.0.ref.study.id
assertions.2.evidence.0.ref.version assertions.2.evidence.1.ref assertions.2.evidence.1.ref.id
assertions.2.evidence.1.ref.sha256 assertions.2.evidence.1.ref.study.id
assertions.2.evidence.1.ref.version assertions.3.evidence.0.ref assertions.3.evidence.0.ref.id
assertions.3.evidence.0.ref.sha256 assertions.3.evidence.0.ref.study.id
assertions.3.evidence.0.ref.version assertions.3.evidence.1.ref assertions.3.evidence.1.ref.id
assertions.3.evidence.1.ref.sha256 assertions.3.evidence.1.ref.study.id
assertions.3.evidence.1.ref.version four.0.evidence.0.ref four.0.evidence.0.ref.id
four.0.evidence.0.ref.sha256 four.0.evidence.0.ref.study.id four.0.evidence.0.ref.version
four.1.evidence.0.ref four.1.evidence.0.ref.id four.1.evidence.0.ref.sha256 four.1.evidence.0.ref.study.id
four.1.evidence.0.ref.version sources.a.ref.study.id sources.a.ref.version sources.b.ref.study.id
sources.b.ref.version sources.c.ref.study.id sources.c.ref.version sources.d.ref.study.id
sources.d.ref.version three.0.evidence.0.ref three.0.evidence.0.ref.id three.0.evidence.0.ref.sha256
three.0.evidence.0.ref.study.id three.0.evidence.0.ref.version three.1.evidence.0.ref
three.1.evidence.0.ref.id three.1.evidence.0.ref.sha256 three.1.evidence.0.ref.study.id
three.1.evidence.0.ref.version three.2.evidence.0.ref three.2.evidence.0.ref.id
three.2.evidence.0.ref.sha256 three.2.evidence.0.ref.study.id three.2.evidence.0.ref.version
""")
rule('evidence.json.evidence.ref version/kind', 'evidence.json.', """
assertions.0.evidence.0.ref.kind assertions.1.evidence.0.ref.kind assertions.2.evidence.0.ref.kind
assertions.2.evidence.1.ref.kind assertions.3.evidence.0.ref.kind assertions.3.evidence.1.ref.kind
four.0.evidence.0.ref.kind four.1.evidence.0.ref.kind three.0.evidence.0.ref.kind
three.1.evidence.0.ref.kind three.2.evidence.0.ref.kind
""")
rule('evidence.json.four.0 word_span', 'evidence.json.four.0.', 'word_span word_span.1')
rule('evidence.json.four.0 word_span whole assertion', '', 'evidence.json.four.0.word_span.0')
rule('evidence.json.four.1 evidence', '', 'evidence.json.four.1.evidence')
rule('evidence.json.four.1 word_span', 'evidence.json.four.1.', 'word_span word_span.1')
rule('evidence.json.four.2 word_span', 'evidence.json.four.2.', 'word_span word_span.1')
rule('evidence.json.four.2 word_span whole assertion', '', 'evidence.json.four.2.word_span.0')
rule('evidence.json.four.2.evidence.0 object type', '', 'evidence.json.four.2.evidence')
rule('evidence.json.four.3 word_span', 'evidence.json.four.3.', 'word_span word_span.1')
rule('evidence.json.four.3 word_span whole assertion', '', 'evidence.json.four.3.word_span.0')
rule('evidence.json.four.3.evidence.0 object type', '', 'evidence.json.four.3.evidence')
rule('evidence.json.levels fixed scenario', 'evidence.json.levels.', '0 1')
rule('evidence.json.mentions.0 sentence binding', 'evidence.json.', """
mentions mentions.0.document mentions.0.document.id mentions.0.document.study.id
mentions.0.document.version mentions.0.sentence mentions.0.sentence.id mentions.0.sentence.study.id
mentions.0.sentence.version
""")
rule('evidence.json.mentions.0 text/span', 'evidence.json.', """
document document.0 document.1 document.2 document.3 document.4 document.5 document.6
mentions.0.document.sha256 mentions.0.sentence.sha256 mentions.0.span.0 mentions.0.text
""")
rule('evidence.json.mentions.0.document registered version', 'evidence.json.registration.0.', """
document document.id document.kind document.sha256 document.study.id document.version
""")
rule('evidence.json.mentions.0.document version/kind', '', 'evidence.json.mentions.0.document.kind')
rule('evidence.json.mentions.0.result registered binding', '', 'evidence.json.registration.0.result')
rule('evidence.json.mentions.0.sentence registered version', 'evidence.json.', """
registration registration.0.sentence registration.0.sentence.id registration.0.sentence.kind
registration.0.sentence.sha256 registration.0.sentence.study.id registration.0.sentence.version
""")
rule('evidence.json.mentions.0.sentence version/kind', '', 'evidence.json.mentions.0.sentence.kind')
rule('evidence.json.mentions.1 result version', 'evidence.json.', """
mentions.1.result.locator.comparison.field mentions.1.result.locator.comparison.key
mentions.1.result.locator.comparison.table mentions.1.result.ref mentions.1.result.ref.id
mentions.1.result.ref.sha256 mentions.1.result.ref.study.id mentions.1.result.ref.version
result.locator.comparison.field result.locator.comparison.key result.locator.comparison.table result.ref
result.ref.id result.ref.sha256 result.ref.study.id result.ref.version
""")
rule('evidence.json.mentions.1 sentence binding', 'evidence.json.mentions.1.', """
document document.id document.study.id document.version sentence sentence.id sentence.study.id
sentence.version
""")
rule('evidence.json.mentions.1 text/span', 'evidence.json.mentions.1.', 'document.sha256 sentence.sha256 span.0 text')
rule('evidence.json.mentions.1.document registered version', 'evidence.json.registration.1.', """
document document.id document.kind document.sha256 document.study.id document.version
""")
rule('evidence.json.mentions.1.document version/kind', '', 'evidence.json.mentions.1.document.kind')
rule('evidence.json.mentions.1.result registered binding', 'evidence.json.registration.1.result.', """
locator.comparison.field locator.comparison.key locator.comparison.table ref ref.id ref.sha256
ref.study.id ref.version
""")
rule('evidence.json.mentions.1.result.comparison.table enum', '', 'evidence.json.mentions.1.result.locator.comparison.table')
rule('evidence.json.mentions.1.result.ref version/kind', '', 'evidence.json.mentions.1.result.ref.kind')
rule('evidence.json.mentions.1.sentence registered version', 'evidence.json.registration.1.', """
sentence sentence.id sentence.kind sentence.sha256 sentence.study.id sentence.version
""")
rule('evidence.json.mentions.1.sentence version/kind', '', 'evidence.json.mentions.1.sentence.kind')
rule('evidence.json.mentions.2 result version', 'evidence.json.mentions.2.result.', """
locator.comparison.field locator.comparison.key locator.comparison.table ref ref.id ref.sha256
ref.study.id ref.version
""")
rule('evidence.json.mentions.2 sentence binding', 'evidence.json.mentions.2.', """
document document.id document.study.id document.version sentence sentence.id sentence.study.id
sentence.version
""")
rule('evidence.json.mentions.2 text/span', 'evidence.json.mentions.2.', 'document.sha256 sentence.sha256 span.0 text')
rule('evidence.json.mentions.2.document registered version', 'evidence.json.registration.2.', """
document document.id document.kind document.sha256 document.study.id document.version
""")
rule('evidence.json.mentions.2.document version/kind', '', 'evidence.json.mentions.2.document.kind')
rule('evidence.json.mentions.2.result registered binding', 'evidence.json.registration.2.result.', """
locator.comparison.field locator.comparison.key locator.comparison.table ref ref.id ref.sha256
ref.study.id ref.version
""")
rule('evidence.json.mentions.2.result.comparison.table enum', '', 'evidence.json.mentions.2.result.locator.comparison.table')
rule('evidence.json.mentions.2.result.ref version/kind', '', 'evidence.json.mentions.2.result.ref.kind')
rule('evidence.json.mentions.2.sentence registered version', 'evidence.json.registration.2.', """
sentence sentence.id sentence.kind sentence.sha256 sentence.study.id sentence.version
""")
rule('evidence.json.mentions.2.sentence version/kind', '', 'evidence.json.mentions.2.sentence.kind')
rule('evidence.json.mentions.3 result version', 'evidence.json.mentions.3.result.', """
locator.comparison.field locator.comparison.key locator.comparison.table ref ref.id ref.sha256
ref.study.id ref.version
""")
rule('evidence.json.mentions.3 sentence binding', 'evidence.json.mentions.3.', """
document document.id document.study.id document.version sentence sentence.id sentence.study.id
sentence.version
""")
rule('evidence.json.mentions.3 text/span', 'evidence.json.mentions.3.', 'document.sha256 sentence.sha256 span.0 text')
rule('evidence.json.mentions.3.document registered version', 'evidence.json.registration.3.', """
document document.id document.kind document.sha256 document.study.id document.version
""")
rule('evidence.json.mentions.3.document version/kind', '', 'evidence.json.mentions.3.document.kind')
rule('evidence.json.mentions.3.result registered binding', 'evidence.json.registration.3.result.', """
locator.comparison.field locator.comparison.key locator.comparison.table ref ref.id ref.sha256
ref.study.id ref.version
""")
rule('evidence.json.mentions.3.result.comparison.table enum', '', 'evidence.json.mentions.3.result.locator.comparison.table')
rule('evidence.json.mentions.3.result.ref version/kind', '', 'evidence.json.mentions.3.result.ref.kind')
rule('evidence.json.mentions.3.sentence registered version', 'evidence.json.registration.3.', """
sentence sentence.id sentence.kind sentence.sha256 sentence.study.id sentence.version
""")
rule('evidence.json.mentions.3.sentence version/kind', '', 'evidence.json.mentions.3.sentence.kind')
rule('evidence.json.mentions.4 result version', 'evidence.json.mentions.4.result.', """
locator.comparison.field locator.comparison.key locator.comparison.table ref ref.id ref.sha256
ref.study.id ref.version
""")
rule('evidence.json.mentions.4 sentence binding', 'evidence.json.mentions.4.', """
document document.id document.study.id document.version sentence sentence.id sentence.study.id
sentence.version
""")
rule('evidence.json.mentions.4 text/span', 'evidence.json.mentions.4.', 'document.sha256 sentence.sha256 span.0 text')
rule('evidence.json.mentions.4.document registered version', 'evidence.json.registration.4.', """
document document.id document.kind document.sha256 document.study.id document.version
""")
rule('evidence.json.mentions.4.document version/kind', '', 'evidence.json.mentions.4.document.kind')
rule('evidence.json.mentions.4.result registered binding', 'evidence.json.registration.4.result.', """
locator.comparison.field locator.comparison.key locator.comparison.table ref ref.id ref.sha256
ref.study.id ref.version
""")
rule('evidence.json.mentions.4.result.comparison.table enum', '', 'evidence.json.mentions.4.result.locator.comparison.table')
rule('evidence.json.mentions.4.result.ref version/kind', '', 'evidence.json.mentions.4.result.ref.kind')
rule('evidence.json.mentions.4.sentence registered version', 'evidence.json.registration.4.', """
sentence sentence.id sentence.kind sentence.sha256 sentence.study.id sentence.version
""")
rule('evidence.json.mentions.4.sentence version/kind', '', 'evidence.json.mentions.4.sentence.kind')
rule('evidence.json.mentions.5 result version', 'evidence.json.mentions.5.result.', """
locator.comparison.field locator.comparison.key locator.comparison.table ref ref.id ref.sha256
ref.study.id ref.version
""")
rule('evidence.json.mentions.5 sentence binding', 'evidence.json.mentions.5.', """
document document.id document.study.id document.version sentence sentence.id sentence.study.id
sentence.version
""")
rule('evidence.json.mentions.5 text/span', 'evidence.json.mentions.5.', 'document.sha256 sentence.sha256 span.0 text')
rule('evidence.json.mentions.5.document registered version', 'evidence.json.registration.5.', """
document document.id document.kind document.sha256 document.study.id document.version
""")
rule('evidence.json.mentions.5.document version/kind', '', 'evidence.json.mentions.5.document.kind')
rule('evidence.json.mentions.5.result registered binding', 'evidence.json.registration.5.result.', """
locator.comparison.field locator.comparison.key locator.comparison.table ref ref.id ref.sha256
ref.study.id ref.version
""")
rule('evidence.json.mentions.5.result.comparison.table enum', '', 'evidence.json.mentions.5.result.locator.comparison.table')
rule('evidence.json.mentions.5.result.ref version/kind', '', 'evidence.json.mentions.5.result.ref.kind')
rule('evidence.json.mentions.5.sentence registered version', 'evidence.json.registration.5.', """
sentence sentence.id sentence.kind sentence.sha256 sentence.study.id sentence.version
""")
rule('evidence.json.mentions.5.sentence version/kind', '', 'evidence.json.mentions.5.sentence.kind')
rule('evidence.json.mentions.6 occurrence count', 'evidence.json.', 'document mentions')
rule('evidence.json.mentions.6 registered count', '', 'evidence.json.registration')
rule('evidence.json.mentions.6 result version', 'evidence.json.mentions.6.result.', """
locator.comparison.field locator.comparison.key locator.comparison.table ref ref.id ref.sha256
ref.study.id ref.version
""")
rule('evidence.json.mentions.6 sentence binding', 'evidence.json.mentions.6.', """
document document.id document.study.id document.version sentence sentence.id sentence.study.id
sentence.version
""")
rule('evidence.json.mentions.6 text/span', 'evidence.json.mentions.6.', 'document.sha256 sentence.sha256 span.0 text')
rule('evidence.json.mentions.6.document registered version', 'evidence.json.registration.6.', """
document document.id document.kind document.sha256 document.study.id document.version
""")
rule('evidence.json.mentions.6.document version/kind', '', 'evidence.json.mentions.6.document.kind')
rule('evidence.json.mentions.6.result registered binding', 'evidence.json.registration.6.result.', """
locator.comparison.field locator.comparison.key locator.comparison.table ref ref.id ref.sha256
ref.study.id ref.version
""")
rule('evidence.json.mentions.6.result.comparison.table enum', '', 'evidence.json.mentions.6.result.locator.comparison.table')
rule('evidence.json.mentions.6.result.ref version/kind', '', 'evidence.json.mentions.6.result.ref.kind')
rule('evidence.json.mentions.6.sentence registered version', 'evidence.json.registration.6.', """
sentence sentence.id sentence.kind sentence.sha256 sentence.study.id sentence.version
""")
rule('evidence.json.mentions.6.sentence version/kind', '', 'evidence.json.mentions.6.sentence.kind')
rule('evidence.json.mixed fixed scenario', 'evidence.json.mixed.', 'estimate n')
rule('evidence.json.registration.1.result.comparison.table enum', '', """
evidence.json.registration.1.result.locator.comparison.table
""")
rule('evidence.json.registration.1.result.ref version/kind', '', 'evidence.json.registration.1.result.ref.kind')
rule('evidence.json.registration.2.result.comparison.table enum', '', """
evidence.json.registration.2.result.locator.comparison.table
""")
rule('evidence.json.registration.2.result.ref version/kind', '', 'evidence.json.registration.2.result.ref.kind')
rule('evidence.json.registration.3.result.comparison.table enum', '', """
evidence.json.registration.3.result.locator.comparison.table
""")
rule('evidence.json.registration.3.result.ref version/kind', '', 'evidence.json.registration.3.result.ref.kind')
rule('evidence.json.registration.4.result.comparison.table enum', '', """
evidence.json.registration.4.result.locator.comparison.table
""")
rule('evidence.json.registration.4.result.ref version/kind', '', 'evidence.json.registration.4.result.ref.kind')
rule('evidence.json.registration.5.result.comparison.table enum', '', """
evidence.json.registration.5.result.locator.comparison.table
""")
rule('evidence.json.registration.5.result.ref version/kind', '', 'evidence.json.registration.5.result.ref.kind')
rule('evidence.json.registration.6.result.comparison.table enum', '', """
evidence.json.registration.6.result.locator.comparison.table
""")
rule('evidence.json.registration.6.result.ref version/kind', '', 'evidence.json.registration.6.result.ref.kind')
rule('evidence.json.result.comparison.table enum', '', 'evidence.json.result.locator.comparison.table')
rule('evidence.json.result.ref version/kind', '', 'evidence.json.result.ref.kind')
rule('evidence.json.reuse fixed scenario', 'evidence.json.reuse.', '0 1')
rule('evidence.json.revision fixed scenario', 'evidence.json.revision.', '0.0 0.1 1.0')
rule('evidence.json.sample fixed scenario', '', 'evidence.json.sample.1')
rule('evidence.json.sources.a identity', '', 'evidence.json.sources.a.ref.id')
rule('evidence.json.sources.a.ref claims content', 'evidence.json.', 'claims.a claims.a.0 claims.a.1 sources.a.ref.sha256')
rule('evidence.json.sources.a.ref version/kind', '', 'evidence.json.sources.a.ref.kind')
rule('evidence.json.sources.b identity', '', 'evidence.json.sources.b.ref.id')
rule('evidence.json.sources.b.ref claims content', 'evidence.json.', 'claims.b claims.b.0 claims.b.1 sources.b.ref.sha256')
rule('evidence.json.sources.b.ref version/kind', '', 'evidence.json.sources.b.ref.kind')
rule('evidence.json.sources.c identity', '', 'evidence.json.sources.c.ref.id')
rule('evidence.json.sources.c.ref claims content', 'evidence.json.', 'claims.c claims.c.0 claims.c.1 sources.c.ref.sha256')
rule('evidence.json.sources.c.ref version/kind', '', 'evidence.json.sources.c.ref.kind')
rule('evidence.json.sources.d identity', '', 'evidence.json.sources.d.ref.id')
rule('evidence.json.sources.d.ref claims content', 'evidence.json.', 'claims.d claims.d.0 claims.d.1 sources.d.ref.sha256')
rule('evidence.json.sources.d.ref version/kind', '', 'evidence.json.sources.d.ref.kind')
rule('evidence.json.sources.e identity', '', 'evidence.json.sources.e.ref.id')
rule('evidence.json.sources.e.ref claims content', 'evidence.json.', 'claims.e claims.e.0 claims.e.1 sources.e.ref.sha256')
rule('evidence.json.sources.e.ref version/kind', '', 'evidence.json.sources.e.ref.kind')
rule('evidence.json.sources.f identity', '', 'evidence.json.sources.f.ref.id')
rule('evidence.json.sources.f.ref claims content', 'evidence.json.', 'claims.f claims.f.0 claims.f.1 sources.f.ref.sha256')
rule('evidence.json.sources.f.ref version/kind', '', 'evidence.json.sources.f.ref.kind')
rule('evidence.json.sources.g identity', '', 'evidence.json.sources.g.ref.id')
rule('evidence.json.sources.g.ref claims content', 'evidence.json.', 'claims.g claims.g.0 claims.g.1 sources.g.ref.sha256')
rule('evidence.json.sources.g.ref version/kind', '', 'evidence.json.sources.g.ref.kind')
rule('evidence.json.strengths fixed scenario', 'evidence.json.strengths.', '0 1')
rule('evidence.json.subgroup population', '', 'evidence.json.sources.c.scope')
rule('evidence.json.three.0 text/span', 'evidence.json.three.0.', 'span.0 span.1 text')
rule('evidence.json.three.1 text/span', 'evidence.json.three.1.', 'span.0 span.1 text')
rule('evidence.json.three.2 text/span', 'evidence.json.three.2.', 'span.0 span.1 text')
rule('evidence.json.three/four word_span shared phrase', 'evidence.json.', """
four.1.word_span.0 three.0.word_span three.0.word_span.0 three.0.word_span.1 three.1.word_span
three.1.word_span.0 three.1.word_span.1 three.2.word_span three.2.word_span.0 three.2.word_span.1
""")
rule('evidence.json.versions fixed scenario', 'evidence.json.versions.', '0 1')
rule('graph.json focus/origin', 'graph.json.', 'focus nodes.hypothesis.kind nodes.ruleset.kind origin')
rule('graph.json scenario uses.element.background body mapping', '', 'graph.json.uses.element.background.map.body')
rule('graph.json scenario uses.element.method body mapping', '', 'graph.json.uses.element.method.map.body')
rule('graph.json scenario uses.element.summary body mapping', '', 'graph.json.uses.element.summary.map.body')
rule('graph.json.comparisons ref identity', 'graph.json.comparisons.1.ref.', 'study.id version')
rule('graph.json.comparisons.path missing file comparison-0.0001.jsonX', '', 'graph.json.comparisons.1.path')
rule('graph.json.comparisons.path missing file comparison-0.001.jsonX', '', 'graph.json.comparisons.0.path')
rule('graph.json.comparisons.ref version/kind', '', 'graph.json.comparisons.1.ref.kind')
rule("graph.json.contents.abstract extra ['state']", '', 'graph.json.contents.abstract.kind')
rule('graph.json.contents.abstract node identity', 'graph.json.', """
contents.abstract.kind contents.abstract.name contents.abstract.study.id nodes.abstract
nodes.abstract.kind nodes.abstract.study.id
""")
rule('graph.json.contents.abstract.sources unresolved or duplicate', 'graph.json.', """
contents.abstract.sources.0.id contents.abstract.sources.0.kind contents.abstract.sources.0.sha256
contents.abstract.sources.0.study.id contents.abstract.sources.0.version nodes.figure.id
nodes.figure.sha256 nodes.figure.version
""")
rule("graph.json.contents.appendix extra ['state']", '', 'graph.json.contents.appendix.kind')
rule('graph.json.contents.appendix node identity', 'graph.json.', """
contents.appendix.kind contents.appendix.name contents.appendix.study.id nodes.appendix
nodes.appendix.kind nodes.appendix.study.id
""")
rule('graph.json.contents.appendix.sources unresolved or duplicate', 'graph.json.', """
contents.appendix.sources.0.id contents.appendix.sources.0.kind contents.appendix.sources.0.sha256
contents.appendix.sources.0.study.id contents.appendix.sources.0.version nodes.aside.id nodes.aside.sha256
nodes.aside.version
""")
rule('graph.json.contents.aside node identity', 'graph.json.', """
contents.aside.kind contents.aside.name contents.aside.study.id nodes.aside.kind nodes.aside.study.id
""")
rule('graph.json.contents.aside.sources.0 object type', '', 'graph.json.contents.aside.sources')
rule("graph.json.contents.background extra ['state']", '', 'graph.json.contents.background.kind')
rule('graph.json.contents.background node identity', 'graph.json.', """
contents.background.kind contents.background.name contents.background.study.id nodes.background
nodes.background.kind nodes.background.study.id
""")
rule('graph.json.contents.background.sources unresolved or duplicate', 'graph.json.', """
contents.background.sources.0.id contents.background.sources.0.kind contents.background.sources.0.sha256
contents.background.sources.0.study.id contents.background.sources.0.version nodes.element.id
nodes.element.sha256 nodes.element.version
""")
rule('graph.json.contents.coding node identity', 'graph.json.', """
contents.coding.kind contents.coding.name contents.coding.study.id nodes.coding nodes.coding.kind
nodes.coding.study.id
""")
rule('graph.json.contents.coding.sources unresolved or duplicate', 'graph.json.', """
contents.coding.sources.0.id contents.coding.sources.0.kind contents.coding.sources.0.sha256
contents.coding.sources.0.study.id contents.coding.sources.0.version nodes.ruleset.id nodes.ruleset.sha256
nodes.ruleset.version
""")
rule("graph.json.contents.conclusion extra ['state']", '', 'graph.json.contents.conclusion.kind')
rule('graph.json.contents.conclusion node identity', 'graph.json.', """
contents.conclusion.kind contents.conclusion.name contents.conclusion.study.id nodes.conclusion
nodes.conclusion.kind nodes.conclusion.study.id
""")
rule('graph.json.contents.conclusion.sources unresolved or duplicate', 'graph.json.contents.conclusion.sources.0.', """
id kind sha256 study.id version
""")
rule("graph.json.contents.condition extra ['state']", '', 'graph.json.contents.condition.kind')
rule('graph.json.contents.condition node identity', 'graph.json.', """
contents.condition.kind contents.condition.name contents.condition.study.id nodes.condition
nodes.condition.kind nodes.condition.study.id
""")
rule('graph.json.contents.condition.sources unresolved or duplicate', 'graph.json.contents.condition.sources.0.', """
id kind sha256 study.id version
""")
rule("graph.json.contents.discussion extra ['state']", '', 'graph.json.contents.discussion.kind')
rule('graph.json.contents.discussion node identity', 'graph.json.', """
contents.discussion.kind contents.discussion.name contents.discussion.study.id nodes.discussion
nodes.discussion.kind nodes.discussion.study.id
""")
rule('graph.json.contents.discussion.sources unresolved or duplicate', 'graph.json.contents.discussion.sources.0.', """
id kind sha256 study.id version
""")
rule('graph.json.contents.element node identity', 'graph.json.', """
contents.element.kind contents.element.name contents.element.study.id nodes.element.kind
nodes.element.study.id
""")
rule('graph.json.contents.element.sources unresolved or duplicate', 'graph.json.', """
contents.element.sources.0.id contents.element.sources.0.kind contents.element.sources.0.sha256
contents.element.sources.0.study.id contents.element.sources.0.version nodes.hypothesis.id
nodes.hypothesis.sha256 nodes.hypothesis.version
""")
rule("graph.json.contents.figure extra ['state']", '', 'graph.json.contents.figure.kind')
rule('graph.json.contents.figure node identity', 'graph.json.', """
contents.figure.kind contents.figure.name contents.figure.study.id nodes.figure.kind nodes.figure.study.id
""")
rule('graph.json.contents.figure.sources unresolved or duplicate', 'graph.json.', """
contents.figure.sources.0.id contents.figure.sources.0.kind contents.figure.sources.0.sha256
contents.figure.sources.0.study.id contents.figure.sources.0.version nodes.run.id nodes.run.sha256
nodes.run.version
""")
rule('graph.json.contents.hypothesis node identity', 'graph.json.', """
contents.hypothesis.kind contents.hypothesis.name contents.hypothesis.study.id nodes.hypothesis.study.id
""")
rule('graph.json.contents.hypothesis.sources unresolved or duplicate', 'graph.json.contents.hypothesis.sources.0.', """
id kind sha256 study.id version
""")
rule('graph.json.contents.measure node identity', 'graph.json.', """
contents.measure.kind contents.measure.name contents.measure.study.id nodes.measure nodes.measure.kind
nodes.measure.study.id
""")
rule('graph.json.contents.measure.sources unresolved or duplicate', 'graph.json.', """
contents.measure.sources.0.id contents.measure.sources.0.kind contents.measure.sources.0.sha256
contents.measure.sources.0.study.id contents.measure.sources.0.version nodes.coding.id nodes.coding.sha256
nodes.coding.version
""")
rule("graph.json.contents.method extra ['state']", '', 'graph.json.contents.method.kind')
rule('graph.json.contents.method node identity', 'graph.json.', """
contents.method.kind contents.method.name contents.method.study.id nodes.method nodes.method.kind
nodes.method.study.id
""")
rule('graph.json.contents.method.sources unresolved or duplicate', 'graph.json.contents.method.sources.0.', """
id kind sha256 study.id version
""")
rule("graph.json.contents.result extra ['state']", '', 'graph.json.contents.result.kind')
rule('graph.json.contents.result node identity', 'graph.json.', """
contents.result.kind contents.result.name contents.result.study.id nodes.result nodes.result.kind
nodes.result.study.id
""")
rule('graph.json.contents.result.sources unresolved or duplicate', 'graph.json.', """
contents.result.sources.0.id contents.result.sources.0.kind contents.result.sources.0.sha256
contents.result.sources.0.study.id contents.result.sources.0.version nodes.table.id nodes.table.sha256
nodes.table.version
""")
rule('graph.json.contents.ruleset node identity', 'graph.json.', """
contents.ruleset.kind contents.ruleset.name contents.ruleset.study.id nodes.ruleset.study.id
""")
rule('graph.json.contents.ruleset.sources.0 object type', '', 'graph.json.contents.ruleset.sources')
rule('graph.json.contents.run node identity', 'graph.json.', """
contents.run.kind contents.run.name contents.run.study.id nodes.run nodes.run.kind nodes.run.study.id
""")
rule('graph.json.contents.run.sources unresolved or duplicate', 'graph.json.', """
contents.run.sources.0.id contents.run.sources.0.kind contents.run.sources.0.sha256
contents.run.sources.0.study.id contents.run.sources.0.version nodes.measure.id nodes.measure.sha256
nodes.measure.version
""")
rule('graph.json.contents.south-coding node identity', 'graph.json.', """
contents.south-coding.kind contents.south-coding.name contents.south-coding.study.id nodes.south-coding
nodes.south-coding.kind nodes.south-coding.study.id
""")
rule('graph.json.contents.south-coding.sources unresolved or duplicate', 'graph.json.contents.south-coding.sources.0.', """
id kind sha256 study.id version
""")
rule('graph.json.contents.south-measure node identity', 'graph.json.', """
contents.south-measure.kind contents.south-measure.name contents.south-measure.study.id
nodes.south-measure nodes.south-measure.kind nodes.south-measure.study.id
""")
rule('graph.json.contents.south-measure.sources unresolved or duplicate', 'graph.json.', """
contents.south-measure.sources.0.id contents.south-measure.sources.0.kind
contents.south-measure.sources.0.sha256 contents.south-measure.sources.0.study.id
contents.south-measure.sources.0.version nodes.south-coding.id nodes.south-coding.sha256
nodes.south-coding.version
""")
rule('graph.json.contents.south-run node identity', 'graph.json.', """
contents.south-run.kind contents.south-run.name contents.south-run.study.id nodes.south-run
nodes.south-run.kind nodes.south-run.study.id
""")
rule('graph.json.contents.south-run.sources unresolved or duplicate', 'graph.json.', """
contents.south-run.sources.0.id contents.south-run.sources.0.kind contents.south-run.sources.0.sha256
contents.south-run.sources.0.study.id contents.south-run.sources.0.version nodes.south-measure.id
nodes.south-measure.sha256 nodes.south-measure.version
""")
rule("graph.json.contents.summary extra ['state']", '', 'graph.json.contents.summary.kind')
rule('graph.json.contents.summary node identity', 'graph.json.', """
contents.summary.kind contents.summary.name contents.summary.study.id nodes.summary nodes.summary.kind
nodes.summary.study.id
""")
rule('graph.json.contents.summary.sources unresolved or duplicate', 'graph.json.contents.summary.sources.0.', """
id kind sha256 study.id version
""")
rule("graph.json.contents.table extra ['state']", '', 'graph.json.contents.table.kind')
rule('graph.json.contents.table node identity', 'graph.json.', """
contents.table.kind contents.table.name contents.table.study.id nodes.table.kind nodes.table.study.id
""")
rule('graph.json.contents.table.sources unresolved or duplicate', 'graph.json.contents.table.sources.0.', """
id kind sha256 study.id version
""")
rule("graph.json.contents.talk extra ['state']", '', 'graph.json.contents.talk.kind')
rule('graph.json.contents.talk node identity', 'graph.json.', """
contents.talk.kind contents.talk.name contents.talk.study.id nodes.talk nodes.talk.kind
nodes.talk.study.id
""")
rule('graph.json.contents.talk.sources unresolved or duplicate', 'graph.json.', """
contents.talk.sources.0.id contents.talk.sources.0.kind contents.talk.sources.0.sha256
contents.talk.sources.0.study.id contents.talk.sources.0.version nodes.south-run.id nodes.south-run.sha256
nodes.south-run.version
""")
rule("graph.json.contents.theory extra ['state']", '', 'graph.json.contents.theory.kind')
rule('graph.json.contents.theory node identity', 'graph.json.', """
contents.theory.kind contents.theory.name contents.theory.study.id nodes.theory nodes.theory.kind
nodes.theory.study.id
""")
rule('graph.json.contents.theory.sources unresolved or duplicate', 'graph.json.contents.theory.sources.0.', """
id kind sha256 study.id version
""")
rule('graph.json.effects after withdrawal', '', 'graph.json.effects.0.kind')
rule('graph.json.effects ref', 'graph.json.effects.', """
0.ref.id 0.ref.kind 0.ref.sha256 0.ref.study.id 0.ref.version 1.ref.id 1.ref.kind 1.ref.sha256
1.ref.study.id 1.ref.version
""")
rule('graph.json.effects.seq order', 'graph.json.effects.', '0.seq 1.seq')
rule('graph.json.forbidden.source isolate role', 'graph.json.forbidden.source.', """
file measurement measurement.id measurement.kind measurement.sha256 measurement.study.id
measurement.version
""")
rule('graph.json.grants studies', 'graph.json.grants.', '0.study 1.study')
rule('graph.json.locations missing node', 'graph.json.locations.', '0 1 2 3 4 5 6')
rule('graph.json.nodes.coding measurement trace', 'new/version.json.coding.', 'id version')
rule('graph.json.nodes.ruleset measurement trace', 'new/coding.json.layers.0.sources.0.ruleset.', 'id version')
rule('graph.json.nodes.ruleset.study north not registered', '', 'graph.json.studies.0')
rule('graph.json.nodes.run receipt', 'graph.json.plan.', 'receipts receipts.0.run receipts.0.run_sha256')
rule('graph.json.nodes.south-coding.study south not registered', 'graph.json.', 'studies studies.1')
rule('graph.json.pending out_of_scope', '', 'graph.json.inputs.upstream.csv')
rule('graph.json.pending.0.base registered step', 'graph.json.', """
pending.0.base.id pending.0.base.kind pending.0.base.sha256 pending.0.base.study.id
pending.0.base.version plan.bases.B plan.bases.B.id plan.bases.B.kind plan.bases.B.sha256
plan.bases.B.study.id plan.bases.B.version
""")
rule('graph.json.pending.0.old_sha256 baseline input', 'receipts/B0/files/upstream.csv.', """
0.0 0.1 0.2 0.3 1.0 1.1 1.2 1.3 2.0 2.1 2.2 2.3 3.0 3.1 3.2 3.3 4.0 4.1 4.2 4.3 rows
""")
rule('graph.json.pending.0.role input', '', 'receipts/B0/run.json.files.0.role')
rule('graph.json.pending.0.step B does not use A.unit', '', 'graph.json.plan.deps.B.A.0')
rule('graph.json.pending.0.step B does not use A.unitX', '', 'graph.json.pending.0.source.pending.path')
rule('graph.json.pending.0.step B does not use AX.unit', '', 'graph.json.pending.0.source.pending.step')
rule('graph.json.plan.deps fixed scenario', 'graph.json.plan.deps.', 'C.A.0 D.B.0')
rule('graph.json.plan.deps.A.extra list type', '', 'graph.json.plan.deps.A')
rule('graph.json.plan.events.0 seq order', 'graph.json.plan.', 'events events.0.seq retry retry.0.seq')
rule('graph.json.plan.events.0.events reselect missing receipt', '', 'graph.json.plan.events.0.op')
rule('graph.json.plan.events.0.failed authorization', '', 'graph.json.plan.retry.0.authorization')
rule('graph.json.plan.events.0.retry authorization consumed', '', 'graph.json.plan.retry.0.op')
rule('graph.json.plan.events.0.unknown run A2X', '', 'graph.json.plan.events.0.run')
rule('graph.json.plan.events.1 seq order', 'graph.json.plan.', 'events events.1.seq retry.1.seq')
rule('graph.json.plan.events.1.consumed authorization', 'graph.json.plan.events.', '0.run 1.run')
rule('graph.json.plan.events.1.failed authorization', '', 'graph.json.plan.retry.1.op')
rule('graph.json.plan.events.1.retry authorization consumed', '', 'graph.json.plan.retry.1.authorization')
rule('graph.json.plan.events.1.selection before receipt', '', 'graph.json.plan.events.1.op')
rule('graph.json.plan.events.1.unknown run A1X', '', 'graph.json.plan.events.1.run')
rule('graph.json.plan.events.2 seq order', 'graph.json.', 'plan.events.2.seq plan.retry.2.seq switch.seq')
rule('graph.json.plan.events.2.consumed authorization', '', 'graph.json.plan.events.2.op')
rule('graph.json.plan.events.2.events reselect missing receipt', '', 'graph.json.switch.op')
rule('graph.json.plan.events.2.failed run A1', '', 'graph.json.plan.retry.2.run')
rule('graph.json.plan.events.2.selection before receipt', '', 'graph.json.plan.retry.2.op')
rule('graph.json.plan.events.2.unknown run A2X', '', 'graph.json.plan.events.2.run')
rule('graph.json.plan.events.2.unknown run A3X', '', 'graph.json.switch.run')
rule('graph.json.plan.events.2.unknown run A4X', '', 'graph.json.plan.retry.2.run')
rule('graph.json.plan.grants receipt authorization/job', 'graph.json.plan.', """
grants.0.authorization grants.0.job grants.0.proposal grants.1.authorization grants.1.job
grants.1.proposal grants.2.authorization grants.2.job grants.2.proposal grants.3.authorization
grants.3.job grants.3.proposal receipts.0.authorization receipts.0.job receipts.1.authorization
receipts.1.job receipts.2.authorization receipts.2.job receipts.3.authorization receipts.3.job
""")
rule('graph.json.plan.grants.bound generation', 'graph.json.plan.grants.', """
0.bound.gen 0.bound.rerun 0.bound.step 3.bound.gen 3.bound.rerun 3.bound.step
""")
rule('graph.json.plan.grants.bound owner', '', 'graph.json.plan.owner')
rule('graph.json.plan.receipts duplicate job', 'graph.json.plan.receipts.', '0.job 1.job 2.job 3.job')
rule('graph.json.plan.receipts.0 preview_mismatch', '', """
graph.json.preview.term receipts/A1/files/input.csv.0.0 receipts/A1/files/input.csv.0.1
receipts/A1/files/input.csv.0.2 receipts/A1/files/input.csv.0.3 receipts/A1/files/input.csv.0.4
receipts/A1/files/input.csv.0.5 receipts/A1/files/input.csv.1.0 receipts/A1/files/input.csv.1.1
receipts/A1/files/input.csv.1.2 receipts/A1/files/input.csv.1.3 receipts/A1/files/input.csv.1.4
receipts/A1/files/input.csv.1.5 receipts/A1/files/input.csv.2.0 receipts/A1/files/input.csv.2.1
receipts/A1/files/input.csv.2.2 receipts/A1/files/input.csv.2.3 receipts/A1/files/input.csv.2.4
receipts/A1/files/input.csv.2.5 receipts/A1/files/input.csv.3.0 receipts/A1/files/input.csv.3.1
receipts/A1/files/input.csv.3.2 receipts/A1/files/input.csv.3.3 receipts/A1/files/input.csv.3.4
receipts/A1/files/input.csv.3.5 receipts/A1/files/input.csv.4.0 receipts/A1/files/input.csv.4.1
receipts/A1/files/input.csv.4.2 receipts/A1/files/input.csv.4.3 receipts/A1/files/input.csv.4.4
receipts/A1/files/input.csv.4.5 receipts/A1/files/input.csv.rows
receipts/A1/files/measurement.json.csv_sha256 receipts/A1/files/measurement.json.measurement.id
receipts/A1/files/measurement.json.measurement.kind receipts/A1/files/measurement.json.measurement.sha256
receipts/A1/files/measurement.json.measurement.study.id
receipts/A1/files/measurement.json.measurement.study.synthetic
receipts/A1/files/measurement.json.measurement.version receipts/A1/files/measurement.json.study.id
receipts/A1/files/measurement.json.study.synthetic receipts/A1/outputs/out/membership.csv.1.0
receipts/A1/outputs/out/membership.csv.1.1 receipts/A1/outputs/out/membership.csv.1.2
receipts/A1/outputs/out/membership.csv.1.3 receipts/A1/outputs/out/membership.csv.2.0
receipts/A1/outputs/out/membership.csv.2.1 receipts/A1/outputs/out/membership.csv.2.2
receipts/A1/outputs/out/membership.csv.2.3 receipts/A1/outputs/out/membership.csv.3.0
receipts/A1/outputs/out/membership.csv.3.1 receipts/A1/outputs/out/membership.csv.3.2
receipts/A1/outputs/out/membership.csv.3.3 receipts/A1/outputs/out/membership.csv.4.0
receipts/A1/outputs/out/membership.csv.4.1 receipts/A1/outputs/out/membership.csv.4.2
receipts/A1/outputs/out/membership.csv.4.3 receipts/A1/outputs/out/membership.csv.rows
receipts/A1/outputs/out/report.json.n receipts/A1/outputs/out/report.json.term
receipts/A1/outputs/out/sample.csv.rows receipts/A1/outputs/out/unit.csv.1.1
receipts/A1/outputs/out/unit.csv.1.2 receipts/A1/outputs/out/unit.csv.2.1
receipts/A1/outputs/out/unit.csv.2.2 receipts/A1/outputs/out/unit.csv.3.1
receipts/A1/outputs/out/unit.csv.3.2 receipts/A1/outputs/out/unit.csv.4.1
receipts/A1/outputs/out/unit.csv.4.2 receipts/A1/run.json.files receipts/A1/run.json.files.0.role
receipts/A1/run.json.files.1.role
""")
rule('graph.json.plan.receipts.1 authorization already used', 'graph.json.plan.receipts.', '0.authorization 1.authorization')
rule('graph.json.plan.receipts.1 contradictory run A1', '', 'graph.json.plan.receipts.1.run')
rule('graph.json.plan.receipts.1 preview_mismatch', '', """
receipts/A2/files/input.csv.0.0 receipts/A2/files/input.csv.0.1 receipts/A2/files/input.csv.0.2
receipts/A2/files/input.csv.0.3 receipts/A2/files/input.csv.0.4 receipts/A2/files/input.csv.0.5
receipts/A2/files/input.csv.1.0 receipts/A2/files/input.csv.1.1 receipts/A2/files/input.csv.1.2
receipts/A2/files/input.csv.1.3 receipts/A2/files/input.csv.1.4 receipts/A2/files/input.csv.1.5
receipts/A2/files/input.csv.2.0 receipts/A2/files/input.csv.2.1 receipts/A2/files/input.csv.2.2
receipts/A2/files/input.csv.2.3 receipts/A2/files/input.csv.2.4 receipts/A2/files/input.csv.2.5
receipts/A2/files/input.csv.3.0 receipts/A2/files/input.csv.3.1 receipts/A2/files/input.csv.3.2
receipts/A2/files/input.csv.3.3 receipts/A2/files/input.csv.3.4 receipts/A2/files/input.csv.3.5
receipts/A2/files/input.csv.4.0 receipts/A2/files/input.csv.4.1 receipts/A2/files/input.csv.4.2
receipts/A2/files/input.csv.4.3 receipts/A2/files/input.csv.4.4 receipts/A2/files/input.csv.4.5
receipts/A2/files/input.csv.rows receipts/A2/files/measurement.json.csv_sha256
receipts/A2/files/measurement.json.measurement.id receipts/A2/files/measurement.json.measurement.kind
receipts/A2/files/measurement.json.measurement.sha256
receipts/A2/files/measurement.json.measurement.study.id
receipts/A2/files/measurement.json.measurement.study.synthetic
receipts/A2/files/measurement.json.measurement.version receipts/A2/files/measurement.json.study.id
receipts/A2/files/measurement.json.study.synthetic receipts/A2/outputs/out/membership.csv.1.0
receipts/A2/outputs/out/membership.csv.1.1 receipts/A2/outputs/out/membership.csv.1.2
receipts/A2/outputs/out/membership.csv.1.3 receipts/A2/outputs/out/membership.csv.2.0
receipts/A2/outputs/out/membership.csv.2.1 receipts/A2/outputs/out/membership.csv.2.2
receipts/A2/outputs/out/membership.csv.2.3 receipts/A2/outputs/out/membership.csv.3.0
receipts/A2/outputs/out/membership.csv.3.1 receipts/A2/outputs/out/membership.csv.3.2
receipts/A2/outputs/out/membership.csv.3.3 receipts/A2/outputs/out/membership.csv.4.0
receipts/A2/outputs/out/membership.csv.4.1 receipts/A2/outputs/out/membership.csv.4.2
receipts/A2/outputs/out/membership.csv.4.3 receipts/A2/outputs/out/membership.csv.rows
receipts/A2/outputs/out/report.json.n receipts/A2/outputs/out/report.json.term
receipts/A2/outputs/out/sample.csv.rows receipts/A2/outputs/out/unit.csv.1.1
receipts/A2/outputs/out/unit.csv.1.2 receipts/A2/outputs/out/unit.csv.2.1
receipts/A2/outputs/out/unit.csv.2.2 receipts/A2/outputs/out/unit.csv.3.1
receipts/A2/outputs/out/unit.csv.3.2 receipts/A2/outputs/out/unit.csv.4.1
receipts/A2/outputs/out/unit.csv.4.2 receipts/A2/run.json.files receipts/A2/run.json.files.0.role
receipts/A2/run.json.files.1.role
""")
rule('graph.json.plan.receipts.1 proposal', '', 'graph.json.plan.receipts.1.content_sha256')
rule('graph.json.plan.receipts.1 proposal identity', '', 'graph.json.plan.receipts.1.proposal')
rule('graph.json.plan.receipts.2 authorization already used', '', 'graph.json.plan.receipts.2.authorization')
rule('graph.json.plan.receipts.2 contradictory run A1', '', 'graph.json.plan.receipts.2.run')
rule('graph.json.plan.receipts.2 preview_mismatch', '', """
receipts/A3/files/input.csv.0.0 receipts/A3/files/input.csv.0.1 receipts/A3/files/input.csv.0.2
receipts/A3/files/input.csv.0.3 receipts/A3/files/input.csv.0.4 receipts/A3/files/input.csv.0.5
receipts/A3/files/input.csv.1.0 receipts/A3/files/input.csv.1.1 receipts/A3/files/input.csv.1.2
receipts/A3/files/input.csv.1.3 receipts/A3/files/input.csv.1.4 receipts/A3/files/input.csv.1.5
receipts/A3/files/input.csv.2.0 receipts/A3/files/input.csv.2.1 receipts/A3/files/input.csv.2.2
receipts/A3/files/input.csv.2.3 receipts/A3/files/input.csv.2.4 receipts/A3/files/input.csv.2.5
receipts/A3/files/input.csv.3.0 receipts/A3/files/input.csv.3.1 receipts/A3/files/input.csv.3.2
receipts/A3/files/input.csv.3.3 receipts/A3/files/input.csv.3.4 receipts/A3/files/input.csv.3.5
receipts/A3/files/input.csv.4.0 receipts/A3/files/input.csv.4.1 receipts/A3/files/input.csv.4.2
receipts/A3/files/input.csv.4.3 receipts/A3/files/input.csv.4.4 receipts/A3/files/input.csv.4.5
receipts/A3/files/input.csv.rows receipts/A3/files/measurement.json.csv_sha256
receipts/A3/files/measurement.json.measurement.id receipts/A3/files/measurement.json.measurement.kind
receipts/A3/files/measurement.json.measurement.sha256
receipts/A3/files/measurement.json.measurement.study.id
receipts/A3/files/measurement.json.measurement.study.synthetic
receipts/A3/files/measurement.json.measurement.version receipts/A3/files/measurement.json.study.id
receipts/A3/files/measurement.json.study.synthetic receipts/A3/outputs/out/membership.csv.1.0
receipts/A3/outputs/out/membership.csv.1.1 receipts/A3/outputs/out/membership.csv.1.2
receipts/A3/outputs/out/membership.csv.1.3 receipts/A3/outputs/out/membership.csv.2.0
receipts/A3/outputs/out/membership.csv.2.1 receipts/A3/outputs/out/membership.csv.2.2
receipts/A3/outputs/out/membership.csv.2.3 receipts/A3/outputs/out/membership.csv.3.0
receipts/A3/outputs/out/membership.csv.3.1 receipts/A3/outputs/out/membership.csv.3.2
receipts/A3/outputs/out/membership.csv.3.3 receipts/A3/outputs/out/membership.csv.4.0
receipts/A3/outputs/out/membership.csv.4.1 receipts/A3/outputs/out/membership.csv.4.2
receipts/A3/outputs/out/membership.csv.4.3 receipts/A3/outputs/out/membership.csv.rows
receipts/A3/outputs/out/report.json.n receipts/A3/outputs/out/report.json.term
receipts/A3/outputs/out/sample.csv.rows receipts/A3/outputs/out/unit.csv.1.1
receipts/A3/outputs/out/unit.csv.1.2 receipts/A3/outputs/out/unit.csv.2.1
receipts/A3/outputs/out/unit.csv.2.2 receipts/A3/outputs/out/unit.csv.3.1
receipts/A3/outputs/out/unit.csv.3.2 receipts/A3/outputs/out/unit.csv.4.1
receipts/A3/outputs/out/unit.csv.4.2 receipts/A3/run.json.files receipts/A3/run.json.files.0.role
receipts/A3/run.json.files.1.role
""")
rule('graph.json.plan.receipts.2 proposal', '', 'graph.json.plan.receipts.2.content_sha256')
rule('graph.json.plan.receipts.2 proposal identity', '', 'graph.json.plan.receipts.2.proposal')
rule('graph.json.plan.receipts.3 authorization already used', '', 'graph.json.plan.receipts.3.authorization')
rule('graph.json.plan.receipts.3 contradictory run A1', '', 'graph.json.plan.receipts.3.run')
rule('graph.json.plan.receipts.3 preview_mismatch', '', """
receipts/A4/files/input.csv.0.0 receipts/A4/files/input.csv.0.1 receipts/A4/files/input.csv.0.2
receipts/A4/files/input.csv.0.3 receipts/A4/files/input.csv.0.4 receipts/A4/files/input.csv.0.5
receipts/A4/files/input.csv.1.0 receipts/A4/files/input.csv.1.1 receipts/A4/files/input.csv.1.2
receipts/A4/files/input.csv.1.3 receipts/A4/files/input.csv.1.4 receipts/A4/files/input.csv.1.5
receipts/A4/files/input.csv.2.0 receipts/A4/files/input.csv.2.1 receipts/A4/files/input.csv.2.2
receipts/A4/files/input.csv.2.3 receipts/A4/files/input.csv.2.4 receipts/A4/files/input.csv.2.5
receipts/A4/files/input.csv.3.0 receipts/A4/files/input.csv.3.1 receipts/A4/files/input.csv.3.2
receipts/A4/files/input.csv.3.3 receipts/A4/files/input.csv.3.4 receipts/A4/files/input.csv.3.5
receipts/A4/files/input.csv.4.0 receipts/A4/files/input.csv.4.1 receipts/A4/files/input.csv.4.2
receipts/A4/files/input.csv.4.3 receipts/A4/files/input.csv.4.4 receipts/A4/files/input.csv.4.5
receipts/A4/files/input.csv.rows receipts/A4/files/measurement.json.csv_sha256
receipts/A4/files/measurement.json.measurement.id receipts/A4/files/measurement.json.measurement.kind
receipts/A4/files/measurement.json.measurement.sha256
receipts/A4/files/measurement.json.measurement.study.id
receipts/A4/files/measurement.json.measurement.study.synthetic
receipts/A4/files/measurement.json.measurement.version receipts/A4/files/measurement.json.study.id
receipts/A4/files/measurement.json.study.synthetic receipts/A4/outputs/out/membership.csv.1.0
receipts/A4/outputs/out/membership.csv.1.1 receipts/A4/outputs/out/membership.csv.1.2
receipts/A4/outputs/out/membership.csv.1.3 receipts/A4/outputs/out/membership.csv.2.0
receipts/A4/outputs/out/membership.csv.2.1 receipts/A4/outputs/out/membership.csv.2.2
receipts/A4/outputs/out/membership.csv.2.3 receipts/A4/outputs/out/membership.csv.3.0
receipts/A4/outputs/out/membership.csv.3.1 receipts/A4/outputs/out/membership.csv.3.2
receipts/A4/outputs/out/membership.csv.3.3 receipts/A4/outputs/out/membership.csv.4.0
receipts/A4/outputs/out/membership.csv.4.1 receipts/A4/outputs/out/membership.csv.4.2
receipts/A4/outputs/out/membership.csv.4.3 receipts/A4/outputs/out/membership.csv.rows
receipts/A4/outputs/out/report.json.n receipts/A4/outputs/out/report.json.term
receipts/A4/outputs/out/sample.csv.rows receipts/A4/outputs/out/unit.csv.1.1
receipts/A4/outputs/out/unit.csv.1.2 receipts/A4/outputs/out/unit.csv.2.1
receipts/A4/outputs/out/unit.csv.2.2 receipts/A4/outputs/out/unit.csv.3.1
receipts/A4/outputs/out/unit.csv.3.2 receipts/A4/outputs/out/unit.csv.4.1
receipts/A4/outputs/out/unit.csv.4.2 receipts/A4/run.json.files receipts/A4/run.json.files.0.role
receipts/A4/run.json.files.1.role
""")
rule('graph.json.plan.receipts.3 proposal', '', 'graph.json.plan.receipts.3.content_sha256')
rule('graph.json.plan.receipts.3 proposal identity', '', 'graph.json.plan.receipts.3.proposal')
rule('graph.json.plan.retry own authorization required', '', 'graph.json.plan.trusted')
rule('graph.json.plan.root', '', 'graph.json.plan.deps.A')
rule('graph.json.plan.trusted receipt reference', 'graph.json.plan.', 'receipts trusted.0 trusted.1 trusted.2 trusted.3')
rule('graph.json.preview.inputs.0.path', '', 'graph.json.preview.inputs')
rule('graph.json.preview.tables.membership.0.0', '', 'graph.json.preview.tables.membership')
rule('graph.json.preview.tables.sample.0.0', '', 'graph.json.preview.tables.sample')
rule('graph.json.preview.tables.unit.0.0', 'graph.json.preview.tables.', 'unit unit.0')
rule('graph.json.preview.tables.unit.1.0', '', 'graph.json.preview.tables.unit.1')
rule('graph.json.preview.tables.unit.2.0', '', 'graph.json.preview.tables.unit.2')
rule('graph.json.preview.tables.unit.3.0', '', 'graph.json.preview.tables.unit.3')
rule("graph.json.races required intents ['export', 'lookup']", 'graph.json.races.', """
after.required.0 before.required.0 check_revoke.required.0 committed_export.required.0 lock.required.0
repeat.required.0 resume.required.0 wait.required.0
""")
rule("graph.json.races required intents ['export', 'paper']", '', 'graph.json.races.lock.required.1')
rule("graph.json.races required intents ['paper']", 'graph.json.races.', 'lock.events lock.required normal.required')
rule("graph.json.races required intents ['rights']", 'graph.json.races.', """
after.required before.required check_revoke.required committed_export.required repeat.required
resume.required
""")
rule("graph.json.races required intents ['wait']", '', 'graph.json.races.wait.required')
rule('graph.json.races required unique', 'graph.json.races.', """
after.required.1 after.required.2 before.required.1 before.required.2 check_revoke.required.1
check_revoke.required.2 committed_export.required.1 committed_export.required.2 normal.required.0
normal.required.1 normal.required.2 repeat.required.1 repeat.required.2 resume.required.1
resume.required.2 wait.required.1 wait.required.2 wait.required.3
""")
rule('graph.json.races unlock required', 'graph.json.races.', """
after.events before.events check_revoke.events committed_export.events lock.events.6.op normal.events
repeat.events resume.events wait.events
""")
rule('graph.json.races.0 seq order', 'graph.json.races.', """
after.events after.events.0.seq before.events before.events.0.seq check_revoke.events
check_revoke.events.0.seq committed_export.events committed_export.events.0.seq lock.events
lock.events.0.seq normal.events normal.events.0.seq repeat.events repeat.events.0.seq resume.events
resume.events.0.seq wait.events wait.events.0.seq
""")
rule('graph.json.races.1 seq order', 'graph.json.races.', """
after.events.1.seq before.events.1.seq check_revoke.events.1.seq committed_export.events.1.seq
lock.events.1.seq normal.events.1.seq repeat.events.1.seq resume.events.1.seq wait.events.1.seq
""")
rule('graph.json.races.1.lookup.unlock lock required', '', 'graph.json.races.lock.events.0.op')
rule('graph.json.races.1.paper.unlock lock required', 'graph.json.races.', """
after.events.0.op before.events.0.op check_revoke.events.0.op committed_export.events.0.op
normal.events.0.op repeat.events.0.op resume.events.0.op wait.events.0.op
""")
rule('graph.json.races.10 seq order', 'graph.json.races.', """
after.events.10.seq before.events.10.seq check_revoke.events.10.seq committed_export.events.10.seq
normal.events.10.seq repeat.events.10.seq resume.events.10.seq wait.events.10.seq
""")
rule('graph.json.races.10.export.lock missing unlock, lock already held', 'graph.json.races.', """
after.events.9.op normal.events.9.op wait.events.9.op
""")
rule('graph.json.races.10.export.lock precheck required', '', 'graph.json.races.resume.events.9.op')
rule('graph.json.races.10.export.precheck precheck', '', 'graph.json.races.resume.events.8.op')
rule('graph.json.races.10.export.recheck lock required', '', 'graph.json.races.normal.events.8.intent')
rule('graph.json.races.10.export.unlock lock required', 'graph.json.races.', 'before.events.9.op check_revoke.events.9.op')
rule('graph.json.races.10.paper.precheck precheck', '', 'graph.json.races.resume.events.9.intent')
rule('graph.json.races.10.paper.read lock required', '', 'graph.json.races.wait.events.9.intent')
rule('graph.json.races.10.paper.ready lock required', '', 'graph.json.races.after.events.9.intent')
rule('graph.json.races.10.paper.recheck lock required', '', 'graph.json.races.normal.events.9.intent')
rule('graph.json.races.10.paper.recover recover committed paper', 'graph.json.races.', """
committed_export.events.9.intent repeat.events.8.op
""")
rule('graph.json.races.10.rights.lock missing unlock, lock already held', '', 'graph.json.races.committed_export.events.9.op')
rule('graph.json.races.10.rights.recover lock required', '', 'graph.json.races.repeat.events.9.intent')
rule('graph.json.races.11 seq order', 'graph.json.races.', """
after.events.11.seq before.events.11.seq check_revoke.events.11.seq committed_export.events.11.seq
normal.events.11.seq repeat.events.11.seq resume.events.11.seq wait.events.11.seq
""")
rule('graph.json.races.11.export.lock missing unlock, lock already held', 'graph.json.races.', """
after.events.10.op before.events.10.op check_revoke.events.10.op normal.events.10.op wait.events.10.op
""")
rule('graph.json.races.11.export.lock precheck required', '', 'graph.json.races.repeat.events.10.op')
rule('graph.json.races.11.export.precheck precheck', '', 'graph.json.races.repeat.events.9.op')
rule('graph.json.races.11.export.recheck lock required', 'graph.json.races.', """
before.events.9.intent check_revoke.events.9.intent
""")
rule('graph.json.races.11.export.unlock lock required', '', 'graph.json.races.resume.events.10.op')
rule('graph.json.races.11.paper.precheck precheck', '', 'graph.json.races.repeat.events.10.intent')
rule('graph.json.races.11.paper.ready lock required', '', 'graph.json.races.wait.events.10.intent')
rule('graph.json.races.11.paper.recheck lock required', 'graph.json.races.', """
before.events.10.intent check_revoke.events.10.intent
""")
rule('graph.json.races.11.paper.rename lock required', '', 'graph.json.races.normal.events.10.intent')
rule('graph.json.races.11.paper.unlock lock required', 'graph.json.races.', """
after.events.10.intent committed_export.events.10.intent
""")
rule('graph.json.races.11.rights.lock missing unlock, lock already held', '', 'graph.json.races.committed_export.events.10.op')
rule('graph.json.races.12 seq order', 'graph.json.races.', """
after.events.12.seq before.events.12.seq check_revoke.events.12.seq committed_export.events.12.seq
normal.events.12.seq repeat.events.12.seq resume.events.12.seq wait.events.12.seq
""")
rule('graph.json.races.12.export.lock missing unlock, lock already held', 'graph.json.races.', """
before.events.11.op check_revoke.events.11.op normal.events.11.op resume.events.11.op wait.events.11.op
""")
rule('graph.json.races.12.export.recheck lock required', '', 'graph.json.races.resume.events.10.intent')
rule('graph.json.races.12.export.unlock lock required', 'graph.json.races.', """
committed_export.events.11.op repeat.events.11.op
""")
rule('graph.json.races.12.paper.read lock required', '', 'graph.json.races.normal.events.11.intent')
rule('graph.json.races.12.paper.recheck lock required', '', 'graph.json.races.resume.events.11.intent')
rule('graph.json.races.12.paper.refuse lock required', 'graph.json.races.', """
before.events.11.intent check_revoke.events.11.intent
""")
rule('graph.json.races.12.paper.unlock lock required', '', 'graph.json.races.wait.events.11.intent')
rule('graph.json.races.12.rights.unlock lock required', '', 'graph.json.races.after.events.11.op')
rule('graph.json.races.13 seq order', 'graph.json.races.', """
after.events.13.seq committed_export.events.13.seq normal.events.13.seq repeat.events.13.seq
resume.events.13.seq wait.events.13.seq
""")
rule('graph.json.races.13.export.lock missing unlock, lock already held', 'graph.json.races.', """
before.events.12.op check_revoke.events.12.op committed_export.events.12.op normal.events.12.op
repeat.events.12.op resume.events.12.op
""")
rule('graph.json.races.13.export.recheck lock required', 'graph.json.races.', """
committed_export.events.11.intent repeat.events.11.intent
""")
rule('graph.json.races.13.paper.commit lock required', '', 'graph.json.races.after.events.12.intent')
rule('graph.json.races.13.paper.ready lock required', '', 'graph.json.races.normal.events.12.intent')
rule('graph.json.races.13.paper.recheck lock required', 'graph.json.races.', """
committed_export.events.12.intent repeat.events.12.intent
""")
rule('graph.json.races.13.paper.refuse lock required', '', 'graph.json.races.resume.events.12.intent')
rule('graph.json.races.13.paper.unlock lock required', 'graph.json.races.', """
before.events.12.intent check_revoke.events.12.intent
""")
rule('graph.json.races.13.rights.commit lock required', '', 'graph.json.races.after.events.11.intent')
rule('graph.json.races.13.rights.lock missing unlock, lock already held', '', 'graph.json.races.after.events.12.op')
rule('graph.json.races.13.rights.unlock lock required', '', 'graph.json.races.wait.events.12.op')
rule('graph.json.races.14 seq order', 'graph.json.races.', """
after.events.14.seq committed_export.events.14.seq repeat.events.14.seq wait.events.14.seq
""")
rule('graph.json.races.14.export.lock missing unlock, lock already held', 'graph.json.races.', """
committed_export.events.13.op normal.events.13.op repeat.events.13.op resume.events.13.op
""")
rule('graph.json.races.14.paper.commit lock required', '', 'graph.json.races.wait.events.13.intent')
rule('graph.json.races.14.paper.publish lock required', '', 'graph.json.races.after.events.13.intent')
rule('graph.json.races.14.paper.refuse lock required', 'graph.json.races.', """
committed_export.events.13.intent repeat.events.13.intent
""")
rule('graph.json.races.14.paper.unlock lock required', 'graph.json.races.', 'normal.events.13.intent resume.events.13.intent')
rule('graph.json.races.14.rights.commit lock required', '', 'graph.json.races.wait.events.12.intent')
rule('graph.json.races.14.rights.lock missing unlock, lock already held', 'graph.json.races.', """
after.events.13.op wait.events.13.op
""")
rule('graph.json.races.15 seq order', '', 'graph.json.races.wait.events.15.seq')
rule('graph.json.races.15.export.lock missing unlock, lock already held', 'graph.json.races.', """
committed_export.events.14.op repeat.events.14.op
""")
rule('graph.json.races.15.paper.publish lock required', '', 'graph.json.races.wait.events.14.intent')
rule('graph.json.races.15.paper.unlock lock required', 'graph.json.races.', """
after.events.14.intent committed_export.events.14.intent repeat.events.14.intent
""")
rule('graph.json.races.15.rights.lock missing unlock, lock already held', 'graph.json.races.', """
after.events.14.op wait.events.14.op
""")
rule('graph.json.races.16.paper.unlock lock required', '', 'graph.json.races.wait.events.15.intent')
rule('graph.json.races.16.rights.lock missing unlock, lock already held', '', 'graph.json.races.wait.events.15.op')
rule('graph.json.races.2 seq order', 'graph.json.races.', """
after.events.2.seq before.events.2.seq check_revoke.events.2.seq committed_export.events.2.seq
lock.events.2.seq normal.events.2.seq repeat.events.2.seq resume.events.2.seq wait.events.2.seq
""")
rule('graph.json.races.2.lookup.lock missing unlock, lock already held', '', 'graph.json.races.lock.events.1.op')
rule('graph.json.races.2.lookup.snapshot lock required', '', 'graph.json.races.lock.events.0.intent')
rule('graph.json.races.2.paper.commit lock required', 'graph.json.races.', """
after.events.0.intent before.events.0.intent check_revoke.events.0.intent committed_export.events.0.intent
normal.events.0.intent repeat.events.0.intent resume.events.0.intent wait.events.0.intent
""")
rule('graph.json.races.2.paper.lock missing unlock, lock already held', 'graph.json.races.', """
after.events.1.op before.events.1.op check_revoke.events.1.op committed_export.events.1.op
normal.events.1.op repeat.events.1.op resume.events.1.op wait.events.1.op
""")
rule('graph.json.races.2.paper.snapshot lock required', '', 'graph.json.races.lock.events.1.intent')
rule('graph.json.races.2.rights.commit lock required', 'graph.json.races.', """
after.events.1.intent before.events.1.intent check_revoke.events.1.intent committed_export.events.1.intent
normal.events.1.intent repeat.events.1.intent resume.events.1.intent wait.events.1.intent
""")
rule('graph.json.races.3 seq order', 'graph.json.races.', """
after.events.3.seq before.events.3.seq check_revoke.events.3.seq committed_export.events.3.seq
lock.events.3.seq normal.events.3.seq repeat.events.3.seq resume.events.3.seq wait.events.3.seq
""")
rule('graph.json.races.3.lookup.lock missing unlock, lock already held', '', 'graph.json.races.lock.events.2.op')
rule('graph.json.races.3.paper.lock missing unlock, lock already held', 'graph.json.races.', """
after.events.2.op before.events.2.op check_revoke.events.2.op committed_export.events.2.op
normal.events.2.op repeat.events.2.op resume.events.2.op wait.events.2.op
""")
rule('graph.json.races.3.paper.unlock lock required', '', 'graph.json.races.lock.events.2.intent')
rule('graph.json.races.3.rights.unlock lock required', 'graph.json.races.', """
after.events.2.intent before.events.2.intent check_revoke.events.2.intent committed_export.events.2.intent
normal.events.2.intent repeat.events.2.intent resume.events.2.intent wait.events.2.intent
""")
rule('graph.json.races.4 seq order', 'graph.json.races.', """
after.events.4.seq before.events.4.seq check_revoke.events.4.seq committed_export.events.4.seq
lock.events.4.seq normal.events.4.seq repeat.events.4.seq resume.events.4.seq wait.events.4.seq
""")
rule('graph.json.races.4.paper.unlock lock required', '', 'graph.json.races.lock.events.3.op')
rule('graph.json.races.4.rights.interrupt lock required', 'graph.json.races.', 'repeat.events.3.intent resume.events.3.intent')
rule('graph.json.races.4.rights.recover lock required', 'graph.json.races.', """
after.events.3.intent before.events.3.intent check_revoke.events.3.intent committed_export.events.3.intent
normal.events.3.intent wait.events.3.intent
""")
rule('graph.json.races.5 seq order', 'graph.json.races.', """
after.events.5.seq before.events.5.seq check_revoke.events.5.seq committed_export.events.5.seq
lock.events.5.seq normal.events.5.seq repeat.events.5.seq resume.events.5.seq wait.events.5.seq
""")
rule('graph.json.races.5.export.lock precheck required', 'graph.json.races.', """
after.events.4.op check_revoke.events.4.op committed_export.events.4.op wait.events.4.op
""")
rule('graph.json.races.5.export.precheck precheck', 'graph.json.races.', """
after.events.3.op check_revoke.events.3.op committed_export.events.3.op wait.events.3.op
""")
rule('graph.json.races.5.lookup.lock missing unlock, lock already held', '', 'graph.json.races.normal.events.3.op')
rule('graph.json.races.5.lookup.unlock lock required', '', 'graph.json.races.normal.events.4.op')
rule('graph.json.races.5.paper.commit lock required', '', 'graph.json.races.lock.events.3.intent')
rule('graph.json.races.5.paper.lock missing unlock, lock already held', '', 'graph.json.races.lock.events.4.op')
rule('graph.json.races.5.paper.precheck precheck', 'graph.json.races.', """
after.events.4.intent check_revoke.events.4.intent committed_export.events.4.intent wait.events.4.intent
""")
rule('graph.json.races.5.rights.commit lock required', '', 'graph.json.races.lock.events.4.intent')
rule('graph.json.races.5.rights.lock missing unlock, lock already held', 'graph.json.races.', """
before.events.3.op repeat.events.3.op resume.events.3.op
""")
rule('graph.json.races.5.rights.unlock lock required', 'graph.json.races.', """
before.events.4.op repeat.events.4.op resume.events.4.op
""")
rule('graph.json.races.6 seq order', 'graph.json.races.', """
after.events.6.seq before.events.6.seq check_revoke.events.6.seq committed_export.events.6.seq
lock.events.6.seq normal.events.6.seq repeat.events.6.seq resume.events.6.seq wait.events.6.seq
""")
rule('graph.json.races.6.export.unlock lock required', 'graph.json.races.', 'after.events.5.op wait.events.5.op')
rule('graph.json.races.6.lookup.lock missing unlock, lock already held', '', 'graph.json.races.normal.events.5.op')
rule('graph.json.races.6.lookup.snapshot lock required', '', 'graph.json.races.normal.events.4.intent')
rule('graph.json.races.6.paper.commit lock required', 'graph.json.races.', """
before.events.5.intent repeat.events.5.intent resume.events.5.intent
""")
rule('graph.json.races.6.paper.lock missing unlock, lock already held', '', 'graph.json.races.lock.events.5.op')
rule('graph.json.races.6.paper.snapshot lock required', '', 'graph.json.races.normal.events.5.intent')
rule('graph.json.races.6.rights.commit lock required', 'graph.json.races.', """
before.events.4.intent repeat.events.4.intent resume.events.4.intent
""")
rule('graph.json.races.6.rights.lock missing unlock, lock already held', 'graph.json.races.', """
before.events.5.op repeat.events.5.op resume.events.5.op
""")
rule('graph.json.races.6.rights.unlock lock required', 'graph.json.races.', """
check_revoke.events.5.op committed_export.events.5.op lock.events.5.intent
""")
rule('graph.json.races.7 seq order', 'graph.json.races.', """
after.events.7.seq before.events.7.seq check_revoke.events.7.seq committed_export.events.7.seq
normal.events.7.seq repeat.events.7.seq resume.events.7.seq wait.events.7.seq
""")
rule('graph.json.races.7.export.lock missing unlock, lock already held', 'graph.json.races.', """
after.events.6.op wait.events.6.op
""")
rule('graph.json.races.7.export.recheck lock required', 'graph.json.races.', 'after.events.5.intent wait.events.5.intent')
rule('graph.json.races.7.lookup.lock missing unlock, lock already held', '', 'graph.json.races.normal.events.6.op')
rule('graph.json.races.7.paper.commit lock required', 'graph.json.races.', """
check_revoke.events.6.intent committed_export.events.6.intent
""")
rule('graph.json.races.7.paper.publish lock required', 'graph.json.races.', """
before.events.6.intent repeat.events.6.intent resume.events.6.intent
""")
rule('graph.json.races.7.paper.recheck lock required', 'graph.json.races.', 'after.events.6.intent wait.events.6.intent')
rule('graph.json.races.7.paper.unlock lock required', '', 'graph.json.races.normal.events.6.intent')
rule('graph.json.races.7.rights.commit lock required', 'graph.json.races.', """
check_revoke.events.5.intent committed_export.events.5.intent
""")
rule('graph.json.races.7.rights.lock missing unlock, lock already held', 'graph.json.races.', """
before.events.6.op check_revoke.events.6.op committed_export.events.6.op repeat.events.6.op
resume.events.6.op
""")
rule('graph.json.races.7.rights.recover lock required', '', 'graph.json.races.lock.events.6.intent')
rule('graph.json.races.8 seq order', 'graph.json.races.', """
after.events.8.seq before.events.8.seq check_revoke.events.8.seq committed_export.events.8.seq
normal.events.8.seq repeat.events.8.seq resume.events.8.seq wait.events.8.seq
""")
rule('graph.json.races.8.export.lock missing unlock, lock already held', '', 'graph.json.races.after.events.7.op')
rule('graph.json.races.8.export.lock precheck required', '', 'graph.json.races.normal.events.7.op')
rule('graph.json.races.8.paper.interrupt committed', '', 'graph.json.races.committed_export.events.7.intent')
rule('graph.json.races.8.paper.precheck precheck', '', 'graph.json.races.normal.events.7.intent')
rule('graph.json.races.8.paper.publish lock required', '', 'graph.json.races.check_revoke.events.7.intent')
rule('graph.json.races.8.paper.rename lock required', '', 'graph.json.races.after.events.7.intent')
rule('graph.json.races.8.paper.unlock lock required', 'graph.json.races.', """
before.events.7.intent repeat.events.7.intent resume.events.7.intent
""")
rule('graph.json.races.8.paper.wait lock', '', 'graph.json.races.wait.events.7.intent')
rule('graph.json.races.8.rights.lock missing unlock, lock already held', 'graph.json.races.', """
before.events.7.op check_revoke.events.7.op committed_export.events.7.op repeat.events.7.op
resume.events.7.op wait.events.7.op
""")
rule('graph.json.races.9 seq order', 'graph.json.races.', """
after.events.9.seq before.events.9.seq check_revoke.events.9.seq committed_export.events.9.seq
normal.events.9.seq repeat.events.9.seq resume.events.9.seq wait.events.9.seq
""")
rule('graph.json.races.9.export.lock missing unlock, lock already held', 'graph.json.races.', """
after.events.8.op wait.events.8.op
""")
rule('graph.json.races.9.export.lock precheck required', '', 'graph.json.races.before.events.8.op')
rule('graph.json.races.9.export.unlock lock required', '', 'graph.json.races.normal.events.8.op')
rule('graph.json.races.9.paper.lock rights recover required first', '', 'graph.json.races.committed_export.events.8.intent')
rule('graph.json.races.9.paper.precheck precheck', '', 'graph.json.races.before.events.8.intent')
rule('graph.json.races.9.paper.read lock required', '', 'graph.json.races.after.events.8.intent')
rule('graph.json.races.9.paper.rename lock required', '', 'graph.json.races.wait.events.8.intent')
rule('graph.json.races.9.paper.unlock lock required', '', 'graph.json.races.check_revoke.events.8.intent')
rule('graph.json.races.9.rights.lock missing unlock, lock already held', '', 'graph.json.races.check_revoke.events.8.op')
rule('graph.json.races.9.rights.recover lock required', 'graph.json.races.', 'repeat.events.8.intent resume.events.8.intent')
rule('graph.json.races.9.rights.unlock lock required', '', 'graph.json.races.committed_export.events.8.op')
rule('graph.json.reading document', 'graph.json.reading.', '2.document 3.document 4.document 4.sentence 5.document')
rule('graph.json.reading mode', 'graph.json.reading.', '1.op 2.op 3.op 5.op')
rule('graph.json.reading returned sentence/state', '', 'graph.json.reading.4.op')
rule('graph.json.reading sentence missing abstractX', '', 'graph.json.reading.1.sentence')
rule('graph.json.reading sentence missing resultX', 'graph.json.reading.', '0.sentence 2.sentence 3.sentence 5.sentence')
rule('graph.json.reading sentence missing talkX', '', 'graph.json.reading.4.sentence')
rule('graph.json.reading state result', 'graph.json.reading.', '0.action 0.op 0.sentence 2.state 3.state 5.state')
rule('graph.json.reading state table', 'graph.json.reading.', '2.sentence 3.sentence 5.sentence')
rule('graph.json.reading state talk', 'graph.json.', 'effects effects.1.kind reading.4.state')
rule('graph.json.reading unrelated content required', '', 'graph.json.contents.aside.sources')
rule('graph.json.reading.0 seq order', 'graph.json.', 'reading reading.0.seq')
rule('graph.json.reading.1 seq order', '', 'graph.json.reading.1.seq')
rule('graph.json.reading.2 seq order', '', 'graph.json.reading.2.seq')
rule('graph.json.reading.3 seq order', '', 'graph.json.reading.3.seq')
rule('graph.json.reading.4 seq order', '', 'graph.json.reading.4.seq')
rule('graph.json.reading.5 seq order', '', 'graph.json.reading.5.seq')
rule('graph.json.replace.0.path', '', 'graph.json.replace')
rule('graph.json.replace.0.source.measurement.study.id', '', 'graph.json.replace.0.source.measurement')
rule('graph.json.replace.1.source.measurement.study.id', '', 'graph.json.replace.1.source.measurement')
rule('graph.json.replacements path', 'graph.json.', """
forbidden.path replacements.0.0 replacements.0.1 replacements.1.0 replacements.2.0
""")
rule('graph.json.uses.aside.appendix ref endpoints', 'graph.json.', """
nodes.appendix nodes.appendix.id nodes.appendix.sha256 nodes.appendix.version uses.aside.appendix.consumer
uses.aside.appendix.consumer.id uses.aside.appendix.consumer.kind uses.aside.appendix.consumer.sha256
uses.aside.appendix.consumer.study.id uses.aside.appendix.consumer.version uses.aside.appendix.ref.id
uses.aside.appendix.ref.kind uses.aside.appendix.ref.sha256 uses.aside.appendix.ref.study.id
uses.aside.appendix.ref.version
""")
rule('graph.json.uses.aside.appendix sources gap', '', 'graph.json.contents.appendix.sources')
rule('graph.json.uses.coding.measure ref endpoints', 'graph.json.uses.coding.measure.', """
consumer consumer.id consumer.kind consumer.sha256 consumer.study.id consumer.version ref ref.id ref.kind
ref.sha256 ref.study.id ref.version
""")
rule('graph.json.uses.coding.measure sources gap', 'graph.json.contents.measure.', 'sources sources.0')
rule('graph.json.uses.element.background ref endpoints', 'graph.json.', """
nodes.background nodes.background.id nodes.background.sha256 nodes.background.version
uses.element.background.consumer uses.element.background.consumer.id uses.element.background.consumer.kind
uses.element.background.consumer.sha256 uses.element.background.consumer.study.id
uses.element.background.consumer.version uses.element.background.ref.id uses.element.background.ref.kind
uses.element.background.ref.sha256 uses.element.background.ref.study.id
uses.element.background.ref.version
""")
rule('graph.json.uses.element.background sources gap', '', 'graph.json.contents.background.sources')
rule('graph.json.uses.element.conclusion ref endpoints', 'graph.json.', """
nodes.conclusion nodes.conclusion.id nodes.conclusion.sha256 nodes.conclusion.version
uses.element.conclusion.consumer uses.element.conclusion.consumer.id uses.element.conclusion.consumer.kind
uses.element.conclusion.consumer.sha256 uses.element.conclusion.consumer.study.id
uses.element.conclusion.consumer.version uses.element.conclusion.ref.id uses.element.conclusion.ref.kind
uses.element.conclusion.ref.sha256 uses.element.conclusion.ref.study.id
uses.element.conclusion.ref.version
""")
rule('graph.json.uses.element.conclusion sources gap', '', 'graph.json.contents.conclusion.sources')
rule('graph.json.uses.element.condition ref endpoints', 'graph.json.', """
nodes.condition nodes.condition.id nodes.condition.sha256 nodes.condition.version
uses.element.condition.consumer uses.element.condition.consumer.id uses.element.condition.consumer.kind
uses.element.condition.consumer.sha256 uses.element.condition.consumer.study.id
uses.element.condition.consumer.version uses.element.condition.ref.id uses.element.condition.ref.kind
uses.element.condition.ref.sha256 uses.element.condition.ref.study.id uses.element.condition.ref.version
""")
rule('graph.json.uses.element.condition sources gap', '', 'graph.json.contents.condition.sources')
rule('graph.json.uses.element.method ref endpoints', 'graph.json.', """
nodes.method nodes.method.id nodes.method.sha256 nodes.method.version uses.element.method.consumer
uses.element.method.consumer.id uses.element.method.consumer.kind uses.element.method.consumer.sha256
uses.element.method.consumer.study.id uses.element.method.consumer.version uses.element.method.ref.id
uses.element.method.ref.kind uses.element.method.ref.sha256 uses.element.method.ref.study.id
uses.element.method.ref.version
""")
rule('graph.json.uses.element.method sources gap', '', 'graph.json.contents.method.sources')
rule('graph.json.uses.element.summary ref endpoints', 'graph.json.', """
nodes.summary nodes.summary.id nodes.summary.sha256 nodes.summary.version uses.element.summary.consumer
uses.element.summary.consumer.id uses.element.summary.consumer.kind uses.element.summary.consumer.sha256
uses.element.summary.consumer.study.id uses.element.summary.consumer.version uses.element.summary.ref.id
uses.element.summary.ref.kind uses.element.summary.ref.sha256 uses.element.summary.ref.study.id
uses.element.summary.ref.version
""")
rule('graph.json.uses.element.summary sources gap', '', 'graph.json.contents.summary.sources')
rule('graph.json.uses.figure.abstract ref endpoints', 'graph.json.', """
nodes.abstract nodes.abstract.id nodes.abstract.sha256 nodes.abstract.version
uses.figure.abstract.consumer uses.figure.abstract.consumer.id uses.figure.abstract.consumer.kind
uses.figure.abstract.consumer.sha256 uses.figure.abstract.consumer.study.id
uses.figure.abstract.consumer.version uses.figure.abstract.ref.id uses.figure.abstract.ref.kind
uses.figure.abstract.ref.sha256 uses.figure.abstract.ref.study.id uses.figure.abstract.ref.version
""")
rule('graph.json.uses.figure.abstract sources gap', '', 'graph.json.contents.abstract.sources')
rule('graph.json.uses.figure.discussion ref endpoints', 'graph.json.', """
nodes.discussion nodes.discussion.id nodes.discussion.sha256 nodes.discussion.version
uses.figure.discussion.consumer uses.figure.discussion.consumer.id uses.figure.discussion.consumer.kind
uses.figure.discussion.consumer.sha256 uses.figure.discussion.consumer.study.id
uses.figure.discussion.consumer.version uses.figure.discussion.ref.id uses.figure.discussion.ref.kind
uses.figure.discussion.ref.sha256 uses.figure.discussion.ref.study.id uses.figure.discussion.ref.version
""")
rule('graph.json.uses.figure.discussion sources gap', '', 'graph.json.contents.discussion.sources')
rule('graph.json.uses.hypothesis.element ref endpoints', 'graph.json.uses.hypothesis.element.', """
consumer.id consumer.kind consumer.sha256 consumer.study.id consumer.version ref.id ref.kind ref.sha256
ref.study.id ref.version
""")
rule('graph.json.uses.hypothesis.element sources gap', '', 'graph.json.contents.element.sources')
rule('graph.json.uses.hypothesis.element.map fixed scenario', '', 'graph.json.uses.hypothesis.element.map.relation')
rule('graph.json.uses.hypothesis.theory ref endpoints', 'graph.json.', """
nodes.theory nodes.theory.id nodes.theory.sha256 nodes.theory.version uses.hypothesis.theory.consumer
uses.hypothesis.theory.consumer.id uses.hypothesis.theory.consumer.kind
uses.hypothesis.theory.consumer.sha256 uses.hypothesis.theory.consumer.study.id
uses.hypothesis.theory.consumer.version uses.hypothesis.theory.ref.id uses.hypothesis.theory.ref.kind
uses.hypothesis.theory.ref.sha256 uses.hypothesis.theory.ref.study.id uses.hypothesis.theory.ref.version
""")
rule('graph.json.uses.hypothesis.theory sources gap', '', 'graph.json.contents.theory.sources')
rule('graph.json.uses.measure.run ref endpoints', 'graph.json.uses.measure.run.', """
consumer consumer.id consumer.kind consumer.sha256 consumer.study.id consumer.version ref ref.id ref.kind
ref.sha256 ref.study.id ref.version
""")
rule('graph.json.uses.measure.run sources gap', 'graph.json.contents.run.', 'sources sources.0')
rule('graph.json.uses.ruleset.coding ref endpoints', 'graph.json.uses.ruleset.coding.', """
consumer consumer.id consumer.kind consumer.sha256 consumer.study.id consumer.version ref.id ref.kind
ref.sha256 ref.study.id ref.version
""")
rule('graph.json.uses.ruleset.coding sources gap', '', 'graph.json.contents.coding.sources')
rule('graph.json.uses.ruleset.south-coding ref endpoints', 'graph.json.uses.ruleset.south-coding.', """
consumer consumer.id consumer.kind consumer.sha256 consumer.study.id consumer.version ref.id ref.kind
ref.sha256 ref.study.id ref.version
""")
rule('graph.json.uses.ruleset.south-coding sources gap', '', 'graph.json.contents.south-coding.sources')
rule('graph.json.uses.run.figure ref endpoints', 'graph.json.uses.run.figure.', """
consumer.id consumer.kind consumer.sha256 consumer.study.id consumer.version ref ref.id ref.kind
ref.sha256 ref.study.id ref.version
""")
rule('graph.json.uses.run.figure sources gap', 'graph.json.contents.figure.', 'sources sources.0')
rule('graph.json.uses.run.hypothesis ref endpoints', 'graph.json.uses.run.hypothesis.', """
consumer.id consumer.kind consumer.sha256 consumer.study.id consumer.version ref ref.id ref.kind
ref.sha256 ref.study.id ref.version
""")
rule('graph.json.uses.run.hypothesis sources gap', 'graph.json.contents.hypothesis.', 'sources sources.0')
rule('graph.json.uses.run.table ref endpoints', 'graph.json.uses.run.table.', """
consumer.id consumer.kind consumer.sha256 consumer.study.id consumer.version ref ref.id ref.kind
ref.sha256 ref.study.id ref.version
""")
rule('graph.json.uses.run.table sources gap', 'graph.json.contents.table.', 'sources sources.0')
rule('graph.json.uses.south-coding.south-measure ref endpoints', 'graph.json.uses.south-coding.south-measure.', """
consumer consumer.id consumer.kind consumer.sha256 consumer.study.id consumer.version ref ref.id ref.kind
ref.sha256 ref.study.id ref.version
""")
rule('graph.json.uses.south-coding.south-measure sources gap', 'graph.json.contents.south-measure.', 'sources sources.0')
rule('graph.json.uses.south-measure.south-run ref endpoints', 'graph.json.uses.south-measure.south-run.', """
consumer consumer.id consumer.kind consumer.sha256 consumer.study.id consumer.version ref ref.id ref.kind
ref.sha256 ref.study.id ref.version
""")
rule('graph.json.uses.south-measure.south-run sources gap', 'graph.json.contents.south-run.', 'sources sources.0')
rule('graph.json.uses.south-run.talk ref endpoints', 'graph.json.', """
nodes.talk.id nodes.talk.sha256 nodes.talk.version uses.south-run.talk.consumer
uses.south-run.talk.consumer.id uses.south-run.talk.consumer.kind uses.south-run.talk.consumer.sha256
uses.south-run.talk.consumer.study.id uses.south-run.talk.consumer.version uses.south-run.talk.ref
uses.south-run.talk.ref.id uses.south-run.talk.ref.kind uses.south-run.talk.ref.sha256
uses.south-run.talk.ref.study.id uses.south-run.talk.ref.version
""")
rule('graph.json.uses.south-run.talk sources gap', 'graph.json.contents.talk.', 'sources sources.0')
rule('graph.json.uses.table.result ref endpoints', 'graph.json.', """
nodes.result nodes.result.id nodes.result.sha256 nodes.result.version uses.table.result.consumer
uses.table.result.consumer.id uses.table.result.consumer.kind uses.table.result.consumer.sha256
uses.table.result.consumer.study.id uses.table.result.consumer.version uses.table.result.ref.id
uses.table.result.ref.kind uses.table.result.ref.sha256 uses.table.result.ref.study.id
uses.table.result.ref.version
""")
rule('graph.json.uses.table.result sources gap', '', 'graph.json.contents.result.sources')
rule('new.csv measurement', '', """
new.csv.1.5 new.csv.2.5 new.csv.3.5 new.csv.4.5 new/measurement.json.measurement.id
new/measurement.json.measurement.version
""")
rule('new.csv unique header / rows', 'new.csv.0.', '0 1 2 3 4 5')
rule('new.csv.1.counts', '', 'new.csv.1.3')
rule('new.csv.1.score decimal token', '', 'new.csv.1.4')
rule('new.csv.1.score numerator/denominator', 'new.csv.1.', '1 2')
rule('new.csv.2.counts', '', 'new.csv.2.3')
rule('new.csv.2.score decimal token', '', 'new.csv.2.4')
rule('new.csv.2.score numerator/denominator', 'new.csv.2.', '1 2')
rule('new.csv.3.counts', '', 'new.csv.3.3')
rule('new.csv.3.score decimal token', '', 'new.csv.3.4')
rule('new.csv.3.score numerator/denominator', 'new.csv.3.', '1 2')
rule('new.csv.4.counts', '', 'new.csv.4.3')
rule('new.csv.4.score decimal token', '', 'new.csv.4.4')
rule('new.csv.4.score numerator/denominator', 'new.csv.4.', '1 2')
rule('new/coding.json.dataset.id', '', 'new/version.json.dataset.id')
rule('new/coding.json.dataset.version', '', 'new/version.json.dataset.version')
rule('new/coding.json.layers sources', '', 'new/coding.json.layers.0.sources')
rule('new/coding.json.layers.0.definition.id', '', 'new/version.json.definition.id')
rule('new/coding.json.layers.0.definition.version', '', 'new/version.json.definition.version')
rule('new/coding.json.layers.0.sources.0.run', '', 'new/receipt.json.run')
rule('new/dataset.json.units length', '', 'new.csv.rows')
rule('new/dataset.json.units.0', '', 'new.csv.1.0')
rule('new/dataset.json.units.1', '', 'new.csv.2.0')
rule('new/dataset.json.units.2', '', 'new.csv.3.0')
rule('new/dataset.json.units.3', '', 'new.csv.4.0')
rule('new/measurement.json.measurement version/kind', '', 'new/measurement.json.measurement.kind')
rule('new/version.json.coding study', '', 'new/version.json.coding.study.id')
rule('new/version.json.coding version/kind', '', 'new/version.json.coding.kind')
rule('new/version.json.dataset study', '', 'new/measurement.json.measurement.study.id new/version.json.dataset.study.id')
rule('new/version.json.dataset version/kind', '', 'new/version.json.dataset.kind')
rule('new/version.json.definition study', '', 'new/version.json.definition.study.id')
rule('new/version.json.definition version/kind', '', 'new/version.json.definition.kind')
rule('new/version.json.denominator component', 'new/version.json.denominator.', 'id version')
rule('new/version.json.denominator study', '', 'new/version.json.denominator.study.id')
rule('new/version.json.denominator version/kind', '', 'new/version.json.denominator.kind')
rule('new/version.json.identity component', 'new/version.json.identity.', 'id version')
rule('new/version.json.identity study', '', 'new/version.json.identity.study.id')
rule('new/version.json.identity version/kind', '', 'new/version.json.identity.kind')
rule('new/version.json.ruleset study', '', 'new/coding.json.layers.0.sources.0.ruleset.study.id')
rule('new/version.json.ruleset version/kind', '', 'new/coding.json.layers.0.sources.0.ruleset.kind')
rule('new/version.json.undetermined_policy component', 'new/version.json.undetermined_policy.', 'id version')
rule('new/version.json.undetermined_policy study', '', 'new/version.json.undetermined_policy.study.id')
rule('new/version.json.undetermined_policy version/kind', '', 'new/version.json.undetermined_policy.kind')
rule('new/version.json.window component', 'new/version.json.window.', 'id version')
rule('new/version.json.window study', '', 'new/version.json.window.study.id')
rule('new/version.json.window version/kind', '', 'new/version.json.window.kind')
rule('numbers.json.cell', '', """
graph.json.comparisons.0.ref graph.json.comparisons.0.ref.id graph.json.comparisons.0.ref.kind
graph.json.comparisons.0.ref.sha256 graph.json.comparisons.0.ref.study.id
graph.json.comparisons.0.ref.version numbers.json.cell.ref.id numbers.json.cell.ref.sha256
numbers.json.cell.ref.study.id numbers.json.cell.ref.version
""")
rule('numbers.json.cell.comparison.table enum', '', 'numbers.json.cell.locator.comparison.table')
rule('numbers.json.cell.ref version/kind', '', 'numbers.json.cell.ref.kind')
rule('numbers.json.forms measurement', 'numbers.json.', """
forms.0.result.locator.measurement.column forms.0.result.locator.measurement.row
forms.1.result.locator.measurement.column forms.1.result.locator.measurement.row
forms.2.result.locator.measurement.column forms.2.result.locator.measurement.row
forms.3.result.locator.measurement.column forms.3.result.locator.measurement.row to_unit
""")
rule('numbers.json.forms measurement version', 'numbers.json.forms.', """
0.result.ref 0.result.ref.id 0.result.ref.sha256 0.result.ref.study.id 0.result.ref.version 1.result.ref
1.result.ref.id 1.result.ref.sha256 1.result.ref.study.id 1.result.ref.version 2.result.ref
2.result.ref.id 2.result.ref.sha256 2.result.ref.study.id 2.result.ref.version 3.result.ref
3.result.ref.id 3.result.ref.sha256 3.result.ref.study.id 3.result.ref.version
""")
rule('numbers.json.forms.0.result.ref version/kind', '', 'numbers.json.forms.0.result.ref.kind')
rule('numbers.json.forms.1.result.ref version/kind', '', 'numbers.json.forms.1.result.ref.kind')
rule('numbers.json.forms.2.result.ref version/kind', '', 'numbers.json.forms.2.result.ref.kind')
rule('numbers.json.forms.3.result.ref version/kind', '', 'numbers.json.forms.3.result.ref.kind')
rule('numbers.json.from_unit/to_unit measurement', '', 'numbers.json.to_unit')
rule('numbers.json.locations.0 sentence binding', 'numbers.json.', """
forms forms.0.document forms.0.document.id forms.0.document.study.id forms.0.document.version
forms.0.sentence forms.0.sentence.id forms.0.sentence.study.id forms.0.sentence.version
""")
rule('numbers.json.locations.0 text/span', 'numbers.json.', """
forms forms.0.document.sha256 forms.0.sentence.sha256 forms.0.span.0 forms.0.text forms.1.text
forms.2.text forms.3.text rounding rounding.0.text rounding.1.text rounding.2.text
""")
rule('numbers.json.locations.0.document version/kind', '', 'numbers.json.forms.0.document.kind')
rule('numbers.json.locations.0.sentence version/kind', '', 'numbers.json.forms.0.sentence.kind')
rule('numbers.json.locations.1 sentence binding', 'numbers.json.forms.1.', """
document document.id document.study.id document.version sentence sentence.id sentence.study.id
sentence.version
""")
rule('numbers.json.locations.1 text/span', 'numbers.json.forms.1.', 'document.sha256 sentence.sha256 span.0')
rule('numbers.json.locations.1.document version/kind', '', 'numbers.json.forms.1.document.kind')
rule('numbers.json.locations.1.sentence version/kind', '', 'numbers.json.forms.1.sentence.kind')
rule('numbers.json.locations.2 sentence binding', 'numbers.json.forms.2.', """
document document.id document.study.id document.version sentence sentence.id sentence.study.id
sentence.version
""")
rule('numbers.json.locations.2 text/span', 'numbers.json.forms.2.', 'document.sha256 sentence.sha256 span.0')
rule('numbers.json.locations.2.document version/kind', '', 'numbers.json.forms.2.document.kind')
rule('numbers.json.locations.2.sentence version/kind', '', 'numbers.json.forms.2.sentence.kind')
rule('numbers.json.locations.3 sentence binding', 'numbers.json.forms.3.', """
document document.id document.study.id document.version sentence sentence.id sentence.study.id
sentence.version
""")
rule('numbers.json.locations.3 text/span', 'numbers.json.forms.3.', 'document.sha256 sentence.sha256 span.0')
rule('numbers.json.locations.3.document version/kind', '', 'numbers.json.forms.3.document.kind')
rule('numbers.json.locations.3.sentence version/kind', '', 'numbers.json.forms.3.sentence.kind')
rule('numbers.json.locations.4 sentence binding', 'numbers.json.rounding.0.', """
document document.id document.study.id document.version sentence sentence.id sentence.study.id
sentence.version
""")
rule('numbers.json.locations.4 text/span', 'numbers.json.rounding.0.', 'document.sha256 sentence.sha256')
rule('numbers.json.locations.4.document version/kind', '', 'numbers.json.rounding.0.document.kind')
rule('numbers.json.locations.4.sentence version/kind', '', 'numbers.json.rounding.0.sentence.kind')
rule('numbers.json.locations.5 sentence binding', 'numbers.json.rounding.1.', """
document document.id document.study.id document.version sentence sentence.id sentence.study.id
sentence.version
""")
rule('numbers.json.locations.5 text/span', 'numbers.json.rounding.1.', 'document.sha256 sentence.sha256')
rule('numbers.json.locations.5.document version/kind', '', 'numbers.json.rounding.1.document.kind')
rule('numbers.json.locations.5.sentence version/kind', '', 'numbers.json.rounding.1.sentence.kind')
rule('numbers.json.locations.6 sentence binding', 'numbers.json.rounding.2.', """
document document.id document.study.id document.version sentence sentence.id sentence.study.id
sentence.version
""")
rule('numbers.json.locations.6 text/span', 'numbers.json.rounding.2.', 'document.sha256 sentence.sha256')
rule('numbers.json.locations.6.document version/kind', '', 'numbers.json.rounding.2.document.kind')
rule('numbers.json.locations.6.sentence version/kind', '', 'numbers.json.rounding.2.sentence.kind')
rule('numbers.json.rounding result numeric cell', 'numbers.json.', """
cell.ref rounding.0.result.locator.comparison.key rounding.0.result.ref rounding.0.result.ref.id
rounding.0.result.ref.sha256 rounding.0.result.ref.study.id rounding.0.result.ref.version
rounding.1.result.locator.comparison.key rounding.1.result.ref rounding.1.result.ref.id
rounding.1.result.ref.sha256 rounding.1.result.ref.study.id rounding.1.result.ref.version
rounding.2.result.locator.comparison.key rounding.2.result.ref rounding.2.result.ref.id
rounding.2.result.ref.sha256 rounding.2.result.ref.study.id rounding.2.result.ref.version
""")
rule('numbers.json.rounding.0.result.comparison.table enum', '', 'numbers.json.rounding.0.result.locator.comparison.table')
rule('numbers.json.rounding.0.result.ref version/kind', '', 'numbers.json.rounding.0.result.ref.kind')
rule('numbers.json.rounding.1.result.comparison.table enum', '', 'numbers.json.rounding.1.result.locator.comparison.table')
rule('numbers.json.rounding.1.result.ref version/kind', '', 'numbers.json.rounding.1.result.ref.kind')
rule('numbers.json.rounding.2.result.comparison.table enum', '', 'numbers.json.rounding.2.result.locator.comparison.table')
rule('numbers.json.rounding.2.result.ref version/kind', '', 'numbers.json.rounding.2.result.ref.kind')
rule('old.csv measurement', '', """
old.csv.1.5 old.csv.2.5 old.csv.3.5 old/measurement.json.measurement.id
old/measurement.json.measurement.version
""")
rule('old.csv unique header / rows', 'old.csv.0.', '0 1 2 3 4 5')
rule('old.csv.1.counts', '', 'old.csv.1.3')
rule('old.csv.1.score decimal token', '', 'old.csv.1.4')
rule('old.csv.1.score numerator/denominator', 'old.csv.1.', '1 2')
rule('old.csv.2.counts', '', 'old.csv.2.3')
rule('old.csv.2.score decimal token', '', 'old.csv.2.4')
rule('old.csv.2.score numerator/denominator', 'old.csv.2.', '1 2')
rule('old.csv.3.counts', '', 'old.csv.3.3')
rule('old.csv.3.score decimal token', '', 'old.csv.3.4')
rule('old.csv.3.score numerator/denominator', 'old.csv.3.', '1 2')
rule('old/coding.json.dataset.id', '', 'old/version.json.dataset.id')
rule('old/coding.json.dataset.version', '', 'old/version.json.dataset.version')
rule('old/coding.json.layers sources', '', 'old/coding.json.layers.0.sources')
rule('old/coding.json.layers.0.definition.id', '', 'old/version.json.definition.id')
rule('old/coding.json.layers.0.definition.version', '', 'old/version.json.definition.version')
rule('old/coding.json.layers.0.sources.0.ruleset identity', 'old/coding.json.layers.0.sources.0.ruleset.', 'id version')
rule('old/coding.json.layers.0.sources.0.run', '', 'old/receipt.json.run')
rule('old/dataset.json.units length', '', 'old.csv.rows')
rule('old/dataset.json.units.0', '', 'old.csv.1.0')
rule('old/dataset.json.units.1', '', 'old.csv.2.0')
rule('old/dataset.json.units.2', '', 'old.csv.3.0')
rule('old/measurement.json.measurement version/kind', '', 'old/measurement.json.measurement.kind')
rule('old/version.json.coding component', 'old/version.json.coding.', 'id version')
rule('old/version.json.coding study', '', 'old/version.json.coding.study.id')
rule('old/version.json.coding version/kind', '', 'old/version.json.coding.kind')
rule('old/version.json.dataset study', '', 'old/measurement.json.measurement.study.id old/version.json.dataset.study.id')
rule('old/version.json.dataset version/kind', '', 'old/version.json.dataset.kind')
rule('old/version.json.definition study', '', 'old/version.json.definition.study.id')
rule('old/version.json.definition version/kind', '', 'old/version.json.definition.kind')
rule('old/version.json.denominator component', 'old/version.json.denominator.', 'id version')
rule('old/version.json.denominator study', '', 'old/version.json.denominator.study.id')
rule('old/version.json.denominator version/kind', '', 'old/version.json.denominator.kind')
rule('old/version.json.identity component', 'old/version.json.identity.', 'id version')
rule('old/version.json.identity study', '', 'old/version.json.identity.study.id')
rule('old/version.json.identity version/kind', '', 'old/version.json.identity.kind')
rule('old/version.json.ruleset study', '', 'old/coding.json.layers.0.sources.0.ruleset.study.id')
rule('old/version.json.ruleset version/kind', '', 'old/coding.json.layers.0.sources.0.ruleset.kind')
rule('old/version.json.undetermined_policy component', 'old/version.json.undetermined_policy.', 'id version')
rule('old/version.json.undetermined_policy study', '', 'old/version.json.undetermined_policy.study.id')
rule('old/version.json.undetermined_policy version/kind', '', 'old/version.json.undetermined_policy.kind')
rule('old/version.json.window component', 'old/version.json.window.', 'id version')
rule('old/version.json.window study', '', 'old/version.json.window.study.id')
rule('old/version.json.window version/kind', '', 'old/version.json.window.kind')
rule('paper.docx paragraphs/footnote', 'paper.docx.', 'word/document.xml word/footnotes.xml')
rule('paper.json destinations move', 'paper.json.', """
chapters chapters.0 chapters.1 chapters.2 destinations destinations.0.1 destinations.1.1 destinations.2.0
destinations.2.1 plans.move.0 plans.move.1 plans.move.2 plans.move.2.0 plans.move.2.0.0 plans.move.2.0.1
""")
rule('paper.json scenario decisions span', '', 'paper.json.decisions.2.spans.0.span.1')
rule('paper.json scenario incoming ancestor/first/table', 'paper.json.incoming.', '0.first 1.first')
rule('paper.json scenario incoming initial versions', 'paper.json.incoming.', '0.version 1.version')
rule('paper.json scenario plans.move source', '', 'paper.json.source.first')
rule('paper.json scenario plans.split 85/15 inverse merge', '', 'paper.json.plans.merge.1.0')
rule('paper.json.actor researcher required', '', 'paper.json.roles.editor')
rule('paper.json.base document', '', 'paper.json.base.sha256')
rule('paper.json.base document version/kind', '', 'paper.json.base.kind')
rule('paper.json.candidates.0.pieces overlap', '', 'paper.json.candidates.0.pieces.0.span.1')
rule('paper.json.candidates.1 unique version and pieces', '', 'paper.json.candidates.0.version')
rule('paper.json.candidates.1.pieces overlap', '', 'paper.json.candidates.1.pieces.0.span.1')
rule('paper.json.candidates.1.pieces.0.span fixed scenario', '', 'paper.json.candidates.1.pieces.0.span.0')
rule('paper.json.candidates.1.pieces.1.span fixed scenario', 'paper.json.candidates.1.', 'pieces pieces.1.span.0')
rule('paper.json.counter sentence index', '', 'paper.json.plans.move.0')
rule('paper.json.decisions old text', 'paper.json.decisions.', """
0.old_sha256 1.old_sha256 2.old_sha256 3.old_sha256 4.old_sha256 5.old_sha256
""")
rule('paper.json.decisions prev/op', 'paper.json.decisions.', '0.prev 1.prev 2.prev 3.prev 4.prev 5.prev')
rule('paper.json.decisions withdraw cannot add settles', 'paper.json.decisions.', '2.spans.0.settles 3.spans.0.settles')
rule('paper.json.decisions.0 base document', 'paper.json.', """
base.id base.study.id base.version decisions.0.base decisions.0.base.id decisions.0.base.kind
decisions.0.base.sha256 decisions.0.base.study.id decisions.0.base.version
""")
rule('paper.json.decisions.0 candidate version / spans', '', 'paper.json.decisions.0.spans')
rule('paper.json.decisions.0 candidate version at sequence', 'paper.json.decisions.0.', 'candidate_sha256 item_version')
rule('paper.json.decisions.0 seq order', 'paper.json.', 'decisions decisions.0.seq')
rule('paper.json.decisions.0.spans.0.text accept candidate piece', 'paper.json.', """
candidates.0.pieces.0.span.0 candidates.0.pieces.0.text decisions.0.spans.0.span
decisions.0.spans.0.span.0 decisions.0.spans.0.span.1
""")
rule('paper.json.decisions.1 base document', 'paper.json.decisions.1.', """
base base.id base.kind base.sha256 base.study.id base.version
""")
rule('paper.json.decisions.1 candidate version / spans', '', 'paper.json.decisions.1.spans')
rule('paper.json.decisions.1 candidate version at sequence', 'paper.json.decisions.1.', 'candidate_sha256 item_version')
rule('paper.json.decisions.1 seq order', '', 'paper.json.decisions.1.seq')
rule('paper.json.decisions.1.spans.0.text accept candidate piece', 'paper.json.', """
candidates.0.pieces candidates.0.pieces.1.span.0 candidates.0.pieces.1.text decisions.1.spans.0.span
decisions.1.spans.0.span.0 decisions.1.spans.0.span.1
""")
rule('paper.json.decisions.2 base document', 'paper.json.decisions.2.', """
base base.id base.kind base.sha256 base.study.id base.version
""")
rule('paper.json.decisions.2 candidate version / spans', '', 'paper.json.decisions.2.spans')
rule('paper.json.decisions.2 candidate version at sequence', 'paper.json.decisions.2.', 'candidate_sha256 item_version')
rule('paper.json.decisions.2 seq order', '', 'paper.json.decisions.2.seq')
rule('paper.json.decisions.2.spans.text action', '', 'paper.json.decisions.2.spans.0.text')
rule('paper.json.decisions.3 base document', 'paper.json.decisions.3.', """
base base.id base.kind base.sha256 base.study.id base.version
""")
rule('paper.json.decisions.3 candidate version / spans', '', 'paper.json.decisions.3.spans')
rule('paper.json.decisions.3 candidate version at sequence', 'paper.json.decisions.3.', 'candidate_sha256 item_version')
rule('paper.json.decisions.3 seq order', '', 'paper.json.decisions.3.seq')
rule('paper.json.decisions.3.spans.text action', '', 'paper.json.decisions.3.spans.0.text')
rule('paper.json.decisions.4 base document', 'paper.json.decisions.4.', """
base base.id base.kind base.sha256 base.study.id base.version
""")
rule('paper.json.decisions.4 candidate version / spans', '', 'paper.json.decisions.4.spans')
rule('paper.json.decisions.4 candidate version at sequence', 'paper.json.decisions.4.', 'candidate_sha256 item_version')
rule('paper.json.decisions.4 seq order', '', 'paper.json.decisions.4.seq')
rule('paper.json.decisions.4.spans.0.text accept candidate piece', '', 'paper.json.decisions.4.spans.0.action')
rule('paper.json.decisions.5 base document', 'paper.json.decisions.5.', """
base base.id base.kind base.sha256 base.study.id base.version
""")
rule('paper.json.decisions.5 candidate version / spans', '', 'paper.json.decisions.5.spans')
rule('paper.json.decisions.5 candidate version at sequence', 'paper.json.decisions.5.', 'candidate_sha256 item_version')
rule('paper.json.decisions.5 seq order', '', 'paper.json.decisions.5.seq')
rule('paper.json.decisions.5.spans.0.text accept candidate piece', '', 'paper.json.decisions.5.spans.0.action')
rule('paper.json.destinations references', 'paper.json.', """
chapters chapters.0 chapters.1 chapters.2 destinations.0.0 destinations.1.0 destinations.2.0
""")
rule('paper.json.edits fixed scenario', 'paper.json.edits.', '0.0 0.1 0.2 1.1 1.2')
rule('paper.json.figure_pages fixed scenario', '', 'paper.json.figure_pages.1')
rule('paper.json.fragments chapter reference', 'paper.json.fragments.', '0.chapter 1.chapter')
rule('paper.json.fragments source', 'paper.json.', """
cut fragments.0.span fragments.0.span.0 fragments.0.span.1 fragments.1.span fragments.1.span.0
fragments.1.span.1 plans.split.0 plans.split.0.0
""")
rule('paper.json.incoming.0.ancestor', 'paper.json.incoming.0.ancestor.', 'id sha256 study.id version')
rule('paper.json.incoming.0.ancestor document version/kind', '', 'paper.json.incoming.0.ancestor.kind')
rule('paper.json.incoming.1.ancestor', 'paper.json.incoming.1.ancestor.', 'id sha256 study.id version')
rule('paper.json.incoming.1.ancestor document version/kind', '', 'paper.json.incoming.1.ancestor.kind')
rule('paper.json.incoming_note sentence span', 'paper.json.', 'incoming_note.sentence_id incoming_note.span.0 plans.move.1.0')
rule('paper.json.original_note footnote owner', 'paper.json.original_note.', 'note_text sentence_id span span.0 span.1')
rule('paper.json.paragraphs original sentences', 'paper.json.', """
paragraphs.0 paragraphs.0.0 paragraphs.0.1 paragraphs.0.2 paragraphs.1 paragraphs.1.0 plans.move.0.0
plans.move.0.1 plans.move.0.2 plans.move.0.3
""")
rule('paper.json.paragraphs references', '', 'paper.json.paragraphs.1.0')
rule('paper.json.plans.merge indices', '', 'paper.json.plans.merge.1')
rule('paper.json.plans.merge.2.0 list type', '', 'paper.json.plans.merge.2')
rule('paper.json.plans.split.2.0 list type', '', 'paper.json.plans.split.2')
rule('paper.json.plans.translation indices', 'paper.json.plans.translation.', '0 1 2.0.0 2.0.1')
rule('paper.json.quotes evidence.json.four spans', '', """
evidence.json.four.0.span evidence.json.four.0.span.0 evidence.json.four.0.span.1
evidence.json.four.0.text evidence.json.four.1.span evidence.json.four.1.span.0
evidence.json.four.1.span.1 evidence.json.four.1.text evidence.json.four.2.span
evidence.json.four.2.span.0 evidence.json.four.2.span.1 evidence.json.four.2.text
evidence.json.four.3.span evidence.json.four.3.span.0 evidence.json.four.3.span.1
evidence.json.four.3.text paper.json.quotes.0.span paper.json.quotes.0.span.0 paper.json.quotes.0.span.1
paper.json.quotes.0.text paper.json.quotes.1.span paper.json.quotes.1.span.0 paper.json.quotes.1.span.1
paper.json.quotes.1.text paper.json.quotes.2.span paper.json.quotes.2.span.0 paper.json.quotes.2.span.1
paper.json.quotes.2.text paper.json.quotes.3.span paper.json.quotes.3.span.0 paper.json.quotes.3.span.1
paper.json.quotes.3.text
""")
rule('paper.json.rejected fixed scenario', '', 'paper.json.rejected.1')
rule('paper.json.revisions from_seq coverage', 'paper.json.', 'candidates revisions.0.from_seq')
rule('paper.json.revisions.0 candidate version digest', 'paper.json.revisions.0.', 'candidate_sha256 version')
rule('paper.json.revisions.1 candidate version digest', 'paper.json.', """
candidates.1.version revisions.1.candidate_sha256 revisions.1.version
""")
rule('paper.json.revisions.1.from_seq order', '', 'paper.json.decisions')
rule('paper.json.writes.0 base_version retry', '', 'paper.json.writes.0.base_version')
rule('paper.json.writes.0 entry', 'paper.json.', 'entries.0 writes.0.entry')
rule('paper.json.writes.0 seq order', 'paper.json.', 'writes writes.0.seq')
rule('paper.json.writes.1 base_version retry', '', 'paper.json.writes.1.base_version')
rule('paper.json.writes.1 distinct entry', 'paper.json.writes.', '0.entry 1.entry')
rule('paper.json.writes.1 entry', 'paper.json.', 'entries entries.1 writes.1.entry')
rule('paper.json.writes.1 seq order', '', 'paper.json.writes.1.seq')
rule('paper.json.writes.2 base_version retry', '', 'paper.json.writes.2.base_version')
rule('paper.json.writes.2 entry', '', 'paper.json.writes.2.entry')
rule('paper.json.writes.2 retry entry', '', 'paper.json.writes.2.entry')
rule('paper.json.writes.2 seq order', '', 'paper.json.writes.2.seq')
rule('paper.tex footnote', 'paper.', 'md.0 md.3 tex.0')
rule('paper.tex paragraphs', 'paper.', 'md.1 md.2 tex.1 tex.2')
rule('plot.csv unique header / rows', 'plot.csv.0.', '0 1')
rule('plot.csv.score decimal token', 'plot.csv.', '1.1 2.1')
rule('range_conflict', 'paper.json.decisions.', '2.spans.0.span.0 3.spans.0.span.0 4.spans.0.span.1 5.spans.0.span.0')
rule('receipts/A1 unit.csv.score decimal token', 'receipts/A1/outputs/out/unit.csv.', '1.3 2.3 3.3 4.3')
rule('receipts/A1/outputs/out/membership.csv unique header / rows', 'receipts/A1/outputs/out/membership.csv.0.', '0 1 2 3')
rule('receipts/A1/outputs/out/sample.csv unique header / rows', '', 'receipts/A1/outputs/out/sample.csv.0.0')
rule('receipts/A1/outputs/out/unit.csv required columns', 'receipts/A1/outputs/out/unit.csv.0.', '0 1 2 3')
rule('receipts/A1/run.json sample.csv unit.csv unit join', '', """
receipts/A1/outputs/out/sample.csv.1.0 receipts/A1/outputs/out/sample.csv.2.0
receipts/A1/outputs/out/sample.csv.3.0 receipts/A1/outputs/out/sample.csv.4.0
receipts/A1/outputs/out/unit.csv.1.0 receipts/A1/outputs/out/unit.csv.2.0
receipts/A1/outputs/out/unit.csv.3.0 receipts/A1/outputs/out/unit.csv.4.0
receipts/A1/outputs/out/unit.csv.rows
""")
rule('receipts/A2 unit.csv.score decimal token', 'receipts/A2/outputs/out/unit.csv.', '1.3 2.3 3.3 4.3')
rule('receipts/A2/outputs/out/membership.csv unique header / rows', 'receipts/A2/outputs/out/membership.csv.0.', '0 1 2 3')
rule('receipts/A2/outputs/out/sample.csv unique header / rows', '', 'receipts/A2/outputs/out/sample.csv.0.0')
rule('receipts/A2/outputs/out/unit.csv required columns', 'receipts/A2/outputs/out/unit.csv.0.', '0 1 2 3')
rule('receipts/A2/run.json run_sha256', '', 'graph.json.plan.receipts.1.run_sha256')
rule('receipts/A2/run.json sample.csv unit.csv unit join', '', """
receipts/A2/outputs/out/sample.csv.1.0 receipts/A2/outputs/out/sample.csv.2.0
receipts/A2/outputs/out/sample.csv.3.0 receipts/A2/outputs/out/sample.csv.4.0
receipts/A2/outputs/out/unit.csv.1.0 receipts/A2/outputs/out/unit.csv.2.0
receipts/A2/outputs/out/unit.csv.3.0 receipts/A2/outputs/out/unit.csv.4.0
receipts/A2/outputs/out/unit.csv.rows
""")
rule('receipts/A2X/run.json missing', '', 'graph.json.plan.receipts.1.run')
rule('receipts/A3 unit.csv.score decimal token', 'receipts/A3/outputs/out/unit.csv.', '1.3 2.3 3.3 4.3')
rule('receipts/A3/outputs/out/membership.csv unique header / rows', 'receipts/A3/outputs/out/membership.csv.0.', '0 1 2 3')
rule('receipts/A3/outputs/out/sample.csv unique header / rows', '', 'receipts/A3/outputs/out/sample.csv.0.0')
rule('receipts/A3/outputs/out/unit.csv required columns', 'receipts/A3/outputs/out/unit.csv.0.', '0 1 2 3')
rule('receipts/A3/run.json run_sha256', '', 'graph.json.plan.receipts.2.run_sha256')
rule('receipts/A3/run.json sample.csv unit.csv unit join', '', """
receipts/A3/outputs/out/sample.csv.1.0 receipts/A3/outputs/out/sample.csv.2.0
receipts/A3/outputs/out/sample.csv.3.0 receipts/A3/outputs/out/sample.csv.4.0
receipts/A3/outputs/out/unit.csv.1.0 receipts/A3/outputs/out/unit.csv.2.0
receipts/A3/outputs/out/unit.csv.3.0 receipts/A3/outputs/out/unit.csv.4.0
receipts/A3/outputs/out/unit.csv.rows
""")
rule('receipts/A3X/run.json missing', '', 'graph.json.plan.receipts.2.run')
rule('receipts/A4 unit.csv.score decimal token', 'receipts/A4/outputs/out/unit.csv.', '1.3 2.3 3.3 4.3')
rule('receipts/A4/outputs/out/membership.csv unique header / rows', 'receipts/A4/outputs/out/membership.csv.0.', '0 1 2 3')
rule('receipts/A4/outputs/out/sample.csv unique header / rows', '', 'receipts/A4/outputs/out/sample.csv.0.0')
rule('receipts/A4/outputs/out/unit.csv required columns', 'receipts/A4/outputs/out/unit.csv.0.', '0 1 2 3')
rule('receipts/A4/run.json run_sha256', '', 'graph.json.plan.receipts.3.run_sha256')
rule('receipts/A4/run.json sample.csv unit.csv unit join', '', """
receipts/A4/outputs/out/sample.csv.1.0 receipts/A4/outputs/out/sample.csv.2.0
receipts/A4/outputs/out/sample.csv.3.0 receipts/A4/outputs/out/sample.csv.4.0
receipts/A4/outputs/out/unit.csv.1.0 receipts/A4/outputs/out/unit.csv.2.0
receipts/A4/outputs/out/unit.csv.3.0 receipts/A4/outputs/out/unit.csv.4.0
receipts/A4/outputs/out/unit.csv.rows
""")
rule('receipts/A4X/run.json missing', '', 'graph.json.plan.receipts.3.run')
rule('receipts/B0/run.json.outputs.0 object', '', 'receipts/B0/run.json.outputs')
rule('review.json scenario fields redact coverage', '', 'review.json.fields')
rule('review.json scenario versions combination/restoration', 'review.json.versions.', '1.0 1.1 1.2 1.3 2.0 2.1 2.2 2.3')
rule('review.json.binding current generation', '', 'review.json.rerun.sha256')
rule('review.json.binding current proposal', 'graph.json.plan.', 'receipts.0.content_sha256 receipts.0.proposal root')
rule('review.json.binding.gen current generation', 'review.json.binding.', 'step stream')
rule('review.json.binding.proposal version/kind', '', 'review.json.binding.proposal.kind')
rule('review.json.dates version length', '', 'review.json.versions')
rule('review.json.events.0 seq order', '', 'review.json.events.0.seq')
rule('review.json.events.by researcher', '', 'review.json.events.0.by')
rule('review.json.events.choose option', 'review.json.', 'events.0.option reviewers.0.estimand')
rule('review.json.free fixed scenario', 'review.json.free.', '0 1')
rule('review.json.locked.0 sha256 syntax', '', 'review.json.locked')
rule('review.json.planned_checks.0.expects', 'review.json.', """
binding.proposal.id binding.proposal.sha256 binding.proposal.version planned_checks.0.expects.id
planned_checks.0.expects.kind planned_checks.0.expects.sha256 planned_checks.0.expects.study.id
planned_checks.0.expects.version
""")
rule('review.json.planned_checks.1.expects', 'review.json.', """
planned_checks.1.expects.id planned_checks.1.expects.kind planned_checks.1.expects.sha256
planned_checks.1.expects.study.id planned_checks.1.expects.version rerun.id rerun.version
""")
rule('review.json.rerun study differs from the proposal', 'review.json.', 'binding.proposal.study.id rerun.study.id')
rule('review.json.rerun version/kind', '', 'review.json.rerun.kind')
rule('review.json.reviewers.0 fixed scenario', '', 'review.json.reviewers.0.option')
rule('review.json.reviewers.1 fixed scenario', 'review.json.reviewers.1.', 'estimand option')
rule('review.json.reviewers.check unresolved', 'review.json.', """
planned_checks planned_checks.0.id planned_checks.1.id reviewers.0.check reviewers.1.check
""")
rule('review.json.rights.registry coverage', 'review.json.rights.registry.', '0 1 2')
rule('review.json.rights.sources coverage', 'review.json.rights.', """
home home.0 home.1 sources.comparison sources.comparison.0 sources.comparison.1 sources.draft.0
uses.0.ref.study.id uses.1.ref.study.id uses.2.ref uses.2.ref.study.id
""")
rule('review.json.rights.sources fixed scenario', '', 'review.json.rights.sources.draft')
rule('review.json.rights.uses coverage', '', 'review.json.rights.states')
rule('review.json.rights.uses duplicate source', 'review.json.rights.uses.', '0.ref 1.ref')
rule('review.json.rights.uses.ref', 'review.json.rights.', """
registry.0.id registry.0.kind registry.0.sha256 registry.0.study.id registry.0.version registry.1.id
registry.1.kind registry.1.sha256 registry.1.study.id registry.1.version registry.2.id registry.2.kind
registry.2.sha256 registry.2.study.id registry.2.version uses.0.ref.id uses.0.ref.kind uses.0.ref.sha256
uses.0.ref.version uses.1.ref.id uses.1.ref.kind uses.1.ref.sha256 uses.1.ref.version uses.2.ref.id
uses.2.ref.kind uses.2.ref.sha256 uses.2.ref.version
""")
rule('review.json.trusted.0 object type', '', 'review.json.trusted')
rule('settles key', 'paper.json.', """
decisions.0.spans.0.settles.0 decisions.1.spans.0.settles.0 decisions.4.spans.0.settles.0
decisions.5.spans.0.settles.0 keys.0
""")
rule('span code points', '', """
evidence.json.assertions.0.span evidence.json.assertions.1.span evidence.json.assertions.2.span
evidence.json.assertions.3.span evidence.json.mentions.0.span evidence.json.mentions.0.span.1
evidence.json.mentions.1.span evidence.json.mentions.1.span.1 evidence.json.mentions.2.span
evidence.json.mentions.2.span.1 evidence.json.mentions.3.span evidence.json.mentions.3.span.1
evidence.json.mentions.4.span evidence.json.mentions.4.span.1 evidence.json.mentions.5.span
evidence.json.mentions.5.span.1 evidence.json.mentions.6.span evidence.json.mentions.6.span.1
evidence.json.three.0.span evidence.json.three.1.span evidence.json.three.2.span numbers.json.forms.0.span
numbers.json.forms.0.span.1 numbers.json.forms.1.span numbers.json.forms.1.span.1
numbers.json.forms.2.span numbers.json.forms.2.span.1 numbers.json.forms.3.span
numbers.json.forms.3.span.1 numbers.json.rounding.0.span numbers.json.rounding.0.span.1
numbers.json.rounding.1.span numbers.json.rounding.1.span.1 numbers.json.rounding.2.span
numbers.json.rounding.2.span.1 paper.json.candidates.0.pieces.0.span paper.json.candidates.0.pieces.1.span
paper.json.candidates.0.pieces.1.span.1 paper.json.candidates.1.pieces.0.span
paper.json.candidates.1.pieces.1.span paper.json.candidates.1.pieces.1.span.1
paper.json.decisions.2.spans.0.span paper.json.decisions.3.spans.0.span
paper.json.decisions.3.spans.0.span.1 paper.json.decisions.4.spans.0.span
paper.json.decisions.5.spans.0.span paper.json.incoming_note.sentence_id paper.json.incoming_note.span
paper.json.incoming_note.span.1
""")
rule('span number boundary', 'numbers.json.rounding.', '0.span.0 1.span.0 2.span.0')
rule('structure_conflict', 'paper.json.', 'order order.0 order.1')
rule('text_conflict', 'paper.json.decisions.', '0.item 4.item 5.item')
