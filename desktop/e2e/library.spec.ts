import { readdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { expect, type Locator } from '@playwright/test'
import type { Claimed, Paper, Quoted, ReviewLine, Search } from '../src/library'
import { test, type Lab } from './p10'

test.describe.configure({ timeout: 240_000 })
const papers = resolve('../examples/p10-literature/sources')

async function enter(lab: Lab, ...files: string[]) {
  await lab.begin('question', '回复速度和录用意愿有什么关系？')
  await lab.id('lib-switch').click()
  if (!files.length) return
  await lab.choose(...files.map(f => join(papers, f)))
  await lab.id('start-pick-papers').click()
  await expect(lab.id('start-paper')).toHaveCount(files.length)
  await lab.id('lib-import-go').click()
  await expect(lab.page.locator('[data-testid^=lib-paper-]')).toHaveCount(files.length, { timeout: 45_000 })
}
async function lists<T>(lab: Lab, name: string) {
  const s = await lab.study()
  return (await lab.get<Record<string, T[]>>('library/' + name + '?study=' + s.id + '&synthetic=' + s.synthetic))[name]
}
const row = (lab: Lab, title: string) => lab.page.locator('[data-testid^=lib-paper-]', { has: lab.page.locator('summary', { hasText: title }) })
async function read(lab: Lab, title: string) {
  await lab.id('lib-tab-papers').click()
  await row(lab, title).locator('summary').first().click()
  await row(lab, title).getByTestId('lib-read').click()
  await expect(lab.id('lib-page-text')).toBeVisible({ timeout: 60_000 })
}
async function keep(lab: Lab, paragraph: number, quote?: string) {
  await lab.id('lib-paragraph-' + paragraph).click()
  if (quote) await lab.id('lib-quote').fill(quote)
  await lab.id('lib-quote-save').click()
  await expect(lab.id('lib-kept')).toBeVisible()
}
// The researcher drags over a few words.
async function drag(paragraph: Locator, words: string) {
  const box = await paragraph.evaluate((p, words) => {
    const walk = document.createTreeWalker(p, NodeFilter.SHOW_TEXT)
    for (let n = walk.nextNode(); n; n = walk.nextNode()) {
      const at = n.textContent!.indexOf(words)
      if (at < 0) continue
      const range = document.createRange()
      range.setStart(n, at)
      range.setEnd(n, at + words.length)
      const r = range.getBoundingClientRect()
      return { x: r.x, y: r.y + r.height / 2, to: r.right }
    }
    throw Error('没有这几个字')
  }, words)
  const { mouse } = paragraph.page()
  await mouse.move(box.x + 1, box.y)
  await mouse.down()
  await mouse.move(box.to - 1, box.y, { steps: 6 })
  await mouse.up()
}
async function claim(lab: Lab, text: string, relation: string, quotes: Record<string, string>, design = 'experiment') {
  await lab.id('lib-tab-claims').click()
  await lab.id('claim-new').click()
  await lab.id('claim-text').fill(text)
  await lab.id('claim-relation').selectOption(relation)
  await lab.id('claim-design').selectOption(design)
  await lab.id('claim-strength').selectOption('moderate')
  for (const [quote, role] of Object.entries(quotes)) await lab.page.locator('.choosing', { hasText: quote }).getByRole('combobox').selectOption(role)
}
const file = (lab: Lab, ...parts: string[]) => join(lab.workspace, 'library', readdirSync(join(lab.workspace, 'library')).find(n => !n.startsWith('.'))!, ...parts)

test('P10 文献导入与阅读', async ({ lab }) => {
  await enter(lab)
  await lab.shot('20-library-empty')
  await lab.id('start-back').click()
  await lab.id('lib-switch').click()
  await lab.choose(...['s1.pdf', 's2.txt', 's4.txt', 's5.html', 's7.pdf'].map(f => join(papers, f)))
  await lab.id('start-pick-papers').click()
  await lab.shot('21-library-chosen')
  await lab.id('lib-import-go').click()
  await expect(lab.page.locator('[data-testid^=lib-paper-]')).toHaveCount(5, { timeout: 45_000 })
  await expect(lab.id('lib-works')).toContainText('5 篇文章，5 份独立来源')

  // The same file again is the same article.
  await lab.choose(join(papers, 's2.txt'))
  await lab.id('start-pick-papers').click()
  await lab.id('lib-import-go').click()
  await expect(lab.id('lib-imported')).toHaveText('1 篇已在资料库里')
  await expect(lab.page.locator('[data-testid^=lib-paper-]')).toHaveCount(5)

  // A relation between editions changes what counts as independent.
  await row(lab, 's4').locator('summary').first().click()
  await row(lab, 's4').getByTestId('lib-facts').click()
  await lab.id('lib-edition').selectOption('correction')
  await lab.id('lib-relation').selectOption('corrects')
  await lab.id('lib-related').selectOption({ label: 's2' })
  await lab.id('lib-relate').click()
  await lab.id('lib-facts-save').click()
  await expect(lab.id('lib-works')).toContainText('5 篇文章，4 份独立来源')
  await expect(row(lab, 's2').getByTestId('lib-newer')).toBeVisible()
  await row(lab, 's4').getByTestId('lib-changes').click()
  await lab.id('lib-compare-with').selectOption({ label: 's2' })
  await expect(lab.id('lib-change')).toContainText(['Delay coefficient 0.42.'])
  await lab.shot('22-library', lab.id('lib-compare'))

  // Dragging and typing lead to the same passage.
  await read(lab, 's2')
  await drag(lab.page.locator('.para p').nth(1), 'coefficient 0.42')
  await expect(lab.id('lib-quote')).toHaveValue('coefficient 0.42')
  await lab.id('lib-quote-save').click()
  await expect(lab.id('lib-kept')).toHaveText('已保存 · 引文与原文相符')
  await keep(lab, 3)
  await lab.shot('23-reader')
  await keep(lab, 2, 'Delay coefficient 0.24.')
  await expect(lab.id('lib-kept')).toHaveText('已保存 · 引文与原文不符')
  await expect(lab.id('lib-page-passages')).toContainText('不能连到任何路径')
  await lab.shot('24-quote-mismatch', lab.page.locator('.quoted[data-bad=true]'))
  const kept = await lists<Quoted>(lab, 'passages')
  expect(kept.map(q => [q.content.quote, q.content.span, q.content.check]).sort()).toEqual([
    ['Delay coefficient 0.24.', [0, 23], 'quote_mismatch'], ['Response scale: expected reply.', [0, 31], 'ok'], ['coefficient 0.42', [6, 22], 'ok']])
  await lab.id('lib-shut').click()

  // A cell brings its headers.
  await read(lab, 's5')
  await lab.page.getByRole('button', { name: '短期，相關，−0.21' }).click()
  await lab.id('lib-quote-save').click()
  await expect(lab.id('lib-kept')).toHaveText('已保存 · 引文与原文相符')
  await lab.shot('25-table')
  await lab.id('lib-shut').click()

  // A page that is only a picture is copied by hand.
  await read(lab, 's7')
  await expect(lab.page.locator('.sheetpage img')).toBeVisible({ timeout: 60_000 })
  await lab.id('lib-corrected').fill('7')
  await lab.id('lib-quote').fill('7')
  await lab.id('lib-quote-save').click()
  await expect(lab.id('lib-kept')).toBeVisible()
  await lab.shot('26-scan')
  await lab.id('lib-shut').click()
  await read(lab, 's1')
  await lab.id('lib-image').click()
  await expect(lab.page.locator('.sheetpage img')).toBeVisible()
  await lab.shot('27-page-image')
})

test('P10 主张、更正与复核', async ({ lab }) => {
  await enter(lab, 's2.txt', 's4.txt', 's5.html')
  await read(lab, 's2')
  await keep(lab, 2)
  await keep(lab, 4)
  await lab.id('lib-shut').click()
  await read(lab, 's5')
  await keep(lab, 2)
  await claim(lab, '回复越慢，录用意愿的系数越高', 'theoretical', { 'Delay coefficient': 'support', 'Same population': 'support' })
  await lab.shot('28-claim-form')
  await lab.id('claim-save').click()
  await expect(lab.id('claim-form')).toHaveCount(0)
  await claim(lab, '短期里两者相关', 'association', { 'β': 'support' }, 'survey')
  await lab.id('claim-number').selectOption({ index: 1 })
  await lab.id('claim-number-kind').selectOption('corr')
  await lab.id('claim-number-range').selectOption({ index: 1 })
  await lab.id('claim-number-add').click()
  await lab.id('claim-save').click()
  await expect(lab.id('claim-direction')).toHaveText('因果方向待检验')
  await expect(lab.id('claim-statistic')).toContainText('与原文相符')
  const card = lab.page.locator('.claim', { hasText: '回复越慢' })
  await card.getByTestId('claim-adopt').click()
  await expect(lab.id('claim-adopt-save')).toBeDisabled()
  await lab.id('claim-reason').fill('原句和系数都看过')
  await lab.id('claim-adopt-save').click()
  await expect(card).toContainText('研究者 · 已采纳')
  await lab.shot('29-claims')

  // The correction names another edition, and the core finds what it touches.
  await lab.id('lib-tab-papers').click()
  await row(lab, 's2').locator('summary').first().click()
  await row(lab, 's2').getByTestId('lib-status').click()
  await lab.id('lib-status-kind').selectOption('corrected')
  await lab.id('lib-status-reach').selectOption('by_diff')
  await lab.id('lib-status-by').selectOption({ label: 's4' })
  await lab.id('lib-status-reason').fill('更正通告说系数误植')
  await lab.id('lib-status-save').click()
  await expect(lab.id('lib-status-line')).toContainText('影响到 1 条摘录、1 条主张')
  await expect(lab.id('lib-tab-reviews')).toContainText('1')
  await lab.shot('30-correction', lab.id('lib-status-line'))
  await lab.id('lib-tab-reviews').click()
  await expect(lab.page.getByText('段落受更正或撤稿影响')).toBeVisible()
  await lab.id('lib-review-state').selectOption('kept')
  await lab.id('lib-review-reason').fill('样本那一句没有变，系数不再引用')
  await expect(lab.id('lib-review-save')).toBeDisabled()
  await lab.page.locator('.weighed', { hasText: 'Same population' }).getByRole('checkbox').check()
  await lab.shot('31-review')
  await lab.id('lib-review-save').click()
  await expect(lab.id('lib-reviews-done')).toBeVisible()
  expect((await lists<ReviewLine>(lab, 'reviews')).map(l => [l.kind, l.state])).toEqual([['opened', 'partly_affected'], ['settled', 'kept']])
  expect((await lists<Claimed>(lab, 'claims')).find(c => c.content.status === 'adopted')!.usable.reasons).toContain('not_kept')

  await lab.id('lib-tab-alignments').click()
  await lab.id('lib-align-new').click()
  await lab.page.getByRole('group', { name: '对齐哪几条主张' }).getByRole('button', { name: '回复越慢' }).click()
  await lab.page.getByRole('group', { name: '对齐哪几条主张' }).getByRole('button', { name: '短期里' }).click()
  for (const cell of await lab.page.locator('[data-testid^=lib-cell-state-]').all()) await cell.selectOption('unknown')
  const design = lab.page.locator('tr', { hasText: '设计' })
  await design.getByRole('combobox').first().selectOption('different')
  await design.getByRole('textbox').first().fill('实验')
  await design.getByRole('checkbox').first().check()
  await lab.id('lib-conflict-add').click()
  await lab.id('lib-conflict').fill('一边是实验，一边是同期调查')
  for (const box of await lab.page.locator('[data-testid^=lib-conflict-c]').all()) await box.check()
  await lab.shot('32-align-form')
  await lab.id('lib-align-save').click()
  await expect(lab.page.locator('[data-testid^=lib-alignment-]')).toContainText('一边是实验，一边是同期调查')
  await lab.shot('33-alignment')
})

test('P10 文献或原文读不到', async ({ lab }) => {
  await enter(lab, 's2.txt', 's4.txt')
  await read(lab, 's2')
  await keep(lab, 2)
  await lab.id('lib-shut').click()
  const list = await lists<Paper>(lab, 'sources'), id = list.find(s => s.content.title === 's4')!.ref.id
  const record = file(lab, 'sources', id, 'v1.json'), whole = readFileSync(record)
  writeFileSync(record, whole.subarray(0, 30))
  await lab.id('start-back').click()
  await lab.id('lib-switch').click()
  await expect(lab.id('lib-unread')).toContainText('1 条文献读不到')
  await expect(lab.id('lib-works')).toContainText('独立来源数无法核实')
  await expect(lab.page.locator('[data-testid^=lib-paper-]')).toHaveCount(1)
  await lab.shot('34-works-unknown')
  await lab.choose(join(papers, 's4.txt'))
  await lab.id('start-pick-papers').click()
  await lab.id('lib-import-go').click()
  await expect(lab.id('start-paper-unread')).toContainText('不知道这个文件是不是已经在里面')
  await expect(lab.page.locator('[data-testid^=lib-paper-]')).toHaveCount(1)
  await lab.shot('41-import-undecided', lab.id('start-paper-unread'))
  writeFileSync(record, whole)
  await lab.page.getByRole('button', { name: '重读' }).click()
  await expect(lab.id('lib-works')).toContainText('2 篇文章，2 份独立来源')

  // The article is known, but nobody can read its text.
  const texts = file(lab, 'text'), kept = readdirSync(texts).filter(n => n.endsWith('.json')).map(n => join(texts, n))
  expect(kept.length).toBeGreaterThan(0)
  for (const text of kept) writeFileSync(text, '{')
  await row(lab, 's2').locator('summary').first().click()
  await row(lab, 's2').getByTestId('lib-read').click()
  await expect(lab.id('lib-page-unread')).toContainText('这一页没有读到 · 记录或它引用的内容损坏')
  await expect(lab.id('lib-mark')).toHaveCount(0)
  await lab.shot('35-page-unread')
})

test.describe('有合成数据库', () => {
  test.use({ databases: true })
  test('P10 检索、费用与下落不明', async ({ lab }) => {
    await enter(lab)
    await lab.id('lib-tab-searches').click()
    await lab.id('lib-database').selectOption('synthetic-two')
    await lab.id('lib-query').fill('lost')
    await expect(lab.id('lib-allow')).toContainText('还没有允许')
    await lab.shot('36-search-allow')
    await lab.id('lib-allow-hours').fill('2')
    await lab.id('lib-allow-save').click()
    await lab.id('lib-preview').click()
    await expect(lab.id('lib-leaving')).toContainText('收费 3')
    await lab.id('lib-send').click()
    await expect(lab.id('lib-search-state')).toHaveText('等你确认费用')
    await lab.shot('37-search-cost')

    // The window is gone before the researcher decides. It is still the same search.
    await lab.reopen()
    await lab.page.locator('.spot[data-kind=study]').getByRole('button').first().click()
    await lab.id('lib-switch').click()
    await lab.id('lib-tab-searches').click()
    await lab.id('lib-accept').click()
    await expect(lab.id('lib-search-state')).toHaveText('下落不明')
    await expect(lab.id('lib-lookup')).toHaveCount(0)
    await lab.shot('38-search-lost')
    expect(await lists<Search>(lab, 'searches')).toHaveLength(1)

    // The same query is not sent a second time while nobody knows about the first.
    await lab.id('lib-database').selectOption('synthetic-two')
    await lab.id('lib-query').fill('lost')
    await lab.id('lib-preview').click()
    await lab.id('lib-send').click()
    await expect(lab.id('lib-ask')).toContainText('同样的检索还有一笔没有查清')
    expect(await lists<Search>(lab, 'searches')).toHaveLength(1)

    await lab.id('lib-settle').click()
    await lab.id('job-settle-bill').check()
    await lab.id('job-settle-provider_id').fill('bill-77')
    await lab.id('job-settle-usage').fill('3')
    await lab.id('job-settle-reason').fill('账单第二行')
    await lab.shot('39-search-settle', lab.id('job-settle-send'))
    await lab.id('job-settle-send').click()
    await expect(lab.id('lib-lost')).toHaveCount(0)

    // One that answers, and one that finds nothing.
    await lab.id('lib-database').selectOption('synthetic-one')
    await lab.id('lib-allow-hours').fill('2')
    await lab.id('lib-allow-save').click()
    for (const [query, seen] of [['reply speed', '仅摘要'], ['nothing', '在此检索范围内未找到']]) {
      await lab.id('lib-query').fill(query)
      await lab.id('lib-preview').click()
      await lab.id('lib-send').click()
      await lab.id('lib-accept').click()
      await expect(lab.page.locator('.found', { hasText: seen })).toBeVisible()
    }
    const found = lab.page.locator('.found', { hasText: '仅摘要' })
    await found.locator('summary', { hasText: '记下筛选' }).click()
    await lab.id('lib-screen-0').selectOption('include')
    await lab.id('lib-screen-why-0').fill('同一情境')
    await lab.id('lib-screen-save').click()
    await expect(found).toContainText('筛选记录 v1')
    await lab.shot('40-search-found')
  })
})
