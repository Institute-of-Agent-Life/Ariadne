// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { chunkSize, type Directed, type Listed, type Obj, type Picked, type Ref, type Start, type StudyId, type Thought, type Unlisted } from '../src/research'
import { App } from '../src/renderer/App'
import { grow, rooted } from '../src/renderer/treeGraph'
import { tree as runs } from './fixtures'
import { studyKey, type Tree } from '../src/api'

const real = { id: 'reply', synthetic: false }, practice = { id: 'reply', synthetic: true }
const ref = (study: StudyId, kind: string, id: string, version = 1): Ref => ({ study, kind, id, version, sha256: kind + version })
const q = (s: StudyId) => '?study=' + s.id + '&synthetic=' + s.synthetic
const begun = (study: StudyId, original: string, more: Partial<Start> = {}, version = 1): Obj<Start> => ({ ref: ref(study, 'start', 'start', version),
  content: { kind: 'question', original, question: null, phenomenon: null, literature: null, data: null, wordings: [], ...more } })
const complete = { scene: '选择页', observation: '有人抱怨被代选', falsifiers: ['自己选也抱怨'], state: 'complete' as const }

// A core of one page: what it holds, and what it was asked to write.
let root: Root
let studies: { start: Obj<Start>; ideas: Obj<Thought>[]; directions: Directed[]; sources: unknown[] }[]
let tree: Tree
let writes: { path: string; body: Record<string, unknown> }[]
let broken: Record<string, string>
let withheld: string[]
let unlisted: Unlisted[]
let leftOut: Record<string, { id: string; code: string; message: string }[]>
let answer: (path: string, body: Record<string, unknown>) => unknown
const lost = { error: { code: 'internal', message: '没有答复', run: null } }
const request = vi.fn(async (method: string, path: string, body?: unknown): Promise<unknown> => {
  if (broken[path]) return { error: { code: 'internal', message: broken[path], run: null } }
  if (withheld.includes(path)) return { error: { code: 'unrecorded', message: '活动日志写不进，所以不显示估计值', run: null } }
  if (method !== 'GET') {
    writes.push({ path, body: structuredClone(body) as Record<string, unknown> })
    return answer(path, body as Record<string, unknown>)
  }
  if (path === '/v1/tree') return tree
  if (path === '/v1/selections') return { selections: [], damaged: [] }
  if (path === '/v1/proposals') return { proposals: [] }
  if (path === '/v1/adoptions') return { adoptions: [] }
  if (path === '/v1/starts') return { studies: studies.filter(s => !unlisted.some(u => studyKey(u.study) === studyKey(s.start.ref.study))).map((s): Listed => ({ study: s.start.ref.study, start: { ...s.start.ref, version: 1 }, text: s.start.content.original, has_runs: false })), unread: unlisted }
  const one = studies.find(s => path.includes(q(s.start.ref.study)))
  const unread = leftOut[path] ?? []
  if (path.startsWith('/v1/starts?')) return { objects: one ? [one.start] : [], unread }
  if (path.startsWith('/v1/ideas?')) return { objects: one?.ideas ?? [], unread }
  if (path.startsWith('/v1/directions?')) return { directions: one?.directions ?? [], unread }
  if (path.startsWith('/v1/library/sources?')) return { sources: one?.sources ?? [], works: unread.length ? null : { articles: one?.sources.length ?? 0, independent: 1 }, unread }
  throw Error('意外请求 ' + path)
})
beforeEach(() => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)
  window.ariadne = { request }
  localStorage.clear()
  studies = []
  writes = []
  broken = {}
  withheld = []
  unlisted = []
  leftOut = {}
  tree = { studies: [], unassigned: [] }
  answer = path => { throw Error('意外写入 ' + path) }
  root = createRoot(document.body.appendChild(document.createElement('div')))
})
afterEach(async () => {
  await act(async () => root.unmount())
  document.body.replaceChildren()
  vi.unstubAllGlobals()
})
const show = () => act(async () => root.render(<App />))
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
const button = (name: string) => [...document.querySelectorAll('button')].find(b => b.textContent === name)
const type = (id: string, value: string) => act(async () => {
  const node = el<HTMLInputElement>(id)
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(node), 'value')!.set!.call(node, value)
  node.dispatchEvent(new Event(node.tagName === 'SELECT' ? 'change' : 'input', { bubbles: true }))
})
const node = (key: string) => [...document.querySelectorAll<HTMLElement>('[data-node]')].find(e => e.dataset.node === key)
const pick = (key: string) => press(node(key)?.querySelector('button'))
const put = (body: Record<string, unknown>) => {
  const made = begun(body.study as StudyId, String(body.original), { kind: body.kind as Start['kind'], data: body.data as Start['data'] })
  studies.push({ start: made, ideas: [], directions: [], sources: [] })
  return made
}

test('空树给出四个入口，一句话就成为根节点，重开后仍在', async () => {
  answer = (_, body) => put(body)
  await show()
  expect(['question', 'data', 'literature', 'phenomenon'].map(k => el('start-kind-' + k).textContent)).toEqual(['写问题', '放资料', '放文献', '记现象'])
  expect(el('start-save').disabled).toBe(true)
  await type('start-text', ' 回复会影响录用吗？')
  await press(el('start-save'))
  const { path, body } = writes[0]
  expect(path).toBe('/v1/starts')
  expect(body).toMatchObject({ base_version: 0, kind: 'question', original: ' 回复会影响录用吗？', study: { synthetic: false },
    question: { subject: null, comparison: null, expected_difference: null, time_order: null, missing_evidence: null }, phenomenon: null })
  const key = 'study:' + (body.study as StudyId).id + '/false'
  expect(node(key)?.textContent).toContain('回复会影响录用吗？')
  expect(document.querySelectorAll('.fact .lack')).toHaveLength(5)
  await reopen()
  expect(node(key)?.textContent).toContain('回复会影响录用吗？')
  expect(writes).toHaveLength(1)
})

test('起点读不到时不当作没有研究，也不给入口', async () => {
  broken['/v1/starts'] = '读不到'
  await show()
  expect(all('start-begin')).toHaveLength(0)
  expect(document.body.textContent).toContain('研究的起点没有读到')
  broken = {}
  await press(button('重新读取'))
  expect(all('start-begin')).toHaveLength(1)
})

test('核心不肯给结果时，起点、方向和图上都说明内容暂时不能显示和原因', async () => {
  const why = '内容暂时不能显示 · 活动日志写不进，所以不显示估计值'
  studies = [{ start: begun(real, '真实'), ideas: [], directions: [], sources: [] }]
  withheld = ['/v1/ideas' + q(real), '/v1/proposals']
  await show()
  await pick('study:reply/false')
  expect(document.querySelector('.hint')!.textContent).toContain(why)
  expect(document.body.textContent).toContain('想法没有读到，下面可能不全 · ' + why)
  withheld = ['/v1/starts']
  await reopen()
  expect(document.body.textContent).toContain('研究的起点没有读到')
  expect(document.body.textContent).toContain(why)
  withheld = []
  await press(button('重新读取'))
  expect(node('study:reply/false')).toBeTruthy()
})

test('空树上重新读取失败时说明原因，不再说没有运行', async () => {
  await show()
  expect(document.body.textContent).toContain('还没有可追溯的运行')
  withheld = ['/v1/tree']
  await press(button('重新读取'))
  expect(document.body.textContent).toContain('科技树没有更新 · 内容暂时不能显示 · 活动日志写不进，所以不显示估计值')
  expect(document.body.textContent).not.toContain('还没有可追溯的运行')
  expect(all('start-begin')).toHaveLength(1)
  withheld = ['/v1/proposals']
  await press(button('重读'))
  expect(document.body.textContent).toContain('提案或采纳记录没有读到')
  expect(document.body.textContent).toContain('还没有可追溯的运行')
  withheld = []
  await press(button('重读'))
  expect(document.querySelector('[role=alert]')).toBeNull()
})

const damaged = { code: 'internal', message: '记录损坏' }
test('一个研究的起点读不到时，其余照画，说明是哪一个；不能给它另写起点', async () => {
  studies = [{ start: begun(real, '真实的问题'), ideas: [], directions: [], sources: [] },
    { start: begun(practice, '读不到'), ideas: [], directions: [{ ...direction(), ref: ref(practice, 'direction', 'd-1') }], sources: [] }]
  unlisted = [{ study: practice, ...damaged }]
  leftOut = { ['/v1/ideas' + q(practice)]: [{ id: 'i-1', ...damaged }] }
  tree = { ...runs, studies: [{ ...(runs as unknown as Tree).studies[0], id: 'reply', synthetic: true }] } as unknown as Tree
  await show()
  expect(node('study:reply/false')?.textContent).toContain('真实的问题')
  expect(el('start-unlisted').textContent).toContain('研究 reply（合成样例）的起点没有读到 · 记录损坏')
  expect(node('study:reply/true/d-1')).toBeTruthy() // what else is known of it stays
  await pick('study:reply/true')
  expect(document.body.textContent).toContain('想法 i-1没有读到，下面可能不全 · 记录损坏')
  expect(all('start-attach')).toHaveLength(0)
  expect(all('start-unlisted')).toHaveLength(2) // on the tree and next to the study
  unlisted = []
  await press(button('重读'))
  expect(all('start-unlisted')).toHaveLength(0)
  expect(document.body.textContent).toContain('起点 v1')
})

test('唯一的起点读不到时，空树不说没有研究，同样的编号不能再用', async () => {
  unlisted = [{ study: real, code: 'unrecorded', message: '活动日志写不进' }]
  await show()
  expect(el('start-unlisted').textContent).toContain('研究 reply（真实研究）的起点没有读到 · 内容暂时不能显示 · 活动日志写不进')
  expect(document.body.textContent).not.toContain('还没有可追溯的运行')
  await type('start-text', '另一句')
  await type('start-id', 'reply')
  expect(el('start-save').disabled).toBe(true)
  expect(document.body.textContent).toContain('这个编号的研究已经有起点，只是现在读不到')
  await press(el('start-synthetic')) // the other study of this name is not there yet
  expect(el('start-save').disabled).toBe(false)
})

test('有一项读不到时说明是哪一项，独立来源数不照算', async () => {
  const source = { ref: ref(real, 'source', 's1'), content: { title: '甲文', year: null, edition: 'other', file: { sha256: 'a', kind: 'pdf' } }, status: [] }
  studies = [{ start: begun(real, '问题'), ideas: [], directions: [direction()], sources: [source] }]
  leftOut = { ['/v1/library/sources' + q(real)]: [{ id: 's2', ...damaged }], ['/v1/directions' + q(real)]: [{ id: 'd-2', ...damaged }] }
  await show()
  expect(node('study:reply/false/d-1')).toBeTruthy()
  await pick('study:reply/false')
  expect(document.body.textContent).toContain('方向 d-2、文献 s2没有读到，下面可能不全 · 记录损坏')
  await pick('study:reply/false/papers')
  expect(node('study:reply/false/papers')?.textContent).toContain('读到 1 篇 · 独立来源数无法核实')
  expect(document.body.textContent).toContain('有文献没有读到，独立来源数无法核实')
})

test('重开窗口只自动重问不花钱的请求，检索要研究者自己按', async () => {
  const kept = (id: string, path: string, body: object) => ({ id, method: 'POST', path, flat: true, body: { study: real, ...body } })
  localStorage.setItem('ariadne.unanswered', JSON.stringify([kept('a', 'starts', { base_version: 0, kind: 'question', original: '第一句' }),
    kept('b', 'library/searches', { library: 'one', query: '回复速度' })]))
  answer = (path, body) => path === '/v1/starts' ? put(body) : {}
  await show()
  expect(writes.map(w => w.path)).toEqual(['/v1/starts'])
  expect(el('start-waiting').textContent).toContain('文献 · reply · 没有收到答复')
  await press(button('用原请求再问一次'))
  expect(writes.map(w => [w.path, w.body.request_id])).toEqual([['/v1/starts', 'a'], ['/v1/library/searches', 'b']])
})

test('没有收到答复时内容锁住，只用同一个请求再问', async () => {
  answer = () => lost
  await show()
  await type('start-text', '第一句')
  await press(el('start-save'))
  expect(el('start-text').matches(':disabled')).toBe(true)
  answer = (_, body) => put(body)
  await press(button('用原请求再问一次'))
  expect(writes).toHaveLength(2)
  expect(writes[1]).toEqual(writes[0])
  expect(document.querySelectorAll('.spot[data-kind=study]')).toHaveLength(1)
})

test('没有答复就关了窗口，重开后自己用原请求再问，草稿不留下第二份', async () => {
  answer = () => lost
  await show()
  await type('start-text', '第一句')
  await press(el('start-save'))
  answer = (_, body) => put(body)
  await reopen()
  expect(writes).toHaveLength(2)
  expect(writes[1]).toEqual(writes[0])
  expect(document.querySelectorAll('.spot[data-kind=study]')).toHaveLength(1)
  await press(el('start-new'))
  expect(el<HTMLTextAreaElement>('start-text').value).toBe('')
})

test('树上有研究而起点清单读不到时，说明可能缺少研究', async () => {
  tree = runs as unknown as Tree
  broken['/v1/starts'] = '读不到'
  await show()
  expect(document.querySelector('.unread')?.textContent).toContain('图上可能缺少研究')
  await pick('study:t01/true')
  expect(all('start-attach')).toHaveLength(0) // it may have a start already
})

test('核心明确拒绝后可以改，改过的是新的请求', async () => {
  answer = () => ({ error: { code: 'bad_request', message: '无效的字段', run: null } })
  await show()
  await type('start-text', '第一句')
  await press(el('start-save'))
  expect(document.body.textContent).toContain('无效的字段')
  expect(el('start-text').matches(':disabled')).toBe(false)
  await press(el('start-save'))
  expect(writes[1].body.request_id).not.toBe(writes[0].body.request_id)
})

test('同编号的真实研究与合成研究是两个研究，内容和草稿都不串', async () => {
  const idea = { ref: ref(real, 'idea', 'idea-1'), content: { text: '只属于真实研究', anchor: ref(real, 'start', 'start'), node: 'study:reply/false', kind: 'unspecified' as const } }
  studies = [{ start: begun(real, '真实的问题'), ideas: [idea], directions: [], sources: [] }, { start: begun(practice, '练习的问题'), ideas: [], directions: [], sources: [] }]
  await show()
  expect(node('study:reply/false/idea-1')).toBeTruthy()
  expect(node('study:reply/true/idea-1')).toBeUndefined()
  await pick('study:reply/false')
  await press(el('idea-add'))
  await type('idea-text', '还没存的一句')
  await pick('study:reply/true')
  await press(el('idea-add'))
  expect(el<HTMLTextAreaElement>('idea-text').value).toBe('')
  answer = (_, body) => ({ ref: ref(body.study as StudyId, 'idea', 'idea-2'), content: body })
  await type('idea-text', '练习里的想法')
  await press(el('idea-save'))
  expect(writes[0]).toMatchObject({ path: '/v1/ideas', body: { study: practice, node: 'study:reply/true', kind: 'unspecified', anchor: { study: practice } } })
  await pick('study:reply/false')
  expect(el<HTMLTextAreaElement>('idea-text').value).toBe('还没存的一句')
})

test('想法注明挂在哪一版，换用途只改用途', async () => {
  const content = { text: '是不是价格导致的', anchor: ref(real, 'start', 'start', 1), node: 'study:reply/false', kind: 'unspecified' as const }
  studies = [{ start: begun(real, '问题', {}, 3), ideas: [{ ref: ref(real, 'idea', 'idea-1'), content }], directions: [], sources: [] }]
  await show()
  await pick('study:reply/false/idea-1')
  expect(el('idea-anchor').textContent).toBe('记在起点 v1 旁，现在已经是 v3')
  answer = (_, body) => ({ ref: ref(real, 'idea', 'idea-1', 2), content: body })
  await press(el('idea-kind-note'))
  expect(writes[0]).toMatchObject({ path: '/v1/ideas', body: { ...content, id: 'idea-1', base_version: 1, kind: 'note' } })
})

test('现象不完整时不能列解释，补上场景和否定条件后可以', async () => {
  const kind = 'phenomenon' as const
  studies = [{ start: begun(real, '有人抱怨被代选', { kind, phenomenon: { ...complete, scene: '', falsifiers: [], state: 'note' } }), ideas: [], directions: [], sources: [] }]
  await show()
  expect(el('start-direction').disabled).toBe(true)
  await press(el('start-edit'))
  await type('start-scene', '选择页')
  await type('start-falsifiers', '自己选也抱怨\n\n')
  answer = () => studies[0].start = begun(real, '有人抱怨被代选', { kind, phenomenon: complete }, 2)
  await press(el('start-revise'))
  expect(writes[0].body).toMatchObject({ base_version: 1, original: '有人抱怨被代选', phenomenon: { scene: '选择页', falsifiers: ['自己选也抱怨'] } })
  expect(el('start-direction').disabled).toBe(false)
})

test('填写期间起点有了新版本，看过之后才能保存', async () => {
  studies = [{ start: begun(real, '问题', { data: [{ name: 'a.csv', bytes: 1, sha256: 'a', status: 'not_parsed' }] }), ideas: [], directions: [], sources: [] }]
  await show()
  await press(el('start-edit'))
  await type('start-scene', '我填的场景')
  studies[0].start = begun(real, '问题', { data: [{ name: 'b.csv', bytes: 2, sha256: 'b', status: 'not_parsed' }] }, 2)
  await reopen()
  await press(el('start-edit'))
  expect(el('start-revise').disabled).toBe(true)
  expect(el('start-outdated').textContent).toContain('按 v1 写的，现在已经有 v2')
  await press(button('看过了，按我填的保存成下一版'))
  answer = () => lost
  await press(el('start-revise'))
  expect(writes[0].body).toMatchObject({ base_version: 2, phenomenon: { scene: '我填的场景' }, data: [{ name: 'b.csv', bytes: 2, sha256: 'b' }] })
})

const direction = (outlook: Partial<Directed['outlook']> = {}, more: Partial<Directed['content']> = {}): Directed => ({ ref: ref(real, 'direction', 'd-1'),
  content: { phenomenon: ref(real, 'start', 'start'), gaps: null, next_test: { what: '恢复选择', cost: '两周', observations: ['o'] }, stop_when: '拿不到记录就停', searched: ['两个数据库'],
    explanations: [{ id: 'a', text: '自主感下降', mechanism: '', predictions: [{ observation: 'o', expected: '+' }], support: null, against: null },
      { id: 'b', text: '等待变久', mechanism: '', predictions: [{ observation: 'o', expected: '-' }], support: null, against: null }],
    observations: [{ id: 'o', text: '恢复选择后抱怨减少', measurable: 'no', evidence: [] }], ...more },
  outlook: { theory: { o: 'distinguishes' }, competing: true, supported: [], undecided: true, next_test: ['measure_first'], unusable: [], ...outlook } })
const withDirection = (d: Directed) => { studies = [{ start: begun(real, '有人抱怨被代选', { kind: 'phenomenon', phenomenon: complete }), ideas: [], directions: [d], sources: [] }] }
async function openDirection() {
  await show()
  await pick('study:reply/false/d-1')
  await press(el('start-open-direction'))
}

test('方向页并列相反的预测，没有证据、没有运行、没有线索各有固定文字', async () => {
  withDirection(direction())
  await openDirection()
  expect(el('start-undecided').textContent).toContain('两种解释暂时都成立')
  expect(el('start-undecided').textContent).toContain('恢复选择后抱怨减少')
  expect([...el('start-observation').querySelectorAll('[data-sign]')].map(e => (e as HTMLElement).dataset.sign)).toEqual(['+', '-'])
  expect(el('start-no-runs').textContent).toContain('还没有运行')
  expect(el('start-searched').textContent).toContain('在此范围内未找到两个数据库')
  expect(el('start-next-test').textContent).toContain('先补测量')
  expect(el('start-stop').textContent).toBe('拿不到记录就停')
  expect(all('start-supported')).toHaveLength(0)
})

test('能否区分只听核心的，页面不自己从预测推断', async () => {
  withDirection(direction({ theory: { o: 'unknown' }, next_test: ['cannot_distinguish'], supported: ['b'], undecided: false }))
  await openDirection()
  expect(el('start-observation').textContent).toContain('还说不准能否区分')
  expect(el('start-next-test').textContent).toContain('此检验不能区分')
  expect(all('start-undecided')).toHaveLength(0)
  expect(el('start-supported').textContent).toContain('等待变久')
})

test('新方向缺什么就说什么，说不准是默认的预期', async () => {
  studies = [{ start: begun(real, '有人抱怨被代选', { kind: 'phenomenon', phenomenon: complete }), ideas: [], directions: [], sources: [] }]
  await show()
  await press(el('start-direction'))
  expect(el('start-lacking').textContent).toBe('还差：第 1 个解释、第 2 个解释、第 1 项观测、什么时候停下、找过的范围')
  expect(el('start-direction-save').disabled).toBe(true)
  for (const [id, text] of [['start-explanation-0', '自主感下降'], ['start-explanation-1', '等待变久'], ['start-observation-0', '抱怨减少'],
    ['start-stop-when', '拿不到记录'], ['start-ranges', '两个数据库']]) await type(id, text)
  await type('start-expected-0-0', '+')
  answer = () => {
    studies[0].directions = [direction()]
    return studies[0].directions[0]
  }
  await press(el('start-direction-save'))
  expect(writes[0].path).toBe('/v1/directions')
  const body = writes[0].body as unknown as Directed['content']
  expect(body.explanations.map(e => e.predictions![0].expected)).toEqual(['+', '?'])
  expect(body.phenomenon).toEqual(studies[0].start.ref)
  expect(all('start-undecided')).toHaveLength(1) // and the page now shows what was kept
})

// Digests are made on another thread, so a click does not wait for them.
const until = (done: () => boolean) => vi.waitFor(async () => {
  await act(async () => {})
  if (!done()) throw Error('还没有做完')
})
const file = (name: string, bytes: number, handle = name): Picked['files'][number] => ({ name, bytes, sha256: 'sha-' + name, handle, kind: 'pdf' })
test('文献分块导入，已收到的块不再送，全部导入后才建立起点', async () => {
  const picked = file('a.pdf', chunkSize * 2 + 1)
  answer = (path, body) => {
    if (path === 'papers') return { files: [picked], skipped: ['b.doc · 只能读 PDF、HTML 和纯文本'] }
    if (path === '/v1/library/uploads') return { upload_id: 'upload-1', received: [0], bytes: 0, size: 0 }
    if (path === '/v1/library/sources') return { ref: ref(body.study as StudyId, 'source', 's1'), content: body }
    return path === '/v1/starts' ? put(body) : {}
  }
  await show()
  await press(el('start-kind-literature'))
  await press(el('start-pick-papers'))
  expect(document.body.textContent).toContain('没有读 1 项')
  await type('start-paper-title', '回复速度')
  await press(el('start-save'))
  await until(() => writes.some(w => w.path === '/v1/starts'))
  expect(writes.slice(1).map(w => [w.path, w.body.index])).toEqual([['/v1/library/uploads', undefined], ['a.pdf', 1], ['a.pdf', 2],
    ['/v1/library/uploads/upload-1/finish', undefined], ['/v1/library/sources', undefined], ['/v1/starts', undefined]])
  const study = writes[1].body.study
  expect(writes[5].body).toMatchObject({ study, title: '回复速度', file: { sha256: 'sha-a.pdf', kind: 'pdf' }, allow_full_egress: false })
  expect(writes[6].body).toMatchObject({ study, kind: 'literature', literature: [{ ref: ref(study as StudyId, 'source', 's1') }] })
})

test('有一篇导入失败时不建立起点，说明是哪一篇', async () => {
  answer = path => path === 'papers' ? { files: [file('a.pdf', 10)], skipped: [] }
    : path === '/v1/library/uploads' ? { upload_id: 'upload-1', received: [], bytes: 0, size: 0 }
      : { error: { code: 'digest', message: '摘要不符', run: null } }
  await show()
  await press(el('start-kind-literature'))
  await press(el('start-pick-papers'))
  await press(el('start-save'))
  await until(() => !!document.querySelector('[role=alert]'))
  expect(document.querySelector('[role=alert]')?.textContent).toContain('a.pdf 没有导入 · 摘要不符')
  expect(writes.some(w => w.path === '/v1/starts')).toBe(false)
})

test('有运行的研究接在自己的起点之下，没有起点的照原样', () => {
  const study = { id: 't01', synthetic: true }
  const listed = (s: StudyId, text: string): Listed => ({ study: s, start: ref(s, 'start', 'start'), text, has_runs: false })
  const old = runs as unknown as Tree
  expect(rooted(old).studies).toEqual(old.studies)
  const both = rooted(old, [listed({ ...study, synthetic: false }, '真实的'), listed(study, '起点原话')])
  expect(both.studies.map(s => [s.question, s.declared, s.branches.length])).toEqual([['起点原话', '介入与留存', 1], ['真实的', undefined, 0]])
  const branch = grow(both).find(n => n.kind === 'branch')
  expect(branch?.parent).toBe('study:t01/true')
})
