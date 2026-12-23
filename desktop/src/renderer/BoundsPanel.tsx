import { useState } from 'react'
import { api } from '../api'
import { whole } from '../desk'

type Constraint = { kind: 'fixed'; item: string; value: number } |
  { kind: 'equal' | 'exclusive'; item: string; other: string }
interface Scenario { id: string; constraints: Constraint[] }
type Assignment = Record<string, number> | null
interface Outcome {
  id: string; legal: number; a_more: number; tie: number; b_more: number
  min_pp: number | null; max_pp: number | null; min_assignment: Assignment; max_assignment: Assignment
}
interface Bounds { synthetic: boolean; cases: Outcome[]; notice: string }

function assignment(input: Assignment) {
  return input ? Object.entries(input).map(([key,value]) => key + '=' + value).join('、') : '无合法赋值'
}

export function BoundsPanel() {
  const [synthetic, setSynthetic] = useState(false)
  const [groups, setGroups] = useState(['a','b'].map((id,i) =>
    ({ id, label: i === 0 ? '甲' : '乙', positive: '', denominator: '', unknown: '' })))
  const [cases, setCases] = useState<Scenario[]>([{ id: '', constraints: [] }])
  const [outcome, setOutcome] = useState<Bounds>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const inputs = groups.map(g => ({ ...g, positive: whole(g.positive, 0), denominator: whole(g.denominator),
    unknown: g.unknown.split(/[,，\s]+/).filter(Boolean) }))
  const items = inputs.flatMap(g => g.unknown)
  const tooMany = items.length > 20
  function change() {
    setOutcome(undefined)
    setError('')
  }
  function edit(index: number, next?: Scenario) {
    change()
    const copy = [...cases]
    if (next) copy[index] = next
    else copy.splice(index,1)
    setCases(copy)
  }
  async function submit() {
    change()
    setBusy(true)
    try {
      setOutcome(await api<Bounds>('bounds', { schema: 'ariadne.bounds/v1', synthetic, groups: inputs, cases }))
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return <details data-testid="bounds-panel">
    <summary>未定标签界限计算</summary>
    <fieldset disabled={busy} onChange={change}>
      <label><input type="checkbox" data-testid="bounds-synthetic" checked={synthetic}
        onChange={e => setSynthetic(e.target.checked)} />合成样例</label>
      {groups.map(g => <div key={g.id}>
        <h3>{g.label}组</h3>
        {(['positive','denominator','unknown'] as const).map(field => <label key={field}>
          {{ positive: '已判正例数', denominator: '分母', unknown: '未定项键（逗号分隔）' }[field]}
          <input inputMode={field === 'unknown' ? undefined : 'numeric'}
            data-testid={'bounds-' + g.id + '-' + field} value={g[field]} onChange={e =>
              setGroups(groups.map(row => row === g ? { ...row, [field]: e.target.value } : row))} />
        </label>)}
      </div>)}
      {tooMany && <p className="warning">未定项超过 20 个，拒绝穷举</p>}
      {cases.map((c,i) => {
        function update(j: number, value?: Constraint) {
          const constraints = [...c.constraints]
          if (value) constraints[j] = value
          else constraints.splice(j,1)
          edit(i, { ...c, constraints })
        }
        return <article key={i}>
          <label>情境 ID<input data-testid={'case-' + i} value={c.id}
            onChange={e => edit(i, { ...c, id: e.target.value })} /></label>
          {c.constraints.map((q,j) => {
            const suffix = '-' + i + '-' + j
            function item(field: 'item' | 'other', value: string) {
              return <select aria-label={field === 'item' ? '未定项' : '另一项'} data-testid={field + suffix}
                value={value} onChange={e => update(j, { ...q, [field]: e.target.value })}>
                <option value="">选择未定项</option>
                {[...new Set(items)].map(k => <option key={k}>{k}</option>)}
              </select>
            }
            return <div className="group" key={j}>
              <select aria-label="约束类型" data-testid={'kind' + suffix} value={q.kind} onChange={e => {
                const kind = e.target.value as Constraint['kind']
                update(j, kind === 'fixed' ? { kind, item: q.item, value: 1 } : { kind, item: q.item, other: '' })
              }}>
                <option value="fixed">固定标签</option><option value="equal">同标</option>
                <option value="exclusive">不可同为正</option>
              </select>
              {item('item',q.item)}
              {q.kind === 'fixed' ? <select aria-label="标签" data-testid={'value' + suffix} value={q.value}
                onChange={e => update(j, { ...q, value: Number(e.target.value) })}>
                <option value="1">正例</option><option value="0">负例</option>
              </select> : item('other',q.other)}
              <button onClick={() => update(j)}>移除约束</button>
            </div>
          })}
          <button data-testid={'add-constraint-' + i} onClick={() =>
            update(c.constraints.length, { kind: 'fixed', item: '', value: 1 })}>添加约束</button>
          <button disabled={cases.length === 1} onClick={() => edit(i)}>移除情境</button>
        </article>
      })}
      <button data-testid="bounds-add-case" onClick={() => edit(cases.length, { id: '', constraints: [] })}>添加情境</button>
      <button data-testid="bounds-submit" onClick={submit} disabled={tooMany ||
        inputs.some(g => !(g.positive! >= 0) || !g.denominator) || cases.some(c => !c.id.trim() ||
          c.constraints.some(q => !items.includes(q.item) || q.kind !== 'fixed' && !items.includes(q.other)))}>
        计算界限</button>
    </fieldset>
    {error && <p className="warning" role="alert">{error}</p>}
    {outcome && <>
      <p>{outcome.notice}</p>
      {outcome.cases.map(r => <article key={r.id} data-testid={'bounds-row-' + r.id}>
        <h3>{r.id}</h3>
        <p>合法 {r.legal} · 甲多 {r.a_more} · 平局 {r.tie} · 乙多 {r.b_more}</p>
        <p>甲减乙（百分点）</p>
        <p>最小 {r.min_pp ?? '—'} · {assignment(r.min_assignment)}</p>
        <p>最大 {r.max_pp ?? '—'} · {assignment(r.max_assignment)}</p>
      </article>)}
    </>}
  </details>
}
