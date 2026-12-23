import { randomUUID } from 'node:crypto'
import { expect } from '@playwright/test'
import { test, sample, type Desktop } from './desktop'
import type { Archive, CommentRecord, Context, Location, Selection, Unit } from '../src/api'

test.setTimeout(90_000)

const focus = '08-2025-05'
const interaction = 'interaction'
const term = 'x:nc'
const moderator = { kind: 'theory_edge', id: 'm-n-exy' } as const
const estimate = { kind: 'flow_node', id: 'f-est' } as const
const question = 'AI 介入反馈占比与次月留存的关系（T01 合成样例）'
const note = '这两条评论分别在说自主选择和打开速度。'
const excerpts = [
  { record: 'c00638', full: '没问我就把内容改了，想要自己选。', start: 10, end: 16, text: '想要自己选。' },
  { record: 'c00639', full: '更新后打开快了一点。', start: 0, end: 10, text: '更新后打开快了一点。' }
]
const keys = (first: number, count: number) => Array.from({ length: count },
  (_, i) => 'c' + String(first + i).padStart(5, '0'))

async function fraction(d: Desktop, numerator: string[], denominator: string[]) {
  await expect(d.id('unit-numerator-members')).toHaveText('分子 ' + numerator.length + ' · ' + numerator.join('、'))
  await expect(d.id('unit-denominator-members')).toHaveText('分母 ' + denominator.length + ' · ' + denominator.join('、'))
}

async function unit(d: Desktop, branch: string) {
  await d.id('unit-cell-' + focus).click()
  await d.context(branch, '产品月 · ' + focus)
  await expect(d.id('panel-unit')).toContainText(focus)
  await expect(d.id('panel-unit').locator('[data-testid^="unit-member-"]')).toHaveCount(28)
}

async function candidates(d: Desktop, ids: string[], relations: string[]) {
  const choices = d.id('candidates').getByRole('button')
  await expect(choices).toHaveCount(ids.length)
  for (const [i, id] of ids.entries()) {
    await expect(choices.nth(i)).toHaveAttribute('data-testid', 'candidate-' + id)
    await expect(choices.nth(i)).toContainText(' · ' + relations[i])
  }
  await expect(d.page.locator('svg [data-selected=true]')).toHaveCount(0)
}

async function onlyInteraction(d: Desktop) {
  await d.context(interaction, '理论边 · m-n-exy')
  await d.highlights('theory-edge-m-n-exy')
  await expect(d.id('theory-edge-m-n-exy')).toHaveAttribute('data-selected', 'true')
  await expect(d.id('theory-edge-e-x-y')).toHaveAttribute('data-highlighted', 'false')
  await expect(d.id('candidates')).toHaveCount(0)
}

async function persisted(d: Desktop) {
  const run = d.study.ids.interaction
  await expect(d.id('selection-back')).toBeEnabled()
  const archive = await d.request<Archive>('selections')
  expect(archive.damaged).toEqual([])
  expect(archive.selections).toHaveLength(1)
  const [saved] = archive.selections
  expect(saved).toMatchObject({ status: 'ok', question, note, synthetic: true,
    context: { study: 't01', branch: interaction, run, anchor: { term }, sample,
      time: { from: '2025-03', to: '2025-06' }, object: { kind: 'record', id: 'c00639' } },
    items: excerpts.map(({ record, start, end, text }) => ({ run, record, start, end, text, unit: focus,
      state: 'ok', source: 'synthetic-t01-01', rule_version: 'dedupe-text/v1', label_version: 't01/v1' }))
  })
  const card = d.id('selection-card-' + saved.id)
  await expect(card.locator('h3')).toHaveText(question)
  await expect(card.locator('.note')).toHaveText(note)
  await expect(card.getByTitle(run)).toContainText(run.slice(-10))
  await expect(card.locator('blockquote')).toHaveText(excerpts.map(item => item.text))
  for (const item of excerpts) {
    await expect(card).toContainText(item.record + ' · synthetic-t01-01 · dedupe-text/v1 · t01/v1')
  }
  return saved
}

test('interaction：交互项四候选、跨记录框选、重启后返回原系数', async ({ desktop: d }) => {
  const run = d.study.ids.interaction
  await d.coefficient(interaction)
  await d.shot('01-coefficient')
  await d.switchMap(interaction, 'theory', { kind: 'coefficient', id: term }, term)
  await onlyInteraction(d)
  await d.shot('02-moderation')
  await d.switchMap(interaction, 'flow', moderator, term)
  await d.context(interaction, '理论边 · m-n-exy')
  const ids = ['f-cov', 'f-nc', 'f-est', 'f-agg']
  await candidates(d, ids, ['measured_by', 'transformed_by', 'estimated_by', 'measured_by'])
  await d.highlights(...ids.map(id => 'flow-node-' + id))
  await d.shot('03-candidates', 'candidates')
  await d.shot('04-flow', 'flow-node-f-est')
  await d.id('candidate-f-est').click()
  await d.context(interaction, '流程节点 · f-est')
  await expect(d.id('candidates')).toHaveCount(0)
  await expect(d.id('flow-node-f-est')).toHaveAttribute('data-selected', 'true')
  await d.highlights('flow-node-f-est')
  await d.shot('05-accepted', 'flow-node-f-est')
  await d.switchMap(interaction, 'theory', estimate, term)
  await onlyInteraction(d)
  await d.shot('06-anchored')
  await d.switchMap(interaction, 'tree', moderator, term)
  await d.context(interaction, '系数 · x:nc')
  await expect(d.id('coef-' + run)).toHaveAttribute('data-highlighted', 'true')
  await d.shot('07-distribution', 'unit-cell-' + focus)
  await unit(d, interaction)
  await fraction(d, ['c00638'], keys(638, 12))
  await expect(d.id('unit-excluded').locator('p')).toHaveText(keys(650, 16).map(id =>
    id + ' · 同文组只计首条，改用逐条计数可恢复本条。'))
  await d.shot('08-fraction', 'unit-numerator-members')
  await d.shot('09-exclusions', 'unit-excluded')

  for (const item of excerpts) {
    await d.id('unit-member-' + item.record).click()
    await d.context(interaction, '评论 · ' + item.record)
    const text = d.id('record-text-' + item.record)
    await expect(text).toHaveText(item.full)
    const selected = await text.evaluate((node, { start, end }) => {
      const points = Array.from(node.textContent!)
      const offset = (n: number) => points.slice(0, n).join('').length
      const selection = window.getSelection()!
      selection.setBaseAndExtent(node.firstChild!, offset(start), node.firstChild!, offset(end))
      return selection.toString()
    }, item)
    expect(selected).toBe(item.text)
    await d.shot('10-' + item.record)
    await d.id('selection-add').click()
    await expect(d.id('selection-note').locator('..').locator('..')).toContainText(
      item.record + ' [' + item.start + ', ' + item.end + ')')
  }
  await d.id('selection-note').fill(note)
  await d.shot('11-draft', 'selection-note')
  await d.id('selection-save').click()
  const saved = await persisted(d)
  await d.context(interaction, '评论 · c00639')
  await d.shot('12-saved', 'selection-card-' + saved.id)
  await d.switchMap(interaction, 'flow', { kind: 'record', id: 'c00639' }, term)
  await d.context(interaction, '流程节点 · f-raw')
  await d.highlights('flow-node-f-raw')
  await expect(d.id('selection-card-' + saved.id)).toBeAttached()
  await d.shot('13-switched', 'selection-card-' + saved.id)
  await d.id('ctx-back').click()
  await d.context(interaction, '评论 · c00639')
  expect(await persisted(d)).toEqual(saved)
  await d.shot('14-back', 'selection-card-' + saved.id)
  await d.close()
  await d.launch()
  expect(await persisted(d)).toEqual(saved)
  await d.shot('15-restart', 'selection-card-' + saved.id)
  await d.id('selection-back').click()
  await d.context(interaction, '系数 · x:nc')
  await expect(d.id('coef-' + run)).toHaveAttribute('data-highlighted', 'true')
  await expect(d.id('coef-' + run)).toHaveAttribute('data-selected', 'true')
  await expect(d.id('panel-coefficient').locator('.metric')).toContainText(term)
  const paths = d.id('selection-card-' + saved.id).locator('ol')
  await expect(paths).toHaveCount(2)
  for (const [i, item] of excerpts.entries()) {
    await expect(paths.nth(i).locator('li[data-highlighted=true]')).toHaveText(
      ['原始记录 · ' + item.record, '清洗成员 · ' + item.record, '单位 · ' + focus,
        '新用户占比对介入反馈占比与次月留存关系的调节作用 · x:nc'])
  }
  await d.shot('16-return', 'coef-' + run)
})

test('interaction：主动点选估计节点清空锚点，显示三条理论边', async ({ desktop: d }) => {
  await d.coefficient(interaction)
  await d.switchMap(interaction, 'flow', { kind: 'coefficient', id: term }, term)
  await d.id('flow-node-f-est').click()
  await d.context(interaction, '流程节点 · f-est')
  await d.shot('01-active', 'flow-node-f-est')
  await d.switchMap(interaction, 'theory', estimate, null)
  await d.context(interaction, '流程节点 · f-est')
  const ids = ['e-x-y', 'e-a-y', 'm-n-exy']
  await candidates(d, ids, ids.map(() => 'estimated_by'))
  await d.highlights(...ids.map(id => 'theory-edge-' + id))
  await d.shot('02-three-edges', 'candidates')
})

async function counts(d: Desktop, complete: boolean) {
  const total = d.id('unit-counts')
  const group = d.id('unit-group-' + focus + '/g01')
  await expect(total).toContainText('独立事件数未知')
  await expect(group).toContainText('代表 c00638')
  if (complete) {
    await expect(total).toContainText('来源已核实 28 / 28 条 · 完整')
    await expect(total).toContainText('账号 16 · 文本 12')
    await expect(group).toContainText('来源已核实 17 / 17 条 · 完整')
    await expect(group).toContainText('账号 5 · 文本 1')
  } else {
    await expect(total).toContainText('来源已核实 27 / 28 条 · 不完整')
    await expect(total).toContainText('账号 未知 · 文本 未知')
    await expect(total).toContainText('已解析部分有 15 个账号')
    await expect(group).toContainText('来源已核实 16 / 17 条 · 不完整')
    await expect(group).toContainText('账号 未知 · 文本 未知')
    await expect(group).toContainText('已解析部分有 4 个账号、1 种文本')
  }
  await d.shot('counts', 'unit-group-' + focus + '/g01')
}

test('base：三图语境、同文组与排除记录的上行路径', async ({ desktop: d }) => {
  const run = d.study.ids.base
  await d.coefficient('base')
  await d.shot('01-coefficient')
  await d.switchMap('base', 'theory', { kind: 'coefficient', id: 'x' }, 'x')
  await d.context('base', '理论边 · e-x-y')
  await d.highlights('theory-edge-e-x-y')
  await d.shot('02-theory')
  await d.switchMap('base', 'flow', { kind: 'theory_edge', id: 'e-x-y' }, 'x')
  await d.context('base', '流程节点 · f-est')
  await d.highlights('flow-node-f-est')
  await d.shot('03-flow', 'flow-node-f-est')
  await d.switchMap('base', 'tree', estimate, 'x')
  await d.context('base', '系数 · x')
  await expect(d.id('coef-' + run)).toHaveAttribute('data-highlighted', 'true')
  await d.shot('04-distribution', 'unit-cell-' + focus)
  await unit(d, 'base')
  await counts(d, true)
  const excluded = d.id('unit-member-c00650')
  await expect(excluded).toContainText('排除 · 权重 0')
  await excluded.click()
  await d.context('base', '评论 · c00650')
  await expect(d.id('record-text-c00650')).toHaveText(excerpts[0].full)
  const record = d.id('panel-record')
  await expect(record).toContainText('duplicate_text')
  await expect(record.locator('li')).toHaveText(['c00650', 'c00650', focus, 'x'].map(id =>
    new RegExp('未参与估计.* · ' + id + ' 未参与估计')))
  const raw = await d.request<CommentRecord>('runs/' + run + '/records/c00650')
  expect(raw.membership?.kept).toBe(false)
  expect(raw.participates).toBe(false)
  expect(raw.path_up.map(step => step.level)).toEqual(['record', 'membership', 'unit', 'coefficient'])
  for (const step of raw.path_up) expect(step.label).toContain('未参与估计')
  await d.shot('05-excluded', 'panel-record')
  await d.id('ctx-back').click()
  await d.context('base', '系数 · x')
  await expect(d.id('coef-' + run)).toHaveAttribute('data-highlighted', 'true')
  await d.shot('06-return', 'coef-' + run)
})

async function missingRecord(d: Desktop, branch: string, reason: string) {
  await d.id('unit-member-c00650').click()
  await d.context(branch, '评论 · c00650')
  const panel = d.id('panel-record')
  await expect(panel.locator('blockquote')).toHaveCount(0)
  await expect(panel).not.toContainText(excerpts[0].full)
  await expect(d.id('selection-add')).toHaveCount(0)
  const stop = panel.getByTestId('panel-stop')
  await expect(stop).toContainText('止于 membership · c00650')
  await expect(stop).toContainText('record / ' + reason)
  await expect(stop).toContainText('涉及键 c00650')
  await expect(stop).toContainText('规则 dedupe-text/v1 · 标签 t01/v1 · 来源 未知')
  const record = await d.request<CommentRecord>('runs/' + d.study.ids[branch] + '/records/c00650')
  expect(record.text).toBeNull()
  expect(record.path_up.map(p => p.level)).toEqual(['membership'])
  expect(record.stop).toMatchObject({ reason, level: 'record', at: { level: 'membership', id: 'c00650' },
    keys: ['c00650'], versions: { rule_version: 'dedupe-text/v1', label_version: 't01/v1', source: null } })
  await d.shot('missing-c00650', 'panel-record')
}

test('missing-map：缺少 record 层，停在 c00650 成员', async ({ desktop: d }) => {
  await d.coefficient('missing-map')
  await unit(d, 'missing-map')
  await expect(d.id('unit-counts')).toContainText('来源已核实 0 / 28 条 · 不完整')
  await d.shot('missing-layer', 'unit-counts')
  await missingRecord(d, 'missing-map', 'missing_level')
})

test('missing-key：c00650 缺键、c00638 受阻、c00639 返回同次运行', async ({ desktop: d }) => {
  const branch = 'missing-key'
  const run = d.study.ids[branch]
  await d.coefficient(branch)
  await unit(d, branch)
  await counts(d, false)
  const detail = await d.request<Unit>('runs/' + run + '/units/' + focus)
  expect(detail.counts).toMatchObject({ complete: false, accounts: null, texts: null, members: 28,
    sources_verified: 27, accounts_verified: 15, independent_events: 'unknown' })
  const largest = detail.groups.reduce((a, b) => a.members > b.members ? a : b)
  expect(largest).toMatchObject({ group: focus + '/g01', members: 17, sources_verified: 16,
    accounts_verified: 4, complete: false, representative: 'c00638' })
  await missingRecord(d, branch, 'unresolved_key')
  await d.id('ctx-back').click()
  await d.context(branch, '运行 · ' + run.slice(-10))
  await expect(d.id('ctx-object')).toHaveAttribute('title', run)
  await expect(d.id('panel-missing')).toContainText('c00650')
  await expect(d.id('coef-' + run)).toHaveAttribute('data-highlighted', 'false')
  await d.shot('blocked-c00650', 'panel-missing')

  await d.coefficient(branch)
  await unit(d, branch)
  await d.id('unit-member-c00638').click()
  await d.context(branch, '评论 · c00638')
  await expect(d.id('record-text-c00638')).toHaveText(excerpts[0].full)
  const panel = d.id('panel-record')
  await expect(panel).toContainText('参与情况未知')
  await expect(panel).toContainText('代表 c00638')
  await expect(panel.getByTestId('panel-stop')).toContainText('涉及键 c00650')
  const representative = await d.request<CommentRecord>('runs/' + run + '/records/c00638')
  expect(representative.participates).toBeNull()
  expect(representative.membership).toMatchObject({ kept: true, representative: 'c00638' })
  expect(representative.stop).toMatchObject({ reason: 'unresolved_key', keys: ['c00650'] })
  await d.shot('representative', 'panel-record')
  await d.id('ctx-back').click()
  await expect(panel).toHaveAttribute('data-highlighted', 'true')
  await d.context(branch, '评论 · c00638')
  await expect(d.id('panel-missing')).toContainText('c00638')
  await expect(d.id('coef-' + run)).toHaveAttribute('data-highlighted', 'false')
  await d.shot('blocked-c00638', 'panel-missing')

  // Check every other resolved key, including excluded siblings with the
  // same text as the missing record. Only the declared key can select it.
  const siblings = detail.members.filter(m => !['c00638', 'c00639', 'c00650'].includes(m.key))
  expect(new Set(siblings.map(m => m.key)).size).toBe(25)
  for (const { key } of siblings) {
    const raw = await d.request<CommentRecord>('runs/' + run + '/records/' + key)
    expect(raw.key).toBe(key)
    expect(raw.text).toBeTruthy()
    expect(raw.stop).toBeNull()
    expect(raw.path_up.at(-1)).toMatchObject({ level: 'coefficient', id: 'x' })
    await d.id('unit-member-' + key).click()
    await d.context(branch, '评论 · ' + key)
    await expect(d.id('record-text-' + key)).toHaveText(raw.text!)
    await expect(panel.getByTestId('panel-stop')).toHaveCount(0)
    if (key === 'c00651') await d.shot('excluded-sibling', 'panel-record')
  }
  await d.id('unit-member-c00639').click()
  await d.context(branch, '评论 · c00639')
  await expect(d.id('record-text-c00639')).toHaveText(excerpts[1].full)
  await expect(panel.getByTestId('panel-stop')).toHaveCount(0)
  await d.shot('verified-c00639', 'panel-record')
  await d.id('ctx-back').click()
  await d.context(branch, '系数 · x')
  await expect(d.id('coef-' + run)).toHaveAttribute('data-highlighted', 'true')
  await expect(d.id('panel-missing')).toHaveCount(0)
  await d.shot('return-c00639', 'coef-' + run)
})

test('V86：同八个键，合并 2/7、保留 3/8、整组排除 1/6', async ({ desktop: d }) => {
  const batch = keys(1, 8)
  for (const [branch, numerator, denominator] of [
    ['merge', [1, 3], [1, 3, 4, 5, 6, 7, 8]],
    ['keep', [1, 2, 3], [1, 2, 3, 4, 5, 6, 7, 8]],
    ['exclude', [3], [3, 4, 5, 6, 7, 8]]
  ] as const) {
    const run = d.study.ids[branch]
    await d.id('coef-' + run).click()
    await d.id('unit-cell-01-2025-03').click()
    await expect(d.id('ctx-study')).toHaveText('研究 v86')
    await expect(d.id('ctx-branch')).toHaveText('分支 ' + branch)
    await expect(d.id('ctx-run')).toHaveAttribute('title', run)
    await expect(d.id('panel-unit')).toContainText('01-2025-03')
    await fraction(d, numerator.map(i => batch[i - 1]), denominator.map(i => batch[i - 1]))
    const members = d.id('panel-unit').locator('[data-testid^="unit-member-"] b')
    expect((await members.allTextContents()).sort()).toEqual(batch)
    for (const [i, key] of batch.entries()) {
      await expect(d.id('unit-member-' + key)).toContainText(denominator.some(n => n === i + 1) ? '保留' : '排除')
    }
    await d.shot(branch + '-fraction', 'unit-numerator-members')
    await d.shot(branch + '-members', 'unit-member-c00008')
  }
})

for (const [reason, key] of [['conflict', 'c00001'], ['not_in_sample', 'c00036']] as const) {
  test('双项选区：正常加 ' + reason + ' 两种顺序均禁止返回系数', async ({ desktop: d }) => {
    const run = d.study.ids.blocked
    const normal = 'c00639'
    const context: Context = { study: 't01', branch: 'blocked', run, map: 'tree',
      object: { kind: 'coefficient', id: 'x' }, anchor: { term: 'x' },
      sample: sample.filter(unit => unit !== '02-2025-03'), time: { from: '2025-03', to: '2025-06' } }
    const record = await d.request<CommentRecord>('runs/' + run + '/records/' + key)
    expect(record.text).toBeTruthy()
    expect(record.participates).toBe(false)
    if (reason === 'conflict') {
      expect(record.stop).toMatchObject({ at: { level: 'membership', id: key }, reason })
    } else {
      expect(record.stop).toBeNull()
      expect(record.path_up.at(-1)).toMatchObject({ level: 'unit', id: '02-2025-03' })
    }

    const selections: Selection[] = []
    for (const order of [[normal, key], [key, normal]]) {
      const saved = await d.request<Selection>('selections', {
        request_id: randomUUID().replaceAll('-', ''), context, note: order.join(' + '),
        items: order.map(record => ({ run, record, start: 0, end: 2 }))
      })
      expect(saved.status).toBe('path_blocked')
      expect(saved.items.map(item => item.record)).toEqual(order)
      for (const item of saved.items) {
        const ok = item.record === normal
        expect(item.state).toBe(ok ? 'ok' : 'path_blocked')
        expect(item.path_up?.at(-1)?.level).toBe(ok ? 'coefficient' : reason === 'conflict' ? 'membership' : 'unit')
        if (!ok) expect(item.stop?.reason).toBe(reason === 'conflict' ? 'conflict' : 'unresolved_key')
      }
      const result = await d.request<Location>('locate', {
        context: { ...context, object: { kind: 'selection', id: saved.id } }, to: 'tree'
      })
      expect(result.context.object).toEqual({ kind: 'run', id: run })
      expect(result.highlight).toEqual([run])
      expect(result.missing).toEqual([expect.objectContaining({ relation: 'path_up',
        detail: expect.stringContaining(key + '：') })])
      selections.push(saved)
    }
    await d.close()
    await d.launch()
    await expect(d.id('selection-back')).toHaveCount(2)
    for (const entry of selections) {
      const cardId = 'selection-card-' + entry.id
      const card = d.id(cardId)
      await expect(card).toContainText(entry.note)
      await expect(card).not.toContainText('路径已核实')
      await expect(d.id('selection-status-' + entry.id)).toContainText('路径受阻')
      await expect(card.getByTestId('panel-stop')).toContainText(reason === 'conflict' ? 'conflict' : '该单位未入样')
      await expect(card.getByTestId('selection-back')).toBeDisabled()
      await expect(d.id('coef-' + run)).toHaveAttribute('data-highlighted', 'false')
      await d.shot(reason + '-' + entry.items[0].record, cardId)
    }
  })
}
