import { expect, test, vi } from 'vitest'
import { jobMark, mergeDraft, taskMark, undecided, unfinished, type Draft, type Job, type Work } from '../src/desk'
import { leaving } from '../src/main/leave'
import { job, task } from './deskFixtures'

const work = (over: Partial<Work> = {}): Work => ({ id: 'w', path: 'tasks/w', label: '核对', background: false, settled: false,
  stopping: false, noPause: '', detail: '', ...over })
function setup(list: Work[] | Error) {
  const core = { work: vi.fn(async () => { if (list instanceof Error) throw list; return list }), stop: vi.fn(async () => {}) }
  const close = vi.fn()
  const reload = vi.fn()
  return { core, close, reload, exit: leaving(() => core, close, reload) }
}

test('没有工作时停止核心并关窗', async () => {
  const s = setup([])
  await s.exit.start(false)
  expect(s.core.stop).toHaveBeenCalledOnce()
  expect(s.close).toHaveBeenCalledOnce()
})

test('只有获准后台的工作时直接关窗，核心继续；完全退出前仍要列出', async () => {
  const s = setup([work({ background: true })])
  await s.exit.start(false)
  expect(s.core.stop).not.toHaveBeenCalled()
  expect(s.close).toHaveBeenCalledOnce()
  const q = setup([work({ background: true })])
  const asked = q.exit.closing()
  await q.exit.start(true)
  expect(await asked).toEqual({ quit: true })
  expect(q.close).not.toHaveBeenCalled()
  await q.exit.leave()
  expect(q.close).toHaveBeenCalledOnce()
  expect(q.core.stop).not.toHaveBeenCalled()
})

test('未获准的工作没有决定前不能离开，决定后由核心的状态放行', async () => {
  const list = [work()]
  const s = setup(list)
  const asked = s.exit.closing()
  await s.exit.start(false)
  expect(await asked).toEqual({ quit: false })
  await expect(s.exit.leave()).rejects.toThrow('核对')
  expect(s.close).not.toHaveBeenCalled()
  list[0].settled = true
  await s.exit.leave()
  expect(s.close).toHaveBeenCalledOnce()
})

test('页面不在时重新载入，新页面收到同一个询问', async () => {
  const s = setup([work()])
  await s.exit.start(false)
  expect(s.reload).toHaveBeenCalledOnce()
  expect(await s.exit.closing()).toEqual({ quit: false })
})

test('核心连不上时可以关窗；核心在但说不清工作时要问，停不下来也不拦窗口', async () => {
  for (const reason of [Error('核心已退出'), Object.assign(Error('spawn ENOENT'), { code: 'ENOENT' })]) {
    const gone = setup(reason)
    await gone.exit.start(false)
    expect(gone.close).toHaveBeenCalledOnce()
  }
  const odd = setup(Object.assign(Error('读不出来'), { code: 'internal', reply: {} }))
  await odd.exit.start(false)
  expect(odd.close).not.toHaveBeenCalled()
  await odd.exit.leave(true)
  expect(odd.close).toHaveBeenCalledOnce()
  const stuck = setup([])
  stuck.core.stop.mockRejectedValue(Error('no pid'))
  await stuck.exit.start(false)
  expect(stuck.close).toHaveBeenCalledOnce()
})

test('未完成的工作：任务、它的外部工作和不属于任务的运行', () => {
  const run = job({ job_id: 'job-2', task_id: 'research', kind: 'run', pausable: true })
  const list = unfinished([task()], [job(), run])
  expect(list.map(w => [w.path, w.noPause])).toEqual([['tasks/agent-1', ''], ['jobs/job-2', '']])
  expect(undecided(list)).toHaveLength(2)
  const settled = (t: Parameters<typeof task>[0]) => undecided(unfinished([task(t)], [])).length === 0
  expect(settled({ paused: true })).toBe(true)
  expect(settled({ background: true })).toBe(true)
  expect(settled({ state: { state: 'completed' }, jobs: [job({ exec: 'exited', outcome: 'succeeded' })] })).toBe(true)
  // Between two turns no job runs, but the task goes on.
  expect(settled({ jobs: [] })).toBe(false)
  const outer = { agent: null, state: { state: 'running' } }
  expect(unfinished([task(outer)], [])[0].noPause).toContain('不支持暂停')
  expect(settled({ ...outer, jobs: [job({ stop_requested: true })] })).toBe(true)
  expect(settled({ ...outer, jobs: [] })).toBe(false)
})

test('工作状态各有说法，停止请求不等于已停止', () => {
  const names: [Partial<Job>, string][] = [
    [{}, '进行中'], [{ stop_requested: true }, '已发出停止，正在停止'], [{ exec: 'unverified' }, '待核实'],
    [{ exec: 'registered', outcome: 'blocked' }, '已拦截'], [{ exec: 'registered', waiting: 'budget_confirm' }, '待确认费用'],
    [{ exec: 'registered', waiting: 'paused' }, '风险暂停，待复核'], [{ waiting: 'paused' }, '已暂停'],
    [{ exec: 'exited', outcome: 'stopped' }, '已停止']
  ]
  for (const [over, text] of names) expect(jobMark(job(over))[1]).toBe(text)
  const held = { takeover_id: 'x', by: '我', at: '', jobs: ['job-1'], branch: 'base', selection: '' }
  expect(taskMark(task({ takeover: held }))[1]).toBe('已接管')
  expect(taskMark(task({ takeover: held, jobs: [job({ stop_requested: true })] }))[1]).toBe('已接管，正在停止')
  expect(taskMark(task({ state: { state: 'idle' }, jobs: [job({ exec: 'unverified' })] }))[1]).toBe('待核实')
})

test('三方合并：一方改动自动保留，双方改动等研究者选', () => {
  const draft = (content: Draft['content']) => ({ content }) as Draft
  const clash = { start: draft({ text: 'a', rule: 'r', open: 'o' }), theirs: draft({ text: 'b', rule: 'r2' }),
    yours: draft({ text: 'c', rule: 'r', open: 'o' }), fields: ['text'] }
  expect(mergeDraft(clash, {})).toBeUndefined()
  expect(mergeDraft(clash, { text: 'yours' })).toEqual({ text: 'c', rule: 'r2' })
  expect(mergeDraft(clash, { text: 'theirs' })).toEqual({ text: 'b', rule: 'r2' })
  const first = { ...clash, start: { ...draft({}), content: null as never } }
  expect(mergeDraft(first, { text: 'yours' })).toEqual({ text: 'c', rule: 'r', open: 'o' })
})
