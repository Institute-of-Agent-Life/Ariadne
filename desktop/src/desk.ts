import { decision, type Adoption } from './branch'
import type { StudyId } from './research'

// What the core reports about delegated work. The renderer shows it and never
// derives a permission from it.
export type Exec = 'registered' | 'reserved' | 'intent' | 'started' | 'exited' | 'abandoned' | 'unverified'
export interface Job {
  job_id: string; request_id: string; task_id: string; parent?: string; kind: string; tool?: string; executor: string
  exec: Exec; outcome: string; waiting: string | null; stop_requested: boolean
  cost_state: string; cost: number; note?: string; accepted?: string
  proposal?: string; content_sha256?: string; code_change?: string; context_id?: string
  receipt?: { run?: string; run_sha256?: string; reason?: string; ended_at?: string }
  // A search costs what the database asks. price is there once that changed since.
  args?: { study?: { id: string; synthetic: boolean }; library?: string; price?: number | null }; price?: number | null
  // What the researcher found out about work that the core lost track of.
  resolution?: { outcome: string; reason: string; provider_id?: string; usage?: number | null; not_found?: boolean; accept_risk?: boolean }
  pausable: boolean; background: boolean
  risk: { reason: string; evidence: string; review_status: string; plan: string; alternative: string; approved: boolean; review_of?: string; approval?: string } | null
  verdict?: { conclusion: 'agree' | 'disagree' | 'unsure'; reason: string } | null
}
export interface Layer { name: string; state: 'present' | 'missing'; evidence: string[]; missing?: string }
export interface Task {
  // synthetic is missing from tasks that are older than the question.
  task: { task_id: string; study: string; synthetic?: boolean; branch: string; selection: string; goal: string; channel: string; by: string
    continues_from?: string }
  agent: {
    // The columns keep the names of the core here.
    spec: { kind: 'task' | 'capability'; request_id?: string; base_run: string; fields: { Key: string; Account: string; Text: string; Label: string; Relations: string[] | null }
      limits: { turns: number; cost?: number } }
    stopped: boolean
    turns: { n: number; job_id: string; exec: Exec; outcome: string; cost_state: string; cost: number; egress_id: string
      model_requested?: string; model_reported?: string; text?: string
      calls: { call_id: string; tool: string; outcome: string; reason?: string; job_id: string; run?: string }[] }[]
    inputs: { input_id: string }[]
    evidence: Layer[]
    usage: { settled: number; held: number; unverified: number }
    handoff?: { from_task: string; last_step?: string; facts: { job_id: string; kind: string; run?: string }[]
      disagreements: string[]; gaps: string[]; unverified?: string[]; forbidden: string[]
      returned?: { takeover_id: string; withheld?: boolean }[] }
  } | null
  delegation: {
    provider: string; base_run: string; work_id: string; trial: boolean; confirmed: boolean
    result: { code_change: string; changes: { path: string; op: string; kind: string }[] | null
      reasons: { code: string; path?: string; detail?: string }[] | null; exit: { code?: number } } | null
    observation: { execution: string; artifacts: string; outcome?: string; works: { work_id: string; state: string; revision: number; active: boolean }[]
      reasons?: string[] } | null
    cancellations: { work_id: string; state: string }[]
    leftover: string
  } | null
  state: { state: string; waiting?: string; detail?: string; job_id?: string }
  paused: boolean; background: boolean
  takeover: Takeover | null
  jobs: Job[]
}
export interface CodeChange {
  id: string; sha256: string; change: { files: { path: string; op: string }[]; diff: string }
}
export interface Takeover { takeover_id: string; by: string; at: string; jobs: string[]; branch: string; selection: string }
export interface Item { passed: boolean; at?: string; version?: string; command?: string; request_id?: string; detail?: string; without: string }
export const steps = { found: '发现程序或端点', handshake: '握手', authenticated: '登录', authorized: '策略授予', sample_passed: '样例通过' }
export interface Access extends Record<keyof typeof steps, Item> {
  executor: string; study?: string; synthetic?: boolean; steps?: { name: string; passed: boolean; detail: string }[]
}
export interface Channel {
  id: string; provider: string; endpoint: string; problem: string; access: Access | null
  model: { vendor: string; name: string; version: string }
}
export const levels = { suggest: '只提建议', branch: '建立支线', simulate: '预览', trial: '试跑', explore: '自主探索' }
export const reads = { none: '不外发', summary: '只给汇总', excerpt: '汇总与获准原句', full: '选区全文' }
export const actions = {
  model_call: '模型回合', read_summary: '读取汇总', read_excerpt: '读取原句', propose: '提出方案', preview: '预览',
  run_derived: '派生运行', assist_code: '编程助手改码', yuki_delegate: '委派 Yuki', background: '关窗后继续',
  resume_after_risk: '风险暂停后恢复'
}
// Granted from the page of the literature, for a study with or without runs.
export const besides: Record<string, string> = { search_library: '检索文献库' }
// The core refuses these below a level. The form says so before it matters.
const least: Record<string, keyof typeof levels> = {
  propose: 'branch', assist_code: 'branch', preview: 'simulate', run_derived: 'trial', background: 'explore', yuki_delegate: 'explore'
}
export function tooLow(action: string, level = 'suggest') {
  const order = Object.keys(levels)
  const need = least[action]
  return need && order.indexOf(level) < order.indexOf(need) ? levels[need] : ''
}
export interface Limits { cost?: number; seconds?: number; processes?: number; count?: number }
// A price can be accepted only if it is a whole number from zero on.
export const priced = (x: unknown): x is number => Number.isSafeInteger(x) && (x as number) >= 0
export interface Grant {
  id: string; executor_fingerprint: string; action: string; limits: Limits; expires_at: string
  object: { study: string; synthetic?: boolean; base_run_sha256: string; selection: string; selection_version: number
    selection_sha256?: string; scopes: string[] | null; scripts: string[] | null; wall_seconds?: number; excerpt?: boolean
    code_change_sha256?: string
    // What a grant names that belongs to no run.
    runless?: { study?: { id: string; synthetic: boolean }; run?: null; libraries?: { id: string; disciplines: string[] }[] } }
}
export interface Policy {
  schema: string; study: string; synthetic?: boolean; version: number; grants: Grant[] | null; always_ask: string[] | null; risks?: string[]
  channels: Record<string, { executor_fingerprint: string; autonomy: string; egress: string }> | null
  loss?: Loss // only read: it is no part of what is published
}
export interface Budget {
  name: string // what the limits of the study are listed under
  config: { schema: string; version: number; studies: Record<string, Limits> | null; channels: Record<string, Limits> | null
    prices: Record<string, number> | null }
  status?: Status | null
  unverified?: string // why there is no status: the use cannot be told
  misplaced?: { studies: string[]; channels: string[] } // limits that no study and no channel has
  loss?: Loss
}
// Versions that are gone, or that some work may have gone by. The researcher goes on
// after the last one. What comes along with this is still in force.
export interface Loss { last: number; missing?: number[]; list?: string; unread_jobs?: string[]; exempt?: string }
// Unknown is a part of Committed.
export interface Status {
  Consumed: number; Committed: number; Queued: number; Unknown: number; Seconds: number; Processes: number; Count: number; Limits: Limits
  older?: Limits // set for the id alone, and in force until the study has its own
  channels?: Record<string, Limits>
  older_channels?: Record<string, Limits>
  unsaid?: boolean // limits were lost, and nobody has stated those of this study again
  unclear?: string[] // work that may count here too
}
export const limitNames: Record<keyof Limits, string> = { cost: '费用', seconds: '机器秒数', processes: '同时进程', count: '次数' }
export const stated = (l: Limits = {}) => (Object.keys(limitNames) as (keyof Limits)[]).filter(k => l[k])
  .map(k => limitNames[k] + ' ' + l[k]).join('，')
export const eachStated = (l?: Record<string, Limits>) => Object.entries(l ?? {}).map(([k, v]) => k + '：' + stated(v)).join('；')
// What new work may still use, as the core counts it.
export const left = ({ Limits: l, ...s }: Status): Limits => ({
  ...l.cost && { cost: l.cost - s.Consumed - s.Committed - s.Queued }, ...l.seconds && { seconds: l.seconds - s.Seconds },
  ...l.processes && { processes: l.processes - s.Processes }, ...l.count && { count: l.count - s.Count }
})
export type Content = Record<string, unknown>
export interface Draft {
  draft_id: string; version: number; base_version: number; task_id: string; takeover_id?: string; by: string; at: string
  content: Content
}
export interface DraftView extends Draft { changed: string[] | null; invalid_jobs: string[] }
export interface DraftConflict { start: Draft; theirs: Draft; yours: Draft; fields: string[] | null }
export interface Idea {
  id: string; text: string; status: string; received_at: string; withheld?: boolean; target_missing?: boolean
  source_changed?: boolean
  source: { origin: string; conversation_id: string; event_id: string }
  target: { study: string; branch: string; node: string; version: string }
}
export interface Query { id: string; study: string; synthetic?: boolean; received_at: string }
type Verdict = { status: 'pending' | 'pass' | 'fail'; evidence: string[] | null; missing: string[] | null }
export interface Acceptance { path: string; synthetic: Verdict; real: Verdict }
// Where the researcher stands in the maps. Forms start from it.
export interface Place {
  study: string; synthetic?: boolean; question?: string; run: string; selections: { id: string; note: string; units: string[] }[]
  studies?: StudyId[]
  studyOf?: (run: string) => StudyId | undefined // a proposal names only its run
}

// A real study and a synthetic one can have the same id. What does not say which
// of the two it is about belongs to neither.
export const about = (x: { study?: string; synthetic?: boolean } | null | undefined, place: { study: string; synthetic?: boolean }) =>
  !!x && x.study === place.study && x.synthetic === !!place.synthetic

// An amount as it was typed. Blank is undefined and sets no limit. NaN stands
// for everything that is not a whole number, or that a number cannot hold.
export function whole(text: string, least = 1) {
  const typed = text.trim()
  if (!typed) return undefined
  const n = /^\d+$/.test(typed) ? Number(typed) : NaN
  return Number.isSafeInteger(n) && n >= least ? n : NaN
}

// Settings are published as a whole, also what nobody edited. A number that this
// program cannot hold would go back as another one. This names every such number.
const parts: Record<string, string> = { studies: '研究', channels: '通道', prices: '价格', grants: '授予', limits: '上限', object: '对象',
  cost: '费用', seconds: '机器秒数', processes: '同时进程', count: '次数', version: '版本', wall_seconds: '运行秒数', selection_version: '选区版本' }
export function inexact(value: unknown, fits = Number.isSafeInteger as (n: number) => boolean, at: string[] = []): string[] {
  if (typeof value === 'number') return fits(value) ? [] : [at.join(' · ')]
  if (!value || typeof value !== 'object') return []
  return Object.entries(value).flatMap(([name, v]) => inexact(v, fits, [...at, Array.isArray(value) ? v?.id ?? name : parts[name] ?? name]))
}

// A sample of a channel runs through in one go. It can be stopped, but not held.
export const sample = (t: Task) => t.agent?.spec.kind === 'capability'
export const running = (j: Job) => j.exec === 'reserved' || j.exec === 'intent' || j.exec === 'started'
export const waits: Record<string, string> = {
  budget_confirm: '待确认费用', paused: '已暂停', authorization: '待授权运行', researcher_input: '等你补充'
}

// The researcher said how it ended. There is no receipt that would show it.
export const byHand = (j: Job) => !!j.resolution && !j.receipt

export type Mark = 'running' | 'stopping' | 'unverified' | 'blocked' | 'waiting' | 'paused' | 'taken' | 'done' | 'ended'
export const outcomes: Record<string, string> = {
  succeeded: '已完成', failed: '失败', stopped: '已停止', abandoned: '未执行，已放弃', blocked: '已拦截'
}
export function jobMark(j: Job): [Mark, string] {
  if (j.exec === 'unverified') return ['unverified', '待核实']
  if (running(j)) {
    if (j.stop_requested) return ['stopping', '已发出停止，正在停止']
    return j.waiting === 'paused' ? ['paused', '已暂停'] : ['running', '进行中']
  }
  if (j.outcome === 'blocked') return ['blocked', '已拦截']
  if (j.exec === 'registered') {
    return j.waiting === 'paused' ? ['waiting', '风险暂停，待复核'] : ['waiting', waits[j.waiting ?? ''] ?? '排队中']
  }
  return [j.outcome === 'succeeded' ? 'done' : 'ended', (byHand(j) ? '人工核实 · ' : '') + (outcomes[j.outcome] ?? j.outcome)]
}

const states: Record<string, [Mark, string]> = {
  running: ['running', '进行中'], unverified: ['unverified', '待核实'], blocked: ['blocked', '已拦截'],
  taken_over: ['taken', '已接管'], paused: ['paused', '已暂停'], halted: ['paused', '核心结束时停下，可以恢复'],
  completed: ['done', '已完成'], failed: ['ended', '失败'], limit: ['ended', '已到上限'], stopped: ['ended', '已停止'], error: ['ended', '出错'],
  idle: ['ended', '未在推进']
}
const proven = (agent: Task['agent'], name: string) => !!agent?.evidence.some(l => l.name === name && l.state === 'present')
// What was decided about the runs of a task that passed the checks. Everything
// that is said about it comes from here. Without the records nothing is known.
export type Decided = 'present' | 'undetermined' | 'missing' | 'unread'
export function decided(agent: NonNullable<Task['agent']>, adoptions?: Adoption[]): { state: Decided; runs: { run: string; state: Decided }[] } {
  if (!adoptions) return { state: 'unread', runs: [] }
  const of = (name: string) => agent.evidence.find(l => l.name === name)?.evidence ?? []
  const sums = new Map(of('execution').map(e => e.split(' ') as [string, string]))
  const runs = [...new Set(of('artifacts'))].map(run => {
    const status = decision(adoptions, run, sums.get(run))?.status
    return { run, state: status === 'adopted' ? 'present' as const : status ? 'undetermined' as const : 'missing' as const }
  })
  return { state: (['present', 'undetermined'] as const).find(s => runs.some(r => r.state === s)) ?? 'missing', runs }
}
// What the evidence of a completed task lets anybody say.
export function ending({ agent, delegation, jobs }: Task, adoptions?: Adoption[]) {
  if (agent) {
    if (!proven(agent, 'artifacts')) return '没有读到通过核验的运行产物，不能当作已经有结果'
    const { state, runs } = decided(agent, adoptions)
    if (state === 'unread') return '有通过核验的运行，没有读到采纳记录'
    const yes = runs.filter(r => r.state === 'present').length
    const open = runs.filter(r => r.state === 'undetermined').length
    if (runs.length === 1) return '有一个通过核验的运行，' + (yes ? '已由你采纳' : open ? '采纳未定，等待裁决' : '等你决定是否采纳')
    return ['有 ' + runs.length + ' 个通过核验的运行', yes && yes + ' 个已由你采纳', open && open + ' 个采纳未定，等待裁决',
      runs.length > yes + open && runs.length - yes - open + ' 个等你决定是否采纳'].filter(Boolean).join('，')
  }
  if (jobs.some(byHand)) return '结果由你核实后写入，没有执行回执'
  if (delegation?.provider !== 'yuki') {
    return !delegation?.result ? '没有读到助手交回的结果' : delegation.result.code_change ? '助手已交回，本机还没有运行过' : '助手正常结束，但没有交出改动'
  }
  const seen = delegation.observation
  return seen?.execution === 'present' && seen.artifacts === 'present' ? '对方的执行回执和产物已核对，本机没有产生运行'
    : '对方报告已完成，执行回执或产物还缺证据'
}
// One line for a task. What may still have an effect comes before its plan.
export function taskMark(t: Task): [Mark, string] {
  const stopping = t.jobs.some(j => running(j) && j.stop_requested)
  if (t.takeover) return stopping ? ['stopping', '已接管，正在停止'] : ['taken', '已接管']
  if (stopping) return ['stopping', '正在停止']
  if (t.jobs.some(j => j.exec === 'unverified')) return ['unverified', '待核实']
  if (t.paused && !sample(t) && t.state.state !== 'running') return ['paused', '已暂停']
  if (t.agent?.stopped) return ['ended', '已停止']
  if (t.state.state === 'waiting') return ['waiting', waits[t.state.waiting ?? ''] ?? '等待中']
  if (t.state.state === 'idle' && t.jobs.some(running)) return ['running', '进行中']
  // A sample and a single preview are never advanced as a task. Their work says how it went.
  if (!t.agent && !t.state.state || sample(t) && t.state.state === 'idle') {
    return t.jobs.length ? jobMark(t.jobs.find(j => j.outcome !== 'succeeded') ?? t.jobs[0]) : ['ended', '没有工作']
  }
  if (t.agent && t.state.state === 'completed' && !proven(t.agent, 'artifacts')) return ['unverified', '缺少运行产物的证据']
  // Work that was handed out is one job, and may have ended only by hand.
  if (!t.agent && t.jobs.some(byHand)) return jobMark(t.jobs.find(byHand)!)
  // An assistant that only answered has done nothing that could be used.
  if (t.state.state === 'completed' && t.delegation?.provider === 'assist' && !t.delegation.result?.code_change) {
    return t.delegation.result ? ['ended', '没有交出改动'] : ['unverified', '缺少助手的结果']
  }
  return states[t.state.state] ?? ['ended', t.state.state]
}

// Work is what goes on, or would go on, after the window is gone.
export interface Work {
  id: string; path: string; label: string; background: boolean
  // A run or preview belongs to a proposal, whose name says more than its number.
  kind?: string; proposal?: string
  // Nothing new follows: it is held, or a stop was requested.
  settled: boolean
  stopping: boolean
  noPause: string // why it cannot be held, or empty
  detail: string
}
// A job only moves forward, so of two readings the one further on is the newer.
// At the same step nobody can tell which is, and the less settled word counts,
// whichever was read first. asked remembers a stop that only one of them mentions.
const order: Exec[] = ['registered', 'reserved', 'intent', 'started', 'unverified', 'exited', 'abandoned']
type Reading = Job & { asked: boolean }
function newest(...readings: Job[][]) {
  const out = new Map<string, Reading>()
  for (const j of readings.flat()) {
    const old = out.get(j.job_id)
    const ahead = old ? order.indexOf(j.exec) - order.indexOf(old.exec) : 1
    const known = !old || ahead > 0 ? j : ahead < 0 ? old : { ...j,
      stop_requested: j.stop_requested && old.stop_requested, background: j.background && old.background,
      pausable: j.pausable && old.pausable, waiting: j.waiting === old.waiting ? j.waiting : null }
    out.set(j.job_id, { ...known, asked: j.stop_requested || !!old?.asked })
  }
  return [...out.values()]
}
const held = (j: Job) => j.stop_requested || j.waiting === 'paused'
// The work of a task that a pause has not held. Only a turn that left the
// machine is waited for. A call stands still together with its script.
export function loose(jobs: Job[]) {
  const active = jobs.filter(running)
  return active.filter(j => !held(j) && !(j.kind === 'model_turn' && j.exec !== 'reserved') &&
    !active.some(x => x.parent === j.job_id && held(x)))
}
const kinds: Record<string, string> = { model_turn: '模型回合', tool_call: '工具调用', preview: '预览', run: '派生运行' }
const listed = (jobs: Job[]) => jobs.map(j => (kinds[j.kind] ?? j.kind) + ' ' + j.job_id).join('、')
// A stop that nobody confirmed is not over, even if the work itself was lost.
const unstopped = (j: Reading) => j.exec === 'unverified' && j.asked
const stopping = (j: Reading) => running(j) && j.asked || unstopped(j)

// The two lists are read one after the other, and work can begin in between.
export function unfinished(tasks: Task[], jobs: Job[]): Work[] {
  const out: Work[] = []
  const left = new Map(newest(tasks.flatMap(t => t.jobs), jobs).map(j => [j.job_id, j]))
  for (const t of tasks) {
    // The core controls these two kinds as a whole. Scripts of its own it
    // controls one by one.
    if (!t.agent && !t.delegation) continue
    const mine = [...left.values()].filter(j => j.task_id === t.task.task_id || t.jobs.some(x => x.job_id === j.job_id))
    for (const j of mine) left.delete(j.job_id)
    const active = mine.filter(running)
    const moving = active.length > 0 || t.state.state === 'running'
    if (!moving && !mine.some(unstopped)) continue
    // The policy is asked for the task and again for each piece of its work.
    const bound = active.filter(j => !j.background)
    // Only a task that goes on begins something new.
    const resumed = active.some(j => !t.jobs.some(x => x.job_id === j.job_id && running(x)))
    const quiet = active.every(held)
    const going = loose(active)
    const paused = t.paused && !sample(t) && !resumed && !going.length
    out.push({
      id: t.task.task_id, path: 'tasks/' + t.task.task_id, label: t.task.goal || t.task.task_id,
      background: t.background && !bound.length,
      settled: !moving || (t.agent ? paused || t.agent.stopped && quiet : active.length > 0 && quiet),
      stopping: mine.some(stopping),
      noPause: sample(t) ? '接入样例不支持暂停，可以停止' : t.agent ? '' : '已送出的外部工作不支持暂停',
      detail: [t.background && bound.length && '没有获准在关窗后继续 · ' + listed(bound),
        t.agent && t.paused && !sample(t) && going.length && '任务已暂停，这些本机工作还没有停住 · ' + listed(going),
        t.agent && active.some(j => j.kind === 'model_turn') && '已送出的回合会等它结束，不再开始新的回合'].filter(Boolean).join('。')
    })
  }
  for (const j of left.values()) {
    if (!running(j) && !unstopped(j)) continue
    out.push({
      id: j.job_id, path: 'jobs/' + j.job_id, label: j.kind + ' · ' + (j.proposal ?? j.job_id), kind: j.kind, proposal: j.proposal, background: j.background,
      settled: !running(j) || held(j), stopping: stopping(j),
      noPause: j.pausable ? '' : '这项工作不支持暂停', detail: ''
    })
  }
  return out
}
// The window may go only if nobody has to decide about any of these.
export const undecided = (list: Work[]) => list.filter(w => !w.background && !w.settled)

const equal = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)
export const differing = (a: Content, b: Content) =>
  [...new Set([...Object.keys(a), ...Object.keys(b)])].filter(name => !equal(a[name], b[name]))
// Fields that both sides changed since the start, and to different values.
export function contested(start: Content, theirs: Content, yours: Content) {
  const mine = differing(start, yours)
  return differing(start, theirs).filter(name => mine.includes(name) && !equal(theirs[name], yours[name]))
}
export type Pick = 'yours' | 'theirs'
// What one side changed alone stands. For the rest the researcher picks.
export function mergeDraft({ start, theirs, yours, fields }: DraftConflict, picks: Record<string, Pick>): Content | undefined {
  const out: Content = {}
  // The first version has no start.
  const from0 = start.content ?? {}
  for (const name of new Set([from0, theirs.content, yours.content].flatMap(c => Object.keys(c)))) {
    const both = fields?.includes(name)
    if (both && !picks[name]) return undefined
    const from = (both ? picks[name] === 'yours' : !equal(yours.content[name], from0[name])) ? yours : theirs
    if (name in from.content) out[name] = from.content[name]
  }
  return out
}
