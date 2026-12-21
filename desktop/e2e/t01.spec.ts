import { chmodSync, existsSync, readFileSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { expect, type Locator } from '@playwright/test'
import { test, focus, months, text, dirs, json, type Study } from './branches'
import type { Proposal, Refusal } from '../src/branch'

test.setTimeout(360_000)

async function judge(d: Study) {
  await d.page.getByRole('button',{name:'判断身份'}).click()
  const answers = {
    duplicate_capture:['undetermined','缺少采集流水'], same_account:['no','账号分别为 u1 和 u13'],
    same_event:['undetermined','无独立事件编号'], same_phenomenon:['yes','都提到内容被改写'],
    original_speaker:['undetermined','账号无法确认说话人'], text_source:['undetermined','同文不足以判断出处']
  }
  for (const [q,[value,basis]] of Object.entries(answers)) {
    await d.id('judgment-'+q).selectOption(value)
    await d.id('basis-'+q).fill(basis)
  }
  await d.id('missing-evidence').fill('原始采集流水和事件编号')
  await d.id('judgment-save').click()
  await expect(d.id('judgment-v1')).toContainText('未定 · 缺少采集流水')
  await d.shot('01-judgment',d.id('judgment-v1'))
  await d.id('basis-duplicate_capture').fill('复核不同账号后仍缺独立采集流水')
  await d.id('missing-evidence').fill('独立采集流水')
  await d.id('judgment-save').click()
  await expect(d.id('judgment-v2')).toContainText('接续 v1')
  await expect(d.id('judgment-v2')).toContainText('复核不同账号后仍缺独立采集流水')
  await expect(d.id('judgment-v1')).toContainText('原始采集流水和事件编号')
  await d.shot('02-reopened',d.id('judgment-v2'))
  await d.id('proposal-judgment').selectOption('2')
}

async function deny(d:Study, proposal:string) {
  const before = dirs(d.runs)
  await d.id('run-'+proposal).click()
  const refusal = d.id('refusals').locator('p').filter({hasText:proposal})
  await expect(refusal).toContainText('没有匹配授权或额度已用尽')
  const id = (await refusal.innerText()).match(/请求 ([0-9a-f]{32})/)![1]
  const rows:Refusal[] = readFileSync(join(d.workspace,'refusals.jsonl'),'utf8').trim().split('\n').map(line => JSON.parse(line))
  const found = rows.filter(r => r.proposal === proposal && r.request_id === id)
  expect(found).toHaveLength(1)
  expect(found[0]).toMatchObject({requested_by:'',scope:'batch',authorizations_checked:[]})
  expect(dirs(d.runs)).toEqual(before)
  expect(await d.posts('proposals/'+proposal+'/runs')).toBe(1)
  console.log('拦截',proposal,id,'requested_by='+JSON.stringify(found[0].requested_by))
  await d.shot('06-refusal',refusal)
}

async function checkThree(d: Study, group:string, all:string) {
  for (const [run,n,ratio,estimate] of [
    [d.ids.base,576,'1/12 · 8.333333333333333%','-0.345329896000'],
    [group,592,'17/28 · 60.714285714285714%','-0.293375927104'],
    [all,980,'17/28 · 60.714285714285714%','0.563640801644']
  ] as const) {
    await expect(d.row(run)).toContainText('N 48 · 参与计数 '+n)
    await expect(d.row(run)).toContainText('焦点单位 '+ratio)
    await expect(d.row(run)).toContainText('估计 '+estimate)
  }
  await expect(d.row(all)).toContainText('reversed')
}

async function scan(d: Study, group:string) {
  const s = await d.createSweep()
  const path = 'sweeps/'+s.id+'/runs'
  const card = d.id('sweep-'+s.id)
  await card.locator('summary').click()
  await expect(card.locator('[data-testid^=sweep-preview-]')).toHaveCount(48)
  await d.shot('08-sweep-before',card.locator('label'))
  expect(dirs(d.runs).filter(id => id !== 'RECEIPTS.jsonl')).toHaveLength(5)
  const auth = await d.authorize([s.id],'09-sweep-confirm')
  expect(await d.posts(path)).toBe(0)
  const count = await d.posts('authorizations')
  await d.id('sweep-run').click()
  const uses = join(d.workspace,'authorizations',auth,'uses','0')
  await expect.poll(() => existsSync(uses) && dirs(uses).length > 0).toBe(true)
  await d.open(d.ids.interaction,'x:nc')
  // Deny read access to an unrelated synthetic proposal only during the
  // remount. The running sweep reads its own entries and completes normally.
  const file = join(d.workspace,'proposals',group,'proposal.json')
  const mode = statSync(file).mode & 0o777
  const error = d.page.locator('aside > .derive > [role=alert]')
  try {
    chmodSync(file,0)
    await d.open(d.ids.base)
    await expect(error).toContainText('无法读取证据或保存选区')
    await expect(d.id('sweep-summary')).toHaveCount(0)
  } finally {
    chmodSync(file,mode)
  }
  const summary = d.id('sweep-summary')
  await expect(summary).toContainText('完成 48 / 48 · complete',{timeout:180_000})
  await expect(error).toContainText('无法读取证据或保存选区')
  await expect(d.id('sweep-run')).toBeDisabled()
  await expect(d.id('check-'+s.id)).toBeDisabled()
  await expect(d.id('authorize')).toBeDisabled()
  await d.shot('10-receipt',summary.locator('h3'))
  await d.shot('11-list-error',error)
  await expect(d.id('sweep-refresh')).toBeEnabled()
  await d.id('sweep-refresh').click()
  await expect(d.page.getByLabel('已授权扫描')).toHaveValue(auth,{timeout:30_000})
  await expect(error).toHaveCount(0)
  await expect(d.id('sweep-run')).toBeDisabled()
  await expect(summary).toContainText('完成 48 / 48 · complete')
  await expect(summary).toContainText('产品月表改变 42 支 · 变号 0 支')
  const rows = summary.locator('.group')
  await expect(rows).toHaveCount(48)
  const lines = await rows.allTextContents()
  expect(lines.map(line => line.split(' · ')[0]).sort()).toEqual([...s.expected].sort())
  const estimates = lines.map(line => Number(line.match(/系数 ([-.\d]+)/)![1]))
  expect([Math.min(...estimates).toFixed(6),Math.max(...estimates).toFixed(6)]).toEqual(['-0.346606','-0.217616'])
  expect(lines.filter(line => line.includes('表改变'))).toHaveLength(42)
  expect(lines.every(line => line.includes('未变号') && line.includes('succeeded'))).toBe(true)
  expect(await d.posts(path)).toBe(1)
  expect(await d.posts('authorizations')).toBe(count)
  expect(dirs(uses).sort()).toEqual(s.expected.map(k => k+'.json').sort())
  await summary.locator('summary').first().click()
  await d.shot('12-complete',summary.locator('h3'))
  await d.page.getByRole('button',{name:'使用摘要 '+s.id+':1'}).click()
  return s.id
}

test('T01 步骤 2–4：本组与全局、拦截、48 支扫描及列表失败恢复、采纳和产品剔除', async ({study:d}) => {
  await d.select(d.ids.base)
  await judge(d)
  const group = await d.propose('group','本组恢复',[focus])
  const proposal = json<Proposal>(join(d.workspace,'proposals',group,'proposal.json'))
  expect(proposal).toMatchObject({base:{run:d.ids.base},scope:'group',judgment:{version:2},
    changes:[{lever:'restore',add:[focus]}]})
  await expect(d.id('preview-records')).toContainText('进入 16 · 退出 0')
  await expect(d.id('preview-records').locator('summary')).toHaveCount(16)
  const unit = d.id('preview-units').locator('div')
  await expect(unit).toHaveCount(1)
  await expect(unit).toContainText(focus)
  await expect(unit.locator('p').first()).toContainText('denominator 12')
  await expect(unit.locator('p').last()).toContainText('denominator 28')
  await expect(d.id('preview-downstream')).toContainText('f-est · 未重算')
  await d.shot('03-entered',d.id('preview-records'))
  await d.shot('04-denominator',d.id('preview-units'))
  const all = await d.propose('batch','全局逐条',['all'])
  await d.authorize([group],'05-group-confirm')
  const localRun = await d.run(group)
  await deny(d,all)
  await d.authorize([all])
  const globalRun = await d.run(all)
  await d.contrast([localRun,globalRun])
  await checkThree(d,localRun,globalRun)
  await d.shot('07-reversed',d.row(globalRun).locator('h3'))
  const sweep = await scan(d,group)
  await d.contrast([localRun,globalRun])
  await checkThree(d,localRun,globalRun)
  await expect(d.id('contrast-table')).toContainText('扫描 '+sweep+' v1 · complete · 完成 48 · 变号 0')
  await expect(d.row(globalRun)).toContainText('單組恢復 48 支中變號 0 支')
  await d.shot('13-version',d.id('contrast-verify'))
  await d.shot('14-attribution',d.row(globalRun).getByText("單組恢復 48 支中變號 0 支",{exact:true}))
  await d.id('contrast-verify').click()
  await expect(d.id('verify-result')).toHaveText('重放通过',{timeout:60_000})
  await d.id('proposal-by').fill('synthetic-test（非研究者）')
  await d.shot('15-group-adopted',await d.adopt(group,localRun,'group'))
  const product = await d.propose('product','剔除产品',['08'])
  await d.authorize([product])
  const removed = await d.run(product)
  await d.id('contrast-sweep').fill('')
  await d.contrast([removed])
  await expect(d.row(removed)).toContainText('N 44 · 参与计数 528')
  await expect(d.row(removed)).toContainText('樣本不同')
  await expect(d.row(removed)).toContainText('差值 —')
  await expect(d.row(removed)).toContainText('移除 '+months.join('、'))
  await d.shot('16-product',d.row(removed).locator('h3'))
})

async function additions(row:Locator) {
  const block = row.locator('details').first()
  if (await block.getAttribute('open') === null) await block.locator('summary').click()
  const line = await block.locator('p').filter({hasText:'成员新增'}).innerText()
  const keys = /^成员新增 (.+) · 移除 无$/.exec(line)![1].split('、')
  expect(new Set(keys).size).toBe(keys.length)
  return keys.sort()
}

test('R10.03 与 V170：四个范围、增量、逐节点追踪与单条采纳', async ({study:d}) => {
  await d.select(d.ids.base)
  const record = await d.propose('record','恢复单条',['c00650'])
  await expect(d.id('preview-records').locator('summary')).toHaveText(['c00650 · entered'])
  const group = await d.propose('group','恢复本组',[focus])
  const same = await d.propose('class','恢复同类',months)
  await expect(d.id('preview-units').locator('b')).toHaveText(months)
  await d.shot('01-class-preview',d.id('preview-units'))
  const all = await d.propose('batch','恢复整批',['all'])
  const proposals = [record,group,same,all]
  await d.authorize(proposals)
  const runs:string[] = []
  for (const p of proposals) runs.push(await d.run(p))
  const [single,local,product,batch] = runs
  await d.contrast(runs)
  await checkThree(d,local,batch)
  await expect(d.row(single)).toContainText('参与计数 577')
  await expect(d.row(single)).toContainText('焦点单位 2/13')
  await expect(d.row(product)).toContainText('参与计数 624')
  await expect(d.row(product)).toContainText('估计 -0.211353936377')
  const trace = d.row(single).locator('details[open] p')
  await expect(trace).toHaveText([
    'label · same_value · determined true → determined true',
    'membership · changed · false duplicate_text 0 → true exception_restore 1',
    'unit · changed · 1/12 → 2/13','sample · same_value · true → true',
    /^coefficient · changed · -0.345329896000 → -?\d+\.\d{12}$/
  ])
  await d.shot('02-trace',trace.first())
  const first = (await d.row(single).innerText()).match(/估计 (-?\d+\.\d+)/)![1]
  // Use declared keys in the baseline membership, independent of the UI's delta.
  const membership = readFileSync(join(d.runs,d.ids.base,'outputs/out/membership.csv'),'utf8')
  const excluded = membership.trim().split(/\r?\n/).slice(1).map(line => line.split(',',3))
    .filter(([, ,kept]) => kept === '0')
  const added = (units?:string[]) => excluded.filter(([,u]) => !units || units.includes(u)).map(([k]) => k).sort()
  const expected = [['c00650'],added([focus]),added(months),added()]
  expect(expected.map(keys => keys.length)).toEqual([1,16,48,404])
  for (const [index,run] of runs.entries()) {
    expect(await additions(d.row(run))).toEqual(expected[index])
    await d.shot('03-members-'+index,d.row(run).getByText(/成员新增/))
  }
  await expect(d.row(product)).toContainText('比例改变 · '+months.join('、'))
  await d.id('contrast-ref-'+single).click()
  await expect(d.id('contrast-ref-'+single)).toHaveAttribute('aria-pressed','true')
  const delta = (-0.211353936377-Number(first)).toFixed(12)
  await expect(d.row(product)).toContainText('差值 '+delta)
  expect(await additions(d.row(product))).toEqual(added(months).filter(k => k !== 'c00650'))
  await d.shot('04-increment',d.row(product).getByText(/成员新增/))
  await d.id('contrast-ref-'+local).click()
  await expect(d.row(d.ids.base)).toContainText('差值 -0.051953968896 下降')
  await d.shot('05-local-reference',d.row(d.ids.base).locator('h3'))
  const checks = await d.adopt(record,single,'record')
  await expect(checks).toContainText('restore_record · 基准 [] 新增 [c00650] 移除 []')
  expect(await d.posts('adoptions')).toBe(1)
  expect(dirs(join(d.workspace,'adoptions'))).toHaveLength(1)
  await d.shot('06-record-adoption',checks)
})

test('V170：交互项只恢复 c00650，沿 x:nc 回查产品月与评论', async ({study:d}) => {
  await d.select(d.ids.interaction)
  const id = await d.propose('record','交互项单条',['c00650'])
  await expect(d.id('preview-records').locator('summary')).toHaveText(['c00650 · entered'])
  await expect(d.id('preview-downstream')).toContainText('x:nc · 未重算')
  await d.authorize([id])
  const run = await d.run(id)
  await d.page.reload()
  await d.open(run,'x:nc')
  await d.id('map-switch-theory').click()
  await expect(d.id('theory-edge-m-n-exy')).toHaveAttribute('data-highlighted','true')
  await expect(d.id('theory-edge-e-x-y')).toHaveAttribute('data-highlighted','false')
  await d.shot('01-interaction',d.id('theory-edge-m-n-exy'))
  await d.id('map-switch-tree').click()
  await expect(d.id('coef-'+run)).toHaveAttribute('data-highlighted','true')
  await d.id('unit-cell-'+focus).click()
  await expect(d.id('panel-unit')).toContainText('青芽习惯 2025-05')
  await expect(d.id('unit-numerator-members')).toHaveText('分子 2 · c00638、c00650')
  const keys = Array.from({length:13},(_,i) => 'c00'+(638+i))
  await expect(d.id('unit-denominator-members')).toHaveText('分母 13 · '+keys.join('、'))
  await expect(d.id('unit-member-c00638')).toContainText('保留')
  await expect(d.id('unit-excluded').locator('p')).toHaveCount(15)
  await d.shot('02-denominator',d.id('unit-numerator-members'))
  await d.id('unit-member-c00650').click()
  await expect(d.id('record-text-c00650')).toHaveText(text)
  await expect(d.id('panel-record')).toContainText('exception_restore')
  await expect(d.id('panel-record').locator('li').last()).toContainText('x:nc')
  await d.shot('03-comment',d.id('panel-record'))
  await d.id('ctx-back').click()
  await expect(d.id('coef-'+run)).toHaveAttribute('data-highlighted','true')
  await expect(d.id('ctx-object')).toHaveText('系数 · x:nc')
})
