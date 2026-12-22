import { execFileSync } from 'node:child_process'
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect } from '@playwright/test'
import { dirs, text } from './branches'
import { broken, recheck, test, toolCall } from './desk'

// The time covers the baseline runs that each scene starts from.
test.describe.configure({ timeout: 300_000 })

test('让一个模型动手：看过外发内容才开始，授权后才运行，重开窗口接回原任务', async ({ study }) => {
  await study.select(study.ids.base)
  const proposal = await study.propose('group', '样例预览', ['08-2025-05'])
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

  study.service.play('model/normal.json', { base: () => study.ids.base, group: toolCall(3), group_run: toolCall(5) })
  await study.id('task-new-start').click()
  const state = study.page.locator('[data-testid^="task-state-"]')
  await expect(state).toHaveText('待授权运行', { timeout: 60_000 })
  const id = (await state.getAttribute('data-testid'))!.slice('task-state-'.length)
  expect(study.service.requests).toHaveLength(before + 5)
  expect(dirs(study.runs)).toHaveLength(runs) // nothing ran without permission
  await study.shot('desk-asks', study.id('task-asks'))

  // The researcher looks at the proposal itself and permits one run.
  await study.id('task-authorize').click()
  const card = study.page.locator('article[data-testid^="proposal-prop-"][data-selected=true]')
  await expect(card).toBeInViewport({ timeout: 30_000 })
  const asked = (await card.getAttribute('data-testid'))!.slice('proposal-'.length)
  await study.authorize([asked])
  await study.id('desk-switch').click()
  await study.id('task-go-on').click()
  await expect(study.id('task-state-' + id)).toHaveText('已完成', { timeout: 60_000 })
  expect(study.service.requests).toHaveLength(before + 8)
  expect(dirs(study.runs)).toHaveLength(runs + 1)
  const layer = study.id('task-layer-artifacts')
  await expect(layer).toHaveAttribute('data-state', 'present')
  const made = (await layer.locator('[title]').first().getAttribute('title'))!.split(' ')[0]
  for (const sent of study.service.requests) expect(sent).not.toContain(text)
  await study.shot('desk-done', study.id('task-usage'))

  // The original, the branch that ran and the proposal for all batches stand
  // side by side. Nobody permitted the last one, so it has no run.
  await study.id('desk-switch').click()
  await study.contrast([made])
  await study.shot('desk-contrast', study.id('contrast-table'))
  const whole = study.page.locator('article[data-testid^="proposal-prop-"]').filter({ hasText: '· batch' })
  await expect(whole).toHaveCount(1)
  await expect(whole).toContainText('未授权')
  await expect(whole).toContainText('此版本无成功运行')

  // The check is worth something only if it finds planted faults.
  expect(recheck(study, join(study.runs, made), ['08-2025-05'])).toEqual({ status: 0, differences: 'PASS' })
  expect(recheck(study, broken(study))).toEqual({ status: 0, differences: 'PASS' })
  const dropped = recheck(study, broken(study, 'consistent-drop.patch'))
  expect(dropped.status).toBe(1)
  expect(dropped.differences).toContain('member c00002: missing')
  const shifted = recheck(study, broken(study, 'coef-shift.patch'))
  expect(shifted.status).toBe(1)
  expect(shifted.differences).toMatch(/^coef x delta=/m)
  expect(shifted.differences).not.toContain('member')

  // The core and the task are still there after the window was closed.
  await study.app!.close()
  await study.launch()
  await study.id('desk-switch').click()
  await study.id('task-open-' + id).click()
  await expect(study.id('task-state-' + id)).toHaveText('已完成')
  expect(study.service.requests).toHaveLength(before + 8)
  await study.accept('direct', [made], ['真实服务商的凭据与额度', '真实研究的原始评论'])
})

test('接管后旧回合只留在旧任务，交还后另一个模型从交接内容接着做', async ({ study }) => {
  study.channel('second', 'other')
  await study.select(study.ids.base)
  const proposal = await study.propose('group', '样例预览', ['08-2025-05'])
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

  await study.id('task-takeover').click()
  await expect(study.id('task-state-' + old)).toContainText('已接管')
  answer()
  await expect(study.id('task-turn-1')).toContainText('已完成', { timeout: 30_000 })
  await expect(study.id('task-said-1')).toHaveText('读取基准。')
  await expect(study.id('task-state-' + old)).toHaveText('已接管')
  expect(study.service.requests).toHaveLength(before + 1)
  await study.shot('desk-taken', study.id('task-takeover-state'))

  // The researcher runs the group that they decided on and adopts only that.
  await study.id('desk-switch').click()
  await study.authorize([proposal])
  const run = await study.run(proposal)
  await study.adopt(proposal, run, 'group')
  await study.id('desk-switch').click()
  const back = study.id('task-handback')
  await back.locator('summary').click()
  await study.id('task-handback-changes').fill('只采纳本组 08-2025-05，依据是运行 ' + run)
  await study.id('task-handback-exceptions').fill('本组同文逐条计数')
  await study.id('task-handback-next').fill('说明采纳范围，不再改全局规则')
  await study.id('task-handback-send').click()
  await expect(study.id('task-takeover-state')).toHaveCount(0)

  // Another core and another model go on. The model gets the decisions, not
  // the old conversation.
  await study.restart()
  await study.id('desk-switch').click()
  await study.id('task-open-' + old).click()
  await expect(study.id('task-turn-1')).toContainText('已完成')
  study.service.say(content => '采纳范围是本组 08-2025-05，依据是 ' + (/运行 (\d{8}T[\w.-]+)/.exec(content)?.[1] ?? '没有收到'))
  await study.id('task-move').locator('summary').click()
  await study.id('task-move-channel').selectOption('second')
  await study.id('task-move-send').click()
  await expect.poll(() => study.service.requests.length, { timeout: 30_000 }).toBe(before + 2)
  const sent = study.service.requests.at(-1)!
  for (const x of ['只采纳本组', run, '本组同文逐条计数', '不能做的事']) expect(sent).toContain(x)
  for (const x of [text, '读取基准']) expect(sent).not.toContain(x)
  // The new task is the one on screen.
  await expect(study.id('task-said-1')).toContainText('依据是 ' + run, { timeout: 30_000 })
  await expect(study.id('task-handoff')).toContainText(old)
  await study.shot('desk-next', study.id('task-said-1'))
  await study.accept('t11-real', [run], ['真实研究的原始评论', '两个真实模型的凭据'])
})

test('一个留在后台，一个停止，另开一个：离开再回来，谁也没有多发一次', async ({ study }) => {
  await study.select(study.ids.base)
  const proposal = await study.propose('group', '样例预览', ['08-2025-05'])
  await study.id('desk-switch').click()
  const [selection] = dirs(join(study.workspace, 'selections'))
  await study.allow('local', [selection, ''], ['model_call', 'read_summary', 'propose', 'preview', 'background'], 'explore')
  await study.qualify('local', proposal)

  // Each answer waits until this test lets it go.
  const gates: Record<string, () => void> = {}
  const waits = Object.fromEntries(['甲', '乙', '丙'].map(k => [k, new Promise<void>(go => { gates[k] = go })]))
  const of = (content: string) => Object.keys(waits).find(k => content.includes('任务' + k))!
  study.service.say(async content => { await waits[of(content)]; return '任务' + of(content) + '的回答' })
  const sent = () => study.service.requests.map(of).filter(Boolean).join('')

  // The first order is kept here, to send it once more later.
  const order = { request_id: 'e'.repeat(32), channel: 'local', study: 't01', base_run: study.ids.base, selection, goal: '任务甲',
    by: 'synthetic-test', limits: { turns: 8 },
    fields: { key: 'comment_id', account: 'account', text: 'text', label: 'label', relations: ['unit', 'product', 'month'] } }
  const seen = await study.post<{ visible_copy: { sha256: string } }>('tasks', order)
  const confirmed = { ...order, copy_sha256: seen.visible_copy.sha256 }
  const { task_id: a } = await study.post<{ task_id: string }>('tasks', confirmed)
  await study.id('desk-view-work').click()
  await study.id('task-open-' + a).click()
  await expect(study.id('task-' + a)).toContainText('策略允许关窗后继续')
  await expect.poll(sent).toBe('甲')
  const b = await study.start('local', selection, '任务乙')
  await expect.poll(sent).toBe('甲乙')
  await study.id('task-stop').click()
  await expect(study.id('task-state-' + b)).toHaveText('正在停止')

  // The policy lets both go on, so the window closes without a question.
  const core = await study.core()
  const gone = study.app!.waitForEvent('close')
  await study.closing()
  await gone
  gates['甲']()
  gates['乙']()
  await study.launch()
  expect(await study.core()).toBe(core)
  await study.id('desk-switch').click()
  await study.id('task-open-' + a).click()
  await expect(study.id('task-said-1')).toHaveText('任务甲的回答', { timeout: 30_000 })
  await study.id('task-open-' + b).click()
  await expect(study.id('task-state-' + b)).toHaveText('已停止', { timeout: 30_000 })
  await expect(study.id('task-turn-1')).toBeVisible() // the late receipt stays with its task

  // A new window has no run chosen yet.
  await study.id('desk-switch').click()
  await study.open(study.ids.base)
  await study.id('desk-switch').click()
  const c = await study.start('local', selection, '任务丙')
  await expect.poll(sent).toBe('甲乙丙')
  gates['丙']()
  await expect(study.id('task-said-1')).toHaveText('任务丙的回答', { timeout: 30_000 })
  expect(new Set([a, b, c]).size).toBe(3)

  // The same start order once more, as after a lost reply, finds the task.
  expect(await study.post('tasks', confirmed)).toMatchObject({ task_id: a })
  await expect(study.page.locator('[data-testid^="task-open-agent-"]')).toHaveCount(4) // these and the sample
  await study.shot('desk-three', study.id('task-list'))
  expect(sent()).toBe('甲乙丙')
})

test('编程助手只交代码：看过改动，研究者授权后才在本机重跑', async ({ study }) => {
  study.helper('helper')
  study.helper('absent', { found: false })
  study.helper('stranger', { login: false })
  await study.select(study.ids.base)
  await study.id('desk-switch').click()
  const [selection] = dirs(join(study.workspace, 'selections'))

  // Each step of a connection is told apart, and none stands for another.
  await study.view('rules')
  for (const [id, step] of [['absent', 'found'], ['stranger', 'authenticated']] as const) {
    await study.id('channel-probe-' + id).click()
    await expect(study.id('channel-' + id + '-' + step)).toContainText('缺')
    await expect(study.id('channel-' + id + '-sample_passed')).toHaveAttribute('data-passed', 'false')
  }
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
  await expect(study.id('task-state-' + broke)).not.toHaveText('进行中', { timeout: 60_000 })
  await expect(study.id('task-state-' + broke)).not.toHaveText('已完成')
  await expect(study.id('code-look')).toHaveCount(0)

  study.does('helper', 'agent edit_pipeline')
  const runs = dirs(study.runs).length
  const task = await study.start('helper', '', '整理清理脚本的参数写法')
  await expect(study.id('task-state-' + task)).toHaveText('已完成', { timeout: 60_000 })
  expect(study.launches('helper')).toBe(3)
  await study.id('code-look').click()
  await expect(study.id('code-diff')).toContainText('+')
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
  await study.restart()
  await study.open(study.ids.base)
  await study.id('version-' + proposal + '-1').click()
  await expect(study.id('preview-panel')).toContainText('v1 · succeeded')
  await study.authorize([proposal])
  const run = await study.run(proposal)
  expect(recheck(study, join(study.runs, run))).toEqual({ status: 0, differences: 'PASS' })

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
  await study.accept('assist', [run], ['真实编程助手的登录与额度'])
})

test('Yuki 接下请求后断线：恢复后读回同一请求，不重发，也不改走别的通道', async ({ study }) => {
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

  // The same order over another channel would be the same work twice.
  await study.view('new')
  await study.id('task-new-channel').selectOption('helper')
  await study.id('task-new-goal').fill('核对产品月的规则')
  await study.id('task-new-trial').check()
  await study.id('task-new-look').click()
  await study.id('task-new-start').click({ timeout: 30_000 })
  await expect(study.id('task-new').getByRole('alert')).toBeVisible()
  expect(study.launches('helper')).toBe(0)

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
  await expect(study.id('task-' + task)).toContainText('费用未知，额度仍被占用')
  await study.shot('desk-yuki', study.id('task-' + task))
  expect([yuki.posts(), yuki.accepted.size]).toEqual([1, 1])
  expect(study.launches('helper')).toBe(0)
  await study.accept('yuki', [], ['真实 Yuki 入口与设备', 'Yuki 内显示待决事项的只读插件'])
})

test('只准外发汇总：三种入口都看不到原句，撤权后不再派发，本机工作照常', async ({ study }) => {
  study.paired()
  study.helper('helper')
  study.channel('other', 'second')
  const copy = join(study.tools, 'seen')
  study.does('helper', `cp -R "$PWD" '${copy}'\nagent edit_pipeline`)
  await study.select(study.ids.base)
  const proposal = await study.propose('group', '样例预览', ['08-2025-05'])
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
    .flatMap(f => f.isDirectory() ? files(join(dir, f.name)) : f.isFile() ? [readFileSync(join(dir, f.name), 'utf8')] : [])
  const left = { model: study.service.requests, yuki: study.yuki.bodies, helper: files(copy) }
  for (const [name, texts] of Object.entries(left)) {
    expect(texts.length, name).toBeGreaterThan(1)
    expect(secret.filter(s => texts.some(t => t.includes(s))), name).toEqual([])
  }

  // A goal that names a record is stopped before any of them hears it.
  const heard = () => [study.service.requests.length, study.yuki.posts(), study.launches('helper')]
  const before = heard()
  const tried = async (channel: string, goal: string) => {
    await study.view('new')
    await study.id('task-new-channel').selectOption(channel)
    await study.id('task-new-selection').selectOption('')
    await study.id('task-new-goal').fill(goal)
    await study.id('task-new-look').click()
    const refused = study.id('task-new').getByRole('alert')
    await expect(refused.or(study.id('task-new-start'))).toBeVisible({ timeout: 30_000 })
    if (await study.id('task-new-start').isVisible()) await study.id('task-new-start').click()
    // Either the order is refused, or its task stands there blocked.
    const blocked = study.page.locator('.canvas [data-testid^="task-state-"][data-mark=blocked]')
    await expect(refused.or(blocked)).toBeVisible({ timeout: 30_000 })
    if (await blocked.isVisible()) await expect(study.id('desk').locator('.canvas h2').first()).toHaveText(goal)
  }
  for (const channel of ['local', 'other', 'helper', 'yuki']) await tried(channel, '看看 c00650 这一条')
  expect(heard()).toEqual(before)

  await study.view('rules')
  const grants = study.id('policy').getByRole('button', { name: '撤销' })
  await expect(grants.first()).toBeVisible() // the policy is read first
  while (await grants.count()) await grants.first().click()
  await study.id('policy-publish').click()
  await expect(study.id('policy-changed')).toHaveCount(0)
  for (const channel of ['local', 'other', 'helper', 'yuki']) {
    await expect(study.id('channel-' + channel + '-authorized')).toHaveAttribute('data-passed', 'false')
  }
  for (const channel of ['local', 'other', 'helper', 'yuki']) await tried(channel, '撤权之后 ' + channel)
  expect(heard()).toEqual(before)

  await study.id('desk-switch').click()
  await study.authorize([proposal])
  const run = await study.run(proposal)
  expect(recheck(study, join(study.runs, run), ['08-2025-05'])).toEqual({ status: 0, differences: 'PASS' })
})

test('从 Yuki 对话回到原分支；断开后，树、旧版和手动运行都还在', async ({ study }) => {
  study.paired()
  study.yuki.wrote(['e1', '#ariadne idea t01/base/x@' + study.ids.base + ' 试试另一个规则'],
    ['e2', '#ariadne idea t01/base/x@' + study.ids.base + ' 试试另一个规则'], ['e2', '#ariadne idea t01/base/x@' + study.ids.base + ' 试试另一个规则'],
    ['e3', '#ariadne pending t01'])
  await study.select(study.ids.base)
  const proposal = await study.propose('group', '恢复一组', ['08-2025-05'])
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
  }
  await study.view('drafts')
  const ideas = study.id('ideas').locator('article[data-testid^="idea-"]')
  await expect(ideas.first()).toContainText('试试另一个规则')
  await study.shot('desk-ideas', study.id('ideas'))
  const count = await ideas.count()
  expect(count).toBe(2) // two messages, one of them delivered twice
  await expect(ideas.first()).toContainText('对话 notes · 事件 e')
  await expect(study.id('pending-t01')).toContainText('恢复一组 · 预览过，还没有授权')
  expect(study.yuki.posts()).toBe(0)

  // From another run, the idea leads back to the branch it names.
  await study.id('desk-switch').click()
  await study.id('coef-' + study.ids.interaction).click()
  await expect(study.id('ctx-run')).toHaveAttribute('title', study.ids.interaction)
  await study.id('desk-switch').click()
  await study.id('ideas').getByRole('button', { name: '回到这个分支' }).first().click()
  await expect(study.id('ctx-run')).toHaveAttribute('title', study.ids.base)

  study.yuki.line('down')
  await study.id('desk-switch').click()
  await study.view('rules')
  await study.id('channel-yuki').locator('details', { has: pull }).locator('summary').first().click()
  await pull.click()
  await expect(study.id('channel-yuki').getByRole('alert')).toBeVisible({ timeout: 30_000 })
  await study.view('drafts')
  await expect(ideas).toHaveCount(count)
  await study.id('pending-proposal-' + proposal).click()
  await study.id('proposal-' + proposal).scrollIntoViewIfNeeded()
  await study.authorize([proposal])
  const run = await study.run(proposal)
  expect(recheck(study, join(study.runs, run), ['08-2025-05'])).toEqual({ status: 0, differences: 'PASS' })
  await study.open(study.ids.base)
  await study.contrast([run])
  expect(study.yuki.posts()).toBe(0)
})
