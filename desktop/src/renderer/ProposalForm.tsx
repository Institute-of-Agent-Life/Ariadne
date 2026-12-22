import { useEffect, useState } from 'react'
import { api, type Distribution, type Selection } from '../api'
import type { Change, Description, Judgment, LeverState, Proposal, ProposalInput, Scope } from '../branch'
import { short, word } from './words'

const scopes = {
  record: ['选中记录', 'restore_record'], group: ['本组', 'restore'], class: ['同类', 'restore'],
  batch: ['整批', 'dedupe'], product: ['整款产品', 'exclude_product'], definition: ['定义', 'definition']
}
export const scopeName = (scope: string) => scope === 'cell' ? '两项组合' : scope in scopes ? scopes[scope as Scope][0] : scope
// Mirrors internal/branch.baseData.product for declared product-month keys.
const product = (unit: string) => unit.split('-')[0]

export function scopeProblem(scope: Scope, change: Change | undefined, run: string, selection: Selection | undefined,
  sample: string[]) {
  const lever = scopes[scope][1]
  if (!change) return '基准未提供该杠杆或旧值 · ' + word(lever)
  if (change.lever !== lever) return '该范围只允许 ' + word(lever)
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

export function changeText(change: Change, lever = word(change.lever)) {
  return lever + ' · ' + (change.new ? change.old + ' → ' + change.new :
    '基准 [' + (change.base ?? []).join('、') + '] 新增 [' + (change.add ?? []).join('、') +
    '] 移除 [' + (change.remove ?? []).join('、') + ']')
}

export interface ProposalProps {
  run: string; selections: Selection[]; judgments: Judgment[]
  levers?: LeverState
}
export function ProposalForm({ run, selections, judgments, levers, checked, description, edit, create }:
  ProposalProps & { checked: Proposal[]; description: Description; edit: (d: Description) => void
    create: (input: ProposalInput) => void }) {
  const [scope, setScope] = useState<Scope>('group')
  // A saved selection may carry only one month in its navigation context.
  // Coefficient.units enumerates the archived sample, even for stopped rows.
  const [roster, setRoster] = useState<{ units: string[]; error?: string }>()
  useEffect(() => {
    setRoster(undefined)
    if (scope !== 'class' || !levers) return
    let active = true
    api<Distribution>('runs/' + encodeURIComponent(run) + '/coefficient').then(data => {
      const units = data.units.map(row => row.unit)
      if (!units.length || units.length !== data.n || new Set(units).size !== units.length || units.includes('')) {
        throw Error('入样名单不完整')
      }
      if (active) setRoster({ units })
    }).catch(e => {
      if (active) setRoster({ units: [], error: '读取完整入样名单失败，请重读杠杆与提案 · ' + e.message })
    })
    return () => { active = false }
  }, [run, scope, levers])
  const sample = roster?.units ?? []
  const [value, setValue] = useState('')
  const [delta, setDelta] = useState<string[]>([])
  const [selected, setSelected] = useState('')
  const [version, setVersion] = useState('')
  const local = scope !== 'batch' && scope !== 'definition'
  const options = selections.filter(s => s.context.run === run)
  const entry = local ? options.find(s => s.id === (selected || options[0]?.id)) : undefined
  // What is chosen for a selection stays with it, also when another becomes the
  // first of the list.
  const pin = () => setSelected(entry?.id ?? '')
  const versions = judgments.filter(j => j.selection === entry?.id)
  const judgment = versions.find(j => String(j.version) === version)
  const lever = scopes[scope][1]
  const spec = levers?.declaration.levers.find(l => l.id === lever)
  const old = levers?.current[lever]
  const unit = entry?.items[0]?.unit
  const keys = !unit ? [] : scope === 'record' ? [...new Set(entry.items.map(i => i.record))]
    : scope === 'product' ? [product(unit)] : scope === 'class'
      ? sample.filter(k => product(k) === product(unit) && !(Array.isArray(old) && old.includes(k))) : [unit]
  const change: Change | undefined = !spec ? undefined : spec.kind === 'set' && Array.isArray(old)
    ? { lever, base: old, add: delta.filter(k => !old.includes(k)), remove: delta.filter(k => old.includes(k)) }
    : typeof old === 'string' && spec.kind !== 'set' ? { lever, old, new: value || old } : undefined
  const sampleProblem = scope === 'class' && spec && (!roster ? '正在读取完整入样名单' : roster.error)
  const problem = sampleProblem || scopeProblem(scope, change, run, entry, sample) ||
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
    <small title={run}>基准运行 · {short(run)}</small>
    {levers && <details data-testid="lever-list"><summary>基准杠杆清单</summary>
      {levers.declaration.levers.map(l => {
        const current = levers.current[l.id]
        return <p key={l.id}>{l.label} · {l.id} · {Array.isArray(current) ? '[' + current.join('、') + ']' : current}</p>
      })}
    </details>}
    <div>{(Object.keys(scopes) as Scope[]).map(key =>
      <button key={key} data-testid={'proposal-scope-' + key} aria-pressed={key === scope}
        onClick={() => { setScope(key); setDelta([]); setValue('') }}>{scopes[key][0]}</button>)}</div>
    {local && <>
      <label>选区<select value={entry?.id ?? ''} onChange={e => { setSelected(e.target.value); setVersion(''); setDelta([]) }}>
        {!entry && <option value="">请选择</option>}
        {options.map(s => <option key={s.id} value={s.id}>{s.note} · {s.id}</option>)}
      </select></label>
      <label>判断版本<select data-testid="proposal-judgment" value={version} onChange={e => { pin(); setVersion(e.target.value) }}>
        <option value="">不引用</option>
        {versions.map(v => <option key={v.version} value={v.version}>v{v.version} · {v.at}</option>)}
      </select></label>
    </>}
    {spec && <div>
      <h3 title={lever}>{spec.label}</h3>
      <p data-testid="lever-current">旧值 · {Array.isArray(old) ? '[' + old.join('、') + ']' : old}</p>
      {Array.isArray(old) ? keys.map(k => <label key={k}>
        <input data-testid={'lever-key-' + k} type="checkbox" checked={old.includes(k) !== delta.includes(k)}
          onChange={() => { pin(); setDelta(delta.includes(k) ? delta.filter(key => key !== k) : [...delta, k]) }} />
        {k}{old.includes(k) && '（基准已有）'}
      </label>) : <label>新值<select data-testid="lever-value" value={value || old} onChange={e => setValue(e.target.value)}>
        {Object.entries(spec.values ?? {}).map(([id, v]) =>
          <option key={id} value={id}>{id} · {v.label || v.rule?.label || v.argv}</option>)}
      </select></label>}
      {change && <p>{changeText(change)}</p>}
    </div>}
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
