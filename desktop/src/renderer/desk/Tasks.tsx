import { useRef, useState } from 'react'
import { api } from '../../api'
import type { Adoption } from '../../branch'
import { byHand, decided, ending, jobMark, outcomes, running, sample, taskMark, unfinished, whole, type Channel, type Decided, type Job, type Place, type Task } from '../../desk'
import { Amount, Chip, Choice, Field, kindOf, Problem } from './parts'
import { decide, move, write } from './requests'
import { Changed } from './Changed'
import type { Lead } from './Drafts'
import { Settle, SettleCost } from './Settle'
import { HandedBack, TakenOver, type Handed } from './Takeover'
import { useAction, useSaved } from './useDesk'
import { Raw, short } from '../words'
import { plain } from './words'

const layers: Record<string, [name: string, missing: string]> = {
  plan: ['方案', '还没有登记方案'], command: ['命令', '还没有发出预览或运行'],
  execution: ['执行收据', '没有收据，不能当作已经运行'], artifacts: ['运行产物', '没有通过核验的产物'],
  review: ['内容复核', '还没有完成复核']
}
const verdict: Record<Decided, string> = { present: '已采纳', undetermined: '采纳未定，等待裁决', missing: '你还没有采纳', unread: '没有读到采纳记录' }
type After = () => Promise<unknown>

const conclusions = { agree: '同意', disagree: '不同意', unsure: '无法判断' }

// What a database asks now. A price that the core did not name properly is none, not
// a search for free.
function priceOf(job: Job) {
  const price = job.price !== undefined ? job.price : job.args?.price
  return Number.isSafeInteger(price) && price! >= 0 ? price! : undefined
}

// A database names its price, and only that can be accepted, as the latest reading
// has it. fresh counts the readings that went well and is missing if the latest did
// not. After a refusal it takes another one.
function SearchCost({ job, fresh, after }: { job: Job; fresh?: number; after: After }) {
  const { busy, error, run } = useAction()
  const [refused, setRefused] = useState(-1)
  const price = fresh !== undefined && fresh > refused ? priceOf(job) : undefined
  const accept = (amount: number) => run(async () => {
    try { await decide('budget/confirm', { job_id: job.job_id, amount }) } catch (e) {
      setRefused(fresh!)
      throw e
    } finally { await after().catch(() => undefined) } // the desk says that it is out of date
  })
  return <div data-testid={'job-cost-' + job.job_id}>
    {price === undefined ? <>
      <p className="warning">没有读到数据库现在的报价，所以还不能确认。检索只能按数据库的报价确认，不能自己填一个数。</p>
      <button disabled={busy} data-testid={'job-price-' + job.job_id} onClick={() => run(after)}>重新读取报价</button>
    </> : <>
      {job.price !== undefined && <p className="warning">数据库改过报价。之前的确认不算数，请按现在的价格再决定。</p>}
      <p>{job.args?.library} · {price ? '每次请求的费用 · ' + price : '这次免费，不占用额度'}</p>
      <button key={price} className="primary" disabled={busy} data-testid={'job-accept-' + job.job_id} onClick={() => accept(price)}>
        {price ? '接受费用 ' + price : '确认免费检索'}</button>
      <small>确认只接受价格，还没有送出检索。{!job.parent && '确认后请再发起一次同样的检索。'}</small>
    </>}
    <Problem>{error}</Problem>
  </div>
}

export function JobCard({ job, channels, fresh, after }: { job: Job; channels: Channel[]; fresh?: number; after: After }) {
  const [mark, text] = jobMark(job)
  const { busy, error, run } = useAction(after)
  const [reason, setReason] = useState('')
  const [read, setRead] = useState('')
  const [amount, setAmount] = useState('')
  const cost = whole(amount)
  const [asked, setPeer] = useState('')
  const peer = channels.find(c => c.id === asked)
  const at = 'jobs/' + job.job_id
  const held = job.waiting === 'paused'
  // A review that a risk stopped is not reviewed again. A reason that was
  // stored before the price was known is the one that counts.
  const review = !!job.risk?.review_of
  const why = job.risk?.approval || reason.trim()
  // The tick is for the opinion that was on screen when it was set.
  const opinion = JSON.stringify(job.verdict)
  const dissent = read === opinion
  const doubted = !!job.verdict && job.verdict.conclusion !== 'agree'
  return <article data-testid={'job-' + job.job_id}>
    <p><b title={job.tool ?? job.kind}>{plain(job.tool ?? job.kind)}</b> <Chip id={'job-state-' + job.job_id} mark={mark}>{text}</Chip></p>
    <small>{job.job_id}{job.note && ' · ' + job.note}</small>
    {job.receipt?.run && <p>运行 · {job.receipt.run}</p>}
    {byHand(job) && <p>人工核实，没有回执 · {job.resolution!.reason}</p>}
    {job.cost_state === 'unknown' && <p className="warning">费用未知，额度仍被占用</p>}
    {!!job.cost && <p>费用 · {job.cost}</p>}
    {running(job) && <div>
      {job.pausable && <button data-testid={'job-hold-' + job.job_id} disabled={busy || job.stop_requested}
        onClick={() => run(() => write(at + (held ? '/resume' : '/pause')))}>{held ? '继续' : '暂停'}</button>}
      <button data-testid={'job-stop-' + job.job_id} disabled={busy || job.stop_requested}
        onClick={() => run(() => write(at + '/stop'))}>停止</button>
      {!job.pausable && <small>已送出的外部工作不支持暂停。停止只是请求，是否生效以回执为准。</small>}
    </div>}
    {job.waiting === 'budget_confirm' && job.kind === 'library_search' && <SearchCost job={job} fresh={fresh} after={after} />}
    {job.waiting === 'budget_confirm' && job.kind !== 'library_search' && <div data-testid={'job-cost-' + job.job_id}>
      <Amount id={'job-amount-' + job.job_id} label="这项工作没有已知价格。愿意接受的最高费用"
        value={amount} set={setAmount} />
      <button className="primary" disabled={busy || !cost} data-testid={'job-accept-' + job.job_id}
        onClick={() => run(() => decide('budget/confirm', { job_id: job.job_id, amount: cost }))}>接受这次费用</button>
    </div>}
    {job.exec === 'registered' && held && <div data-testid={'job-risk-' + job.job_id}>
      <h3>风险暂停</h3>
      {job.risk && <>
        <p>证据 · {job.risk.evidence}</p><p>原计划 · {job.risk.plan}</p><p>替代做法 · {job.risk.alternative}</p>
        <p>独立复核 · {job.risk.review_status}</p>
        {review ? <p>这项工作本身就是对 {job.risk.review_of} 的独立复核，由你决定是否发出。</p>
          : job.verdict ? <p data-testid={'job-verdict-' + job.job_id}>{conclusions[job.verdict.conclusion]} · {job.verdict.reason}</p> : <>
          <p>批准前要由另一个底层模型独立复核。复核按策略和额度计费。</p>
          <Choice id={'job-peer-' + job.job_id} label="请谁复核" empty="请选择" value={peer?.id ?? ''} set={setPeer}
            options={Object.fromEntries(channels.map(c => [c.id, c.id]))} />
          <button data-testid={'job-review-' + job.job_id} disabled={busy || !peer}
            onClick={() => run(() => write(at + '/review', { channel: peer!.id }, peer!.access?.executor))}>请求独立复核</button>
        </>}
        {doubted && <label><input type="checkbox" checked={dissent} data-testid={'job-dissent-' + job.job_id}
          onChange={e => setRead(e.target.checked ? opinion : '')} />我已看过复核中的不同意见</label>}
      </>}
      {job.risk?.approval ? <p data-testid={'job-approval-' + job.job_id}>已保存的批准理由 · {job.risk.approval}</p>
        : <Field id={'job-reason-' + job.job_id} label="继续的理由" area value={reason} set={setReason} />}
      <button className="primary" disabled={busy || !why || !review && !job.verdict || doubted && !dissent}
        data-testid={'job-approve-' + job.job_id}
        onClick={() => run(() => decide(at + '/resume', { reason: why, dissent_seen: dissent }))}>批准继续</button>
      <button disabled={busy} onClick={() => run(() => write(at + '/stop'))}>不继续</button>
    </div>}
    {job.exec === 'unverified' && <Settle job={job} after={after} />}
    {job.exec === 'exited' && job.cost_state === 'unknown' && job.kind !== 'run' && job.kind !== 'preview' && <SettleCost job={job} after={after} />}
    <Problem>{error}</Problem>
  </article>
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

function MoveOn({ task, channels, by, enter }: { task: Task; channels: Channel[]; by: string; enter: (task: string) => Promise<unknown> }) {
  const { busy, error, run } = useAction()
  const [picked, setTo] = useState('')
  const to = channels.find(c => c.id === picked)
  const [typed, setTurns] = useState('8')
  const turns = whole(typed)
  const spec = task.agent!.spec
  const f = spec.fields
  return <details data-testid="task-move">
    <summary>换通道继续</summary>
    <p>新任务只收到交接内容，看不到原对话。原任务已撤销的动作不会恢复。</p>
    <Choice id="task-move-channel" label="通道" empty="请选择" value={to?.id ?? ''} set={setTo}
      options={Object.fromEntries(channels.filter(c => c.id !== task.task.channel).map(c => [c.id, c.id]))} />
    <Amount id="task-move-turns" label="最多回合" value={typed} set={setTurns} />
    <button className="primary" data-testid="task-move-send" disabled={busy || !to || !by.trim() || !turns}
      onClick={() => run(async () => enter((await move<{ task_id: string }>({ continues_from: task.task.task_id, channel: to!.id, study: task.task.study,
        base_run: spec.base_run, fields: { key: f.Key, account: f.Account, text: f.Text, label: f.Label,
          relations: f.Relations ?? [] }, selection: task.task.selection,
        goal: task.task.goal, by: by.trim(), limits: { turns } }, to!.access?.executor)).task_id))}>交接给新任务</button>
    <Problem>{error}</Problem>
  </details>
}

export function TaskCard({ task, adoptions, place, channels, fresh, after, lead, enter }: {
  task: Task; adoptions?: Adoption[]; place: Place; channels: Channel[]; fresh?: number; after: After; lead: Lead; enter: (task: string) => Promise<unknown>
}) {
  const id = task.task.task_id
  const [mark, text] = taskMark(task)
  const { busy, error, run } = useAction(after)
  const [by, setBy] = useSaved('by', '')
  const [say, setSay] = useState('')
  const [note, setNote] = useState<string[]>([])
  const [handed, setHanded] = useState<Handed>()
  // What was handed back belongs to one takeover, and a later one replaces it.
  const taken = useRef('')
  if (task.takeover) taken.current = task.takeover.takeover_id
  const agent = task.agent
  const at = 'tasks/' + id
  const left = unfinished([task], [])
  // The core tells about adoptions when the task is read, which can be before
  // the latest decision. So that layer is made from the records.
  const kept = agent && decided(agent, adoptions)
  const layersOf = agent?.evidence.filter(l => l.name !== 'adoption') ?? []
  const asked = agent && task.state.waiting === 'authorization'
    ? task.jobs.find(j => j.job_id === task.state.job_id)?.proposal : undefined
  const over = !!agent?.stopped || ['completed', 'limit'].includes(task.state.state) || sample(task) && !task.jobs.some(running)
  const act = (path: string, body?: object) => run(async () => {
    const reply = await write<{ running?: { job_id: string; reason: string }[] }>(at + path, body)
    setNote((reply.running ?? []).map(r => r.job_id + ' · ' + r.reason))
  })
  return <section className="derive" data-testid={'task-' + id}>
    <h2>{task.task.goal || id}</h2>
    <p><Chip id={'task-state-' + id} mark={mark}>{text}</Chip>{task.state.state === 'completed' ? ' ' + ending(task, adoptions) : task.state.detail && ' ' + task.state.detail}</p>
    <small>{task.task.channel} · {task.task.study && <>研究 {task.task.study}（{kindOf(task.task.synthetic)}） · </>}发起 {task.task.by}
      {task.task.continues_from && ' · 接续 ' + task.task.continues_from} · {id}</small>
    {agent && <p data-testid="task-usage">已用费用 {agent.usage.settled} · 预留 {agent.usage.held} · 未结清 {agent.usage.unverified}
      {' · 回合 ' + agent.turns.length + ' / ' + agent.spec.limits.turns}</p>}
    {left.length > 0 && <p>{left.every(w => w.background) ? '策略允许关窗后继续' : '关窗前需要决定去留'}</p>}
    {asked && !task.takeover && <div className="warning" data-testid="task-asks">
      <p>助手想正式运行一个方案。先核对它改了什么，授权后再让任务继续。</p>
      <button data-testid="task-authorize" onClick={() => lead(agent!.spec.base_run, asked)}>去看方案并授权</button>
      <button className="primary" data-testid="task-go-on" disabled={busy} onClick={() => act('/resume')}>已授权，继续</button>
    </div>}
    <div>
      {!task.takeover && !over && (agent || task.delegation) && <>
        {agent && !sample(task) && (task.paused || ['halted', 'error', 'idle'].includes(task.state.state) // nobody advances it after the core was gone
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
    {task.takeover ? <TakenOver key={taken.current} task={task} by={by} after={after} handed={setHanded} />
      : handed?.takeover === taken.current && <HandedBack {...handed} />}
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
      {layersOf.map(l => <p key={l.name} data-testid={'task-layer-' + l.name} data-state={l.state}>
        {layers[l.name]?.[0] ?? l.name} · {l.state === 'present' ? l.evidence.length ? l.evidence.map(e => <span key={e} className="chip" title={e}>{short(e.split(' ')[0])}</span>) : '有'
          : layers[l.name]?.[1] ?? l.missing}</p>)}
      <p data-testid="task-layer-adoption" data-state={kept!.state}>研究者采纳 · {verdict[kept!.state]}
        {kept!.runs.map(r => <small key={r.run} title={r.run}>
          {' · 运行 ' + short(r.run) + ' '}{{ ...verdict, undetermined: '采纳未定', missing: '还没有采纳' }[r.state]}</small>)}</p>
      <Raw lines={layersOf.flatMap(l => l.evidence)} />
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
    {task.jobs.length ? task.jobs.map(j => <JobCard key={j.job_id} job={j} channels={channels} fresh={fresh} after={after} />) : <p>还没有工作</p>}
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
