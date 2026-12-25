import { useEffect, useState } from 'react'
import { api } from '../../api'
import type { ProposalState } from '../../branch'
import { inexact, type CodeChange, type Grant, type Place, type Policy, type Task } from '../../desk'
import type { Lead } from './Drafts'
import { Choice, Field, Problem } from './parts'
import { decide, newID, propose } from './requests'
import { useAction, useSaved } from './useDesk'

const day = 24 * 3600 * 1000

// An assistant hands over changed scripts and no result. The researcher reads
// them, makes a proposal of them and lets this machine try exactly these bytes.
export function Changed({ id, task, place, lead }: { id: string; task: Task; place: Place; lead: Lead }) {
  const { busy, error, run } = useAction()
  const [change, setChange] = useState<CodeChange>()
  const [made, setMade] = useState<string>()
  const [allowed, setAllowed] = useState(false)
  const [by, setBy] = useSaved('by', '')
  const [form, setForm] = useState({ impact: '', reason: '' })
  const base = task.delegation!.base_run
  // The core takes the unit of a selection, so a group needs one.
  const groups = place.run === base ? place.selections.filter(s => s.units.length === 1) : []
  const group = groups.find(s => s.id === form.impact)
  // A group that cannot be seen any more is not chosen any more, and it never
  // turns into the whole batch.
  const chosen = form.impact === 'all' || !!group
  useEffect(() => { if (!chosen) setForm(old => ({ ...old, impact: '' })) }, [chosen])

  const read = () => run(async () => {
    const [change, { proposals }] = await Promise.all([api<CodeChange>('code-changes/' + id),
      api<{ proposals: ProposalState[] }>('proposals')])
    setMade(proposals.find(p => p.proposal.code?.id === id)?.proposal.id)
    setChange(change)
  })
  const ask = () => run(async () => {
    const p = await propose<{ id: string }>({ base: { run: base }, scope: 'code', changes: [],
      code: { id, sha256: change!.sha256, impact: group ? { scope: 'group', keys: group.units } : { scope: 'batch', keys: [] } },
      ...group && { selection: { id: group.id } }, label: '助手改过的代码 · ' + task.task.goal, purpose: '核对助手的改动',
      reason: form.reason.trim(), created_by: by.trim() })
    setMade(p.id)
  })
  const allow = () => run(async () => {
    const { study, synthetic } = task.task
    if (synthetic === undefined) throw Error('这个任务没有写明研究 ' + study + ' 是真实还是合成，不能写进策略')
    const [{ loss: _, ...now }, need] = await Promise.all([api<Policy>('policy/' + study + '?synthetic=' + synthetic),
      api<{ executor_fingerprint: string; object: Grant['object'] }>('code-grants/' + made)])
    if (need.object.study !== study || need.object.synthetic !== synthetic) throw Error('这个方案属于另一个研究，没有允许')
    if (need.object.code_change_sha256 !== change!.sha256) throw Error('这个方案里的代码和刚才看过的不同，没有允许。请重新查看改动')
    const expires_at = new Date(Date.now() + day).toISOString()
    const policy = { ...now, study, synthetic, grants: [...now.grants ?? [], ...['preview', 'run_derived'].map(action =>
      ({ id: 'code-' + newID(), executor_fingerprint: need.executor_fingerprint, action, limits: {}, expires_at, object: need.object }))] }
    const odd = inexact(policy)
    if (odd.length) throw Error('策略里有本机不能精确表示的数字，没有发布 · ' + odd.join('；'))
    await decide('policy/' + study, { base_version: now.version, policy })
    setAllowed(true)
  })
  if (!change) return <><button data-testid="code-look" disabled={busy} onClick={read}>查看改动</button><Problem>{error}</Problem></>
  return <div data-testid="code-change">
    <h4>助手改了什么</h4>
    {change.change.files.map(f => <p key={f.path}>{f.op === 'add' ? '新增' : '修改'} {f.path}</p>)}
    <pre data-testid="code-diff">{change.change.diff.split('\n').map((line, i) =>
      <span key={i} data-op={/^(---|\+\+\+|@@)/.test(line) ? '@' : line[0]}>{line + '\n'}</span>)}</pre>
    <p>这只是代码，还没有运行过。要得到结果，先提出方案，再由你授权在本机重跑。</p>
    {!made ? <>
      <Choice id="code-impact" label="预计影响" empty="请选择" value={form.impact} set={v => setForm({ ...form, impact: v })}
        options={{ ...Object.fromEntries(groups.map(s => [s.id, '只影响 ' + s.units[0] + ' · ' + s.note])), all: '可能影响全部产品月' }} />
      <small>预览超出这个范围时不能授权。</small>
      <Field id="code-reason" label="理由" area value={form.reason} set={v => setForm({ ...form, reason: v })} />
      <Field id="code-by" label="研究者" value={by} set={setBy} />
      <button className="primary" data-testid="code-propose" disabled={busy || !chosen || !form.reason.trim() || !by.trim()}
        onClick={ask}>据此提出方案</button>
    </> : <>
      <p data-testid="code-proposal">方案 · {made}</p>
      <small>写进研究 {task.task.study} 的策略。</small>
      <button data-testid="code-allow" disabled={busy || allowed} onClick={allow}>
        {allowed ? '已允许试跑' : '允许本机试跑这份改动，24 小时内有效'}</button>
      <button className="primary" data-testid="code-lead" onClick={() => lead(base, made)}>去预览并授权</button>
    </>}
    <Problem>{error}</Problem>
  </div>
}
