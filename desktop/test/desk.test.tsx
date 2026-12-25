// @vitest-environment jsdom
import { act, type ReactNode } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { Budget, Channel, Draft, Grant, Item, Job, Place, Policy, Task } from '../src/desk'
import { App } from '../src/renderer/App'
import { CloseDialog } from '../src/renderer/desk/CloseDialog'
import { Desk } from '../src/renderer/desk/Desk'
import { bad, distribution, tree } from './fixtures'
import { job, task } from './deskFixtures'

type Sent = { request_id: string; body: Record<string, unknown> } & Record<string, unknown>
let root: Root
let replies: Map<string, unknown>
const request = vi.fn(async (method: string, path: string, body?: unknown): Promise<unknown> => {
  let key = method === 'GET' ? path : method + ' ' + path
  // One reply about the channels does for every study that has none of its own.
  if (!replies.has(key)) key = key.replace(/^(\/v1\/channels)\?.*/, '$1')
  if (!replies.has(key)) throw Error('意外请求 ' + key)
  const reply = replies.get(key)
  return typeof reply === 'function' ? reply(body) : reply
})
const passed = (detail = '有'): Item => ({ passed: true, at: '2026-01-01', detail, without: '' })
const lacks: Item = { passed: false, without: '没有凭证' }
const channel = (id: string, provider = 'fake'): Channel => ({ id, provider, endpoint: '', problem: '',
  model: { vendor: 'synthetic', name: 'fixture', version: '1' },
  access: { executor: 'fp-' + id, study: 't01', synthetic: true, found: passed(), handshake: passed(), authenticated: lacks, authorized: lacks,
    sample_passed: lacks } })
const errand = (over: Partial<NonNullable<Task['delegation']>> = {}): Task['delegation'] => ({ provider: 'yuki', base_run: 'r1', work_id: '', trial: false,
  confirmed: true, result: null, observation: null, cancellations: [], leftover: '', ...over })
const policy: Policy = { schema: 'ariadne.policy/v1', study: 't01', synthetic: true, version: 1, grants: null, channels: null, always_ask: ['扩大外发'] }
const budget = { name: 't01@synthetic', config: { schema: 's', version: 4, studies: { other: { cost: 9 } }, channels: null, prices: null },
  status: { Consumed: 3, Committed: 2, Queued: 0, Unknown: 1, Seconds: 0, Processes: 0, Count: 0, Limits: {} } }
const place: Place = { study: 't01', synthetic: true, run: 'r1', selections: [{ id: 'sel-1', note: '同文', units: ['08-2025-05'] }] }

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)
  window.ariadne = { request }
  request.mockClear()
  localStorage.clear()
  localStorage.setItem('ariadne.by', JSON.stringify({ v: '研究者' }))
  localStorage.setItem('ariadne.fields.t01/true', JSON.stringify({ v: { key: 'comment_id', account: 'account', text: 'text',
    label: 'label', relations: 'unit, month' } }))
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  replies = new Map<string, unknown>([
    ['/v1/events?after=0', { events: [{ seq: 7 }] }], ['/v1/events?after=7', { events: null }],
    ['/v1/tasks', { tasks: [task()] }], ['/v1/jobs', { jobs: [job()] }],
    ['/v1/channels', { channels: [channel('local'), channel('helper', 'assist'), channel('yuki', 'yuki')] }],
    ['/v1/acceptance', { acceptance: [{ path: 'direct', synthetic: { status: 'pass', evidence: ['TestTask'], missing: null },
      real: { status: 'pending', evidence: null, missing: ['凭据'] } }] }],
    ['/v1/policy/t01?synthetic=true', policy], ['/v1/budget?study=t01&synthetic=true', budget], ['/v1/drafts', { drafts: [] }],
    ['/v1/ideas', { drafts: null, queries: null }], ['/v1/adoptions', { adoptions: [] }]
  ])
  root = createRoot(document.body.appendChild(document.createElement('div')))
})
afterEach(async () => {
  await act(async () => root.unmount())
  document.body.replaceChildren()
  vi.restoreAllMocks()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})
const find = (id: string) => document.querySelector<HTMLElement>('[data-testid="' + id + '"]')
function el<T extends HTMLElement = HTMLButtonElement>(id: string) {
  const node = find(id)
  expect(node, id).toBeTruthy()
  return node as T
}
const click = (id: string) => act(async () => el(id).click())
const type = (id: string, value: string) => act(async () => {
  const node = el<HTMLInputElement>(id)
  const proto = node instanceof HTMLTextAreaElement ? HTMLTextAreaElement : node instanceof HTMLSelectElement ? HTMLSelectElement : HTMLInputElement
  Object.getOwnPropertyDescriptor(proto.prototype, 'value')!.set!.call(node, value)
  node.dispatchEvent(new Event(node instanceof HTMLSelectElement ? 'change' : 'input', { bubbles: true }))
})
const wait = (ms = 0) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })
const show = async (node: ReactNode) => { await act(async () => root.render(node)); await wait() }
const sent = (key: string) => request.mock.calls.filter(c => c[0] + ' ' + c[1] === key).map(c => c[2] as Sent)
const desk = (lead = vi.fn()) => show(<Desk place={place} hidden={false} lead={lead} />)
const fail = (code: string, message: string) => ({ error: { code, message, run: null } })

test('任务卡列出状态、用量和验收，暂停只发到这个任务', async () => {
  await desk()
  expect(el('task-state-agent-1').textContent).toBe('进行中')
  expect(el('task-usage').textContent).toContain('已用费用 3 · 预留 2')
  expect(el('acceptance-direct-synthetic').dataset.status).toBe('pass')
  expect(el('acceptance-direct-real').dataset.status).toBe('pending')
  expect(find('job-hold-job-1')).toBeNull()
  replies.set('POST /v1/tasks/agent-1/pause', { task_id: 'agent-1', paused: [], running: [{ job_id: 'job-1', reason: '无法暂停' }] })
  replies.set('/v1/tasks', { tasks: [task({ paused: true, state: { state: 'paused' }, jobs: [] })] })
  await click('task-pause')
  expect(sent('POST /v1/tasks/agent-1/pause')[0]).toEqual({ request_id: expect.stringMatching(/^[g-v]{32}$/), body: {} })
  expect(el('task-agent-1').textContent).toContain('job-1 · 无法暂停')
  expect(el('task-state-agent-1').textContent).toBe('已暂停')
  expect(find('task-resume')).toBeTruthy()
})

test('回复丢失后重试沿用请求号，被明确拒绝后换新的', async () => {
  await desk()
  const path = 'POST /v1/tasks/agent-1/stop'
  replies.set(path, () => { throw Error('连接中断') })
  await click('task-stop')
  expect(el('task-agent-1').textContent).toContain('连接中断')
  replies.set(path, fail('conflict', '冲突'))
  await click('task-stop')
  await click('task-stop')
  const ids = sent(path).map(b => b.request_id)
  expect(ids[1]).toBe(ids[0])
  expect(ids[2]).not.toBe(ids[1])
})

test('核心读不到时保留旧内容并说明可能过时', async () => {
  await desk()
  replies.delete('/v1/events?after=7')
  await wait(1500)
  expect(el('desk-stale').textContent).toContain('可能已经过时')
  expect(find('task-agent-1')).toBeTruthy()
  replies.set('/v1/events?after=7', { events: null })
  await wait(1500)
  expect(find('desk-stale')).toBeNull()
})

test('新任务先显示外发内容，按摘要确认；改动后要重新查看', async () => {
  await desk()
  await click('desk-view-new')
  await type('task-new-channel', 'local')
  await type('task-new-goal', '核对产品月')
  replies.set('POST /v1/tasks', (body: Sent) => body.copy_sha256 ? { created: true, task_id: 'agent-2' }
    : { created: false, visible_copy: { id: 'copy-1', sha256: 'ab', level: 'summary' } })
  replies.set('/v1/egress/copy-1', { content: '将要发出的汇总' })
  expect(find('task-new-start')).toBeNull()
  await click('task-new-look')
  expect(el('task-new-shown').textContent).toContain('将要发出的汇总')
  await type('task-new-goal', '核对产品月和规则')
  expect(find('task-new-shown')).toBeNull()
  await click('task-new-look')
  await click('task-new-start')
  const [first, second, third] = sent('POST /v1/tasks')
  expect(first.request_id).not.toBe(second.request_id)
  expect(third).toEqual({ ...second, copy_sha256: 'ab' })
  expect(third).toMatchObject({ channel: 'local', base_run: 'r1', limits: { turns: 8 }, by: '研究者',
    fields: { key: 'comment_id', relations: ['unit', 'month'] } })
})

test('委派编程助手走委派接口；读不到外发内容就不能确认', async () => {
  await desk()
  await click('desk-view-new')
  await type('task-new-channel', 'helper')
  await type('task-new-goal', '改规则')
  replies.set('POST /v1/delegations', { created: false, task_id: 'delegate-1', content: [{ id: 'e1', sha256: 'x' }], content_sha256: 'cd' })
  replies.set('/v1/egress/e1', { content: null })
  await click('task-new-look')
  expect(el('task-new-start').disabled).toBe(true)
  expect(sent('POST /v1/delegations')[0]).toMatchObject({ trial: false, channel: 'helper' })
  expect(sent('POST /v1/delegations')[0]).not.toHaveProperty('limits')
})

// later answers a request only when the test says so.
function later() {
  let give!: (v: unknown) => void
  const reply = new Promise(resolve => { give = resolve })
  return { reply, give: (v: unknown) => act(async () => { give(v); await vi.advanceTimersByTimeAsync(0) }) }
}
const copy = (id: string) => ({ created: false, visible_copy: { id, sha256: 'sha-' + id } })
async function fill(goal: string) {
  await click('desk-view-new')
  await type('task-new-channel', 'local')
  await type('task-new-goal', goal)
}
// reopen is a new window: nothing is left but what this machine kept.
async function reopen(at = place) {
  await act(async () => root.unmount())
  vi.resetModules()
  const { Desk } = await import('../src/renderer/desk/Desk')
  const { createRoot } = await import('react-dom/client')
  root = createRoot(document.body.appendChild(document.createElement('div')))
  await show(<Desk place={at} hidden={false} lead={vi.fn()} />)
}

test('晚到的旧预览不能确认；基准运行一变，看过的内容也作废', async () => {
  await desk()
  await fill('旧目标')
  const old = later()
  replies.set('POST /v1/tasks', () => old.reply)
  replies.set('/v1/egress/old', { content: '旧内容' })
  replies.set('/v1/egress/new', { content: '新内容' })
  await click('task-new-look')
  await type('task-new-goal', '新目标')
  await old.give(copy('old'))
  expect(find('task-new-shown')).toBeNull()
  replies.set('POST /v1/tasks', (b: Sent) => b.copy_sha256 ? { task_id: 'agent-1' } : copy('new'))
  await click('task-new-look')
  expect(el('task-new-shown').textContent).toContain('新内容')
  await show(<Desk place={{ ...place, run: 'r2' }} hidden={false} lead={vi.fn()} />)
  expect(find('task-new-shown')).toBeNull()
  await click('task-new-look')
  await click('task-new-start')
  const orders = sent('POST /v1/tasks')
  expect(orders.at(-1)).toEqual({ ...orders.at(-2), copy_sha256: 'sha-new' })
  expect(orders.at(-1)).toMatchObject({ goal: '新目标', base_run: 'r2' })
  expect(new Set(orders.map(o => o.request_id)).size).toBe(3)
})

test('确认送出的就是看过的那一份，等回复时写的新文字留在表单里', async () => {
  await desk()
  await fill('第一件事')
  replies.set('/v1/egress/c1', { content: '内容' })
  const start = later()
  replies.set('POST /v1/tasks', (b: Sent) => b.copy_sha256 ? start.reply : copy('c1'))
  await click('task-new-look')
  await click('task-new-start')
  await type('task-new-goal', '第二件事')
  await start.give({ task_id: 'agent-1' })
  expect(sent('POST /v1/tasks').at(-1)).toMatchObject({ goal: '第一件事', copy_sha256: 'sha-c1' })
  expect(el('task-new-goal').value).toBe('第二件事')
  expect(find('task-new-shown')).toBeNull()

  await click('desk-view-work')
  const input = later()
  replies.set('POST /v1/tasks/agent-1/inputs', () => input.reply)
  await type('task-input', '先看账号')
  await click('task-input-send')
  await type('task-input', '先看账号，再看时间')
  await input.give({ input_id: 'i1' })
  expect(el('task-input').value).toBe('先看账号，再看时间')
})

test('启动的回复丢了，重开后用原请求号和原内容核对，得到答复才停', async () => {
  await desk()
  await fill('只做一次')
  replies.set('/v1/egress/c1', { content: '内容' })
  replies.set('POST /v1/tasks', (b: Sent) => { if (b.copy_sha256) throw Error('连接中断'); return copy('c1') })
  await click('task-new-look')
  await click('task-new-start')
  expect(el('unanswered').textContent).toContain('只做一次')
  const first = sent('POST /v1/tasks').at(-1)!
  expect(localStorage.getItem('ariadne.unanswered')).not.toMatch(/token|Bearer/i)

  // Another start would be a second order of what may already run.
  await type('task-new-goal', '只做一次！')
  replies.set('POST /v1/tasks', (b: Sent) => { if (b.goal === '只做一次') throw Error('连接中断'); return copy('c1') })
  await click('task-new-look')
  expect(el('task-new-start').disabled).toBe(true)

  await reopen()
  expect(sent('POST /v1/tasks').at(-1)).toEqual(first)
  expect(el('unanswered').textContent).toContain('只做一次')
  replies.set('POST /v1/tasks', { created: true, task_id: 'agent-1' })
  await click('unanswered-retry')
  expect(sent('POST /v1/tasks').at(-1)).toEqual(first)
  expect(find('unanswered-retry')).toBeNull()
  expect(el('unanswered').textContent).toContain('核心已确认')
  const count = sent('POST /v1/tasks').length
  await reopen()
  expect(sent('POST /v1/tasks')).toHaveLength(count)
  expect(find('unanswered')).toBeNull()
})

test('只有会新建或花钱的请求留在本机，明确拒绝后不再追问', async () => {
  await desk()
  for (const path of ['stop', 'inputs']) replies.set('POST /v1/tasks/agent-1/' + path, () => { throw Error('连接中断') })
  await click('task-stop')
  expect(find('unanswered')).toBeNull()
  await type('task-input', '再看账号')
  await click('task-input-send')
  expect(el('unanswered').textContent).toContain('再看账号')
  // The same words typed again after a restart are still that request.
  await reopen()
  await type('task-input', '再看账号')
  await click('task-input-send')
  replies.set('POST /v1/tasks/agent-1/inputs', fail('taken_over', '已接管'))
  await reopen()
  const [a, ...others] = sent('POST /v1/tasks/agent-1/inputs')
  expect(others).toEqual([a, a, a])
  expect(el('unanswered').textContent).toContain('已接管')
  expect(find('unanswered-retry')).toBeNull()
  expect(JSON.parse(localStorage.getItem('ariadne.unanswered')!)).toEqual([])
  // The same words again are a new wish.
  replies.set('POST /v1/tasks/agent-1/inputs', {})
  await type('task-input', '再看账号')
  await click('task-input-send')
  expect(sent('POST /v1/tasks/agent-1/inputs').at(-1)!.request_id).not.toBe(a.request_id)
})

test('原来选的选区不在当前运行里时，要重新选过才能看外发内容', async () => {
  await desk()
  await fill('核对')
  await type('task-new-selection', 'sel-1')
  const other = { ...place, run: 'r2', selections: [{ id: 'sel-2', note: '另一组', units: ['09-2025-05'] }] }
  await show(<Desk place={other} hidden={false} lead={vi.fn()} />)
  expect(el('task-new-look').disabled).toBe(true)
  expect(el('task-new').textContent).toContain('重新选')
  await type('task-new-selection', 'sel-2')
  replies.set('POST /v1/tasks', copy('c1'))
  replies.set('/v1/egress/c1', { content: '内容' })
  await click('task-new-look')
  expect(sent('POST /v1/tasks')).toMatchObject([{ base_run: 'r2', selection: 'sel-2' }])
})

test('不知道对方是否接下时进入那个任务，不留在表单上再派一次', async () => {
  await desk()
  await click('desk-view-new')
  await type('task-new-channel', 'helper')
  await type('task-new-goal', '改规则')
  let code = 'offline'
  replies.set('POST /v1/delegations', (body: Sent) => body.content_sha256 ? fail(code, '没有回音')
    : { created: false, task_id: 'agent-1', content: [{ id: 'e1' }], content_sha256: 'cd' })
  replies.set('/v1/egress/e1', { content: '将要发出的内容' })
  await click('task-new-look')
  await click('task-new-start')
  expect(el('task-new').textContent).toContain('没有回音') // nothing was sent, so the form stays
  code = 'unverified'
  // Without the word of the core that it took the order, nothing is known.
  for (const known of [fail('unverified', '读不到'), task({ agent: null, delegation: errand({ confirmed: false }) })]) {
    replies.set('/v1/tasks/agent-1', known)
    await click('task-new-start')
    expect(el('task-new-goal').value).toBe('改规则')
    expect(el('unanswered').textContent).toMatch(/改规则.*不知道核心是否已经接下/)
  }
  replies.set('/v1/tasks/agent-1', task({ agent: null, delegation: errand({ confirmed: true }) }))
  await click('task-new-start')
  expect(find('task-new-shown')).toBeNull()
  expect(el('task-new-goal').value).toBe('')
  expect(find('task-agent-1')).toBeTruthy()
  const ids = sent('POST /v1/delegations').map(b => b.request_id)
  expect(new Set(ids).size).toBe(1)
})

test('委派送出而没有回执时说明还不知道，不请人再派', async () => {
  const delegation = errand()
  const show = (accepted: string) => replies.set('/v1/tasks', { tasks: [task({ agent: null, delegation, jobs: [job({ kind: 'yuki', exec: 'started', accepted })] })] })
  show('')
  await desk()
  expect(el('task-unanswered').textContent).toContain('不要另派一份')
  show('event-1')
  await wait(1500)
  expect(find('task-unanswered')).toBeNull()
})

test('风险批准和费用确认要写理由和金额，并经确认通道发出', async () => {
  const risk = { reason: '', evidence: '同文过多', review_status: 'disagree', plan: '继续', alternative: '缩小', approved: false }
  replies.set('/v1/tasks', { tasks: [task({ state: { state: 'waiting' }, jobs: [
    job({ job_id: 'job-r', exec: 'registered', waiting: 'paused', risk }),
    job({ job_id: 'job-c', exec: 'registered', waiting: 'budget_confirm' })] })] })
  await desk()
  expect(el('job-risk-job-r').textContent).toContain('同文过多')
  await type('job-reason-job-r', '已核对原文')
  expect(el('job-approve-job-r').disabled).toBe(true)
  await type('job-peer-job-r', 'local')
  replies.set('POST /v1/jobs/job-r/review', {})
  replies.set('/v1/tasks', { tasks: [task({ state: { state: 'waiting' }, jobs: [
    job({ job_id: 'job-r', exec: 'registered', waiting: 'paused', risk, verdict: { conclusion: 'disagree', reason: '账号未核对' } }),
    job({ job_id: 'job-c', exec: 'registered', waiting: 'budget_confirm' })] })] })
  await click('job-review-job-r')
  expect(sent('POST /v1/jobs/job-r/review')[0].body).toEqual({ channel: 'local' })
  expect(el('job-verdict-job-r').textContent).toContain('账号未核对')
  expect(el('job-approve-job-r').disabled).toBe(true)
  await click('job-dissent-job-r')
  expect(el('job-approve-job-r').disabled).toBe(false)
  // Another opinion has not been read yet.
  const [seen] = (replies.get('/v1/tasks') as { tasks: Task[] }).tasks
  replies.set('/v1/tasks', { tasks: [{ ...seen, jobs: [{ ...seen.jobs[0], verdict: { conclusion: 'unsure', reason: '缺少来源' } }, seen.jobs[1]] }] })
  replies.set('/v1/events?after=7', { events: [{ seq: 8 }] }).set('/v1/events?after=8', { events: null })
  await wait(1500)
  expect(el('job-approve-job-r').disabled).toBe(true)
  await click('job-dissent-job-r')
  replies.set('CONFIRM /v1/jobs/job-r/resume', {})
  await click('job-approve-job-r')
  expect(sent('CONFIRM /v1/jobs/job-r/resume')[0].body).toEqual({ reason: '已核对原文', dissent_seen: true })
  expect(el('job-accept-job-c').disabled).toBe(true)
  await type('job-amount-job-c', '12')
  replies.set('CONFIRM /v1/budget/confirm', {})
  await click('job-accept-job-c')
  expect(sent('CONFIRM /v1/budget/confirm')[0].body).toEqual({ job_id: 'job-c', amount: 12 })
})

test('复核本身被拦下时可直接决定；已保存的理由不能改写', async () => {
  const risk = { reason: '', evidence: 'e', review_status: '', plan: 'p', alternative: 'a', approved: false }
  replies.set('/v1/tasks', { tasks: [task({ state: { state: 'waiting' }, jobs: [
    job({ job_id: 'job-v', exec: 'registered', waiting: 'paused', risk: { ...risk, review_of: 'job-r' } }),
    job({ job_id: 'job-s', exec: 'registered', waiting: 'paused', risk: { ...risk, approval: '先前的理由' }, verdict: { conclusion: 'agree', reason: '可以' } })] })] })
  await desk()
  expect(document.querySelector('[data-testid=job-review-job-v]')).toBeNull()
  expect(el('job-approve-job-v').disabled).toBe(true)
  await type('job-reason-job-v', '可以去问')
  replies.set('CONFIRM /v1/jobs/job-v/resume', {})
  await click('job-approve-job-v')
  expect(sent('CONFIRM /v1/jobs/job-v/resume')[0].body).toEqual({ reason: '可以去问', dissent_seen: false })
  expect(document.querySelector('[data-testid=job-reason-job-s]')).toBeNull()
  replies.set('CONFIRM /v1/jobs/job-s/resume', {})
  await click('job-approve-job-s')
  expect(sent('CONFIRM /v1/jobs/job-s/resume')[0].body).toEqual({ reason: '先前的理由', dissent_seen: false })
})

const choices = () => [...el('job-settle-outcome').querySelectorAll('option')].map(o => o.value).filter(Boolean)
const resolved = () => sent('POST /v1/jobs/job-1/resolve').at(-1)!.body
async function unverified(over: Parameters<typeof job>[0], more: Partial<Task> = {}) {
  replies.set('/v1/tasks', { tasks: [task({ state: { state: 'unverified' }, jobs: [job({ exec: 'unverified', ...over })], ...more })] })
  replies.set('POST /v1/jobs/job-1/resolve', {})
  await desk()
}

test('待核实的 Yuki 工作：查无此工作按放弃送出，由核心查证', async () => {
  await unverified({ kind: 'yuki' }, { agent: null, delegation: errand() })
  expect(el('task-state-agent-1').textContent).toBe('待核实')
  expect(find('job-stop-job-1')).toBeNull()
  await type('job-settle-outcome', 'not_found')
  expect(el('job-settle-send').disabled).toBe(true)
  await type('job-settle-reason', '查过执行方')
  await click('job-settle-unknown')
  await click('job-settle-send')
  expect(resolved()).toEqual({ outcome: 'abandoned', not_found: true, exit_evidence: '', artifact: '', provider_id: '', usage: null,
    accept_unknown_cost: true, accept_risk: false, reason: '查过执行方' })
})

test('每种待核实的工作只显示它能用的选项', async () => {
  await unverified({ kind: 'model_turn', accepted: 'req-1' })
  expect(choices()).toEqual(['succeeded', 'failed', 'stopped', 'abandoned'])
  await type('job-settle-outcome', 'succeeded')
  await type('job-settle-reason', '看过账单')
  for (const id of ['artifact', 'exit_evidence']) expect(find('job-settle-' + id), id).toBeNull()
  // Success needs the cost under the number of the provider, or a stated risk.
  expect(el('job-settle-send').disabled).toBe(true)
  await type('job-settle-usage', '7')
  await type('job-settle-provider_id', 'req-2')
  expect(el('job-settle-send').disabled).toBe(true)
  await type('job-settle-provider_id', 'req-1')
  expect(find('job-settle-risk')).toBeNull()
  await click('job-settle-send')
  expect(resolved()).toEqual({ outcome: 'succeeded', not_found: false, exit_evidence: '', artifact: '', provider_id: 'req-1', usage: 7,
    confirm_usage: true, accept_risk: false, reason: '看过账单' })
  await type('job-settle-outcome', 'abandoned')
  for (const id of ['usage', 'provider_id', 'risk']) expect(find('job-settle-' + id), id).toBeNull()
  await click('job-settle-send')
  expect(resolved()).toMatchObject({ outcome: 'abandoned', provider_id: '', usage: null, not_found: false })
})

test('待核实的本机运行只能凭收据和产物核对，不问费用', async () => {
  await unverified({ kind: 'run' })
  expect(choices()).not.toContain('not_found')
  await type('job-settle-outcome', 'succeeded')
  await type('job-settle-reason', '看过收据')
  for (const id of ['usage', 'provider_id', 'unknown']) expect(find('job-settle-' + id), id).toBeNull()
  expect(el('job-settle-send').disabled).toBe(true)
  await click('job-settle-exit_evidence')
  await type('job-settle-artifact', 'run-9')
  await click('job-settle-send')
  expect(resolved()).toEqual({ outcome: 'succeeded', not_found: false, exit_evidence: 'jobs/job-1/receipt.json', artifact: 'run-9',
    provider_id: '', usage: null, accept_risk: false, reason: '看过收据' })
})

test('已结束但费用未知的工作可以核实费用；没有执行方编号的说明不能核实', async () => {
  const ended = { exec: 'exited', outcome: 'failed', cost_state: 'unknown' } as const
  await unverified({ ...ended, accepted: 'req-1' }, { state: { state: 'failed' } })
  expect(find('job-settle-outcome')).toBeNull()
  await type('job-settle-usage', '12')
  await type('job-settle-reason', '账单第 3 行')
  await type('job-settle-provider_id', 'other')
  expect(el('job-settle-send').disabled).toBe(true)
  await type('job-settle-provider_id', 'req-1')
  await click('job-settle-send')
  expect(resolved()).toEqual({ confirm_usage: true, outcome: 'failed', provider_id: 'req-1', usage: 12, reason: '账单第 3 行',
    not_found: false, exit_evidence: '', artifact: '', accept_risk: false })
  await act(async () => root.unmount())
  root = createRoot(document.body.appendChild(document.createElement('div')))
  await unverified(ended, { state: { state: 'failed' } })
  expect(find('job-settle-send')).toBeNull()
  expect(el('job-job-1').textContent).toContain('没有执行方的编号')
})

test('完成的说法不超过证据：缺产物、没有回执、人工核实都照实写', async () => {
  const one = async (over: Partial<Task>) => {
    replies.set('/v1/tasks', { tasks: [task({ state: { state: 'completed' }, ...over })] })
    await act(async () => root.unmount())
    root = createRoot(document.body.appendChild(document.createElement('div')))
    await desk()
    return el('task-agent-1').textContent!
  }
  const done = job({ exec: 'exited', outcome: 'succeeded', receipt: {} })
  const layers = (artifacts: 'present' | 'missing') => ({ ...task().agent!, evidence: [
    { name: 'execution', state: 'present' as const, evidence: ['run-1 sha-1'] },
    { name: 'artifacts', state: artifacts, evidence: artifacts === 'present' ? ['run-1'] : [] }] })
  let text = await one({ agent: layers('missing'), jobs: [done] })
  expect(text).not.toContain('有一个通过核验的运行')
  expect(el('task-state-agent-1').textContent).toBe('缺少运行产物的证据')
  expect(await one({ agent: layers('present'), jobs: [done] })).toContain('有一个通过核验的运行，等你决定是否采纳')
  replies.set('/v1/adoptions', { adoptions: [{ run: 'run-1', run_sha256: 'sha-1', status: 'adopted' }] })
  expect(await one({ agent: layers('present'), jobs: [done] })).toContain('有一个通过核验的运行，已由你采纳')

  const seen = (artifacts: string) => errand({ observation: { execution: 'present', artifacts, works: [] } })
  const yuki = { ...done, kind: 'yuki' }
  expect(await one({ agent: null, delegation: seen('present'), jobs: [yuki] })).toContain('执行回执和产物已核对')
  expect(await one({ agent: null, delegation: seen('missing'), jobs: [yuki] })).not.toContain('已核对')
  const hand = { ...yuki, receipt: undefined, resolution: { outcome: 'succeeded', reason: '电话问过' } }
  text = await one({ agent: null, delegation: errand(), jobs: [hand] })
  expect(text).not.toContain('已核对')
  expect(el('task-state-agent-1').textContent).toBe('人工核实 · 已完成')
  expect(el('job-state-job-1').textContent).toBe('人工核实 · 已完成')
  expect(text).toContain('电话问过')
  expect(await one({ agent: null, delegation: errand({ provider: 'assist' }), jobs: [{ ...done, kind: 'assist' }] })).not.toContain('助手已交回')
  const returned = (code_change: string) => errand({ provider: 'assist', result: { code_change, changes: [], reasons: [], exit: { code: 0 } } })
  expect(await one({ agent: null, delegation: returned(''), jobs: [{ ...done, kind: 'assist' }] })).toContain('没有交出改动')
  expect(el('task-state-agent-1').textContent).toBe('没有交出改动')
  replies.set('/v1/code-changes/code-1', fail('not_found', '没有'))
  expect(await one({ agent: null, delegation: returned('code-1'), jobs: [{ ...done, kind: 'assist' }] })).toContain('助手已交回，本机还没有运行过')
  expect(el('task-state-agent-1').textContent).toBe('已完成')
})

test('核心中断后没人推进的任务可以直接恢复', async () => {
  replies.set('/v1/tasks', { tasks: [task({ state: { state: 'idle' }, jobs: [job({ exec: 'exited', outcome: 'succeeded' })] })] })
  replies.set('POST /v1/tasks/agent-1/resume', { task_id: 'agent-1' })
  await desk()
  expect(find('task-pause')).toBeNull()
  await click('task-resume')
  expect(sent('POST /v1/tasks/agent-1/resume')).toHaveLength(1)
})

test('样例结束后通道卡片自己更新', async () => {
  const run = (exec: 'started' | 'exited') => replies.set('/v1/jobs', { jobs: [job({ exec, ...exec === 'exited' && { outcome: 'succeeded' } })] })
  run('started')
  await desk()
  await click('desk-view-rules')
  const reads = () => request.mock.calls.filter(c => c[1] === '/v1/channels?study=t01&synthetic=true').length
  const before = reads()
  await wait(1500)
  expect(reads()).toBe(before)
  run('exited')
  await wait(1500)
  expect(reads()).toBe(before + 1)
})

test('接管显示范围、费用和没有保存的草稿；交还后显示清单和剩余额度', async () => {
  const held = task({ takeover: { takeover_id: 'take-1', by: '研究者', at: '今天', jobs: ['job-1'], branch: 'base', selection: 'sel-1' },
    jobs: [job({ exec: 'exited', outcome: 'succeeded', cost: 4, cost_state: 'settled' }), job({ job_id: 'job-2', exec: 'exited', cost_state: 'unknown' })] })
  replies.set('/v1/tasks', { tasks: [held] })
  replies.set('/v1/drafts?task=agent-1', { drafts: [saved(2, { label: '规则稿' })] })
  localStorage.setItem('ariadne.draft.draft-1', JSON.stringify({ base: 2, task: 'agent-1', content: { label: '规则稿' } }))
  localStorage.setItem('ariadne.draft.draft-x', JSON.stringify({ base: 0, task: 'agent-1', content: { label: '只在本机' } }))
  localStorage.setItem('ariadne.draft.draft-y', JSON.stringify({ base: 0, task: 'agent-9', content: { label: '别的任务' } }))
  await desk()
  const text = el('task-takeover-state').textContent!
  expect(text).toContain('（合成样例）')
  for (const part of ['研究 t01', '分支 base', '选区 sel-1', '已知费用 4', '1 项费用未知', '规则稿 · 版本 2 · 本机有未保存的修改', '只在本机 · 还没有保存过']) expect(text).toContain(part)
  expect(text).not.toContain('别的任务')

  replies.set('POST /v1/tasks/agent-1/handback', () => {
    replies.set('/v1/tasks', { tasks: [task({ jobs: [] })] })
    return { handback: { changes: ['采纳本组'], exceptions: ['保留 c1'], open: [], next: ['说明范围'] },
      budget: { Consumed: 10, Committed: 5, Queued: 2, Unknown: 5, Seconds: 30, Processes: 0, Count: 3, Limits: { cost: 100, count: 8 } } }
  })
  await type('task-handback-changes', '采纳本组')
  await click('task-handback-send')
  expect(find('task-takeover-state')).toBeNull()
  // What is unknown is part of what is held already.
  for (const part of ['采纳本组', '保留 c1', '说明范围', '费用 83', '次数 5', '其中 5 的费用未知']) expect(el('task-handed').textContent).toContain(part)
})

test('旧任务没有写明是哪一种研究时，交还后不说没有上限', async () => {
  replies.set('/v1/tasks', { tasks: [task({ takeover: { takeover_id: 'take-1', by: '研究者', at: '', jobs: [], branch: 'base', selection: '' } })] })
  await desk()
  replies.set('POST /v1/tasks/agent-1/handback', () => {
    replies.set('/v1/tasks', { tasks: [task({ jobs: [] })] })
    return { handback: { changes: ['采纳本组'], exceptions: null, open: null, next: null }, budget: null, unverified: '任务 agent-1 没有写明研究 t01 是真实还是合成' }
  })
  await click('task-handback-send')
  expect(el('task-handed').textContent).toContain('采纳本组')
  expect(el('task-handed').textContent).toContain('没有写明研究 t01 是真实还是合成')
  expect(el('task-handed').textContent).not.toContain('没有设上限')
})

test('交还后分清没有上限、沿用旧上限、归属不明和遗失后没有重新写明，和额度页说的一样', async () => {
  const none = budget.status
  const cases: [Partial<Budget['status']>, string[], string][] = [
    [{}, ['没有设上限'], ''],
    [{ Unknown: 0, older: { cost: 10, count: 8 } }, ['沿用以前只写编号的上限：费用 10，次数 8', '费用 5'], 'budget-older'],
    [{ older_channels: { yuki: { count: 2 } } }, ['通道沿用以前只写编号的上限 yuki：次数 2'], 'budget-older-channels'],
    [{ channels: { yuki: { count: 3 } } }, ['通道上限 yuki：次数 3'], ''],
    [{ Limits: { cost: 9 }, unclear: ['jobs/a/commitment.json'] }, ['费用 4', '1 项工作的用量归属不明'], 'budget-unclear'],
    [{ unsaid: true }, ['还没有重新写明', '新工作会被拒绝'], 'budget-unsaid']
  ]
  for (const [i, [over, says, page]] of cases.entries()) {
    replies.set('/v1/tasks', { tasks: [task({ takeover: { takeover_id: 'take-' + i, by: '研究者', at: '', jobs: [], branch: 'base', selection: '' } })] })
    const status = { ...none, ...over }
    replies.set('/v1/budget?study=t01&synthetic=true', { ...budget, status })
    replies.set('POST /v1/tasks/agent-1/handback', () => {
      replies.set('/v1/tasks', { tasks: [task({ jobs: [] })] })
      return { handback: { changes: null, exceptions: null, open: null, next: null }, budget: status }
    })
    await show(<Desk key={i} place={place} hidden={false} lead={vi.fn()} />)
    await click('task-handback-send')
    const text = el('task-handed').textContent!
    for (const part of says) expect(text).toContain(part)
    expect(text.includes('没有设上限'), text).toBe(i === 0)
    await click('desk-view-rules')
    for (const id of ['budget-older', 'budget-older-channels', 'budget-unclear', 'budget-unsaid']) expect(!!find(id), i + id).toBe(id === page)
  }
})

test('读不到草稿时，接管不说没有草稿', async () => {
  replies.set('/v1/tasks', { tasks: [task({ takeover: { takeover_id: 'take-1', by: '研究者', at: '', jobs: [], branch: 'base', selection: '' } })] })
  await desk()
  expect(el('task-takeover-state').textContent).not.toContain('没有草稿')
  expect(el('task-takeover-state').textContent).toContain('没有读到已保存的草稿')
})

test('本机脚本的任务不给任务级的暂停和停止，逐项操作仍在', async () => {
  replies.set('/v1/tasks', { tasks: [task({ agent: null, state: { state: '' }, jobs: [job({ kind: 'preview', pausable: true })] })] })
  await desk()
  expect(find('task-stop')).toBeNull()
  expect(find('task-pause')).toBeNull()
  replies.set('POST /v1/jobs/job-1/pause', {})
  await click('job-hold-job-1')
  expect(sent('POST /v1/jobs/job-1/pause')).toHaveLength(1)
})

test('接管后不能再补充说明，交还逐行带上决定', async () => {
  replies.set('/v1/tasks', { tasks: [task({ takeover: { takeover_id: 'take-1', by: '研究者', at: '今天', jobs: ['job-1'],
    branch: 'base', selection: '' }, jobs: [job({ stop_requested: true })] })] })
  await desk()
  expect(el('task-state-agent-1').textContent).toBe('已接管，正在停止')
  await type('task-input', '再看一次')
  expect(el('task-input-send').disabled).toBe(true)
  await type('task-handback-exceptions', '保留 c1\n\n 保留 c2 ')
  replies.set('POST /v1/tasks/agent-1/handback', fail('conflict', '已有变化'))
  await click('task-handback-send')
  expect(sent('POST /v1/tasks/agent-1/handback')[0].body).toEqual({ takeover_id: 'take-1', by: '研究者', changes: [],
    exceptions: ['保留 c1', '保留 c2'], open: [], next: [] })
})

test('换通道继续沿用原任务的基准和数据列', async () => {
  await desk()
  await type('task-move-channel', 'yuki')
  replies.set('POST /v1/tasks', { created: true, task_id: 'agent-2' })
  await click('task-move-send')
  expect(sent('POST /v1/tasks')[0]).toMatchObject({ continues_from: 'agent-1', channel: 'yuki', base_run: 'r1',
    fields: { key: 'comment_id', account: 'account', text: 'text', label: 'label', relations: ['unit'] } })
})

test('策略：读取原句必须有选区，授予用核心给出的对象，发布经确认通道', async () => {
  await desk()
  await click('desk-view-rules')
  expect(el('channel-local-authenticated').textContent).toContain('没有凭证')
  await type('policy-autonomy-local', 'trial')
  await type('policy-egress-local', 'excerpt')
  await click('grant-read_excerpt')
  expect(el('grant-add').disabled).toBe(true)
  await type('grant-selection', 'sel-1')
  await type('grant-cost', '0')
  expect(el('grant-add').disabled).toBe(true)
  await type('grant-cost', '50')
  const object = { study: 't01', synthetic: true, base_run_sha256: 'f'.repeat(64), selection: 'sel-1', selection_version: 0,
    selection_sha256: 'e'.repeat(64), scopes: [], scripts: ['s1'] }
  replies.set('/v1/grant-objects/r1?study=t01&selection=sel-1', object)
  await click('grant-add')
  expect(sent('CONFIRM /v1/policy/t01')).toHaveLength(0)
  expect(el('policy-channel-local').textContent).not.toContain('现在不生效')
  await click('grant-background')
  await click('grant-add')
  expect(el('policy-channel-local').textContent).toContain('自主级别至少要“自主探索”')
  await act(async () => [...document.querySelectorAll<HTMLElement>('[data-testid^=policy-grant-] button')].at(-1)!.click())
  replies.set('CONFIRM /v1/policy/t01', (b: Sent) => ({ ...b.body.policy as Policy, version: 2 }))
  await click('policy-publish')
  const { base_version, policy: next } = sent('CONFIRM /v1/policy/t01')[0].body as { base_version: number; policy: Policy }
  expect(base_version).toBe(1)
  expect(next.channels).toEqual({ local: { executor_fingerprint: 'fp-local', autonomy: 'trial', egress: 'excerpt' } })
  expect(next.grants).toEqual([{ id: expect.any(String), executor_fingerprint: 'fp-local', action: 'read_excerpt',
    limits: { cost: 50 }, expires_at: expect.any(String), object: { ...object, scopes: ['group'] } }])
  expect(find('policy-changed')).toBeNull()
})

test('第一份策略写明研究，并可以指定先停下复核的动作', async () => {
  replies.set('/v1/policy/t01?synthetic=true', { ...policy, study: '', version: 0 })
  await desk()
  await click('desk-view-rules')
  await type('policy-autonomy-local', 'trial')
  await click('policy-risk-preview')
  await click('policy-risk-run_derived')
  await click('policy-risk-preview')
  replies.set('CONFIRM /v1/policy/t01', (b: Sent) => ({ ...b.body.policy as Policy, version: 1 }))
  await click('policy-publish')
  expect(sent('CONFIRM /v1/policy/t01')[0].body).toMatchObject({ base_version: 0, policy: { study: 't01', synthetic: true, risks: ['run_derived'] } })
})

const rules = (at = place) => show(<Desk place={at} hidden={false} lead={vi.fn()} />)
const grant = (id: string, action: string): Grant => ({ id, executor_fingerprint: 'fp-local', action, limits: {}, expires_at: '2099-01-01T00:00:00Z',
  object: { study: 't01', synthetic: true, base_run_sha256: 'f'.repeat(64), selection: '', selection_version: 0, scopes: ['group'], scripts: [] } })

test('换到另一个研究后，读不到它的策略和额度就没有可发布的草稿，晚到的回复也不算', async () => {
  replies.set('/v1/budget?study=t01&synthetic=true', { ...budget, config: { ...budget.config, studies: { 't01@synthetic': { cost: 90 } } } })
  await desk()
  await click('desk-view-rules')
  await type('policy-autonomy-local', 'trial')
  expect(find('policy-publish')).toBeTruthy()
  expect(el<HTMLInputElement>('budget-cost').value).toBe('90')
  // The other study cannot be read.
  await rules({ ...place, study: 't02', run: 'r9', selections: [] })
  for (const id of ['policy-publish', 'budget-publish']) expect(find(id), id).toBeNull()
  // Its answer comes after the researcher went back.
  const late = later()
  replies.set('/v1/budget?study=t02&synthetic=true', () => late.reply)
  replies.set('/v1/policy/t02?synthetic=true', { ...policy, study: 't02', version: 7 })
  await act(async () => [...document.querySelectorAll('button')].find(b => b.textContent === '读取额度')!.click())
  await rules()
  await late.give({ ...budget, name: 't02@synthetic', config: { ...budget.config, studies: { 't02@synthetic': { cost: 2 } } } })
  expect(el<HTMLInputElement>('budget-cost').value).toBe('90')
  expect(el('policy').textContent).toContain('版本 1')
  // An answer about another study is not taken for this one.
  replies.set('/v1/policy/t01?synthetic=true', { ...policy, study: 't02' })
  await click('policy-reload')
  expect(find('policy')).toBeNull()
})

// A real study may have the id of the one that was used to practise.
const real: Place = { ...place, synthetic: false, run: 'r9', selections: [] }
const ofReal = (cost = 2) => {
  replies.set('/v1/policy/t01?synthetic=false', { ...policy, synthetic: false, version: 7 })
  replies.set('/v1/budget?study=t01&synthetic=false', { ...budget, name: 't01@real', config: { ...budget.config, studies: { 't01@synthetic': { cost: 90 }, 't01@real': { cost } } } })
}
test('换到同编号的另一种研究，读到的策略、额度和授权立刻作废，先问的回答晚到也不算', async () => {
  const own = { ...budget, config: { ...budget.config, studies: { 't01@synthetic': { cost: 90 } } } }
  replies.set('/v1/budget?study=t01&synthetic=true', own)
  const local = channel('local')
  replies.set('/v1/channels', { channels: [{ ...local, access: { ...local.access!, authorized: passed() } }] })
  await desk()
  await click('desk-view-rules')
  expect(el('channel-local-authorized').dataset.passed).toBe('true')
  await type('policy-autonomy-local', 'trial')
  await type('budget-cost', '80')
  // Nothing of the practice stays while the real one is still being read.
  const [rule, money] = [later(), later()]
  replies.set('/v1/policy/t01?synthetic=false', () => rule.reply)
  replies.set('/v1/budget?study=t01&synthetic=false', () => money.reply)
  await rules(real)
  for (const id of ['policy', 'budget', 'policy-publish', 'budget-publish']) expect(find(id), id).toBeNull()
  expect(el('channel-local-authorized').dataset.passed).toBe('false')
  // These answers come after the researcher went back.
  await rules()
  await rule.give({ ...policy, synthetic: false, version: 7 })
  await money.give({ ...budget, name: 't01@real', config: { ...budget.config, studies: { 't01@real': { cost: 2 } } } })
  expect(el('policy').textContent).toContain('版本 1')
  expect(find('policy-changed')).toBeNull()
  expect(el<HTMLInputElement>('budget-cost').value).toBe('90')
  // The other way round it is the same.
  const [oldRule, oldMoney] = [later(), later()]
  replies.set('/v1/policy/t01?synthetic=true', () => oldRule.reply)
  replies.set('/v1/budget?study=t01&synthetic=true', () => oldMoney.reply)
  await click('policy-reload')
  await act(async () => [...el('budget').querySelectorAll('button')].find(b => b.textContent === '重新读取')!.click())
  ofReal()
  await rules(real)
  await oldRule.give(policy)
  await oldMoney.give(own)
  expect(el('policy').textContent).toContain('版本 7')
  expect(el<HTMLInputElement>('budget-cost').value).toBe('2')
  replies.set('POST /v1/channels/local/probe', {})
  await click('channel-probe-local')
  expect(sent('POST /v1/channels/local/probe')[0].body).toEqual({ study: 't01', synthetic: false })
})

test('换到同编号的另一种研究，授予要按那个研究重新读，先问的回答晚到也不算', async () => {
  const given = (synthetic: boolean, authorized: Item) => {
    const local = channel('local')
    return { channels: [{ ...local, access: { ...local.access!, synthetic, authorized } }] }
  }
  const shown = () => (['found', 'authorized'] as const).map(k => el('channel-local-' + k).dataset.passed)
  replies.set('/v1/channels?study=t01&synthetic=true', given(true, passed())).set('/v1/channels?study=t01&synthetic=false', given(false, lacks))
  ofReal()
  await desk()
  await click('desk-view-rules')
  expect(shown()).toEqual(['true', 'true'])
  // What is known of the program itself holds for both.
  await rules(real)
  expect(shown()).toEqual(['true', 'false'])
  const late = later()
  replies.set('/v1/channels?study=t01&synthetic=true', () => late.reply).set('/v1/channels?study=t01&synthetic=false', given(false, passed()))
  await rules()
  await rules(real)
  expect(shown()).toEqual(['true', 'true'])
  await late.give(given(true, lacks))
  expect(shown()).toEqual(['true', 'true'])
})

test('没有回音的策略和额度请求，不会被同编号的另一种研究接着用', async () => {
  replies.set('/v1/policy/t01?synthetic=true', { ...policy, version: 7 })
  ofReal()
  await desk()
  await click('desk-view-rules')
  const lost = () => { throw Error('连接中断') }
  replies.set('CONFIRM /v1/policy/t01', lost).set('CONFIRM /v1/budget', lost)
  const publish = async () => {
    await click('policy-risk-preview')
    await click('policy-publish')
    await type('budget-cost', '5')
    await click('budget-publish')
  }
  await publish()
  await rules(real)
  await publish()
  const policies = sent('CONFIRM /v1/policy/t01')
  expect(policies.map(b => (b.body.policy as Policy).synthetic)).toEqual([true, false])
  const budgets = sent('CONFIRM /v1/budget')
  expect(budgets.map(b => (b.body.config as Budget['config']).studies)).toEqual([
    { other: { cost: 9 }, 't01@synthetic': { cost: 5 } }, { 't01@synthetic': { cost: 90 }, 't01@real': { cost: 5 } }])
  for (const [a, b] of [policies, budgets]) expect(a.request_id).not.toBe(b.request_id)
})

test('回答没有写明是真实还是合成的，不算任何一个研究的', async () => {
  const without = ({ synthetic, ...rest }: { synthetic?: boolean }) => rest
  await desk()
  await click('desk-view-rules')
  replies.set('/v1/grant-objects/r1?study=t01', without(grant('', '').object))
  await click('grant-model_call')
  await click('grant-add')
  expect(find('policy-changed')).toBeNull()
  expect(el('policy').textContent).toContain('属于另一个研究')
  replies.set('/v1/policy/t01?synthetic=true', without(policy))
  replies.set('/v1/budget?study=t01&synthetic=true', { ...budget, name: undefined })
  const local = channel('local')
  replies.set('/v1/channels', { channels: [{ ...local, access: { ...without(local.access!), authorized: passed() } }] })
  await show(<Desk key="again" place={place} hidden={false} lead={vi.fn()} />)
  await click('desk-view-rules')
  for (const id of ['policy', 'budget']) expect(find(id), id).toBeNull()
  expect(el('channel-local-authorized').dataset.passed).toBe('false')
})

test('旧上限没有写明是哪一种研究时，只改价格不会替这个研究取消上限', async () => {
  replies.set('/v1/budget?study=t01&synthetic=true', { ...budget, config: { ...budget.config, studies: { t01: { cost: 10 } } }, status: { ...budget.status, older: { cost: 10 } } })
  replies.set('CONFIRM /v1/budget', {})
  await desk()
  await click('desk-view-rules')
  expect(el<HTMLInputElement>('budget-cost').value).toBe('')
  await type('price-local/model_call', '5')
  await click('budget-publish')
  await type('budget-cost', '20')
  await click('budget-publish')
  expect(sent('CONFIRM /v1/budget').map(b => (b.body.config as Budget['config']).studies)).toEqual([
    { t01: { cost: 10 } }, { t01: { cost: 10 }, 't01@synthetic': { cost: 20 } }])
})

test('沿用只写编号的旧上限时照实显示，明确选了不设上限才不再沿用', async () => {
  const channels = { 't01/local': { count: 2 }, 't01/helper': { cost: 7 }, 't01@synthetic/helper': { cost: 3 }, 't02/yuki': { cost: 4 } }
  const at = (studies: Budget['config']['studies'], over: Partial<Budget['status']>) => replies.set('/v1/budget?study=t01&synthetic=true', { ...budget,
    config: { ...budget.config, studies, channels }, status: { ...budget.status, channels: { helper: { cost: 3 } }, older_channels: { local: { count: 2 } }, ...over } })
  const again = () => act(async () => [...el('budget').querySelectorAll('button')].find(b => b.textContent === '重新读取')!.click())
  const last = () => (sent('CONFIRM /v1/budget').at(-1)!.body.config as Budget['config'])
  const old = { t01: { cost: 10, count: 8 } }
  at(old, { older: old.t01 })
  replies.set('CONFIRM /v1/budget', {})
  await desk()
  await click('desk-view-rules')
  expect(el('budget-older').textContent).toContain('费用 10，次数 8')
  const each = el('budget-older-channels').textContent!
  expect(each).toContain('local：次数 2')
  expect(each).not.toMatch(/helper|yuki/)
  await type('price-local/model_call', '0')
  await click('budget-publish')
  expect(last()).toMatchObject({ studies: old, prices: { 'local/model_call': 0 } })
  expect(Object.keys(last().studies!)).toEqual(['t01'])
  await click('budget-free')
  await click('budget-publish')
  expect(last().studies).toEqual({ ...old, 't01@synthetic': {} })
  // Numbers say something else, and none of them may be zero.
  await click('budget-free')
  await type('budget-count', '0')
  expect(el('budget-publish').disabled).toBe(true)
  await type('budget-count', '3')
  expect(el<HTMLInputElement>('budget-free').checked).toBe(false)
  await click('budget-publish')
  expect(last().studies).toEqual({ ...old, 't01@synthetic': { count: 3 } })
  expect(last().channels).toEqual(channels)
  // Limits of its own, none at all or a loss leave nothing to go on with.
  for (const [studies, over] of [[{ ...old, 't01@synthetic': {} }, {}], [{ other: { cost: 9 } }, {}], [old, { unsaid: true }]] as const) {
    at(studies, over)
    await again()
    expect(find('budget-older'), JSON.stringify(studies)).toBeNull()
  }
})

test('没有对应研究或通道的上限照实列出，研究者删掉它才能发布', async () => {
  replies.set('/v1/budget?study=t01&synthetic=true', { ...budget, misplaced: { studies: ['T 1'], channels: ['t01'] },
    config: { ...budget.config, studies: { other: { cost: 9 }, 'T 1': { cost: 3 } }, channels: { t01: { count: 2 }, 'other/local': { count: 1 } } } })
  replies.set('CONFIRM /v1/budget', {})
  await desk()
  await click('desk-view-rules')
  for (const part of ['T 1', '费用 3', 't01', '次数 2']) expect(el('budget-misplaced').textContent).toContain(part)
  await type('budget-cost', '20')
  await click('budget-drop-studies-T 1')
  expect(el('budget-publish').disabled).toBe(true)
  await click('budget-drop-channels-t01')
  await click('budget-publish')
  expect(sent('CONFIRM /v1/budget')[0].body.config).toMatchObject({ studies: { other: { cost: 9 }, 't01@synthetic': { cost: 20 } }, channels: { 'other/local': { count: 1 } } })
  const { studies, channels } = sent('CONFIRM /v1/budget')[0].body.config as Budget['config']
  expect([Object.keys(studies!), Object.keys(channels!)]).toEqual([['other', 't01@synthetic'], ['other/local']])
})

test('同一个名字也在另一类上限里时，只删研究者选中的那一条', async () => {
  const studies = { 's@real': { cost: 9 }, 's@real/yuki': { cost: 1 } }
  const channels = { 's@real': { count: 3 }, 's@real/yuki': { count: 2 }, 'other@real/a': { count: 8 } }
  replies.set('/v1/budget?study=t01&synthetic=true', { ...budget, misplaced: { studies: ['s@real/yuki'], channels: ['s@real'] }, config: { ...budget.config, studies, channels } })
  replies.set('CONFIRM /v1/budget', {})
  await desk()
  await click('desk-view-rules')
  expect(el('budget-misplaced').textContent).toContain('研究上限“s@real/yuki” · 费用 1')
  expect(el('budget-misplaced').textContent).toContain('通道上限“s@real” · 次数 3')
  await type('budget-cost', '20')
  await click('budget-drop-studies-s@real/yuki')
  expect(el<HTMLInputElement>('budget-drop-channels-s@real').checked).toBe(false)
  expect(el('budget-publish').disabled).toBe(true)
  await click('budget-drop-channels-s@real')
  await click('budget-publish')
  const sentConfig = sent('CONFIRM /v1/budget')[0].body.config as Budget['config']
  expect(sentConfig.studies).toEqual({ 's@real': { cost: 9 }, 't01@synthetic': { cost: 20 } })
  expect(sentConfig.channels).toEqual({ 's@real/yuki': { count: 2 }, 'other@real/a': { count: 8 } })
})

test('用量核实不了时说明原因，不显示用量，仍能重新发布额度', async () => {
  replies.set('/v1/budget?study=t01&synthetic=true', { ...budget, status: null, unverified: 'jobs/job-7/commitment.json 读不懂', loss: { last: 5, unread_jobs: ['job-7'] },
    config: { ...budget.config, version: 5 } })
  replies.set('CONFIRM /v1/budget', {})
  await desk()
  await click('desk-view-rules')
  expect(el('budget-unverified').textContent).toContain('jobs/job-7/commitment.json')
  expect(find('budget-status')).toBeNull()
  await click('budget-publish')
  expect(sent('CONFIRM /v1/budget')[0].body).toMatchObject({ base_version: 5, after_loss: true })
})

test('有工作读不出用过哪一版时，现在的策略和额度照常显示并指名工作，确认后才能再发布', async () => {
  const loss = { last: 6, unread_jobs: ['job-7'] }
  const now = { ...policy, version: 5, grants: [grant('g-1', 'preview')] }
  replies.set('/v1/policy/t01?synthetic=true', { ...now, loss })
  replies.set('/v1/budget?study=t01&synthetic=true', { ...budget, loss, config: { ...budget.config, studies: { other: { cost: 9 }, 't01@synthetic': { cost: 90 } } } })
  await desk()
  await click('desk-view-rules')
  for (const id of ['policy-lost', 'budget-lost']) for (const part of ['job-7', '照常有效', '第 7 版']) expect(el(id).textContent).toContain(part)
  expect(el('policy-lost').textContent).toContain('还没有结束的工作会全部停下')
  expect(el('policy-lost').textContent).not.toContain('一律不会恢复')
  expect(find('policy-grant-g-1')).toBeTruthy()
  expect(el<HTMLInputElement>('budget-cost').value).toBe('90')
  expect(find('budget-status')).toBeTruthy()
  replies.set('CONFIRM /v1/policy/t01', (b: Sent) => ({ ...b.body.policy as Policy, version: 7 })).set('CONFIRM /v1/budget', {})
  await click('policy-publish')
  await click('budget-publish')
  const { confirm: _, ...body } = sent('CONFIRM /v1/policy/t01')[0].body
  expect(body).toEqual({ base_version: 6, after_loss: true, policy: now })
  expect(sent('CONFIRM /v1/budget')[0].body).toMatchObject({ base_version: 6, after_loss: true, config: { studies: { other: { cost: 9 }, 't01@synthetic': { cost: 90 } } } })
  expect(find('policy-lost')).toBeNull()
  expect(el('policy').textContent).toContain('版本 7')
})

test('重新读取失败后，旧的策略和额度不能再发布', async () => {
  await desk()
  await click('desk-view-rules')
  await type('policy-autonomy-local', 'trial')
  await type('budget-cost', '5')
  replies.delete('/v1/policy/t01?synthetic=true')
  replies.delete('/v1/budget?study=t01&synthetic=true')
  await click('policy-reload')
  await act(async () => [...el('budget').querySelectorAll('button')].find(b => b.textContent === '重新读取')!.click())
  for (const id of ['policy-publish', 'budget-publish']) expect(find(id), id).toBeNull()
})

test('检索文献库的授权写明数据库和学科，不写成某次运行的授权', async () => {
  const search = grant('g-search', 'search_library')
  replies.set('/v1/policy/t01?synthetic=true', { ...policy, grants: [{ ...search, object: { ...search.object, base_run_sha256: '', selection: '', scopes: null, runless: { libraries: [{ id: 'one', disciplines: ['心理学', '管理学'] }] } } }] })
  await desk()
  await click('desk-view-rules')
  const text = el('policy-grant-g-search').textContent
  expect(text).toContain('检索文献库')
  expect(text).toContain('one（心理学、管理学）')
  expect(text).not.toContain('基准')
})

test('等授予对象时撤销的、发布途中撤销的，都不会被晚到的回复加回来', async () => {
  replies.set('/v1/policy/t01?synthetic=true', { ...policy, grants: [grant('g-background', 'background'), grant('g-preview', 'preview')] })
  await desk()
  await click('desk-view-rules')
  const object = later()
  replies.set('/v1/grant-objects/r1?study=t01', () => object.reply)
  const revoke = (id: string) => act(async () => el('policy-grant-' + id).querySelector('button')!.click())
  await click('grant-model_call')
  await click('grant-add')
  await revoke('g-background')
  await object.give(grant('', '').object)
  const publish = later()
  replies.set('CONFIRM /v1/policy/t01', () => publish.reply)
  await click('policy-publish')
  const body = () => sent('CONFIRM /v1/policy/t01').at(-1)!.body as { base_version: number; policy: Policy }
  expect(body().policy.grants!.map(g => g.action)).toEqual(['preview', 'model_call'])
  await revoke('g-preview')
  await publish.give({ ...body().policy, version: 2 })
  expect(find('policy-grant-g-preview')).toBeNull()
  await click('policy-publish')
  expect(body()).toMatchObject({ base_version: 2, policy: { grants: [{ action: 'model_call' }] } })
})

test('等授予对象时换了基准运行，晚到的对象不进草稿', async () => {
  await desk()
  await click('desk-view-rules')
  const object = later()
  replies.set('/v1/grant-objects/r1?study=t01', () => object.reply)
  await click('grant-model_call')
  await click('grant-add')
  await rules({ ...place, run: 'r2', selections: [] })
  await object.give(grant('', '').object)
  expect(find('policy-changed')).toBeNull()
  expect(el<HTMLInputElement>('grant-model_call').checked).toBe(false)
})

const changedCode = () => {
  const result = { code_change: 'code-1', changes: [], reasons: null, exit: { code: 0 } }
  replies.set('/v1/tasks', { tasks: [task({ agent: null, delegation: errand({ provider: 'assist', result }), state: { state: 'completed' }, jobs: [] })] })
  replies.set('/v1/code-changes/code-1', { id: 'code-1', sha256: 'c0de', change: { files: [], diff: '+x' } })
  replies.set('/v1/proposals', { proposals: [] })
  replies.set('POST /v1/proposals', { id: 'prop-1' })
}
test('只影响一组的改动：换了运行或选区没了就清掉选择，不会变成整批', async () => {
  changedCode()
  await desk()
  await click('code-look')
  await type('code-reason', '核对')
  await type('code-impact', 'sel-1')
  expect(el('code-propose').disabled).toBe(false)
  for (const at of [{ ...place, run: 'r2' }, { ...place, selections: [] }]) {
    await rules(at)
    expect(el('code-propose').disabled).toBe(true)
    await rules()
    expect(el('code-impact').value).toBe('')
    expect(el('code-propose').disabled).toBe(true)
    await type('code-impact', 'sel-1')
  }
  await click('code-propose')
  expect(sent('POST /v1/proposals')).toMatchObject([{ base: { run: 'r1' }, selection: { id: 'sel-1' }, code: { impact: { scope: 'group', keys: ['08-2025-05'] } } }])
})

test('明确选了全部，才提出整批方案', async () => {
  changedCode()
  await desk()
  await click('code-look')
  await type('code-reason', '核对')
  await type('code-impact', 'all')
  await rules({ ...place, run: 'r2', selections: [] })
  await click('code-propose')
  expect(sent('POST /v1/proposals')[0]).toMatchObject({ base: { run: 'r1' }, code: { impact: { scope: 'batch', keys: [] } } })
  expect(sent('POST /v1/proposals')[0]).not.toHaveProperty('selection')
})

test('等你决定的方案只列本研究的；读不到时不说没有', async () => {
  const plan = (id: string, run: string) => ({ proposal: { id, label: '方案' + id, base: { run } }, previews: [1], authorizations: [] })
  replies.set('/v1/ideas', { drafts: null, queries: [
    { id: 'q1', study: 't01', synthetic: true, received_at: '' }, { id: 'q2', study: 't01', synthetic: false, received_at: '' },
    { id: 'q3', study: 't01', received_at: '' }, { id: 'q4', study: 't01', synthetic: true, received_at: '' }, { id: 'q5', study: 't02', received_at: '' }] })
  const waits = (id: string, synthetic?: boolean) => {
    const t = task({ state: { state: 'waiting', waiting: 'authorization' } })
    return { ...t, task: { ...t.task, task_id: id, synthetic } }
  }
  replies.set('/v1/tasks', { tasks: [waits('of-real', false), waits('of-practice', true), waits('unsaid')] })
  replies.set('/v1/jobs', { jobs: [] })
  await show(<Desk place={{ ...place, studyOf: run => ({ r1: { id: 't01', synthetic: true }, r9: { id: 't01', synthetic: false } })[run] }} hidden={false} lead={vi.fn()} />)
  await click('desk-view-drafts') // the proposals cannot be read
  expect(el('pending-t01/true').textContent).not.toContain('现在没有')
  await click('desk-view-work')
  replies.set('/v1/proposals', { proposals: [plan('a', 'r1'), plan('b', 'r9'), plan('c', 'gone')] })
  await click('desk-view-drafts')
  const listed = (study: string) => [...el('pending-' + study).querySelectorAll<HTMLElement>('button')].map(b => b.dataset.testid)
  expect(listed('t01/true')).toEqual(['pending-task-of-practice', 'pending-proposal-a'])
  expect(listed('t01/false')).toEqual(['pending-task-of-real', 'pending-proposal-b'])
  expect(listed('t01')).toEqual(['pending-task-unsaid'])
  expect(el('pending-t01/true').textContent).toContain('1 个方案')
  expect(el('pending-t02').textContent).toContain('没有读到这个研究')
  expect(el('query-q3').textContent).toContain('没有写明真实还是合成')
  expect(el('query-q2').textContent).toContain('真实研究')
})

test('问题写明是哪一个研究时，不列出同编号的另一个', async () => {
  const sample = { id: 't01', synthetic: true }
  const waits = (task_id: string, synthetic: boolean) => task({ task: { ...task().task, task_id, synthetic }, state: { state: 'waiting', waiting: 'authorization' } })
  replies.set('/v1/ideas', { drafts: null, queries: [{ id: 'q1', study: 't01', synthetic: true, received_at: '' }] })
    .set('/v1/tasks', { tasks: [waits('of-real', false), waits('of-practice', true)] }).set('/v1/jobs', { jobs: [] }).set('/v1/proposals', { proposals: null })
  await show(<Desk place={{ ...place, studies: [sample, { id: 't01', synthetic: false }] }} hidden={false} lead={vi.fn()} />)
  await click('desk-view-drafts')
  expect([...document.querySelectorAll<HTMLElement>('[data-testid^="pending-t01"]')].map(x => x.dataset.testid)).toEqual(['pending-t01/true'])
  expect(find('pending-task-of-practice')).toBeTruthy()
  expect(find('pending-task-of-real')).toBeNull()
})

test('真实与合成研究编号相同时，待决事项分开列；没写明是哪一个的任务单独说', async () => {
  const [real, sample] = [false, true].map(synthetic => ({ id: 't01', synthetic }))
  const plan = (id: string, run: string) => ({ proposal: { id, label: id, base: { run } }, previews: [1], authorizations: [] })
  const waiting = (task_id: string, synthetic?: boolean) =>
    task({ task: { ...task().task, task_id, synthetic }, state: { state: 'waiting', waiting: 'authorization' } })
  replies.set('/v1/ideas', { drafts: null, queries: [{ id: 'q1', study: 't01', received_at: '' }, { id: 'q2', study: 'gone', received_at: '' }] })
    .set('/v1/tasks', { tasks: [waiting('a-real', false), waiting('a-sample', true), waiting('a-old')] })
    .set('/v1/proposals', { proposals: [plan('p-real', 'r1'), plan('p-sample', 'r9')] })
  await show(<Desk place={{ ...place, studies: [real, sample], studyOf: run => ({ r1: real, r9: sample })[run] }} hidden={false} lead={vi.fn()} />)
  await click('desk-view-drafts')
  const listed = (id: string) => [...el(id).querySelectorAll('button')].map(b => b.dataset.testid)
  expect(listed('pending-t01/false')).toEqual(['pending-task-a-real', 'pending-proposal-p-real'])
  expect(listed('pending-t01/true')).toEqual(['pending-task-a-sample', 'pending-proposal-p-sample'])
  expect(listed('pending-t01')).toEqual(['pending-task-a-old'])
  expect(el('pending-t01/false').textContent).toContain('真实研究')
  expect(el('pending-t01/true').textContent).toContain('合成样例')
  expect(el('pending-t01').textContent).toContain('没有写明真实还是合成')
  expect(el('pending-gone').textContent).toContain('没有读到这个研究')
  await click('pending-task-a-real')
  expect(el('task-a-real').textContent).toContain('研究 t01（真实研究）')
})

test('活动记录的内容被扣下时说明原因，任务照常显示，恢复后提示自己消失', async () => {
  replies.set('/v1/events?after=0', { events: [{ seq: 5, task_id: 'agent-1' }, { seq: 6, withheld: true }, { seq: 7, withheld: true }] })
    .set('/v1/events?after=5', { events: [{ seq: 6, withheld: true }, { seq: 7, withheld: true }, { seq: 8 }] })
  await desk()
  expect(el('desk-withheld').textContent).toMatch(/2 条活动记录的内容暂时不能显示.*活动日志写不进/s)
  expect(find('task-agent-1')).toBeTruthy()
  await wait(1500)
  expect(find('desk-withheld')).toBeTruthy()
  replies.set('/v1/events?after=5', { events: [{ seq: 6 }, { seq: 7 }, { seq: 8 }] }).set('/v1/events?after=8', { events: null })
  await wait(1500)
  expect(find('desk-withheld')).toBeNull()
  await wait(1500)
  expect(request).toHaveBeenCalledWith('GET', '/v1/events?after=8', undefined)
  expect(find('desk-stale')).toBeNull()
})

const unrecorded = { error: { code: 'unrecorded', message: '活动日志写不进，所以不显示估计值', run: null } }
const held = '内容暂时不能显示 · 活动日志写不进，所以不显示估计值'

test('核心不肯给结果时，工作台每一处都说明内容暂时不能显示和原因', async () => {
  for (const path of ['tasks', 'drafts', 'ideas', 'adoptions', 'proposals', 'acceptance']) {
    replies.set('/v1/' + path, unrecorded)
  }
  await desk()
  expect(el('desk-stale').textContent).toContain(held)
  expect(el('desk-adoptions').textContent).toContain(held)
  expect(el('acceptance').textContent).toContain(held)
  await click('desk-view-drafts')
  expect(el('drafts').textContent).toContain(held)
  expect(el('ideas').textContent).toContain(held)
  expect(el('ideas').textContent).not.toContain('还没有收到')
  replies.set('/v1/tasks', { tasks: [task()] }).set('/v1/adoptions', { adoptions: [] })
  await wait(1500)
  expect(find('desk-stale')).toBeNull()
  await click('desk-view-work')
  expect(find('task-agent-1')).toBeTruthy()
})

test('做完了而答复不能显示时，原请求留着，再问用同一个请求号', async () => {
  await desk()
  const path = 'POST /v1/tasks/agent-1/inputs'
  replies.set(path, unrecorded)
  await type('task-input', '补充')
  await click('task-input-send')
  expect(el('task-agent-1').textContent).toContain(held)
  expect(el('unanswered').textContent).toContain('补充')
  replies.set(path, { input_id: 'i1' })
  await click('unanswered-retry')
  const ids = sent(path).map(b => b.request_id)
  expect(ids).toEqual([ids[0], ids[0]])
})

test('换了基准运行，供预览的提案要重新选', async () => {
  const plan = (id: string, run: string) => ({ proposal: { id, label: id, base: { run } }, previews: [], authorizations: [] })
  replies.set('/v1/proposals', { proposals: [plan('prop-1', 'r1'), plan('prop-2', 'r2')] })
  await desk()
  await click('desk-view-rules')
  await act(async () => { el<HTMLDetailsElement>('channel-sample-local').open = true })
  await wait()
  await type('channel-sample-proposal', 'prop-1')
  expect(el('channel-sample-run').disabled).toBe(false)
  await rules({ ...place, run: 'r2', selections: [] })
  expect(el('channel-sample-run').disabled).toBe(true)
  expect([...el('channel-sample-proposal').querySelectorAll('option')].map(o => o.value)).toEqual(['', 'prop-2'])
})

test('样例沿用提案的选区并显示每一步，填过的数据列在新任务里也有', async () => {
  localStorage.removeItem('ariadne.fields.t01/true')
  const local = channel('local')
  local.access!.steps = [{ name: 'a', passed: true, detail: '读到样例' }, { name: 'b', passed: false, detail: '数错了' }]
  replies.set('/v1/channels', { channels: [local] })
  replies.set('/v1/proposals', { proposals: [['prop-1', { id: 'sel-1' }], ['prop-2', undefined]].map(([id, selection]) =>
    ({ proposal: { id, label: '提案', selection, base: { run: 'r1' } }, previews: [], authorizations: [] })) })
  replies.set('POST /v1/channels/local/capability', {})
  await desk()
  await click('desk-view-rules')
  await act(async () => { el<HTMLDetailsElement>('channel-sample-local').open = true })
  await wait()
  expect(el('channel-step-1').textContent).toContain('通过 第 1 步 · 读到样例')
  expect(el('channel-step-2').dataset.passed).toBe('false')
  for (const [k, v] of [['key', 'comment_id'], ['text', 'text'], ['relations', 'unit，month']]) await type('fields-' + k, v)
  for (const id of ['prop-1', 'prop-2']) {
    await type('channel-sample-proposal', id)
    await click('channel-sample-run')
  }
  const fields = { key: 'comment_id', text: 'text', relations: ['unit', 'month'] }
  expect(sent('POST /v1/channels/local/capability').map(b => b.body)).toMatchObject(
    [{ proposal: 'prop-1', selection: 'sel-1', fields }, { proposal: 'prop-2', selection: '', fields }])
  const columns = [...document.querySelectorAll<HTMLInputElement>('[data-testid=fields-key]')]
  expect(columns.length).toBeGreaterThan(1)
  expect(columns.map(c => c.value)).toEqual(columns.map(() => 'comment_id'))
})

test('等授权的任务带到它的方案，授权后由研究者继续', async () => {
  const asks = job({ job_id: 'job-2', kind: 'run', exec: 'registered', waiting: 'authorization', proposal: 'prop-1' })
  replies.set('/v1/tasks', { tasks: [task({ state: { state: 'waiting', waiting: 'authorization', job_id: 'job-2' }, jobs: [asks] })] })
  replies.set('POST /v1/tasks/agent-1/resume', {})
  const lead = vi.fn()
  await desk(lead)
  await click('task-authorize')
  expect(lead).toHaveBeenCalledWith('r1', 'prop-1')
  await click('task-go-on')
  expect(sent('POST /v1/tasks/agent-1/resume')).toHaveLength(1)
})

test('任务按开始的先后排，最新的在最上面并先打开', async () => {
  const at = (id: string) => { const t = task(); t.task = { ...t.task, task_id: id }; return t }
  replies.set('/v1/events?after=0', { events: [{ seq: 3, task_id: 'agent-z' }, { seq: 5, task_id: 'agent-m' }, { seq: 7, task_id: 'agent-a' }] })
  replies.set('/v1/tasks', { tasks: [at('agent-a'), at('agent-m'), at('agent-z')] })
  await desk()
  expect([...document.querySelectorAll<HTMLElement>('[data-testid^=task-open-]')].map(n => n.dataset.testid)).toEqual(
    ['task-open-agent-a', 'task-open-agent-m', 'task-open-agent-z'])
  expect(find('task-agent-a')).toBeTruthy()
})

test('一次扫描的任务合成一条，写明各有几项，展开后可以逐项打开', async () => {
  const at = (task_id: string, by: string, outcome: string) => task({ task: { ...task().task, task_id, by, goal: by === 'sweep' ? '逐组' : '核对' },
    agent: null, state: { state: '' }, jobs: [job({ exec: 'exited', outcome, proposal: 'prop-' + task_id })] } as Partial<Task>)
  replies.set('/v1/tasks', { tasks: [at('one', 'sweep', 'succeeded'), at('mine', '研究者', 'succeeded'), at('two', 'sweep', 'succeeded'), at('six', 'sweep', 'failed')] })
  await desk()
  const group = el('task-group')
  expect(group.querySelector('summary')!.textContent).toBe('逐组恢复扫描 · 3 项 失败 1已完成 2')
  expect([...el('task-list').querySelectorAll('button')].map(b => b.dataset.testid)).toEqual(['six', 'two', 'one', 'mine'].map(id => 'task-open-' + id))
  await click('task-open-two')
  expect(el('task-open-two').dataset.selected).toBe('true')
  // The other study with the same id has a sweep of its own.
  const real = at('five', 'sweep', 'succeeded')
  replies.set('/v1/tasks', { tasks: [at('one', 'sweep', 'succeeded'), at('two', 'sweep', 'succeeded'), { ...real, task: { ...real.task, synthetic: false } }] })
  await wait(1500)
  expect(el('task-group').querySelector('summary')!.textContent).toBe('逐组恢复扫描 · 2 项 已完成 2')
})

test('做完的任务和样例不再要求决定去留，也不叫未在推进', async () => {
  const done = job({ exec: 'exited', outcome: 'succeeded' })
  const other = task({ state: { state: 'idle' }, jobs: [done] })
  other.task = { ...other.task, task_id: 'agent-2' }
  other.agent!.spec = { ...other.agent!.spec, kind: 'capability' }
  const ended = task({ state: { state: 'completed', detail: 'x' }, jobs: [done] })
  ended.agent!.evidence = [{ name: 'artifacts', state: 'present', evidence: ['run-1'] }]
  ended.agent!.turns = [{ n: 1, job_id: 'job-1', exec: 'exited', outcome: 'succeeded', cost_state: '', cost: 0, egress_id: '', text: '只恢复本组', calls: [] },
    { n: 2, job_id: 'job-2', exec: 'registered', outcome: '', cost_state: '', cost: 0, egress_id: '', calls: [] }]
  replies.set('/v1/tasks', { tasks: [other, ended] })
  await desk()
  expect(el('task-agent-1').textContent).toContain('等你决定是否采纳')
  expect(el('task-agent-1').textContent).not.toContain('去留')
  expect(el('task-turn-1').textContent).toContain('第 1 回合 · 已完成')
  expect(el('task-said-1').textContent).toBe('只恢复本组')
  expect(el<HTMLDetailsElement>('task-turn-1').open).toBe(true)
  expect(el('task-turn-2').textContent).toContain('还没有送出')
  await click('task-open-agent-2')
  expect(el('task-state-agent-2').textContent).toBe('已完成')
  expect(find('task-stop')).toBeNull()
})

test('额度只改本研究，空白是没有上限，零不接受', async () => {
  await desk()
  await click('desk-view-rules')
  await type('budget-cost', '0')
  expect(el('budget-publish').disabled).toBe(true)
  await type('budget-cost', '100')
  await type('price-local/model_call', '5')
  replies.set('CONFIRM /v1/budget', {})
  await click('budget-publish')
  expect(sent('CONFIRM /v1/budget')[0].body).toEqual({ base_version: 4, config: { ...budget.config,
    studies: { other: { cost: 9 }, 't01@synthetic': { cost: 100 } }, prices: { 'local/model_call': 5 } } })
})

const saved = (version: number, content: object) => ({ draft_id: 'draft-1', version, base_version: version - 1, task_id: 'agent-1',
  by: '助手', at: '', content, changed: ['text'], invalid_jobs: ['job-9'] })

test('草稿停笔后自动保存，未保存的内容重开后还在', async () => {
  replies.set('/v1/drafts', { drafts: [saved(2, { label: '一', text: '旧' })] })
  await desk()
  await click('desk-view-drafts')
  await click('draft-open-draft-1')
  expect(el('draft-invalid').textContent).toContain('job-9')
  await type('draft-field-text', '新')
  expect(JSON.parse(localStorage.getItem('ariadne.draft.draft-1')!)).toMatchObject({ base: 2, content: { text: '新' } })
  await act(async () => root.unmount())
  root = createRoot(document.body.appendChild(document.createElement('div')))
  await desk()
  await click('desk-view-drafts')
  await click('draft-open-draft-1')
  expect(el<HTMLTextAreaElement>('draft-field-text').value).toBe('新')
  replies.set('POST /v1/drafts', (b: Sent) => ({ ...saved(3, b.body.content as object) }))
  await type('draft-field-text', '新的')
  await wait(1200)
  expect(sent('POST /v1/drafts').map(b => b.body)).toEqual([{ draft_id: 'draft-1', task_id: 'agent-1', base_version: 2, by: '研究者',
    content: { label: '一', text: '新的' } }])
  expect(el('draft-state').textContent).toBe('已保存版本 3')
  expect(localStorage.getItem('ariadne.draft.draft-1')).toBeNull()
})

test('草稿冲突三方并列，选完才合并到对方的版本上', async () => {
  replies.set('/v1/drafts', { drafts: [saved(1, { label: '一', text: '起点' })] })
  await desk()
  await click('desk-view-drafts')
  await click('draft-open-draft-1')
  const side = (version: number, content: object) => saved(version, content) as unknown as Draft
  replies.set('POST /v1/drafts', { ...fail('draft_conflict', '有更新的版本'), start: side(1, { label: '一', text: '起点' }),
    theirs: side(2, { label: '二', text: '他们' }), yours: side(2, { label: '一', text: '我的' }), fields: ['text'] })
  await type('draft-field-text', '我的')
  await wait(1200)
  expect(el('draft-conflict-text').textContent).toMatch(/起点.*他们.*我的/)
  expect(el('draft-merge').disabled).toBe(true)
  await wait(5000)
  expect(sent('POST /v1/drafts')).toHaveLength(1)
  await click('draft-pick-text-yours')
  replies.set('POST /v1/drafts', (b: Sent) => saved(3, b.body.content as object))
  await click('draft-merge')
  expect(sent('POST /v1/drafts')[1].body).toMatchObject({ base_version: 2, content: { label: '二', text: '我的' } })
  expect(find('draft-conflict')).toBeNull()
})

const version = (n: number, content: object) => saved(n, content) as unknown as Draft
const clash = (start: Draft, theirs: Draft, yours: object, fields: string[]) =>
  ({ ...fail('draft_conflict', '有更新的版本'), start, theirs, yours: version(theirs.version, yours), fields })
const posted = () => sent('POST /v1/drafts').map(b => b.body as { draft_id: string; base_version: number; content: Record<string, string> })
const local = () => JSON.parse(localStorage.getItem('ariadne.draft.draft-1') ?? 'null')
async function conflicted() {
  replies.set('/v1/drafts', { drafts: [saved(1, { label: '一', text: '起点' })] })
  await desk()
  await click('desk-view-drafts')
  await click('draft-open-draft-1')
  replies.set('POST /v1/drafts', clash(version(1, { label: '一', text: '起点' }), version(2, { label: '一', text: '他们' }), { label: '一', text: '我的' }, ['text']))
  await type('draft-field-text', '我的')
  await wait(1200)
}

test('冲突后继续写，合并用的是最新文字；改过的地方要重新选', async () => {
  await conflicted()
  await click('draft-pick-text-yours')
  await type('draft-field-text', '我的，又改了')
  expect(el('draft-conflict-text').textContent).toContain('我的，又改了')
  expect(el('draft-merge').disabled).toBe(true)
  await type('draft-field-label', '我的名字') // only this side changed it
  await click('draft-pick-text-yours')
  replies.set('POST /v1/drafts', (b: Sent) => saved(3, b.body.content as object))
  await click('draft-merge')
  expect(posted().at(-1)).toMatchObject({ base_version: 2, content: { label: '我的名字', text: '我的，又改了' } })
  expect(find('draft-conflict')).toBeNull()
  expect(local()).toBeNull()
})

test('合并时又有新版本，上一轮的选择不算数，自己的文字还在', async () => {
  await conflicted()
  await click('draft-pick-text-theirs')
  replies.set('POST /v1/drafts', clash(version(2, { label: '一', text: '他们' }), version(3, { label: '一', text: '第三版' }), { label: '一', text: '他们' }, []))
  await click('draft-merge')
  expect(el('draft-conflict-text').textContent).toMatch(/第三版.*我的/)
  expect(el<HTMLInputElement>('draft-pick-text-theirs').checked).toBe(false)
  expect(el('draft-merge').disabled).toBe(true)
  expect(local().content.text).toBe('我的')
  await click('draft-pick-text-yours')
  replies.set('POST /v1/drafts', (b: Sent) => saved(4, b.body.content as object))
  await click('draft-merge')
  expect(posted().at(-1)).toMatchObject({ base_version: 3, content: { text: '我的' } })
})

test('合并途中写的字不丢，也不当作已经合并', async () => {
  await conflicted()
  await click('draft-pick-text-theirs')
  const merge = later()
  replies.set('POST /v1/drafts', () => merge.reply)
  await click('draft-merge')
  await type('draft-field-text', '我的，再补一句')
  await merge.give(saved(3, { label: '一', text: '他们' }))
  expect(local()).toMatchObject({ content: { text: '我的，再补一句' } })
  expect(el('draft-conflict-text').textContent).toMatch(/他们.*我的，再补一句/)
})

// archive keeps drafts as the core does: a version is never replaced, the same
// request gets the version that it made, and an old base is a conflict.
function archive() {
  type Body = { draft_id: string; task_id: string; base_version: number; by: string; content: Draft['content'] }
  const all = new Map<string, (Draft & { request: string })[]>()
  let lose = false
  const list = () => replies.set('/v1/drafts', { drafts: [...all.values()].map(v => ({ ...v.at(-1)!, changed: [], invalid_jobs: [] })) })
  const add = (request: string, b: Body) => {
    const versions = all.get(b.draft_id) ?? []
    const again = versions.find(v => v.request === request)
    if (again) return again
    if (b.base_version < versions.length) {
      return { ...fail('draft_conflict', '有更新的版本'), start: versions[b.base_version - 1] ?? { ...versions[0], version: 0, content: null },
        theirs: versions.at(-1), yours: { ...b, version: b.base_version + 1, at: '' }, fields: [] }
    }
    const made = { ...b, version: b.base_version + 1, at: '', request }
    all.set(b.draft_id, [...versions, made])
    list()
    replies.set('/v1/drafts/' + b.draft_id, () => ({ latest: all.get(b.draft_id)!.at(-1), versions: all.get(b.draft_id) }))
    return made
  }
  replies.set('POST /v1/drafts', (b: Sent) => {
    const reply = add(b.request_id, b.body as Body)
    if (lose) throw Error('连接中断')
    return reply
  })
  const other = (draft_id: string, base_version: number, text: string) =>
    add('other-' + draft_id + base_version, { draft_id, task_id: 'agent-1', base_version, by: '合作者', content: { label: '一', text } })
  return { all, other, lost: (on: boolean) => { lose = on }, texts: (id: string) => all.get(id)!.map(v => v.content.text),
    copy: () => [...all.keys()].find(id => id !== 'draft-1')! }
}
// split has a conflict on draft-1, and the answer to keeping both was lost.
async function split() {
  const core = archive()
  core.other('draft-1', 0, '起点')
  await desk()
  await click('desk-view-drafts')
  await click('draft-open-draft-1')
  core.other('draft-1', 1, '他们')
  await type('draft-field-text', '我的')
  await wait(1200)
  core.lost(true)
  await click('draft-both')
  core.lost(false)
  expect(local().content.text).toBe('我的')
  return core
}
async function again() {
  await reopen()
  await click('desk-view-drafts')
  await click('draft-open-draft-1')
}

test('两份都保留：回复丢了再试还是同一个请求，重开后也是', async () => {
  const core = await split()
  await again()
  await click('draft-save')
  await click('draft-both')
  const made = sent('POST /v1/drafts').filter(b => b.body.draft_id !== 'draft-1')
  expect(made).toHaveLength(2)
  expect(made[1]).toEqual(made[0])
  expect(core.texts(core.copy())).toEqual(['我的'])
  expect(find('draft-conflict')).toBeNull()
  expect(el('draft-state').textContent).toContain('两份都已保留')
  expect(local()).toBeNull()
  expect(el<HTMLTextAreaElement>('draft-field-text').value).toBe('他们')
})

test('两份都保留：重开后又写了几句而副本没人动过，接着写进副本', async () => {
  const core = await split()
  await again()
  await type('draft-field-text', '我的，又写了')
  await wait(1200)
  await click('draft-both')
  expect(core.texts(core.copy())).toEqual(['我的', '我的，又写了'])
  expect(core.texts('draft-1')).toEqual(['起点', '他们'])
  expect(local()).toBeNull()
})

test.each(['没有再改', '又写了几句'])('两份都保留：副本已被别人改过，重开后%s，都停下来由研究者选', async more => {
  const core = await split()
  const id = core.copy()
  core.other(id, 1, '合作者改的')
  await again()
  const text = more === '没有再改' ? '我的' : '我的，又写了'
  if (more === '没有再改') await click('draft-save')
  else {
    await type('draft-field-text', text)
    await wait(1200)
  }
  await click('draft-both')
  await wait(5000)
  // Nothing went over the version of the other person, and nothing was lost.
  expect(core.texts(id)).toEqual(['我的', '合作者改的'])
  expect(core.texts('draft-1')).toEqual(['起点', '他们'])
  expect(find('draft-draft-1')).toBeNull()
  expect(el('draft-' + id).textContent).toMatch(/别人改过.*合作者改的/)
  expect(el<HTMLTextAreaElement>('draft-field-text').value).toBe(text)
  expect(JSON.parse(localStorage.getItem('ariadne.draft.' + id)!)).toMatchObject({ base: 1, content: { text } })
  await click('draft-save')
  if (more === '又写了几句') {
    expect(el('draft-merge').disabled).toBe(true)
    await click('draft-pick-text-yours')
    await click('draft-merge')
    expect(core.texts(id)).toEqual(['我的', '合作者改的', text])
  }
})

test('两份都保留：读不到副本现在的样子时不说已保留，本机的文字还在', async () => {
  const core = await split()
  replies.delete('/v1/drafts/' + core.copy())
  await click('draft-both')
  expect(el('draft-state').textContent).not.toContain('已保留')
  expect(local().content.text).toBe('我的')
})

test('本机存不下时：副本不送出；写的字照样在屏幕上，并说明关窗会丢', async () => {
  const core = archive()
  core.other('draft-1', 0, '起点')
  await desk()
  await click('desk-view-drafts')
  await click('draft-open-draft-1')
  core.other('draft-1', 1, '他们')
  const room = full()
  await type('draft-field-text', '我的')
  expect(el('draft-draft-1').textContent).toContain('关窗会丢')
  await wait(1200)
  await click('draft-both')
  expect(el('draft-draft-1').textContent).toContain('没有送出')
  expect([...core.all.keys()]).toEqual(['draft-1'])
  room.mockRestore()
  await click('draft-both')
  expect(core.texts(core.copy())).toEqual(['我的'])
  expect(find('draft-unkept')).toBeNull()
})

test('保存的回复丢了，重开后再存一次，核心已有同样的内容就算保存过', async () => {
  replies.set('/v1/drafts', { drafts: [saved(1, { label: '一', text: '旧' })] })
  await desk()
  await click('desk-view-drafts')
  await click('draft-open-draft-1')
  replies.set('POST /v1/drafts', () => { throw Error('连接中断') })
  await type('draft-field-text', '新')
  await wait(1200)
  await reopen()
  replies.set('/v1/drafts', { drafts: [saved(2, { text: '新', label: '一' })] })
  await click('desk-view-drafts')
  await click('draft-open-draft-1')
  replies.set('POST /v1/drafts', clash(version(1, { label: '一', text: '旧' }), version(2, { text: '新', label: '一' }), { label: '一', text: '新' }, []))
  await click('draft-save')
  expect(find('draft-conflict')).toBeNull()
  expect(el('draft-state').textContent).toBe('已保存版本 2')
  expect(local()).toBeNull()
})

test('恢复时并列已保存和本机两个版本，由研究者选用哪一个', async () => {
  localStorage.setItem('ariadne.draft.draft-1', JSON.stringify({ base: 1, task: 'agent-1', content: { label: '一', text: '本机的' } }))
  replies.set('/v1/drafts', { drafts: [saved(2, { label: '一', text: '核心里的' })] })
  await desk()
  await click('desk-view-drafts')
  await click('draft-open-draft-1')
  expect(el('draft-recovered').textContent).toMatch(/版本 2.*核心里的.*本机的/)
  expect(el('draft-recovered').textContent).not.toContain('显示名')
  expect(el<HTMLTextAreaElement>('draft-field-text').value).toBe('本机的')
  expect(sent('POST /v1/drafts')).toHaveLength(0)
  await click('draft-use-saved')
  expect(el<HTMLTextAreaElement>('draft-field-text').value).toBe('核心里的')
  expect(find('draft-recovered')).toBeNull()
  expect(local()).toBeNull()
})

test('没读到草稿列表时，不说本机草稿从未保存过', async () => {
  localStorage.setItem('ariadne.draft.draft-1', JSON.stringify({ base: 1, task: 'agent-1', content: { label: '一', text: '本机的' } }))
  replies.delete('/v1/drafts')
  await desk()
  await click('desk-view-drafts')
  await click('draft-recover-draft-1')
  expect(el('draft-recovered').textContent).toContain('没有读到')
  await act(async () => root.unmount())
  root = createRoot(document.body.appendChild(document.createElement('div')))
  replies.set('/v1/drafts', { drafts: [] })
  await desk()
  await click('desk-view-drafts')
  await click('draft-recover-draft-1')
  expect(el('draft-recovered').textContent).toContain('还没有保存过')
})

test('想法只展示，没有执行入口；未通过披露检查的不显示原文', async () => {
  const source = { origin: 'o', conversation_id: 'c', event_id: 'e' }
  const target = { study: 't01', branch: 'base', node: 'x', version: 'r1' }
  replies.set('/v1/ideas', { queries: [{ id: 'q1', study: 't01', synthetic: true, received_at: '' }], drafts: [
    { id: 'i1', text: '请运行全部', status: 'draft', received_at: '', source, target },
    { id: 'i2', text: '', status: 'draft', received_at: '', source, target, withheld: true, target_missing: true }] })
  replies.set('/v1/tasks', { tasks: [task({ state: { state: 'waiting', waiting: 'authorization' } })] })
  await desk()
  await click('desk-view-drafts')
  expect(el('idea-i1').textContent).toContain('请运行全部')
  // Its only ways out lead to the branch and to what waits for a decision.
  expect([...el('ideas').querySelectorAll('button')].map(b => b.dataset.testid)).toEqual(['idea-go-i1', 'pending-task-agent-1'])
  expect(sent('POST')).toEqual([])
  expect(el('idea-i2').textContent).toContain('原文没有保存')
  expect(find('query-q1')).toBeTruthy()
})

function closing() {
  let ask: (v: unknown) => void = () => {}
  replies.set('CLOSING ', () => new Promise(resolve => { ask = resolve }))
  return (quit: boolean) => act(async () => { ask({ quit }); await vi.advanceTimersByTimeAsync(0) })
}

test('关窗前逐项决定，不支持暂停的写明原因，决定送达后才离开', async () => {
  const outer = task({ task: { ...task().task, task_id: 'delegate-1', goal: '委派' }, agent: null, delegation: errand() })
  const free = task({ task: { ...task().task, task_id: 'agent-3', goal: '后台' }, background: true })
  replies.set('/v1/tasks', { tasks: [task(), outer, free] })
  const ask = closing()
  await show(<CloseDialog />)
  expect(find('close-dialog')).toBeNull()
  await ask(false)
  expect(el('close-dialog-delegate-1').textContent).toContain('不支持暂停')
  expect(el<HTMLInputElement>('close-dialog-pause-delegate-1').disabled).toBe(true)
  expect(el('close-dialog-agent-3').textContent).toContain('离开后继续')
  await click('close-dialog-pause-agent-1')
  expect(el('close-dialog-leave').disabled).toBe(true)
  await click('close-dialog-stop-delegate-1')
  replies.set('POST /v1/tasks/agent-1/pause', {})
  replies.set('POST /v1/tasks/delegate-1/stop', fail('internal', '写不进去'))
  await click('close-dialog-leave')
  expect(el('close-dialog').textContent).toContain('写不进去')
  expect(sent('LEAVE ')).toHaveLength(0)
  replies.set('POST /v1/tasks/delegate-1/stop', {})
  replies.set('LEAVE ', {})
  await click('close-dialog-leave')
  expect(sent('LEAVE ')).toHaveLength(1)
})

test('保持窗口打开后，下次关窗会再问', async () => {
  const ask = closing()
  await show(<CloseDialog />)
  await ask(true)
  expect(el('close-dialog').textContent).toContain('退出前')
  await click('close-dialog-stay')
  expect(find('close-dialog')).toBeNull()
  await ask(false)
  expect(el('close-dialog').textContent).toContain('关窗前')
})

test('读不到工作时说明原因，由研究者决定是否离开', async () => {
  replies.delete('/v1/tasks')
  const ask = closing()
  await show(<CloseDialog />)
  await ask(false)
  expect(el('close-dialog-leave').disabled).toBe(true)
  replies.set('LEAVE anyway', {})
  await click('close-dialog-anyway')
  expect(sent('LEAVE anyway')).toHaveLength(1)
})

test('读过一次又读不到时也能重试或明确离开，重试读到后照常决定', async () => {
  const ask = closing()
  await show(<CloseDialog />)
  await ask(false)
  await click('close-dialog-pause-agent-1')
  const tasks = replies.get('/v1/tasks')
  replies.set('POST /v1/tasks/agent-1/pause', () => { replies.delete('/v1/tasks'); throw Error('连接中断') })
  await click('close-dialog-leave')
  expect(find('close-dialog-anyway')).toBeTruthy()
  expect(el('close-dialog-leave').disabled).toBe(true)
  replies.set('/v1/tasks', tasks)
  await click('close-dialog-retry')
  expect(find('close-dialog-anyway')).toBeNull()
  expect(find('close-dialog-agent-1')).toBeTruthy()
  expect(sent('LEAVE ')).toHaveLength(0)
})

test('关窗时本机脚本逐项暂停或停止，只碰选中的那一项', async () => {
  const at = (job_id: string, more = {}) => job({ job_id, task_id: 'task-1', kind: 'preview', pausable: true, ...more })
  const jobs = [at('job-a'), at('job-b'), at('job-c', { exec: 'exited', outcome: 'succeeded' })]
  replies.set('/v1/tasks', { tasks: [task({ task: { ...task().task, task_id: 'task-1' }, agent: null, state: { state: '' }, jobs })] })
  replies.set('/v1/jobs', { jobs })
  const ask = closing()
  await show(<CloseDialog />)
  await ask(false)
  await click('close-dialog-pause-job-a')
  await click('close-dialog-stop-job-b')
  for (const path of ['POST /v1/jobs/job-a/pause', 'POST /v1/jobs/job-b/stop', 'LEAVE ']) replies.set(path, {})
  await click('close-dialog-leave')
  expect(request.mock.calls.filter(c => c[0] === 'POST').map(c => c[1])).toEqual(['/v1/jobs/job-a/pause', '/v1/jobs/job-b/stop'])
  expect(sent('LEAVE ')).toHaveLength(1)
})

test('关窗框写方案的名称，读不到时写编号，都不挡关窗', async () => {
  const jobs = [job({ job_id: 'job-a', task_id: 'task-1', kind: 'run', pausable: true, proposal: 'prop-a' }),
    job({ job_id: 'job-b', task_id: 'task-2', kind: 'run', pausable: true, proposal: 'prop-b' })]
  const [one, two] = jobs.map(j => task({ task: { ...task().task, task_id: j.task_id, goal: '' }, agent: null, state: { state: '' }, jobs: [j] }))
  replies.set('/v1/tasks', { tasks: [one, two] })
  replies.set('/v1/jobs', { jobs })
  replies.set('/v1/proposals', { proposals: [{ proposal: { id: 'prop-a', label: '先放一放' } }] })
  const ask = closing()
  await show(<CloseDialog />)
  await ask(false)
  expect(el('close-dialog-job-a').textContent).toContain('派生运行 · 先放一放')
  expect(el('close-dialog-job-b').textContent).toContain('run · prop-b')
  await click('close-dialog-pause-job-a')
  await click('close-dialog-stop-job-b')
  expect(el('close-dialog-leave').disabled).toBe(false)
})

test('从草稿另开修正分支：回到任务基准的派生表单，理由已填好', async () => {
  replies.set('/v1/tree', { ...tree, unassigned: [{ run_id: 'r3', eligibility: bad }] })
  replies.set('/v1/selections', { selections: [], damaged: [] })
  replies.set('/v1/runs/r1/coefficient', distribution)
  replies.set('/v1/runs/r1/levers', { base: { run: 'r1' }, declaration: { schema: '', study: 't01', levers: [] }, current: {} })
  replies.set('/v1/proposals', { proposals: [] })
  replies.set('/v1/sweeps', { sweeps: [] })
  replies.set('/v1/drafts', { drafts: [saved(1, { label: '恢复本组', text: '不同账号' })] })
  await show(<App />)
  expect(find('desk')).toBeNull()
  await click('desk-switch')
  await wait()
  await click('desk-view-drafts')
  await click('draft-open-draft-1')
  await click('draft-branch')
  await wait()
  expect(el('desk').hidden).toBe(true)
  expect(el<HTMLTextAreaElement>('proposal-reason').value).toBe('不同账号')
  expect(el<HTMLInputElement>('proposal-label').value).toBe('恢复本组')
})

test('等授予对象时这次授予的各项都锁住，草稿写出范围和全部上限', async () => {
  replies.set('/v1/policy/t01?synthetic=true', { ...policy, grants: [grant('g-background', 'background')] })
  await desk()
  await click('desk-view-rules')
  await click('grant-run_derived')
  await type('grant-selection', 'sel-1')
  await type('grant-scope', 'both')
  for (const [name, value] of [['cost', '7'], ['count', '3'], ['seconds', '60']]) await type('grant-' + name, value)
  const object = later()
  replies.set('/v1/grant-objects/r1?study=t01&selection=sel-1', () => object.reply)
  const parts = ['run_derived', 'preview', 'selection', 'scope', 'hours', 'cost', 'count', 'seconds'].map(x => 'grant-' + x)
  const locked = () => parts.filter(id => el(id).matches(':disabled'))
  expect(locked()).toEqual([])
  await click('grant-add')
  expect(locked()).toEqual(parts)
  await act(async () => el('policy-grant-g-background').querySelector('button')!.click()) // revoking still counts
  await object.give({ ...grant('', '').object, selection: 'sel-1' })
  expect(locked()).toEqual([])
  const text = el('policy-channel-local').querySelector('[data-testid^=policy-grant-]')!.textContent!
  for (const part of ['派生运行', '本组和整批', '选区 sel-1', '费用上限 7', '次数上限 3', '机器秒数上限 60']) expect(text).toContain(part)
  replies.set('CONFIRM /v1/policy/t01', (b: Sent) => ({ ...b.body.policy as Policy, version: 2 }))
  await click('policy-publish')
  expect((sent('CONFIRM /v1/policy/t01')[0].body.policy as Policy).grants).toMatchObject([
    { action: 'run_derived', limits: { cost: 7, count: 3, seconds: 60 }, object: { selection: 'sel-1', scopes: ['group', 'batch'] } }])
})

test('看过之后选区没了、通道没了或执行身份换了，都要重新看过才能开始', async () => {
  const at = (executor: string) => replies.set('/v1/channels', { channels: executor
    ? [{ ...channel('local'), access: { ...channel('local').access!, executor } }] : [channel('yuki', 'yuki')] })
  const work = (exec: 'started' | 'exited') => replies.set('/v1/jobs', { jobs: [job({ exec, outcome: exec === 'exited' ? 'succeeded' : '' })] })
  // The channels are read again when some work has ended.
  const reread = async () => { work('exited'); await wait(1500); work('started'); await wait(1500) }
  await desk()
  await fill('核对')
  await type('task-new-selection', 'sel-1')
  replies.set('POST /v1/tasks', (b: Sent) => b.copy_sha256 ? { task_id: 'agent-1' } : copy('c1'))
  replies.set('/v1/egress/c1', { content: '内容' })
  const start = () => find('task-new-start') as HTMLButtonElement | null
  await click('task-new-look')
  await reread()
  expect(start()!.disabled).toBe(false) // nothing changed

  await rules({ ...place, selections: [] })
  expect(start()).toBeNull()
  await rules()
  expect(start()).toBeNull()
  await click('task-new-look')
  at('fp-other')
  await reread()
  expect(start()).toBeNull()
  await click('task-new-look')
  expect(start()!.disabled).toBe(false)
  at('')
  await reread()
  expect(start()).toBeNull()
  expect(el('task-new-look').disabled).toBe(true)
  at('fp-other')
  await reread()

  // The same while the answer to the look is still under way.
  const look = later()
  replies.set('POST /v1/tasks', () => look.reply)
  await click('task-new-look')
  at('fp-third')
  await reread()
  await look.give(copy('c1'))
  expect(start()).toBeNull()
  expect(sent('POST /v1/tasks').filter(b => b.copy_sha256)).toEqual([])
  replies.set('POST /v1/tasks', (b: Sent) => b.copy_sha256 ? { task_id: 'agent-1' } : copy('c1'))
  await click('task-new-look')
  await click('task-new-start')
  const orders = sent('POST /v1/tasks')
  expect(orders.at(-1)).toEqual({ ...orders.at(-2), copy_sha256: 'sha-c1' })
})

const wrong = ['0', '-1', '1.5', '1e3', ' ', '9007199254740992', '9007199254740995', '五']
test('费用上限只有留空才是不设；填错时看过的内容作废，也不能再看', async () => {
  await desk()
  await fill('核对')
  replies.set('POST /v1/tasks', copy('c1'))
  replies.set('/v1/egress/c1', { content: '内容' })
  for (const value of wrong.filter(v => v.trim())) {
    await type('task-new-cost', '')
    await click('task-new-look')
    expect(find('task-new-start')).toBeTruthy()
    await type('task-new-cost', value)
    expect(el<HTMLInputElement>('task-new-cost').value).toBe(value) // a field that drops it would show none
    expect(find('task-new-start'), value).toBeNull()
    expect(el('task-new-look').disabled, value).toBe(true)
  }
  expect(sent('POST /v1/tasks').every(b => (b.limits as { cost?: number }).cost === undefined)).toBe(true)
  await type('task-new-cost', '9007199254740991')
  await type('task-new-turns', '3')
  await click('task-new-look')
  expect(sent('POST /v1/tasks').at(-1)!.limits).toEqual({ turns: 3, cost: 9007199254740991 })
})

test('每一处金额、次数和回合都只收能精确表示的正整数', async () => {
  replies.set('/v1/tasks', { tasks: [task({ jobs: [job({ exec: 'registered', waiting: 'budget_confirm' })] })] })
  await desk()
  replies.set('/v1/grant-objects/r1?study=t01', grant('', '').object)
  await type('task-move-channel', 'yuki')
  await type('task-new-channel', 'local')
  await type('task-new-goal', '核对')
  const check = async (field: string, button: string, blank: boolean) => {
    for (const value of ['', ...wrong]) {
      await type(field, value)
      expect(el(button).disabled, field + ' ' + value).toBe(!(blank && !value.trim()))
    }
    await type(field, '12')
    expect(el(button).disabled, field).toBe(false)
  }
  await check('job-amount-job-1', 'job-accept-job-1', false)
  await check('task-move-turns', 'task-move-send', false)
  await check('task-new-turns', 'task-new-look', false)
  await click('desk-view-rules')
  await click('grant-model_call')
  await check('grant-hours', 'grant-add', false)
  for (const id of ['cost', 'count', 'seconds']) await check('grant-' + id, 'grant-add', true)
  for (const id of ['cost', 'seconds', 'processes', 'count']) await check('budget-' + id, 'budget-publish', true)
  await type('price-local/model_call', '0') // a channel may be free
  expect(el('budget-publish').disabled).toBe(false)
  await type('price-local/model_call', '1.5')
  expect(el('budget-publish').disabled).toBe(true)
})

test('检索只能按数据库现在的报价确认，免费的也要确认', async () => {
  const search = (over: Partial<Job>) => ({ jobs: [job({ job_id: 'job-s', task_id: 'search-1', kind: 'library_search', exec: 'registered', waiting: 'budget_confirm',
    args: { library: 'one', price: 3 }, ...over })] })
  replies.set('/v1/jobs', search({}))
  replies.set('CONFIRM /v1/budget/confirm', fail('conflict', '工作绑定冲突'))
  await desk()
  expect(el('job-cost-job-s').textContent).toContain('每次请求的费用 · 3')
  expect(find('job-amount-job-s')).toBeNull() // nobody can type another amount
  expect(el('job-cost-job-s').textContent).not.toContain('改过报价')
  // The price fell in the meantime. What was on screen is refused, and the new one has to be accepted.
  replies.set('/v1/jobs', search({ price: 0 }))
  await click('job-accept-job-s')
  expect(sent('CONFIRM /v1/budget/confirm').map(b => b.body)).toEqual([{ job_id: 'job-s', amount: 3 }])
  expect(el('job-cost-job-s').textContent).toContain('改过报价')
  expect(el('job-cost-job-s').textContent).toContain('这次免费')
  expect(el('job-accept-job-s').textContent).toBe('确认免费检索')
  replies.set('CONFIRM /v1/budget/confirm', { job_id: 'job-s' })
  replies.set('/v1/jobs', search({ price: 0, waiting: null }))
  await click('job-accept-job-s')
  expect(sent('CONFIRM /v1/budget/confirm').at(-1)!.body).toEqual({ job_id: 'job-s', amount: 0 })
  expect(find('job-cost-job-s')).toBeNull()
})

test('检索没有读到现价时不能确认，也不能自己填一个数', async () => {
  const search = (args: object, over: Partial<Job> = {}) => ({ jobs: [job({ job_id: 'job-s', task_id: 'search-1', kind: 'library_search', exec: 'registered', waiting: 'budget_confirm', args, ...over })] })
  replies.set('/v1/jobs', search({ library: 'one' }))
  await desk()
  expect(el('job-cost-job-s').textContent).toContain('没有读到数据库现在的报价')
  expect(find('job-accept-job-s')).toBeNull()
  expect(find('job-amount-job-s')).toBeNull()
  replies.set('/v1/jobs', search({ library: 'one' }, { price: 4 }))
  await click('job-price-job-s')
  expect(el('job-accept-job-s').textContent).toBe('接受费用 4')
})

test('报价只认最近一次读到的非负整数，读取失败或被拒绝之后要重新读取', async () => {
  const search = (over: Partial<Job>) => ({ jobs: [job({ job_id: 'job-s', task_id: 'search-1', kind: 'library_search', exec: 'registered', waiting: 'budget_confirm', args: { library: 'one', price: 3 }, ...over })] })
  for (const over of [{ price: null }, { args: { library: 'one', price: null } }, { price: 9007199254740993 }, { price: -1 }, { price: 1.5 }, { price: '3' as never }]) {
    replies.set('/v1/jobs', search(over))
    await act(async () => root.unmount())
    root = createRoot(document.body.appendChild(document.createElement('div')))
    await desk()
    expect(find('job-accept-job-s'), JSON.stringify(over)).toBeNull()
    expect(el('job-price-job-s'), JSON.stringify(over)).toBeTruthy()
  }
  replies.set('/v1/jobs', search({}))
  await click('job-price-job-s')
  expect(el('job-accept-job-s').textContent).toBe('接受费用 3')
  // The core refuses, and then nothing can be read. The price on screen was refused.
  replies.set('CONFIRM /v1/budget/confirm', () => { replies.set('/v1/jobs', fail('internal', '读不到')); return fail('conflict', '工作绑定冲突') })
  await click('job-accept-job-s')
  expect(find('job-accept-job-s')).toBeNull()
  expect(el('job-cost-job-s').textContent).toContain('工作绑定冲突')
  expect(el('desk-stale').textContent).toContain('读不到最新状态')
  expect(sent('CONFIRM /v1/budget/confirm')).toHaveLength(1)
  replies.set('/v1/jobs', search({ price: 0 }))
  await click('job-price-job-s')
  expect(find('desk-stale')).toBeNull()
  expect(el('job-accept-job-s').textContent).toBe('确认免费检索')
})

test('任务读过一次空的，再读失败时，不说没有任务', async () => {
  replies.set('/v1/tasks', { tasks: [] })
  replies.set('/v1/jobs', { jobs: [job({ job_id: 'job-s', task_id: 'search-1', kind: 'library_search', exec: 'registered', waiting: 'budget_confirm', args: { library: 'one' } })] })
  await desk()
  expect(document.body.textContent).toContain('还没有交给助手的任务')
  replies.set('/v1/jobs', fail('internal', '读不到'))
  await click('job-price-job-s')
  expect(document.body.textContent).not.toContain('还没有交给助手的任务')
  expect(document.body.textContent).toContain('任务还没有读到')
})

test('任务没有读到时，不说没有等你决定的', async () => {
  replies.set('/v1/ideas', { drafts: [], queries: [{ id: 'q', study: 't01', received_at: '' }] })
  replies.set('/v1/tasks', fail('internal', '读不到'))
  replies.set('/v1/proposals', { proposals: [] })
  await show(<Desk place={{ ...place, studies: [{ id: 't01', synthetic: true }], studyOf: () => undefined }} hidden={false} lead={vi.fn()} />)
  await click('desk-view-drafts')
  expect(document.body.textContent).toContain('不知道有没有等你决定的')
  expect(document.body.textContent).not.toContain('现在没有等你决定的任务或方案')
})

test('核心记不下看过的结果时，说读不到，不说还在读', async () => {
  replies.set('/v1/tasks', fail('unrecorded', '活动日志写不进，所以不显示估计值'))
  await desk()
  expect(el('desk-stale').textContent).toBe('读不到任务和工作 · 内容暂时不能显示 · 活动日志写不进，所以不显示估计值')
  expect(document.body.textContent).toContain('任务还没有读到')
  expect(document.body.textContent).not.toContain('正在读取…')
})

test('重开后又收到无法核实时，只有核心记下已确认才说已确认', async () => {
  const k = { id: 'g'.repeat(32), method: 'POST', path: 'delegations', flat: true, task: 'agent-1', executor: 'fp-helper',
    body: { channel: 'helper', goal: '改规则', content_sha256: 'cd' } }
  localStorage.setItem('ariadne.unanswered', JSON.stringify([k]))
  replies.set('POST /v1/delegations', fail('unverified', '没有回执'))
  replies.set('/v1/tasks/agent-1', task({ agent: null, delegation: errand({ confirmed: false }) }))
  await desk()
  expect(el('unanswered').textContent).not.toContain('核心已确认')
  expect(JSON.parse(localStorage.getItem('ariadne.unanswered')!)).toHaveLength(1)
  replies.set('/v1/tasks/agent-1', task({ agent: null, delegation: errand() }))
  await click('unanswered-retry')
  expect(el('unanswered').textContent).toContain('核心已确认')
  expect(JSON.parse(localStorage.getItem('ariadne.unanswered')!)).toEqual([])
  const orders = sent('POST /v1/delegations')
  expect(orders).toHaveLength(2)
  expect(orders[1]).toEqual(orders[0])
})

// full leaves no room on this machine for what is not kept yet.
const full = () => vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new DOMException('满了', 'QuotaExceededError') })

test('本机存不下请求时不送出，输入留着；腾出空间后先存再送，丢了回复也只有一份', async () => {
  await desk()
  await fill('只做一次')
  replies.set('/v1/egress/c1', { content: '内容' })
  replies.set('POST /v1/tasks', (b: Sent) => { if (b.copy_sha256) throw Error('连接中断'); return copy('c1') })
  await click('task-new-look')
  const orders = () => sent('POST /v1/tasks').filter(b => b.copy_sha256)
  const room = full()
  await click('task-new-start')
  expect(orders()).toEqual([])
  expect(el('task-new').textContent).toContain('没有送出')
  expect(el('task-new-goal').value).toBe('只做一次')
  expect(find('unanswered')).toBeNull()
  await click('desk-view-work')
  await type('task-input', '先看账号')
  await click('task-input-send')
  expect(sent('POST /v1/tasks/agent-1/inputs')).toEqual([])
  expect(el('task-input').value).toBe('先看账号')

  room.mockRestore()
  await click('task-new-start')
  await reopen()
  expect(orders()).toHaveLength(2)
  expect(orders()[1]).toEqual(orders()[0])
})

const takenOver = (takeover_id: string) => replies.set('/v1/tasks', { tasks: [task({
  takeover: { takeover_id, by: '研究者', at: '今天', jobs: ['job-1'], branch: 'base', selection: '' }, jobs: [job({ stop_requested: true })] })] })
const lists = ['changes', 'exceptions', 'open', 'next'].map(k => 'task-handback-' + k)
test('为一次接管写的交还内容不会用到下一次接管上', async () => {
  takenOver('take-a')
  await desk()
  await type('task-handback-exceptions', '保留 c1')
  await wait(1500) // the same takeover, read again
  expect(el<HTMLTextAreaElement>('task-handback-exceptions').value).toBe('保留 c1')
  // Another window handed it back and took it over again.
  takenOver('take-b')
  await wait(1500)
  for (const id of lists) expect(el<HTMLTextAreaElement>(id).value, id).toBe('')
  replies.set('POST /v1/tasks/agent-1/handback', fail('conflict', '已有变化'))
  await click('task-handback-send')
  expect(sent('POST /v1/tasks/agent-1/handback')[0].body).toMatchObject({ takeover_id: 'take-b', exceptions: [] })
})

test('交还送出后表单锁住，没成时原文还在；晚到的交还结果不算到后一次接管上', async () => {
  takenOver('take-a')
  await desk()
  await type('task-handback-changes', '采纳本组')
  let reply = later()
  replies.set('POST /v1/tasks/agent-1/handback', () => reply.reply)
  await click('task-handback-send')
  for (const id of [...lists, 'task-handback-send']) expect(el(id).matches(':disabled'), id).toBe(true)
  await reply.give(fail('internal', '写不进去'))
  for (const id of lists) expect(el(id).matches(':disabled'), id).toBe(false)
  expect(el<HTMLTextAreaElement>('task-handback-changes').value).toBe('采纳本组')

  reply = later()
  await click('task-handback-send')
  takenOver('take-b')
  await wait(1500)
  await reply.give({ handback: { changes: ['采纳本组'], exceptions: [], open: [], next: [] }, budget: { ...budget.status } })
  replies.set('/v1/tasks', { tasks: [task()] })
  await wait(1500)
  expect(find('task-takeover-state')).toBeNull()
  expect(find('task-handed')).toBeNull()
})

const sampleTask = (over = {}) => {
  const t = task({ state: { state: 'idle' }, ...over })
  t.agent!.spec = { ...t.agent!.spec, kind: 'capability' }
  return t
}
test('接入样例不提供暂停，关窗时写明原因，只能停止', async () => {
  replies.set('/v1/tasks', { tasks: [sampleTask({ paused: true })] }) // an older core kept such a flag
  await desk()
  for (const id of ['task-pause', 'task-resume']) expect(find(id), id).toBeNull()
  expect(el('task-stop').disabled).toBe(false)
  expect(el('task-state-agent-1').textContent).toBe('进行中')
  const ask = closing()
  await show(<CloseDialog />)
  await ask(false)
  expect(el('close-dialog-agent-1').textContent).toContain('样例不支持暂停')
  expect(el('close-dialog-pause-agent-1').disabled).toBe(true)
  await click('close-dialog-stop-agent-1')
  expect(el('close-dialog-leave').disabled).toBe(false)
})

test('暂停任务时它的脚本没停住，窗口留下并列出那一项；已送出的回合不算', async () => {
  const script = (more = {}) => job({ job_id: 'job-s', kind: 'run', pausable: true, ...more })
  const at = (paused: boolean, ...jobs: ReturnType<typeof job>[]) => {
    replies.set('/v1/tasks', { tasks: [task({ paused, jobs })] })
    replies.set('/v1/jobs', { jobs })
  }
  at(false, job(), script())
  const ask = closing()
  await show(<CloseDialog />)
  await ask(false)
  await click('close-dialog-pause-agent-1')
  const running = [{ job_id: 'job-1', reason: '已送出的外部工作無法暫停，會等它結束' }, { job_id: 'job-s', reason: '写不进记录' }]
  replies.set('POST /v1/tasks/agent-1/pause', () => { at(true, job(), script()); return { task_id: 'agent-1', paused: [], running } })
  replies.set('LEAVE ', {})
  await click('close-dialog-leave')
  expect(sent('LEAVE ')).toHaveLength(0)
  expect(el('close-dialog').textContent).toMatch(/job-s.*写不进记录/)
  expect(el('close-dialog').textContent).not.toContain('job-1')
  expect(find('close-dialog-pause-agent-1')).toBeTruthy() // it can be decided again
  // The turn alone is waited for, as the dialog says.
  replies.set('POST /v1/tasks/agent-1/pause', () => { at(true, job(), script({ waiting: 'paused' })); return { task_id: 'agent-1', paused: ['job-s'], running: [running[0]] } })
  await click('close-dialog-leave')
  expect(sent('LEAVE ')).toHaveLength(1)
})

test('采纳按这次运行和它的摘要分别写：已采纳、未定、别的运行的都不混', async () => {
  const evidence = [
    { name: 'execution', state: 'present' as const, evidence: ['run-1 sha-1', 'run-2 sha-2'] },
    { name: 'artifacts', state: 'present' as const, evidence: ['run-1', 'run-2'] }, { name: 'adoption', state: 'missing' as const, evidence: [], missing: '' }]
  const kept = (run: string, run_sha256: string, status: string) => ({ id: 'a-' + run + status, run, run_sha256, status, by: '研究者', at: '', conflicts: [] })
  const done = task({ state: { state: 'completed' }, agent: { ...task().agent!, evidence }, jobs: [job({ exec: 'exited', outcome: 'succeeded' })] })
  replies.set('/v1/tasks', { tasks: [done] })
  replies.set('/v1/jobs', { jobs: done.jobs })
  const read = async (...adoptions: object[]) => {
    replies.set('/v1/adoptions', { adoptions })
    await show(<Desk key={adoptions.length + JSON.stringify(adoptions)} place={place} hidden={false} lead={vi.fn()} />)
    return el('task-agent-1').textContent!
  }
  let text = await read(kept('run-1', 'sha-1', 'undetermined'))
  expect(text).toMatch(/2 个通过核验的运行.*1 个采纳未定.*1 个等你决定/)
  expect(text).not.toContain('已由你采纳')
  expect(el('task-layer-adoption').textContent).toMatch(/run-1.*采纳未定.*run-2.*还没有采纳/)
  text = await read(kept('run-1', 'sha-1', 'adopted'), kept('run-2', 'sha-2', 'undetermined'))
  expect(text).toMatch(/1 个已由你采纳.*1 个采纳未定/)
  // The same number with other bytes is another run, and so is another number.
  text = await read(kept('run-1', 'sha-9', 'adopted'), kept('run-9', 'sha-1', 'adopted'))
  expect(text).not.toContain('已由你采纳')
  replies.delete('/v1/adoptions')
  await show(<Desk key="unread" place={place} hidden={false} lead={vi.fn()} />)
  expect(el('task-agent-1').textContent).toContain('没有读到采纳记录')
  expect(el('task-agent-1').textContent).not.toMatch(/已由你采纳|等你决定/)
})

test('允许试跑的必须是看过的那份代码', async () => {
  changedCode()
  replies.set('/v1/proposals', { proposals: [{ proposal: { id: 'prop-1', code: { id: 'code-1' } } }] })
  const need = (code_change_sha256: string) => replies.set('/v1/code-grants/prop-1', { executor_fingerprint: 'fp-here', object: { ...grant('', '').object, code_change_sha256 } })
  await desk()
  await click('code-look')
  need('other')
  replies.set('CONFIRM /v1/policy/t01', policy)
  replies.set('/v1/policy/t01?synthetic=true', { ...policy, loss: { last: 1, unread_jobs: ['job-7'] } }) // no part of the policy
  await click('code-allow')
  expect(sent('CONFIRM /v1/policy/t01')).toEqual([])
  expect(el('code-change').textContent).toContain('和刚才看过的不同')
  need('c0de')
  await click('code-allow')
  expect((sent('CONFIRM /v1/policy/t01')[0].body.policy as Policy).grants!.map(g => g.action)).toEqual(['preview', 'run_derived'])
  expect(sent('CONFIRM /v1/policy/t01')[0].body.policy).not.toHaveProperty('loss')
})

test.each([undefined, false])('代码试跑写进任务自己的研究，方案和任务要是同一种，任务写的是 %s', async synthetic => {
  changedCode()
  const { tasks: [old] } = replies.get('/v1/tasks') as { tasks: Task[] }
  replies.set('/v1/tasks', { tasks: [{ ...old, task: { ...old.task, synthetic } }] })
  replies.set('/v1/proposals', { proposals: [{ proposal: { id: 'prop-1', code: { id: 'code-1' } } }] })
  const need = (synthetic: boolean) => replies.set('/v1/code-grants/prop-1', { executor_fingerprint: 'fp-here', object: { ...grant('', '').object, synthetic, code_change_sha256: 'c0de' } })
  ofReal()
  replies.set('CONFIRM /v1/policy/t01', policy)
  await desk()
  await click('code-look')
  need(true)
  await click('code-allow')
  expect(sent('CONFIRM /v1/policy/t01')).toEqual([])
  expect(el('code-change').textContent).toContain(synthetic === undefined ? '没有写明研究 t01' : '属于另一个研究')
  need(false)
  await click('code-allow')
  expect(sent('CONFIRM /v1/policy/t01').map(b => (b.body.policy as Policy).synthetic)).toEqual(synthetic === undefined ? [] : [false])
})

// swap lets a channel name stand for another program from now on.
const swap = (id: string, executor?: string) => replies.set('/v1/channels', { channels: [channel('local'), channel('helper', 'assist')].map(c =>
  c.id === id ? { ...c, access: executor ? { ...c.access!, executor } : null } : c) })
const stored = () => JSON.parse(localStorage.getItem('ariadne.unanswered') ?? '[]') as { id: string }[]

test.each([['local', 'tasks'], ['helper', 'delegations']])('确认后断线，重开前「%s」换了执行程序：没到的不重送，到过的当作已接受', async (name, path) => {
  await desk()
  await fill('只做一次')
  await type('task-new-channel', name)
  replies.set('/v1/egress/c1', { content: '内容' })
  const confirms = () => sent('POST /v1/' + path).filter(b => b.copy_sha256 || b.content_sha256)
  replies.set('POST /v1/' + path, (b: Sent) => {
    if (b.copy_sha256 || b.content_sha256) throw Error('连接中断')
    return path === 'tasks' ? copy('c1') : { task_id: 'errand-1', content: [{ id: 'c1' }], content_sha256: 'cd' }
  })
  await click('task-new-look')
  await click('task-new-start')
  expect(confirms()).toHaveLength(1)
  const [{ id }] = stored()

  // The same program is asked again with the same words.
  await reopen()
  expect(confirms()).toHaveLength(2)
  expect(confirms()[1]).toEqual(confirms()[0])

  // For the other program nobody decided anything. The order stays, whatever is pressed.
  replies.set('POST /v1/' + path, { task_id: 'agent-9' })
  const errands = (confirmed: boolean) => replies.set('/v1/tasks/errand-1', task({ agent: null, delegation: errand({ confirmed }) }))
  errands(false)
  for (const executor of ['fp-other', undefined]) {
    swap(name, executor)
    await reopen()
    await click('unanswered-retry')
    expect(el('unanswered').textContent).toMatch(/待核实.*执行程序.*没有重送/)
    expect(el('unanswered').textContent).not.toContain('核心已确认')
    expect(stored()).toHaveLength(1)
  }
  expect(confirms()).toHaveLength(2)

  // It had arrived after all, so it is on record and not made again.
  const mine = task()
  mine.agent!.spec.request_id = id
  replies.set('/v1/tasks', { tasks: [task({ task: { ...task().task, task_id: 'agent-0' } }), mine] })
  errands(true)
  await reopen()
  expect(confirms()).toHaveLength(2)
  expect(el('unanswered').textContent).toContain('核心已确认')
  expect(stored()).toEqual([])
})

test('复核、样例和换通道的请求重开后也只交给原来的执行程序', async () => {
  // The core names the job of a review after the request that asked for it.
  const id = 'h'.repeat(32), review = 'review-pkjiuqurjtjlvspmojmgllspoouklrtg'
  // That name is a digest, which another thread works out while the clock stands still.
  const digest = vi.spyOn(crypto.subtle, 'digest')
  const again = async () => {
    await reopen()
    await act(async () => { await Promise.all(digest.mock.results.map(r => r.value)) })
    await wait()
  }
  const requests = [
    { path: 'jobs/job-r/review', body: { channel: 'local' }, seen: ['/v1/jobs', { jobs: [job({ request_id: review })] }] },
    { path: 'channels/local/capability', body: { sample: 'x' }, seen: ['/v1/tasks', { tasks: [task({ agent: { ...task().agent!, spec: { ...task().agent!.spec, request_id: id } } })] }] },
    { path: 'tasks', flat: true, body: { channel: 'local', continues_from: 'agent-1' }, seen: ['/v1/tasks', { tasks: [task({ agent: { ...task().agent!, spec: { ...task().agent!.spec, request_id: id } } })] }] }
  ] as const
  for (const { seen, ...k } of requests) {
    const keep = (executor?: string) => localStorage.setItem('ariadne.unanswered', JSON.stringify([{ ...k, id, method: 'POST', executor }]))
    replies.set('/v1/tasks', { tasks: [task()] }).set('/v1/jobs', { jobs: [job()] })
    replies.set('POST /v1/' + k.path, {})
    swap('local', 'fp-other')
    for (const executor of ['fp-local', undefined]) { // an older window kept no program
      keep(executor)
      await again()
      expect(sent('POST /v1/' + k.path), k.path).toEqual([])
      expect(stored(), k.path).toHaveLength(1)
    }
    replies.set(...seen as unknown as [string, unknown])
    await again()
    expect(sent('POST /v1/' + k.path), k.path).toEqual([])
    expect(stored(), k.path).toEqual([])
    swap('local', 'fp-local')
    keep('fp-local')
    await again()
    expect(sent('POST /v1/' + k.path), k.path).toHaveLength(1)
    expect(stored(), k.path).toEqual([])
    request.mockClear()
  }
})

test('窗口还没发现执行程序换了时，第一次确认也不送出，要重新查看', async () => {
  await desk()
  await fill('核对')
  replies.set('/v1/egress/c1', { content: '内容' })
  replies.set('POST /v1/tasks', (b: Sent) => b.copy_sha256 ? { task_id: 'agent-1' } : copy('c1'))
  const confirms = () => sent('POST /v1/tasks').filter(b => b.copy_sha256)
  await click('task-new-look')
  swap('local', 'fp-other')
  await click('task-new-start')
  expect(confirms()).toEqual([])
  expect(stored()).toEqual([])
  expect(find('task-new-shown')).toBeNull()
  expect(el('task-new').textContent).toMatch(/执行程序已经换了.*没有送出/)
  await click('task-new-look')
  await click('task-new-start')
  expect(confirms()).toHaveLength(1)
})

test('读不到通道就不送出，也不把读取失败当成核心的答复', async () => {
  const k = { id: 'g'.repeat(32), method: 'POST', path: 'tasks', flat: true, executor: 'fp-local', body: { channel: 'local', goal: '核对' } }
  localStorage.setItem('ariadne.unanswered', JSON.stringify([k]))
  replies.set('/v1/channels', fail('unauthorized', '令牌不对'))
  await desk()
  expect(sent('POST /v1/tasks')).toEqual([])
  expect(stored()).toHaveLength(1)
  expect(el('unanswered').textContent).not.toMatch(/没有接受|核心已确认/)
  expect(el('unanswered').textContent).toMatch(/待核实.*没有核对到通道的执行程序.*令牌不对/)
  swap('local', 'fp-local')
  replies.set('POST /v1/tasks', { task_id: 'agent-1' })
  await click('unanswered-retry')
  expect(sent('POST /v1/tasks')).toHaveLength(1)
  expect(stored()).toEqual([])
})

// two drafts of one task, both on record.
async function twoDrafts() {
  const core = archive()
  for (const id of ['draft-1', 'draft-2']) core.other(id, 0, '起点')
  await desk()
  await click('desk-view-drafts')
  await click('draft-open-draft-1')
  return core
}
const written = () => el<HTMLTextAreaElement>('draft-field-text').value
// slow lets the core take a draft at once and answer only when told.
function slow() {
  const take = replies.get('POST /v1/drafts') as (b: Sent) => unknown
  const answers: { reply: Promise<unknown>; give: (v: unknown) => Promise<void> }[] = []
  replies.set('POST /v1/drafts', (b: Sent) => {
    const made = take(b), answer = later()
    answers.push({ reply: answer.reply, give: async () => { await answer.give(made) } })
    return answer.reply
  })
  return { answers, fast: () => replies.set('POST /v1/drafts', take) }
}

test('保存的回复晚到：切走又回来后写的新字留在本机和屏幕上，正在编辑的草稿不变', async () => {
  const core = await twoDrafts()
  const { answers, fast } = slow()
  await type('draft-field-text', '第一段')
  await wait(1200)
  await click('draft-open-draft-2')
  await click('draft-open-draft-1')
  await type('draft-field-text', '第一段，第二段')
  await answers[0].give(0)
  expect(local().content.text).toBe('第一段，第二段')
  expect(written()).toBe('第一段，第二段')
  await click('draft-open-draft-2')
  await click('draft-open-draft-1')
  expect(written()).toBe('第一段，第二段')
  fast()
  expect(core.texts('draft-1')).toEqual(['起点', '第一段'])
})

test('保存的回复晚到而没有再写：本机那份清掉，已保存的就是它', async () => {
  const core = await twoDrafts()
  const { answers } = slow()
  await type('draft-field-text', '第一段')
  await wait(1200)
  await click('draft-open-draft-2')
  await answers[0].give(0)
  expect(local()).toBeNull()
  expect(find('draft-draft-2')).toBeTruthy()
  await click('draft-open-draft-1')
  expect(written()).toBe('第一段')
  expect(core.texts('draft-1')).toEqual(['起点', '第一段'])
})

async function copying() {
  const core = await twoDrafts()
  core.other('draft-1', 1, '他们')
  await type('draft-field-text', '我的')
  await wait(1200)
  const { answers, fast } = slow()
  await click('draft-both')
  return { core, answers, fast }
}
test('另存两份时草稿锁住，完成后原稿没有多出一次保存', async () => {
  const { core, answers, fast } = await copying()
  for (const id of ['draft-field-text', 'draft-field-label']) expect(el(id).matches(':disabled'), id).toBe(true)
  fast()
  await answers[0].give(0)
  await wait(5000)
  expect(el('draft-field-text').matches(':disabled')).toBe(false)
  expect(core.texts('draft-1')).toEqual(['起点', '他们'])
  const id = [...core.all.keys()].find(k => !['draft-1', 'draft-2'].includes(k))!
  expect(core.texts(id)).toEqual(['我的'])
})

test.each([true, false])('另存两份的回复晚到（副本被别人改过：%s），不切换正在编辑的草稿，也不丢字', async changed => {
  const { core, answers, fast } = await copying()
  const id = [...core.all.keys()].find(k => !['draft-1', 'draft-2'].includes(k))!
  if (changed) core.other(id, 1, '合作者改的')
  await click('draft-open-draft-2')
  await type('draft-field-text', '第二份')
  fast()
  await answers[0].give(0)
  expect(find('draft-draft-2')).toBeTruthy()
  expect(written()).toBe('第二份')
  expect(core.texts(id)).toEqual(changed ? ['我的', '合作者改的'] : ['我的'])
  expect(local()?.content.text).toBe(changed ? '我的' : undefined)
})

test('任务启动的回复晚到时，不打断已经在写的草稿', async () => {
  replies.set('/v1/drafts', { drafts: [saved(1, { label: '一', text: '起点' })] })
  await desk()
  await fill('核对')
  replies.set('/v1/egress/c1', { content: '内容' })
  const start = later()
  replies.set('POST /v1/tasks', (b: Sent) => b.copy_sha256 ? start.reply : copy('c1'))
  await click('task-new-look')
  await click('task-new-start')
  await click('desk-view-drafts')
  await click('draft-open-draft-1')
  await start.give({ task_id: 'agent-1' })
  expect(find('draft-draft-1')).toBeTruthy()
})

// The core counts in 64 bits. These are its answers, letter for letter.
const huge = ['9007199254740992', '9007199254740995', '9223372036854775807']
const raw = (text: string) => JSON.parse(text)
test('额度里任何一个数不能精确表示，就不发布整份，并写明是哪一个', async () => {
  const at = (studies: string, channels = '{}', prices = '{}') => replies.set('/v1/budget?study=t01&synthetic=true',
    { ...budget, config: raw('{"schema":"s","version":4,"studies":' + studies + ',"channels":' + channels + ',"prices":' + prices + '}') })
  await desk()
  await click('desk-view-rules')
  const load = () => act(async () => [...el('budget').querySelectorAll('button')].find(b => b.textContent === '重新读取')!.click())
  for (const n of huge) {
    for (const [name, ...config] of [['研究 · t02 · 费用', '{"t01@synthetic":{"cost":20},"t02":{"cost":' + n + '}}'],
      ['通道 · local · 次数', '{"t01@synthetic":{"cost":20}}', '{"local":{"count":' + n + '}}'],
      ['价格 · local/model_call', '{"t01@synthetic":{"cost":20}}', '{}', '{"local/model_call":' + n + '}']] as [string, string][]) {
      at(...config as unknown as [string])
      await load()
      await type('budget-cost', '21')
      expect(el('budget-publish').disabled, name + n).toBe(true)
      expect(el('budget-inexact').textContent).toContain(name)
    }
  }
  at('{"t01@synthetic":{"cost":20},"t02":{"cost":9007199254740991}}')
  await load()
  await type('budget-cost', '21')
  expect(find('budget-inexact')).toBeNull()
  replies.set('CONFIRM /v1/budget', {})
  await click('budget-publish')
  expect(JSON.stringify(sent('CONFIRM /v1/budget')[0].body)).toContain('"t02":{"cost":9007199254740991}')
})

test('既有授予的上限不能精确表示时，策略和代码试跑都不发布；撤销那一条后可以', async () => {
  const at = (n: string) => replies.set('/v1/policy/t01?synthetic=true', raw(JSON.stringify({ ...policy, grants: [{ ...grant('g-9', 'model_call'), limits: { cost: 7 } }] }).replace('"cost":7', '"cost":' + n)))
  changedCode()
  replies.set('/v1/proposals', { proposals: [{ proposal: { id: 'prop-1', code: { id: 'code-1' } } }] })
  replies.set('/v1/code-grants/prop-1', { executor_fingerprint: 'fp-here', object: { ...grant('', '').object, code_change_sha256: 'c0de' } })
  replies.set('CONFIRM /v1/policy/t01', policy)
  for (const n of huge) {
    at(n)
    await show(<Desk key={n} place={place} hidden={false} lead={vi.fn()} />)
    await click('code-look')
    await click('code-allow')
    expect(el('code-change').textContent).toContain('授予 · g-9 · 上限 · 费用')
    await click('desk-view-rules')
    await click('policy-risk-preview')
    expect(el('policy-publish').disabled).toBe(true)
    expect(el('policy-inexact').textContent).toContain('授予 · g-9 · 上限 · 费用')
  }
  expect(sent('CONFIRM /v1/policy/t01')).toEqual([])
  await act(async () => el('policy-grant-g-9').querySelector('button')!.click())
  expect(find('policy-inexact')).toBeNull()
  await click('policy-publish')
  expect(sent('CONFIRM /v1/policy/t01')).toHaveLength(1)
  at('9007199254740991')
  await show(<Desk key="fits" place={place} hidden={false} lead={vi.fn()} />)
  await click('code-look')
  await click('code-allow')
  expect(JSON.stringify(sent('CONFIRM /v1/policy/t01')[1].body)).toContain('"cost":9007199254740991')
})

test('草稿里有不能精确表示的数字时不保存，小数和小的整数照常', async () => {
  const at = (n: string) => replies.set('/v1/drafts', { drafts: [saved(1, { label: '一', text: '旧', seen: raw(n) })] })
  replies.set('POST /v1/drafts', (b: Sent) => saved(2, b.body.content as object))
  for (const [n, count] of [['9007199254740995', 0], ['0.25', 1]] as const) {
    at(n)
    await show(<Desk key={n} place={place} hidden={false} lead={vi.fn()} />)
    await click('desk-view-drafts')
    await click('draft-open-draft-1')
    await type('draft-field-text', '新')
    await wait(1200)
    expect(sent('POST /v1/drafts'), n).toHaveLength(count)
    expect(el('draft-draft-1').textContent!.includes('没有保存'), n).toBe(!count)
    localStorage.removeItem('ariadne.draft.draft-1')
  }
})

test('采纳的摘要、证据文字和状态来自同一份记录：未采纳、已采纳、未定、读不到依次都一致', async () => {
  const evidence = [{ name: 'execution', state: 'present' as const, evidence: ['run-1 sha-1'] }, { name: 'artifacts', state: 'present' as const, evidence: ['run-1'] },
    { name: 'adoption', state: 'missing' as const, evidence: [], missing: '' }]
  const done = task({ state: { state: 'completed' }, agent: { ...task().agent!, evidence }, jobs: [job({ exec: 'exited', outcome: 'succeeded' })] })
  replies.set('/v1/tasks', { tasks: [done] }).set('/v1/jobs', { jobs: done.jobs })
  const kept = (status: string) => ({ adoptions: [{ id: 'a', run: 'run-1', run_sha256: 'sha-1', status, by: '研究者', at: '', conflicts: [] }] })
  const says = { missing: ['等你决定是否采纳', '还没有采纳'], present: ['已由你采纳', '已采纳'], undetermined: ['采纳未定', '采纳未定'], unread: ['没有读到采纳记录', '没有读到采纳记录'] }
  const at = (hidden: boolean) => show(<Desk place={place} hidden={hidden} lead={vi.fn()} />)
  await at(false)
  // The decision is made on the map. No work begins or ends, so the task is not read again.
  for (const [state, reply] of [['missing', { adoptions: null }], ['present', kept('adopted')], ['undetermined', kept('undetermined')],
    ['unread', fail('internal', '读不出来')], ['present', kept('adopted')]] as [keyof typeof says, unknown][]) {
    await at(true)
    const answer = later()
    replies.set('/v1/adoptions', () => answer.reply)
    await at(false)
    // What was read before the map was opened no longer counts.
    expect(el('task-layer-adoption').dataset.state).toBe('unread')
    await answer.give(reply)
    await wait(3000)
    const layer = el('task-layer-adoption'), line = el('task-state-agent-1').parentElement!
    expect(layer.dataset.state).toBe(state)
    expect(line.textContent).toContain(says[state][0])
    expect(layer.textContent).toContain(says[state][1])
    for (const [other, words] of Object.entries(says)) if (other !== state) {
      expect(line.textContent, state).not.toContain(words[0])
      expect(layer.textContent!.replace('没有采纳', other === 'missing' ? '没有采纳' : ''), state).not.toContain(words[1])
    }
  }
})

test('策略有版本遗失时，说明缺了什么，写空白的下一版，不带回以前的授予', async () => {
  const gone = (loss: object, name?: string) => ({ ...fail('unverified', '研究 t01（合成）的策略，第 3 版遗失或读不懂'), loss, name })
  replies.set('/v1/policy/t01?synthetic=true', gone({ last: 3, missing: [2, 3], unread_jobs: ['job-1'] }))
  await desk()
  await click('desk-view-rules')
  for (const part of ['第 2、3 版遗失或读不懂', '有 1 项工作读不出用过哪一版', '以前的授予一律不会恢复', '还没有结束的工作会全部停下', '第 4 版']) {
    expect(el('policy-lost').textContent).toContain(part)
  }
  expect(document.querySelectorAll('[data-testid^=policy-grant-]')).toHaveLength(0)
  replies.set('CONFIRM /v1/policy/t01', (b: Sent) => ({ ...b.body.policy as Policy, version: 4, repaired: { last: 3 } }))
  await click('policy-publish')
  expect(sent('CONFIRM /v1/policy/t01')[0].body).toMatchObject({ base_version: 3, after_loss: true, policy: { study: 't01', synthetic: true, grants: null, channels: null } })
  expect(find('policy-lost')).toBeNull()
  expect(find('policy-changed')).toBeNull()
  expect(el('policy').textContent).toContain('版本 4')
  // The next one is published as always.
  await click('policy-risk-preview')
  await click('policy-publish')
  expect(sent('CONFIRM /v1/policy/t01')[1].body).toMatchObject({ base_version: 4 })
  expect(sent('CONFIRM /v1/policy/t01')[1].body).not.toHaveProperty('after_loss')
  // Nobody knows how many there were.
  replies.set('/v1/policy/t01?synthetic=true', gone({ last: 0, list: 'policy/latest.json' }))
  await click('policy-reload')
  expect(el('policy-lost').textContent).toContain('不知道发布过哪些版本')
  // Any other problem leaves nothing to publish.
  replies.set('/v1/policy/t01?synthetic=true', fail('unverified', '读不到'))
  await click('policy-reload')
  expect(find('policy')).toBeNull()
})

test('额度有版本遗失时重新写明上限，别的研究的上限要各自再写', async () => {
  const lost = { ...fail('unverified', '额度与价格，budget/prices.json 遗失'), loss: { last: 4, list: 'budget/prices.json' }, name: 't01@synthetic' }
  replies.set('/v1/budget?study=t01&synthetic=true', lost)
  await desk()
  await click('desk-view-rules')
  for (const part of ['第 4 版之后可能还有', '以前的上限和价格一律不会恢复', '其他研究要各自重新写明', '已经开始的工作不会停下', '第 5 版']) {
    expect(el('budget-lost').textContent).toContain(part)
  }
  expect(find('budget-status')).toBeNull()
  replies.set('CONFIRM /v1/budget', () => {
    replies.set('/v1/budget?study=t01&synthetic=true', { ...budget, config: { ...budget.config, version: 5, studies: { 't01@synthetic': { cost: 20 } } } })
    return {}
  })
  await type('budget-cost', '20')
  await click('budget-publish')
  expect(sent('CONFIRM /v1/budget')[0].body).toMatchObject({ base_version: 4, after_loss: true, config: { studies: { 't01@synthetic': { cost: 20 } } } })
  expect(find('budget-lost')).toBeNull()
  expect(find('budget-unsaid')).toBeNull()
  expect(el('budget').textContent).toContain('版本 5')
  // The list of the work from before metering can be what is missing.
  replies.set('/v1/budget?study=t01&synthetic=true', { ...lost, loss: { last: 5, exempt: 'budget/metering.json' } })
  await act(async () => [...el('budget').querySelectorAll('button')].find(b => b.textContent === '重新读取')!.click())
  expect(el('budget-lost').textContent).toContain('计量前旧工作的名单遗失或读不懂。')
  // Another study says that it has none, and only then has it none.
  replies.set('/v1/budget?study=t01&synthetic=false', { ...budget, name: 't01@real', status: { ...budget.status, unsaid: true } })
  await rules(real)
  expect(el('budget-unsaid').textContent).toContain('新工作会被拒绝')
  await click('budget-publish')
  const { config, ...rest } = sent('CONFIRM /v1/budget')[1].body as { config: Budget['config'] }
  expect(config.studies).toEqual({ other: { cost: 9 }, 't01@real': {} })
  expect(rest).not.toHaveProperty('after_loss')
})
