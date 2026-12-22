import { expect, test, vi } from 'vitest'
import { jobMark, mergeDraft, taskMark, undecided, unfinished, type Draft, type Job, type Task, type Work } from '../src/desk'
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

const gone = (text: string) => Object.assign(Error(text), { gone: true })

test('确认核心不在时可以关窗；停不下来也不拦窗口', async () => {
  const s = setup(gone('核心已退出'))
  await s.exit.start(false)
  expect(s.close).toHaveBeenCalledOnce()
  expect((await setup([]).exit.leave())).toEqual({})
  const late = setup(gone('核心已退出'))
  await late.exit.leave()
  expect(late.close).toHaveBeenCalledOnce()
  const stuck = setup([])
  stuck.core.stop.mockRejectedValue(Error('no pid'))
  await stuck.exit.start(false)
  expect(stuck.close).toHaveBeenCalledOnce()
})

test('读不到工作又不能确认核心已退出时留住窗口，研究者可以明确离开', async () => {
  for (const reason of [TypeError('fetch failed'), Error('The operation was aborted due to timeout'),
    Object.assign(Error('读不出来'), { code: 'internal', reply: {} })]) {
    for (const quit of [false, true]) {
      const s = setup(reason)
      const asked = s.exit.closing()
      await s.exit.start(quit)
      expect(await asked, reason.message).toEqual({ quit })
      expect(s.close).not.toHaveBeenCalled()
      await expect(s.exit.leave()).rejects.toThrow(reason.message)
      expect(s.close).not.toHaveBeenCalled()
      await s.exit.leave(true)
      expect(s.close).toHaveBeenCalledOnce()
      expect(s.core.stop).not.toHaveBeenCalled()
    }
  }
})

test('停止核心前再读一次：这时开始的工作不会被结束', async () => {
  const s = setup([])
  s.core.work.mockResolvedValueOnce([]).mockResolvedValueOnce([work()])
  const asked = s.exit.closing()
  await s.exit.start(false)
  expect(await asked).toEqual({ quit: false })
  s.core.work.mockResolvedValueOnce([]).mockResolvedValueOnce([work()])
  await expect(s.exit.leave()).rejects.toThrow('核对')
  s.core.work.mockResolvedValueOnce([]).mockResolvedValueOnce([work({ background: true })])
  await s.exit.leave()
  expect(s.close).toHaveBeenCalledOnce()
  expect(s.core.stop).not.toHaveBeenCalled()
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
  const outer = { agent: null, delegation: { provider: 'yuki' } as Task['delegation'], state: { state: 'running' } }
  expect(unfinished([task(outer)], [])[0].noPause).toContain('不支持暂停')
  expect(settled({ ...outer, jobs: [job({ stop_requested: true })] })).toBe(true)
  expect(settled({ ...outer, jobs: [] })).toBe(false)
})

test('本机脚本逐项用工作的操作，不走任务的操作', () => {
  const script = task({ task: { ...task().task, task_id: 'task-1' }, agent: null, state: { state: '' }, jobs: [
    job({ job_id: 'job-a', task_id: 'task-1', kind: 'preview', pausable: true }), job({ job_id: 'job-b', task_id: 'task-1', kind: 'run', exec: 'reserved' }),
    job({ job_id: 'job-c', task_id: 'task-1', kind: 'run', exec: 'exited', outcome: 'succeeded' })] })
  expect(unfinished([script], script.jobs).map(w => [w.path, !w.noPause])).toEqual([['jobs/job-a', true], ['jobs/job-b', false]])
  const delegation = { provider: 'yuki' } as Task['delegation']
  expect(unfinished([task({ agent: null, delegation })], [])[0].path).toBe('tasks/agent-1')
})

test('任务和工作两份快照先后不同，活跃的工作和未确认的停止都不漏', () => {
  const done = task({ state: { state: 'completed' }, jobs: [job({ exec: 'exited', outcome: 'succeeded' })] })
  const later = job({ job_id: 'job-2' })
  expect(unfinished([done], [...done.jobs, later]).map(w => w.path)).toEqual(['tasks/agent-1'])
  const early = task({ state: { state: 'waiting' }, jobs: [job({ exec: 'registered' })] })
  expect(unfinished([early], [job()])).toHaveLength(1)
  // The jobs may just as well be the older reading.
  expect(unfinished([task({ state: { state: 'waiting' } })], [job({ exec: 'registered' })])).toHaveLength(1)
  expect(unfinished([done], [job()])).toEqual([])
  const lost = job({ exec: 'unverified', stop_requested: true })
  for (const [t, path] of [[task({ state: { state: 'unverified' }, jobs: [lost] }), 'tasks/agent-1'], [undefined, 'jobs/job-1']] as const) {
    const list = unfinished(t ? [t] : [], [lost])
    expect(list).toMatchObject([{ path, stopping: true, settled: true }])
    expect(undecided(list)).toEqual([]) // nothing is left to decide, but a quit names it
  }
  expect(unfinished([], [job({ exec: 'unverified' })])).toEqual([])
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
