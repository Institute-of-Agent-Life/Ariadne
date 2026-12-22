import { expect } from '@playwright/test'
import { resolve } from 'node:path'
import { json, test } from './branches'

test.setTimeout(150_000)

const originals = [
  '自动保存覆盖了草稿，我只好重写。','自动保存覆盖了草稿，我只好重写。','日期被改了，我得逐条改回来。',
  '喜欢新的配色。','今天第一次用。','可以按日期查找。','希望能调字号。','同步很快。'
]
const key = (n:number) => 'c0000'+n
const gap = '缺依據：c00002 在定義 b 下未定'

test('T02：身份与定义四格、缺依据、八条原句和逐条标签差异',async ({study:d}) => {
  await d.open(d.ids.merge)
  const keep = await d.propose('batch','逐条保留',['keep'])
  const exclude = await d.propose('batch','整组排除',['exclude'])
  const definition = await d.propose('definition','定义乙',['b'])
  const records = d.id('preview-records')
  await expect(records.locator('summary')).toHaveText(['c00002 · relabeled','c00003 · relabeled'])
  for (const [i,state] of ['undetermined','determined'].entries()) {
    const change = records.locator('details').nth(i)
    await change.locator('summary').click()
    await expect(change.locator('p').first()).toContainText(/in_numerator 1.*label_state determined/)
    await expect(change.locator('p').last()).toContainText(new RegExp('in_numerator 0.*label_state '+state))
  }
  await d.shot('01-labels',records)
  await d.id('check-'+keep).check()
  await d.id('check-'+definition).check()
  const cell = await d.propose('cell','保留与定义乙')
  await expect(d.id('preview-panel')).toContainText(gap)
  await d.shot('02-gap-preview',d.id('preview-panel'))
  await d.authorize([keep,exclude,definition,cell],'03-grid-confirm')
  const kept = await d.run(keep)
  const excluded = await d.run(exclude)
  const defined = await d.run(definition)
  const missing = await d.run(cell,true)
  const grid = [kept,defined,missing]
  await d.contrast(grid,'01-2025-03','c00002',grid)
  const result = d.id('contrast-grid-result')
  await expect(result.locator('h3')).toHaveText('四格 · 交互偏离 — 缺依據')
  await expect(result.locator('p')).toHaveCount(4)
  await expect(result.locator('p').last()).toContainText(gap)
  await expect(result.locator('p').last()).not.toContainText('入样')
  await expect(d.row(missing)).toContainText('退出码 3 · '+gap)
  await expect(d.row(missing)).toContainText('估计 —')
  await expect(d.row(defined)).toContainText('label · changed · determined true → undetermined false')
  await expect(d.row(defined)).toContainText('焦点单位 1/7')
  await d.shot('04-grid',result)
  await d.shot('05-gap',d.row(missing).locator('h3'))
  await d.id('contrast-verify').click()
  await expect(d.id('verify-result')).toHaveText('重放通过')
  // Reload the tree to include the newly published runs.
  await d.page.reload()
  for (const [name,run,num,den] of [
    ['merge',d.ids.merge,[1,3],[1,3,4,5,6,7,8]],['keep',kept,[1,2,3],[1,2,3,4,5,6,7,8]],
    ['exclude',excluded,[3],[3,4,5,6,7,8]],['definition',defined,[1],[1,3,4,5,6,7,8]]
  ] as const) {
    await d.open(run)
    await d.id('unit-cell-01-2025-03').click()
    await expect(d.id('unit-numerator-members')).toHaveText('分子 '+num.length+' · '+num.map(key).join('、'))
    await expect(d.id('unit-denominator-members')).toHaveText('分母 '+den.length+' · '+den.map(key).join('、'))
    await expect(d.id('panel-unit').locator('.members button')).toHaveCount(8)
    await d.shot(name+'-ratio',d.id('unit-numerator-members'))
    for (const [i,original] of originals.entries()) {
      const id = key(i+1)
      await d.id('unit-member-'+id).click()
      await expect(d.id('record-text-'+id)).toHaveText(original)
      await expect(d.id('ctx-run')).toHaveAttribute('title',run)
      const record = d.id('panel-record')
      if (name === 'definition' && i === 1) {
        await expect(record.locator('.trail')).toContainText('标签未定')
        await expect(record).toContainText('排除')
      } else {
        await expect(record.locator('.trail')).not.toContainText('标签未定')
        await expect(record).toContainText('分子标注 '+(i < (name === 'definition' ? 1 : 3) ? '是' : '否'))
      }
      if (i === 1 || i === 2) await d.shot(name+'-'+id,record)
    }
  }
})

interface Spec {
  groups:{id:string; positive:number; denominator:number; unknown:string[]}[]
  cases:{id:string; constraints:{kind:string; item:string; other?:string; value?:number}[]
    expected: {legal:number; a_more:number; tie:number; b_more:number; min_pp:number; max_pp:number}}[]
}

test('T03：四列与 exclusive 的计数、极值及可行赋值',async ({study:d}) => {
  const {groups,cases} = json<Spec>(resolve('../examples/p03-bounds/t03.json'))
  expect(cases.map(c => c.id)).toEqual(['independent','fixed-a','fixed-b','paired','exclusive'])
  await d.open(d.ids.base)
  const panel = d.id('bounds-panel')
  await panel.locator('summary').click()
  await d.id('bounds-synthetic').check()
  for (const g of groups) {
    for (const field of ['positive','denominator','unknown'] as const)
      await d.id('bounds-'+g.id+'-'+field).fill(String(g[field]))
  }
  for (const [i,c] of cases.entries()) {
    if (i) await d.id('bounds-add-case').click()
    await d.id('case-'+i).fill(c.id)
    for (const [j,q] of c.constraints.entries()) {
      const suffix = '-'+i+'-'+j
      await d.id('add-constraint-'+i).click()
      await d.id('kind'+suffix).selectOption(q.kind)
      await d.id('item'+suffix).selectOption(q.item)
      if (q.other) await d.id('other'+suffix).selectOption(q.other)
      else await d.id('value'+suffix).selectOption(String(q.value))
    }
  }
  await d.shot('01-exclusive',d.id('case-4'))
  await d.id('bounds-submit').click()
  await expect(panel).toContainText('賦值數不是各情況的機率；共享賬號本身不是同標的依據')
  for (const {id,constraints,expected:r} of cases) {
    const row = d.id('bounds-row-'+id)
    await expect(row.locator('p').first()).toHaveText('合法 '+r.legal+' · 甲多 '+r.a_more+' · 平局 '+r.tie+' · 乙多 '+r.b_more)
    for (const [index,bound] of [r.min_pp,r.max_pp].entries()) {
      const line = await row.locator('p').nth(index+2).innerText()
      expect(line.split(' · ')[0]).toBe((index ? '最大 ' : '最小 ')+bound)
      const values = Object.fromEntries([...line.matchAll(/([ab][1-4])=([01])/g)].map(m => [m[1],Number(m[2])]))
      expect(Object.keys(values).sort()).toEqual(groups.flatMap(g => g.unknown).sort())
      for (const q of constraints) {
        if (q.kind === 'fixed') expect(values[q.item]).toBe(q.value)
        if (q.kind === 'equal') expect(values[q.item]).toBe(values[q.other!])
        if (q.kind === 'exclusive') expect(values[q.item]+values[q.other!]).toBeLessThan(2)
      }
      const [a,b] = groups.map(g => (g.positive+g.unknown.reduce((n,k) => n+values[k],0))*100/g.denominator)
      expect(a-b).toBe(bound)
    }
    await d.shot('02-'+id,row)
  }
})
