import { useState } from 'react'
import type { Selection } from '../api'
import type { Change, Description, Judgment, Proposal, ProposalInput, Scope } from '../branch'

const scopes = {
  record: ['选中记录', 'restore_record'], group: ['本组', 'restore'], class: ['同类', 'restore'],
  batch: ['整批', 'dedupe'], product: ['整款产品', 'exclude_product'], definition: ['定义', 'definition']
}
// Mirrors internal/branch.baseData.product for declared product-month keys.
const product = (unit: string) => unit.split('-')[0]

export function scopeProblem(scope: Scope, change: Change | undefined, run: string, selection: Selection | undefined,
  sample: string[]) {
  const lever = scopes[scope][1]
  if (!change) return '待 P03-D 读取杠杆和基准值 · ' + lever
  if (change.lever !== lever) return '该范围只允许 ' + lever
  const { base = [], add = [], remove = [] } = change
  const delta = [...add, ...remove]
  if (scope === 'batch' || scope === 'definition') {
    return !change.old || !change.new || change.old === change.new || base.length || delta.length
      ? '仅可更改一个枚举或选项值' : ''
  }
  if (!selection || selection.context.run !== run || !selection.items.length ||
    selection.items.some(i => i.run !== run)) return '请选择当前基准运行的选区'
  const unit = selection.items[0].unit
  if (!unit || selection.items.some(i => i.unit !== unit)) return '记录必须来自同一产品月'
  if (change.old || change.new || !delta.length || new Set(delta).size !== delta.length ||
    add.some(k => base.includes(k)) || remove.some(k => !base.includes(k))) return '请核对相对基准的增删键'
  if (scope === 'record') return delta.every(k => selection.items.some(i => i.record === k)) ? '' : '只能增删选区内的记录'
  const expected = scope === 'class' ? sample.filter(k => product(k) === product(unit) && !base.includes(k))
    : [scope === 'product' ? product(unit) : unit]
  return delta.length === expected.length && expected.every(k => delta.includes(k)) ? '' :
    '增删键应为 ' + (expected.join('、') || '空集，当前无可新增的单位')
}

export function changeText(change: Change) {
  return change.lever + ' · ' + (change.new ? change.old + ' → ' + change.new :
    '基准 [' + (change.base ?? []).join('、') + '] 新增 [' + (change.add ?? []).join('、') +
    '] 移除 [' + (change.remove ?? []).join('、') + ']')
}

export interface ProposalProps {
  run: string; sample: string[]; selections: Selection[]; judgments: Judgment[]
  change?: Change // 单项编辑结果。待 P03-D 提供杠杆清单与旧值初始化。
}
export function ProposalForm({ run, sample, selections, judgments, change, checked, description, edit, create }:
  ProposalProps & { checked: Proposal[]; description: Description; edit: (d: Description) => void
    create: (input: ProposalInput) => void }) {
  const [scope, setScope] = useState<Scope>('group')
  const [selected, setSelected] = useState('')
  const [version, setVersion] = useState('')
  const local = scope !== 'batch' && scope !== 'definition'
  const options = selections.filter(s => s.context.run === run)
  const entry = local ? options.find(s => s.id === (selected || options[0]?.id)) : undefined
  const versions = judgments.filter(j => j.selection === entry?.id)
  const judgment = versions.find(j => String(j.version) === version)
  const problem = scopeProblem(scope, change, run, entry, sample) ||
    (local && version && !judgment ? '请重新选择判断版本' : '')
  const missing = Object.values(description).some(v => !v.trim())
  const pair = checked.length === 2 && checked.every(p => p.base.run === run && !p.generated &&
    p.scope !== 'cell' && p.scope !== 'sweep' && p.changes.length === 1) &&
    checked[0].base.run_sha256 === checked[1].base.run_sha256 && checked[0].scope !== checked[1].scope &&
    checked[0].changes[0].lever !== checked[1].changes[0].lever
  function propose() {
    if (!change || problem || missing) return
    create({ ...description, base: { run }, scope, changes: [change],
      ...(entry && { selection: { id: entry.id } }),
      ...(judgment && { judgment: { id: judgment.id, version: judgment.version } }) })
  }
  return <>
    <h2>派生</h2>
    <small>基准运行 · {run}</small>
    <div>{(Object.keys(scopes) as Scope[]).map(key =>
      <button key={key} data-testid={'proposal-scope-' + key} aria-pressed={key === scope}
        onClick={() => setScope(key)}>{scopes[key][0]}</button>)}</div>
    {local && <>
      <label>选区<select value={entry?.id ?? ''} onChange={e => { setSelected(e.target.value); setVersion('') }}>
        {!entry && <option value="">请选择</option>}
        {options.map(s => <option key={s.id} value={s.id}>{s.note} · {s.id}</option>)}
      </select></label>
      <label>判断版本<select data-testid="proposal-judgment" value={version} onChange={e => setVersion(e.target.value)}>
        <option value="">不引用</option>
        {versions.map(v => <option key={v.version} value={v.version}>v{v.version} · {v.at}</option>)}
      </select></label>
    </>}
    {change && <p>{changeText(change)}</p>}
    {(['label','purpose','created_by'] as const).map(k =>
      <label key={k}>{{ label: '名称', purpose: '目的', created_by: '研究者' }[k]}
        <input data-testid={'proposal-' + (k === 'created_by' ? 'by' : k)} value={description[k]}
          onChange={e => edit({ ...description, [k]: e.target.value })} />
      </label>)}
    <label>理由原话<textarea data-testid="proposal-reason" value={description.reason}
      onChange={e => edit({ ...description, reason: e.target.value })} /></label>
    {problem && <p className="warning">{problem}</p>}
    {missing && <small>请填写名称、目的、研究者和理由原话。</small>}
    <div>
      <button data-testid="proposal-new" onClick={propose} disabled={!!problem || missing}>建立提案</button>
      <button data-testid="proposal-combine" disabled={!pair || missing} onClick={() =>
        create({ ...description, base: { run }, scope: 'cell', parents: checked.map(p => p.id), changes: [] })}>
        组合两项</button>
    </div>
    {!pair && <small>组合需要同一基准、不同范围和杠杆的两个单项提案。</small>}
  </>
}
