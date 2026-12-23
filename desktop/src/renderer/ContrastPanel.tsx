import { useState } from 'react'
import { api } from '../api'
import type { ProposalState, Summary } from '../branch'
import { Raw, short, traced, word, Word } from './words'

interface Request {
  base: string; against: string[]; ref: string; focus: string; trace: string; sweep: string; grid: string[]
}
type Keys = { added: string[]; removed: string[] }
const categories = { definition: '定义', sample: '样本', model: '模型', execution: '执行', conclusion: '结论' }
interface Row {
  run: string; run_sha256: string; branch_label: string; term: string; model: string
  n: number | null; participants: number | null; focus: { numerator: string; denominator: string; value: string | null } | null
  estimate: string | null; estimate_15: string; se: string | null; interval: { low: string; high: string } | null
  delta: string | null; direction: string; status: string[]; reasons: string[] | null; attribution: string
  sample_keys: string[]; sample: Keys; members: Keys; changed_count: number; changed_units: string[]
  gap: string; exit_code: number | null; levers: Record<string, string[]>; inputs: Record<string, string>
  commands: string[][]; differences: Record<keyof typeof categories, string[]>
  trace: { node: string; status: string; before: string; after: string }[] | null
}
interface Table {
  request: Request; notice: string; rows: Row[]
  grid: { runs: string[]; interaction: string | null; reason: string } | null
  sweep: { id: string; version: number; status: string; completed: number; reversed: number; issues: string[] } | null
}
type Verification = { verified: boolean; differences: string[] }
const ids = (text: string) => text.split(/[,，\s]+/).filter(Boolean)
const list = (keys: string[] | null) => keys?.join('、') || '无'

function Comparison({ row: r, reference, select }: { row: Row; reference: string; select: () => void }) {
  return <article data-testid={'contrast-row-' + r.run}>
    <h3>{r.branch_label} · {r.term}</h3>
    <p>{Object.entries(r.levers ?? {}).map(([k,v]) => word(k) + ' ' + (v.join('、') || '无')).join(' · ')}</p>
    <button data-testid={'contrast-ref-' + r.run} aria-pressed={reference === r.run}
      disabled={reference === r.run || r.estimate === null} onClick={select}>
      {reference === r.run ? '当前差值基准' : '设为差值基准'}</button>
    <p>N {r.n ?? '—'} · 参与计数 {r.participants ?? '—'}</p>
    {r.focus && <p>焦点单位 {r.focus.numerator}/{r.focus.denominator} · {r.focus.value == null ? '不可计算' : r.focus.value + '%'}</p>}
    <p className="value-line">估计 <b>{r.estimate ?? '—'}</b> · 标准误 {r.se ?? '—'}</p>
    <p>95% 区间 {r.interval ? '[' + r.interval.low + ', ' + r.interval.high + ']' : '—'}</p>
    <p>差值 {r.delta ?? '—'} {word(r.direction)} · {list(r.status.map(word))}</p>
    {r.gap && <p>退出码 {r.exit_code} · {r.gap}</p>}
    {!!r.reasons?.length && <p className="warning">{list(r.reasons)}</p>}
    {r.attribution && <p>{r.attribution}</p>}
    <p>比例改变 {r.changed_count} 个单位</p>
    <details><summary>样本、成员和单位</summary>
      {r.sample_keys?.length > 0 && <p>入样键 · {list(r.sample_keys)}</p>}
      {r.sample?.added && <p>入样新增 {list(r.sample.added)} · 移除 {list(r.sample.removed)}</p>}
      {r.members?.added && <p>成员新增 {list(r.members.added)} · 移除 {list(r.members.removed)}</p>}
      <p>比例改变 · {list(r.changed_units)}</p>
    </details>
    <details><summary>差异、输入与命令</summary>
      {(Object.keys(categories) as (keyof typeof categories)[]).map(k =>
        <p key={k}>{categories[k]} · {list(r.differences[k]?.map(line => line.split(', ').map(word).join('、')))}</p>)}
      <p>{r.model} · 估计（15 位有效数字）{r.estimate_15 || '—'}</p>
      {Object.entries(r.inputs ?? {}).map(([file, digest]) => <p key={file}>{file} · {digest}</p>)}
      {r.commands?.map((cmd,i) => <p key={i}>{JSON.stringify(cmd)}</p>)}
    </details>
    {!!r.trace?.length && <details open><summary>逐节点追踪</summary>
      {r.trace.map(t => <p key={t.node}>{word(t.node)} · {word(t.status)} · {traced(t.node, t.before)} → {traced(t.node, t.after)}</p>)}
    </details>}
    <Raw lines={[r.run + ' · ' + r.run_sha256, r.status.join('、'), ...r.trace?.map(t => t.node + ' · ' + t.status + ' · ' + t.before + ' → ' + t.after) ?? []]} />
  </article>
}

export function ContrastPanel({ base, states, summary }: { base: string; states: ProposalState[]; summary?: Summary }) {
  const [against, setAgainst] = useState<string[]>([])
  const [focus, setFocus] = useState('')
  const [sweep, setSweep] = useState('')
  const [grid, setGrid] = useState('')
  const [trace, setTrace] = useState('')
  const [table, setTable] = useState<Table>()
  const [verification, setVerification] = useState<Verification>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const runs = states.flatMap(s => s.authorizations.flatMap(a => a.runs.flatMap(r => r.result?.run
    ? [{ id: r.result.run, label: s.proposal.label, generated: s.proposal.generated }] : [])))
  const pin = summary && summary.sweep + ':' + summary.version

  async function calculate(query?: Request) {
    setBusy(true)
    setError('')
    setVerification(undefined)
    try {
      // These POSTs are pure reads. Verification takes the entire original table.
      if (query) setTable(await api<Table>('contrast', query))
      else if (table) setVerification(await api<Verification>('contrast/verify', table))
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  function option(run: typeof runs[number]) {
    return <label key={run.id} className="run-choice">
      <input type="checkbox" data-testid={'against-' + run.id} checked={against.includes(run.id)}
        onChange={e => setAgainst(e.target.checked ? [...against, run.id] : against.filter(id => id !== run.id))} />
      <span title={run.id}>{run.label} · 运行 {short(run.id)}</span>
    </label>
  }
  return <fieldset disabled={busy}>
    <h2>运行对照</h2>
    <small title={base}>共同祖先 · 运行 {short(base)}</small>
    <div onChange={() => { setTable(undefined); setVerification(undefined); setError('') }}>
      {runs.filter(r => !r.generated).map(option)}
      {runs.some(r => r.generated) && <details><summary>扫描各支</summary>{runs.filter(r => r.generated).map(option)}</details>}
      {!runs.length && <p>尚无可对照的派生运行。</p>}
      <label>焦点单位<input data-testid="contrast-focus" value={focus} onChange={e => setFocus(e.target.value)} /></label>
      <label>追踪记录<input data-testid="contrast-trace" value={trace} onChange={e => setTrace(e.target.value)} /></label>
      <label>固定扫描（扫描 ID:摘要版本）<input data-testid="contrast-sweep" value={sweep}
        onChange={e => setSweep(e.target.value)} /></label>
      {pin && <button title={pin} onClick={() => { setSweep(pin); setTable(undefined) }}>使用摘要 v{summary.version}</button>}
      <label>四格（依次填写 a、b、ab 的运行 ID，用逗号分隔）
        <input data-testid="contrast-grid" value={grid} onChange={e => setGrid(e.target.value)} />
      </label>
    </div>
    <button data-testid="contrast-submit" disabled={!against.length}
      onClick={() => calculate({ base, against, ref: base, focus, trace, sweep, grid: ids(grid) })}>生成对照表</button>
    {busy && <p role="status">正在核对运行…</p>}
    {error && <p role="alert" className="warning">{error}</p>}
    {table && <div className="compare" data-testid="contrast-table">
      <p>{table.notice}</p>
      <p title={table.request.ref}>差值为各行减去 {table.rows.find(r => r.run === table.request.ref)?.branch_label}</p>
      {table.sweep && <p title={table.sweep.id}>逐组恢复扫描 v{table.sweep.version} · <Word of={table.sweep.status} /> · 完成 {table.sweep.completed}
        {' '}· 变号 {table.sweep.reversed} {table.sweep.issues?.join('、')}</p>}
      {table.grid && <article data-testid="contrast-grid-result">
        <h3>四格 · 交互偏离 {table.grid.interaction ?? '—'} {table.grid.reason}</h3>
        {table.grid.runs.map((id,i) => {
          const r = table.rows.find(row => row.run === id)!
          return <p key={id}>{['基准','a','b','ab'][i]} · {r.branch_label} · {r.gap ||
            (r.estimate == null ? list(r.reasons) : r.estimate + ' · 入样 ' + list(r.sample_keys))}</p>
        })}
      </article>}
      <button data-testid="contrast-verify" onClick={() => calculate()}>重放核对</button>
      {verification && <p data-testid="verify-result">{verification.verified ? '重放通过' :
        '重放差异 · ' + list(verification.differences)}</p>}
      {table.rows.map(r => <Comparison key={r.run} row={r} reference={table.request.ref}
        select={() => calculate({ ...table.request, ref: r.run })} />)}
    </div>}
  </fieldset>
}
