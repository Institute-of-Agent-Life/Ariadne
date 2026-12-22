import { useState } from 'react'
import type { Job } from '../../desk'
import { Choice, Field, Problem } from './parts'
import { write } from './requests'
import { useAction } from './useDesk'

type Props = { job: Job; after: () => Promise<unknown> }
const count = (text: string) => /^\d+$/.test(text.trim()) && Number.isSafeInteger(Number(text)) ? Number(text) : undefined

// Nobody knows what became of this work, so the core will not send it again.
// Each kind of work shows only what the core takes as a proof for it.
export function Settle({ job, after }: Props) {
  const { busy, error, run } = useAction(after)
  const [outcome, setOutcome] = useState('')
  const [form, setForm] = useState({ provider_id: '', artifact: '', usage: '', reason: '' })
  const [receipt, setReceipt] = useState(false)
  const [unknown, setUnknown] = useState(false)
  const [risk, setRisk] = useState(false)
  const field = (key: keyof typeof form, label: string, type?: string) =>
    <Field id={'job-settle-' + key} label={label} type={type} value={form[key]} set={v => setForm({ ...form, [key]: v })} />
  const script = job.kind === 'run' || job.kind === 'preview'
  const undone = outcome === 'abandoned' || outcome === 'not_found'
  const ended = !!outcome && !undone
  const local = ended && script
  const paid = ended && !script && !!job.accepted
  const artifact = local && job.kind === 'run' ? form.artifact.trim() : ''
  const usage = paid && (form.usage.trim() || form.provider_id.trim()) ? form : undefined
  const billed = usage && count(usage.usage) !== undefined && usage.provider_id.trim() === job.accepted
  // The core takes a failure or a stop elsewhere at the word of the researcher.
  const daring = ended && (script ? !receipt && !artifact : outcome === 'succeeded' && !usage)
  return <details data-testid={'job-settle-' + job.job_id}>
    <summary>核对后写明结果</summary>
    <p>核心不会自动重发这项工作。先到执行方核对，再写结果。</p>
    <Choice id="job-settle-outcome" label="核对结果" empty="请选择" value={outcome} set={setOutcome}
      options={{ succeeded: '已完成', failed: '失败', stopped: '已停止', abandoned: '没有执行，放弃',
        ...job.kind === 'yuki' && { not_found: '执行方查无此工作' } }} />
    {outcome === 'not_found' && <p>写入前核心会再向执行方查一次，确实查无才接受。</p>}
    {local && <>
      <label><input type="checkbox" checked={receipt} data-testid="job-settle-exit_evidence"
        onChange={e => setReceipt(e.target.checked)} />以本机收据为证，由核心核对</label>
      {job.kind === 'run' && field('artifact', '产物的运行编号')}
    </>}
    {paid && <>
      {field('provider_id', '执行方账单上的编号')}
      {field('usage', '实际费用，未知则留空', 'number')}
      {usage && !billed && <p className="warning">编号要和核心记下的 {job.accepted} 一致，费用要是整数。</p>}
    </>}
    {undone && <label><input type="checkbox" checked={unknown} data-testid="job-settle-unknown"
      onChange={e => setUnknown(e.target.checked)} />如果已有执行记录，接受费用未知，按预留额度计</label>}
    {daring && <label><input type="checkbox" checked={risk} data-testid="job-settle-risk"
      onChange={e => setRisk(e.target.checked)} />没有可核对的证据，我接受它可能仍有效果的风险</label>}
    {field('reason', '依据')}
    <button className="primary" disabled={busy || !outcome || !form.reason.trim() || !!usage && !billed || daring && !risk}
      data-testid="job-settle-send" onClick={() => run(() => write('jobs/' + job.job_id + '/resolve', {
        outcome: undone ? 'abandoned' : outcome, not_found: outcome === 'not_found',
        exit_evidence: local && receipt ? 'jobs/' + job.job_id + '/receipt.json' : '', artifact,
        provider_id: usage ? usage.provider_id.trim() : '', usage: usage ? count(usage.usage) : null,
        ...usage && { confirm_usage: true }, ...undone && unknown && { accept_unknown_cost: true },
        accept_risk: daring && risk, reason: form.reason.trim()
      }))}>写入结果</button>
    <Problem>{error}</Problem>
  </details>
}

// The work has ended and only its cost is open. A cost that was stored but not
// charged yet is sent again as it was.
export function SettleCost({ job, after }: Props) {
  const { busy, error, run } = useAction(after)
  const [form, setForm] = useState(() => {
    const old = typeof job.resolution?.usage === 'number' ? job.resolution : undefined
    return { provider_id: old?.provider_id ?? '', usage: old ? String(old.usage) : '', reason: old?.reason ?? '' }
  })
  if (!job.accepted) return <p>核心没有执行方的编号，无法核实这笔费用。额度继续按预留占用。</p>
  const field = (key: keyof typeof form, label: string, type?: string) =>
    <Field id={'job-settle-' + key} label={label} type={type} value={form[key]} set={v => setForm({ ...form, [key]: v })} />
  const id = form.provider_id.trim()
  const usage = count(form.usage)
  return <details data-testid={'job-settle-' + job.job_id}>
    <summary>核实实际费用</summary>
    {field('provider_id', '执行方账单上的编号')}
    {id && id !== job.accepted && <p className="warning">核心记下的编号是 {job.accepted}，和账单上的不是同一笔。</p>}
    {field('usage', '实际费用', 'number')}
    {field('reason', '依据')}
    <button className="primary" disabled={busy || id !== job.accepted || usage === undefined || !form.reason.trim()}
      data-testid="job-settle-send" onClick={() => run(() => write('jobs/' + job.job_id + '/resolve', {
        confirm_usage: true, outcome: job.outcome, provider_id: id, usage, reason: form.reason.trim(),
        not_found: false, exit_evidence: '', artifact: '', accept_risk: false
      }))}>确认这笔费用</button>
    <Problem>{error}</Problem>
  </details>
}
