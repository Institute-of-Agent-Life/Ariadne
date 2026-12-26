// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { Claim, Claimed, Condition, Paper, Passage, Quoted, ReviewLine, Search } from '../src/library'
import type { Ref, StudyId } from '../src/research'
import { LibraryPage } from '../src/renderer/library/LibraryPage'
import { pieces, places } from '../src/renderer/library/text'
import { held } from '../src/renderer/research/held'
import { nothing, type Research } from '../src/renderer/research/useResearch'
import { alsoRead } from '../src/renderer/research/asking'
import { Waiting } from '../src/renderer/research/Waiting'

const study: StudyId = { id: 'reply', synthetic: true }, q = '?study=reply&synthetic=true'
const ref = (kind: string, id: string, version = 1): Ref => ({ study, kind, id, version, sha256: kind + id + version })
const paper = (id: string, more: Partial<Paper['content']> = {}, status: unknown[] = []) => ({ ref: ref('source', id), status, standing: { state: 'active', restored: false, places: [] }, content: { title: id + ' 文', authors: ['甲'], year: null, venue: '', doi: '', edition: 'published',
  file: { sha256: 'f-' + id, kind: 'text' }, data_id: '', relations: [], allow_full_egress: false, ...more } }) as Paper
const quoted = (id: string, quote: string, more: Partial<Passage> = {}, reasons: string[] = []): Quoted => ({ ref: ref('passage', id), usable: { ok: !reasons.length, reasons }, content: { source: ref('source', 's1'),
  loc: { page: 1, paragraph: 2, table: null, figure: null }, quote, span: [0, [...quote].length], corrected: null, row_label_span: null, column_confirmed: false, context: { before: '', after: '' }, check: 'ok', table_check: null, ...more } })
const claimed = (id: string, more: Partial<Claim> = {}, view: Partial<Claimed> = {}, version = 1): Claimed => ({ ref: ref('claim', id, version), direction: '', missing: [], usable: { ok: false, reasons: ['not_adopted'] }, ...view,
  content: { text: id + ' 说', relation: 'theoretical', constructs: [], measure: null, scope: { population: '', setting: '', time: '', design: 'survey', n: null }, passages: [{ ref: ref('passage', 'p1'), role: 'support' }],
    boundary: '', strength: 'weak', refutes: null, inference_scope: '', measurable: 'pending', statistics: [], status: 'draft', ...more } })
const opened = (seq: number, target: Ref): ReviewLine => ({ seq, kind: 'opened', target, state: 'needs_review', correction: ref('source', 's1'), passages: [ref('passage', 'p1')] })
// What the core lets a review keep. Each number stands in the first passage.
const fine = { ok: true, reasons: [] }
const due = (target: Ref, settles: number[], passages = 1, more = {}) => ({ target, settles, passages: Array(passages).fill(fine), statistics: [], with: [], problem: '', ...more })
const search = (over: Partial<Search>): Search => ({ job: 'job-1', state: 'finished', query: { library: 'one', discipline: '心理学', query: '回复速度', filters: {} }, record: null, labels: [], empty: '', problem: '', request_id: '', asks: null, agreed: null, screening: null, ...over })
const fail = (code: string, message: string, more = {}) => ({ error: { code, message, run: null }, ...more })
const lost = fail('internal', '没有答复')

let root: Root
let lists: Record<string, Record<string, unknown>>
let other: Record<string, unknown>
let writes: { method: string; path: string; body: Record<string, unknown> }[]
let answer: (path: string, body: Record<string, unknown>) => unknown
const request = vi.fn(async (method: string, path: string, body?: unknown): Promise<unknown> => {
  if (method === 'GET') {
    const name = /^\/v1\/library\/(\w+)\?study=reply&synthetic=true$/.exec(path)?.[1]
    const list = name && lists[name]
    if (list) return list
    if (path in other) return other[path]
    throw Error('意外请求 ' + path)
  }
  writes.push({ method, path, body: structuredClone(body) as Record<string, unknown> })
  return answer(path, body as Record<string, unknown>)
})
beforeEach(() => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)
  window.ariadne = { request }
  localStorage.clear()
  held.clear()
  writes = []
  other = {}
  lists = { sources: { sources: [paper('s1')], works: { articles: 1, independent: 1, work: { s1: 's1' } }, unread: [] }, passages: { passages: [], unread: [] }, claims: { claims: [], unread: [] },
    alignments: { objects: [], unread: [] }, reviews: { reviews: [], due: [], unread: [] }, searches: { searches: [], unread: [] }, databases: { databases: [], executor: 'fp-local' } }
  answer = path => { throw Error('意外写入 ' + path) }
  root = createRoot(document.body.appendChild(document.createElement('div')))
})
afterEach(async () => {
  await act(async () => root.unmount())
  document.body.replaceChildren()
  vi.unstubAllGlobals()
})
const research = { list: [], unlisted: [], notes: { x: nothing }, error: '', read: vi.fn(async () => undefined) } as unknown as Research
const show = () => act(async () => root.render(<LibraryPage study={study} name="回复快慢" research={research} close={() => undefined} />))
async function reopen() {
  await act(async () => root.unmount())
  root = createRoot(document.body.appendChild(document.createElement('div')))
  await show()
}
const all = (id: string) => [...document.querySelectorAll<HTMLElement>('[data-testid="' + id + '"]')]
const el = <T extends HTMLElement = HTMLButtonElement>(id: string) => {
  expect(all(id), id).toHaveLength(1)
  return all(id)[0] as T
}
const press = (node: Element | null | undefined) => act(async () => (node as HTMLElement).click())
const click = (id: string) => press(el(id))
const button = (name: string) => [...document.querySelectorAll('button')].find(b => b.textContent === name)
const type = (id: string, value: string) => act(async () => {
  const node = el<HTMLInputElement>(id)
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(node), 'value')!.set!.call(node, value)
  node.dispatchEvent(new Event(node.tagName === 'SELECT' ? 'change' : 'input', { bubbles: true }))
})
const tab = (name: string) => click('lib-tab-' + name)
const text = () => document.body.textContent
const page = (paragraphs: string[], more = {}, cells: unknown[] = []) => ({ page: { page: 1, text: 'layer', paragraphs: paragraphs.map(text => ({ text, sha256: 'x', lines: [[0, [...text].length]] })), ...more }, pages: 2, cells })
const numberAt = (id: string, span: [number, number], version = 1) => JSON.stringify([ref('passage', id, version), span])
const numbersOf = (id: string, version = 1) => '/v1/library/passages/' + id + '/numbers' + q + '&version=' + version
const pageAt = (n: number, part = 'text', source = 's1', version = 1) => '/v1/library/sources/' + source + '/pages/' + n + q + '&part=' + part + '&version=' + version

test('码点数出来的位置与核心一致', () => {
  expect(places('甲𠮷乙，甲𠮷乙', '乙')).toEqual([[2, 3], [6, 7]])
  expect(pieces('甲𠮷乙丙', [{ span: [1, 3], id: 'a' }]).map(x => [x.text, x.ids.length])).toEqual([['甲', 0], ['𠮷乙', 1], ['丙', 0]])
})

test('有文献读不到时说明是哪一篇，独立来源数不照算；其余照列', async () => {
  lists.sources = { sources: [paper('s1')], works: null, unread: [{ id: 's2', code: 'internal', message: '记录损坏' }] }
  await show()
  expect(el('lib-unread').textContent).toContain('1 条文献读不到（s2） · 记录损坏')
  expect(el('lib-works').textContent).toContain('独立来源数无法核实')
  expect(el('lib-works').textContent).not.toMatch(/\d/)
  expect(all('lib-paper-s1')).toHaveLength(1)
  expect(all('lib-empty')).toHaveLength(0)
  lists.sources = { sources: [], works: { articles: 0, independent: 0 }, unread: [] }
  await press(button('重读'))
  expect(all('lib-unread')).toHaveLength(0)
  expect(el('lib-empty').textContent).toContain('还没有文献')
})

test('核心把空清单写成 null 时照常显示', async () => {
  lists.sources = { sources: [{ ...paper('s1', { authors: null, relations: null }), status: null }], works: { articles: 1, independent: 1, work: null }, unread: null }
  lists.claims = { claims: [{ ...claimed('c1', { passages: null as never, statistics: null as never, constructs: null }), missing: null, usable: { ok: false, reasons: null } }], unread: [] }
  await show()
  expect(all('lib-paper-s1')).toHaveLength(1)
  await tab('claims')
  expect(el('claim-c1').textContent).toContain('还没有依据')
  await click('claim-edit')
  expect(all('claim-form')).toHaveLength(1)
})

test('整类读不到时不说没有，上次读到的照留并说明可能旧了', async () => {
  await show()
  const good = lists.sources
  lists.sources = fail('unrecorded', '活动日志写不进')
  lists.claims = fail('internal', '读不到')
  answer = () => ({})
  await reopen()
  expect(el('lib-unread').textContent).toContain('文献没有读到 · 内容暂时不能显示 · 活动日志写不进')
  expect(all('lib-empty')).toHaveLength(0)
  expect(all('lib-works')).toHaveLength(0)
  lists.sources = good
  await press(button('重读'))
  expect(all('lib-paper-s1')).toHaveLength(1)
  await tab('claims')
  expect(el('lib-unread').textContent).toContain('主张没有读到')
  expect(all('lib-empty')).toHaveLength(0)
  expect(el('claim-new').disabled).toBe(true)
})

test('同一份资料合并计数，可以展开看是哪几篇', async () => {
  lists.sources = { sources: [paper('s1'), paper('s2', { relations: [{ kind: 'corrects', source: ref('source', 's1') }], edition: 'correction' })], works: { articles: 2, independent: 1, work: { s1: 's1', s2: 's1' } }, unread: [] }
  await show()
  expect(el('lib-works').textContent).toContain('2 篇文章，1 份独立来源')
  expect(el('lib-works').textContent).toContain('s1 文 ＝ s2 文')
  expect(el('lib-paper-s1').textContent).toContain('有新版本')
  expect(el('lib-paper-s2').textContent).not.toContain('有新版本')
})

test('有文献读不到时，不能确认是不是导入过，要研究者自己确认才继续；一篇失败不挡下一篇', async () => {
  const file = (name: string) => ({ name, bytes: 3, sha256: 'sha-' + name, handle: 'h-' + name, kind: 'text' })
  lists.sources = { sources: [paper('s1')], works: null, unread: [{ id: 's2', code: 'internal', message: '记录损坏' }] }
  answer = (path, body) => path === 'papers' ? { files: [file('a.txt'), file('b.txt')], skipped: ['c.doc · 只能读 PDF、HTML 和纯文本'] }
    : path === '/v1/library/uploads' ? body.name === 'a.txt' ? { upload_id: 'upload-a', received: [0], bytes: 3 } : fail('file', '类型不能读')
      : path === '/v1/library/sources' ? { ref: ref('source', 's9'), content: body } : {}
  await show()
  await click('start-pick-papers')
  expect(text()).toContain('没有选入 · c.doc')
  const settled = (done: () => void) => vi.waitFor(async () => { await act(async () => undefined); done() }, { timeout: 5000 })
  await click('lib-import-go')
  await settled(() => expect(all('start-paper-note')).toHaveLength(1))
  expect(el('start-paper-unread').textContent).toContain('不知道这个文件是不是已经在里面')
  expect(el('start-paper-note').textContent).toContain('b.txt 没有导入 · 类型不能读')
  expect(writes.some(w => w.path === '/v1/library/sources')).toBe(false)
  await press(button('确定不在里面，照样导入'))
  await click('lib-import-go')
  await settled(() => expect(all('lib-imported')).toHaveLength(1)) // after both were tried
  expect(el('start-paper').textContent).toContain('b.txt')
  expect(el('lib-imported').textContent).toBe('1 篇已在资料库里')
  expect(writes.filter(w => w.path === '/v1/library/sources')).toHaveLength(1)
})

test('文件已在库里而题名不同时，先说库里是什么，由研究者选', async () => {
  lists.sources = { sources: [paper('s1')], works: { articles: 1, independent: 1 }, unread: [] }
  answer = (path, body) => path === 'papers' ? { files: [{ name: 'x.txt', bytes: 3, sha256: 'f-s1', handle: 'h', kind: 'text' }], skipped: [] }
    : path === '/v1/library/uploads' ? { upload_id: 'u', received: [0], bytes: 3 } : path === '/v1/library/sources' ? { ref: ref('source', 's1', 2), content: body } : {}
  await show()
  await click('start-pick-papers')
  await click('lib-import-go')
  await vi.waitFor(async () => { await act(async () => undefined); expect(el('start-paper-there').textContent).toContain('《s1 文》') }, { timeout: 5000 })
  expect(writes.some(w => w.path === '/v1/library/sources')).toBe(false)
  await press(button('按我填的改过再导入'))
  await click('lib-import-go')
  await vi.waitFor(async () => { await act(async () => undefined); expect(all('start-paper')).toHaveLength(0) }, { timeout: 5000 })
  expect(writes.find(w => w.path === '/v1/library/sources')!.body).toMatchObject({ id: 's1', base_version: 1, title: 'x', authors: ['甲'] })
})

const at = (list: string, id: string, version = 1) => '/v1/library/' + list + q + '&id=' + id + '&version=' + version
const read = async () => { await press(document.querySelector('[data-testid=lib-read]')) }
test('逐页文字：点段落选整段，可以改短；位置按码点算；答复没到时用原请求再问', async () => {
  other[pageAt(1)] = page(['第一段', '𠮷系数 0.42。另一句。'])
  other[pageAt(2)] = page(['第二页'])
  await show()
  await read()
  expect(el('lib-page').textContent).toBe('第 1 / 2 页')
  expect(el('lib-quote-save').disabled).toBe(true)
  await click('lib-paragraph-2')
  await type('lib-quote', '系数 0.42。')
  answer = () => lost
  await click('lib-quote-save')
  expect(writes[0].body).toMatchObject({ source: ref('source', 's1'), loc: { page: 1, paragraph: 2, table: null }, quote: '系数 0.42。', span: [1, 9], corrected: null, base_version: 0 })
  expect(el('lib-sent').textContent).toBe('第 1 页第 2 段 · “系数 0.42。”')
  expect(all('lib-quote')).toHaveLength(0)
  expect(el('lib-paragraph-1').disabled).toBe(true)
  const kept = quoted('p9', '系数 0.42。', { span: [1, 9] })
  other['/v1/library/passages' + q + '&id=p9&version=1'] = { passages: [kept] }
  answer = () => { lists.passages = { passages: [kept], unread: [] }; return kept }
  await press(button('用原请求再问一次'))
  expect(writes[1]).toEqual(writes[0])
  expect(el('lib-kept').textContent).toBe('已保存 · 引文与原文相符')
  expect([...document.querySelectorAll('mark')].map(m => m.textContent)).toEqual(['系数 0.42。'])
  await click('lib-next')
  expect(el('lib-page').textContent).toBe('第 2 / 2 页')
  expect(document.querySelectorAll('mark')).toHaveLength(0)
})

test('原文里没有的句子先说明，存下后标不符，不能引用', async () => {
  other[pageAt(1)] = page(['系数 0.42。'])
  await show()
  await read()
  await click('lib-paragraph-1')
  await type('lib-quote', '系数 0.24。')
  expect(el('lib-no-place').textContent).toContain('引文与原文不符')
  const bad = quoted('p1', '系数 0.24。', { check: 'quote_mismatch', loc: { page: 1, paragraph: 1, table: null, figure: null } }, ['quote_mismatch'])
  other['/v1/library/passages' + q + '&id=p1&version=1'] = { passages: [bad] }
  answer = () => { lists.passages = { passages: [bad], unread: [] }; return bad }
  await click('lib-quote-save')
  expect(el('lib-check').textContent).toBe('引文与原文不符')
  expect(el('lib-passage-p1').textContent).toContain('不能连到任何路径')
  expect(document.querySelectorAll('mark')).toHaveLength(0)
  await tab('claims')
  await click('claim-new')
  expect(all('claim-role-p1')).toHaveLength(0)
  expect(el('claim-form').textContent).toContain('引文与原文不符，不能引用')
})

test('表格的格子连同行名和列名记下；位置没有核对的不说相符', async () => {
  const cell = { table: 1, row: 1, col: 1, start: [1, 1], row_header: '短期', col_header: '相关', text: '−0.21' }
  other[pageAt(1)] = page(['一段'], {}, [cell])
  await show()
  await read()
  await click('lib-cell-1-1-1')
  answer = () => lost
  await click('lib-quote-save')
  expect(writes[0].body).toMatchObject({ quote: '−0.21', span: [0, 5], loc: { page: 1, table: { table: 1, row: 1, col: 1, row_header: '短期', col_header: '相关' } } })
  lists.passages = { passages: [quoted('p1', '0.42', { table_check: 'unverifiable', loc: { page: 1, paragraph: 1, table: { ...cell, row_header: '时延', col_header: '系数' }, figure: null } }, ['table_unverified'])], unread: [] }
  await reopen()
  await read()
  expect(el('lib-check').textContent).toBe('引文与原文相符')
  expect(el('lib-table-check').textContent).toBe('表格位置未核')
  expect(el('lib-usable').textContent).toBe('现在不能作依据')
})

test('只有图的一页要照原页抄录，核心记明是谁抄的', async () => {
  lists.sources = { sources: [paper('s1', { file: { sha256: 'x', kind: 'pdf' } })], works: { articles: 1, independent: 1 }, unread: [] }
  other[pageAt(1)] = page([], { text: 'none', paragraphs: null })
  other[pageAt(1, 'image')] = { png: 'AAAA' }
  await show()
  await read()
  expect(document.querySelector('img')!.getAttribute('src')).toBe('data:image/png;base64,AAAA')
  await type('lib-corrected', '样本 7 人')
  await type('lib-quote', '7')
  answer = () => lost
  await click('lib-quote-save')
  expect(writes[0].body).toMatchObject({ corrected: { text: '样本 7 人' }, quote: '7', span: [3, 4], loc: { page: 1, paragraph: 1 } })
  lists.passages = { passages: [quoted('p1', '7', { corrected: { text: '样本 7 人' } as Passage['corrected'] })], unread: [] }
  await reopen()
  await read()
  expect(el('lib-check').textContent).toBe('与你抄录的文字相符')
})

test('一页读不到时说明原因，不给空白也不给标句', async () => {
  other[pageAt(1)] = fail('internal', '记录损坏')
  await show()
  await read()
  expect(el('lib-page-unread').textContent).toContain('这一页没有读到 · 记录损坏')
  expect(all('lib-mark')).toHaveLength(0)
  other[pageAt(1)] = page(['一段'])
  await press(button('重新读取'))
  expect(all('lib-mark')).toHaveLength(1)
})

test('摘录引用旧版记录时，从它自己的那一版读原页', async () => {
  lists.sources = { sources: [{ ...paper('s1'), ref: ref('source', 's1', 3) }], works: { articles: 1, independent: 1 }, unread: [] }
  lists.passages = { passages: [quoted('p1', '一句', { loc: { page: 2, paragraph: 1, table: null, figure: null } })], unread: [] }
  lists.claims = { claims: [claimed('c1')], unread: [] }
  other[pageAt(2)] = page(['一句'], { page: 2 })
  await show()
  await tab('claims')
  await press(button('看原页'))
  expect(el('lib-page').textContent).toBe('第 2 / 2 页')
})

test('主张把来源、核验和采纳分开说；相关只标方向待检验；不能采纳时说明原因', async () => {
  lists.passages = { passages: [quoted('p1', '系数 0.42。')], unread: [] }
  lists.claims = { claims: [claimed('c1', { relation: 'association', origin: ref('suggestion', 'g1') }, { direction: 'unverified' }),
    claimed('c2', { status: 'adopted' }, { usable: { ok: true, reasons: [] } }), claimed('c3', {}, { missing: ['quote_mismatch'], usable: { ok: false, reasons: ['not_adopted'] } }),
    claimed('c4', { passages: [{ ref: ref('passage', 'p1'), role: 'background' }] })], unread: [] }
  await show()
  await tab('claims')
  const words = (id: string) => el('claim-' + id).textContent
  expect(words('c1')).toContain('提出 · 模型提议')
  expect(words('c1')).toContain('证据核验 · 相符')
  expect(words('c1')).toContain('研究者 · 还没有采纳')
  expect(el('claim-direction').textContent).toBe('因果方向待检验')
  expect(words('c2')).toContain('提出 · 你写的')
  expect(words('c2')).toContain('证据核验 · 相符，可用')
  expect(words('c2')).toContain('研究者 · 已采纳')
  expect(words('c3')).toContain('还不能采纳 · 引文与原文不符')
  expect(el('claim-c3').querySelector('[data-testid=claim-adopt]')).toBeNull()
  expect(words('c4')).toContain('只作背景')
})

test('写主张时不替研究者填：该选的都没选就不能存；数从原句里选；收起后草稿还在', async () => {
  lists.passages = { passages: [quoted('p1', 'β = −0.21，95% CI [−0.37, −0.05]')], unread: [] }
  other[numbersOf('p1')] = { numbers: [{ value: '−0.21', span: [4, 9], percent: false }, { value: '95%', span: [10, 13], percent: true }], intervals: [{ values: ['−0.37', '−0.05'], span: [17, 31], percent: false }] }
  await show()
  await tab('claims')
  await click('claim-new')
  for (const id of ['claim-relation', 'claim-design', 'claim-strength', 'claim-n']) expect(el<HTMLInputElement>(id).value).toBe('')
  expect(el('claim-lacks').textContent).toBe('还要填 · 主张、是哪种关系、研究设计、力度')
  expect(el('claim-save').disabled).toBe(true)
  await type('claim-text', '两者相关')
  await type('claim-relation', 'association')
  await type('claim-design', 'survey')
  await type('claim-strength', 'weak')
  await type('claim-role-p1', 'support')
  await type('claim-number', numberAt('p1', [4, 9]))
  await type('claim-number-kind', 'corr')
  await type('claim-number-range', '[17,31]')
  await click('claim-number-add')
  await press(button('收起，草稿留着'))
  await click('claim-new')
  expect(el<HTMLTextAreaElement>('claim-text').value).toBe('两者相关')
  answer = () => fail('bad_request', '无效的字段')
  await click('claim-save')
  expect(writes[0].body).toMatchObject({ base_version: 0, relation: 'association', measurable: 'pending', scope: { population: '', design: 'survey', n: null }, passages: [{ ref: ref('passage', 'p1'), role: 'support' }],
    statistics: [{ kind: 'corr', value: '−0.21', unit: 'raw', interval: ['−0.37', '−0.05'], value_span: [4, 9], interval_span: [17, 31], passage: ref('passage', 'p1') }], refutes: null })
  await type('claim-design', 'interview')
  expect([...el('claim-number-kind').querySelectorAll('option')].map(o => o.textContent)).not.toContain('比例')
})

const correction = { seq: 1, status: 'corrected', reason: '系数误植', through: 1, at: '2026-12-01T00:00:00Z', affected: [], impact: { passages: [ref('passage', 'p1')], claims: [{ claim: ref('claim', 'c1'), state: 'needs_review', hint: false }], direct: [], indirect: [] } }
test('更正写明影响；待复核只留勾选的依据，没有支持的依据不能保留', async () => {
  const two = { passages: [{ ref: ref('passage', 'p1'), role: 'support' as const }, { ref: ref('passage', 'p2'), role: 'background' as const }, { ref: ref('passage', 'p3'), role: 'support' as const }] }
  lists.sources = { sources: [paper('s1', {}, [correction])], works: { articles: 1, independent: 1 }, unread: [] }
  lists.passages = { passages: [quoted('p1', '一'), quoted('p2', '二'), quoted('p3', '三')], unread: [] }
  lists.claims = { claims: [claimed('c1', { ...two, status: 'adopted' }, { usable: { ok: false, reasons: ['review_open'] } }, 1)], unread: [] }
  lists.reviews = { reviews: [opened(1, ref('claim', 'c1')), opened(2, ref('claim', 'c1'))], due: [due(ref('claim', 'c1'), [1, 2], 3)], unread: [] }
  await show()
  expect(el('lib-status-line').textContent).toContain('更正 · 系数误植')
  expect(el('lib-status-line').textContent).toContain('影响到 1 条摘录、1 条主张的支持依据')
  expect(el('lib-tab-reviews').textContent).toContain('2')
  await tab('reviews')
  await type('lib-review-state', 'kept')
  await type('lib-review-reason', '第三句没有变')
  await click('lib-keep-1')
  expect(el('lib-review-save').disabled).toBe(true)
  await click('lib-keep-2')
  answer = () => ({})
  await click('lib-review-save')
  expect(writes[0].body).toMatchObject({ target: ref('claim', 'c1'), base_seq: 2, settles: [1, 2], state: 'kept', keep: { passages: [1, 2], statistics: [] }, reason: '第三句没有变' })
})

test('复核记录有一条读不到时，说明可能已经办结，不能办理', async () => {
  lists.claims = { claims: [claimed('c1', { status: 'adopted' })], unread: [] }
  lists.passages = { passages: [quoted('p1', '一')], unread: [] }
  lists.reviews = { reviews: [opened(1, ref('claim', 'c1'))], unread: [{ id: '2', code: 'internal', message: '记录损坏' }] }
  await show()
  await tab('reviews')
  expect(el('lib-reviews-hurt').textContent).toContain('可能其实已经办结')
  await act(async () => undefined)
  expect(el('lib-review-state').matches(':disabled')).toBe(true)
  expect(el('lib-review-save').matches(':disabled')).toBe(true)
  lists.reviews = { reviews: [], unread: [{ id: '1', code: 'internal', message: '记录损坏' }] }
  await reopen()
  await tab('reviews')
  expect(all('lib-empty')).toHaveLength(0)
  expect(all('lib-reviews-done')).toHaveLength(0)
})

const one = { id: 'one', disciplines: ['心理学'], lookup: true, price: 3, allowed: ['心理学'] }
test('没有获准的数据库先授权；授权写明研究、数据库、学科和期限，其余策略不动', async () => {
  lists.databases = { databases: [{ ...one, allowed: [] }], executor: 'fp-local' }
  const policy = { schema: 'p', study: 'reply', synthetic: true, version: 4, grants: [{ id: 'g-old' }], always_ask: null, channels: null }
  other['/v1/policy/reply?synthetic=true'] = policy
  await show()
  await tab('searches')
  await type('lib-query', '回复速度')
  expect(all('lib-preview')).toHaveLength(0)
  expect(el('lib-allow-save').disabled).toBe(true)
  await type('lib-allow-hours', '24')
  answer = () => { lists.databases = { databases: [one], executor: 'fp-local' }; return policy }
  await click('lib-allow-save')
  const sent = writes[0].body.body as { base_version: number; policy: { grants: Record<string, any>[] } }
  expect([writes[0].method, writes[0].path, sent.base_version]).toEqual(['CONFIRM', '/v1/policy/reply', 4])
  expect(sent.policy).toMatchObject({ study: 'reply', synthetic: true })
  expect(sent.policy.grants).toHaveLength(2)
  expect(sent.policy.grants[1]).toMatchObject({ action: 'search_library', executor_fingerprint: 'fp-local', object: { study: 'reply', synthetic: true, runless: { study, run: null, libraries: [{ id: 'one', disciplines: ['心理学'] }] } } })
  expect(all('lib-preview')).toHaveLength(1)
})

test('送出前看清内容和费用；等费用时用同一个请求接着送，不另起一笔', async () => {
  const two = { ...one, id: 'two' }
  lists.databases = { databases: [one, two], executor: 'fp-local' }
  await show()
  await tab('searches')
  await type('lib-database', 'one')
  await type('lib-query', '回复速度')
  await click('lib-preview')
  expect(writes).toHaveLength(0)
  expect(el('lib-leaving').textContent).toContain('回复速度')
  expect(el('lib-leaving').textContent).toContain('收费 3')
  answer = (_, body) => { lists.databases = { databases: [{ ...one, price: 5 }, two], executor: 'fp-local' }; lists.searches = { searches: [search({ state: 'prepared', asks: 5, request_id: String(body.request_id) })], unread: [] }; return fail('budget', '等待费用确认') }
  await click('lib-send')
  const first = writes[0].body
  expect(el('lib-search-state').textContent).toBe('等你确认费用')
  expect(el('lib-search-job-1').textContent).toContain('收费 5')
  expect(el('lib-ask').textContent).toContain('已经登记，还没有送出')
  expect(el('lib-ask').textContent).not.toContain('等待费用确认')
  answer = path => { if (path.endsWith('searches')) lists.searches = { searches: [search({})], unread: [] }; return {} }
  await click('lib-accept')
  expect(writes.slice(1).map(w => [w.method, w.path])).toEqual([['CONFIRM', '/v1/budget/confirm'], ['POST', '/v1/library/searches']])
  expect(writes[1].body.body).toEqual({ job_id: 'job-1', amount: 5 })
  expect(writes[2].body).toEqual(first)
  // What the form said of the price is over, and the next search most likely goes to the same database.
  expect(el('lib-ask').textContent).not.toContain('等待费用确认')
  expect([el<HTMLSelectElement>('lib-database').value, el<HTMLInputElement>('lib-query').value]).toEqual(['one', ''])
})

const unknown = { job_id: 'job-1', kind: 'library_search', exec: 'unverified', outcome: '', cost_state: 'unknown' }
test('下落不明的检索不自动重发；要么填账单上的编号与费用，要么承担风险', async () => {
  lists.databases = { databases: [{ ...one, lookup: false }], executor: 'fp-local' }
  lists.searches = { searches: [search({ state: 'unverified', request_id: 'r1' })], unread: [] }
  other['/v1/jobs/job-1'] = unknown
  await show()
  await tab('searches')
  expect(writes).toHaveLength(0)
  expect(el('lib-search-state').textContent).toBe('下落不明')
  expect(el('lib-lost').textContent).toContain('可能已经收费')
  expect(all('lib-lookup')).toHaveLength(0) // this one cannot be asked
  await click('lib-settle')
  await click('job-settle-bill')
  await type('job-settle-provider_id', 'job-1')
  await type('job-settle-usage', '3')
  await type('job-settle-reason', '账单第 2 行')
  expect(el('job-settle-send').disabled).toBe(true)
  await type('job-settle-provider_id', 'p-77')
  answer = () => ({})
  await click('job-settle-send')
  expect(writes[0]).toMatchObject({ path: '/v1/jobs/job-1/resolve', body: { body: { outcome: 'succeeded', provider_id: 'p-77', usage: 3, confirm_usage: true, accept_risk: false, reason: '账单第 2 行' } } })
})

test('承担风险要写理由并勾明白；能查下落的用原请求去查', async () => {
  lists.databases = { databases: [one], executor: 'fp-local' }
  lists.searches = { searches: [search({ state: 'unverified', request_id: 'r1' })], unread: [] }
  other['/v1/jobs/job-1'] = unknown
  answer = () => ({})
  await show()
  await tab('searches')
  await click('lib-lookup')
  expect(writes[0].body).toEqual({ request_id: 'r1', library: 'one', discipline: '心理学', query: '回复速度', filters: {}, study })
  await click('lib-settle')
  await click('job-settle-risk')
  await type('job-settle-reason', '账单里没有')
  expect(el('job-settle-send').disabled).toBe(true)
  await click('job-settle-sure')
  await click('job-settle-send')
  expect(writes[1].body.body).toMatchObject({ outcome: 'failed', accept_risk: true, provider_id: '', usage: null, reason: '账单里没有' })
})

test('同样的检索还没有查清时，新的一笔没有登记，表单不锁', async () => {
  lists.databases = { databases: [one], executor: 'fp-local' }
  await show()
  await tab('searches')
  await type('lib-query', '回复速度')
  await click('lib-preview')
  answer = () => fail('unverified', '同样的检索还有一笔没有查清（job-0）', { open_job: 'job-0' })
  await click('lib-send')
  expect(el('lib-query').matches(':disabled')).toBe(false)
  expect(text()).toContain('同样的检索还有一笔没有查清')
  expect(JSON.parse(localStorage.getItem('ariadne.unanswered') ?? '[]')).toEqual([])
})

test('没有结果只说这个范围内未找到；仅摘要照核心的说法标明；外发记录损坏时说明', async () => {
  const record = { library: 'one', discipline: '心理学', query: '回复速度', filters: {}, at: '2026-12-01T00:00:00Z', results: [], not_obtained: [], usage: {}, provider_request_id: 'p' }
  lists.databases = { databases: [one], executor: 'fp-local' }
  lists.searches = { searches: [search({ record, empty: '在此检索范围内未找到：数据库 one，检索式「回复速度」，2026-12-01' }),
    search({ job: 'job-2', record: { ...record, results: [{ title: '乙文', doi: '10.1/b', access: 'abstract', source: null }] }, labels: ['仅摘要'] }),
    search({ job: 'job-3', state: 'unverified', query: { library: 'one', discipline: '', query: '', filters: {} }, problem: '外发记录缺失、损坏或与工作不符，无法核对这次检索' })], unread: [] }
  await show()
  await tab('searches')
  expect(el('lib-nothing').textContent).toContain('在此检索范围内未找到：数据库 one')
  expect(text()).not.toContain('空白')
  expect(el('lib-hit').textContent).toContain('仅摘要')
  expect(el('lib-search-job-3').textContent).toContain('外发记录缺失、损坏或与工作不符')
  await type('lib-screen-0', 'include')
  expect(el('lib-screen-save').disabled).toBe(true)
  await type('lib-screen-why-0', '同一情境')
  answer = () => ({})
  await click('lib-screen-save')
  expect(writes[0]).toMatchObject({ path: '/v1/library/searches/job-2/screening', body: { base_version: 0, results: [{ result: 0, decision: 'include', reason: '同一情境' }] } })
})

test('对齐表每格都要表态，说得出异同就要有依据；不数赞成反对各几篇', async () => {
  lists.passages = { passages: [quoted('p1', '一'), quoted('p2', '二', { check: 'quote_mismatch' })], unread: [] }
  lists.claims = { claims: [claimed('c1'), claimed('c2', { passages: [{ ref: ref('passage', 'p2'), role: 'support' }] })], unread: [] }
  await show()
  await tab('alignments')
  await click('lib-align-new')
  await click('lib-align-c1')
  await click('lib-align-c2')
  const rows = ['population', 'definition', 'time', 'design', 'statistic', 'proposition']
  expect(el('lib-align-open').textContent).toContain('还有 12 格没有选完')
  for (const r of rows) for (const c of ['c1', 'c2']) await type('lib-cell-state-' + r + '-' + c, 'unknown')
  await type('lib-cell-state-time-c1', 'different')
  expect(el('lib-align-save').disabled).toBe(true)
  await click('lib-cell-cite-time-c1')
  await type('lib-cell-state-time-c2', 'different')
  expect(all('lib-cell-cite-time-c2')).toHaveLength(0) // its only passage does not match
  await type('lib-cell-state-time-c2', 'unknown')
  answer = () => ({})
  await click('lib-align-save')
  const sent = writes[0].body as { claims: Ref[]; rows: { dimension: string; cells: { state: string; passages: Ref[] }[] }[] }
  expect(sent.claims).toEqual([ref('claim', 'c1'), ref('claim', 'c2')])
  expect(sent.rows.map(r => r.dimension)).toEqual(rows)
  expect(sent.rows[2].cells).toMatchObject([{ state: 'different', passages: [ref('passage', 'p1')] }, { state: 'unknown', passages: [] }])
  expect(text()).not.toMatch(/\d+ ?篇(支持|反对)/)
})

const fill = async (words: string) => {
  await click('claim-new')
  await type('claim-text', words)
  await type('claim-relation', 'association')
  await type('claim-design', 'survey')
  await type('claim-strength', 'weak')
}
test('连按保存只有一个请求；答复之前锁住，显示送出的内容', async () => {
  await show()
  await tab('claims')
  await fill('甲')
  let end = (_: unknown) => {}
  answer = () => new Promise(done => { end = done })
  await act(async () => { el('claim-save').click(); el('claim-save').click() })
  expect(writes).toHaveLength(1)
  expect(el('claim-text').matches(':disabled')).toBe(true)
  await act(async () => end(lost))
  expect(el<HTMLTextAreaElement>('claim-text').value).toBe('甲')
  localStorage.setItem('ariadne.claim.reply/true.+', JSON.stringify({ v: { base: 0, v: { text: '另写的' } } })) // another window went on
  await reopen()
  await tab('claims')
  await click('claim-new')
  expect(el<HTMLTextAreaElement>('claim-text').value).toBe('甲')
  answer = () => claimed('c9')
  await press(button('用原请求再问一次'))
  expect(writes[1]).toEqual(writes[0])
  expect(localStorage.getItem('ariadne.claim.reply/true.+')).toContain('另写的')
})

test('离开之后才到的答复仍更新它自己的研究', async () => {
  await show()
  await tab('claims')
  await fill('甲')
  let end = (_: unknown) => {}
  answer = () => new Promise(done => { end = done })
  await click('claim-save')
  await act(async () => root.render(null))
  const read = vi.mocked(research.read)
  read.mockClear()
  await act(async () => end(claimed('c9')))
  expect(read).toHaveBeenCalledWith(study)
})

test('别人先改了主张：草稿按旧版写的，看过新版才能保存', async () => {
  lists.passages = { passages: [quoted('p1', '一')], unread: [] }
  lists.claims = { claims: [claimed('c1')], unread: [] }
  await show()
  await tab('claims')
  await click('claim-edit')
  await type('claim-text', '我的说法')
  answer = () => { lists.claims = { claims: [claimed('c1', { text: '别人的说法', inference_scope: '' }, {}, 2)], unread: [] }; return fail('stale', '已有新版本') }
  await click('claim-save')
  expect(writes[0].body.base_version).toBe(1)
  expect(el('claim-form').textContent).toContain('你填的内容是按 v1 写的，现在已经有 v2')
  expect(el('claim-form').textContent).toContain('别人的说法')
  expect(el('claim-save').disabled).toBe(true)
  await press(button('看过 v2 了，按我填的保存成下一版'))
  answer = () => claimed('c1', {}, {}, 3)
  await click('claim-save')
  expect(writes[1].body).toMatchObject({ id: 'c1', base_version: 2, text: '我的说法' })
})

test('采纳的理由是按看过的那一版写的，换了版本要再看', async () => {
  lists.claims = { claims: [claimed('c1')], unread: [] }
  await show()
  await tab('claims')
  await click('claim-adopt')
  await type('claim-reason', '读过原文')
  lists.claims = { claims: [claimed('c1', { text: '改过' }, {}, 2)], unread: [] }
  await reopen()
  await tab('claims')
  await click('claim-adopt')
  expect(el('claim-adopt-save').disabled).toBe(true)
  expect(text()).toContain('现在已经有 v2')
  expect(writes).toHaveLength(0)
})

test('书目的草稿不盖过别人改的一版', async () => {
  await show()
  await click('lib-facts')
  await type('lib-title', '我的题名')
  answer = () => { lists.sources = { sources: [{ ...paper('s1', { title: '别人的题名' }), ref: ref('source', 's1', 2) }], works: { articles: 1, independent: 1 }, unread: [] }; return fail('stale', '已有新版本') }
  await click('lib-facts-save')
  expect(el('lib-facts-now').textContent).toContain('v2 · 别人的题名')
  expect(el('lib-facts-save').disabled).toBe(true)
  await press(button('看过 v2 了，按我填的保存成下一版'))
  await click('lib-facts-save')
  expect(writes[1].body).toMatchObject({ id: 's1', base_version: 2, title: '我的题名' })
})

test('这次没有读到时，不留独立来源数，也不留能不能用的判断', async () => {
  lists.passages = { passages: [quoted('p1', '一')], unread: [] }
  lists.claims = { claims: [claimed('c1', { status: 'adopted' }, { usable: { ok: true, reasons: [] } }), claimed('c2')], unread: [{ id: 'c3', code: 'internal', message: '坏' }] }
  lists.sources = { ...lists.sources, unread: [{ id: 's9', code: 'internal', message: '坏' }] }
  await show()
  expect(all('lib-works')).toHaveLength(1)
  lists.sources = fail('internal', '读不到')
  await press(button('重读'))
  expect(all('lib-paper-s1')).toHaveLength(1)
  expect(all('lib-works')).toHaveLength(0)
  await tab('claims')
  expect(el('claim-c1').textContent).toContain('相符，可用')
  lists.claims = fail('internal', '读不到')
  lists.passages = fail('internal', '读不到')
  await press(button('重读'))
  expect(el('claim-c1').textContent).toContain('这次没有读到，能不能用还没有重新核对')
  expect(text()).not.toContain('相符，可用')
  expect(all('claim-adopt')).toHaveLength(0)
})

test('一条缺了内容的不拖垮整页，写明是哪一条，来源数不照算', async () => {
  lists.sources = { sources: [paper('s1'), { ref: ref('source', 's2'), status: [], content: {} }], works: { articles: 2, independent: 2 }, unread: [] }
  lists.passages = { passages: [quoted('p1', '一'), { ref: ref('passage', 'p2'), content: { quote: '二' } }, null], unread: [] }
  lists.claims = { claims: [claimed('c1'), { ref: ref('claim', 'c2'), content: {} }], unread: [] }
  await show()
  expect(all('lib-paper-s1')).toHaveLength(1)
  expect(el('lib-works').textContent).toContain('无法核实')
  expect(el('lib-unread').textContent).toContain('文献读不到（s2）')
  expect(el('lib-unread').textContent).toContain('2 条摘录读不到（p2、一项）')
  await tab('claims')
  expect(all('claim-c1')).toHaveLength(1)
  expect(el('lib-unread').textContent).toContain('主张读不到（c2）')
})

test.each([['看过 v2 了，按它对齐', '不再对齐它'], ['不再对齐它', '看过 v2 了，按它对齐']])('对齐表里没有读到的主张不会被悄悄去掉，换了版本的要看过：先按“%s”还不能保存', async (first, second) => {
  const cells = (state: string) => ['c1', 'c2'].map(c => ({ claim: ref('claim', c), text: '', state, passages: null }))
  lists.claims = { claims: [claimed('c1'), claimed('c2', {}, {}, 2), claimed('c3')], unread: [] }
  lists.alignments = { objects: [{ ref: ref('alignment', 'a1'), content: { claims: [ref('claim', 'c1'), ref('claim', 'c2'), ref('claim', 'c9')], conflicts: null,
    rows: ['population', 'definition', 'time', 'design', 'statistic', 'proposition'].map(dimension => ({ dimension, cells: cells('unknown') })) } }], unread: [] }
  await show()
  await tab('alignments')
  await click('lib-align-edit')
  expect(el('lib-align-gone').textContent).toContain('c9 v1 没有读到')
  expect(el('lib-align-moved').textContent).toContain('现在已有 v2')
  expect(el('lib-align-save').disabled).toBe(true)
  const act = { '看过 v2 了，按它对齐': 'lib-align-moved', '不再对齐它': 'lib-align-gone' } as Record<string, string>
  for (const name of [first, second]) {
    expect(el('lib-align-save').disabled).toBe(true)
    await press([...el(act[name]).querySelectorAll('button')].find(b => b.textContent === name))
  }
  answer = () => ({ ref: ref('alignment', 'a1', 2), content: {} })
  await click('lib-align-save')
  expect(writes[0].body).toMatchObject({ id: 'a1', base_version: 1, claims: [ref('claim', 'c1'), ref('claim', 'c2', 2)] })
})

test('主张引用的是哪一版摘录就说哪一版，不拿新版顶替', async () => {
  lists.passages = { passages: [{ ...quoted('p1', '改过的句子 0.3'), ref: ref('passage', 'p1', 2) }], unread: [] }
  other[at('passages', 'p1')] = { passages: [quoted('p1', '旧的句子 0.2')] }
  lists.claims = { claims: [claimed('c1')], unread: [] }
  await show()
  await tab('claims')
  expect(el('lib-cite-older').textContent).toContain('引用的是这条摘录的 v1，就是下面这一版。现在已有 v2')
  expect(el('claim-c1').querySelector('blockquote')!.textContent).toBe('旧的句子 0.2')
  await click('claim-edit')
  expect(el<HTMLSelectElement>('claim-role-p1').value).toBe('')
  expect(el('claim-cite-gone').textContent).toContain('现在已有 v2，列在上面')
  expect(all('claim-number')).toHaveLength(0) // its numbers stand in the other version
  await press(button('把 v1 换成 v2'))
  expect(all('claim-cite-gone')).toHaveLength(0)
  expect(el<HTMLSelectElement>('claim-role-p1').value).toBe('support')
})

test('开始复核之后又来一条更正，看过才能一起办结', async () => {
  lists.claims = { claims: [claimed('c1', { status: 'adopted' })], unread: [] }
  lists.passages = { passages: [quoted('p1', '一')], unread: [] }
  lists.reviews = { reviews: [opened(1, ref('claim', 'c1'))], due: [due(ref('claim', 'c1'), [1])], unread: [] }
  await show()
  await tab('reviews')
  await type('lib-review-state', 'revised')
  await type('lib-review-reason', '系数变了')
  lists.reviews = { reviews: [opened(1, ref('claim', 'c1')), opened(2, ref('claim', 'c1'))], due: [due(ref('claim', 'c1'), [1, 2])], unread: [] }
  await reopen()
  await tab('reviews')
  expect(el('lib-review-more').textContent).toContain('又多了第 2 条更正')
  expect(el('lib-review-save').disabled).toBe(true)
  await press(button('看过了，连它一起办结'))
  answer = () => ({})
  await click('lib-review-save')
  expect(writes[0].body).toMatchObject({ settles: [1, 2], state: 'revised', reason: '系数变了' })
})

test('照原页抄下的文字翻页后还在，下一句接着用', async () => {
  lists.sources = { sources: [paper('s1', { file: { sha256: 'x', kind: 'pdf' } })], works: { articles: 1, independent: 1 }, unread: [] }
  for (const n of [1, 2]) {
    other[pageAt(n)] = page([], { page: n, text: 'none', paragraphs: null })
    other[pageAt(n, 'image')] = { png: 'AAAA' }
  }
  await show()
  await read()
  await type('lib-corrected', '样本 7 人')
  await click('lib-next')
  expect(el<HTMLTextAreaElement>('lib-corrected').value).toBe('')
  await click('lib-prev')
  expect(el<HTMLTextAreaElement>('lib-corrected').value).toBe('样本 7 人')
})

test('换了比较对象，先前那几次的结果和失败都不落在新的一篇上', async () => {
  lists.sources = { sources: ['s1', 's2', 's3', 's4'].map(id => paper(id)), works: { articles: 4, independent: 4 }, unread: [] }
  const reply: Record<string, { yes: (got: unknown) => void; no: (e: Error) => void }> = {}
  for (const id of ['s2', 's3', 's4']) other['/v1/library/sources/s1/changes' + q + '&from=' + id + '&from_version=1&version=1'] = new Promise((yes, no) => { reply[id] = { yes, no } })
  await show()
  await press(document.querySelector('[data-testid="lib-paper-s1"] [data-testid="lib-changes"]'))
  for (const id of ['s2', 's3', 's4']) await type('lib-compare-with', id)
  await act(async () => reply.s2.no(Error('另一版读不到')))
  await act(async () => reply.s3.yes({ paragraphs: [{ old: null, new: { page: 1, paragraph: 1, text: '别的一版' } }], cells: [] }))
  expect(el('lib-compare').textContent).not.toMatch(/另一版读不到|别的一版/)
  expect(el('lib-compare').textContent).toContain('正在比较')
  await act(async () => reply.s4.yes({ paragraphs: [], cells: [] }))
  expect(el('lib-compare').textContent).toContain('没有差异')
})

test('从旧文件里标的一句，不会标到现在这份文件的别的字上', async () => {
  const at = { page: 1, paragraph: 1, table: null, figure: null }
  lists.passages = { passages: [quoted('p1', '回复快', { loc: at }), quoted('p2', '旧的一句话', { loc: at })], unread: [] }
  other[pageAt(1)] = page(['回复快，满意度高。'])
  await show()
  await click('lib-read')
  expect([...document.querySelectorAll('mark')].map(m => m.textContent)).toEqual(['回复快'])
})

// A write goes by what the latest reading got, and by nothing that is only on screen.
const gone = { unread: { unread: [{ id: 'c1', code: 'internal', message: '记录损坏' }] }, withheld: fail('unrecorded', '活动日志写不进'), error: fail('internal', '读不到') }
test.each(Object.entries(gone))('主张被拒绝后读不到新版时，草稿留着，读到新版并看过才能再存 · %s', async (_, bad) => {
  lists.claims = { claims: [claimed('c1')], unread: [] }
  await show()
  await tab('claims')
  await click('claim-edit')
  await type('claim-text', '我的说法')
  answer = () => { lists.claims = { claims: [], ...bad }; return fail('stale', '已有新版本') }
  await click('claim-save')
  expect(el<HTMLTextAreaElement>('claim-text').value).toBe('我的说法')
  expect(el('start-base-unread').textContent).toContain('读不到最新的版本')
  expect(el('claim-save').disabled).toBe(true)
  await click('claim-save')
  lists.claims = { claims: [claimed('c1')], unread: [] } // a reading that is behind
  await press(el('start-base-unread').querySelector('button'))
  expect(el('claim-save').disabled).toBe(true)
  lists.passages = { passages: [quoted('p1', '一')], unread: [] }
  lists.claims = { claims: [claimed('c1', { text: '别人的说法', measurable: 'yes', measure: '量表' }, {}, 2)], unread: [] }
  await press(el('start-base-unread').querySelector('button'))
  for (const now of ['别人的说法', '量表', '能测']) expect(el('start-newer').textContent).toContain(now)
  expect(writes.map(w => w.body.base_version)).toEqual([1])
  await press(button('看过 v2 了，按我填的保存成下一版'))
  answer = () => claimed('c1', {}, {}, 3)
  await click('claim-save')
  expect(writes.map(w => w.body.base_version)).toEqual([1, 2])
})

test('先读到、后来又读不到的主张、书目和费用只给人看，不能在上面保存或确认', async () => {
  const again = () => act(async () => { for (const f of alsoRead) await f(study) })
  lists.claims = { claims: [claimed('c1')], unread: [] }
  lists.databases = { databases: [one], executor: 'fp-local' }
  lists.searches = { searches: [search({ state: 'prepared', asks: 3, request_id: 'r1' })], unread: [] }
  await show()
  await click('lib-facts')
  await type('lib-title', '我的题名')
  expect(el('lib-facts-save').disabled).toBe(false)
  lists.sources = fail('internal', '读不到')
  await again()
  expect(el('lib-facts-save').disabled).toBe(true)
  await tab('claims')
  await click('claim-edit')
  await type('claim-text', '我的说法')
  expect(el('claim-save').disabled).toBe(false)
  lists.claims = fail('internal', '读不到')
  await again()
  expect(el('claim-save').disabled).toBe(true)
  await tab('searches')
  expect(all('lib-accept')).toHaveLength(1)
  lists.searches = fail('internal', '读不到')
  await again()
  expect(all('lib-accept')).toHaveLength(0)
  expect(writes).toHaveLength(0)
})

test('新版引用的摘录读不到时，不能说看过', async () => {
  lists.claims = { claims: [claimed('c1')], unread: [] }
  await show()
  await tab('claims')
  await click('claim-edit')
  await type('claim-text', '我的说法')
  lists.claims = { claims: [claimed('c1', {}, {}, 2)], unread: [] }
  await reopen()
  await tab('claims')
  await click('claim-edit')
  expect(button('看过 v2 了，按我填的保存成下一版')!.disabled).toBe(true)
  expect(el('claim-save').disabled).toBe(true)
})

test('一笔待答请求只锁它自己的表单，别的地方在清单里写明是哪一笔', async () => {
  const waiting = () => JSON.parse(localStorage.getItem('ariadne.unanswered') ?? '[]') as { path: string }[]
  lists.claims = { claims: [claimed('c1'), claimed('c2')], unread: [] }
  await show()
  await tab('claims')
  await press(el('claim-c1').querySelector('[data-testid="claim-edit"]'))
  await type('claim-text', '改过的一')
  answer = () => lost
  await click('claim-save')
  expect(el('claim-text').matches(':disabled')).toBe(true)
  await press(button('收起，草稿留着'))
  await reopen()
  await tab('claims')
  await click('claim-new')
  expect(el('claim-text').matches(':disabled')).toBe(false)
  expect(el<HTMLTextAreaElement>('claim-text').value).toBe('')
  expect(all('start-unanswered')).toHaveLength(0)
  await press(button('收起，草稿留着'))
  await press(el('claim-c2').querySelector('[data-testid="claim-edit"]'))
  expect(el('claim-text').matches(':disabled')).toBe(false)
  await press(button('收起，草稿留着'))
  await press(el('claim-c1').querySelector('[data-testid="claim-adopt"]'))
  expect(el('claim-reason').matches(':disabled')).toBe(false)
  expect(waiting()).toHaveLength(1)
})

test('待答清单写明研究、真实或合成、用途和原内容，再问之后文献页也重读', async () => {
  const body = { study, request_id: 'k', id: 'c1', base_version: 1, text: '改过的一', relation: 'causal', passages: [{ ref: ref('passage', 'p1'), role: 'support' }], boundary: '小样本' }
  localStorage.setItem('ariadne.unanswered', JSON.stringify([
    { id: 'k', method: 'POST', path: 'library/claims', flat: true, body, place: { use: 'revise', target: 'x', form: '' } },
    { id: 'l', method: 'POST', path: 'library/claims/c1/adopt', flat: true, body: { study: { ...study, synthetic: false }, request_id: 'l', base_version: 2, reason: '看过原文' }, place: { use: 'revise', target: 'x', form: '' } }]))
  let end = (_: unknown) => {}
  answer = path => path.endsWith('/adopt') ? lost : new Promise(done => { end = done })
  const read = vi.fn(async () => undefined)
  await act(async () => root.render(<><Waiting read={read} /><LibraryPage study={study} name="回复快慢" research={research} close={() => undefined} /></>))
  expect(writes.map(w => w.path)).toEqual(['/v1/library/claims'])
  expect(all('start-waiting-one').map(x => x.textContent)).toEqual([expect.stringContaining('采纳主张 · 研究 reply（真实研究） · 看过原文')])
  await act(async () => end(lost))
  const [first] = all('start-waiting-one')
  for (const said of ['修改主张 · 研究 reply（合成样例） · 改过的一', '按哪一版改 v1', '关系 因果', '依据 p1 v1', '边界 小样本']) expect(first.textContent).toContain(said)
  lists.claims = { claims: [claimed('c1', { text: '改过的一' }, {}, 2)], unread: [] }
  answer = () => claimed('c1', {}, {}, 2)
  await press(first.querySelector('button'))
  await tab('claims')
  expect(el('claim-c1').textContent).toContain('改过的一')
})

test('检索的费用只认最近一次读到的非负整数，读取失败或被拒绝之后要重新读取', async () => {
  const at = (asks: unknown) => {
    lists.databases = { databases: [{ ...one, price: asks }], executor: 'fp-local' }
    return { searches: [search({ state: 'prepared', asks: asks as number, request_id: 'r1' })], unread: [] }
  }
  for (const asks of [undefined, -1, 1.5, '3', 2 ** 53]) {
    lists.searches = at(asks)
    await reopen()
    await tab('searches')
    expect(all('lib-accept'), String(asks)).toHaveLength(0)
    expect(el('lib-asks-unread').textContent).toContain('没有读到这次检索现在的费用')
  }
  lists.searches = at(0)
  await press(button('重新读取费用'))
  expect(el('lib-accept').textContent).toBe('确认免费检索并送出')
  answer = () => { lists.searches = fail('internal', '读不到'); return fail('conflict', '报价变了') }
  await click('lib-accept')
  expect(all('lib-accept')).toHaveLength(0)
  expect(text()).toContain('报价变了')
  lists.searches = at(7)
  await press(button('重新读取费用'))
  answer = () => ({})
  await click('lib-accept')
  expect(writes.filter(w => w.method === 'CONFIRM').map(w => (w.body.body as { amount: number }).amount)).toEqual([0, 7])
})

test('数据库的费用这次没有读到，就不能送出检索', async () => {
  for (const bad of [{ databases: [{ ...one, price: null }], executor: 'fp-local' }, { databases: [{ ...one, price: -1 }], executor: 'fp-local' }]) {
    lists.databases = bad
    await reopen()
    await tab('searches')
    await type('lib-query', '回复速度')
    expect(all('lib-preview')).toHaveLength(0)
    expect(el('lib-price').textContent).not.toContain('不收费')
  }
  lists.databases = { databases: [one], executor: 'fp-local' }
  await press(el('lib-price-unread').querySelector('button'))
  await click('lib-preview')
  expect(all('lib-send')).toHaveLength(1)
  lists.databases = fail('internal', '读不到')
  answer = () => fail('conflict', '不行')
  lists.searches = { searches: [search({ state: 'prepared', asks: 1, request_id: 'r1' })], unread: [] }
  await tab('papers')
  await tab('searches')
  await reopen()
  await tab('searches')
  expect(all('lib-send')).toHaveLength(0)
})

test('要显示的内容缺了一处，只少这一条，写明是哪一条', async () => {
  const s = paper('s2'), c = claimed('c2'), p = quoted('p2', '二'), a = { ref: ref('alignment', 'a2'), content: { claims: [ref('claim', 'c1')], rows: [], conflicts: null } }
  const cases: [string, string, unknown, string][] = [
    ['sources', 'sources', { ...s, content: { ...s.content, relations: [null] } }, 's2'], ['sources', 'sources', { ...s, content: { ...s.content, doi: null } }, 's2'],
    ['sources', 'sources', { ...s, status: [{ ...correction, impact: null }] }, 's2'], ['sources', 'sources', { ...s, status: [{ ...correction, status: 'other' }] }, 's2'],
    ['sources', 'sources', { ...s, standing: { state: 'corrected', restored: false, places: [{ page: 1, paragraph: 1, cell: [0, 0, 0], state: 'corrected' }] } }, 's2'],
    ['passages', 'passages', { ...p, content: { ...p.content, loc: null } }, 'p2'], ['passages', 'passages', { ...p, content: { ...p.content, loc: { ...p.content.loc, table: {} } } }, 'p2'], ['passages', 'passages', { ...p, content: { ...p.content, source: { ...p.content.source, sha256: '' } } }, 'p2'],
    ['claims', 'claims', { ...c, content: { ...c.content, scope: null } }, 'c2'], ['claims', 'claims', { ...c, content: { ...c.content, constructs: [null] } }, 'c2'],
    ['claims', 'claims', { ...c, content: { ...c.content, passages: [{ ref: null, role: 'support' }] } }, 'c2'], ['claims', 'claims', { ...c, content: { ...c.content, relation: 'other' } }, 'c2'],
    ['alignments', 'objects', { ...a, content: { ...a.content, rows: [{ dimension: 'time', cells: [null] }] } }, 'a2'], ['alignments', 'objects', { ...a, content: { ...a.content, conflicts: [{ text: '矛盾', claims: null }] } }, 'a2'],
    ['searches', 'searches', search({ job: 'j2', record: { at: 'x', results: [null], not_obtained: null } as never }), 'j2'], ['databases', 'databases', { ...one, disciplines: [null] }, 'one']]
  const where: Record<string, string> = { sources: 'papers', passages: 'papers', databases: 'searches' }
  const good = structuredClone(lists)
  for (const [list, key, bad, id] of cases) {
    lists = { ...structuredClone(good), [list]: { [key]: [bad], works: { articles: 1, independent: 1 }, unread: [], executor: '' } }
    await reopen()
    await tab(where[list] ?? list)
    expect(el('lib-unread').textContent, JSON.stringify(bad)).toContain(id)
    if (list === 'sources') expect(el('lib-works').dataset.known).toBe('false')
  }
})

test('一页缺了内容时按读不到说明，不让整页消失', async () => {
  for (const bad of [null, {}, page(['一'], { paragraphs: [null] }), page(['一'], { text: 'other' }), page(['一'], {}, [null]), { ...page(['一']), pages: null }]) {
    other[pageAt(1)] = bad
    await reopen()
    await click('lib-read')
    expect(el('lib-page-unread').textContent, JSON.stringify(bad)).toContain('这一页没有读到')
  }
})

test('这次没有读到主张时，对齐表不能保存', async () => {
  lists.claims = { claims: [claimed('c1'), claimed('c2')], unread: [] }
  await show()
  await tab('alignments')
  await click('lib-align-new')
  await click('lib-align-c1')
  await click('lib-align-c2')
  for (const r of ['population', 'definition', 'time', 'design', 'statistic', 'proposition']) for (const c of ['c1', 'c2']) await type('lib-cell-state-' + r + '-' + c, 'unknown')
  expect(el('lib-align-save').disabled).toBe(false)
  lists.claims = fail('internal', '读不到')
  answer = () => lost
  await click('lib-align-save')
  answer = () => fail('conflict', '不行')
  lists.passages = fail('internal', '读不到')
  await press(button('用原请求再问一次'))
  await act(async () => { for (const f of alsoRead) await f(study) })
  expect(el('lib-align-old').textContent).toContain('现在不能保存')
  expect(el('lib-align-save').disabled).toBe(true)
})

test('书目读不到时表单还在，草稿留着，不能保存', async () => {
  await show()
  await click('lib-facts')
  await type('lib-title', '我的题名')
  answer = () => { lists.sources = { sources: [], works: null, unread: [{ id: 's1', code: 'internal', message: '记录损坏' }] }; return fail('stale', '已有新版本') }
  await click('lib-facts-save')
  expect(el<HTMLInputElement>('lib-title').value).toBe('我的题名')
  expect(el('lib-facts-save').disabled).toBe(true)
  expect(el('start-base-unread').textContent).toContain('你填的还留着')
})

test('核对过的导入收走，没有核对的留下，重开窗口后题名还在', async () => {
  localStorage.setItem('ariadne.import.library.reply/true', JSON.stringify({ v: { study, papers: [
    { name: 'a.pdf', bytes: 1, sha256: 'fa', kind: 'pdf', title: '甲', edition: 'other', part: 1, done: { ref: ref('source', 's7'), title: '甲', edition: 'other' } },
    { name: 'b.pdf', bytes: 1, sha256: 'fb', kind: 'pdf', title: '自己起的题名', edition: 'published', part: 0.5 }] } }))
  await show()
  expect(all('start-paper')).toHaveLength(2)
  expect(el('start-paper-done').textContent).toBe('已经在库里。')
  expect(el('start-paper-again').textContent).toContain('请重新选择这个文件')
  await click('lib-import-go')
  expect(el('lib-imported').textContent).toContain('1 篇已在资料库里')
  expect(all('start-paper')).toHaveLength(1)
  expect(el<HTMLInputElement>('start-paper-title').value).toBe('自己起的题名')
  expect(writes).toHaveLength(0)
})

// ---- What a form does not show, what may be cited anew, and decisions on a file.
const again = () => act(async () => { for (const f of alsoRead) await f(study) })
test('改写主张时，表单上没有的测量方式和概念引用照新版送出，不换回旧的', async () => {
  const concept = (version: number) => ref('construct', 'k', version)
  lists.passages = { passages: [quoted('p1', '一 0.42')], unread: [] }
  lists.claims = { claims: [claimed('c1', { measure: '旧量表', constructs: [concept(1), '拥有感'] })], unread: [] }
  await show()
  await tab('claims')
  await click('claim-edit')
  await type('claim-text', '我的说法')
  const number = { kind: 'coef', value: '0.42', unit: 'raw', interval: null, passage: ref('passage', 'p1'), value_span: [2, 6], interval_span: null, check: 'ok' }
  answer = () => {
    lists.claims = { claims: [claimed('c1', { measure: '新量表', measurable: 'yes', constructs: [concept(2), '拥有感'], statistics: [number] as never }, {}, 2)], unread: [] }
    return fail('stale', '已有新版本')
  }
  await click('claim-save')
  for (const now of ['新量表', '能测', '系数 0.42 · 取自 p1 v1']) expect(el('start-newer').textContent).toContain(now)
  await press(button('看过 v2 了，按我填的保存成下一版'))
  answer = () => claimed('c1', {}, {}, 3)
  await click('claim-save')
  expect(writes[1].body).toMatchObject({ base_version: 2, text: '我的说法', measure: '新量表', measurable: 'yes', constructs: [concept(2), '拥有感'] })
})

test('摘录这次没有读到时不能新引用，已经引用的照留；读到新版后引用新版', async () => {
  for (const [name, bad] of Object.entries(gone)) if (name !== 'unread') {
    localStorage.clear()
    writes = []
    lists.claims = { claims: [], unread: [] }
    lists.passages = { passages: [quoted('p1', '一'), quoted('p2', '二')], unread: [] }
    await reopen()
    await tab('claims')
    await click('claim-new')
    await type('claim-text', '我的说法')
    await type('claim-role-p1', 'support')
    lists.passages = bad
    await again()
    expect(el('claim-cite-old').textContent, name).toContain('现在不能新引用')
    expect(el('claim-role-p2').matches(':disabled'), name).toBe(true)
    expect(el<HTMLSelectElement>('claim-role-p1').value, name).toBe('support')
    lists.passages = { passages: [quoted('p1', '一'), { ...quoted('p2', '二'), ref: ref('passage', 'p2', 2) }], unread: [] }
    await press(el('claim-cite-old').querySelector('button'))
    await type('claim-role-p2', 'background')
    for (const [id, value] of [['claim-relation', 'theoretical'], ['claim-design', 'survey'], ['claim-strength', 'weak']]) await type(id, value)
    answer = () => lost
    await click('claim-save')
    expect(writes[0].body.passages, name).toEqual([{ ref: ref('passage', 'p1'), role: 'support' }, { ref: ref('passage', 'p2', 2), role: 'background' }])
  }
})

test('文献这次没有读到时不能新加版本关系；读到新版后关联新版', async () => {
  lists.sources = { sources: [paper('s1'), paper('s2')], works: null, unread: [] }
  await show()
  await press(all('lib-facts')[0])
  await type('lib-relation', 'corrects')
  await type('lib-related', 's2')
  expect(el('lib-relate').disabled).toBe(false)
  const list = lists.sources
  lists.sources = fail('internal', '读不到')
  await again()
  expect(el('lib-relate').disabled).toBe(true)
  await click('lib-relate')
  lists.sources = { ...list, sources: [paper('s1'), { ...paper('s2'), ref: ref('source', 's2', 2) }] }
  await again()
  await click('lib-relate')
  answer = () => lost
  await click('lib-facts-save')
  expect(writes[0].body.relations).toEqual([{ kind: 'corrects', source: ref('source', 's2', 2) }])
})

test('检索这次没有读到时，不能给它新存筛选；数据库没有读到时，不能新授权', async () => {
  const record = { at: '2026-12-01T00:00:00Z', results: [{ title: '一篇', doi: '', access: 'abstract', source: null }], not_obtained: [] }
  lists.searches = { searches: [search({ record: record as never, labels: ['仅摘要'] })], unread: [] }
  lists.databases = { databases: [{ ...one, allowed: [] }], executor: 'fp-local' }
  await show()
  await tab('searches')
  await type('lib-screen-0', 'include')
  await type('lib-screen-why-0', '相关')
  await type('lib-allow-hours', '1')
  expect(el('lib-screen-save').disabled).toBe(false)
  expect(el('lib-allow-save').disabled).toBe(false)
  const read = { ...lists }
  lists.searches = lists.databases = fail('internal', '读不到')
  await again()
  expect(el('lib-screen-save').disabled).toBe(true)
  expect(el('lib-screen-unread').textContent).toContain('现在不能保存筛选')
  expect(el<HTMLInputElement>('lib-screen-why-0').value).toBe('相关')
  expect(el('lib-allow-save').disabled).toBe(true)
  await click('lib-screen-save')
  await click('lib-allow-save')
  expect(writes).toEqual([])
  Object.assign(lists, read)
  await again()
  expect(el('lib-screen-save').disabled).toBe(false)
})

test('文献页导入时，决定之后改了题名或库里换了版本，都要重新问', async () => {
  const settled = (done: () => void) => vi.waitFor(async () => { await act(async () => undefined); done() }, { timeout: 5000 })
  answer = (path, body) => path === 'papers' ? { files: [{ name: 'x.txt', bytes: 3, sha256: 'f-s1', handle: 'h', kind: 'text' }], skipped: [] }
    : path === '/v1/library/uploads' ? { upload_id: 'u', received: [0], bytes: 3 } : path === '/v1/library/sources' ? { ref: ref('source', 's1', 3), content: body } : {}
  const brought = () => writes.filter(w => w.path === '/v1/library/sources')
  await show()
  await click('start-pick-papers')
  await click('lib-import-go')
  await settled(() => expect(all('start-paper-there')).toHaveLength(1))
  await press(button('用已有的'))
  expect(el('lib-import-go').disabled).toBe(false)
  await type('start-paper-title', '又改的题名')
  expect(el('lib-import-go').disabled).toBe(true)
  await press(button('用已有的'))
  // The same words in another version of the record.
  lists.sources = { sources: [{ ...paper('s1'), ref: ref('source', 's1', 2) }], works: { articles: 1, independent: 1 }, unread: [] }
  await click('lib-import-go')
  await settled(() => expect(el('start-paper-there').textContent).toContain('v2'))
  expect(button('用已有的')).toBeTruthy()
  expect(all('start-paper')).toHaveLength(1)
  await press(button('用已有的'))
  await click('lib-import-go')
  await settled(() => expect(all('start-paper')).toHaveLength(0))
  expect(brought()).toEqual([])
})

// ---- A reference names one version, whatever came after it.
const moved = <T extends { ref: Ref }>(x: T, version = 2): T => ({ ...x, ref: ref(x.ref.kind, x.ref.id, version) })

test('核过这一列只管核的时候看到的内容，换了任何一处都要再核；表号不替研究者填', async () => {
  other[pageAt(1)] = page(['短期 甲 10', '短期 乙 40 另 41'])
  await show()
  await read()
  await click('lib-paragraph-1')
  await click('lib-in-table')
  expect(el<HTMLInputElement>('lib-table-number').value).toBe('')
  await type('lib-row', '短期')
  await type('lib-col', '甲')
  await click('lib-col-sure')
  expect(el('lib-quote-save').disabled).toBe(true) // which table is still open
  await type('lib-table-number', '2')
  const sure = () => el<HTMLInputElement>('lib-col-sure').checked
  const changes: [string, () => Promise<unknown>][] = [['表号', async () => undefined], ['别的段落', () => click('lib-paragraph-2')], ['同一段别的数', () => type('lib-quote', '40')], ['同一段再一个数', () => type('lib-quote', '41')],
    ['列名', () => type('lib-col', '乙')], ['行名', () => type('lib-row', '短')], ['表号再改', () => type('lib-table-number', '3')]]
  for (const [name, change] of changes) {
    await change()
    expect(sure(), name).toBe(false)
    await click('lib-col-sure')
    expect(sure(), name).toBe(true)
  }
  await type('lib-col', '丙')
  await type('lib-col', '乙')
  expect(sure()).toBe(false) // the same words again were not looked at again
  await click('lib-col-sure')
  answer = () => quoted('p1', '41')
  other[at('passages', 'p1')] = { passages: [quoted('p1', '41')] }
  await click('lib-quote-save')
  expect(writes[0].body).toMatchObject({ column_confirmed: true, loc: { paragraph: 2, table: { table: 3, row_header: '短', col_header: '乙' } } })
  await click('lib-paragraph-2')
  await click('lib-in-table')
  expect(sure()).toBe(false)
  expect(el<HTMLInputElement>('lib-table-number').value).toBe('')
  await type('lib-table-number', '1')
  await click('lib-quote-save')
  expect(writes[1].body).toMatchObject({ column_confirmed: false, loc: { table: { table: 1 } } })
})

test('照原页抄录的文字改了，核过这一列也不算数', async () => {
  lists.sources = { sources: [paper('s1', { file: { sha256: 'x', kind: 'pdf' } })], works: { articles: 1, independent: 1 }, unread: [] }
  other[pageAt(1)] = page([], { text: 'none', paragraphs: null })
  other[pageAt(1, 'image')] = { png: 'AAAA' }
  await show()
  await read()
  await type('lib-corrected', '短期 10')
  await type('lib-quote', '10')
  await click('lib-in-table')
  await type('lib-table-number', '1')
  await click('lib-col-sure')
  await type('lib-corrected', '短期 10 长期 40')
  expect(el<HTMLInputElement>('lib-col-sure').checked).toBe(false)
})

test.each([['涨价', 3, 5], ['降价', 5, 3], ['免费改收费', 0, 4]])('费用变了要重新登记、重新确认：%s', async (_, asked, now) => {
  const query = { library: 'one', discipline: '心理学', query: '回复速度', filters: { 年份: '2020', 国家: '甲国' } }
  lists.databases = { databases: [{ ...one, price: now }], executor: 'fp-local' }
  lists.searches = { searches: [search({ state: 'prepared', asks: asked, request_id: 'r1', query })], unread: [] }
  await show()
  await tab('searches')
  for (const said of ['回复速度', '心理学', '年份', '2020', '国家', '甲国']) expect(el('lib-content').textContent).toContain(said)
  expect(all('lib-accept')).toHaveLength(0)
  const words = (n: number) => n ? '收费 ' + n : '不收费'
  expect(el('lib-price-moved').textContent).toContain('登记时' + words(asked) + '，现在' + words(now))
  answer = path => { if (path !== '/v1/library/searches') return {}; lists.searches = { searches: [search({ state: 'prepared', asks: now, request_id: 'r1', query })], unread: [] }; return fail('budget', '等待费用确认') }
  await click('lib-requote')
  expect(writes.map(w => [w.path, w.body])).toEqual([['/v1/library/searches', { request_id: 'r1', ...query, study }]])
  expect(el('lib-requoted').textContent).toContain('还没有送出')
  answer = () => ({})
  await click('lib-accept')
  expect(writes[1].body.body).toEqual({ job_id: 'job-1', amount: now })
  expect(writes[2].body).toEqual(writes[0].body)
})

test('正要确认时变了价，核心拒绝之后按新价再确认；外发记录损坏时不给确认，也不给续送', async () => {
  lists.databases = { databases: [one], executor: 'fp-local' }
  lists.searches = { searches: [search({ state: 'prepared', asks: 3, request_id: 'r1' })], unread: [] }
  await show()
  await tab('searches')
  answer = () => { lists.databases = { databases: [{ ...one, price: 9 }], executor: 'fp-local' }; return fail('conflict', '报价变了') }
  await click('lib-accept')
  expect(writes).toHaveLength(1)
  expect(el('lib-price-moved').textContent).toContain('现在收费 9')
  for (const asks of [9, null]) {
    lists.searches = { searches: [search({ state: 'prepared', asks, request_id: 'r1', problem: '外发记录缺失、损坏或与工作不符，无法核对这次检索', query: { library: 'one', discipline: '', query: '', filters: {} } })], unread: [] }
    await again()
    for (const id of ['lib-accept', 'lib-requote', 'lib-resend']) expect(all(id), id).toHaveLength(0)
    expect(el('lib-search-job-1').textContent).toContain('不能确认费用或接着送出')
  }
})

test('授权的答复丢了：按两次、重开窗口都是同一个请求，编号和到期时间不变；别的研究不受影响', async () => {
  lists.databases = { databases: [{ ...one, allowed: [] }], executor: 'fp-local' }
  other['/v1/policy/reply?synthetic=true'] = { schema: 'p', study: 'reply', synthetic: true, version: 4, grants: null, always_ask: null, channels: null }
  await show()
  await tab('searches')
  await type('lib-allow-hours', '24')
  answer = () => lost
  await act(async () => { el('lib-allow-save').click(); el('lib-allow-save').click() })
  await click('lib-allow-save')
  expect(writes).toHaveLength(1)
  await reopen()
  await tab('searches')
  expect(el<HTMLInputElement>('lib-allow-hours').value).toBe('24')
  expect(el('lib-allow-hours').matches(':disabled')).toBe(true)
  await click('lib-allow-save')
  expect(writes).toHaveLength(1)
  answer = () => { lists.databases = { databases: [one], executor: 'fp-local' }; return {} }
  await press(button('用原请求再问一次'))
  expect(writes).toHaveLength(2)
  expect(writes[1]).toEqual(writes[0])
  expect(all('lib-allow')).toHaveLength(0)
  expect(localStorage.getItem('ariadne.unanswered')).toBe('[]')
})

test('待答的授权、费用和了结，在清单里写明是什么，而且不会自己重发', async () => {
  const place = { use: 'new', target: 'x', form: '', study }
  localStorage.setItem('ariadne.unanswered', JSON.stringify([
    { id: 'a', method: 'CONFIRM', path: 'policy/reply', body: { base_version: 4, policy: { grants: [{ id: 'g', expires_at: '2026-12-02T00:00:00Z', object: { runless: { libraries: [{ id: 'one', disciplines: ['心理学'] }] } } }] } }, place },
    { id: 'b', method: 'CONFIRM', path: 'budget/confirm', body: { job_id: 'job-1', amount: 3 }, place },
    { id: 'c', method: 'POST', path: 'jobs/job-1/resolve', body: { provider_id: 'p-77', usage: 3, reason: '账单第 2 行' }, place }]))
  await act(async () => root.render(<Waiting read={async () => undefined} />))
  expect(writes).toHaveLength(0)
  const said = all('start-waiting-one').map(x => x.textContent)
  for (const [i, words] of [['允许检索文献库 · 研究 reply（合成样例）', '数据库 one', '学科 心理学'], ['确认检索的费用 · 研究 reply（合成样例）', '费用 3'], ['了结检索 · 研究 reply（合成样例）', '供应方的编号 p-77', '实际费用 3']].entries())
    for (const w of words) expect(said[i]).toContain(w)
})

test('确认费用和续送各丢一次答复，重开后都接得回来：一笔确认、同一个检索；送出后原来的草稿清掉', async () => {
  lists.databases = { databases: [one], executor: 'fp-local' }
  await show()
  await tab('searches')
  await type('lib-query', '回复速度')
  await click('lib-preview')
  answer = (_, body) => { lists.searches = { searches: [search({ state: 'prepared', asks: 3, request_id: String(body.request_id) })], unread: [] }; return fail('budget', '等待费用确认') }
  await click('lib-send')
  const first = writes[0].body
  const reached = async () => { await reopen(); await tab('searches') }
  await reached()
  expect(el('lib-twin').textContent).toContain('同样的检索已经登记过')
  expect(el('lib-preview').disabled).toBe(true)
  answer = () => lost
  await click('lib-accept')
  await reached()
  await click('lib-accept') // it is shut
  expect(writes).toHaveLength(2)
  lists.searches = { searches: [search({ state: 'prepared', asks: null, request_id: String(first.request_id) })], unread: [] }
  answer = () => lost
  await press(button('用原请求再问一次'))
  // The core has it confirmed already, so it only goes on.
  expect(writes[2].body).toEqual(first)
  await reached()
  expect(el<HTMLInputElement>('lib-query').value).toBe('回复速度')
  expect(el('lib-preview').disabled).toBe(true)
  expect(writes).toHaveLength(3)
  answer = () => { lists.searches = { searches: [search({ job: 'job-1' })], unread: [] }; return {} }
  await press(button('用原请求再问一次'))
  expect(writes[3].body).toEqual(first)
  expect(writes.filter(w => w.method === 'CONFIRM')).toHaveLength(1)
  expect(localStorage.getItem('ariadne.unanswered')).toBe('[]')
  expect(el<HTMLInputElement>('lib-query').value).toBe('')
})

test('续送的答复丢了、又在别处问到了，原来的草稿一样清掉', async () => {
  lists.databases = { databases: [one], executor: 'fp-local' }
  await show()
  await tab('searches')
  await type('lib-query', '回复速度')
  await click('lib-preview')
  answer = (_, body) => { lists.searches = { searches: [search({ state: 'prepared', request_id: String(body.request_id) })], unread: [] }; return fail('budget', '等待费用确认') }
  await click('lib-send')
  await reopen()
  await tab('searches')
  answer = () => lost
  await click('lib-resend')
  await act(async () => root.render(<Waiting read={async () => undefined} />))
  answer = () => ({})
  await press(button('用原请求再问一次'))
  expect(writes[2]).toEqual(writes[1])
  lists.searches = { searches: [search({})], unread: [] }
  await reopen()
  await tab('searches')
  expect(el<HTMLInputElement>('lib-query').value).toBe('')
})

test('确认之后还没续送就关了窗口，重开后接着送同一个请求', async () => {
  lists.databases = { databases: [one], executor: 'fp-local' }
  lists.searches = { searches: [search({ state: 'prepared', asks: null, request_id: 'r1' })], unread: [] }
  await show()
  await tab('searches')
  expect(el('lib-go-on').textContent).toContain('数据库现在的费用是收费 3')
  answer = () => ({})
  await click('lib-resend')
  expect(writes.map(w => [w.path, w.body.request_id])).toEqual([['/v1/library/searches', 'r1']])
})

test.each([['下落不明的', 'unverified', { exec: 'unverified', outcome: '' }, 'succeeded'], ['了结之后补来的', 'closed', { exec: 'exited', outcome: 'failed' }, 'failed']])('%s账单，答复丢了就锁住原来的编号和费用，只能照原样再问', async (_, state, over, outcome) => {
  lists.databases = { databases: [{ ...one, lookup: false }], executor: 'fp-local' }
  lists.searches = { searches: [search({ state: state as Search['state'], request_id: 'r1' })], unread: [] }
  other['/v1/jobs/job-1'] = { ...unknown, ...over }
  await show()
  await tab('searches')
  await click('lib-settle')
  if (state === 'unverified') await click('job-settle-bill')
  await type('job-settle-provider_id', 'p-77')
  await type('job-settle-usage', '3')
  await type('job-settle-reason', '账单第 2 行')
  answer = () => lost
  await click('job-settle-send')
  expect(writes[0].body.body).toMatchObject({ outcome, provider_id: 'p-77', usage: 3 })
  await reopen()
  await tab('searches') // it opens by itself
  expect(el<HTMLInputElement>('job-settle-usage').value).toBe('3')
  expect(el('job-settle-usage').matches(':disabled')).toBe(true)
  await click('job-settle-send')
  expect(writes).toHaveLength(1)
  answer = () => ({})
  await press(button('用原请求再问一次'))
  expect(writes[1]).toEqual(writes[0])
  expect(localStorage.getItem('ariadne.unanswered')).toBe('[]')
})

test('同编号的另一个研究的策略不拿来改；有版本遗失时也不发布，说明先去哪里办', async () => {
  lists.databases = { databases: [{ ...one, allowed: [] }], executor: 'fp-local' }
  const policy = { schema: 'p', study: 'reply', version: 4, grants: null, always_ask: null, channels: null }
  await show()
  await tab('searches')
  await type('lib-allow-hours', '24')
  for (const [now, words] of [[{ ...policy, synthetic: false }, '另一个研究'], [policy, '另一个研究'], [{ ...policy, synthetic: true, loss: { last: 4, missing: [3] } }, '版本遗失']] as const) {
    other['/v1/policy/reply?synthetic=true'] = now
    await click('lib-allow-save')
    expect(writes).toHaveLength(0)
    expect(el('lib-allow').textContent).toContain(words)
  }
})

test('策略里别的数字超出能精确表示的范围时不发布，说明是哪一项', async () => {
  lists.databases = { databases: [{ ...one, allowed: [] }], executor: 'fp-local' }
  other['/v1/policy/reply?synthetic=true'] = JSON.parse('{"schema":"p","study":"reply","synthetic":true,"version":4,"grants":[{"id":"g-old","limits":{"cost":9007199254740995}}],"always_ask":null,"channels":null}')
  await show()
  await tab('searches')
  await type('lib-allow-hours', '24')
  await click('lib-allow-save')
  expect(writes).toHaveLength(0)
  expect(el('lib-allow-inexact').textContent).toContain('授予 · g-old · 上限 · 费用')
})

test('记更正时，勾选过的摘录、更正版和文献本身换了版本或读不到，都逐项由研究者决定', async () => {
  lists.sources = { sources: [paper('s1'), paper('s2')], works: null, unread: [] }
  lists.passages = { passages: [quoted('p1', '原来的一句'), quoted('p2', '二')], unread: [] }
  other[at('passages', 'p1')] = { passages: [quoted('p1', '原来的一句')] }
  other[at('sources', 's1')] = { sources: [paper('s1')] }
  other[at('sources', 's2')] = { sources: [paper('s2')] }
  await show()
  await press(all('lib-status')[0])
  await type('lib-status-kind', 'corrected')
  await type('lib-status-reason', '更正通告')
  await type('lib-status-reach', 'passages')
  await click('lib-affected-p1')
  expect(el('lib-status-save').disabled).toBe(false)
  lists.passages = { passages: [moved(quoted('p1', '另一句话')), quoted('p2', '二')], unread: [] }
  await again()
  expect(el('lib-status-save').disabled).toBe(true)
  expect(el('lib-affected-moved-p1').textContent).toContain('p1 v1“原来的一句”，现在已有 v2“另一句话”')
  lists.passages = fail('internal', '读不到')
  await again()
  expect(el('lib-status-save').disabled).toBe(true)
  lists.passages = { passages: [moved(quoted('p1', '另一句话')), quoted('p2', '二')], unread: [] }
  await again()
  await press(button('改勾 v2'))
  expect(el('lib-status-save').disabled).toBe(false)
  // The paper itself moves on, whatever part of it is meant.
  await type('lib-status-reach', 'all')
  lists.sources = { sources: [moved(paper('s1', { title: '换过的题名' })), paper('s2')], works: null, unread: [] }
  await again()
  expect(el('lib-status-moved').textContent).toContain('《s1 文》v1 填的，现在已有 v2《换过的题名》')
  expect(el('lib-status-save').disabled).toBe(true)
  await press(button('看过 v2 了，照样记'))
  expect(el('lib-status-save').disabled).toBe(false)
  await type('lib-status-reach', 'by_diff')
  await type('lib-status-by', 's2')
  expect(el('lib-status-save').disabled).toBe(false)
  lists.sources = { sources: [moved(paper('s1')), moved(paper('s2', { title: '更正版改了' }))], works: null, unread: [] }
  await again()
  expect(el('lib-by-moved').textContent).toContain('《s2 文》v1，现在已有 v2《更正版改了》')
  expect(el('lib-status-save').disabled).toBe(true)
  await press(button('看过了，改选 v2'))
  answer = () => lost
  await click('lib-status-save')
  expect(writes[0].body.affected).toEqual({ by_diff: ref('source', 's2', 2) })
  expect(writes[0].body.target).toEqual(ref('source', 's1', 2))
})

test('比较写明是哪两版；其中一篇换了版本，结果仍归在原来的两版名下', async () => {
  lists.sources = { sources: [paper('s1'), paper('s2')], works: null, unread: [] }
  const url = (from: number, to: number) => '/v1/library/sources/s1/changes' + q + '&from=s2&from_version=' + from + '&version=' + to
  other[url(1, 1)] = { paragraphs: [{ old: null, new: { page: 1, paragraph: 1, text: '旧的差异' } }], cells: [] }
  other[at('sources', 's2')] = { sources: [paper('s2')] }
  other[at('sources', 's1')] = { sources: [paper('s1')] }
  await show()
  await press(document.querySelector('[data-testid="lib-paper-s1"] [data-testid="lib-changes"]'))
  await type('lib-compare-with', 's2')
  expect(el('lib-change').textContent).toContain('旧的差异')
  lists.sources = { sources: [moved(paper('s1')), moved(paper('s2', { title: '新的题名' }))], works: null, unread: [] }
  await again()
  expect(el('lib-compare-sides').textContent).toBe('那一版 s2 文 v1 这一版 s1 文 v1')
  other[url(2, 2)] = { paragraphs: [], cells: [] }
  await press(button('按现在的版本再比较'))
  expect(el('lib-compare-sides').textContent).toContain('新的题名 v2')
  expect(all('lib-change')).toHaveLength(0)
  expect(all('lib-compare-old')).toHaveLength(0)
})

test('复核和对齐表都显示当时引用的那一版，缺的写明是哪一版，不拿新版顶替', async () => {
  const cites = (version: number) => [{ ref: ref('passage', 'p1', version), role: 'support' as const }]
  lists.passages = { passages: [moved(quoted('p1', '新的说法'))], unread: [] }
  lists.claims = { claims: [claimed('c1', { text: '新的主张', passages: cites(2) }, {}, 2), claimed('c2')], unread: [] }
  other[at('claims', 'c1')] = { claims: [claimed('c1', { text: '旧的主张', status: 'adopted', passages: cites(1) })] }
  other[at('passages', 'p1')] = { passages: [quoted('p1', '旧的说法')] }
  lists.reviews = { reviews: [opened(1, ref('claim', 'c1'))], due: [due(ref('claim', 'c1'), [1])], unread: [] }
  const cell = { claim: ref('claim', 'c1'), text: '', state: 'different', passages: [ref('passage', 'p1')] }
  lists.alignments = { objects: [{ ref: ref('alignment', 'a1'), content: { claims: [ref('claim', 'c1'), ref('claim', 'c2')], conflicts: null, rows: [{ dimension: 'time', cells: [cell] }] } }], unread: [] }
  await show()
  await tab('reviews')
  expect(el('lib-review-c1').textContent).toContain('旧的主张')
  expect(el('lib-review-c1').querySelector('blockquote')!.textContent).toBe('旧的说法')
  await type('lib-review-state', 'kept')
  await click('lib-keep-0')
  await type('lib-review-reason', '还成立')
  answer = () => lost
  await click('lib-review-save')
  expect(writes[0].body).toMatchObject({ target: ref('claim', 'c1'), keep: { passages: [0], statistics: [] } })
  await tab('alignments')
  expect(el('lib-alignment-a1').textContent).toContain('旧的主张 v1，现在已有 v2')
  expect(el('lib-alignment-a1').querySelector('td')!.textContent).toContain('“旧的说法”（v1，现在已有 v2）')
  other[at('passages', 'p1')] = fail('not_found', '找不到')
  other[at('claims', 'c1')] = fail('internal', '记录损坏')
  await reopen()
  await tab('alignments')
  expect(el('lib-alignment-a1').textContent).toContain('没有读到的主张 c1 v1')
  expect(el('lib-alignment-a1').textContent).toContain('依据没有读到（p1 v1）')
  expect(el('lib-alignment-a1').textContent).not.toMatch(/新的说法|新的主张/)
})

test('原来是扫描件、后来换成文字的文献，旧引用照样读旧的那份和它的原页图', async () => {
  const scan = paper('s1', { file: { sha256: 'scan', kind: 'pdf' }, title: '扫描件' })
  lists.sources = { sources: [moved(paper('s1', { file: { sha256: 'words', kind: 'text' }, title: '文字版' }))], works: { articles: 1, independent: 1 }, unread: [] }
  lists.passages = { passages: [quoted('p1', '一句', { loc: { page: 1, paragraph: 1, table: null, figure: null } })], unread: [] }
  lists.claims = { claims: [claimed('c1')], unread: [] }
  other[at('sources', 's1')] = { sources: [scan] }
  other[pageAt(1)] = page([], { text: 'none', paragraphs: null })
  other[pageAt(1, 'image')] = { png: 'AAAA' }
  await show()
  await tab('claims')
  await press(button('看原页'))
  expect(document.querySelector('img')!.getAttribute('src')).toBe('data:image/png;base64,AAAA')
  expect(el('lib-page-older').textContent).toBe('这是 v1，现在已有 v2')
  expect(document.querySelector('.bar b')!.textContent).toBe('扫描件')
  // The new file has pages of its own, and the old sentence is on none of them.
  other[pageAt(1, 'text', 's1', 2)] = page(['一句'])
  await click('lib-shut')
  await read()
  expect(all('lib-passage-p1')).toHaveLength(0)
  expect(el('lib-page-others').textContent).toContain('1 条')
})

test('对齐表里的主张换了版本：逐格保留原来的依据，新版不再引用的由研究者逐条决定；不知道的格子也留着依据', async () => {
  const dims = ['population', 'definition', 'time', 'design', 'statistic', 'proposition'], both = ['p1', 'p2'].map(id => ({ ref: ref('passage', id), role: 'support' as const }))
  lists.passages = { passages: [quoted('p1', '一'), quoted('p2', '二'), quoted('p3', '三')], unread: [] }
  other[at('claims', 'c1')] = { claims: [claimed('c1', { passages: both })] }
  lists.claims = { claims: [claimed('c1', { passages: [both[0], { ref: ref('passage', 'p3'), role: 'support' }] }, {}, 2), claimed('c2')], unread: [] }
  const cell = (id: string, state: string, passages: string[]) => ({ claim: ref('claim', id), text: '写过', state, passages: passages.map(p => ref('passage', p)) })
  lists.alignments = { objects: [{ ref: ref('alignment', 'a1'), content: { claims: [ref('claim', 'c1'), ref('claim', 'c2')], conflicts: [{ text: '方向相反', claims: [ref('claim', 'c1'), ref('claim', 'c2')] }],
    rows: dims.map(dimension => ({ dimension, cells: [cell('c1', dimension === 'time' ? 'different' : 'unknown', dimension === 'time' ? ['p1', 'p2'] : ['p1']), cell('c2', 'unknown', ['p1'])] })) } }], unread: [] }
  await show()
  await tab('alignments')
  await click('lib-align-edit')
  expect(el('lib-align-moved').textContent).toContain('新增的依据 “三”')
  expect(el('lib-align-moved').textContent).toContain('不再引用 “二”')
  expect(el('lib-align-moved').textContent).toContain('矛盾也提到它')
  expect(el('lib-align-save').disabled).toBe(true) // nothing else is in the way
  await press(button('看过 v2 了，按它对齐'))
  expect(el('lib-cell-stray-time-c1').textContent).toContain('“二”')
  expect(el('lib-align-save').disabled).toBe(true)
  await press([...el('lib-cell-stray-time-c1').querySelectorAll('button')].at(-1))
  await type('lib-cell-text-design-c2', '改过的字')
  answer = () => lost
  await click('lib-align-save')
  const sent = writes[0].body as { claims: Ref[]; rows: { cells: { claim: Ref; text: string; passages: Ref[] }[] }[]; conflicts: { claims: Ref[] }[] }
  expect(sent.claims).toEqual([ref('claim', 'c1', 2), ref('claim', 'c2')])
  expect(sent.conflicts[0].claims).toEqual(sent.claims)
  expect(sent.rows[3].cells[1]).toEqual({ claim: ref('claim', 'c2'), text: '改过的字', state: 'unknown', passages: [ref('passage', 'p1')] })
  expect(sent.rows.map(r => r.cells.map(c => c.passages.map(p => p.id)))).toEqual(dims.map(() => [['p1'], ['p1']]))
})

test('对齐的依据换了版本，改用新版也要研究者点头', async () => {
  const dims = ['population', 'definition', 'time', 'design', 'statistic', 'proposition']
  lists.passages = { passages: [moved(quoted('p1', '新的一句'))], unread: [] }
  other[at('passages', 'p1')] = { passages: [quoted('p1', '旧的一句')] }
  other[at('claims', 'c1')] = { claims: [claimed('c1')] }
  const two = { passages: [{ ref: ref('passage', 'p1', 2), role: 'support' as const }] }
  lists.claims = { claims: [claimed('c1', two, {}, 2), claimed('c2')], unread: [] }
  lists.alignments = { objects: [{ ref: ref('alignment', 'a1'), content: { claims: [ref('claim', 'c1'), ref('claim', 'c2')], conflicts: null,
    rows: dims.map(dimension => ({ dimension, cells: ['c1', 'c2'].map(c => ({ claim: ref('claim', c), text: '', state: 'unknown', passages: c === 'c1' && dimension === 'time' ? [ref('passage', 'p1')] : [] })) })) } }], unread: [] }
  await show()
  await tab('alignments')
  await click('lib-align-edit')
  await press(button('看过 v2 了，按它对齐'))
  expect(el('lib-align-save').disabled).toBe(true)
  expect(el('lib-cell-stray-time-c1').textContent).toContain('旧的一句')
  await press(button('改用 v2'))
  answer = () => lost
  await click('lib-align-save')
  expect((writes[0].body.rows as { cells: { passages: Ref[] }[] }[])[2].cells[0].passages).toEqual([ref('passage', 'p1', 2)])
})

test('统计量跟着印着它的那一版摘录：换了版本要重新选，没有读到摘录时不能新加；能选的由核心给出', async () => {
  const figures = (value: string) => ({ numbers: [{ value, span: [0, 3], percent: false }], intervals: [{ values: ['0.2', '0.6'], span: [4, 13], percent: false }, { values: ['20%', '60%'], span: [4, 13], percent: true }] })
  other[numbersOf('p1')] = figures('0.4')
  other[numbersOf('p1', 2)] = figures('0.5')
  lists.passages = { passages: [quoted('p1', '0.4，0.2 至 0.6')], unread: [] }
  await show()
  await tab('claims')
  await fill('甲')
  await type('claim-role-p1', 'support')
  await type('claim-number', numberAt('p1', [0, 3]))
  expect([...el('claim-number-range').querySelectorAll('option')].map(o => o.textContent)).toEqual(['没有区间', '0.2 至 0.6'])
  await type('claim-number-kind', 'coef')
  await type('claim-number-range', '[4,13]')
  await click('claim-number-add')
  lists.passages = fail('internal', '读不到')
  await again()
  expect(all('claim-number')).toHaveLength(0)
  expect(el('claim-number-away').textContent).toContain('p1 v1')
  lists.passages = { passages: [moved(quoted('p1', '0.5，0.2 至 0.6'))], unread: [] }
  await again()
  await press(button('把 v1 换成 v2'))
  expect(el('claim-number-loose').textContent).toContain('取自 p1 v1')
  expect(el('claim-save').disabled).toBe(true)
  await type('claim-number', numberAt('p1', [0, 3], 2))
  await type('claim-number-kind', 'coef')
  await click('claim-number-add')
  expect(el('claim-save').disabled).toBe(true)
  await press(el('claim-numbers').querySelector('p button'))
  answer = () => lost
  await click('claim-save')
  expect(writes[0].body.statistics).toMatchObject([{ value: '0.5', passage: ref('passage', 'p1', 2) }])
})

test('统计量不会因为改了依据的作用就悄悄不见；核心给不出能选的数时说明', async () => {
  other[numbersOf('p1')] = { numbers: [{ value: '0.4', span: [0, 3], percent: false }], intervals: [] }
  lists.passages = { passages: [quoted('p1', '0.4'), quoted('p2', '0.7')], unread: [] }
  other[numbersOf('p2')] = fail('internal', '记录损坏')
  await show()
  await tab('claims')
  await fill('甲')
  await type('claim-role-p1', 'support')
  await type('claim-number', numberAt('p1', [0, 3]))
  await type('claim-number-kind', 'coef')
  await click('claim-number-add')
  await type('claim-role-p1', 'background')
  expect(el('claim-number-loose').textContent).toContain('没有把那条摘录当作支持依据')
  expect(el('claim-save').disabled).toBe(true)
  await type('claim-role-p2', 'support')
  expect(el('claim-number-unread').textContent).toContain('p2 v1 里有哪些数，核心没有给出 · 记录损坏')
})

test('只恢复了一部分的文献说清哪里恢复、哪里没有；只作背景或反对的受影响主张也提醒', async () => {
  const spot = (paragraph: number, state: string) => ({ source: 's1', file: {}, page: 1, paragraph, cell: [0, 0, 0], state, versions: [1] })
  const lines = [{ ...correction, status: 'retracted', impact: { ...correction.impact, claims: [{ claim: ref('claim', 'c1'), state: 'unchanged', hint: true }] } }, { ...correction, seq: 2, status: 'active' }]
  const put = (standing: unknown) => { lists.sources = { sources: [{ ...paper('s1', {}, lines), standing: standing as Condition }], works: { articles: 1, independent: 1 }, unread: [] } }
  lists.claims = { claims: [claimed('c1')], unread: [] }
  put({ state: 'retracted', restored: true, places: [spot(1, 'active'), spot(2, 'retracted')] })
  await show()
  expect(el('lib-standing').textContent).toBe('有撤稿记录，只恢复了一部分')
  expect(el('lib-places').textContent).toContain('第 1 页第 1 段 已恢复；第 1 页第 2 段 已撤稿')
  expect(all('lib-hint')[0].textContent).toContain('c1 说 v1 的背景或反对依据受影响')
  expect(all('lib-status-line')[0].textContent).toContain('另有 1 条主张只在背景或反对依据里用到它')
  put({ state: 'active', restored: true, places: [spot(1, 'active'), spot(2, 'active')] })
  await again()
  expect(el('lib-standing').textContent).toBe('已恢复有效')
})

test('复核时能保留哪些由核心说；引文、表格位置和现在能不能用分开说；办结后列出保留了什么', async () => {
  const number = (value: string, id: string) => ({ kind: 'coef', value, unit: 'raw', interval: null, passage: ref('passage', id), value_span: [0, 3], interval_span: null, check: 'ok' })
  const target = ref('claim', 'c1'), claim = claimed('c1', { status: 'adopted', passages: ['p1', 'p2'].map(id => ({ ref: ref('passage', id), role: 'support' as const })), statistics: [number('0.1', 'p1'), number('0.2', 'p2')] as never })
  const table = { table: 1, row: 1, col: 1, row_header: '行', col_header: '列' }
  lists.passages = { passages: [quoted('p1', '0.1', { table_check: 'unverifiable', loc: { page: 1, paragraph: 1, table, figure: null } }, ['table_unverified', 'passage_affected']), quoted('p2', '0.2')], unread: [] }
  lists.claims = { claims: [claim], unread: [] }
  const no = { ok: false, reasons: ['passage_affected'] }
  lists.reviews = { reviews: [opened(1, target)], due: [{ target, settles: [1], passages: [no, fine], statistics: [no, fine], with: [0, 1], problem: '' }], unread: [] }
  await show()
  await tab('reviews')
  const card = el('lib-passage-p1')
  expect(['lib-check', 'lib-table-check', 'lib-usable'].map(id => card.querySelector('[data-testid=' + id + ']')!.textContent)).toEqual(['引文与原文相符', '表格位置未核', '现在不能作依据 · 段落受更正或撤稿影响'])
  await type('lib-review-state', 'kept')
  expect(el('lib-keep-0').disabled).toBe(true)
  expect(el('lib-review-c1').textContent).toContain('现在不能保留 · 段落受更正或撤稿影响')
  expect(el('lib-keep-number-1').disabled).toBe(true) // it stands with its passage
  await click('lib-keep-1')
  await click('lib-keep-number-1')
  await type('lib-review-reason', '第二句没有变')
  answer = () => {
    lists.reviews = { reviews: [opened(1, target), { seq: 2, kind: 'settled', target, state: 'kept', settles: [1], keep: { passages: [1], statistics: [1] }, reason: '第二句没有变', at: '2026-12-01T00:00:00Z' }], due: [], unread: [] }
    return {}
  }
  await click('lib-review-save')
  expect(writes[0].body.keep).toEqual({ passages: [1], statistics: [1] })
  expect(el('lib-settled-2').textContent).toContain('保留了 “0.2”、系数 0.2')
  expect(el('lib-settled-2').textContent).toContain('没有保留 “0.1”、系数 0.1')
})

test('核心没有说清能保留什么时不能办理；勾选之后又不能保留的要先取消', async () => {
  const target = ref('claim', 'c1')
  lists.passages = { passages: [quoted('p1', '一')], unread: [] }
  lists.claims = { claims: [claimed('c1', { status: 'adopted' })], unread: [] }
  lists.reviews = { reviews: [opened(1, target)], due: [due(target, [1])], unread: [] }
  await show()
  await tab('reviews')
  await type('lib-review-state', 'kept')
  await click('lib-keep-0')
  await type('lib-review-reason', '还成立')
  expect(el('lib-review-save').disabled).toBe(false)
  lists.reviews = { ...lists.reviews, due: [due(target, [1], 1, { passages: [{ ok: false, reasons: ['source_retracted'] }] })] }
  await again()
  expect(el('lib-review-lapsed').textContent).toContain('先取消勾选')
  expect(el('lib-review-save').disabled).toBe(true)
  for (const bad of [undefined, null, [], [{ ...due(target, [1]), passages: null }], [{ ...due(target, [1]), passages: null, statistics: null, with: null, problem: '记录损坏' }]]) {
    lists.reviews = { ...lists.reviews, due: bad }
    await again()
    expect(el('lib-review-untold').textContent, JSON.stringify(bad)).toContain('不能办理')
    for (const state of ['revised', 'kept']) {
      await type('lib-review-state', state)
      expect(el('lib-review-save').disabled, state).toBe(true)
    }
  }
})

test('编号叫 new、constructor 或 __proto__ 的对象照常使用，不和新写的草稿混在一起', async () => {
  const ids = ['new', 'constructor', '__proto__']
  const work = Object.fromEntries([...ids, 's1'].map((id, i) => [id, i % 2 ? '__proto__' : 'constructor']))
  lists.sources = { sources: [...ids, 's1'].map(id => paper(id)), works: { articles: 4, independent: 2, work }, unread: [] }
  lists.claims = { claims: ids.map(id => claimed(id)), unread: [] }
  await show()
  expect(all('lib-works')[0].textContent).toContain('new 文 ＝ __proto__ 文')
  for (const id of ids) await press(el('lib-paper-' + id).querySelector('[data-testid="lib-facts"]'))
  expect(all('lib-facts-form')).toHaveLength(3)
  await tab('claims')
  for (const id of ids) {
    await press(all('claim-' + id).find(x => x.tagName === 'SECTION')!.querySelector('[data-testid="claim-edit"]'))
    await type('claim-text', '改写 ' + id)
    await press(button('收起，草稿留着'))
  }
  await press([...document.querySelectorAll('button')].find(b => b.textContent!.includes('写一条主张')))
  expect(el<HTMLTextAreaElement>('claim-text').value).toBe('')
  await type('claim-text', '新写的')
  for (const [id, value] of [['claim-relation', 'theoretical'], ['claim-design', 'survey'], ['claim-strength', 'weak']]) await type(id, value)
  answer = () => lost
  await click('claim-save')
  expect(writes[0].body).toMatchObject({ base_version: 0, text: '新写的' })
  expect(ids).not.toContain(writes[0].body.id)
})

test('已有筛选时可以把最后一条决定也撤回；没有改动和从没决定过时不能保存', async () => {
  const record = { at: '2026-12-01T00:00:00Z', results: [{ title: '一篇', doi: '', access: 'abstract', source: null }], not_obtained: [] }
  const put = (screening: unknown) => { lists.searches = { searches: [search({ record: record as never, labels: ['仅摘要'], screening: screening as never })], unread: [] } }
  put({ ref: ref('screening', 'job-1'), content: [{ result: 0, decision: 'include', reason: '相关' }] })
  await show()
  await tab('searches')
  expect(el('lib-screen-save').disabled).toBe(true)
  await type('lib-screen-0', '')
  expect(el('lib-screen-save').disabled).toBe(false)
  answer = () => { put(null); return {} }
  await click('lib-screen-save')
  expect(writes[0].body).toMatchObject({ base_version: 1, results: [] })
  expect(el('lib-screen-save').disabled).toBe(true)
})

test('数据库从没有变有、又变没有，页面照常切换', async () => {
  lists.databases = fail('internal', '读不到')
  await show()
  await tab('searches')
  expect(all('lib-ask')).toHaveLength(0)
  for (const [databases, shown] of [[[], 0], [[one], 1], [[], 0], [[one], 1]] as const) {
    lists.databases = { databases, executor: 'fp-local' }
    await again()
    expect(all('lib-query')).toHaveLength(shown)
    expect(all('lib-ask')).toHaveLength(1)
  }
})

// A confirmation of 3 that nobody answered, seen from the search or from the list.
const agreed = async (over: Partial<Search> = {}) => {
  lists.databases = { databases: [one], executor: 'fp-local' }
  lists.searches = { searches: [search({ state: 'prepared', asks: 3, request_id: 'r1', ...over })], unread: [] }
  await show()
  await tab('searches')
  answer = () => lost
  await click('lib-accept')
  expect(writes.map(w => w.path)).toEqual(['/v1/budget/confirm'])
}
const elsewhere = () => act(async () => root.render(<Waiting read={async () => undefined} />))
const kept = () => JSON.parse(localStorage.getItem('ariadne.unanswered') ?? '[]') as { path: string }[]
const enter = { '检索里': async () => { await reopen(); await tab('searches') }, '待答清单里': elsewhere }
test.each(Object.entries(enter))('确认费用没有答复，费用后来变了：在%s再问，不送出旧的确认，也不送出检索', async (_, reach) => {
  await agreed()
  lists.databases = { databases: [{ ...one, price: 7 }], executor: 'fp-local' }
  await reach()
  await press(button('用原请求再问一次'))
  expect(writes).toHaveLength(1)
  expect(text()).toContain('你当时确认的是 3，登记的是 3，现在是 7')
  expect(kept()).toEqual([])
  expect(Object.keys(localStorage).filter(k => k.includes('accept'))).toEqual([])
  await enter['检索里']()
  expect(el('lib-price-moved').textContent).toContain('现在收费 7')
})
test.each(Object.entries(enter))('确认费用没有答复，登记的费用后来变了：在%s再问也不送', async (_, reach) => {
  await agreed()
  lists.searches = { searches: [search({ state: 'prepared', asks: 7, request_id: 'r1' })], unread: [] }
  await reach()
  await press(button('用原请求再问一次'))
  expect(writes).toHaveLength(1)
  expect(text()).toContain('登记的是 7')
  expect(kept()).toEqual([])
})
const broken = { problem: '外发记录损坏', query: { library: '', discipline: '', query: '', filters: {} } }
test.each(Object.entries(enter).flatMap(([where, reach]) => [['记录损坏', { searches: [search({ state: 'prepared', asks: 3, request_id: 'r1', ...broken })], unread: [] }], ['检索不在了', { searches: [], unread: [] }], ['记录有问题而检索式还在', { searches: [search({ state: 'prepared', asks: 3, request_id: 'r1', problem: '外发记录与工作不符' })], unread: [] }], ['检索读不到', fail('internal', '读不到')],
  ['没有检索式', { searches: [search({ state: 'prepared', asks: 3, request_id: 'r1', query: { ...broken.query, library: 'one', discipline: '心理学' } })], unread: [] }]]
  .map(([what, now]) => [where, what, reach, now] as [string, string, () => Promise<unknown>, Record<string, unknown>])))('确认费用没有答复，在%s再问时%s：什么都不送，这一笔照样留着', async (_, what, reach, now) => {
  await agreed()
  await reach()
  lists.searches = now
  await press(button('用原请求再问一次'))
  expect(writes).toHaveLength(1)
  expect(kept().map(k => k.path)).toEqual(['budget/confirm'])
  if (what === '检索不在了') await elsewhere() // no search on the page can tell of it
  expect(text()).toMatch(/没有(送出|重送)/)
  // Read again and whole, it goes on as it was.
  lists.searches = { searches: [search({ state: 'prepared', asks: 3, request_id: 'r1' })], unread: [] }
  answer = () => ({})
  await press(button('用原请求再问一次'))
  expect(writes[1]).toEqual(writes[0])
})
test.each(Object.entries(enter))('确认其实已经生效：在%s再问，不再确认一次', async (where, reach) => {
  await agreed()
  await reach()
  lists.searches = { searches: [search({ state: 'prepared', asks: null, request_id: 'r1' })], unread: [] }
  answer = () => ({})
  await press(button('用原请求再问一次'))
  expect(writes.filter(w => w.method === 'CONFIRM')).toHaveLength(1)
  expect(writes.slice(1).map(w => [w.path, w.body])).toEqual(where === '检索里' ? [['/v1/library/searches', { request_id: 'r1', library: 'one', discipline: '心理学', query: '回复速度', filters: {}, study }]] : [])
  expect(kept()).toEqual([])
})
test('确认之后或单独接着送时，登记的内容已经读不完整，就不送', async () => {
  await agreed()
  await enter['检索里']()
  answer = () => { lists.searches = { searches: [search({ state: 'prepared', asks: null, request_id: 'r1', ...broken })], unread: [] }; return {} }
  await press(button('用原请求再问一次'))
  expect(writes.map(w => w.path)).toEqual(['/v1/budget/confirm', '/v1/budget/confirm'])
  expect(text()).toContain('没有送出')
  lists.searches = { searches: [search({ state: 'prepared', asks: null, request_id: 'r1' })], unread: [] }
  await again()
  lists.searches = { searches: [search({ state: 'prepared', asks: null, request_id: 'r1', ...broken })], unread: [] }
  await click('lib-resend')
  expect(writes).toHaveLength(2)
})
test.each(Object.entries(enter))('续送没有答复，登记的内容后来读不完整：在%s再问也不送', async (_, reach) => {
  lists.databases = { databases: [one], executor: 'fp-local' }
  lists.searches = { searches: [search({ state: 'prepared', asks: null, request_id: 'r1' })], unread: [] }
  await show()
  await tab('searches')
  answer = () => lost
  await click('lib-resend')
  await reach()
  lists.searches = { searches: [search({ state: 'prepared', asks: null, request_id: 'r1', ...broken })], unread: [] }
  await press(button('用原请求再问一次'))
  expect(writes).toHaveLength(1)
  expect(kept()).toHaveLength(1)
})
test('待答清单写明确认的是哪一条检索式', async () => {
  await agreed()
  await elsewhere()
  expect(el('start-waiting-one').textContent).toContain('检索式 回复速度')
})

test.each([['一次就答复', false], ['答复丢了再问', true]])('续送等答复的时候写的新检索留着：%s', async (_, twice) => {
  lists.databases = { databases: [one], executor: 'fp-local' }
  await show()
  await tab('searches')
  await type('lib-query', '回复速度')
  await click('lib-preview')
  answer = (_, body) => { lists.searches = { searches: [search({ state: 'prepared', asks: null, request_id: String(body.request_id) })], unread: [] }; return fail('budget', '等待费用确认') }
  await click('lib-send')
  let reply!: (x: unknown) => void
  const wait = () => new Promise(done => { reply = done })
  answer = wait
  await click('lib-resend')
  if (twice) {
    await act(async () => reply(lost))
    await press(button('用原请求再问一次'))
  }
  await type('lib-query', '另一条')
  await act(async () => { lists.searches = { searches: [search({})], unread: [] }; reply({}) })
  expect(el<HTMLInputElement>('lib-query').value).toBe('另一条')
  await reopen()
  await tab('searches')
  expect(el<HTMLInputElement>('lib-query').value).toBe('另一条')
})

test('按账单核实费用，答复丢了就锁住，重开后原样再问，只了结一次；别家的编号不收', async () => {
  lists.databases = { databases: [one], executor: 'fp-local' }
  lists.searches = { searches: [search({ state: 'unsettled', request_id: 'r1' })], unread: [] }
  other['/v1/jobs/job-1'] = { ...unknown, exec: 'exited', outcome: 'succeeded', accepted: 'p-77' }
  await show()
  await tab('searches')
  await click('lib-settle')
  await type('job-settle-provider_id', 'p-78')
  await type('job-settle-usage', '3')
  await type('job-settle-reason', '账单第 2 行')
  expect(el('job-settle-send').disabled).toBe(true)
  expect(text()).toContain('核心记下的编号是 p-77')
  await type('job-settle-provider_id', 'p-77')
  answer = () => lost
  await click('job-settle-send')
  expect(writes[0]).toMatchObject({ method: 'POST', path: '/v1/jobs/job-1/resolve', body: { body: { outcome: 'succeeded', provider_id: 'p-77', usage: 3, confirm_usage: true, reason: '账单第 2 行', accept_risk: false } } })
  expect(kept()).toHaveLength(1)
  await reopen()
  await tab('searches')
  for (const [id, value] of [['provider_id', 'p-77'], ['usage', '3'], ['reason', '账单第 2 行']]) {
    expect(el<HTMLInputElement>('job-settle-' + id).value).toBe(value)
    expect(el('job-settle-' + id).matches(':disabled')).toBe(true)
  }
  await click('job-settle-send')
  expect(writes).toHaveLength(1)
  answer = () => { lists.searches = { searches: [search({})], unread: [] }; return {} }
  await press(button('用原请求再问一次'))
  expect(writes[1]).toEqual(writes[0])
  expect(writes).toHaveLength(2)
  expect(kept()).toEqual([])
})

test.each(['all', 'passages', 'by_diff'])('记更正时写明看的是哪一版：%s', async reach => {
  lists.sources = { sources: [moved(paper('s1'), 3), paper('s2')], works: null, unread: [] }
  lists.passages = { passages: [quoted('p1', '一')], unread: [] }
  await show()
  await press(all('lib-status')[0])
  await type('lib-status-kind', 'corrected')
  await type('lib-status-reason', '更正通告')
  await type('lib-status-reach', reach)
  if (reach === 'passages') await click('lib-affected-p1')
  if (reach === 'by_diff') await type('lib-status-by', 's2')
  answer = () => fail('stale', '已经有新的一版')
  await click('lib-status-save')
  expect(writes[0].body.target).toEqual(ref('source', 's1', 3))
})

const twice = () => {
  lists.passages = { passages: [moved(quoted('p1', '新的 0.5'))], unread: [] }
  other[at('passages', 'p1')] = { passages: [quoted('p1', '旧的 0.4')] }
  other[numbersOf('p1', 2)] = { numbers: [{ value: '0.5', span: [3, 6], percent: false }], intervals: [] }
  const number = (value: string, version: number) => ({ kind: 'coef' as const, value, unit: 'raw', interval: null, passage: ref('passage', 'p1', version), value_span: [3, 6], interval_span: null, check: 'ok' })
  lists.claims = { claims: [claimed('c1', { passages: [{ ref: ref('passage', 'p1'), role: 'support' }, { ref: ref('passage', 'p1', 2), role: 'support' }], statistics: [number('0.4', 1), number('0.5', 2)] as never })], unread: [] }
}
const citedBy = (body: Record<string, unknown>) => (body.passages as { ref: Ref; role: string }[]).map(p => p.ref.version + ' ' + p.role)
test('同一条摘录的两版一起被引用时，改一版不动另一版', async () => {
  twice()
  await show()
  await tab('claims')
  await click('claim-edit')
  expect(el<HTMLSelectElement>('claim-old-role-p1-1').value).toBe('support')
  expect(el<HTMLSelectElement>('claim-role-p1').value).toBe('support')
  expect(button('把 v1 换成 v2')).toBeUndefined() // it is cited already
  await type('claim-role-p1', 'background')
  expect(el<HTMLSelectElement>('claim-old-role-p1-1').value).toBe('support')
  expect(all('claim-number-loose')).toHaveLength(1)
  await type('claim-role-p1', 'support')
  await type('claim-old-role-p1-1', 'background')
  expect(el<HTMLSelectElement>('claim-role-p1').value).toBe('support')
  await press(button('不再引用 v1'))
  expect(el<HTMLSelectElement>('claim-role-p1').value).toBe('support')
  await reopen()
  await tab('claims')
  await click('claim-edit')
  expect(all('claim-cite-gone')).toHaveLength(0)
  expect(el('claim-number-loose').textContent).toContain('取自 p1 v1')
  await press(el('claim-numbers').querySelector('p button'))
  answer = () => lost
  await click('claim-save')
  expect(citedBy(writes[0].body)).toEqual(['2 support'])
  expect((writes[0].body.statistics as { value: string }[]).map(s => s.value)).toEqual(['0.5'])
})
test('不引用新版时，旧版和它的统计量照旧', async () => {
  twice()
  await show()
  await tab('claims')
  await click('claim-edit')
  await type('claim-role-p1', '')
  expect(el<HTMLSelectElement>('claim-old-role-p1-1').value).toBe('support')
  expect(el('claim-number-loose').textContent).toContain('取自 p1 v2')
  await press(el('claim-numbers').querySelectorAll('p button')[1])
  answer = () => lost
  await click('claim-save')
  expect(citedBy(writes[0].body)).toEqual(['1 support'])
  expect((writes[0].body.statistics as { value: string }[]).map(s => s.value)).toEqual(['0.4'])
})
test('另外引用新版时，旧版还在；说明要换掉哪一版才换', async () => {
  twice()
  lists.claims = { claims: [claimed('c1')], unread: [] }
  await show()
  await tab('claims')
  await click('claim-edit')
  await type('claim-role-p1', 'against')
  answer = () => fail('bad_request', '无效的字段')
  await click('claim-save')
  expect(citedBy(writes[0].body)).toEqual(['1 support', '2 against'])
  await type('claim-role-p1', '')
  await press(button('把 v1 换成 v2'))
  await click('claim-save')
  expect(citedBy(writes[1].body)).toEqual(['2 support'])
})

test.each([['换了版本', async () => { lists.passages = { passages: [moved(quoted('p1', '0.4，0.2 至 0.6'))], unread: [] }; await again(); await press(button('把 v1 换成 v2')) }],
  ['不再是支持依据', () => type('claim-role-p1', 'background')], ['核心不再给出它', async () => { other[numbersOf('p1')] = { numbers: [], intervals: [] }; await again() }],
  ['没有读到', async () => { lists.passages = fail('internal', '读不到'); await again() }]])('选好还没加上的数，摘录%s之后不会变成别的数，要重新选', async (_, change) => {
  const figures = (value: string, range: string[]) => ({ numbers: [{ value, span: [0, 3], percent: false }, { value: '9', span: [20, 21], percent: false }], intervals: [{ values: range, span: [4, 13], percent: false }] })
  other[numbersOf('p1')] = figures('0.4', ['0.2', '0.6'])
  other[numbersOf('p1', 2)] = figures('0.5', ['0.1', '0.9'])
  other[at('passages', 'p1')] = { passages: [quoted('p1', '0.4，0.2 至 0.6')] }
  lists.passages = { passages: [quoted('p1', '0.4，0.2 至 0.6'), quoted('p2', '0.7')], unread: [] }
  other[numbersOf('p2')] = { numbers: [{ value: '0.7', span: [0, 3], percent: false }], intervals: [] }
  await show()
  await tab('claims')
  await fill('甲')
  await type('claim-role-p1', 'support')
  await type('claim-role-p2', 'support')
  await type('claim-number', numberAt('p1', [0, 3]))
  await type('claim-number-kind', 'coef')
  await type('claim-number-range', '[4,13]')
  expect(el('claim-number-add').disabled).toBe(false)
  await change()
  for (const id of ['claim-number', 'claim-number-kind']) for (const node of all(id)) expect((node as HTMLSelectElement).value).toBe('')
  for (const node of all('claim-number-add')) expect((node as HTMLButtonElement).disabled).toBe(true)
  expect(all('claim-number-range')).toHaveLength(0)
})
test('两版摘录里位置相同的数分开列，加上的就是选的那一个', async () => {
  twice()
  other[numbersOf('p1')] = { numbers: [{ value: '0.4', span: [3, 6], percent: false }], intervals: [] }
  lists.passages = { passages: [moved(quoted('p1', '新的 0.5')), quoted('p1', '旧的 0.4')], unread: [] }
  await show()
  await tab('claims')
  await click('claim-edit')
  expect([...el('claim-number').querySelectorAll('option')].map(o => o.textContent)).toEqual(['不加', '0.4 · 取自 p1 v1 · 旧的 0.4', '0.5 · 取自 p1 v2 · 新的 0.5'])
  await type('claim-number', numberAt('p1', [3, 6]))
  await type('claim-number-kind', 'corr')
  await click('claim-number-add')
  answer = () => lost
  await click('claim-save')
  expect((writes[0].body.statistics as { value: string; passage: Ref }[]).at(-1)).toMatchObject({ value: '0.4', passage: ref('passage', 'p1') })
})

const dims = ['population', 'definition', 'time', 'design', 'statistic', 'proposition']
test.each([['说得出不同的格子', 'different'], ['选了不知道的格子', 'unknown']])('对齐表引用的旧版摘录还没显示出来就不能保存：%s', async (_, state) => {
  let reply!: (x: unknown) => void
  lists.passages = { passages: [moved(quoted('p1', '新的一句'))], unread: [] }
  other[at('passages', 'p1')] = new Promise(done => { reply = done })
  lists.claims = { claims: [claimed('c1'), claimed('c2')], unread: [] }
  lists.alignments = { objects: [{ ref: ref('alignment', 'a1'), content: { claims: [ref('claim', 'c1'), ref('claim', 'c2')], conflicts: null,
    rows: dims.map(dimension => ({ dimension, cells: ['c1', 'c2'].map(c => ({ claim: ref('claim', c), text: '', state: c === 'c1' && dimension === 'time' ? state : 'unknown', passages: c === 'c1' && dimension === 'time' ? [ref('passage', 'p1')] : [] })) })) } }], unread: [] }
  await show()
  await tab('alignments')
  await click('lib-align-edit')
  const cite = () => el<HTMLInputElement>('lib-cell-cite-time-c1')
  expect(el('lib-align-save').disabled).toBe(true)
  expect(el('lib-align-waits').textContent).toContain('p1 v1')
  expect(all('lib-align-lost')).toHaveLength(0)
  expect(text()).not.toContain('没有与原文相符的依据')
  expect(cite().checked).toBe(true)
  await act(async () => reply(fail('internal', '记录损坏')))
  expect(el('lib-align-save').disabled).toBe(true)
  expect(all('lib-align-waits')).toHaveLength(0)
  expect(el('lib-align-lost').textContent).toContain('p1 v1')
  expect(text()).not.toContain('没有与原文相符的依据')
  expect(cite().checked).toBe(true)
  other[at('passages', 'p1')] = { passages: [quoted('p1', '旧的一句')] }
  await press([...el('lib-align-lost').querySelectorAll('button')].at(-1))
  expect(cite().closest('label')!.textContent).toBe('“旧的一句”（v1，现在已有 v2）')
  expect(el('lib-align-save').disabled).toBe(false)
  answer = () => fail('bad_request', '无效的字段')
  await click('lib-align-save')
  const sent = (i: number) => (writes[i].body.rows as { cells: { state: string; passages: Ref[] }[] }[])[2].cells[0]
  expect(sent(0)).toMatchObject({ state, passages: [ref('passage', 'p1')] })
  // Without being read it can still be taken out.
  other[at('passages', 'p1')] = fail('internal', '记录损坏')
  await again()
  expect(el('lib-align-save').disabled).toBe(true)
  await press(cite())
  await type('lib-cell-state-time-c1', 'unknown')
  await click('lib-align-save')
  expect(sent(1)).toMatchObject({ state: 'unknown', passages: [] })
})

test('复核时引用的那一版摘录还没显示出来，不能勾选也不能办结', async () => {
  let reply!: (x: unknown) => void
  const target = ref('claim', 'c1')
  lists.passages = { passages: [quoted('p2', '二')], unread: [] }
  other[at('passages', 'p1')] = new Promise(done => { reply = done })
  const number = { kind: 'coef', value: '0.1', unit: 'raw', interval: null, passage: ref('passage', 'p1'), value_span: [0, 3], interval_span: null, check: 'ok' }
  lists.claims = { claims: [claimed('c1', { status: 'adopted', passages: ['p1', 'p2'].map(id => ({ ref: ref('passage', id), role: 'support' as const })), statistics: [number] as never })], unread: [] }
  lists.reviews = { reviews: [opened(1, target)], due: [due(target, [1], 2, { statistics: [fine], with: [0] })], unread: [] }
  await show()
  await tab('reviews')
  await type('lib-review-state', 'kept')
  await type('lib-review-reason', '还成立')
  await click('lib-keep-1')
  const shut = () => { for (const id of ['lib-keep-0', 'lib-keep-number-0', 'lib-review-save']) expect(el(id).disabled, id).toBe(true) }
  shut()
  expect(el('lib-review-waits').textContent).toContain('p1 v1')
  expect(all('lib-review-lost')).toHaveLength(0)
  await act(async () => reply(fail('internal', '记录损坏')))
  shut()
  expect(all('lib-review-waits')).toHaveLength(0)
  expect(el('lib-review-lost').textContent).toContain('p1 v1')
  await type('lib-review-state', 'revised')
  expect(el('lib-review-save').disabled).toBe(true)
  await type('lib-review-state', 'kept')
  other[at('passages', 'p1')] = { passages: [quoted('p1', '0.1')] }
  await press([...el('lib-review-lost').querySelectorAll('button')].at(-1))
  await click('lib-keep-0')
  await click('lib-keep-number-0')
  // What was ticked stays when it cannot be read any more, and is not sent.
  other[at('passages', 'p1')] = fail('internal', '记录损坏')
  await again()
  expect(el<HTMLInputElement>('lib-keep-0').checked).toBe(true)
  expect(el('lib-review-save').disabled).toBe(true)
  expect(all('lib-review-lapsed')).toHaveLength(0)
  other[at('passages', 'p1')] = { passages: [quoted('p1', '0.1')] }
  await again()
  answer = () => lost
  await click('lib-review-save')
  expect(writes[0].body.keep).toEqual({ passages: [0, 1], statistics: [0] })
})

test('支持依据和背景依据一起受影响时两样都说；同页同段的两份文件分得出是哪一版', async () => {
  const hit = (id: string, state: string, hint: boolean) => ({ claim: ref('claim', id), state, hint })
  const place = (version: number, state: string) => ({ source: 's1', file: { sha256: 'f' + version, kind: 'text' }, page: 1, paragraph: 2, cell: [0, 0, 0], state, versions: [version] })
  const line = { ...correction, impact: { ...correction.impact, claims: [hit('c1', 'needs_review', true), hit('c2', 'partly_affected', true), hit('c3', 'unchanged', true), hit('c4', 'needs_review', false)] } }
  lists.claims = { claims: ['c1', 'c2', 'c3', 'c4'].map(id => claimed(id)), unread: [] }
  const papers = (places: unknown) => { lists.sources = { sources: [{ ...moved(paper('s1', {}, [line])), standing: { state: 'retracted', restored: true, places } }], works: { articles: 1, independent: 1 }, unread: [] } }
  papers([place(1, 'active'), place(2, 'retracted')])
  await show()
  expect(el('lib-status-line').textContent).toContain('影响到 1 条摘录、3 条主张的支持依据')
  const said = all('lib-hint').map(x => x.textContent)
  expect(said).toHaveLength(3)
  for (const i of [0, 1]) expect(said[i]).toContain('背景或反对依据也受影响，复核时请一并再看')
  expect(said[2]).toContain('背景或反对依据受影响，不用复核')
  expect(el('lib-places').textContent).toContain('v1 的原文 第 1 页第 2 段 已恢复；v2 的原文 第 1 页第 2 段 已撤稿')
  papers([place(2, 'retracted')])
  await again()
  expect(all('lib-places').map(x => x.textContent).join()).not.toContain('v2 的原文')
})

// ---- What goes on without an answer, and what is typed meanwhile.
const waits = (over: Partial<Search> = {}) => ({ searches: [search({ state: 'prepared', request_id: 'r1', ...over })], unread: [] })
async function resent() {
  lists.databases = { databases: [one], executor: 'fp-local' }
  lists.searches = waits({ agreed: 3 })
  await show()
  await tab('searches')
  answer = () => lost
  await click('lib-resend')
  expect(writes.map(w => w.path)).toEqual(['/v1/library/searches'])
}
const absent: [string, Record<string, unknown>][] = [['清单是空的', { searches: [], unread: [] }], ['只有别的检索', { searches: [search({ job: 'job-2', state: 'prepared', request_id: 'r2' })], unread: [] }],
  ['同一笔换了请求', waits({ request_id: 'r2' })], ['同一笔内容不同', waits({ query: { library: 'one', discipline: '心理学', query: '别的', filters: {} } })], ['完成的内容不同', { searches: [search({ query: { library: 'one', discipline: '心理学', query: '别的', filters: {} } })], unread: [] }]]
test.each(Object.entries(enter).flatMap(([where, reach]) => absent.map(([what, now]) => [where, what, reach, now] as const)))('续送没有答复，在%s再问时%s：不送，照样等着；找到原来那一笔再送', async (_, what, reach, now) => {
  await resent()
  await reach()
  lists.searches = now
  await press(button('用原请求再问一次'))
  expect(writes).toHaveLength(1)
  expect(kept().map(k => k.path)).toEqual(['library/searches'])
  if (!what.startsWith('同一笔')) await elsewhere() // no search on the page can tell of it
  expect(text()).toContain('所以没有送出')
  lists.searches = waits({ agreed: 3 })
  answer = () => ({})
  await press(button('用原请求再问一次'))
  expect(writes[1]).toEqual(writes[0])
})
test.each(Object.entries(enter))('续送其实已经完成：在%s再问，直接取回结果，不再送', async (_, reach) => {
  await resent()
  await reach()
  lists.searches = { searches: [search({ record: { library: 'one', discipline: '心理学', query: '回复速度', filters: {}, at: '2026-12-01T00:00:00Z', results: [], not_obtained: [], usage: {}, provider_request_id: 'p' }, empty: '没有找到' })], unread: [] }
  await press(button('用原请求再问一次'))
  expect(writes).toHaveLength(1)
  expect(kept()).toEqual([])
  await enter['检索里']()
  expect(el('lib-search-state').textContent).toBe('已完成')
  expect(el('lib-nothing').textContent).toContain('没有找到')
})

test('确认过、还没送出的检索写明这一点，不再要求确认；费用变了或确认读不到时不照送', async () => {
  lists.databases = { databases: [one], executor: 'fp-local' }
  lists.searches = waits({ agreed: 3 })
  await show()
  await tab('searches')
  expect(el('lib-search-state').textContent).toBe('已确认，还没送出')
  expect(el('lib-agreed').textContent).toContain('已经确认过这次费用收费 3')
  expect(all('lib-accept')).toHaveLength(0)
  lists.databases = { databases: [{ ...one, price: 5 }], executor: 'fp-local' }
  await again()
  expect(el('lib-price-moved').textContent).toContain('你确认时收费 3，现在收费 5')
  expect(all('lib-accept').length + all('lib-resend').length).toBe(0)
  lists.searches = waits({ agreed: null, problem: '费用的确认记录损坏或无法读取，不知道是否已经同意' })
  await again()
  for (const id of ['lib-accept', 'lib-requote', 'lib-resend']) expect(all(id), id).toHaveLength(0)
  lists.databases = { databases: [one], executor: 'fp-local' }
  lists.searches = waits({ agreed: 3 })
  await again()
  answer = () => ({})
  await click('lib-resend')
  expect(writes.map(w => [w.path, w.body.request_id])).toEqual([['/v1/library/searches', 'r1']])
})
test.each(Object.entries(enter))('确认已经生效、检索还没送出：在%s再问，不再确认一次', async (where, reach) => {
  await agreed()
  await reach()
  lists.searches = waits({ agreed: 3 })
  answer = () => ({})
  await press(button('用原请求再问一次'))
  expect(writes.map(w => w.path)).toEqual(where === '检索里' ? ['/v1/budget/confirm', '/v1/library/searches'] : ['/v1/budget/confirm'])
  expect(kept()).toEqual([])
})

// late holds one reading back until the test lets it go.
const late = (put: (x: unknown) => void) => { let go!: (x: unknown) => void; put(new Promise(done => { go = done })); return (x: unknown) => act(async () => go(x)) }
const ends: [string, () => unknown, boolean][] = [['成功', () => ({}), false], ['答复丢了再问', () => lost, true]]
test.each(ends)('授权之前先读策略，读的时候改了时限：%s，改过的留着，送出的是按下时的', async (_, first, twice) => {
  lists.databases = { databases: [{ ...one, allowed: [] }], executor: 'fp-local' }
  const policy = { schema: 'p', study: 'reply', synthetic: true, version: 4, grants: null, always_ask: null, channels: null }
  const go = late(x => { other['/v1/policy/reply?synthetic=true'] = x })
  await show()
  await tab('searches')
  await type('lib-allow-hours', '24')
  answer = first
  await click('lib-allow-save')
  await type('lib-allow-hours', '8')
  await go(policy)
  const hours = (Date.parse((writes[0].body as any).body.policy.grants[0].expires_at) - Date.now()) / 3600_000
  expect(hours).toBeGreaterThan(23)
  if (twice) {
    await reopen()
    await tab('searches')
    expect(el<HTMLInputElement>('lib-allow-hours').value).toBe('24') // of the request
    answer = () => ({})
    await press(button('用原请求再问一次'))
    expect(writes[1]).toEqual(writes[0])
  }
  expect(el<HTMLInputElement>('lib-allow-hours').value).toBe('8')
  await reopen()
  await tab('searches')
  expect(el<HTMLInputElement>('lib-allow-hours').value).toBe('8')
})
test('已确认的金额读不懂时，不当成确认过，也不当成没有确认', async () => {
  for (const agreed of [undefined, -1, 1.5, '3']) {
    lists.databases = { databases: [one], executor: 'fp-local' }
    lists.searches = waits({ asks: 3, agreed: agreed as number })
    await reopen()
    await tab('searches')
    for (const id of ['lib-accept', 'lib-resend', 'lib-requote']) expect(all(id), agreed + ' ' + id).toHaveLength(0)
  }
  lists.searches = waits({ asks: 3 })
  await reopen()
  await tab('searches')
  expect(all('lib-accept')).toHaveLength(1)
})
test.each(['单独续送', '确认之后续送'].flatMap(how => ends.map(([what, first, twice]) => [how, what, first, twice] as const)))('%s之前先读登记，读的时候写的新检索留着：%s', async (how, _, first, twice) => {
  const confirms = how !== '单独续送'
  lists.databases = { databases: [one], executor: 'fp-local' }
  await show()
  await tab('searches')
  await type('lib-query', '回复速度')
  await click('lib-preview')
  let id = ''
  answer = (_, body) => { id = String(body.request_id); lists.searches = waits({ asks: confirms ? 3 : null, agreed: confirms ? null : 3, request_id: id }); return fail('budget', '等待费用确认') }
  await click('lib-send')
  // After an agreement the page reads the list, and then what is registered is read.
  let release!: (x: unknown) => void, reads = 0
  const now = waits({ agreed: 3, request_id: id }), held = new Promise(done => { release = done })
  const put = (get: () => unknown) => Object.defineProperty(lists, 'searches', { configurable: true, get, set: x => put(() => x) })
  put(() => ++reads === (confirms ? 2 : 1) ? held : confirms && !writes[1] ? waits({ asks: 3, request_id: id }) : now)
  answer = path => path.endsWith('confirm') ? {} : first()
  await click(confirms ? 'lib-accept' : 'lib-resend')
  expect(writes.filter(w => w.path.endsWith('searches'))).toHaveLength(1)
  await type('lib-query', '另一条')
  await act(async () => release(now))
  put(() => now)
  expect(writes.filter(w => w.path.endsWith('searches'))).toHaveLength(2)
  if (twice) {
    await reopen()
    await tab('searches')
    expect(el<HTMLInputElement>('lib-query').value).toBe('另一条')
    answer = () => ({})
    await press(button('用原请求再问一次'))
  }
  expect(writes.at(-1)!.body).toMatchObject({ request_id: id, query: '回复速度' })
  expect(kept()).toEqual([])
  expect(el<HTMLInputElement>('lib-query').value).toBe('另一条')
  await reopen()
  await tab('searches')
  expect(el<HTMLInputElement>('lib-query').value).toBe('另一条')
})

// ---- Nobody takes over a sentence that they could not see.
const cites = (...list: [string, number][]) => list.map(([id, version]) => ({ ref: ref('passage', id, version), role: 'support' as const }))
test('引用的那一版摘录还没显示出来，不能采纳：在读、读不到和不是同一份分开说；显示之后才能采纳', async () => {
  lists.passages = { passages: [quoted('p2', '二'), moved(quoted('p1', '新的一句'))], unread: [] }
  lists.claims = { claims: [claimed('c1', { passages: cites(['p1', 1], ['p2', 1]) })], unread: [] }
  const go = late(x => { other[at('passages', 'p1')] = x })
  await show()
  await tab('claims')
  await click('claim-adopt')
  await type('claim-reason', '读过原文')
  expect(el('claim-adopt-save').disabled).toBe(true)
  expect(el('claim-adopt-waits').textContent).toContain('p1 v1')
  expect(all('claim-adopt-lost')).toHaveLength(0)
  await go(fail('damaged', '记录损坏'))
  expect(all('claim-adopt-waits')).toHaveLength(0)
  expect(el('claim-adopt-lost').textContent).toContain('没有读到 p1 v1，所以不能采纳')
  expect(el('lib-cite-unread').textContent).toContain('记录损坏')
  expect(el('claim-adopt-save').disabled).toBe(true)
  other[at('passages', 'p1')] = { passages: [{ ...quoted('p1', '被改过'), ref: { ...ref('passage', 'p1'), sha256: 'another' } }] }
  await press([...el('claim-adopt-lost').querySelectorAll('button')].at(-1))
  expect(el('lib-cite-unread').textContent).toContain('不是当时引用的那一份')
  expect(el('claim-adopt-save').disabled).toBe(true)
  await click('claim-adopt-save')
  expect(writes).toHaveLength(0)
  other[at('passages', 'p1')] = { passages: [quoted('p1', '旧的一句')] }
  await press([...el('claim-adopt-lost').querySelectorAll('button')].at(-1))
  expect(el('claim-c1').querySelector('details')!.open).toBe(true)
  expect(el('lib-passage-p1').textContent).toContain('旧的一句')
  expect(el<HTMLInputElement>('claim-reason').value).toBe('读过原文')
  answer = () => lost
  await click('claim-adopt-save')
  expect(writes[0].body).toMatchObject({ base_version: 1, reason: '读过原文' })
})
test('主张出了新版：新版引用的摘录没有显示出来，不能说看过，也不能采纳', async () => {
  lists.passages = { passages: [quoted('p1', '一')], unread: [] }
  lists.claims = { claims: [claimed('c1')], unread: [] }
  await show()
  await tab('claims')
  await click('claim-adopt')
  await type('claim-reason', '读过原文')
  other[at('passages', 'p2')] = fail('damaged', '记录损坏')
  lists.claims = { claims: [claimed('c1', { passages: cites(['p2', 1]) }, {}, 2)], unread: [] }
  await again()
  const agree = () => button('看过 v2 了，按我填的保存成下一版')!
  expect(agree().disabled).toBe(true)
  expect(el('claim-adopt-lost').textContent).toContain('p2 v1')
  other[at('passages', 'p2')] = { passages: [quoted('p2', '二')] }
  await again()
  expect(agree().disabled).toBe(false)
  await press(agree())
  expect(el('claim-adopt-save').disabled).toBe(false)
})

test('已经引用而与原文不符的摘录写明版本和作用，可以移除，不能新引用；它的统计量要去掉才能保存', async () => {
  const bad = { check: 'quote_mismatch' as const }, number = { kind: 'coef', value: '0.4', unit: 'raw', interval: null, passage: ref('passage', 'p1'), value_span: [3, 6], interval_span: null, check: 'ok' }
  other[numbersOf('p1')] = { numbers: [{ value: '0.4', span: [3, 6], percent: false }], intervals: [] }
  other[numbersOf('p1', 2)] = { numbers: [], intervals: [] }
  other[at('passages', 'p1', 2)] = { passages: [moved(quoted('p1', '新的 0.4'))] }
  lists.passages = { passages: [quoted('p1', '旧的 0.4', bad), quoted('p3', '别的', bad)], unread: [] }
  lists.claims = { claims: [claimed('c1', { passages: [{ ref: ref('passage', 'p1'), role: 'support' }, { ref: ref('passage', 'p1', 2), role: 'against' }], statistics: [number] as never }, { missing: ['quote_mismatch'] })], unread: [] }
  await show()
  await tab('claims')
  await click('claim-edit')
  expect(el('claim-cite-bad').textContent).toContain('你引用了它的 v1（支持）')
  for (const id of ['claim-role-p1', 'claim-role-p3', 'claim-number']) expect(all(id), id).toHaveLength(0)
  await press(el('claim-cite-bad').querySelector('button'))
  expect(all('claim-cite-bad')).toHaveLength(0)
  expect(el('claim-number-loose').textContent).toContain('取自 p1 v1')
  expect(el('claim-save').disabled).toBe(true)
  await press(el('claim-numbers').querySelector('p button'))
  answer = () => lost
  await click('claim-save')
  expect(writes[0].body).toMatchObject({ passages: [{ ref: ref('passage', 'p1', 2), role: 'against' }], statistics: [] })
})

// ---- Numbers that look the same are told apart wherever one is chosen or listed.
const said = (more: Record<string, unknown>) => ({ kind: 'coef', value: '5', unit: 'raw', interval: null, passage: ref('passage', 'p1'), value_span: [0, 1], interval_span: null, check: 'ok', ...more })
const alikes: [string, ReturnType<typeof said>[], string[]][] = [
  ['同一句里重复的数', [said({}), said({ value_span: [4, 5] })], ['系数 5 · 取自 p1 v1 第 1 至 1 字', '系数 5 · 取自 p1 v1 第 5 至 5 字']],
  ['同值不同单位', [said({}), said({ unit: 'percent', value_span: [4, 5] })], ['系数 5 · 取自 p1 v1', '系数 5% · 取自 p1 v1']],
  ['同值不同区间', [said({ interval: ['1', '9'], interval_span: [8, 11] }), said({ interval: ['2', '8'], interval_span: [12, 15] })], ['系数 5 [1, 9] · 取自 p1 v1', '系数 5 [2, 8] · 取自 p1 v1']],
  ['区间也同值', [said({ interval: ['1', '9'], interval_span: [8, 11] }), said({ interval: ['1', '9'], interval_span: [12, 15] })], ['系数 5 [1, 9] · 取自 p1 v1 第 1 至 1 字，区间在第 9 至 11 字', '系数 5 [1, 9] · 取自 p1 v1 第 1 至 1 字，区间在第 13 至 15 字']],
  ['同值取自不同摘录', [said({}), said({ passage: ref('passage', 'p2') })], ['系数 5 · 取自 p1 v1', '系数 5 · 取自 p2 v1']]]
test.each(alikes)('看起来一样的统计量，在主张、草稿、复核和办结记录里都分得开：%s', async (_, list, names) => {
  const target = ref('claim', 'c1'), passages = cites(['p1', 1], ['p2', 1])
  for (const id of ['p1', 'p2']) other[numbersOf(id)] = { numbers: [], intervals: [] }
  lists.passages = { passages: [quoted('p1', '一'), quoted('p2', '二')], unread: [] }
  lists.claims = { claims: [claimed('c1', { status: 'adopted', passages, statistics: list as never })], unread: [] }
  lists.reviews = { reviews: [opened(1, target)], due: [due(target, [1], 2, { statistics: [fine, fine], with: list.map(s => s.passage.id === 'p1' ? 0 : 1) })], unread: [] }
  await show()
  await tab('claims')
  expect(all('claim-statistic').map(x => x.textContent!.replace(' 与原文相符', ''))).toEqual(names)
  await click('claim-edit')
  expect([...el('claim-numbers').querySelectorAll('p')].map(x => x.textContent!.replace(' 去掉', ''))).toEqual(names)
  await tab('reviews')
  const chosen = async () => {
    await type('lib-review-state', 'kept')
    for (const id of ['lib-keep-0', 'lib-keep-1']) if (!el<HTMLInputElement>(id).checked) await click(id)
    expect([0, 1].map(i => el('lib-keep-number-' + i).getAttribute('aria-label'))).toEqual(names.map(n => '保留统计量 ' + n))
    expect([0, 1].map(i => el('lib-keep-number-' + i).closest('p')!.textContent)).toEqual(names)
  }
  await chosen()
  await click('lib-keep-number-1')
  await type('lib-review-reason', '第二个没有变')
  await reopen()
  await tab('reviews')
  await chosen()
  expect([0, 1].map(i => el<HTMLInputElement>('lib-keep-number-' + i).checked)).toEqual([false, true])
  answer = () => {
    lists.reviews = { reviews: [opened(1, target), { seq: 2, kind: 'settled', target, state: 'kept', settles: [1], keep: { passages: [0, 1], statistics: [1] }, reason: '第二个没有变', at: '2026-12-01T00:00:00Z' }], due: [], unread: [] }
    return {}
  }
  await click('lib-review-save')
  expect(writes[0].body.keep).toEqual({ passages: [0, 1], statistics: [1] })
  expect(el('lib-settled-2').textContent).toContain('保留了 “一”、“二”、' + names[1] + '没有保留 ' + names[0])
})
test('别人的新版和我填的数只差位置时，两边都写明位置', async () => {
  other[numbersOf('p1')] = { numbers: [], intervals: [] }
  lists.passages = { passages: [quoted('p1', '一')], unread: [] }
  lists.claims = { claims: [claimed('c1', { statistics: [said({})] as never })], unread: [] }
  await show()
  await tab('claims')
  await click('claim-edit')
  await type('claim-text', '我的说法')
  expect(el('claim-numbers').textContent).toContain('系数 5 · 取自 p1 v1 去掉')
  lists.claims = { claims: [claimed('c1', { statistics: [said({ value_span: [4, 5] })] as never }, {}, 2)], unread: [] }
  await again()
  expect(el('start-newer').textContent).toContain('系数 5 · 取自 p1 v1 第 5 至 5 字')
  expect(el('claim-numbers').textContent).toContain('系数 5 · 取自 p1 v1 第 1 至 1 字')
})
test('原句里可选的数看起来一样时分得开，加上的就是选的那一个，重开后还是它', async () => {
  other[numbersOf('p1')] = { numbers: [{ value: '5', span: [0, 1], percent: false }, { value: '5', span: [4, 5], percent: false }, { value: '5', span: [6, 7], percent: true }], intervals: [{ values: ['1', '9'], span: [8, 11], percent: false }, { values: ['1', '9'], span: [12, 15], percent: false }] }
  other[numbersOf('p2')] = { numbers: [{ value: '5', span: [0, 1], percent: false }], intervals: [] }
  lists.passages = { passages: [quoted('p1', '一'), quoted('p2', '二')], unread: [] }
  await show()
  await tab('claims')
  await fill('甲')
  for (const id of ['p1', 'p2']) await type('claim-role-' + id, 'support')
  const options = (id: string) => [...el(id).querySelectorAll('option')].slice(1).map(o => o.textContent)
  expect(options('claim-number')).toEqual(['5 · 取自 p1 v1 第 1 至 1 字 · 一', '5 · 取自 p1 v1 第 5 至 5 字 · 一', '5% · 取自 p1 v1 · 一', '5 · 取自 p2 v1 · 二'])
  await type('claim-number', numberAt('p1', [4, 5]))
  expect(options('claim-number-range')).toEqual(['1 至 9 · 第 9 至 11 字', '1 至 9 · 第 13 至 15 字'])
  await type('claim-number-range', '[12,15]')
  await type('claim-number-kind', 'coef')
  await click('claim-number-add')
  await type('claim-number', numberAt('p1', [0, 1]))
  await type('claim-number-range', '[12,15]')
  await type('claim-number-kind', 'coef')
  await click('claim-number-add')
  await reopen()
  await tab('claims')
  await click('claim-new')
  const added = () => [...el('claim-numbers').querySelectorAll('p')].map(x => x.textContent!.replace(' 去掉', ''))
  expect(added()).toEqual(['系数 5 [1, 9] · 取自 p1 v1 第 5 至 5 字', '系数 5 [1, 9] · 取自 p1 v1 第 1 至 1 字'])
  await press(el('claim-numbers').querySelectorAll('p button')[1])
  expect(added()).toEqual(['系数 5 [1, 9] · 取自 p1 v1'])
  answer = () => lost
  await click('claim-save')
  expect(writes[0].body.statistics).toEqual([{ kind: 'coef', value: '5', unit: 'raw', interval: ['1', '9'], passage: ref('passage', 'p1'), value_span: [4, 5], interval_span: [12, 15] }])
})
