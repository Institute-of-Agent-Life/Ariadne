const pass = { ok: true, reason: null }
export const eligibility = { archive: pass, run: { ...pass, status: 'succeeded' },
  extract: pass, lineage: pass }
export const bad = { ...eligibility, archive: { ok: false, reason: '清册已变更' } }
const target = { term: 'x:nc', label: '交互项', estimate: '0.123', se: '0.02', n: 1 }
const run = { run_id: 'r1', eligibility, coefficient: target, comparable_runs: ['r2'] }
export const tree = { studies: [{ id: 't01', question: '介入与留存', synthetic: true, conflicts: [],
  branches: [{ id: 'interaction', parent: 'base', label: '调节', purpose: '检验交互项', conflicts: [],
    runs: [run, { ...run, run_id: 'r2', comparable_runs: ['r1'] }] }] }],
  unassigned: [{ run_id: 'r3', eligibility: bad }] }

export const stop = { at: { level: 'membership', id: 'c3' }, level: 'record',
  reason: 'unresolved_key', keys: ['c3'], detail: '无法解析来源键',
  versions: { rule_version: 'v1', label_version: 'v2', source: null } }
const rule = { label: '同文', dedupe: '同月同文', weights: '每条记 1', missing: '缺失排除',
  threshold: '无门槛', restore: '逐条计数' }
export const maps = {
  theory: {
    nodes: [{ id: 'x', label: '占比', kind: 'construct' }, { id: 'n', label: '新用户', kind: 'moderator' },
      { id: 'y', label: '留存', kind: 'construct' }, { id: 'a', label: '自主感', kind: 'control' }],
    edges: [{ id: 'e-x-y', from: 'x', to: 'y', kind: 'effect', term: 'x' },
      { id: 'e-a-y', from: 'a', to: 'y', kind: 'control', term: 'a' },
      { id: 'm-n-exy', from: 'n', to: 'e-x-y', kind: 'moderation', term: 'x:nc' }]
  },
  flow: { nodes: [{ id: 'f-est', kind: 'estimate', label: '估计', terms: ['x', 'a', 'x:nc'],
    available: true, stop: null, before: null, after: null }], edges: [] },
  binds: ['e-x-y', 'e-a-y', 'm-n-exy'].map(theory => ({ theory, flow: 'f-est', relation: 'estimated_by' })),
  rules: { text: rule }
}
const row = { unit: 'u1', product: '产品甲', time: '2025-05', in_sample: true,
  status: 'stopped', members: 3, kept: 1 }
export const distribution = { ...target, units: [row] }
const counts = { members: 3, sources_verified: 2, complete: false, accounts: null, texts: null,
  accounts_verified: 2, texts_verified: 1 }
const partialStop = { ...stop, at: { level: 'membership', id: 'c1' },
  versions: { ...stop.versions, source: '批次' }, detail: '来源不完整，无法核对首次出现或账号权重' }
export const unit = { ...row, stop: null, value: '100', computable: true,
  numerator: { value: '1', members: ['c1'] }, denominator: { value: '1', members: ['c1'] },
  weights: { c1: '1', c2: '0', c3: '0' }, rule: { ...rule, code: 'text' },
  rule_version: 'v1', label_version: 'v2',
  excluded: ['c2','c3'].map(key => ({ key, reason_code: 'duplicate_text', reason: '同文，逐条计数可恢复' })),
  counts: { ...counts, independent_events: 'unknown' },
  groups: [{ group: 'u1/g01', representative: 'c1', status: 'verified', ...counts }],
  members: [{ key: 'c1', kept: true, participates: null, status: 'stopped', stop: partialStop },
    { key: 'c2', kept: false, participates: false, status: 'verified', stop: null },
    { key: 'c3', kept: false, participates: false, status: 'stopped', stop }],
  missing_total: 1, missing_keys: ['c3'], conflicts: [] }

export const up = [{ level: 'record', id: 'c2', label: '原文' },
  { level: 'membership', id: 'c2', label: '未参与估计' },
  { level: 'unit', id: 'u1', label: '产品月' }, { level: 'coefficient', id: 'x:nc', label: '交互项' }]
export function record(key: string) {
  const kept = key === 'c1'
  return { key, unit: 'u1', text: key === 'c3' ? null : '甲🌍原文', account: key, source: '批次',
    membership: { kept, reason_code: kept ? 'kept' : 'duplicate_text', reason: kept ? '保留' : '同文不计',
      weight: kept ? '1' : '0', in_numerator: true, group: 'u1/g01', representative: 'c1',
      rule: 'text', rule_version: 'v1', label_version: 'v2' },
    participates: kept ? null : false, stop: kept ? partialStop : key === 'c2' ? null : stop,
    path_up: kept ? [{ level: 'record', id: key, label: '原始记录' },
      { level: 'membership', id: key, label: '清洗成员' }] : key === 'c2' ? up :
      [{ level: 'membership', id: key, label: '清洗成员' }] }
}

export const context = { study: 't01', branch: 'interaction', run: 'r1', map: 'tree',
  object: { kind: 'record', id: 'c2' }, anchor: { term: 'x:nc' }, sample: ['u1'],
  time: { from: '2025-05', to: '2025-05' } }
export const saved = { schema: 'ariadne.selection/v1', id: 'sel-' + 'a'.repeat(32), context,
  created_at: '2026-12-01T00:00:00Z', request_id: 'b'.repeat(32), synthetic: true,
  question: '介入与留存', note: '研究原话', status: 'ok',
  items: [{ run: 'r1', record: 'c2', start: 1, end: 2, text: '🌍', record_sha256: 'c'.repeat(64),
    source: '批次', rule_version: 'v1', label_version: 'v2', unit: 'u1', state: 'ok', path_up: up, stop: null }] }
