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
  const made = /\d{8}T\S+/.exec(await layer.innerText())![0]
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
})
