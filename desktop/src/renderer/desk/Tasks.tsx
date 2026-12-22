import { useState } from 'react'
import { api } from '../../api'
import { jobMark, outcomes, running, taskMark, unfinished, type Job, type Place, type Task } from '../../desk'
import { Chip, Choice, Field, lines, Problem } from './parts'
import { decide, move, write } from './requests'
import { Changed } from './Changed'
import type { Lead } from './Drafts'
import { useAction, useSaved } from './useDesk'
import { Raw, short } from '../words'
import { plain } from './words'

const layers: Record<string, [name: string, missing: string]> = {
  plan: ['方案', '还没有登记方案'], command: ['命令', '还没有发出预览或运行'],
  execution: ['执行收据', '没有收据，不能当作已经运行'], artifacts: ['运行产物', '没有通过核验的产物'],
  review: ['内容复核', '还没有完成复核'], adoption: ['研究者采纳', '你还没有采纳']
}
type After = () => Promise<unknown>

const conclusions = { agree: '同意', disagree: '不同意', unsure: '无法判断' }

export function JobCard({ job, channels, after }: { job: Job; channels: string[]; after: After }) {
  const [mark, text] = jobMark(job)
  const { busy, error, run } = useAction(after)
  const [reason, setReason] = useState('')
  const [dissent, setDissent] = useState(false)
  const [amount, setAmount] = useState('')
  const [peer, setPeer] = useState('')
  const at = 'jobs/' + job.job_id
  const held = job.waiting === 'paused'
  // A review that a risk stopped is not reviewed again. A reason that was
  // stored before the price was known is the one that counts.
  const review = !!job.risk?.review_of
  const why = job.risk?.approval || reason.trim()
  const doubted = !!job.verdict && job.verdict.conclusion !== 'agree'
  return <article data-testid={'job-' + job.job_id}>
    <p><b title={job.tool ?? job.kind}>{plain(job.tool ?? job.kind)}</b> <Chip id={'job-state-' + job.job_id} mark={mark}>{text}</Chip></p>
    <small>{job.job_id}{job.note && ' · ' + job.note}</small>
    {job.receipt?.run && <p>运行 · {job.receipt.run}</p>}
    {job.cost_state === 'unknown' && <p className="warning">费用未知，额度仍被占用</p>}
    {!!job.cost && <p>费用 · {job.cost}</p>}
    {running(job) && <div>
      {job.pausable && <button data-testid={'job-hold-' + job.job_id} disabled={busy || job.stop_requested}
        onClick={() => run(() => write(at + (held ? '/resume' : '/pause')))}>{held ? '继续' : '暂停'}</button>}
      <button data-testid={'job-stop-' + job.job_id} disabled={busy || job.stop_requested}
        onClick={() => run(() => write(at + '/stop'))}>停止</button>
      {!job.pausable && <small>已送出的外部工作不支持暂停。停止只是请求，是否生效以回执为准。</small>}
    </div>}
    {job.waiting === 'budget_confirm' && <div data-testid={'job-cost-' + job.job_id}>
      <Field id={'job-amount-' + job.job_id} label="这项工作没有已知价格。愿意接受的最高费用" type="number" min={1}
        value={amount} set={setAmount} />
      <button className="primary" disabled={busy || !(Number(amount) > 0)} data-testid={'job-accept-' + job.job_id}
        onClick={() => run(() => decide('budget/confirm', { job_id: job.job_id, amount: Number(amount) }))}>接受这次费用</button>
    </div>}
    {job.exec === 'registered' && held && <div data-testid={'job-risk-' + job.job_id}>
      <h3>风险暂停</h3>
      {job.risk && <>
        <p>证据 · {job.risk.evidence}</p><p>原计划 · {job.risk.plan}</p><p>替代做法 · {job.risk.alternative}</p>
        <p>独立复核 · {job.risk.review_status}</p>
        {review ? <p>这项工作本身就是对 {job.risk.review_of} 的独立复核，由你决定是否发出。</p>
          : job.verdict ? <p data-testid={'job-verdict-' + job.job_id}>{conclusions[job.verdict.conclusion]} · {job.verdict.reason}</p> : <>
          <p>批准前要由另一个底层模型独立复核。复核按策略和额度计费。</p>
          <Choice id={'job-peer-' + job.job_id} label="请谁复核" empty="请选择" value={peer} set={setPeer}
            options={Object.fromEntries(channels.map(id => [id, id]))} />
          <button data-testid={'job-review-' + job.job_id} disabled={busy || !peer}
            onClick={() => run(() => write(at + '/review', { channel: peer }))}>请求独立复核</button>
        </>}
        {doubted && <label><input type="checkbox" checked={dissent} data-testid={'job-dissent-' + job.job_id}
          onChange={e => setDissent(e.target.checked)} />我已看过复核中的不同意见</label>}
      </>}
      {job.risk?.approval ? <p data-testid={'job-approval-' + job.job_id}>已保存的批准理由 · {job.risk.approval}</p>
        : <Field id={'job-reason-' + job.job_id} label="继续的理由" area value={reason} set={setReason} />}
      <button className="primary" disabled={busy || !why || !review && !job.verdict || doubted && !dissent}
        data-testid={'job-approve-' + job.job_id}
        onClick={() => run(() => decide(at + '/resume', { reason: why, dissent_seen: dissent }))}>批准继续</button>
      <button disabled={busy} onClick={() => run(() => write(at + '/stop'))}>不继续</button>
    </div>}
    {job.exec === 'unverified' && <Settle job={job} after={after} />}
    <Problem>{error}</Problem>
  </article>
}

// Nobody knows what became of this work, so the core will not send it again.
function Settle({ job, after }: { job: Job; after: After }) {
  const { busy, error, run } = useAction(after)
  const [outcome, setOutcome] = useState('')
  const [proof, setProof] = useState({ provider_id: '', artifact: '', exit_evidence: '', usage: '', reason: '' })
  const [unknown, setUnknown] = useState(false)
  const [risk, setRisk] = useState(false)
  const field = (key: keyof typeof proof, label: string, type?: string) =>
    <Field id={'job-settle-' + key} label={label} type={type} value={proof[key]} set={v => setProof({ ...proof, [key]: v })} />
  const usage = proof.usage.trim() ? Number(proof.usage) : null
  return <details data-testid={'job-settle-' + job.job_id}>
    <summary>核对后写明结果</summary>
    <p>核心不会自动重发这项工作。先到执行方核对，再写结果。</p>
    <Choice id="job-settle-outcome" label="核对结果" empty="请选择" value={outcome} set={setOutcome}
      options={{ succeeded: '已完成', failed: '失败', stopped: '已停止', not_found: '执行方查无此工作' }} />
    {field('provider_id', '执行方的编号')}
    {field('artifact', '产物')}
    {field('exit_evidence', '结束的证据')}
    {field('usage', '实际费用，未知则留空', 'number')}
    {usage === null && <label><input type="checkbox" checked={unknown} data-testid="job-settle-unknown"
      onChange={e => setUnknown(e.target.checked)} />接受费用未知，按预留额度计</label>}
    <label><input type="checkbox" checked={risk} data-testid="job-settle-risk"
      onChange={e => setRisk(e.target.checked)} />我知道它可能仍有效果，接受这个风险</label>
    {field('reason', '依据')}
    <button className="primary" disabled={busy || !outcome || !proof.reason.trim()} data-testid="job-settle-send"
      onClick={() => run(() => write('jobs/' + job.job_id + '/resolve', {
        outcome: outcome === 'not_found' ? 'failed' : outcome, not_found: outcome === 'not_found',
        exit_evidence: proof.exit_evidence, artifact: proof.artifact, provider_id: proof.provider_id,
        usage, ...usage !== null && { confirm_usage: true }, ...usage === null && unknown && { accept_unknown_cost: true },
        accept_risk: risk, reason: proof.reason.trim()
      }))}>写入结果</button>
    <Problem>{error}</Problem>
  </details>
}

// What left the machine, word for word.
function Sent({ id }: { id: string }) {
  const [text, setText] = useState<string | null>()
  const { busy, error, run } = useAction()
  return <>
    <button data-testid={'egress-open-' + id} disabled={busy} onClick={() => text === undefined ? run(async () => {
      setText((await api<{ content: string | null }>('egress/' + encodeURIComponent(id))).content)
    }) : setText(undefined)}>{text === undefined ? '查看外发内容' : '收起外发内容'}</button>
    {text !== undefined && <blockquote className="sent" data-testid={'egress-' + id}>{text ?? '内容已不在本机'}</blockquote>}
    <Problem>{error}</Problem>
  </>
}

function HandBack({ task, by, after }: { task: Task; by: string; after: After }) {
  const { busy, error, run } = useAction(after)
  const [form, setForm] = useState({ changes: '', exceptions: '', open: '', next: '' })
  const names = { changes: '我改了什么', exceptions: '要保留的例外', open: '没解决的问题', next: '接下来可以做的' }
  return <details data-testid="task-handback">
    <summary>交还任务</summary>
    <p>每行一条。换通道继续时，新任务只收到交接内容和这几条。</p>
    <small>写了单条评论的编号或原句，只准看汇总的通道就收不到这些决定。请用产品月和运行编号来说明。</small>
    {(Object.keys(names) as (keyof typeof names)[]).map(key =>
      <Field key={key} id={'task-handback-' + key} label={names[key]} area value={form[key]}
        set={v => setForm({ ...form, [key]: v })} />)}
    <button className="primary" disabled={busy || !by.trim()} data-testid="task-handback-send"
      onClick={() => run(() => write('tasks/' + task.task.task_id + '/handback', {
        takeover_id: task.takeover!.takeover_id, by: by.trim(),
        changes: lines(form.changes), exceptions: lines(form.exceptions), open: lines(form.open), next: lines(form.next)
      }))}>交还并解除接管</button>
    <Problem>{error}</Problem>
  </details>
}

function MoveOn({ task, channels, by, enter }: { task: Task; channels: string[]; by: string; enter: (task: string) => Promise<unknown> }) {
  const { busy, error, run } = useAction()
  const [to, setTo] = useState('')
  const [turns, setTurns] = useState('8')
  const spec = task.agent!.spec
  const f = spec.fields
  return <details data-testid="task-move">
    <summary>换通道继续</summary>
    <p>新任务只收到交接内容，看不到原对话。原任务已撤销的动作不会恢复。</p>
    <Choice id="task-move-channel" label="通道" empty="请选择" value={to} set={setTo}
      options={Object.fromEntries(channels.filter(id => id !== task.task.channel).map(id => [id, id]))} />
    <Field id="task-move-turns" label="最多回合" type="number" min={1} value={turns} set={setTurns} />
    <button className="primary" data-testid="task-move-send" disabled={busy || !to || !by.trim() || !(Number(turns) > 0)}
      onClick={() => run(async () => enter((await move<{ task_id: string }>({ continues_from: task.task.task_id, channel: to, study: task.task.study,
        base_run: spec.base_run, fields: { key: f.Key, account: f.Account, text: f.Text, label: f.Label,
          relations: f.Relations ?? [] }, selection: task.task.selection,
        goal: task.task.goal, by: by.trim(), limits: { turns: Number(turns) } })).task_id))}>交接给新任务</button>
    <Problem>{error}</Problem>
  </details>
}

export function TaskCard({ task, place, channels, after, lead, enter }: {
  task: Task; place: Place; channels: string[]; after: After; lead: Lead; enter: (task: string) => Promise<unknown>
}) {
  const id = task.task.task_id
  const [mark, text] = taskMark(task)
  const { busy, error, run } = useAction(after)
  const [by, setBy] = useSaved('by', '')
  const [say, setSay] = useState('')
  const [note, setNote] = useState<string[]>([])
  const agent = task.agent
  const at = 'tasks/' + id
  const asked = agent && task.state.waiting === 'authorization'
    ? task.jobs.find(j => j.job_id === task.state.job_id)?.proposal : undefined
  const sample = agent?.spec.kind === 'capability'
  // Only a task of a model ends with a run. The others hand something over.
  const done = agent ? '有一个通过核验的运行，等你决定是否采纳'
    : task.delegation?.provider === 'yuki' ? '对方的执行回执和产物已核对，本机没有产生运行' : '助手已交回，本机还没有运行过'
  const over = !!agent?.stopped || ['completed', 'limit'].includes(task.state.state) || sample && !task.jobs.some(running)
  const act = (path: string, body?: object) => run(async () => {
    const reply = await write<{ running?: { job_id: string; reason: string }[] }>(at + path, body)
    setNote((reply.running ?? []).map(r => r.job_id + ' · ' + r.reason))
  })
  return <section className="derive" data-testid={'task-' + id}>
    <h2>{task.task.goal || id}</h2>
    <p><Chip id={'task-state-' + id} mark={mark}>{text}</Chip>{task.state.state === 'completed' ? ' ' + done : task.state.detail && ' ' + task.state.detail}</p>
    <small>{task.task.channel} · 研究 {task.task.study} · 发起 {task.task.by}
      {task.task.continues_from && ' · 接续 ' + task.task.continues_from} · {id}</small>
    {agent && <p data-testid="task-usage">已用费用 {agent.usage.settled} · 预留 {agent.usage.held} · 未结清 {agent.usage.unverified}
      {' · 回合 ' + agent.turns.length + ' / ' + agent.spec.limits.turns}</p>}
    {unfinished([task], []).length > 0 && <p>{task.background ? '策略允许关窗后继续' : '关窗前需要决定去留'}</p>}
    {asked && !task.takeover && <div className="warning" data-testid="task-asks">
      <p>助手想正式运行一个方案。先核对它改了什么，授权后再让任务继续。</p>
      <button data-testid="task-authorize" onClick={() => lead(agent!.spec.base_run, asked)}>去看方案并授权</button>
      <button className="primary" data-testid="task-go-on" disabled={busy} onClick={() => act('/resume')}>已授权，继续</button>
    </div>}
    <div>
      {!task.takeover && !over && <>
        {agent && (task.paused || task.state.state === 'halted' || task.state.state === 'error'
          ? <button data-testid="task-resume" disabled={busy} onClick={() => act('/resume')}>恢复</button>
          : <button data-testid="task-pause" disabled={busy} onClick={() => act('/pause')}>暂停</button>)}
        <button data-testid="task-stop" disabled={busy} onClick={() => act('/stop')}>停止</button>
      </>}
      {!task.takeover && <button className={over ? undefined : 'primary'} data-testid="task-takeover" disabled={busy || !by.trim()}
        onClick={() => act('/takeover', { by: by.trim() })}>接管</button>}
    </div>
    <Field id="task-by" label="研究者" value={by} set={setBy} />
    {note.map(n => <p key={n} className="warning">{n}</p>)}
    <Problem>{error}</Problem>
    {task.takeover && <div data-testid="task-takeover-state">
      <p>{task.takeover.by} 于 {task.takeover.at} 接管。范围内不再派出新工作，其他分支照常。</p>
      {task.takeover.jobs.length > 0 && <p>接管时已向 {task.takeover.jobs.length} 项工作发出停止，结果以各自回执为准。</p>}
      <HandBack task={task} by={by} after={after} />
    </div>}
    {agent && !over && <div>
      <Field id="task-input" label="补充说明" area value={say} set={setSay} />
      <button data-testid="task-input-send" disabled={busy || !say.trim() || !!task.takeover}
        onClick={() => run(async () => {
          const text = say.trim()
          await write(at + '/inputs', { text })
          setSay(old => old.trim() === text ? '' : old) // what was written meanwhile stays
        })}>送给助手</button>
    </div>}
    {agent && <>
      <h3>证据</h3>
      {agent.evidence.map(l => <p key={l.name} data-testid={'task-layer-' + l.name} data-state={l.state}>
        {layers[l.name]?.[0] ?? l.name} · {l.state === 'present' ? l.evidence.length ? l.evidence.map(e => <span key={e} className="chip" title={e}>{short(e.split(' ')[0])}</span>) : '有'
          : layers[l.name]?.[1] ?? l.missing}</p>)}
      <Raw lines={agent.evidence.flatMap(l => l.evidence)} />
      <h3>回合</h3>
      {agent.turns.map(t => <details key={t.job_id} data-testid={'task-turn-' + t.n} open={t === agent.turns.findLast(x => x.text) || undefined}>
        <summary>第 {t.n} 回合 · {t.outcome ? outcomes[t.outcome] ?? t.outcome : t.exec === 'unverified' ? '待核实' : t.exec === 'registered' ? '还没有送出' : '进行中'}{t.model_reported && ' · ' + t.model_reported}</summary>
        {t.model_reported && t.model_requested !== t.model_reported &&
          <p className="warning">请求 {t.model_requested}，实际返回 {t.model_reported}</p>}
        {t.text && <><small>助手的说法，未经核验</small><blockquote data-testid={'task-said-' + t.n}>{t.text}</blockquote></>}
        {(t.calls ?? []).map(c => <p key={c.call_id}>{plain(c.tool)} · {plain(c.outcome)}{c.reason && ' · ' + c.reason}{c.run && ' · ' + c.run}</p>)}
        {t.egress_id && <Sent id={t.egress_id} />}
      </details>)}
      {agent.handoff && <details data-testid="task-handoff"><summary>交接内容</summary>
        <p>来自 {agent.handoff.from_task}</p>
        {([['分歧', agent.handoff.disagreements], ['缺口', agent.handoff.gaps], ['禁止', agent.handoff.forbidden],
          ['待核实', agent.handoff.unverified ?? []]] as const).map(([name, list]) =>
          list?.length ? <p key={name}>{name} · {list.join('；')}</p> : null)}
        {agent.handoff.returned?.some(r => r.withheld) && <p className="warning">有交还决定因外发限制没有送出，只告知其存在</p>}
      </details>}
      <MoveOn task={task} channels={channels} by={by} enter={enter} />
    </>}
    {task.delegation && <Delegated task={task} place={place} lead={lead} />}
    <h3>工作</h3>
    {task.jobs.length ? task.jobs.map(j => <JobCard key={j.job_id} job={j} channels={channels} after={after} />) : <p>还没有工作</p>}
  </section>
}

function Delegated({ task, place, lead }: { task: Task; place: Place; lead: Lead }) {
  const d = task.delegation!
  const seen = d.observation
  return <div data-testid="task-delegation">
    <p>{d.provider === 'yuki' ? 'Yuki 委派' : '编程助手'}{d.trial && ' · 样例'}{!d.confirmed && ' · 未确认外发'}</p>
    {d.provider === 'yuki' && d.confirmed && task.jobs.some(j => running(j) && !j.accepted) &&
      <p className="warning" role="alert" data-testid="task-unanswered">请求已送出，还不知道对方是否接下。正在用原请求核对，请不要另派一份</p>}
    {d.leftover && task.state.state === 'completed' && <p className="warning" role="alert" data-testid="task-leftover">{d.leftover}</p>}
    {seen && <p>执行 {plain(seen.execution)} · 产物 {plain(seen.artifacts)}{seen.outcome && ' · 结论 ' + plain(seen.outcome)}
      {!!seen.reasons?.length && ' · ' + seen.reasons.map(plain).join('；')}</p>}
    {seen?.works?.map(w => <p key={w.work_id} data-testid={'yuki-work-' + w.work_id}>工作 {w.work_id} · {plain(w.state)} · 版本 {w.revision}{w.active && ' · 仍在执行'}</p>)}
    {d.cancellations?.map(c => <p key={c.work_id}>取消 {c.work_id} · {plain(c.state)}</p>)}
    {d.result && <>
      <p>代码变更 · {d.result.code_change || '未接收'}</p>
      {d.result.changes?.map(c => <p key={c.path}>{c.op} {c.path} · {c.kind}</p>)}
      {d.result.reasons?.map((r, i) => <p key={i} title={r.code} className="warning">{[plain(r.code), r.path, r.detail].filter(Boolean).join(' · ')}</p>)}
      {d.result.code_change && <Changed key={d.result.code_change} id={d.result.code_change} task={task} place={place} lead={lead} />}
    </>}
  </div>
}
