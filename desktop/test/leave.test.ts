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
  expect(settled({ background: true, jobs: [job({ background: true })] })).toBe(true)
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

// Which of the two readings is the newer cannot be told, so both orders count.
const both = (one: Partial<Job>, other: Partial<Job>, over: Parameters<typeof task>[0] = {}) =>
  [[one, other], [other, one]].map(([inTask, inList]) => unfinished([task({ ...over, jobs: [job(inTask)] })], [job(inList)]))
const script = { kind: 'run', pausable: true }
const alone = { task: { ...task().task, task_id: 'task-1' }, agent: null, state: { state: '' } }
test('两份清单对同一工作说法不同时，按还在动、没有后台授予、没有停止的那一份', () => {
  const open = (one: Partial<Job>, other: Partial<Job>) => both({ ...script, ...one }, { ...script, ...other }, alone).map(l => undecided(l).length)
  expect(open({ waiting: 'paused' }, { waiting: null })).toEqual([1, 1]) // resumed or just paused
  expect(open({ waiting: 'paused' }, { waiting: 'paused' })).toEqual([0, 0])
  expect(open({ background: true }, { background: false })).toEqual([1, 1])
  expect(open({ background: true }, { background: true })).toEqual([0, 0])
  expect(open({ stop_requested: true }, { stop_requested: false })).toEqual([1, 1])
  expect(open({ stop_requested: true }, { stop_requested: true })).toEqual([0, 0])
})

test('只要一份清单提到停止还没确认，提示就留着', () => {
  for (const exec of ['started', 'unverified'] as const) {
    for (const list of both({ ...script, exec, stop_requested: true }, { ...script, exec }, alone)) expect(list, exec).toMatchObject([{ stopping: true }])
  }
})

test('任务的后台授予在两次读取之间被撤销、任务又被恢复，都不放行', () => {
  const allowed = { background: true }
  expect(both(allowed, allowed, { background: true }).map(l => undecided(l).length)).toEqual([0, 0])
  expect(both(allowed, {}, { background: true }).map(l => undecided(l).length)).toEqual([1, 1])
  // A turn that the list of tasks does not know yet began after the pause was read.
  const held = task({ paused: true, state: { state: 'paused' }, jobs: [job({ exec: 'exited', outcome: 'succeeded' })] })
  expect(undecided(unfinished([held], held.jobs))).toEqual([])
  expect(undecided(unfinished([held], [...held.jobs, job({ job_id: 'job-2' })]))).toHaveLength(1)
})

test('普通关窗和完全退出都不因旧的暂停记录放行', async () => {
  const lists = both({ ...script, waiting: 'paused' }, script, alone)
  for (const list of lists) for (const quit of [false, true]) {
    const s = setup(list)
    await s.exit.start(quit)
    expect(s.close).not.toHaveBeenCalled()
  }
})

test('任务暂停了而它的脚本还在跑，不算停住；接入样例的暂停不算数', () => {
  const run = job({ job_id: 'job-2', ...script })
  const held = (...jobs: Job[]) => undecided(unfinished([task({ paused: true, jobs })], jobs)).length
  expect(held(job(), run)).toBe(1)
  expect(held(job(), { ...run, waiting: 'paused' })).toBe(0)
  const sample = task({ paused: true, state: { state: 'idle' } })
  sample.agent!.spec = { ...sample.agent!.spec, kind: 'capability' }
  expect(unfinished([sample], sample.jobs)).toMatchObject([{ settled: false, noPause: expect.stringContaining('样例') }])
})

// A turn that asks for a trial: its call waits for the script that it started.
const turn = job({ background: true })
const call = job({ job_id: 'job-c', kind: 'tool_call', background: true, exec: 'intent' })
const trial = job({ job_id: 'job-r', kind: 'run', parent: 'job-c', background: true, pausable: true })
test('助手的每个子工作都要有后台授予，只有模型回合有就不放行，并写明缺的是哪一项', async () => {
  const of = (...jobs: Job[]) => unfinished([task({ background: true, jobs })], jobs)
  expect(undecided(of(turn, call, trial))).toEqual([])
  for (const less of [{ ...trial, background: false }, { ...trial, background: false, exec: 'intent' as const, pausable: false }]) {
    const left = of(turn, call, less)
    expect(left).toMatchObject([{ background: false, detail: expect.stringContaining('派生运行 job-r') }])
    const s = setup(left)
    await s.exit.start(false)
    expect(s.close).not.toHaveBeenCalled()
    await expect(s.exit.leave()).rejects.toThrow('还有工作没有决定')
  }
  expect(undecided(unfinished([task({ background: false, jobs: [turn] })], [turn]))).toHaveLength(1)
})

test('任务暂停后只等已经送出的回合；还没起跑或没停住的脚本留住窗口并写明', () => {
  const left = (...jobs: Job[]) => unfinished([task({ paused: true, jobs })], jobs)
  const off = { background: false }
  for (const exec of ['intent', 'started'] as const) expect(undecided(left({ ...turn, ...off, exec })), exec).toEqual([])
  expect(undecided(left({ ...turn, ...off, exec: 'reserved' }))).toHaveLength(1)
  for (const exec of ['reserved', 'intent', 'started'] as const) {
    const [w] = left({ ...call, ...off }, { ...trial, ...off, exec, pausable: exec === 'started' })
    expect(w, exec).toMatchObject({ settled: false, detail: expect.stringMatching(/没有停住.*派生运行 job-r/) })
  }
  expect(undecided(left({ ...call, ...off }, { ...trial, ...off, waiting: 'paused' }))).toEqual([])
  expect(undecided(left({ ...call, ...off }))).toHaveLength(1)
})

test('同一步的两份说法，先读哪一份结果都一样，能不能暂停也取较不乐观的', () => {
  const ways: Partial<Job>[] = [{ pausable: true }, { pausable: false, stop_requested: true }, { pausable: true, waiting: 'paused' },
    { pausable: false, waiting: 'budget_confirm' }, { pausable: true, background: true }]
  for (const kind of ['run', 'model_turn']) for (const over of [alone, {}, { paused: true }, { background: true }]) {
    for (const one of ways) for (const other of ways) {
      const [first, second] = both({ kind, ...one }, { kind, ...other }, over)
      expect(second, JSON.stringify([kind, over, one, other])).toEqual(first)
    }
  }
  const [mixed] = both({ ...script }, { ...script, pausable: false, stop_requested: true }, alone)
  expect(mixed).toMatchObject([{ settled: false, noPause: expect.stringContaining('不支持暂停') }])
})
