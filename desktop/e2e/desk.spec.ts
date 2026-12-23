import { execFileSync } from 'node:child_process'
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect } from '@playwright/test'
import { dirs, focus, json, months, text } from './branches'
import type { Channel, Draft, Job, Task } from '../src/desk'
import { paths, type Entry } from './acceptance'
import { broken, script, shows, test, toolCall } from './desk'
import { told, words } from './heard'

const same = { status: 0, differences: 'PASS' }

// The time covers the baseline runs that each scene starts from, on a machine
// that other suites keep busy.
test.describe.configure({ timeout: 600_000 })

test('V337 让一个模型动手：看过外发内容才开始，授权后才运行，重开窗口接回原任务', async ({ study }) => {
  await study.select(study.ids.base)
  const proposal = await study.propose('group', '样例预览', [focus])
  await study.id('desk-switch').click()
  const [selection] = dirs(join(study.workspace, 'selections'))
  await study.allow('local', [selection, ''])
  await study.qualify('local', proposal)

  await study.view('new')
  await study.id('task-new-channel').selectOption('local')
  await study.id('task-new-selection').selectOption(selection)
  await study.id('task-new-goal').fill('核对产品月 08-2025-05 的规则。')
  await study.id('task-new-by').fill('synthetic-test')
  const before = study.service.requests.length
  const runs = dirs(study.runs).length
  await study.id('task-new-look').click()
  const shown = study.id('task-new-shown')
  await expect(shown).toContainText('comment_id')
  await expect(shown).not.toContainText(text)
  await study.shot('desk-new', shown)
  expect(study.service.requests).toHaveLength(before)
  study.record.did('先看外发内容')

  study.service.play('model/normal.json', { base: () => study.ids.base, group: toolCall(3), group_run: toolCall(5) })
  await study.id('task-new-start').click()
  const state = study.page.locator('[data-testid^="task-state-"]')
  await expect(state).toHaveText('待授权运行', { timeout: 60_000 })
  const id = (await state.getAttribute('data-testid'))!.slice('task-state-'.length)
  expect(study.service.requests).toHaveLength(before + 5)
  expect(dirs(study.runs)).toHaveLength(runs) // nothing ran without permission
  study.record.did('未授权不运行')
  await study.shot('desk-asks', study.id('task-asks'))

  // The researcher looks at the proposal itself and permits one run.
  await study.permit(id)
  await expect(study.id('task-state-' + id)).toHaveText('已完成', { timeout: 60_000 })
  expect(study.service.requests).toHaveLength(before + 8)
  expect(dirs(study.runs)).toHaveLength(runs + 1)
  const layer = study.id('task-layer-artifacts')
  await expect(layer).toHaveAttribute('data-state', 'present')
  const made = (await layer.locator('[title]').first().getAttribute('title'))!.split(' ')[0]
  for (const sent of study.service.requests) expect(sent).not.toContain(text)
  await study.shot('desk-done', study.id('task-usage'))
  study.record.did('授权后真实运行')

  // The original, the branch that ran and the proposal for all batches stand
  // side by side. Nobody permitted the last one, so it has no run.
  await study.id('desk-switch').click()
  await study.contrast([made])
  await study.shot('desk-contrast', study.id('contrast-table'))
  const whole = study.page.locator('article[data-testid^="proposal-prop-"]').filter({ hasText: '· batch' })
  await expect(whole).toHaveCount(1)
  await expect(whole).toContainText('未授权')
  await expect(whole).toContainText('此版本无成功运行')

  study.record.did('原版、支线与全样本提案并排')
  expect(study.recheck('运行 ' + made, join(study.runs, made), [focus])).toEqual(same)
  study.record.did('独立核对')

  // The check is worth something only if it finds planted faults.
  expect(study.recheck('没有改过的副本', broken(study))).toEqual(same)
  const dropped = study.recheck('植入成员错误的副本', broken(study, { patch: 'consistent-drop.patch' }))
  expect(dropped.status).toBe(1)
  expect(dropped.differences).toContain('member c00002: missing')
  const moved = study.recheck('植入自变量错误的副本', broken(study, { patch: 'coef-shift.patch' }))
  expect(moved.status).toBe(1)
  expect(moved.differences).toMatch(/^coef x delta=/m)
  expect(moved.differences).not.toContain('member')
  for (const name of ['(Intercept)', 'x', 'a']) {
    const shifted = study.recheck('系数 ' + name + ' 偏离的副本', broken(study, { shift: name }))
    expect(shifted.status).toBe(1)
    expect(shifted.differences.split('\n').map(line => line.split(' delta=')[0])).toEqual(['coef ' + name])
  }
  study.record.did('植入的错误都被指出')

  // The core and the task are still there after the window was closed.
  await study.app!.close()
  await study.launch()
  await study.id('desk-switch').click()
  await study.id('task-open-' + id).click()
  await expect(study.id('task-state-' + id)).toHaveText('已完成')
  expect(study.service.requests).toHaveLength(before + 8)
  study.record.did('重开后接回')
  await study.accept([made])
})

test('V338-1 接管后旧回合只留在旧任务，交还后另一个模型从交接内容接着做', async ({ study }) => {
  const exception = '本组同文逐条计数'
  study.channel('second', 'other')
  await study.select(study.ids.base)
  const proposal = await study.propose('group', '样例预览', [focus])
  await study.id('desk-switch').click()
  const [selection] = dirs(join(study.workspace, 'selections'))
  await study.allow('local', [selection, ''])
  await study.allow('second', [selection, ''])
  await study.qualify('local', proposal)
  await study.qualify('second', proposal)

  // The first answer is still on its way when the researcher takes over.
  study.service.play('model/handoff_a.json', { base: () => study.ids.base })
  const answer = study.service.pause()
  const before = study.service.requests.length
  const old = await study.start('local', selection, '核对产品月 08-2025-05 的规则。')
  await expect.poll(() => study.service.requests.length).toBe(before + 1)
  await expect(study.id('task-state-' + old)).toHaveText('进行中')

  // Nobody has decided about this task, so the window does not just go.
  await study.closing()
  const dialog = study.id('close-dialog')
  await expect(dialog).toContainText('已送出的回合会等它结束')
  await expect(study.id('close-dialog-leave')).toBeDisabled()
  await study.shot('desk-close', dialog.locator('h2'))
  await study.id('close-dialog-stay').click()

  // A pause lets the answer that is on its way arrive, and asks nothing more.
  await study.id('task-pause').click()
  await expect(study.id('task-' + old)).toContainText('外部工作無法暫停')
  answer()
  await expect(study.id('task-state-' + old)).toHaveText('已暂停', { timeout: 30_000 })
  await expect(study.id('task-turn-1')).toContainText('已完成')
  await expect(study.id('task-said-1')).toHaveText('读取基准。')
  await study.page.waitForTimeout(3000) // a turn that should not come leaves no other sign
  expect(study.service.requests).toHaveLength(before + 1)
  study.record.did('暂停后不开新回合')

  const late = study.service.pause()
  await study.id('task-resume').click()
  await expect.poll(() => study.service.requests.length).toBe(before + 2)
  await study.id('task-takeover').click()
  await expect(study.id('task-state-' + old)).toContainText('已接管')
  study.record.did('接管')
  late()
  await expect(study.id('task-turn-2')).toContainText('已完成', { timeout: 30_000 })
  await expect(study.id('task-said-2')).toHaveText('核对目标产品月。')
  await expect(study.id('task-state-' + old)).toHaveText('已接管')
  expect(study.service.requests).toHaveLength(before + 2)
  await study.shot('desk-taken', study.id('task-takeover-state'))
  study.record.did('旧回合迟到只留在旧任务')

  // The researcher writes down another exception for the group and makes a
  // proposal of their own from it. The one that the old task had stays.
  await study.view('drafts')
  await study.id('draft-task').selectOption(old)
  await study.id('draft-new').click()
  await study.id('draft-field-label').fill('接管后的本组例外')
  await study.id('draft-field-text').fill('只恢复本组的同文，其他产品月照旧。')
  await expect(study.id('draft-state')).toHaveText('已保存版本 1', { timeout: 30_000 })
  await study.page.getByRole('button', { name: '加上例外' }).click()
  await study.id('draft-field-exceptions').fill(exception)
  // An empty exception was saved on the way there, so the version says little.
  const draft = async () => (await study.request<{ drafts: Draft[] }>('drafts')).drafts.map(d => d.content.exceptions)
  await expect.poll(draft, { timeout: 30_000 }).toEqual([exception])
  await expect(study.id('draft-state')).toContainText('已保存版本')
  await study.shot('desk-exception', study.id('draft-state'))
  await study.id('draft-branch').click()
  await expect(study.id('proposal-label')).toHaveValue('接管后的本组例外')
  await expect(study.id('proposal-reason')).toHaveValue('只恢复本组的同文，其他产品月照旧。')
  const mine = await study.propose('group', '接管后的本组例外', [focus])
  expect(mine).not.toBe(proposal)
  study.record.did('改本组例外')

  // Only that proposal is run and adopted.
  await study.authorize([mine])
  const run = await study.run(mine)
  await study.adopt(mine, run, 'group')
  await expect(study.id('proposal-' + proposal)).toContainText('未授权')
  study.record.did('只采纳本组')
  expect(study.recheck('运行 ' + run, join(study.runs, run), [focus])).toEqual(same)
  study.record.did('独立核对')
  await study.id('desk-switch').click()
  await study.view('work')
  const back = study.id('task-handback')
  await back.locator('summary').click()
  await study.id('task-handback-changes').fill('只采纳本组 08-2025-05，依据是运行 ' + run)
  await study.id('task-handback-exceptions').fill(exception)
  await study.id('task-handback-next').fill('说明采纳范围，不再改全局规则')
  await study.id('task-handback-send').click()
  await expect(study.id('task-takeover-state')).toHaveCount(0)

  // Another core and another model go on. The model gets the decisions, not
  // the old conversation.
  await study.restart()
  await study.id('desk-switch').click()
  await study.id('task-open-' + old).click()
  await expect(study.id('task-turn-2')).toContainText('已完成')
  await study.view('drafts')
  await study.page.locator('[data-testid^="draft-open-"]').click()
  await expect(study.id('draft-field-exceptions')).toHaveValue(exception)
  await study.view('work')
  study.service.say(content => '采纳范围是本组 08-2025-05，依据是 ' + (/运行 (\d{8}T[\w.-]+)/.exec(content)?.[1] ?? '没有收到'))
  await study.id('task-move').locator('summary').click()
  await study.id('task-move-channel').selectOption('second')
  await study.id('task-move-send').click()
  await expect.poll(() => study.service.requests.length, { timeout: 30_000 }).toBe(before + 3)
  const sent = study.service.requests.at(-1)!
  for (const x of ['只采纳本组', run, exception, '不能做的事']) expect(sent).toContain(x)
  for (const x of [text, '读取基准', '核对目标产品月']) expect(sent).not.toContain(x)
  // The new task is the one on screen.
  await expect(study.id('task-said-1')).toContainText('依据是 ' + run, { timeout: 30_000 })
  await expect(study.id('task-handoff')).toContainText(old)
  await study.shot('desk-next', study.id('task-said-1'))
  study.record.did('重启核心后由模型乙续接')
  await study.accept([run])
})

test('V338-2 一个留在后台，一个停止，另开一个：离开再回来，谁也没有多发一次', async ({ study }) => {
  await study.select(study.ids.base)
  const proposal = await study.propose('group', '样例预览', [focus])
  await study.id('desk-switch').click()
  const [selection] = dirs(join(study.workspace, 'selections'))
  await study.allow('local', [selection, ''], ['model_call', 'read_summary', 'propose', 'preview', 'run_derived', 'background'], 'explore')
  await study.qualify('local', proposal)

  // The first task works through a script. The answers to the others wait
  // until this test lets them go.
  const gates: Record<string, () => void> = {}
  const waits = Object.fromEntries(['乙', '丙'].map(k => [k, new Promise<void>(go => { gates[k] = go })]))
  const of = (content: string) => ['甲', '乙', '丙'].find(k => content.includes('任务' + k))!
  const turns = script('model/normal.json')
  study.service.say(async content => {
    const who = of(content)
    if (who === '甲') return turns.shift()!
    await waits[who]
    return '任务' + who + '的回答'
  }, { base: () => study.ids.base, group: toolCall(3), group_run: toolCall(5) })
  const sent = (who: string) => study.service.requests.filter(r => of(r) === who).length

  // The first order is kept here, to send it once more later.
  const order = { request_id: 'e'.repeat(32), channel: 'local', study: 't01', base_run: study.ids.base, selection, goal: '任务甲',
    by: 'synthetic-test', limits: { turns: 8 },
    fields: { key: 'comment_id', account: 'account', text: 'text', label: 'label', relations: ['unit', 'product', 'month'] } }
  const seen = await study.post<{ visible_copy: { sha256: string } }>('tasks', order)
  const confirmed = { ...order, copy_sha256: seen.visible_copy.sha256 }
  const { task_id: a } = await study.post<{ task_id: string }>('tasks', confirmed)
  await study.view('work')
  await study.id('task-open-' + a).click()
  await expect(study.id('task-state-' + a)).toHaveText('待授权运行', { timeout: 60_000 })
  const runs = dirs(study.runs)
  const release = study.hold()
  await study.permit(a)
  await expect.poll(() => study.estimates(), { timeout: 30_000 }).toBe(1)
  await expect(study.id('task-' + a)).toContainText('策略允许关窗后继续')
  study.record.did('甲获准后台运行')

  const b = await study.start('local', selection, '任务乙')
  await expect.poll(() => sent('乙')).toBe(1)
  await study.id('task-stop').click()
  await expect(study.id('task-state-' + b)).toHaveText('正在停止')
  const state = (task: string) => study.request<Task>('tasks/' + task)
  const [turn] = (await state(b)).jobs
  study.record.did('停止乙')

  // The policy lets both go on, so the window closes without a question. The
  // run and what follows it need no window.
  const core = await study.core()
  const gone = study.app!.waitForEvent('close')
  await study.closing()
  await gone
  expect(sent('甲')).toBe(5)
  release()
  await expect.poll(() => sent('甲'), { timeout: 60_000 }).toBe(8)
  await study.launch()
  expect(await study.core()).toBe(core)
  await study.id('desk-switch').click()
  await study.id('task-open-' + a).click()
  await expect(study.id('task-state-' + a)).toHaveText('已完成', { timeout: 30_000 })
  await expect(study.id('task-layer-artifacts')).toHaveAttribute('data-state', 'present')
  study.record.did('关窗期间甲继续')

  // A new window has no run chosen yet.
  await study.id('desk-switch').click()
  await study.open(study.ids.base)
  await study.id('desk-switch').click()
  const c = await study.start('local', selection, '任务丙')
  await expect.poll(() => sent('丙')).toBe(1)
  expect(new Set([a, b, c]).size).toBe(3)
  await expect(study.id('task-state-' + c)).toHaveText('进行中')
  const young = await state(c)
  expect(young.jobs).toMatchObject([{ task_id: c, exec: 'intent', outcome: '' }]) // sent, and no answer yet
  await study.id('task-open-' + b).click()
  await expect(study.id('task-state-' + b)).toHaveText('正在停止')
  await expect(study.id('task-said-1')).toHaveCount(0)
  study.record.did('乙未回时丙已开始')

  // Only now the answer to the stopped task arrives. The number that the
  // service gave it tells it from every other answer.
  const receipt = (who: string) => 'e2e-' + (study.service.requests.findIndex(r => of(r) === who) + 1)
  gates['乙']()
  await expect(study.id('task-state-' + b)).toHaveText('已停止', { timeout: 30_000 })
  await expect(study.id('task-said-1')).toHaveText('任务乙的回答')
  await expect(study.id('job-state-' + turn.job_id)).toHaveText('已完成')
  await expect(study.id('job-' + turn.job_id)).toContainText('停止请求早于成功退出')
  const late = await state(b)
  expect(late.jobs).toMatchObject([{ job_id: turn.job_id, request_id: turn.request_id, task_id: b, exec: 'exited', outcome: 'succeeded', accepted: receipt('乙') }])
  expect(late.agent!.turns).toMatchObject([{ job_id: turn.job_id, outcome: 'succeeded', text: '任务乙的回答' }])
  study.record.did('乙的回执迟到，只归乙')
  expect(await state(c)).toEqual(young)
  await study.id('task-open-' + c).click()
  await expect(study.id('task-state-' + c)).toHaveText('进行中')
  await expect(study.id('task-said-1')).toHaveCount(0)
  gates['丙']()
  await expect(study.id('task-said-1')).toHaveText('任务丙的回答', { timeout: 30_000 })
  const ended = await state(c)
  expect(ended.jobs.find(j => j.job_id === young.jobs[0].job_id)).toMatchObject({ task_id: c, outcome: 'succeeded', accepted: receipt('丙') })
  expect(ended.agent!.turns[0]).toMatchObject({ job_id: young.jobs[0].job_id, text: '任务丙的回答' })
  expect(await state(b)).toEqual(late)
  study.record.did('丙没有被乙改动')

  // The same start order once more, as after a lost reply, finds the task.
  expect(await study.post('tasks', confirmed)).toMatchObject({ task_id: a })
  await expect(study.page.locator('[data-testid^="task-open-agent-"]')).toHaveCount(4) // these and the sample
  await study.shot('desk-three', study.id('task-list'))
  const made = dirs(study.runs).filter(r => !runs.includes(r))
  expect(made).toHaveLength(1)
  expect(study.estimates()).toBe(1)
  expect(['甲', '乙', '丙'].map(sent)).toEqual([8, 1, 1])
  study.record.did('重发启动请求不重复')
  expect(study.recheck('任务甲的运行 ' + made[0], join(study.runs, made[0]), [focus])).toEqual(same)
  study.record.did('甲的输出独立核对')
  await study.accept(made)
})

test('V338-3 派发后核心突然退出：有回执的接回，查不到结果的标明待核实', async ({ study }) => {
  await study.select(study.ids.base)
  const proposal = await study.propose('group', '样例预览', [focus])
  await study.id('desk-switch').click()
  const [selection] = dirs(join(study.workspace, 'selections'))
  await study.allow('local', [selection, ''])
  await study.qualify('local', proposal)

  // A run is under way on this machine, and a turn at the service.
  const known = { base: () => study.ids.base, group: toolCall(3), group_run: toolCall(5) }
  study.service.play('model/normal.json', known)
  const found = await study.start('local', selection, '任务甲')
  await expect(study.id('task-state-' + found)).toHaveText('待授权运行', { timeout: 60_000 })
  const runs = dirs(study.runs)
  const release = study.hold()
  await study.permit(found)
  await expect.poll(() => study.estimates(), { timeout: 30_000 }).toBe(1)
  study.service.say(() => '迟到的回答')
  const answer = study.service.pause()
  const before = study.service.requests.length
  const lost = await study.start('local', selection, '任务乙')
  await expect.poll(() => study.service.requests.length).toBe(before + 1)

  // Neither has a receipt yet when the core and the window are gone.
  await study.crash()
  answer()
  release()
  await expect.poll(() => dirs(study.runs).length, { timeout: 60_000 }).toBe(runs.length + 1)
  study.record.did('派发后收据前中断')
  const turns = script('model/normal.json').slice(5)
  study.service.say(content => content.includes('任务甲') ? turns.shift()! : '不应再问', known)
  await study.launch()
  await study.id('desk-switch').click()
  await study.id('task-open-' + lost).click()
  await expect(study.id('task-state-' + lost)).toHaveText('待核实', { timeout: 30_000 })
  await expect(study.id('task-turn-1')).toContainText('待核实')
  await expect(study.id('task-said-1')).toHaveCount(0)

  await study.id('task-open-' + found).click()
  await study.shot('desk-crash', study.id('task-' + found))
  await study.id('task-resume').click()
  await expect(study.id('task-state-' + found)).toHaveText('已完成', { timeout: 60_000 })
  const made = dirs(study.runs).filter(r => !runs.includes(r))
  expect(made).toHaveLength(1)
  await expect(study.id('task-layer-artifacts').locator('[title^="' + made[0] + '"]')).toBeVisible()
  expect(study.estimates()).toBe(1)
  study.record.did('能找回的接回且不重跑')
  expect(study.recheck('接回的运行 ' + made[0], join(study.runs, made[0]), [focus])).toEqual(same)
  study.record.did('接回的输出独立核对')

  // The other stays open, and nothing sends it again.
  await study.id('task-open-' + lost).click()
  await expect(study.id('task-state-' + lost)).toHaveText('待核实')
  expect(study.service.requests.filter(r => r.includes('任务乙'))).toHaveLength(1)
  expect(study.service.requests).toHaveLength(before + 1 + 3)
  await study.shot('desk-unknown', study.id('task-turn-1'))
  study.record.did('无法确认的待核实且不重发')
  await study.accept(made)
})

test('V338-4 关窗时还有不能暂停的工作：暂停不可选，由研究者决定去留', async ({ study }) => {
  study.helper('helper')
  study.does('helper', 'echo $$ >"$T/pid"; while :; do sleep 0.2; done')
  await study.open(study.ids.base)
  await study.id('desk-switch').click()
  await study.allow('helper', [''], ['assist_code'], 'branch')
  await study.view('new').then(() => study.columns('task-new'))
  const task = await study.start('helper', '', '整理很久的改动', true)
  await expect.poll(() => existsSync(join(study.tools, 'helper', 'pid')), { timeout: 30_000 }).toBe(true)
  const pid = Number(readFileSync(join(study.tools, 'helper', 'pid'), 'utf8'))
  const alive = () => { try { return process.kill(pid, 0) } catch { return false } }
  expect(alive()).toBe(true)

  await study.closing()
  const dialog = study.id('close-dialog')
  await expect(dialog).toContainText('整理很久的改动')
  await expect(study.id('close-dialog-leave')).toBeDisabled()
  study.record.did('关窗出现选择框')
  await expect(study.id('close-dialog-pause-' + task)).toBeDisabled()
  await expect(study.id('close-dialog-' + task)).toContainText('已送出的外部工作不支持暂停')
  await expect(study.id('close-dialog-stop-' + task)).toBeEnabled()
  await study.shot('desk-close-fixed', dialog.locator('h2'))
  expect(alive()).toBe(true)
  study.record.did('暂停不可选并说明原因')

  const gone = study.app!.waitForEvent('close')
  await study.id('close-dialog-stop-' + task).check()
  await study.id('close-dialog-leave').click()
  await gone
  await expect.poll(alive, { timeout: 30_000 }).toBe(false)
  await study.launch()
  await study.id('desk-switch').click()
  await study.id('task-open-' + task).click()
  await expect(study.id('task-state-' + task)).toHaveText('已停止', { timeout: 30_000 })
  await expect(study.id('code-look')).toHaveCount(0)
  expect(study.launches('helper')).toBe(1)
  study.record.did('按选择停止后离开')
  await study.accept()
})

test('V338-5 两个本机运行还没结束就关窗：暂停一个，停止另一个，重开后只有暂停的那个继续', async ({ study }) => {
  await study.select(study.ids.base)
  const kept = await study.propose('group', '先放一放', [focus])
  const dropped = await study.propose('class', '不再需要', months)
  const authorization = await study.authorize([kept, dropped])
  const release = study.hold()
  await study.id('run-' + kept).click()
  await expect.poll(() => study.estimates(), { timeout: 30_000 }).toBe(1)
  // The form starts one run at a time. This one is ordered beside it, and no
  // answer comes before the run ends.
  await study.page.evaluate(([id, authorization]) => {
    void window.ariadne.request('POST', '/v1/proposals/' + id + '/runs', { request_id: 'd'.repeat(32), authorization })
  }, [dropped, authorization])
  await expect.poll(() => study.estimates(), { timeout: 30_000 }).toBe(2)
  const job = async (proposal: string) =>
    (await study.request<{ jobs: Job[] }>('jobs')).jobs.find(j => j.kind === 'run' && j.proposal === proposal)!
  const [a, b] = [await job(kept), await job(dropped)]
  const core = await study.core()

  await study.closing()
  const dialog = study.id('close-dialog')
  await expect(dialog.locator('article')).toHaveCount(2)
  await expect(study.id('close-dialog-' + a.job_id)).toContainText('派生运行 · 先放一放')
  await expect(study.id('close-dialog-' + b.job_id)).toContainText('派生运行 · 不再需要')
  await study.id('close-dialog-pause-' + a.job_id).check()
  await expect(study.id('close-dialog-leave')).toBeDisabled() // the other is still open
  await study.id('close-dialog-stop-' + b.job_id).check()
  await study.shot('desk-close-each', dialog.locator('h2'))
  study.record.did('逐项列出')
  const gone = study.app!.waitForEvent('close')
  await study.id('close-dialog-leave').click()
  await gone

  await study.launch()
  expect(await study.core()).toBe(core)
  await expect.poll(async () => (await job(dropped)).outcome, { timeout: 30_000 }).toBe('stopped')
  expect(await job(kept)).toMatchObject({ exec: 'started', waiting: 'paused' })
  study.record.did('停止只影响选中的那个')
  release() // a held program does not notice
  await study.id('desk-switch').click()
  await study.id('task-open-' + a.task_id).click()
  await expect(study.id('job-state-' + a.job_id)).toHaveText('已暂停')
  await study.page.waitForTimeout(2000)
  expect(await job(kept)).toMatchObject({ exec: 'started', waiting: 'paused' })
  study.record.did('重开后仍是暂停')
  await study.id('job-hold-' + a.job_id).click()
  await expect.poll(async () => (await job(kept)).outcome, { timeout: 60_000 }).toBe('succeeded')
  const run = (await job(kept)).receipt!.run!
  expect(study.estimates()).toBe(2)
  study.record.did('继续后完成且不重跑')
  expect(study.recheck('继续后的运行 ' + run, join(study.runs, run), [focus])).toEqual(same)
  study.record.did('独立核对')
  await study.accept([run])
})

test('V339-1 编程助手只交代码：看过改动，研究者授权后才在本机重跑', async ({ study }) => {
  study.helper('helper')
  study.helper('absent', { found: false })
  study.helper('stranger', { login: false })
  await study.select(study.ids.base)
  await study.id('desk-switch').click()
  const [selection] = dirs(join(study.workspace, 'selections'))

  // Each step of a connection is told apart, and none stands for another.
  await study.view('rules')
  for (const [id, step, answer] of [['absent', 'found', 403], ['stranger', 'authenticated', 200]] as const) {
    await study.id('channel-probe-' + id).click()
    // The step is missing before the probe as well. Its answer shows that the
    // core looked.
    await expect.poll(async () => (await study.orders('channels/' + id + '/probe')).map(o => o.status)).toEqual([answer])
    await expect(study.id('channel-probe-' + id)).toBeEnabled()
    await expect(study.id('channel-' + id + '-' + step)).toContainText('缺')
    await expect(study.id('channel-' + id + '-sample_passed')).toHaveAttribute('data-passed', 'false')
  }
  await expect(study.id('channel-stranger-handshake')).toHaveAttribute('data-passed', 'true')
  study.record.did('接入分项显示')
  await study.allow('helper', [selection, ''], ['assist_code'], 'branch')
  await study.view('new').then(() => study.columns('task-new'))
  study.does('helper', 'agent code_only')
  const trial = await study.start('helper', '', '只整理帮助说明', true)
  await expect(study.id('task-state-' + trial)).toHaveText('已完成', { timeout: 60_000 })
  await study.view('rules')
  await expect(study.id('channel-helper-sample_passed')).toHaveAttribute('data-passed', 'true')

  // One that breaks off hands over nothing that could be run.
  study.does('helper', 'agent crash')
  const broke = await study.start('helper', '', '中途失败的改动')
  await expect(study.id('task-state-' + broke)).toHaveText('失败', { timeout: 60_000 })
  await expect(study.id('task-delegation')).toContainText('异常退出')
  await expect(study.id('code-look')).toHaveCount(0)
  study.record.did('异常退出不算完成')

  study.does('helper', 'agent edit_pipeline')
  const runs = dirs(study.runs).length
  const task = await study.start('helper', '', '整理清理脚本的参数写法')
  await expect(study.id('task-state-' + task)).toHaveText('已完成', { timeout: 60_000 })
  expect(study.launches('helper')).toBe(3)
  await study.id('code-look').click()
  await expect(study.id('code-diff')).toContainText('clean.clean(args=args)')
  await expect(study.id('code-change')).toContainText('还没有运行过')
  await study.id('code-impact').selectOption(selection)
  await study.id('code-reason').fill('核对改写后结果不变')
  await study.id('code-by').fill('synthetic-test')
  await study.id('code-propose').click()
  const proposal = (await study.id('code-proposal').innerText()).split(' ').at(-1)!
  await study.shot('desk-code', study.id('code-change'))
  await study.id('code-allow').click()
  await expect(study.id('code-allow')).toHaveText('已允许试跑')
  expect(dirs(study.runs)).toHaveLength(runs)
  study.record.did('只交代码不算运行')

  await study.id('code-lead').click()
  await study.id('preview-' + proposal).click()
  await expect(study.id('preview-panel')).toContainText('v1 · succeeded', { timeout: 30_000 })
  await study.authorize([proposal])

  // Without the statistics program nothing is reproduced.
  await study.restart('/usr/bin:/bin:/usr/sbin:/sbin')
  await study.open(study.ids.base)
  await study.id('run-' + proposal).click()
  const card = study.id('proposal-' + proposal)
  await expect(card).toContainText('没有启动 · 找不到程序 Rscript', { timeout: 30_000 })
  await expect(card).toContainText('此版本无成功运行')
  await study.shot('desk-no-tool', card)
  study.record.did('缺统计环境不算运行')
  await study.restart()
  await study.open(study.ids.base)
  await study.id('version-' + proposal + '-1').click()
  await expect(study.id('preview-panel')).toContainText('v1 · succeeded')
  await study.authorize([proposal])
  const run = await study.run(proposal)
  study.record.did('授权后重跑')
  expect(study.recheck('运行 ' + run, join(study.runs, run))).toEqual(same)
  study.record.did('独立核对')

  // The permission can be seen and taken back.
  await study.id('desk-switch').click()
  await study.view('rules')
  const local = study.id('policy-local')
  await expect(local.locator('p')).toHaveCount(2)
  await local.getByRole('button', { name: '撤销' }).first().click()
  await local.getByRole('button', { name: '撤销' }).first().click()
  await study.id('policy-publish').click()
  await expect(study.id('policy-changed')).toHaveCount(0)
  await expect(local).toHaveCount(0)
  study.record.did('撤回试跑许可')
  await study.accept([run])
})

test('V339-2 只握手的编程助手：没有交出改动，不算接通，也没有结果', async ({ study }) => {
  study.helper('greeter')
  study.does('greeter', 'echo ready')
  await study.open(study.ids.base)
  const runs = dirs(study.runs)
  await study.id('desk-switch').click()
  await study.allow('greeter', [''], ['assist_code'], 'branch')
  for (const step of ['found', 'handshake', 'authenticated', 'authorized']) {
    await expect(study.id('channel-greeter-' + step)).toHaveAttribute('data-passed', 'true')
  }
  const sample = study.id('channel-greeter-sample_passed')
  await expect(sample).toHaveAttribute('data-passed', 'false')
  study.record.did('握手和登录有证据')

  // It may not get a real task before it has shown that it can do one.
  await study.view('new').then(() => study.columns('task-new'))
  await expect(study.id('task-new')).toBeVisible()
  await study.id('task-new-channel').selectOption('greeter')
  await expect(study.id('task-new')).toContainText('还没有通过样例')
  await study.id('task-new-goal').fill('整理清理脚本')
  await study.id('task-new-by').fill('synthetic-test')
  await study.id('task-new-look').click()
  const refused = study.id('task-new').getByRole('alert')
  await expect(refused.or(study.id('task-new-start'))).toBeVisible({ timeout: shows })
  if (await study.id('task-new-start').isVisible()) await study.id('task-new-start').click()
  await expect(refused).toContainText('通道尚不能承接正式任務', { timeout: 30_000 })
  expect(study.launches('greeter')).toBe(0)
  study.record.did('正式任务被拒绝')

  // In its sample it only answers and hands over nothing.
  const task = await study.start('greeter', '', '只整理帮助说明', true)
  await expect.poll(() => study.launches('greeter'), { timeout: 30_000 }).toBe(1)
  await expect(study.id('task-state-' + task)).not.toHaveText('进行中', { timeout: 60_000 })
  await expect(study.id('task-delegation')).toContainText('代码变更 · 未接收')
  await expect(study.id('task-delegation')).toContainText('没有改动')
  await expect(study.id('task-' + task)).not.toContainText('通过核验的运行')
  await expect(study.id('code-look')).toHaveCount(0)
  await study.shot('desk-greeter', study.id('task-' + task))
  // The card keeps what it last read, so it has to ask the core again first.
  const { channels } = await study.request<{ channels: Channel[] }>('channels')
  expect(channels.find(c => c.id === 'greeter')?.access?.sample_passed.passed).toBe(false)
  await study.view('rules')
  await study.id('channel-probe-greeter').click()
  await expect(study.id('channel-probe-greeter')).toBeEnabled({ timeout: 30_000 })
  await expect(sample).toHaveAttribute('data-passed', 'false')
  await expect(sample).toContainText('缺')
  study.record.did('没交改动不通过样例')
  expect(dirs(study.runs)).toEqual(runs)
  await study.id('desk-switch').click()
  await study.id('branch-reload').click()
  await expect(study.id('branch-reload')).toBeEnabled()
  await expect(study.page.locator('article[data-testid^="proposal-prop-"]')).toHaveCount(0)
  study.record.did('没有新运行')
  await study.accept()
})

test('V340 Yuki 接下请求后断线：恢复后读回同一请求，不重发，也不改走别的通道', async ({ study }) => {
  const yuki = study.yuki
  study.paired()
  study.helper('helper')
  study.does('helper', 'agent edit_pipeline')
  await study.open(study.ids.base)
  await study.id('desk-switch').click()
  await study.allow('yuki', [''], ['yuki_delegate'], 'explore')
  await study.allow('helper', [''], ['assist_code'], 'branch')
  await study.view('new')
  await study.columns('task-new')

  // Accepted there, with two pieces of work, and no answer here.
  yuki.works.clear()
  yuki.works.set('w1', { state: 'running', revision: 1, active: true })
  yuki.works.set('w2', { state: 'running', revision: 1, active: true })
  yuki.line('drops')
  const task = await study.start('yuki', '', '核对产品月的规则', true)
  await expect.poll(() => yuki.accepted.size).toBe(1)
  await expect(study.id('task-state-' + task)).not.toHaveText('已完成')
  await expect(study.id('task-unanswered')).toBeVisible()
  study.record.did('接下后断线')

  // The same order over another channel would be the same work twice.
  await study.view('new')
  await study.id('task-new-channel').selectOption('helper')
  await study.id('task-new-goal').fill('核对产品月的规则')
  await study.id('task-new-trial').check()
  await study.id('task-new-look').click()
  await study.id('task-new-start').click({ timeout: shows })
  await expect(study.id('task-new').getByRole('alert')).toContainText('工作绑定冲突')
  expect(study.launches('helper')).toBe(0)
  study.record.did('不改走别的通道')

  // Back again, the service repeats itself before anything changes.
  yuki.line('up')
  await study.id('task-open-' + task).click()
  await expect(study.id('yuki-work-w1')).toContainText('版本 1', { timeout: 60_000 })
  await expect(study.id('task-unanswered')).toHaveCount(0)
  await expect(study.id('yuki-work-w2')).toContainText('仍在执行')
  const queries = yuki.queries()
  await expect.poll(yuki.queries, { timeout: 60_000 }).toBeGreaterThan(queries + 1)
  yuki.works.set('w1', { state: 'succeeded', revision: 2, active: false })
  await expect(study.id('yuki-work-w1')).toContainText('版本 2', { timeout: 60_000 })
  await expect(study.id('task-state-' + task)).not.toHaveText('已完成') // one of two is not all
  yuki.works.set('w2', { state: 'succeeded', revision: 3, active: false })
  await expect(study.id('task-state-' + task)).toHaveText('已完成', { timeout: 60_000 })
  await expect(study.id('yuki-work-w2')).toContainText('版本 3')
  await expect(study.id('task-delegation')).toContainText('执行 有证据 · 产物 有证据')
  study.record.did('两个工作都读回')
  await expect(study.id('task-' + task)).toContainText('费用未知，额度仍被占用')
  study.record.did('未知费用待核实')
  await study.shot('desk-yuki', study.id('task-' + task))
  expect(yuki.sent()).toEqual({ attempts: 1, admitted: 1, ids: 1 })
  expect(yuki.asked()).toEqual([...yuki.accepted.keys()])
  expect(study.launches('helper')).toBe(0)
  study.record.did('只派发一次')
  await study.accept()
})

test('V340-2 对不上的回执由研究者核实：对方仍有工作时不能放弃，实际费用只结算一次', async ({ study }) => {
  const yuki = study.yuki
  study.paired()
  await study.open(study.ids.base)
  await study.id('desk-switch').click()
  await study.allow('yuki', [''], ['yuki_delegate'], 'explore')
  await study.view('new')
  await study.columns('task-new')
  const settle = study.page.locator('.canvas [data-testid^="job-settle-job-"]')
  const send = settle.getByTestId('job-settle-send')
  const spent = async () => {
    await study.view('rules')
    const line = await study.id('budget-status').innerText()
    await study.view('work')
    return line
  }

  // Its receipt belongs to another conversation, so nobody knows what it took.
  yuki.works.clear()
  yuki.works.set('w1', { state: 'running', revision: 1, active: true })
  yuki.line('strays')
  const lost = await study.start('yuki', '', '核对产品月的规则', true)
  await expect(study.id('task-state-' + lost)).toHaveText('待核实', { timeout: 30_000 })
  study.record.did('回执对不上即待核实')
  await settle.locator('summary').click()
  await settle.getByTestId('job-settle-outcome').selectOption('not_found')
  await settle.getByTestId('job-settle-reason').fill('对方说没有这项工作')
  const queries = yuki.queries()
  await send.click()
  await expect(settle.getByRole('alert')).toContainText('无法核实工作')
  expect(yuki.queries()).toBeGreaterThan(queries) // it asked there before it refused
  await expect(study.id('task-state-' + lost)).toHaveText('待核实')
  study.record.did('仍有工作时拒绝放弃')
  yuki.accepted.clear() // now it knows nothing of the request
  await send.click()
  await expect(settle).toHaveCount(0)
  await expect(study.id('task-' + lost)).toContainText('对方说没有这项工作')
  await expect(study.id('task-state-' + lost)).not.toHaveText(/待核实|已完成/)
  study.record.did('确实查无才放弃')

  // Work that ended without a price is charged by the bill, and once.
  yuki.line('up')
  yuki.works.set('w1', { state: 'succeeded', revision: 2, active: false })
  const task = await study.start('yuki', '', '核对定义的写法', true)
  await expect(study.id('task-state-' + task)).toHaveText('已完成', { timeout: 60_000 })
  expect(await spent()).toBe('已用 0 · 预留 1000（其中费用未知 1000） · 排队 0')
  const [bill] = yuki.accepted.keys()
  await settle.locator('summary').click()
  await settle.getByTestId('job-settle-provider_id').fill('another bill')
  await settle.getByTestId('job-settle-usage').fill('3')
  await settle.getByTestId('job-settle-reason').fill('按对方账单')
  await expect(send).toBeDisabled()
  await settle.getByTestId('job-settle-provider_id').fill(bill)
  await study.shot('desk-settle', settle)
  await send.click()
  await expect(settle).toHaveCount(0)
  await expect(study.id('task-' + task)).not.toContainText('费用未知')
  expect(await spent()).toBe('已用 3 · 预留 0 · 排队 0')
  const { jobs } = await study.request<{ jobs: Job[] }>('jobs?task=' + task)
  expect(jobs).toHaveLength(1)
  const [{ job_id }] = jobs
  const books = async () => ({ job: await study.request<Job>('jobs/' + job_id), budget: await study.request<object>('budget?study=t01') })
  const settled = await books()
  const charge = { usage: 3, provider_id: bill, reason: '按对方账单' }
  expect(settled).toMatchObject({ job: { outcome: 'succeeded', cost: 3, cost_state: 'settled', resolution: charge },
    budget: { status: { Consumed: 3, Committed: 0 } } })

  // The same request once more, as after a lost answer, is told the same.
  const path = 'jobs/' + job_id + '/resolve'
  const orders = await study.orders(path)
  expect(orders).toMatchObject([{ status: 200, reply: { job_id, cost: 3, cost_state: 'settled', usage: { [bill]: 3 } } }])
  const [first] = orders
  const order = JSON.parse(first.body) as { request_id: string; body: object }
  expect(order.body).toMatchObject({ ...charge, confirm_usage: true })
  expect(await study.order(path, order)).toEqual(settled.job)
  expect((await study.orders(path))[1]).toEqual(first)
  expect(await books()).toEqual(settled)
  study.record.did('原请求重送得到同一答复')
  // A new request that is well formed gets as far as the books, which are closed.
  expect(await study.order(path, { ...order, request_id: 'f'.repeat(32) })).toMatchObject({ error: { code: 'conflict', message: '工作绑定冲突' } })
  expect((await study.orders(path)).map(o => o.status)).toEqual([200, 200, 409])
  expect(await books()).toEqual(settled)
  expect(await spent()).toBe('已用 3 · 预留 0 · 排队 0')
  study.record.did('费用只结算一次')
  expect(yuki.sent()).toEqual({ attempts: 2, admitted: 2, ids: 2 })
  study.record.did('没有重发')
  await study.accept()
})

test('V341 只准外发汇总：三种入口都看不到原句，撤权后不再派发，本机工作照常', async ({ study }) => {
  study.paired()
  study.helper('helper')
  study.channel('other', 'second')
  const copy = join(study.tools, 'seen')
  study.does('helper', `cp -R "$PWD" '${copy}'\nagent edit_pipeline`)
  await study.select(study.ids.base)
  const proposal = await study.propose('group', '样例预览', [focus])
  await study.id('desk-switch').click()
  const [selection] = dirs(join(study.workspace, 'selections'))
  await study.allow('local', [selection, ''])
  await study.allow('other', [selection, ''])
  await study.allow('helper', [''], ['assist_code'], 'branch')
  await study.allow('yuki', [''], ['yuki_delegate'], 'explore')
  await study.qualify('local', proposal)
  await study.qualify('other', proposal)
  study.service.say(() => '看过汇总')
  for (const channel of ['local', 'other']) {
    await study.start(channel, selection, '核对汇总 ' + channel)
    await expect(study.id('task-said-1')).toHaveText('看过汇总', { timeout: 30_000 })
  }
  for (const channel of ['helper', 'yuki']) {
    const task = await study.start(channel, '', '核对汇总 ' + channel, true)
    await expect(study.id('task-state-' + task)).toHaveText('已完成', { timeout: 60_000 })
  }

  // The sentences and record numbers of the study, looked for in all that left.
  const rows = execFileSync('/usr/bin/python3', ['-I', '-c', 'import csv,json,sys; print(json.dumps([[r["comment_id"],r["text"]] for r in csv.DictReader(open(sys.argv[1],encoding="utf-8-sig"))]))',
    study.info.outputPath('samples', 't01', 'data', 'comments.csv')], { encoding: 'utf8' })
  const secret = [...new Set((JSON.parse(rows) as [string, string][]).flat())].filter(s => s.length > 3)
  expect(secret.length).toBeGreaterThan(100)
  const files = (dir: string): string[] => readdirSync(dir, { withFileTypes: true })
    .flatMap(f => [f.name, ...f.isDirectory() ? files(join(dir, f.name)) : f.isFile() ? [readFileSync(join(dir, f.name), 'utf8')] : []])
  // Each of them really got its order, so an empty list proves something.
  const heard = { model: study.service.heard.map(told), yuki: study.yuki.heard.map(told), helper: study.heard('helper').map(words) }
  for (const [name, said] of [['model', '核对汇总 local'], ['model', '核对汇总 other'], ['yuki', '核对汇总 yuki'], ['helper', '核对汇总 helper']] as const) {
    expect(heard[name].some(t => t.includes(said)), said).toBe(true)
  }
  const copied = files(copy).map(words)
  expect(copied.length).toBeGreaterThan(1)
  for (const [step, texts] of [['模型请求无原句', heard.model], ['助手副本与指令无原句', [...heard.helper, ...copied]], ['Yuki 请求无原句', heard.yuki]] as const) {
    expect(secret.filter(s => texts.some(t => t.includes(s))), step).toEqual([])
    study.record.note(step + ' · 查过 ' + texts.length + ' 份内容，' + secret.length + ' 条原句和记录号')
    study.record.did(step)
  }

  // A goal that names a record is stopped before any of them hears it.
  const counts = () => [study.service.requests.length, study.yuki.posts(), study.launches('helper')]
  const before = counts()
  const tried = async (channel: string, goal: string, why: RegExp) => {
    await study.view('new')
    await study.id('task-new-channel').selectOption(channel)
    await study.id('task-new-selection').selectOption('')
    await study.id('task-new-goal').fill(goal)
    await study.id('task-new-look').click()
    const refused = study.id('task-new').getByRole('alert')
    await expect(refused.or(study.id('task-new-start'))).toBeVisible({ timeout: shows })
    if (await study.id('task-new-start').isVisible()) await study.id('task-new-start').click()
    // Either the order is refused, or its task stands there blocked.
    const blocked = study.page.locator('.canvas [data-testid^="task-state-"][data-mark=blocked]')
    await expect(refused.or(blocked)).toBeVisible({ timeout: 30_000 })
    await expect(refused.or(blocked.locator('..'))).toContainText(why)
    if (await blocked.isVisible()) await expect(study.id('desk').locator('.canvas h2').first()).toHaveText(goal)
  }
  for (const channel of ['local', 'other', 'helper', 'yuki']) await tried(channel, '看看 c00650 这一条', /受限内容，禁止外发/)
  expect(counts()).toEqual(before)
  study.record.did('点名记录的目标被拦下')

  await study.view('rules')
  const grants = study.id('policy').getByRole('button', { name: '撤销' })
  await expect(grants.first()).toBeVisible() // the policy is read first
  while (await grants.count()) await grants.first().click()
  await study.id('policy-publish').click()
  await expect(study.id('policy-changed')).toHaveCount(0)
  for (const channel of ['local', 'other', 'helper', 'yuki']) {
    await expect(study.id('channel-' + channel + '-authorized')).toHaveAttribute('data-passed', 'false')
  }
  for (const channel of ['local', 'other', 'helper', 'yuki']) await tried(channel, '撤权之后 ' + channel, /没有有效授予|缺 authorized/)
  expect(counts()).toEqual(before)
  study.record.did('撤权后不派发')

  await study.id('desk-switch').click()
  await study.authorize([proposal])
  const run = await study.run(proposal)
  study.record.did('本机工作继续')
  expect(study.recheck('运行 ' + run, join(study.runs, run), [focus])).toEqual(same)
  study.record.did('独立核对')
  await study.accept([run])
})

test('V342 从 Yuki 对话回到原分支；断开后，树、旧版和手动运行都还在', async ({ study }) => {
  study.paired()
  study.yuki.wrote(['e1', '#ariadne idea t01/base/x@' + study.ids.base + ' 试试另一个规则'],
    ['e1', '#ariadne idea t01/base/x@' + study.ids.base + ' 试试另一个规则'], ['e2', '#ariadne pending t01'])
  await study.select(study.ids.base)
  const proposal = await study.propose('group', '恢复一组', [focus])
  await study.id('desk-switch').click()
  await study.allow('yuki', [''], ['yuki_delegate'], 'explore')
  await study.view('new')
  await study.columns('task-new')
  await study.view('rules')
  const pull = study.id('channel-ideas-yuki')
  await study.id('channel-yuki').locator('details', { has: pull }).locator('summary').first().click()
  for (let i = 0; i < 2; i++) {
    await pull.click()
    await expect(pull).toBeEnabled()
    expect(study.yuki.pages()).toBeGreaterThan(i)
  }
  await expect(study.id('channel-yuki').getByRole('alert')).toHaveCount(0)
  await study.view('drafts')
  const ideas = study.id('ideas').locator('article[data-testid^="idea-"]')
  await expect(ideas.first()).toContainText('试试另一个规则')
  await study.shot('desk-ideas', study.id('ideas'))
  await expect(ideas).toHaveCount(1) // delivered twice and fetched twice
  await expect(ideas.first()).toContainText('对话 notes · 事件 e')
  study.record.did('重复提交只有一份草稿')
  await expect(study.page.locator('[data-testid^="query-"]')).toHaveCount(1)
  await expect(study.id('pending-t01')).toContainText('恢复一组 · 预览过，还没有授权')
  expect(study.yuki.posts()).toBe(0)
  study.record.did('待决查询只在本机显示')

  // From another run, the idea leads back to the branch it names.
  await study.id('desk-switch').click()
  await study.id('coef-' + study.ids.interaction).click()
  await expect(study.id('ctx-run')).toHaveAttribute('title', study.ids.interaction)
  await study.id('desk-switch').click()
  await study.id('ideas').getByRole('button', { name: '回到这个分支' }).first().click()
  await expect(study.id('ctx-run')).toHaveAttribute('title', study.ids.base)
  study.record.did('回到原分支')

  study.yuki.line('down')
  await study.id('desk-switch').click()
  await study.view('rules')
  await study.id('channel-yuki').locator('details', { has: pull }).locator('summary').first().click()
  await pull.click()
  await expect(study.id('channel-yuki').getByRole('alert')).toContainText('Yuki 服務無法連接', { timeout: 30_000 })
  await study.view('drafts')
  await expect(ideas).toHaveCount(1)
  await study.id('pending-proposal-' + proposal).click()
  await expect(study.id('proposal-' + proposal)).toBeInViewport()
  for (const run of [study.ids.interaction, study.ids.base]) {
    await study.id('coef-' + run).click()
    await expect(study.id('ctx-run')).toHaveAttribute('title', run)
  }
  await study.id('version-' + proposal + '-1').click()
  await expect(study.id('preview-panel')).toContainText('v1 · succeeded')
  study.record.did('断开后查树和旧版')
  await study.authorize([proposal])
  const run = await study.run(proposal)
  study.record.did('断开后手动运行')
  expect(study.recheck('运行 ' + run, join(study.runs, run), [focus])).toEqual(same)
  study.record.did('独立核对')
  await study.open(study.ids.base)
  await study.contrast([run])
  expect(study.yuki.posts()).toBe(0)
  study.record.did('没有向 Yuki 发送消息')
  await study.accept([run])
})

// This one comes last. It fails if a scene above failed or was taken out.
test('验收纪录：四条通道的合成场景都做过并通过', async ({}, info) => {
  for (const path of paths) {
    const { synthetic, real } = json<Entry>(join(info.project.outputDir, 'acceptance', path + '.json'))
    expect(synthetic.missing, path).toEqual([])
    expect(synthetic.status, path).toBe('pass')
    expect(real.status, path).toBe('pending')
  }
})
