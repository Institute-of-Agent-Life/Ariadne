import { join } from 'node:path'
import { expect } from '@playwright/test'
import { dirs, text } from './branches'
import { test, toolCall } from './desk'

test('让一个模型动手：看过外发内容才开始，授权后才运行，重开窗口接回原任务', async ({ study }) => {
  test.setTimeout(240_000)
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
  for (const sent of study.service.requests) expect(sent).not.toContain(text)
  await study.shot('desk-done', study.id('task-usage'))

  // The core and the task are still there after the window was closed.
  await study.app!.close()
  await study.launch()
  await study.id('desk-switch').click()
  await study.id('task-open-' + id).click()
  await expect(study.id('task-state-' + id)).toHaveText('已完成')
  expect(study.service.requests).toHaveLength(before + 8)
})
