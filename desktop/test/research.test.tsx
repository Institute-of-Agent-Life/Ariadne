// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { chunkSize, type Directed, type Listed, type Obj, type Picked, type Ref, type Start, type StudyId, type Thought, type Unlisted } from '../src/research'
import { App } from '../src/renderer/App'
import { belongs, placeOf } from '../src/renderer/research/asking'
import { held } from '../src/renderer/research/held'
import { basis, importPaper } from '../src/renderer/research/importing'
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
let olds: Record<string, unknown> // what the core says at other addresses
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
  if (olds[path]) return olds[path]
  if (path === '/v1/starts') return { studies: studies.filter(s => !unlisted.some(u => studyKey(u.study) === studyKey(s.start.ref.study))).map((s): Listed => ({ study: s.start.ref.study, start: { ...s.start.ref, version: 1 }, text: s.start.content.original, has_runs: !!olds.runs })), unread: unlisted }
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
  held.clear()
  studies = []
  writes = []
  broken = {}
  withheld = []
  unlisted = []
  leftOut = {}
  olds = {}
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
  held.clear()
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
  expect(node('study:reply/true/direction/d-1')).toBeTruthy() // what else is known of it stays
  await pick('study:reply/true')
  expect(document.body.textContent).toContain('想法（i-1）没有读到，下面可能不全 · 记录损坏')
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
  expect(node('study:reply/false/direction/d-1')).toBeTruthy()
  await pick('study:reply/false')
  expect(document.body.textContent).toContain('方向（d-2）、文献（s2）没有读到，下面可能不全 · 记录损坏')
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
  expect(el('start-waiting').textContent).toContain('检索 · 研究 reply（真实研究） · 回复速度 · 没有收到答复')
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
  expect(node('study:reply/false/idea/idea-1')).toBeTruthy()
  expect(node('study:reply/true/idea/idea-1')).toBeUndefined()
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
  await pick('study:reply/false/idea/idea-1')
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
  await press(button('看过 v2 了，按我填的保存成下一版'))
  answer = () => lost
  await press(el('start-revise'))
  expect(writes[0].body).toMatchObject({ base_version: 2, phenomenon: { scene: '我填的场景' }, data: [{ name: 'b.csv', bytes: 2, sha256: 'b' }] })
})

test('旧草稿少了后来才有的一栏时，表单照样打开，填过的还在', async () => {
  studies = [{ start: begun(real, '问题'), ideas: [], directions: [], sources: [] }]
  localStorage.setItem('ariadne.start.reply/false', JSON.stringify({ v: { base: 1, v: { scene: '我填的场景' } } }))
  await show()
  await press(el('start-edit'))
  expect(el<HTMLInputElement>('start-scene').value).toBe('我填的场景')
  expect(el<HTMLTextAreaElement>('start-seen').value).toBe('')
})

const direction = (outlook: Partial<Directed['outlook']> = {}, more: Partial<Directed['content']> = {}): Directed => ({ ref: ref(real, 'direction', 'd-1'),
  content: { phenomenon: ref(real, 'start', 'start'), gaps: null, next_test: { what: '恢复选择', cost: '两周', observations: ['o'] }, stop_when: '拿不到记录就停', searched: ['两个数据库'],
    explanations: [{ id: 'a', text: '自主感下降', mechanism: '', predictions: [{ observation: 'o', expected: '+' }], support: null, against: null },
      { id: 'b', text: '等待变久', mechanism: '', predictions: [{ observation: 'o', expected: '-' }], support: null, against: null }],
    observations: [{ id: 'o', text: '恢复选择后抱怨减少', measurable: 'no', evidence: [] }], ...more },
  outlook: { theory: { o: 'distinguishes' }, competing: true, supported: [], undecided: true, next_test: ['measure_first'], unusable: [], evidence: [], ...outlook } })
const withDirection = (d: Directed) => { studies = [{ start: begun(real, '有人抱怨被代选', { kind: 'phenomenon', phenomenon: complete }), ideas: [], directions: [d], sources: [] }] }
async function openDirection() {
  await show()
  await pick('study:reply/false/direction/d-1')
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
    if (path === '/v1/library/uploads') return { upload_id: 'upload-1', received: [0], bytes: chunkSize, size: 0 }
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

// An answer that comes when the test wants it to.
function later() {
  let give!: (reply: unknown) => void
  const reply = new Promise(done => { give = done })
  return { reply, give: (x: unknown) => act(async () => give(x)) }
}
const kept = () => JSON.parse(localStorage.getItem('ariadne.unanswered') ?? '[]') as { path: string; body: Record<string, unknown> }[]
const stale = { error: { code: 'stale', message: '对象已有新版本', run: null } }
const whole = (study: StudyId, version = 1, more: Partial<Start> = {}) => begun(study, '有人抱怨被代选', { kind: 'phenomenon', phenomenon: complete, ...more }, version)
const old = (study: StudyId, start: Obj<Start>) => { olds['/v1/starts' + q(study) + '&id=start&version=' + start.ref.version] = { objects: [start], unread: [] } }

test('迟到的答复只更新它自己的研究，不重开、不关闭别的页面，也不换研究', async () => {
  const d = direction()
  studies = [{ start: whole(real), ideas: [], directions: [d], sources: [] }, { start: begun(practice, '练习的问题'), ideas: [], directions: [], sources: [] }]
  await show()
  await pick('study:reply/false/direction/d-1')
  await press(el('start-open-direction'))
  await press(el('start-direction-edit'))
  const wait = later()
  answer = () => wait.reply
  await press(el('start-direction-save'))
  await press(el('start-back'))
  await pick('study:reply/true')
  await press(el('start-edit'))
  await type('start-question-subject', '应聘者')
  studies[0].directions = [{ ...d, ref: ref(real, 'direction', 'd-1', 2) }]
  await wait.give(studies[0].directions[0])
  expect(all('start-direction-form')).toHaveLength(0)
  expect(document.querySelector('.project')!.textContent).toBe('练习的问题合成样例')
  expect(el<HTMLInputElement>('start-question-subject').value).toBe('应聘者')
  answer = () => lost
  await press(el('start-revise'))
  expect(writes.at(-1)).toMatchObject({ path: '/v1/starts', body: { study: practice, base_version: 1 } })
  expect(kept()).toHaveLength(1)
})

test('新建研究的答复迟到时，不把研究者从已经打开的研究拉走', async () => {
  studies = [{ start: begun(practice, '练习的问题'), ideas: [], directions: [], sources: [] }]
  await show()
  await press(el('start-new'))
  await type('start-text', '新的一句')
  const wait = later()
  let body: Record<string, unknown> = {}
  answer = (_, b) => { body = b; return wait.reply }
  await press(el('start-save'))
  await press(el('start-back'))
  await pick('study:reply/true')
  await press(el('start-edit'))
  await wait.give(put(body))
  expect(el('start-revise')).toBeTruthy() // the form that was opened since is still there
  expect(document.querySelector('.project')!.textContent).toContain('练习的问题')
  await press(el('start-back'))
  expect(node('study:' + studyKey(body.study as StudyId))?.textContent).toContain('新的一句')
})

test('连按保存只有一个请求，答复之前什么也改不了', async () => {
  studies = [{ start: begun(real, '问题'), ideas: [], directions: [], sources: [] }]
  await show()
  await pick('study:reply/false')
  await press(el('idea-add'))
  await type('idea-text', '第一句')
  const wait = later()
  answer = () => wait.reply
  await act(async () => { el('idea-save').click(); el('idea-save').click() })
  await press(el('idea-save'))
  expect(writes).toHaveLength(1)
  expect(kept()).toHaveLength(1)
  for (const id of ['idea-text', 'idea-lean-ask', 'idea-save']) expect(el(id).matches(':disabled'), id).toBe(true)
  studies[0].ideas = [{ ref: ref(real, 'idea', 'i'), content: { text: '第一句', anchor: ref(real, 'start', 'start'), node: 'study:reply/false', kind: 'unspecified' } }]
  await wait.give(studies[0].ideas[0])
  expect(kept()).toEqual([])
  expect(localStorage.getItem('ariadne.idea.reply/false.study:reply/false')).toBeNull()
})

test('没有答复又有了新版本时，改版和丢弃也锁住，再问的内容和第一次逐字相同', async () => {
  const d = direction()
  studies = [{ start: whole(real), ideas: [], directions: [d], sources: [] }]
  await show()
  await pick('study:reply/false/direction/d-1')
  await press(el('start-open-direction'))
  await press(el('start-direction-edit'))
  await type('start-stop-when', '我改的停止条件')
  answer = () => lost
  await press(el('start-direction-save'))
  studies[0] = { ...studies[0], start: whole(real, 2), directions: [{ ...d, ref: ref(real, 'direction', 'd-1', 3) }] }
  old(real, whole(real))
  broken['/v1/directions'] = '还是没有答复'
  await reopen()
  await pick('study:reply/false/direction/d-1')
  await press(el('start-open-direction'))
  await press(el('start-direction-edit'))
  expect(el<HTMLTextAreaElement>('start-stop-when').value).toBe('我改的停止条件')
  for (const name of ['改按 v2', '看过 v3 了，按我填的保存成下一版', '用 v3，丢掉我填的']) expect(!button(name) || button(name)!.matches(':disabled'), name).toBe(true)
  broken = {}
  answer = () => studies[0].directions[0]
  await press(button('用原请求再问一次'))
  expect(writes.at(-1)).toEqual(writes[0])
})

test('清草稿只清这次请求来的那一份', async () => {
  studies = [{ start: begun(practice, '练习的问题'), ideas: [], directions: [], sources: [] }]
  const other = JSON.stringify({ v: { id: 'reply', synthetic: false, kind: 'question', text: '真实研究还没存的原话', five: {}, scene: '', falsifiers: '', data: [] } })
  localStorage.setItem('ariadne.start', other)
  await show()
  await press(el('start-edit'))
  await type('start-question-subject', '应聘者')
  answer = () => studies[0].start = begun(practice, '练习的问题', {}, 2)
  await press(el('start-revise'))
  expect(localStorage.getItem('ariadne.start')).toBe(other)
  expect(localStorage.getItem('ariadne.start.reply/true')).toBeNull()
  // Nor a draft that was written after the request.
  const wait = later()
  answer = () => wait.reply
  await press(el('start-edit'))
  await type('start-question-subject', '第一次写的')
  await press(el('start-revise'))
  const since = JSON.stringify({ v: { base: 3, v: { five: { subject: '后来另写的' } } } })
  localStorage.setItem('ariadne.start.reply/true', since)
  await wait.give(studies[0].start = begun(practice, '练习的问题', {}, 3))
  expect(localStorage.getItem('ariadne.start.reply/true')).toBe(since)
})

const thought = (study: StudyId, id: string, node: string, anchor: Ref = ref(study, 'start', 'start')): Obj<Thought> =>
  ({ ref: ref(study, 'idea', id), content: { text: '想法 ' + id, anchor, node, kind: 'unspecified' } })
const parentOf = (key: string) => grow(rooted({ studies: [], unassigned: [] }, studies.map(s => ({ study: s.start.ref.study, start: s.start.ref, text: '', has_runs: false }))), undefined,
  Object.fromEntries(studies.map(s => [studyKey(s.start.ref.study), { start: s.start, ideas: s.ideas, directions: s.directions, sources: s.sources as never[], works: { articles: s.sources.length, independent: 1 }, now: { ideas: [], directions: [] }, unread: [], why: '',
    state: { start: 'read', ideas: 'read', directions: 'read', sources: 'read' } }]))).find(n => n.key === key)
const source = (id: string, title = '甲文', edition = 'other', sha256 = 'a') => ({ ref: ref(real, 'source', id), content: { title, year: null, edition, authors: ['甲'], file: { sha256, kind: 'pdf' } }, status: [] })
test('同编号的方向、想法和文献各在各的位置，想法只挂在本研究的节点上', async () => {
  const at = (id: string): Directed => ({ ...direction(), ref: ref(real, 'direction', id) })
  const root = 'study:reply/false', aim = (id: string) => ref(real, 'direction', id)
  studies = [{ start: whole(real), directions: ['d-1', 'false', 'papers'].map(at), sources: [source('s1')], ideas: [
    thought(real, 'd-1', root), thought(real, 'old', root + '/d-1', aim('d-1')), thought(real, 'new', root + '/direction/d-1', aim('d-1')), thought(real, 'false', root + '/false', aim('false')),
    thought(real, 'lit', root + '/papers'), thought(real, 'way', root + '/papers', aim('papers')), thought(real, 'gone', root + '/nowhere')] },
  { start: begun(practice, '练习的问题'), directions: [], sources: [], ideas: [thought(practice, 'astray', root)] }]
  expect(['d-1', 'old', 'new', 'false', 'lit', 'way', 'gone'].map(id => parentOf(root + '/idea/' + id)?.parent)).toEqual([root, root + '/direction/d-1', root + '/direction/d-1',
    root + '/direction/false', root + '/papers', root + '/direction/papers', root])
  expect(parentOf('study:reply/true/idea/astray')).toMatchObject({ parent: 'study:reply/true', lost: true })
  expect(parentOf(root + '/idea/gone')).toMatchObject({ lost: true })
  expect(parentOf(root + '/idea/old')).toMatchObject({ lost: false })
  await show()
  const spots = [...document.querySelectorAll<HTMLElement>('[data-node]')]
  expect(new Set(spots.map(e => e.dataset.node)).size).toBe(spots.length)
  expect(new Set(spots.map(e => e.style.left + e.style.top)).size).toBe(spots.length)
  await pick(root + '/direction/d-1')
  expect(el('tree-dock').dataset.kind).toBe('direction')
  await pick('study:reply/true/idea/astray')
  expect(el('tree-dock').textContent).toContain('当时挂的节点现在不在图上')
  // What is written at the root is about the start, whatever the directions are called.
  await pick(root)
  await press(el('idea-add'))
  await type('idea-text', '挂在根上')
  answer = () => lost
  await press(el('idea-save'))
  expect(writes[0].body).toMatchObject({ node: root, anchor: { kind: 'start', id: 'start' } })
})

test('想法记在动笔时的那一版旁，换到新版要研究者自己按', async () => {
  studies = [{ start: begun(real, '问题'), ideas: [], directions: [], sources: [] }]
  await show()
  await press(el('idea-add'))
  await type('idea-text', '看着 v1 写的')
  studies[0].start = begun(real, '问题', { question: { subject: '全变了', comparison: null, expected_difference: null, time_order: null, missing_evidence: null } }, 2)
  await reopen()
  expect(el('idea-older').textContent).toContain('动笔时是起点 v1')
  answer = () => ({ error: { code: 'bad_request', message: '无效的字段', run: null } })
  await press(el('idea-save'))
  expect(writes[0].body.anchor).toEqual(ref(real, 'start', 'start', 1))
  await press(button('改记在 v2 旁边'))
  await press(el('idea-save'))
  expect(writes[1].body.anchor).toEqual(ref(real, 'start', 'start', 2))
})

test('方向页显示的现象就是要送出的那一版，读不到那一版就不能保存', async () => {
  const later = whole(real, 2, { phenomenon: { ...complete, scene: '换过的场景' } })
  studies = [{ start: later, ideas: [], directions: [direction()], sources: [] }]
  const from = '/v1/starts' + q(real) + '&id=start&version=1'
  broken[from] = '读不到'
  await openDirection()
  await press(el('start-direction-edit'))
  expect(document.body.textContent).toContain('当时的现象没有读到 · 读不到')
  expect(el('start-direction-save').disabled).toBe(true)
  broken = {}
  olds[from] = { objects: [{ ...whole(real), ref: { ...ref(real, 'start', 'start'), sha256: '别的' } }], unread: [] }
  await press(button('重读'))
  expect(document.body.textContent).toContain('不是当时引用的那一份')
  expect(el('start-direction-save').disabled).toBe(true)
  old(real, whole(real))
  await press(button('重读'))
  const scene = () => document.querySelector('[data-testid=start-direction-form] > .scene')!.textContent
  expect(scene()).toContain('选择页')
  await press(button('改按 v2'))
  expect(scene()).toContain('换过的场景')
  answer = () => lost
  await press(el('start-direction-save'))
  expect(writes[0].body.phenomenon).toEqual(later.ref)
})

test('改方向时别人先改了，要看过新版的全部内容才能保存', async () => {
  const d = direction()
  withDirection(d)
  await openDirection()
  await press(el('start-direction-edit'))
  await type('start-explanation-0', '我改的解释')
  answer = () => {
    studies[0].directions = [{ ...d, ref: ref(real, 'direction', 'd-1', 2), content: { ...d.content, stop_when: '新加的停止条件', gaps: ['新写的缺口'] } }]
    return stale
  }
  await press(el('start-direction-save'))
  expect(el('start-outdated').textContent).toContain('现在已经有 v2')
  expect(el('start-direction-newer').textContent).toMatch(/新加的停止条件.*新写的缺口/)
  expect(el('start-direction-save').disabled).toBe(true)
  await press(button('看过 v2 了，按我填的保存成下一版'))
  // Seen was only v2.
  answer = () => {
    studies[0].directions = [{ ...d, ref: ref(real, 'direction', 'd-1', 3) }]
    return stale
  }
  await press(el('start-direction-save'))
  expect(writes[1].body).toMatchObject({ id: 'd-1', base_version: 2 })
  expect(el('start-direction-save').disabled).toBe(true)
  expect(el<HTMLTextAreaElement>('start-explanation-0').value).toBe('我改的解释')
})

test('正在改的方向读不到时留住草稿，不会变成新建', async () => {
  const d = direction()
  withDirection(d)
  await openDirection()
  await press(el('start-direction-edit'))
  await type('start-explanation-0', '我改的解释')
  studies[0].directions = []
  leftOut = { ['/v1/directions' + q(real)]: [{ id: 'd-1', ...damaged }] }
  answer = () => stale
  await press(el('start-direction-save'))
  expect(writes[0].body).toMatchObject({ id: 'd-1', base_version: 1 })
  expect(el('start-base-unread').textContent).toContain('现在读不到')
  expect(el('start-direction-save').disabled).toBe(true)
  expect(el<HTMLTextAreaElement>('start-explanation-0').value).toBe('我改的解释')
  leftOut = {}
  studies[0].directions = [d] // still the one that was refused
  await press(button('重读'))
  expect(el('start-direction-save').disabled).toBe(true)
  studies[0].directions = [{ ...d, ref: ref(real, 'direction', 'd-1', 2) }]
  await press(button('重读'))
  await press(button('看过 v2 了，按我填的保存成下一版'))
  answer = () => lost
  await press(el('start-direction-save'))
  expect(writes[1].body).toMatchObject({ id: 'd-1', base_version: 2 })
})

test('读过空清单之后再读失败，不再说没有研究', async () => {
  await show()
  broken['/v1/starts'] = '读不到'
  await press(button('重新读取'))
  expect(document.body.textContent).toContain('研究的起点没有读到，可能已经有研究 · 读不到')
  expect(document.body.textContent).not.toContain('还没有可追溯的运行')
  broken = {}
  await press(button('重读'))
  expect(document.body.textContent).toContain('还没有可追溯的运行')
  expect(document.querySelector('[role=alert]')).toBeNull()
})

test('读过之后再读失败时，之前的篇数和判断不当作现在的', async () => {
  studies = [{ start: whole(real), ideas: [], directions: [direction()], sources: [source('s1'), source('s2')] }]
  await show()
  const papers = 'study:reply/false/papers', way = 'study:reply/false/direction/d-1'
  expect(node(papers)?.textContent).toContain('2 篇 · 1 份独立来源')
  expect(node(way)?.textContent).toContain('2 个竞争解释')
  withheld = ['/v1/library/sources' + q(real)]
  broken = { ['/v1/directions' + q(real)]: '读不到', '/v1/ideas': '读不到' }
  await press(el('start-edit')) // the studies are read again after a write
  answer = () => studies[0].start = whole(real, 2)
  old(real, whole(real))
  await press(el('start-revise'))
  expect(node(papers)?.textContent).toContain('内容暂时不能显示')
  expect(node(papers)?.textContent).not.toContain('独立来源')
  expect(node(way)?.textContent).toContain('这次没有读到')
  await pick(papers)
  expect(el('tree-dock').textContent).toContain('篇数和独立来源数没有核实')
  await pick(way)
  expect(el('tree-dock').textContent).not.toContain('都成立')
  await press(el('start-open-direction'))
  expect(el('start-unjudged').textContent).toContain('没有读到核心现在的判断')
  expect(all('start-undecided')).toHaveLength(0)
  expect(document.body.textContent).not.toContain('能区分它们的证据')
  withheld = []
  broken = {}
  await press(button('重读'))
  expect(el('start-undecided').textContent).toContain('都成立')
})

test('核心记着有运行而运行树里没有时照实说，不说没有运行', async () => {
  withDirection(direction())
  olds.runs = true
  await show()
  await pick('study:reply/false')
  expect(el('tree-dock').textContent).toContain('先不要当作没有运行')
  await openDirection()
  expect(el('start-no-runs').textContent).toContain('先不要当作没有运行')
  expect(document.body.textContent).not.toContain('还没有运行')
})

test('一个对象缺了内容时只少它一个，其余照画，来源数不照算', async () => {
  const d = direction(), bad = (id: string, content: unknown = {}) => ({ ...d, ref: ref(real, 'direction', id), content }) as Directed
  studies = [{ start: whole(real), ideas: [thought(real, 'i-1', ''), { ref: ref(real, 'idea', 'i-2'), content: {} as Thought }], sources: [source('s1'), { ...source('s2'), content: {} }],
    directions: [d, bad('d-2'), bad('d-3', { ...d.content, explanations: null }), { ...bad('d-4', d.content), outlook: {} as never }, null as never] }]
  await show()
  expect([...document.querySelectorAll<HTMLElement>('[data-node]')].map(e => e.dataset.kind).sort()).toEqual(['direction', 'idea', 'papers', 'study'])
  expect(node('study:reply/false/papers')?.textContent).toContain('独立来源数无法核实')
  await pick('study:reply/false')
  expect(el('tree-dock').textContent).toContain('想法（i-2）、方向（d-2）、方向（d-3）、方向（d-4）、方向（一项）、文献（s2）没有读到')
})

test('当时的判断和现在还算数的分开写，核心说不合格的不列为支持', async () => {
  const run = (id: string): Ref => ({ ...ref(real, 'run', id), version: 0 })
  const cite = (id: string, favors: string) => ({ ref: run(id), parts: { passages: null, statistics: null }, favors, by: ref(real, 'decision', 'x' + id) })
  const d = direction({ evidence: [{ observation: 'o', ref: run('r1'), ok: false, reasons: ['run_unavailable'] }, { observation: 'o', ref: run('r2'), ok: true, reasons: null }] })
  d.content.observations[0].evidence = [cite('r1', 'a'), cite('r2', 'a')]
  withDirection(d)
  await openDirection()
  expect(el('start-judged').textContent).toMatch(/r1 · 支持「自主感下降」.*r2 · 支持「自主感下降」/)
  const counts = [...el('start-counts').querySelectorAll('p')].map(p => p.textContent)
  expect(counts).toEqual(['r2 · 支持「自主感下降」', 'r1 · 现在不算 · 找不到可用的运行'])
})

test('来源登记没有收到答复时锁住题名，只用原请求再问，不说没有导入', async () => {
  const picked = file('a.pdf', 10)
  let made: Record<string, unknown> | undefined
  answer = (path, body) => {
    if (path === 'papers') return { files: [picked], skipped: [] }
    if (path === '/v1/library/uploads') return { upload_id: 'upload-1', received: [], bytes: 0, size: 0 }
    if (path !== '/v1/library/sources') return path === '/v1/starts' ? put(body) : {}
    if (made) return { ref: ref(body.study as StudyId, 'source', 's1'), content: body }
    made = body
    return lost
  }
  await show()
  await press(el('start-kind-literature'))
  await press(el('start-pick-papers'))
  await type('start-paper-title', '回复速度')
  await press(el('start-save'))
  await until(() => !!all('start-unanswered').length)
  expect(document.body.textContent).toContain('还不清楚是否导入了')
  expect(document.body.textContent).not.toContain('没有导入 ·')
  expect(el('start-unanswered').textContent).toContain('a.pdf《回复速度》')
  expect(el('start-paper-title').matches(':disabled')).toBe(true)
  await reopen()
  expect(writes.filter(w => w.path === '/v1/library/sources').map(w => w.body)).toEqual([made, made])
  expect(el('start-waiting').textContent).toMatch(/导入文献 · 研究 s-.*（真实研究） · a\.pdf《回复速度》 · 核心已确认/)
})

test('同一个文件换了题名时说明库里已有的那一份，由研究者决定', async () => {
  tree = { ...runs, studies: [{ ...(runs as unknown as Tree).studies[0], id: 'reply', synthetic: false }] } as unknown as Tree
  olds['/v1/library/sources' + q(real)] = { sources: [source('s1', '旧题名', 'preprint', 'sha-a.pdf')], works: null, unread: [] }
  answer = (path, body) => path === 'papers' ? { files: [file('a.pdf', 10)], skipped: [] }
    : path === '/v1/library/uploads' ? { upload_id: 'upload-1', received: [0], bytes: 10, size: 10 }
      : path === '/v1/library/sources' ? { ref: ref(real, 'source', 's1', 2), content: body } : path === '/v1/starts' ? lost : {}
  await show()
  await pick('study:reply/false')
  await press(el('start-attach'))
  await press(el('start-kind-literature'))
  await press(el('start-pick-papers'))
  await type('start-paper-title', '新题名')
  await press(el('start-save'))
  await until(() => !!all('start-paper-there').length)
  expect(el('start-paper-there').textContent).toContain('《旧题名》 · 预印本 · v1')
  expect(el('start-save').disabled).toBe(true)
  expect(writes.some(w => w.path === '/v1/library/sources' || w.path === '/v1/starts')).toBe(false)
  await press(button('按我填的改过再导入'))
  await press(el('start-save'))
  await until(() => writes.some(w => w.path === '/v1/starts'))
  expect(writes.find(w => w.path === '/v1/library/sources')!.body).toMatchObject({ id: 's1', base_version: 1, title: '新题名', edition: 'other', authors: ['甲'], file: { sha256: 'sha-a.pdf' } })
  expect(writes.at(-1)!.body).toMatchObject({ kind: 'literature', literature: [{ ref: ref(real, 'source', 's1', 2) }] })
  // The other answer takes what is there as it is.
  await press(button('不再追问'))
  expect(all('start-paper-done')).toHaveLength(1) // it is in, so nothing asks about it again
  await press(document.querySelector('[aria-label="不导入 a.pdf"]'))
  await press(el('start-pick-papers'))
  await press(el('start-save'))
  await until(() => !!all('start-paper-there').length)
  await press(button('用已有的'))
  expect(el<HTMLInputElement>('start-paper-title').value).toBe('旧题名')
  await press(el('start-save'))
  await until(() => writes.filter(w => w.path === '/v1/starts').length === 2)
  expect(writes.filter(w => w.path === '/v1/library/sources')).toHaveLength(1)
  expect(writes.at(-1)!.body.literature).toEqual([{ ref: ref(real, 'source', 's1') }])
})

test('重开后登记资料的请求写明是登记资料，列出文件名', async () => {
  studies = [{ start: begun(real, '问题'), ideas: [], directions: [], sources: [] }]
  localStorage.setItem('ariadne.unanswered', JSON.stringify([{ id: 'a', method: 'POST', path: 'starts/reply/files', flat: true, body: { study: real, base_version: 1, files: [{ name: 'panel.csv', bytes: 1, sha256: 'a' }, { name: 'raw/b.csv', bytes: 1, sha256: 'b' }] } }]))
  answer = () => lost
  await show()
  expect(el('start-waiting').textContent).toContain('登记资料 · 研究 reply（真实研究） · panel.csv、raw/b.csv · 没有收到答复')
  await press(el('start-edit'))
  expect(all('start-waiting')).toHaveLength(0) // the form itself tells of it now
  expect([...el('start-files').querySelectorAll('b')].map(b => b.textContent)).toEqual(['panel.csv', 'raw/b.csv'])
  expect(el('start-add-files').matches(':disabled')).toBe(true)
})

test('收到的块和文件对不上时换一个上传重来，不会一直卡住', async () => {
  const picked = file('b.pdf', chunkSize + 5)
  answer = (path, body) => {
    if (path === 'papers') return { files: [picked], skipped: [] }
    if (path === '/v1/library/uploads') return writes.filter(w => w.path === path).length === 1 ? { upload_id: 'upload-1', received: [0], bytes: 5, size: chunkSize + 5 }
      : { upload_id: 'upload-2', received: [], bytes: 0, size: chunkSize + 5 }
    if (path === '/v1/library/sources') return { ref: ref(body.study as StudyId, 'source', 's1'), content: body }
    return path === '/v1/starts' ? put(body) : {}
  }
  await show()
  await press(el('start-kind-literature'))
  await press(el('start-pick-papers'))
  await press(el('start-save'))
  await until(() => writes.some(w => w.path === '/v1/starts'))
  const uploads = writes.filter(w => w.path === '/v1/library/uploads')
  expect(new Set(uploads.map(w => w.body.request_id)).size).toBe(2)
  expect(writes.filter(w => w.path === 'b.pdf').map(w => w.body)).toEqual([{ upload_id: 'upload-2', index: 0 }, { upload_id: 'upload-2', index: 1 }])
  expect(writes.some(w => w.path === '/v1/library/uploads/upload-1/finish')).toBe(false)
})

test('没有观察的起点要先写看到了什么，才能列竞争解释', async () => {
  const start = begun(real, '', { kind: 'data', data: [{ name: 'a.csv', bytes: 1, sha256: 'a', status: 'not_parsed' }], phenomenon: { ...complete, observation: '', state: 'note' } })
  studies = [{ start, ideas: [], directions: [], sources: [] }]
  await show()
  await pick('study:reply/false')
  expect(el('start-direction').disabled).toBe(true)
  expect(el('start-wanting').textContent).toContain('看到了什么')
  await press(el('start-edit'))
  await type('start-seen', '有人抱怨被代选')
  answer = (_, body) => studies[0].start = { ...start, ref: ref(real, 'start', 'start', 2), content: { ...start.content, phenomenon: { ...body.phenomenon as object, state: 'complete' } as Start['phenomenon'] } }
  await press(el('start-revise'))
  expect(writes.at(-1)!.body).toMatchObject({ original: '', phenomenon: { observation: '有人抱怨被代选', scene: '选择页' } })
  expect(el('start-direction').disabled).toBe(false)
})

test('新研究的编号只收运行声明认得的', async () => {
  await show()
  await type('start-text', '一句')
  for (const [id, good] of [['abc_1', false], ['a.b', false], ['-a', false], ['a'.repeat(49), false], ['a'.repeat(48), true], ['a-1', true]] as const) {
    await type('start-id', id)
    expect(el('start-save').disabled, id).toBe(!good)
  }
})

// ---- What stands on screen, what is locked and what is sent are one and the same.
const some = (study: StudyId, original: string, more: Partial<Start> = {}, version = 1) => ({ start: begun(study, original, more, version), ideas: [], directions: [], sources: [] })
const five = { subject: null, comparison: null, expected_difference: null, time_order: null, missing_evidence: null }
const shut = (id: string) => el(id).matches(':disabled')
const waitingFor = (name: string) => all('start-waiting-one').find(e => e.textContent!.includes(name))

test('一笔待答请求的研究、用途、对象、草稿和路径有一项不同，就不属于这张表单', () => {
  const place = { use: 'revise' as const, target: 'study:reply/false', form: 'start.reply/false' }
  const sent = { id: 'r', method: 'POST' as const, path: 'starts', body: { study: real, base_version: 1 }, place }, at = placeOf(sent)
  expect(belongs(sent, at)).toBe(true)
  for (const other of [{ use: 'new' as const }, { target: 'study:reply/true' }, { form: 'start.new' }, { path: 'ideas' }]) {
    expect(belongs(sent, { ...at, ...other }), JSON.stringify(other)).toBe(false)
  }
})

test('修改起点没有答复时，同编号的新建表单不受影响，待答清单写明是哪一笔', async () => {
  studies = [some(real, '原来的一句')]
  await show()
  await press(el('start-edit'))
  await type('start-question-subject', '应聘者')
  answer = () => lost
  await press(el('start-revise'))
  await press(el('start-back'))
  await press(el('start-new'))
  await type('start-id', 'reply')
  await type('start-text', '另一个研究的一句')
  expect(shut('start-text')).toBe(false)
  expect(el<HTMLTextAreaElement>('start-text').value).toBe('另一个研究的一句')
  expect(all('start-unanswered')).toHaveLength(0)
  const item = waitingFor('修改研究的起点 · 研究 reply（真实研究） · 原来的一句')!
  expect(item.textContent).toContain('研究对象 应聘者')
  await press([...item.querySelectorAll('button')].find(b => b.textContent === '用原请求再问一次'))
  expect(writes).toHaveLength(2)
  expect(writes[1]).toEqual(writes[0])
})

test('新建没有答复而起点已经在时，修改表单照常能改，再问的不是它', async () => {
  await show()
  await type('start-text', '新建时的一句')
  await type('start-id', 'reply')
  answer = () => lost
  await press(el('start-save'))
  studies = [some(real, '新建时的一句', { question: { ...five, subject: '别人写的' } }, 2)]
  answer = () => lost
  await reopen()
  await press(el('start-edit'))
  expect(all('start-unanswered')).toHaveLength(0)
  expect(waitingFor('新建研究的起点 · 研究 reply（真实研究） · 新建时的一句')).toBeTruthy()
  await type('start-question-comparison', '与谁比')
  await press(el('start-revise'))
  expect(writes.at(-1)!.body).toMatchObject({ base_version: 2, question: { subject: '别人写的', comparison: '与谁比' } })
  expect(el('start-unanswered')).toBeTruthy()
  expect(all('start-waiting-one')).toHaveLength(1)
})

test('合成研究的待答请求不锁同编号的真实研究', async () => {
  studies = [some(real, '真实的'), some(practice, '练习的')]
  await show()
  await pick('study:reply/true')
  await press(el('start-edit'))
  await type('start-scene', '练习的场景')
  answer = () => lost
  await press(el('start-revise'))
  await press(el('start-back'))
  await pick('study:reply/false')
  await press(el('start-edit'))
  expect(shut('start-scene')).toBe(false)
  expect(el<HTMLInputElement>('start-scene').value).toBe('')
  expect(waitingFor('研究 reply（合成样例）')).toBeTruthy()
})

// ---- Only what the latest good reading got can be written on.
test('起点被拒绝后读不到新版时，草稿留着，不能保存，读到并看过才行', async () => {
  const at = '/v1/starts' + q(real)
  for (const [name, close, open] of [
    ['读不到这一项', () => { leftOut = { [at]: [{ id: 'start', ...damaged }] }; studies[0].start = null as never }, () => { leftOut = {} }],
    ['暂扣', () => { withheld = [at] }, () => { withheld = [] }], ['出错', () => { broken = { [at]: '读不到' } }, () => { broken = {} }]
  ] as [string, () => void, () => void][]) {
    localStorage.clear()
    writes = []
    studies = [some(real, '问题')]
    await reopen()
    await pick('study:reply/false')
    await press(el('start-edit'))
    await type('start-scene', '我填的场景')
    const listed = olds['/v1/starts'] = { studies: [{ study: real, start: ref(real, 'start', 'start'), text: '问题', has_runs: false }], unread: [] }
    answer = () => { close(); return stale }
    await press(el('start-revise'))
    expect(el('start-revise').disabled, name).toBe(true)
    expect(el('start-base-unread').textContent, name).toContain('读到之前不能保存')
    expect(el<HTMLInputElement>('start-scene').value, name).toBe('我填的场景')
    expect(shut('start-pick-data'), name).toBe(true) // files would build on the same version
    await press(el('start-revise'))
    expect(writes, name).toHaveLength(1)
    open()
    studies[0] = some(real, '问题', { question: { ...five, subject: '别人写的' } }, 2)
    await press(button('重读'))
    expect(el('start-revise').disabled, name).toBe(true)
    await press(button('看过 v2 了，按我填的保存成下一版'))
    answer = () => lost
    await press(el('start-revise'))
    expect(writes[1].body, name).toMatchObject({ base_version: 2, phenomenon: { scene: '我填的场景' } })
    expect(listed.studies).toHaveLength(1)
  }
})

test('方向被拒绝后清单暂扣时不能保存，待答的原请求仍能再问', async () => {
  const d = direction()
  withDirection(d)
  await openDirection()
  await press(el('start-direction-edit'))
  await type('start-explanation-0', '我改的解释')
  answer = () => { withheld = ['/v1/directions' + q(real)]; return stale }
  await press(el('start-direction-save'))
  expect(el('start-direction-save').disabled).toBe(true)
  expect(el('start-base-unread')).toBeTruthy()
  await press(el('start-direction-save'))
  expect(writes).toHaveLength(1)
  withheld = []
  studies[0].directions = [{ ...d, ref: ref(real, 'direction', 'd-1', 2) }]
  await press(button('重读'))
  await press(button('看过 v2 了，按我填的保存成下一版'))
  answer = () => lost
  await press(el('start-direction-save'))
  // Without an answer the very same request may go out again, whatever can be read.
  withheld = ['/v1/directions' + q(real)]
  await press(button('用原请求再问一次'))
  expect(writes).toHaveLength(3)
  expect(writes[2]).toEqual(writes[1])
})

test('想法这次没有读到时不能换用途', async () => {
  studies = [{ ...some(real, '问题'), ideas: [thought(real, 'i-1', 'study:reply/false')] }]
  await show()
  await pick('study:reply/false/idea/i-1')
  answer = () => { broken = { ['/v1/ideas' + q(real)]: '读不到' }; return stale }
  await press(el('idea-kind-note'))
  await press(el('idea-kind-ask'))
  expect(writes).toHaveLength(1)
  expect(el('tree-dock').textContent).toContain('读到之前不能改用途')
})

test('先读到、后来又读不到的起点、方向和想法只给人看，不能在上面保存', async () => {
  const kept = JSON.stringify([{ id: 'x', method: 'POST', path: 'ideas', flat: true, body: { study: real, id: '', base_version: 0, text: '待确认的', node: 'study:reply/false', kind: 'note', anchor: ref(real, 'start', 'start') } }])
  const again = async (path: string) => {
    answer = (_, body) => { broken = { [path + q(real)]: '读不到' }; return { ref: ref(real, 'idea', 'i-9'), content: body } }
    await press([...waitingFor('待确认的')!.querySelectorAll('button')].find(b => b.textContent === '用原请求再问一次'))
  }
  const begin = async () => {
    localStorage.clear()
    broken = {}
    withDirection(direction())
    studies[0].ideas = [thought(real, 'i-1', 'study:reply/false')]
    localStorage.setItem('ariadne.unanswered', kept)
    answer = () => lost
    await reopen()
    await until(() => !!waitingFor('待确认的'))
  }
  await begin()
  await pick('study:reply/false')
  await press(el('start-edit'))
  await type('start-scene', '我填的场景')
  expect(el('start-revise').disabled).toBe(false)
  await again('/v1/starts')
  expect(el('start-revise').disabled).toBe(true)
  expect(el<HTMLInputElement>('start-scene').value).toBe('我填的场景')
  await begin()
  await openDirection()
  await press(el('start-direction-edit'))
  await type('start-explanation-0', '我改的解释')
  expect(el('start-direction-save').disabled).toBe(false)
  await again('/v1/directions')
  expect(el('start-direction-save').disabled).toBe(true)
  // Without an answer the form is about its own request. What can be read matters after that.
  await begin()
  await openDirection()
  await press(el('start-direction-edit'))
  await press(el('start-direction-save'))
  await again('/v1/directions')
  expect(el('start-unanswered')).toBeTruthy()
  expect(all('start-base-unread')).toHaveLength(0)
  await begin()
  await pick('study:reply/false/idea/i-1')
  await again('/v1/ideas')
  const sent = writes.length
  await press(el('idea-kind-note'))
  expect(writes).toHaveLength(sent)
  expect(el('tree-dock').textContent).toContain('读到之前不能改用途')
})

// ---- Before somebody agrees, all that would be replaced is there.
test('现象起点的新版补了五栏时，确认之前五栏都看得到', async () => {
  studies = [some(real, '有人抱怨被代选', { kind: 'phenomenon', phenomenon: complete })]
  await show()
  await press(el('start-edit'))
  await type('start-scene', '我填的场景')
  answer = () => {
    studies[0] = some(real, '有人抱怨被代选', { kind: 'phenomenon', phenomenon: { ...complete, falsifiers: ['新加的条件'] }, question: { ...five, subject: '应聘者', comparison: '自选与代选' } }, 2)
    return stale
  }
  await press(el('start-revise'))
  const shown = el('start-newer').textContent!
  for (const x of ['研究对象 应聘者', '与什么比较 自选与代选', '预期的差异 待补', '时间先后 待补', '还缺的证据 待补', '观察 有人抱怨被代选', '场景 选择页', '新加的条件']) expect(shown).toContain(x)
  expect(el('start-revise').textContent).toBe('保存成下一版')
  await press(button('看过 v2 了，按我填的保存成下一版'))
  expect(el('start-revise').textContent).toBe('保存成 v3')
})

test('方向的新版换了现象时，确认之前两版现象都写明，读不到就不能确认', async () => {
  const d = direction(), seen = (version: number, scene: string) => whole(real, version, { phenomenon: { ...complete, scene } })
  studies = [{ start: whole(real), ideas: [], directions: [d], sources: [] }]
  await openDirection()
  await press(el('start-direction-edit'))
  await type('start-explanation-0', '我改的解释')
  old(real, whole(real))
  const second = '/v1/starts' + q(real) + '&id=start&version=2'
  broken = { [second]: '读不到' }
  answer = () => {
    studies[0] = { ...studies[0], start: seen(3, '第三版的场景'), directions: [{ ...d, ref: ref(real, 'direction', 'd-1', 2), content: { ...d.content, phenomenon: ref(real, 'start', 'start', 2) } }] }
    return stale
  }
  await press(el('start-direction-save'))
  const agree = () => button('看过 v2 了，按我填的保存成下一版')!
  expect(el('start-direction-newer').textContent).toContain('它按现象 v2，你填的按现象 v1')
  expect(agree().disabled).toBe(true)
  broken = {}
  old(real, seen(2, '第二版的场景'))
  await press([...el('start-direction-newer').querySelectorAll('button')].find(b => b.textContent === '重读'))
  expect(el('start-direction-newer').textContent).toContain('第二版的场景')
  expect(agree().disabled).toBe(false)
  // A third version arrives before anything is saved, so what was agreed to is void.
  await press(agree())
  answer = () => {
    studies[0].directions = [{ ...studies[0].directions[0], ref: ref(real, 'direction', 'd-1', 3) }]
    return stale
  }
  await press(el('start-direction-save'))
  expect(writes[1].body).toMatchObject({ base_version: 2, phenomenon: { version: 1 } })
  expect(el('start-direction-save').disabled).toBe(true)
  expect(button('看过 v3 了，按我填的保存成下一版')).toBeTruthy()
})

test('同一版本号换了内容时，看过的不算看过这一份', async () => {
  studies = [some(real, '问题')]
  await show()
  await press(el('start-edit'))
  await type('start-scene', '我填的场景')
  studies[0].start = { ...studies[0].start, ref: { ...studies[0].start.ref, sha256: '另一份' } }
  await press(el('start-back'))
  await reopen()
  await press(el('start-edit'))
  expect(el('start-revise').disabled).toBe(true)
  expect(el('start-outdated')).toBeTruthy()
})

test('登记资料时别人先登记了同名文件，看过大小和摘要才能换掉', async () => {
  const row = (sha256: string, bytes: number) => ({ name: 'a.csv', bytes, sha256, status: 'not_parsed' })
  studies = [some(real, '问题')]
  await show()
  await press(el('start-edit'))
  answer = path => {
    if (path === 'data') return { files: [{ name: 'a.csv', bytes: 2048, sha256: 'bbbbbbbbbbbb' }], skipped: [] }
    studies[0].start = begun(real, '问题', { data: [row('aaaaaaaaaaaa', 512)] }, 2)
    return stale
  }
  await press(el('start-pick-data'))
  await press(el('start-add-files'))
  expect(writes.at(-1)).toMatchObject({ path: '/v1/starts/reply/files', body: { base_version: 1 } })
  const sent = writes.length
  expect(el('start-files-outdated').textContent).toMatch(/起点是 v1，现在已经是 v2.*512 字节 · 摘要 aaaaaaaa → 换成 2\.0 KB · 摘要 bbbbbbbb/)
  expect(el('start-add-files').disabled).toBe(true)
  await press(el('start-add-files'))
  expect(writes).toHaveLength(sent)
  // What was agreed to is this version. Another one asks again.
  await press(button('看过了，按我选的登记'))
  answer = () => {
    studies[0].start = begun(real, '问题', { data: [row('cccccccccccc', 512)] }, 3)
    return stale
  }
  await press(el('start-add-files'))
  expect(writes.at(-1)!.body).toMatchObject({ base_version: 2 })
  expect(el('start-files-outdated').textContent).toContain('摘要 cccccccc')
  expect(el('start-add-files').disabled).toBe(true)
})

// ---- What was decided about a file holds for what was on screen.
const library = (study: StudyId, sources: unknown[], unread: unknown[] = []) => { olds['/v1/library/sources' + q(study)] = { sources, works: null, unread } }
const paper = (study: StudyId, id: string, title: string, version = 1) => ({ ...source(id, title, 'preprint', 'sha-a.pdf'), ref: ref(study, 'source', id, version) })
const bringing = (path: string, body: Record<string, unknown>): unknown => path === 'papers' ? { files: [file('a.pdf', 10)], skipped: [] }
  : path === '/v1/library/uploads' ? { upload_id: 'upload-1', received: [0], bytes: 10, size: 10 }
    : path === '/v1/library/sources' ? { ref: ref(body.study as StudyId, 'source', String(body.id || 's-new'), Number(body.base_version) + 1), content: body } : path === '/v1/starts' ? lost : {}
const entered = () => writes.filter(w => w.path === '/v1/library/sources')
async function chooseFor(id: string, title = '新题名') {
  await show()
  await press(el('start-kind-literature'))
  await type('start-id', id)
  await press(el('start-pick-papers'))
  await type('start-paper-title', title)
  await press(el('start-save'))
  await until(() => !!all('start-paper-there').length || !!all('start-paper-unread').length)
}

test('改过再导入的决定不带到同编号的另一个研究', async () => {
  library(real, [paper(real, 's-a', '甲本旧题')])
  library(practice, [paper(practice, 's-b', '乙本旧题')])
  answer = bringing
  await chooseFor('reply')
  expect(el('start-paper-there').textContent).toContain('甲本旧题')
  await press(button('按我填的改过再导入'))
  await press(el('start-synthetic'))
  expect(document.body.textContent).not.toContain('甲本旧题')
  expect(all('start-paper')).toHaveLength(1) // the file stays chosen
  await press(el('start-save'))
  await until(() => !!all('start-paper-there').length)
  expect(el('start-paper-there').textContent).toContain('乙本旧题')
  expect(entered()).toEqual([])
  await press(el('start-real'))
  await press(el('start-save')) // back in the first study it is asked again as well
  await until(() => !!all('start-paper-there').length)
  expect(entered()).toEqual([])
})

test('换到合成样例再换回来，之前对文件的决定要重新问', async () => {
  library(real, [paper(real, 's-a', '甲本旧题')])
  answer = bringing
  await chooseFor('reply')
  await press(button('按我填的改过再导入'))
  await press(el('start-synthetic'))
  await press(el('start-real'))
  await press(el('start-save'))
  await until(() => !!button('按我填的改过再导入'))
  expect(entered()).toEqual([])
})

test('库里那一份的版本号没变而内容换了时，之前的决定要重新问', async () => {
  library(real, [paper(real, 's-a', '甲本旧题')])
  answer = bringing
  await chooseFor('reply')
  await press(button('按我填的改过再导入'))
  const other = paper(real, 's-a', '丁本旧题')
  library(real, [{ ...other, ref: { ...other.ref, sha256: 'another' } }])
  await press(el('start-save'))
  await until(() => document.body.textContent!.includes('丁本旧题'))
  expect(entered()).toEqual([])
})

test('再问之后得到的来源记在草稿里，关窗后不用重选文件', async () => {
  answer = (path, body) => path === '/v1/library/sources' ? lost : bringing(path, body)
  library(real, [])
  await show()
  await press(el('start-kind-literature'))
  await type('start-id', 'reply')
  await press(el('start-pick-papers'))
  await press(el('start-save'))
  await until(() => !!all('start-unanswered').length)
  answer = bringing
  await press(button('用原请求再问一次'))
  await until(() => !all('start-unanswered').length)
  await reopen()
  await press(el('start-kind-literature'))
  expect(el('start-paper-done').textContent).toContain('已经在库里')
  expect(all('start-paper-again')).toHaveLength(0)
})

test('决定之后换成另一篇同样的文件，或者读不到的变了，都要重新问', async () => {
  library(real, [paper(real, 's-a', '甲本旧题')])
  answer = bringing
  await chooseFor('reply')
  await press(button('按我填的改过再导入'))
  library(real, [paper(real, 's-b', '丙本旧题')], [{ id: 's-a', ...damaged }])
  await press(el('start-save'))
  await until(() => document.body.textContent!.includes('丙本旧题'))
  expect(entered()).toEqual([])
  library(real, [], [{ id: 's-a', ...damaged }])
  await press(button('按我填的改过再导入'))
  await press(el('start-save'))
  await until(() => !!all('start-paper-unread').length)
  expect(entered()).toEqual([])
  await press(button('确定不在里面，照样导入'))
  library(real, [], [{ id: 's-c', ...damaged }]) // another one now
  await press(el('start-save'))
  await until(() => !!button('确定不在里面，照样导入'))
  expect(entered()).toEqual([])
  await press(button('确定不在里面，照样导入'))
  await press(el('start-save'))
  await until(() => entered().length === 1)
  expect(entered()[0].body).toMatchObject({ study: real, id: '', base_version: 0, title: '新题名' })
})

test('导入停在哪一步都能接着做，重选同一个文件时题名和版本还在', async () => {
  const steps: Record<string, (path: string) => boolean> = { 建立上传: p => p === '/v1/library/uploads', 传一块: p => p === 'a.pdf', 收尾: p => p.endsWith('/finish'),
    登记来源: p => p === '/v1/library/sources', 建立起点: p => p === '/v1/starts' }
  for (const [name, at] of Object.entries(steps)) {
    localStorage.clear()
    writes = []
    studies = []
    let broke = false
    const good = (path: string, body: Record<string, unknown>) => path === '/v1/library/uploads' ? { upload_id: 'upload-1', received: broke && name !== '建立上传' && name !== '传一块' ? [0] : [], bytes: broke && name !== '建立上传' && name !== '传一块' ? 10 : 0, size: 10 }
      : path === '/v1/starts' ? put(body) : bringing(path, body)
    answer = (path, body) => { if (at(path)) { broke = true; return lost } return good(path, body) }
    await reopen()
    await press(el('start-kind-literature'))
    await press(el('start-pick-papers'))
    await type('start-paper-title', '自己起的题名')
    await type('start-paper-edition', 'published')
    await press(el('start-save'))
    await until(() => broke && !all('start-busy').length)
    const study = writes.find(w => w.path === '/v1/library/uploads')!.body.study
    // Where the file is must not outlive the window.
    const box = Object.entries(localStorage).filter(([k]) => k.startsWith('ariadne.import.'))
    expect(box, name).toHaveLength(1)
    expect(box[0][1], name).not.toContain('handle')
    answer = good
    await reopen()
    if (name !== '建立起点') {
      await press(el('start-kind-literature'))
      expect(el<HTMLInputElement>('start-paper-title').value, name).toBe('自己起的题名')
      await press(el('start-pick-papers'))
      expect(el<HTMLInputElement>('start-paper-title').value, name).toBe('自己起的题名')
      expect(el<HTMLSelectElement>('start-paper-edition').value, name).toBe('published')
      await press(el('start-save'))
    }
    await until(() => studies.length === 1)
    expect(writes.at(-1)!.body, name).toMatchObject({ study, kind: 'literature', literature: [{ ref: { id: 's-new' } }] })
    expect(new Set(entered().map(w => w.body.request_id)).size, name).toBe(1)
    expect(entered()[0].body, name).toMatchObject({ title: '自己起的题名', edition: 'published' })
    await until(() => !Object.keys(localStorage).some(k => k.startsWith('ariadne.import.')))
  }
})

// ---- One study that is read again must not leave another one unread.
test('只重读一个研究时，还没读过的研究也会读到，先后都一样', async () => {
  for (const order of [[0, 1], [1, 0]]) {
    localStorage.clear()
    studies = [some(real, '真实的'), { ...some(practice, '练习的'), ideas: [thought(practice, 'i-1', 'study:reply/true')] }]
    localStorage.setItem('ariadne.unanswered', JSON.stringify([{ id: 'x', method: 'POST', path: 'ideas', flat: true, body: { study: real, id: '', base_version: 0, text: '待确认的', node: 'study:reply/false', kind: 'note', anchor: ref(real, 'start', 'start') } }]))
    answer = (_, body) => ({ ref: ref(real, 'idea', 'i-9'), content: body })
    const lists: ReturnType<typeof later>[] = [], plain = request.getMockImplementation()!
    request.mockImplementation(async (method, path, body) => {
      const reply = await plain(method, path, body)
      if (method !== 'GET' || path !== '/v1/starts') return reply
      lists.push(later())
      await lists.at(-1)!.reply
      return reply
    })
    try {
      await reopen()
      await until(() => lists.length === 2)
      for (const i of order) await lists[i].give(undefined)
    } finally { request.mockImplementation(plain) }
    await pick('study:reply/true')
    expect(document.body.textContent, String(order)).not.toContain('正在读取起点')
    expect(node('study:reply/true/idea/i-1'), String(order)).toBeTruthy()
    expect(document.body.textContent).toContain('起点 v1')
  }
})

test('整份清单没有读到时，只重读一个研究也会把其余的读到；晚到的旧清单不盖掉新的', async () => {
  for (const early of ['failed', 'late']) {
    localStorage.clear()
    writes = []
    studies = [some(real, '真实的')]
    localStorage.setItem('ariadne.unanswered', JSON.stringify([{ id: 'x', method: 'POST', path: 'ideas', flat: true, body: { study: real, id: '', base_version: 0, text: '待确认的', node: 'study:reply/false', kind: 'note', anchor: ref(real, 'start', 'start') } }]))
    const first = later(), plain = request.getMockImplementation()!
    let lists = 0
    answer = (_, body) => {
      studies = [studies[0], { ...some(practice, '练习的'), ideas: [thought(practice, 'i-1', 'study:reply/true')] }]
      return { ref: ref(real, 'idea', 'i-9'), content: body }
    }
    request.mockImplementation(async (method, path, body) => {
      if (method !== 'GET' || path !== '/v1/starts') return plain(method, path, body)
      const mine = ++lists, reply = await plain(method, path, body)
      if (mine > 1) return reply
      if (early === 'failed') return lost
      await first.reply
      return { studies: [(reply as { studies: Listed[] }).studies[0]], unread: [] }
    })
    try {
      await reopen()
      await until(() => lists === 2)
      if (early === 'late') await first.give(undefined)
    } finally { request.mockImplementation(plain) }
    expect(node('study:reply/true'), early).toBeTruthy()
    await pick('study:reply/true')
    expect(document.body.textContent, early).toContain('起点 v1')
    expect(node('study:reply/true/idea/i-1'), early).toBeTruthy()
  }
})

// ---- What cannot be drawn is named, and the rest stays.
test('方向、起点和文献里缺了要显示的内容时，点名读不到，其余照常打开', async () => {
  const d = direction(), at = (id: string, more: object, outlook: object = {}) => ({ ...d, ref: ref(real, 'direction', id), content: { ...d.content, ...more }, outlook: { ...d.outlook, ...outlook } }) as Directed
  const [e, f] = d.content.explanations, [o] = d.content.observations
  const bad: [object, object?][] = [[{ searched: [null] }], [{ searched: [] }], [{ searched: [' '] }], [{ searched: [{ kind: 'search', id: 's' }] }], [{ gaps: [null] }],
    [{ explanations: [{ ...e, support: [null] }, f] }], [{ explanations: [{ ...e, predictions: [null] }, f] }], [{ observations: [{ ...o, evidence: [null] }] }], [{ observations: [{ ...o, evidence: [{ ref: null }] }] }],
    [{ observations: [{ ...o, measurable: null }] }], [{ next_test: { ...d.content.next_test, observations: [null] } }], [{ phenomenon: null }],
    [{}, { unusable: [null] }], [{}, { evidence: [{ observation: 'o', ref: null }] }], [{}, { theory: {} }], [{}, { supported: [null] }]]
  for (const [content, outlook] of bad) {
    studies = [{ start: whole(real), ideas: [], directions: [at('d-9', { ...content, stop_when: '损坏那条里的字' }, outlook), d], sources: [] }]
    const name = JSON.stringify([content, outlook])
    await reopen()
    await pick('study:reply/false')
    expect(el('tree-dock').textContent, name).toContain('方向（d-9）没有读到')
    expect(document.body.textContent, name).not.toContain('损坏那条里的字')
    await pick('study:reply/false/direction/d-1')
    await press(el('start-open-direction'))
    expect(el('start-stop').textContent, name).toBe('拿不到记录就停')
    await press(el('start-back'))
  }
  for (const more of [{ data: [{ name: 'a.csv', bytes: null, sha256: 'a' }] }, { data: [null] }, { literature: [null] }, { phenomenon: { ...complete, falsifiers: [null] } }, { question: { ...five, subject: 3 } }, { question: {} }] as unknown as Partial<Start>[]) {
    studies = [some(real, '问题', more)]
    await reopen()
    await pick('study:reply/false')
    expect(el('tree-dock').textContent, JSON.stringify(more)).toContain('起点没有读到')
    expect(all('start-edit')).toHaveLength(0)
  }
  studies = [{ ...some(real, '问题'), sources: [source('s1'), { ...source('s2'), content: { ...source('s2').content, year: '今年' } }, null] }]
  await reopen()
  expect(node('study:reply/false/papers')?.textContent).toContain('读到 1 篇 · 独立来源数无法核实')
})

test('一页画不出来时别的还在，草稿也在', async () => {
  const quiet = vi.spyOn(console, 'error').mockImplementation(() => undefined)
  studies = [some(real, '问题')]
  // A draft that no form of this program could have written.
  localStorage.setItem('ariadne.start.reply/false', JSON.stringify({ v: { base: 1, v: { five: null, scene: '填过的' } } }))
  await show()
  await press(el('start-edit'))
  expect(el('page-broken').textContent).toContain('这一页没能显示')
  await press(button('回科技树'))
  expect(node('study:reply/false')).toBeTruthy()
  expect(localStorage.getItem('ariadne.start.reply/false')).toContain('填过的')
  quiet.mockRestore()
})

test('文献清单有一篇读不到时，核心给了篇数也不照写', async () => {
  studies = [{ ...some(real, '问题'), sources: [source('s1')] }]
  olds['/v1/library/sources' + q(real)] = { sources: [source('s1')], works: { articles: 2, independent: 1 }, unread: [{ id: 's2', ...damaged }] }
  await show()
  const papers = node('study:reply/false/papers')!
  expect(papers.textContent).toContain('读到 1 篇 · 独立来源数无法核实')
  expect(papers.textContent).not.toContain('2 篇')
  await pick('study:reply/false/papers')
  expect(el('tree-dock').textContent).toContain('独立来源数无法核实')
})

// ---- One rule for what a phenomenon still lacks.
test('和原话相同的观察不清空：核心标完整的照算，标笔记的提示确认', async () => {
  const same = '回复越快抱怨越少'
  studies = [some(real, same, { kind: 'data', data: [{ name: 'a.csv', bytes: 1, sha256: 'a', status: 'not_parsed' }], phenomenon: { ...complete, observation: same } })]
  await show()
  await pick('study:reply/false')
  expect(el('start-direction').disabled).toBe(false)
  await press(el('start-edit'))
  expect(el<HTMLTextAreaElement>('start-seen').value).toBe(same)
  expect(all('start-copied')).toHaveLength(0)
  studies = [some(practice, same, { phenomenon: { scene: '', observation: same, falsifiers: [], state: 'note' } })]
  await reopen()
  await pick('study:reply/true')
  expect(el('start-wanting').textContent).toContain('在什么场景、至少一条否定条件')
  await press(el('start-edit'))
  expect(el<HTMLTextAreaElement>('start-seen').value).toBe(same)
  expect(el('start-copied')).toBeTruthy()
  await type('start-scene', '选择页')
  expect(el('start-revise').disabled).toBe(false) // still a note, whatever it says
  await type('start-falsifiers', '慢回复也不抱怨')
  expect(el('start-revise').disabled).toBe(true)
  await press(el('start-sure'))
  answer = () => lost
  await press(el('start-revise'))
  expect(writes[0].body).toMatchObject({ phenomenon: { observation: same, scene: '选择页', falsifiers: ['慢回复也不抱怨'] } })
})

test('现象不齐的一版不能写进方向，新建、修改和换过去都一样，页面照常打开', async () => {
  const lacking: [string, Partial<Start>][] = [['没有现象', { kind: 'question', phenomenon: null }], ['没有场景', { phenomenon: { ...complete, scene: ' ', state: 'note' } }],
    ['否定条件是空的', { phenomenon: { ...complete, falsifiers: [' '], state: 'note' } }]]
  for (const [name, more] of lacking) {
    // The direction is about a whole one, and the newer one is not.
    studies = [{ start: whole(real, 2, more), ideas: [], directions: [direction()], sources: [] }]
    old(real, whole(real))
    await reopen()
    await pick('study:reply/false')
    expect(el('start-direction').disabled, name).toBe(true)
    expect(el('start-wanting').textContent, name).toContain(name === '没有场景' ? '在什么场景' : '至少一条否定条件')
    await openDirection()
    await press(el('start-direction-edit'))
    expect(button('改按 v2')!.disabled, name).toBe(true)
    expect(el('start-phenomenon-newer').textContent, name).toContain('这一版的现象还不齐')
    expect(el('start-direction-save').disabled, name).toBe(false)
    answer = () => lost
    await press(el('start-direction-save'))
    expect(writes.at(-1)!.body.phenomenon, name).toEqual(ref(real, 'start', 'start'))
    localStorage.clear()
    // And here the one that it is about lacks something.
    studies = [{ start: whole(real, 1, more), ideas: [], directions: [direction()], sources: [] }]
    await reopen()
    await openDirection()
    await press(el('start-direction-edit'))
    expect(el('start-direction-save').disabled, name).toBe(true)
    expect(el('start-lacking').textContent, name).toContain('现象里')
  }
})

test('研究编号长到两百个字也读得到、改得了、登记得了', async () => {
  const long = { id: 'A.' + 'b_'.repeat(99), synthetic: false }
  studies = [some(long, '问题')]
  await show()
  await press(el('start-edit'))
  await type('start-scene', '场景')
  answer = () => studies[0].start = begun(long, '问题', {}, 2)
  await press(el('start-revise'))
  expect(writes[0].body.study).toEqual(long)
  await press(el('start-edit'))
  answer = path => path === 'data' ? { files: [{ name: 'a.csv', bytes: 1, sha256: 'a' }], skipped: [] } : lost
  await press(el('start-pick-data'))
  await press(el('start-add-files'))
  expect(writes.at(-1)).toMatchObject({ path: '/v1/starts/' + long.id + '/files', body: { base_version: 2 } })
})

// ---- The last round: decisions, what a form does not show, first references, parts, keys.
test('决定导入之后改了题名或版本，要重新问，不会按旧的决定导入', async () => {
  for (const how of ['用已有的', '按我填的改过再导入']) for (const [id, value] of [['start-paper-title', '又改的题名'], ['start-paper-edition', 'correction']]) {
    localStorage.clear()
    writes = []
    library(real, [paper(real, 's-a', '甲本旧题')])
    answer = bringing
    await reopen()
    await chooseFor('reply')
    await press(button(how))
    expect(el('start-save').disabled, how).toBe(false)
    await type(id, value)
    expect(button(how), how).toBeTruthy()
    expect(el('start-save').disabled, how).toBe(true)
    await press(el('start-save'))
    expect(entered(), how).toEqual([])
    expect(writes.some(w => w.path === '/v1/starts'), how).toBe(false)
    await press(button('按我填的改过再导入'))
    await press(el('start-save'))
    await until(() => writes.some(w => w.path === '/v1/starts'))
    expect(entered(), how).toHaveLength(1)
    expect(entered()[0].body, how).toMatchObject({ id: 's-a', base_version: 1, [id === 'start-paper-title' ? 'title' : 'edition']: value })
  }
})

test('决定用已有的之后，库里换了版本或换了一份同名的，要重新问，只引用重新选定的', async () => {
  for (const [name, now] of Object.entries({ 新版本: paper(real, 's-a', '甲本旧题', 2), 另一份: paper(real, 's-b', '甲本旧题') })) for (const closed of [false, true]) {
    localStorage.clear()
    writes = []
    library(real, [paper(real, 's-a', '甲本旧题')])
    answer = bringing
    await reopen()
    await chooseFor('reply')
    await press(button('用已有的'))
    if (closed) {
      await reopen()
      await press(el('start-pick-papers'))
    }
    library(real, [now])
    await press(el('start-save'))
    await until(() => !!button('用已有的') || writes.some(w => w.path === '/v1/starts'))
    expect(writes.some(w => w.path === '/v1/starts'), name + closed).toBe(false)
    expect(document.body.textContent, name).toContain('请重新决定')
    await press(button('用已有的'))
    await press(el('start-save'))
    await until(() => writes.some(w => w.path === '/v1/starts'))
    expect(writes.at(-1)!.body.literature, name).toEqual([{ ref: now.ref }])
    expect(entered()).toEqual([])
  }
})

test('决定照样导入之后，读不到的那篇读到了而且不是它，也要重新问', async () => {
  library(real, [], [{ id: 's-a', ...damaged }])
  answer = bringing
  await chooseFor('reply')
  await press(button('确定不在里面，照样导入'))
  library(real, [])
  await press(el('start-save'))
  await until(() => !!button('当作新的一篇导入') || !!entered().length)
  expect(entered()).toEqual([])
  await press(button('当作新的一篇导入'))
  await press(el('start-save'))
  await until(() => entered().length === 1)
  expect(entered()[0].body).toMatchObject({ id: '', base_version: 0, title: '新题名' })
})

test('决定只对当时填的题名和版本有效', async () => {
  const there = [paper(real, 's-a', '甲本旧题')], typed = { ...file('a.pdf', 10), kind: 'pdf', title: '先填的', edition: 'other', part: 0 }
  library(real, there)
  answer = bringing
  const question = { study: real, sha256: typed.sha256, there: there as never[], unread: [] }
  const given = { how: 'renew' as const, ref: there[0].ref, of: basis(question, typed) }
  for (const next of [{ title: '后填的' }, { edition: 'preprint' }])
    await expect(importPaper(real, 'test', { ...typed, ...next }, given, () => {})).rejects.toThrow('库里已经有这个文件')
  expect(entered()).toEqual([])
  await importPaper(real, 'test', typed, given, () => {})
  expect(entered()[0].body).toMatchObject({ id: 's-a', base_version: 1, title: '先填的' })
})

test('决定因为改了题名而失效，关窗重开后库里又没有这个文件，也要重新问', async () => {
  library(real, [paper(real, 's-a', '甲本旧题')])
  answer = bringing
  await chooseFor('reply')
  await press(button('用已有的'))
  await type('start-paper-title', '又改的题名')
  library(real, [])
  await reopen()
  await press(el('start-pick-papers'))
  await press(el('start-save'))
  await until(() => !!button('当作新的一篇导入') || !!entered().length)
  expect(entered()).toEqual([])
  await press(button('当作新的一篇导入'))
  await press(el('start-save'))
  await until(() => entered().length === 1)
  expect(entered()[0].body).toMatchObject({ id: '', base_version: 0, title: '又改的题名' })
})

test('从没问过而题名、版本和内容都相同时，直接用库里那一份', async () => {
  library(real, [paper(real, 's-a', 'a')])
  answer = bringing
  await show()
  await press(el('start-kind-literature'))
  await type('start-id', 'reply')
  await press(el('start-pick-papers'))
  await type('start-paper-edition', 'preprint')
  await press(el('start-save'))
  await until(() => writes.some(w => w.path === '/v1/starts'))
  expect(entered()).toEqual([])
  expect(writes.at(-1)!.body.literature).toEqual([{ ref: ref(real, 'source', 's-a') }])
})

test('只改了场景，别人校正过的观察不会被换回旧的', async () => {
  studies = [{ start: whole(real), ideas: [], directions: [], sources: [] }]
  await show()
  await pick('study:reply/false')
  await press(el('start-edit'))
  await type('start-scene', '我改的场景')
  answer = () => {
    studies[0].start = whole(real, 2, { phenomenon: { ...complete, observation: '校正过的观察' } })
    return stale
  }
  await press(el('start-revise'))
  expect(el('start-newer').textContent).toContain('校正过的观察')
  await press(button('看过 v2 了，按我填的保存成下一版'))
  answer = () => lost
  await press(el('start-revise'))
  expect(writes[1].body).toMatchObject({ base_version: 2, phenomenon: { scene: '我改的场景', observation: '校正过的观察' } })
})

test('只改了停止条件，新版换过的引文和检索引用照新版送出，确认前看得到引的是哪一段', async () => {
  const cite = (part: number) => [{ ref: ref(real, 'claim', 'c-1'), parts: { passages: [part], statistics: null } }], search = (id: string) => ref(real, 'search', id)
  const about = (version: number, support: ReturnType<typeof cite>, against: ReturnType<typeof cite> | null, searched: (Ref | string)[]): Directed => {
    const d = direction({}, { searched })
    return { ...d, ref: ref(real, 'direction', 'd-1', version), content: { ...d.content, explanations: d.content.explanations.map((e, i) => i ? e : { ...e, support, against }) } }
  }
  withDirection(about(1, cite(0), null, [search('j-1'), '两个数据库']))
  await openDirection()
  await press(el('start-direction-edit'))
  await type('start-stop-when', '我改的停止条件')
  answer = () => {
    studies[0].directions = [about(2, cite(1), cite(2), [search('j-2'), '两个数据库'])]
    return stale
  }
  await press(el('start-direction-save'))
  expect(el('start-direction-newer').textContent).toMatch(/1 条支持（c-1 v1 第 2 段引文） · 1 条反对（c-1 v1 第 3 段引文）/)
  await press(button('看过 v2 了，按我填的保存成下一版'))
  answer = () => lost
  await press(el('start-direction-save'))
  const sent = writes[1].body as unknown as Directed['content']
  expect(sent.stop_when).toBe('我改的停止条件')
  expect(sent.explanations[0]).toMatchObject({ support: cite(1), against: cite(2) })
  expect(sent.searched).toEqual([search('j-2'), '两个数据库'])
})

// A reading that fails after one that got everything. again makes the window read once more.
async function reread(fail: () => void) {
  answer = (_, body) => { fail(); return { ref: ref(real, 'idea', 'i-9'), content: body } }
  await press([...waitingFor('待确认的')!.querySelectorAll('button')].find(b => b.textContent === '用原请求再问一次'))
}
const asking = () => localStorage.setItem('ariadne.unanswered', JSON.stringify([{ id: 'x', method: 'POST', path: 'ideas', flat: true, body: { study: real, id: '', base_version: 0, text: '待确认的', node: 'study:reply/false', kind: 'note', anchor: ref(real, 'start', 'start') } }]))
const failing = (path: string) => ({ 出错: () => { broken = { [path]: '读不到' } }, 暂扣: () => { withheld = [path] } })
test('起点后来读不到时不能新写方向；读到新版后按新版写，已有的草稿不自行换版', async () => {
  for (const [name, fail] of Object.entries(failing('/v1/starts' + q(real)))) for (const begun of [false, true]) {
    localStorage.clear()
    broken = {}
    withheld = []
    writes = []
    studies = [{ start: whole(real), ideas: [], directions: [], sources: [] }]
    asking()
    answer = () => lost
    await reopen()
    await until(() => !!waitingFor('待确认的'))
    await pick('study:reply/false')
    await press(el('start-direction'))
    const words = [['start-explanation-0', '自主感下降'], ['start-explanation-1', '等待变久'], ['start-observation-0', '抱怨减少'], ['start-stop-when', '拿不到记录'], ['start-ranges', '两个数据库']]
    if (begun) for (const [id, text] of words) await type(id, text)
    if (begun) expect(el('start-direction-save').disabled, name).toBe(false)
    await reread(fail)
    expect(el('start-phenomenon-unread').textContent, name).toContain('现在读不到最新的现象')
    expect(shut('start-explanation-0'), name).toBe(!begun)
    if (begun) expect(el<HTMLTextAreaElement>('start-explanation-0').value, name).toBe('自主感下降')
    const sent = writes.length
    expect(el('start-direction-save').matches(':disabled'), name).toBe(true)
    await press(el('start-direction-save'))
    expect(writes, name).toHaveLength(sent)
    broken = {}
    withheld = []
    studies[0].start = whole(real, 2)
    old(real, whole(real))
    await press(el('start-phenomenon-unread').querySelector('button'))
    if (!begun) for (const [id, text] of words) await type(id, text)
    answer = () => lost
    await until(() => !el('start-direction-save').disabled)
    await press(el('start-direction-save'))
    expect(writes.at(-1)!.body.phenomenon, name).toEqual(ref(real, 'start', 'start', begun ? 1 : 2))
  }
})

test('起点或方向后来读不到时不能在上面新记想法；读到新版后挂在新版，已有的草稿不自行换版', async () => {
  const places = { start: ['/v1/starts', 'study:reply/false'], direction: ['/v1/directions', 'study:reply/false/direction/d-1'] } as const
  for (const [kind, [path, key]] of Object.entries(places)) for (const [name, fail] of Object.entries(failing(path + q(real)))) for (const begun of [false, true]) {
    localStorage.clear()
    broken = {}
    withheld = []
    writes = []
    withDirection(direction())
    asking()
    answer = () => lost
    await reopen()
    await until(() => !!waitingFor('待确认的'))
    await pick(key)
    await press(el('idea-add'))
    if (begun) await type('idea-text', '新的想法')
    await reread(fail)
    const at = kind + name + begun, sent = writes.length
    expect(el('idea-unread').textContent, at).toContain('读到之前不能记下')
    expect(el<HTMLTextAreaElement>('idea-text').value, at).toBe(begun ? '新的想法' : '')
    expect(el('idea-save').matches(':disabled'), at).toBe(true)
    await press(el('idea-save'))
    expect(writes, at).toHaveLength(sent)
    broken = {}
    withheld = []
    if (kind === 'start') studies[0].start = whole(real, 2)
    else studies[0].directions = [{ ...direction(), ref: ref(real, 'direction', 'd-1', 2) }]
    await press(el('idea-unread').querySelector('button'))
    if (!begun) await type('idea-text', '新的想法')
    answer = () => lost
    await press(el('idea-save'))
    expect(writes.at(-1)!.body.anchor, at).toEqual(ref(real, kind, kind === 'start' ? 'start' : 'd-1', begun ? 1 : 2))
  }
})

test('保存被拒绝说已有新版，又只读回旧的一版时，不能在旧的一版上新记想法', async () => {
  studies = [some(real, '问题')]
  await show()
  await press(el('start-edit'))
  await type('start-scene', '我填的场景')
  answer = () => stale // and the reading that follows is behind
  await press(el('start-revise'))
  await press(el('start-back'))
  await pick('study:reply/false')
  expect(el('idea-add').disabled).toBe(true)
  studies[0].start = begun(real, '问题', {}, 2)
  await reopen()
  await pick('study:reply/false')
  await press(el('idea-add'))
  await type('idea-text', '新的想法')
  answer = () => lost
  await press(el('idea-save'))
  expect(writes.at(-1)!.body.anchor).toEqual(ref(real, 'start', 'start', 2))
})

test('某一块没有答复之后改题名、换真实或合成、关窗重开，都只导入到眼前的研究，题名是眼前填的，没有重复', async () => {
  for (const what of ['改题名', '换成合成样例', '关窗重开'] as const) for (const arrived of [false, true]) {
    localStorage.clear()
    writes = []
    studies = []
    const at = what + (arrived ? ' 核心收到了' : ' 核心没有收到')
    // The core keeps the parts by upload, and tells one upload from another by its id.
    const got: Record<string, Set<number>> = {}, sum = (parts: Set<number>) => [...parts].reduce((n, i) => n + (i ? 5 : chunkSize), 0)
    let dead = true
    answer = (path, body) => {
      if (path === 'papers') return { files: [file('a.pdf', chunkSize + 5, 'h')], skipped: [] }
      if (path === '/v1/library/uploads') {
        const parts = got[String(body.request_id)] ??= new Set()
        return { upload_id: body.request_id, received: [...parts], bytes: sum(parts), size: body.size }
      }
      if (path === 'h') {
        const parts = got[String(body.upload_id)]
        if (body.index === 1 && dead) {
          dead = false
          if (arrived) parts.add(1)
          return lost
        }
        expect(parts.has(Number(body.index)), at).toBe(false) // nothing is sent twice
        parts.add(Number(body.index))
        return {}
      }
      return path === '/v1/starts' ? put(body) : bringing(path, body)
    }
    await reopen()
    await press(el('start-kind-literature'))
    await type('start-id', 'reply')
    await press(el('start-pick-papers'))
    await type('start-paper-title', '先填的题名')
    await press(el('start-save'))
    await until(() => !dead && !all('start-busy').length)
    expect(document.querySelector('[role=alert]')!.textContent, at).toContain('已收到的部分会保留，再按一次会接着传')
    expect(entered(), at).toEqual([])
    if (what === '改题名') await type('start-paper-title', '后填的题名')
    if (what === '换成合成样例') await press(el('start-synthetic'))
    if (what === '关窗重开') {
      await reopen()
      await press(el('start-kind-literature'))
      await press(el('start-pick-papers'))
    }
    const title = el<HTMLInputElement>('start-paper-title').value, study = what === '换成合成样例' ? practice : real
    expect(title, at).toBe(what === '改题名' ? '后填的题名' : '先填的题名')
    await press(el('start-save'))
    await until(() => studies.length === 1)
    expect(entered().map(w => [w.body.study, w.body.title, w.body.base_version]), at).toEqual([[study, title, 0]])
    expect(writes.filter(w => w.path === '/v1/starts').map(w => w.body.study), at).toEqual([study])
    // The other study has an upload of its own, and here the same one goes on.
    expect(Object.keys(got), at).toHaveLength(what === '换成合成样例' ? 2 : 1)
  }
})

test('编号里有空格时，只改停止条件不会改动任何一条预测', async () => {
  const signs = ['+', '-'] as const, watched = ['B C', 'C'], d = direction({ theory: { 'B C': 'distinguishes', C: 'distinguishes' } }, {
    explanations: ['A', 'A B'].map((id, i) => ({ id, text: '解释' + id, mechanism: '', support: null, against: null, predictions: watched.map(observation => ({ observation, expected: signs[i] })) })),
    observations: watched.map(id => ({ id, text: '观测' + id, measurable: 'yes', evidence: [] })), next_test: { what: '', cost: '', observations: [] } })
  withDirection(d)
  await openDirection()
  await press(el('start-direction-edit'))
  await type('start-stop-when', '我改的停止条件')
  answer = () => lost
  await press(el('start-direction-save'))
  expect((writes[0].body as unknown as Directed['content']).explanations.map(e => e.predictions)).toEqual(d.content.explanations.map(e => e.predictions))
})
