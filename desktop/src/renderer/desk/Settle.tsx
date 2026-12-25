import { useState } from 'react'
import { whole, type Job } from '../../desk'
import type { StudyId } from '../../research'
import type { Place as RequestPlace } from '../research/asking'
import { drafts, Outcome, useDraft, useWrite } from '../research/writes'
import { noteKey } from '../treeGraph'
import { Amount, Choice, Field, Problem } from './parts'
import { write } from './requests'
import { useAction } from './useDesk'

// study is given where one is on screen. A search job names its own.
type Props = { job: Job; after: () => Promise<unknown>; open?: boolean; study?: StudyId }

// Nobody knows what became of this work, so the core will not send it again.
// Each kind of work shows only what the core takes as a proof for it.
export function Settle(props: Props) {
  return props.job.kind === 'library_search' ? <SettleSearch {...props} /> : <SettleWork {...props} />
}

// Which request settles a search. It is kept until it is answered, because another one
// with another amount would be another settlement.
export const settling = (study: StudyId, job: string): RequestPlace =>
  ({ path: 'jobs/' + job + '/resolve', study, use: 'new', target: noteKey(study, 'search', job), form: drafts.about(study, 'settle', job) })

// An answer of a database was lost. Either its bill says what it cost, or the
// researcher takes the risk that a new search is paid for twice. late is for one
// that was given up in that way, whose bill came after all.
export function SettleSearch({ late, ...props }: Props & { late?: boolean }) {
  const study = props.study ?? props.job.args?.study
  return study ? <SettleOne {...props} study={study} late={late} /> : <Problem>核心没有说明这次检索属于哪个研究，所以不能在这里了结。</Problem>
}
function SettleOne({ job, after, late, open, study }: Props & { late?: boolean; study: StudyId }) {
  const at = settling(study, job.job_id), write = useWrite(at, after)
  const [form, edit] = useDraft(at, { way: late ? 'bill' : '', provider_id: '', usage: '', reason: '' })
  // To take the risk is decided each time, so it is not kept with the words.
  const [sure, setSure] = useState(false)
  const way = late ? 'bill' : form.way, usage = whole(form.usage, 0), id = form.provider_id.trim(), bill = way === 'bill', own = id === job.job_id
  const field = (key: 'provider_id' | 'usage' | 'reason', label: string, Kind = Field) =>
    <Kind id={'job-settle-' + key} label={label} value={form[key]} set={v => edit({ [key]: v })} />
  const send = () => write.send({ outcome: late ? job.outcome : bill ? 'succeeded' : 'failed', provider_id: bill ? id : '', usage: bill ? usage : null, ...bill && { confirm_usage: true },
    accept_risk: !bill, reason: form.reason.trim(), not_found: false, exit_evidence: '', artifact: '' }, { wrapped: true, draft: [at.form, form] })
  return <details data-testid={'job-settle-' + job.job_id} open={late || open || !!write.waiting || undefined}>
    <summary>{late ? '补上账单' : '核对后了结'}</summary>
    <fieldset disabled={write.shut}>
    {!late && <><p>先到数据库的账户或账单里找这一次。找到了，就填它的编号和费用。找不到，也可以承担风险，再检索一次。</p>
      <label><input type="radio" name={'way-' + job.job_id} data-testid="job-settle-bill" checked={bill} onChange={() => edit({ way: 'bill' })} />账单上有这一笔</label>
      <label><input type="radio" name={'way-' + job.job_id} data-testid="job-settle-risk" checked={way === 'risk'} onChange={() => edit({ way: 'risk' })} />没有找到，放弃等这次的结果</label></>}
    {bill && <>{field('provider_id', '供应方给这次请求的编号')}
      {own && <p className="warning">这是本机给它的编号，不是供应方的。</p>}
      {field('usage', '实际费用', Amount)}</>}
    {way === 'risk' && <label><input type="checkbox" data-testid="job-settle-sure" checked={sure || !!write.waiting} onChange={e => setSure(e.target.checked)} />我知道它可能已经执行，再检索一次可能重复付费。这一笔仍按预留额度计，以后找到账单可以补</label>}
    {!!way && <>{field('reason', '依据')}
      <button className="primary" data-testid="job-settle-send" disabled={!form.reason.trim() || (bill ? !id || own || !(usage! >= 0) : !sure)} onClick={() => void send()}>{bill ? '确认这笔费用' : '承担风险，了结这一次'}</button></>}
    </fieldset>
    <Outcome write={write} again={() => void write.again()} />
  </details>
}

function SettleWork({ job, after }: Props) {
  const { busy, error, run } = useAction(after)
  const [outcome, setOutcome] = useState('')
  const [form, setForm] = useState({ provider_id: '', artifact: '', usage: '', reason: '' })
  const [receipt, setReceipt] = useState(false)
  const [unknown, setUnknown] = useState(false)
  const [risk, setRisk] = useState(false)
  const field = (key: keyof typeof form, label: string, Kind = Field) =>
    <Kind id={'job-settle-' + key} label={label} value={form[key]} set={v => setForm({ ...form, [key]: v })} />
  const script = job.kind === 'run' || job.kind === 'preview'
  const undone = outcome === 'abandoned' || outcome === 'not_found'
  const ended = !!outcome && !undone
  const local = ended && script
  const paid = ended && !script && !!job.accepted
  const artifact = local && job.kind === 'run' ? form.artifact.trim() : ''
  const usage = paid && (form.usage.trim() || form.provider_id.trim()) ? form : undefined
  const billed = usage && whole(usage.usage, 0)! >= 0 && usage.provider_id.trim() === job.accepted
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
      {field('usage', '实际费用，未知则留空', Amount)}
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
        provider_id: usage ? usage.provider_id.trim() : '', usage: usage ? whole(usage.usage, 0) : null,
        ...usage && { confirm_usage: true }, ...undone && unknown && { accept_unknown_cost: true },
        accept_risk: daring && risk, reason: form.reason.trim()
      }))}>写入结果</button>
    <Problem>{error}</Problem>
  </details>
}

// The work has ended and only its cost is open. A cost that was stored but not
// charged yet is sent again as it was.
export function SettleCost({ job, after, study }: Props) {
  const { busy, error, run } = useAction(after)
  const [form, setForm] = useState(() => {
    const old = typeof job.resolution?.usage === 'number' ? job.resolution : undefined
    return { provider_id: old?.provider_id ?? '', usage: old ? String(old.usage) : '', reason: old?.reason ?? '' }
  })
  const about = study ?? job.args?.study
  if (!job.accepted && job.kind === 'library_search') return <SettleSearch job={job} after={after} study={study} late />
  if (job.accepted && job.kind === 'library_search' && about) return <SettleBill job={job} after={after} study={about} was={form} />
  if (!job.accepted) return <p>核心没有执行方的编号，无法核实这笔费用。额度继续按预留占用。</p>
  const field = (key: keyof typeof form, label: string, Kind = Field) =>
    <Kind id={'job-settle-' + key} label={label} value={form[key]} set={v => setForm({ ...form, [key]: v })} />
  const id = form.provider_id.trim()
  const usage = whole(form.usage, 0)
  return <details data-testid={'job-settle-' + job.job_id}>
    <summary>核实实际费用</summary>
    {field('provider_id', '执行方账单上的编号')}
    {id && id !== job.accepted && <p className="warning">核心记下的编号是 {job.accepted}，和账单上的不是同一笔。</p>}
    {field('usage', '实际费用', Amount)}
    {field('reason', '依据')}
    <button className="primary" disabled={busy || id !== job.accepted || !(usage! >= 0) || !form.reason.trim()}
      data-testid="job-settle-send" onClick={() => run(() => write('jobs/' + job.job_id + '/resolve', {
        confirm_usage: true, outcome: job.outcome, provider_id: id, usage, reason: form.reason.trim(),
        not_found: false, exit_evidence: '', artifact: '', accept_risk: false
      }))}>确认这笔费用</button>
    <Problem>{error}</Problem>
  </details>
}

// The same for a search. It is kept until there is an answer, because another amount
// would be another settlement.
function SettleBill({ job, after, study, was }: Props & { study: StudyId; was: { provider_id: string; usage: string; reason: string } }) {
  const at = settling(study, job.job_id), write = useWrite(at, after)
  const [form, edit] = useDraft(at, was)
  const id = form.provider_id.trim(), usage = whole(form.usage, 0)
  const send = () => write.send({ confirm_usage: true, outcome: job.outcome, provider_id: id, usage, reason: form.reason.trim(),
    not_found: false, exit_evidence: '', artifact: '', accept_risk: false }, { wrapped: true, draft: [at.form, form] })
  return <details data-testid={'job-settle-' + job.job_id} open={!!write.waiting || undefined}>
    <summary>核实实际费用</summary>
    <fieldset disabled={write.shut}>
      <Field id="job-settle-provider_id" label="执行方账单上的编号" value={form.provider_id} set={provider_id => edit({ provider_id })} />
      {id && id !== job.accepted && <p className="warning">核心记下的编号是 {job.accepted}，和账单上的不是同一笔。</p>}
      <Amount id="job-settle-usage" label="实际费用" value={form.usage} set={usage => edit({ usage })} />
      <Field id="job-settle-reason" label="依据" value={form.reason} set={reason => edit({ reason })} />
      <button className="primary" data-testid="job-settle-send" disabled={id !== job.accepted || !(usage! >= 0) || !form.reason.trim()} onClick={() => void send()}>确认这笔费用</button>
    </fieldset>
    <Outcome write={write} again={() => void write.again()} />
  </details>
}
