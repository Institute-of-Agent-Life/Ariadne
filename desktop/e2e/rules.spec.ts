import { rmSync } from 'node:fs'
import { join } from 'node:path'
import { expect } from '@playwright/test'
import { json, test } from './branches'

test.setTimeout(240_000)

// As after an older backup that has only some of the files.
test('策略和额度缺了最后一版：写明缺什么，由研究者重新发布，旧的一版不会回来', async ({ study: d }) => {
  await d.open(d.ids.base)
  await d.id('desk-switch').click()
  await d.id('desk-view-rules').click()
  for (const version of [1, 2]) {
    await d.id('policy-risk-preview').click()
    await d.id('policy-publish').click()
    await expect(d.id('policy').locator('h2')).toContainText('版本 ' + version)
    await d.id('budget-cost').fill(String(100 - version))
    await d.id('budget-publish').click()
    await expect(d.id('budget').locator('h2')).toContainText('版本 ' + version)
  }
  const files = { policy: join(d.workspace, 'policy', 't01@synthetic'), budget: join(d.workspace, 'budget') }
  for (const dir of Object.values(files)) rmSync(join(dir, 'v2.json'))
  await d.id('policy-reload').click()
  await d.id('budget').getByRole('button', { name: '重新读取' }).click()
  for (const part of ['第 2 版遗失或读不懂', '以前的授予一律不会恢复', '还没有结束的工作会全部停下', '第 3 版']) {
    await expect(d.id('policy-lost')).toContainText(part)
  }
  await expect(d.id('policy-risk-preview')).not.toBeChecked() // the first version had it
  await d.shot('policy-lost', d.id('policy-lost'))
  await expect(d.id('budget-lost')).toContainText('第 2 版遗失或读不懂')
  await expect(d.id('budget-cost')).toHaveValue('')
  await d.shot('budget-lost', d.id('budget-lost'))
  await d.id('policy-publish').click()
  await expect(d.id('policy').locator('h2')).toContainText('版本 3')
  await d.id('budget-cost').fill('70')
  await d.id('budget-publish').click()
  await expect(d.id('budget').locator('h2')).toContainText('版本 3')
  for (const id of ['policy-lost', 'budget-lost', 'budget-unsaid']) await expect(d.id(id)).toHaveCount(0)
  for (const dir of Object.values(files)) expect(json<object>(join(dir, 'v3.json'))).toMatchObject({ version: 3, repaired: { last: 2, missing: [2] } })
})
