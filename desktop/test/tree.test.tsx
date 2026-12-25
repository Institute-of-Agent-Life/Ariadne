// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { App } from '../src/renderer/App'
import { grow, place } from '../src/renderer/treeGraph'
import { bad, distribution, eligibility, maps } from './fixtures'
import type { Run, Tree } from '../src/api'
import type { Adoption, AuthorizationState, ProposalState, Result } from '../src/branch'

const time = (n: number) => '202612' + String(n).padStart(2, '0') + 'T100000.000000000Z'
const run = (id: string, n: number, more: Partial<Run> = {}): Run => ({ run_id: time(n) + '-' + id, eligibility, comparable_runs: [],
  coefficient: { term: 'x', label: '占比', estimate: '0.' + n, se: '0.02', n: 48 }, ...more })
const base = run('BASE', 1)
type Branch = Tree['studies'][number]['branches'][number]
const branch = (id: string, parent: string | null, ...runs: Run[]): Branch =>
  ({ id, parent, label: '分支' + id, purpose: '目的' + id, conflicts: [], runs })
// The core lists the newest first.
const tree = (...branches: Branch[]): Tree => ({ studies: [{ id: 't01', question: '合成问题', synthetic: true, conflicts: [],
  branches: [...branches, branch('base', null, base)] }], unassigned: [] })
const plan = (id: string, n: number, result?: Partial<Result> | null, more: object = {}): ProposalState => ({ previews: result === undefined ? [] : [1],
  proposal: { schema: '', id: 'prop-' + id, request_id: id, base: { run: base.run_id, run_sha256: '', manifest_sha256: '', levers_sha256: '',
    lineage_sha256: '', branch: 'base' }, scope: 'group', changes: [{ lever: 'restore', base: [], add: ['08-2025-05'] }], label: '提案' + id,
    purpose: '核对' + id, reason: '理由' + id, created_by: '合成', content_sha256: id, created_at: '2026-12-' + String(n).padStart(2, '0') + 'T09:00:00Z', ...more },
  authorizations: result === undefined ? [] : [{ id: 'auth-' + id, version: 1, limit: 1, used: result ? 1 : 0,
    runs: result ? [{ result: { run_sha256: 'sha-' + id, status: 'succeeded', ...result } }] : [] } as unknown as AuthorizationState] })

let root: Root
let replies: Map<string, unknown>
const request = vi.fn(async (_method: string, path: string, _body?: unknown): Promise<unknown> => {
  if (!replies.has(path)) path = path.replace(/^(\/v1\/channels)\?.*/, '$1')
  if (!replies.has(path)) throw Error('意外请求 ' + path)
  return replies.get(path)
})
function world(study: Tree, proposals: ProposalState[] = [], adoptions: Partial<Adoption>[] = []) {
  replies.set('/v1/tree', study)
  replies.set('/v1/proposals', { proposals })
  replies.set('/v1/adoptions', { adoptions })
}
beforeEach(() => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)
  window.ariadne = { request }
  request.mockClear()
  replies = new Map<string, unknown>([['/v1/selections', { selections: [], damaged: [] }], ['/v1/starts', { studies: [] }]])
  root = createRoot(document.body.appendChild(document.createElement('div')))
})
afterEach(async () => {
  await act(async () => root.unmount())
  document.body.replaceChildren()
  vi.unstubAllGlobals()
})
const show = () => act(async () => root.render(<App />))
const spots = () => new Map([...document.querySelectorAll<HTMLElement>('[data-node]')].map(e => [e.dataset.node!, e]))
const spot = (end: string) => {
  const found = [...spots()].find(([key]) => key.endsWith(end))
  expect(found, end).toBeTruthy()
  return found![1]
}
const press = (node: Element | null | undefined) => act(async () => (node as HTMLElement).click())
const dock = () => document.querySelector<HTMLElement>('[data-testid=tree-dock]')!
const button = (name: string) => [...document.querySelectorAll('button')].find(b => b.textContent === name || b.ariaLabel === name)
const cell = (e: HTMLElement) => [parseFloat(e.style.left), parseFloat(e.style.top)]
// Distances between nodes survive a move of the origin.
const offsets = () => {
  const [x, y] = cell(spot('study:t01/true'))
  return new Map([...spots()].map(([key, e]) => [key, [cell(e)[0] - x, cell(e)[1] - y]]))
}

test('研究、分支、运行从左到右排开，子分支在父分支的运行之后', async () => {
  world(tree(branch('late', 'base', run('LATE', 3)), branch('early', 'base', run('EARLY', 2))))
  await show()
  const x = (end: string) => cell(spot(end))[0]
  const chain = ['study:t01/true', ':base', 'BASE', ':early', 'EARLY'].map(x)
  expect(chain).toEqual([...chain].sort((a, b) => a - b))
  expect(new Set(chain).size).toBe(5)
  expect(x(':late')).toBe(x(':early'))
  const places = [...spots().values()].map(e => cell(e).join())
  expect(new Set(places).size).toBe(places.length)
})

test('新增分支、提案和研究时，已有节点的相对位置不变', async () => {
  const early = branch('early', 'base', run('EARLY', 5))
  world(tree(early))
  await show()
  const before = offsets()
  // One of the newcomers is older than what is already on the tree.
  const grown = tree(branch('late', 'early', run('LATE', 9)), early, branch('older', 'base', run('OLDER', 2), run('AGAIN', 3)))
  grown.studies.push({ id: 'v86', question: '另一个问题', synthetic: true, conflicts: [], branches: [branch('merge', null, run('MERGE', 1))] })
  world(grown, [plan('new', 10)])
  replies.set('/v1/runs/' + base.run_id + '/coefficient', { error: { code: 'internal', message: '暂不可读', run: null } })
  await press(spot('BASE').querySelector('[data-testid^=coef-]'))
  await press(button('重新连接'))
  const after = offsets()
  expect(after.size).toBe(before.size + 9)
  for (const [key, place] of before) expect(after.get(key), key).toEqual(place)
  expect(new Set([...after.values()].map(String)).size).toBe(after.size)
})

test('提案运行后在原位变成分支', async () => {
  world(tree(), [plan('one', 4), plan('two', 5)])
  await show()
  expect(spot(':prop-one').dataset.dashed).toBe('true')
  const place = offsets().get('study:t01/true:prop-one')
  world(tree(branch('prop-one', 'base', run('TRIAL', 6))), [plan('one', 4, { run: run('TRIAL', 6).run_id }), plan('two', 5)])
  replies.set('/v1/runs/' + base.run_id + '/coefficient', { error: { code: 'internal', message: '暂不可读', run: null } })
  await press(spot('BASE').querySelector('[data-testid^=coef-]'))
  await press(button('重新连接'))
  expect(offsets().get('study:t01/true:prop-one')).toEqual(place)
  expect(spot(':prop-one').dataset.dashed).toBe('false')
  expect(spot(':prop-two').dataset.dashed).toBe('true')
})

test('每种状态各有图示和文字，提案用虚线', async () => {
  const derived = (id: string, n: number, more: Partial<Run> = {}) => branch('prop-' + id, 'base', run(id.toUpperCase(), n, more))
  const id = (name: string, n: number) => run(name.toUpperCase(), n).run_id
  world(tree(
    derived('unsure', 8), derived('kept', 7), derived('trial', 6), derived('held', 5),
    derived('dead', 4, { coefficient: null, eligibility: { ...eligibility, run: { ok: false, reason: '退出码 1', status: 'failed' } } }),
    branch('stale', 'base', run('STALE', 3, { eligibility: bad }))
  ), [
    plan('unsure', 2, { run: id('unsure', 8) }), plan('kept', 2, { run: id('kept', 7) }), plan('trial', 2, { run: id('trial', 6) }),
    plan('held', 2, { run: id('held', 5), status: 'failed', reason: 'preview_mismatch', differences: 'c00001' }),
    plan('dead', 2, { run: id('dead', 4), status: 'failed', gap: '缺依据' }), plan('idea', 9), plan('ready', 9, null)
  ], [
    { id: 'a1', run: id('kept', 7), run_sha256: 'sha-kept', status: 'adopted', by: '合成', at: '2026-12-08', scope: 'group', reason: '核对过', conflicts: [] },
    { id: 'a2', run: id('unsure', 8), run_sha256: 'sha-unsure', status: 'undetermined', conflicts: ['c00009'] }
  ])
  await show()
  const drawings = new Map<string, string>()
  for (const [end, text] of [['BASE', '已核对'], ['TRIAL', '试跑'], ['KEPT', '已采纳'], ['UNSURE', '采纳未定'], ['DEAD', '失败'], ['HELD', '隔离'],
    ['STALE', '核对未过'], [':prop-idea', '提案 · 未授权'], [':prop-ready', '提案 · 已授权，待运行']]) {
    const mark = spot(end).querySelector('.mark')!
    expect(mark.textContent).toBe(text)
    drawings.set(text.split(' ')[0], mark.querySelector('path')!.getAttribute('d')!)
  }
  expect(drawings.size).toBe(8)
  expect(new Set(drawings.values()).size).toBe(8)
  const sketched = [...spots()].filter(([, e]) => e.dataset.dashed === 'true').map(([key]) => key.split(':').at(-1))
  expect(sketched.sort()).toEqual(['prop-idea', 'prop-ready'])
  expect([...document.querySelectorAll<SVGElement>('[data-link][data-dashed=true]')].map(e => e.dataset.link!.split(':').at(-1)).sort())
    .toEqual(['prop-idea', 'prop-ready'])
})

test('读不到提案时说明缺口，派生运行不显示为已核对', async () => {
  world(tree(branch('prop-lost', 'base', run('LOST', 4))))
  replies.set('/v1/proposals', { error: { code: 'internal', message: '坏了', run: null } })
  await show()
  expect(spot('LOST').querySelector('.mark')!.textContent).toBe('状态未读到')
  expect(spot('BASE').querySelector('.mark')!.textContent).toBe('已核对')
  expect(document.querySelector('.hint')!.textContent).toContain('没有读到')
  world(tree(branch('prop-lost', 'base', run('LOST', 4))), [plan('lost', 3, { run: run('LOST', 4).run_id })])
  await press(button('重读'))
  expect(spot('LOST').querySelector('.mark')!.textContent).toBe('试跑')
  expect(document.querySelector('.hint')!.textContent).not.toContain('没有读到')
})

test('提案还在读时先画出已核对的分支，派生分支读到后再长出来', async () => {
  world(tree(branch('prop-late', 'base', run('LATE', 4)), branch('early', 'base', run('EARLY', 2))), [plan('late', 3, { run: run('LATE', 4).run_id })])
  const proposals = replies.get('/v1/proposals')
  let arrive!: (reply: unknown) => void
  replies.set('/v1/proposals', new Promise(resolve => { arrive = resolve }))
  await show()
  expect(spots().size).toBe(5)
  expect(document.querySelector('.hint [role=status]')!.textContent).toContain('正在读取提案')
  expect(dock().textContent).not.toContain('提案还没有运行')
  const before = offsets()
  await act(async () => arrive(proposals))
  expect(spot('LATE').querySelector('.mark')!.textContent).toBe('试跑')
  for (const [key, place] of before) expect(offsets().get(key), key).toEqual(place)
  expect(document.querySelector('.hint')!.textContent).not.toContain('正在读取')
  expect(dock().textContent).toContain('0 项提案还没有运行')
})

test('扫描的各支合成一个节点，详情里逐支可开', async () => {
  const swept = [1, 2, 3].map(n => plan('s' + n, 2, n === 3 ? undefined : { run: run('S' + n, 3 + n).run_id }, { generated: true, scope: 'sweep' }))
  world(tree(branch('prop-s2', 'base', run('S2', 5)), branch('prop-s1', 'base', run('S1', 4))), swept)
  await show()
  expect(spots().size).toBe(4)
  await press(spot('sweep:' + base.run_id).querySelector('button'))
  expect(dock().textContent).toContain('已运行 2 / 3')
  expect(dock().querySelectorAll('.shoal article')).toHaveLength(3)
  replies.set('/v1/runs/' + run('S1', 4).run_id + '/coefficient', distribution)
  await press(dock().querySelector('[data-testid$="-S1"][data-testid^=coef-]'))
  expect(document.querySelector('[data-testid=ctx-run]')!.getAttribute('title')).toBe(run('S1', 4).run_id)
  expect(spot('sweep:' + base.run_id).dataset.current).toBe('true')
})

test('详情塢写明节点、系数和分支差异，隔离的原因照实说', async () => {
  const trial = run('TRIAL', 6, { comparable_runs: [base.run_id] })
  world(tree(branch('prop-trial', 'base', trial), branch('prop-held', 'base', run('HELD', 5))), [
    plan('trial', 2, { run: trial.run_id }), plan('held', 2, { run: run('HELD', 5).run_id, status: 'failed', reason: 'preview_mismatch', differences: 'c00001' })])
  await show()
  expect(dock().textContent).toContain('合成问题')
  await press(spot(':prop-trial').querySelector('button'))
  expect(spot(':prop-trial').dataset.current).toBe('true')
  for (const text of ['分支prop-trial', '目的prop-trial', '本分支0.6', '来自 分支base0.1', '新增 [08-2025-05]', '理由trial']) expect(dock().textContent).toContain(text)
  await press(spot(':prop-held').querySelector('button'))
  expect(dock().textContent).toContain('没有声明为可比')
  expect(dock().textContent).not.toContain('来自 分支base0.1')
  await press(spot('HELD').querySelector('button'))
  expect(dock().textContent).toContain('已经隔离')
  expect(dock().textContent).toContain('差异 c00001')
  expect(button('打开系数')).toBeTruthy()
  for (const name of ['派生分支', '对照运行', '交给助手']) expect(button(name), name).toBeUndefined()
  await press(spot('TRIAL').querySelector('button'))
  for (const name of ['派生分支', '对照运行', '交给助手']) expect(button(name), name).toBeTruthy()
})

test('从详情塢打开系数和理论图，都落在选中的运行上', async () => {
  world(tree(branch('early', 'base', run('EARLY', 2))))
  await show()
  const early = run('EARLY', 2).run_id
  replies.set('/v1/runs/' + early + '/coefficient', distribution)
  replies.set('/v1/runs/' + early + '/maps', maps)
  await press(spot(':early').querySelector('button'))
  await press(button('看理论图'))
  expect(request.mock.calls.findLast(([, p]) => p === '/v1/locate')![2]).toMatchObject({ to: 'theory',
    context: { run: early, branch: 'early', map: 'tree', object: { kind: 'run', id: early } } })
  await press(button('打开系数'))
  expect(document.querySelector('[data-testid=ctx-object]')!.textContent).toBe('系数 · x')
  expect(document.querySelector('[data-testid=ctx-run]')!.getAttribute('title')).toBe(early)
})

test('选中运行时上下文只写编号末十位，全文在提示里，派生分支写名称', async () => {
  world(tree(branch('prop-trial', 'base', run('TRIAL', 6))), [plan('trial', 2, { run: run('TRIAL', 6).run_id })])
  await show()
  await press(spot('TRIAL').querySelector('button'))
  const id = run('TRIAL', 6).run_id
  const [object, branchName] = ['ctx-object', 'ctx-branch'].map(name => document.querySelector<HTMLElement>('[data-testid=' + name + ']')!)
  expect(object.textContent).toBe('运行 · ' + id.slice(-10))
  expect(object.title).toBe(id)
  expect(branchName.textContent).toBe('分支 提案trial')
  expect(branchName.title).toBe('prop-trial')
})

test('右侧面板可以收起和加宽，写到一半的原话不丢', async () => {
  world(tree())
  replies.set('/v1/runs/' + base.run_id + '/coefficient', distribution)
  await show()
  const side = () => document.querySelector('aside')!
  expect(side().hidden).toBe(true)
  await press(spot('BASE').querySelector('[data-testid^=coef-]'))
  expect(side().hidden).toBe(false)
  const note = document.querySelector<HTMLTextAreaElement>('[data-testid=selection-note]')!
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(note, '还没写完')
    note.dispatchEvent(new Event('input', { bubbles: true }))
  })
  await press(button('收起'))
  expect(side().hidden).toBe(true)
  await press(button('证据与派生'))
  expect(side().hidden).toBe(false)
  expect(document.querySelector<HTMLTextAreaElement>('[data-testid=selection-note]')!.value).toBe('还没写完')
  await press(button('加宽'))
  expect(button('加宽')!.ariaPressed ?? button('加宽')!.getAttribute('aria-pressed')).toBe('true')
})

test('流程图里跨层的连线不从别的卡片下面穿过，详情写明对应的理论节点', async () => {
  const id = base.run_id
  const step = (name: string, kind: string) => ({ id: name, kind, label: name, available: true, stop: null, before: null, after: null, level: 'unit' })
  const link = (from: string, to: string) => ({ id: from + '-' + to, from, to })
  world(tree())
  replies.set('/v1/runs/' + id + '/maps', { ...maps, flow: {
    nodes: [step('raw', 'source'), step('clean', 'cleaning'), step('agg', 'aggregate'), step('est', 'estimate'), step('input', 'input')],
    edges: [link('raw', 'clean'), link('clean', 'agg'), link('agg', 'est'), link('input', 'est'), link('raw', 'est')]
  }, binds: [{ theory: 'x', flow: 'agg', relation: 'measured_by' }] })
  replies.set('/v1/locate', { context: { study: 't01', branch: 'base', run: id, map: 'flow', object: { kind: 'flow_node', id: 'agg' }, anchor: null, sample: [], time: null },
    back: {}, highlight: ['agg'], candidates: [], missing: [] })
  await show()
  await press(spot('BASE').querySelector('button'))
  await press(button('看流程图'))
  const cards = [...document.querySelectorAll('.diagram .card')].map(e => ['x', 'y', 'width', 'height'].map(k => Number(e.getAttribute(k))))
  expect(cards).toHaveLength(5)
  const curves = [...document.querySelectorAll('.diagram .link')].map(e => e.getAttribute('d')!)
  expect(curves).toHaveLength(5)
  for (const d of curves) {
    let at = [0, 0]
    for (const [, kind, list] of d.matchAll(/([MLC])([^MLC]+)/g)) {
      const n = list.trim().split(' ').map(Number), from = at
      const points = kind === 'C' ? [from, [n[0], n[1]], [n[2], n[3]], [n[4], n[5]]] : [from, from, n, n]
      at = n.slice(-2)
      if (kind !== 'M') for (let t = 0; t <= 1; t += .05) {
        const [px, py] = [0, 1].map(k => (1 - t) ** 3 * points[0][k] + 3 * (1 - t) ** 2 * t * points[1][k] + 3 * (1 - t) * t * t * points[2][k] + t ** 3 * points[3][k])
        for (const [x, y, w, h] of cards) expect(px > x + 1 && px < x + w - 1 && py > y + 1 && py < y + h - 1, d).toBe(false)
      }
    }
  }
  const detail = document.querySelector('[data-testid=map-dock]')!.textContent
  expect(detail).toContain('层级 单位')
  expect(detail).toContain('测量 ' + maps.theory.nodes.find(n => n.id === 'x')!.label)
})

test('方向键在节点之间移动，缩放按钮改变比例', async () => {
  world(tree(branch('early', 'base', run('EARLY', 2))))
  await show()
  const first = spot('study:t01/true').querySelector('button')!
  first.focus()
  const seen: (string | undefined)[] = []
  for (const key of ['ArrowRight', 'ArrowRight', 'ArrowRight', 'ArrowLeft']) {
    await act(async () => document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true })))
    seen.push(document.activeElement!.closest<HTMLElement>('[data-node]')?.dataset.node?.split(/[:-]/).at(-1))
  }
  expect(seen).toEqual(['base', 'BASE', 'early', 'BASE'])
  const scale = () => Number(document.querySelector('.zoom output')!.textContent!.slice(0, -1))
  const start = scale()
  await press(button('放大'))
  expect(scale()).toBeGreaterThan(start)
  await press(button('缩小'))
  expect(scale()).toBe(start)
})

test('互为父分支的声明也能画出来', async () => {
  world(tree(branch('a', 'b', run('A', 2)), branch('b', 'a', run('B', 3))))
  await show()
  expect(spots().size).toBe(7)
})

const seats = (study: Tree) => {
  const nodes = grow(study, { states: [], adoptions: [] })
  const cells = place(nodes, new Map())
  const taken = [...cells.values()].map(c => c.col + ',' + c.row)
  expect(cells.size).toBe(nodes.length)
  expect(new Set(taken).size).toBe(taken.length)
  return { nodes, col: (end: string) => cells.get([...cells.keys()].find(k => k.endsWith(end))!)!.col }
}

test('很深的分支链、子分支早于父分支时也能排开', () => {
  const depth = 6500
  // Children are older than their parents, so the first one looks up the whole chain.
  const at = (n: number) => new Date(Date.UTC(2026, 0, 1) + (depth - n) * 60_000).toISOString().replace(/[-:]/g, '')
  const chain = Array.from({ length: depth }, (_, n) => branch('d' + n, n ? 'd' + (n - 1) : null, { ...base, run_id: at(n) + '-D' + n }))
  const { nodes, col } = seats({ studies: [{ id: 't01', question: '', synthetic: true, conflicts: [], branches: chain }], unassigned: [] })
  expect(nodes).toHaveLength(2 * depth + 1)
  expect(col(':d0')).toBe(1)
  expect(col(':d' + (depth - 1))).toBe(1 + 2 * (depth - 1))
})

test('父分支成环、缺失或有多个起点时各有位置，不互相遮住', () => {
  const study = (id: string, ...branches: Branch[]) => ({ id, question: id, synthetic: true, conflicts: [], branches })
  const at = (n: number) => run('N' + n, n)
  const { col } = seats({ studies: [
    study('one', branch('a', 'c', at(2)), branch('b', 'a', at(3)), branch('c', 'b', at(4)), branch('orphan', 'gone', at(5))),
    study('two', branch('root1', null, at(6)), branch('root2', null, at(7)), branch('leaf', 'root2', at(8)))
  ], unassigned: [run('LOOSE', 9)] })
  expect(col(':root1')).toBe(col(':root2'))
  expect(col(':orphan')).toBe(col(':root1'))
  expect(col(':leaf')).toBeGreaterThan(col(':root2'))
})

test('正常缩放时节点直接写出系数、标准误和样本量，缩远后只留名称和系数', async () => {
  const style = document.head.appendChild(document.createElement('style'))
  style.textContent = readFileSync('src/renderer/tree.css', 'utf8')
  world(tree())
  await show()
  const value = spot('BASE').querySelector('[data-testid^=coef-]')!
  const small = value.querySelector('small')!
  const hidden = (e: Element) => getComputedStyle(e).position === 'absolute'
  expect(small.textContent).toContain('标准误 0.02 · N 48')
  const ground = document.querySelector<HTMLElement>('.world')!
  ground.dataset.far = 'false'
  expect(hidden(small)).toBe(false)
  ground.dataset.far = 'true'
  expect(hidden(small)).toBe(true)
  expect(hidden(value.querySelector('b')!)).toBe(false)
  expect(hidden(spot(':base').querySelector('.shape b')!)).toBe(false)
  style.remove()
})

// Two studies on one tree, each with a policy and a budget of its own.
const far = run('FAR', 2)
const pair = (...more: Branch[]): Tree => {
  const both = tree()
  both.studies.push({ id: 't02', question: '另一个问题', synthetic: true, conflicts: [], branches: [...more, branch('base', null, far)] })
  return both
}
const by = (id: string) => document.querySelector<HTMLInputElement>('[data-testid="' + id + '"]')
const calls = (method: string, path: string) => request.mock.calls.filter(c => c[0] === method && c[1] === path).map(c => c[2] as { body: object })
function rulesOf(...studies: string[]) {
  const access = (study: string) => {
    const item = { passed: true, without: '没有' }
    return { executor: 'fp', study, synthetic: true, found: item, handshake: item, authenticated: item, authorized: item, sample_passed: item }
  }
  replies.set('/v1/events?after=0', { events: null })
  replies.set('/v1/tasks', { tasks: [] }).set('/v1/jobs', { jobs: [] }).set('/v1/acceptance', { acceptance: [] })
  replies.set('/v1/channels', { channels: [{ id: 'local', provider: 'fake', endpoint: '', problem: '', access: access('t01'),
    model: { vendor: 'v', name: 'm', version: '1' } }] })
  replies.set('/v1/channels/local/probe', {})
  for (const [i, id] of studies.entries()) for (const synthetic of [true, false]) {
    const asked = 'synthetic=' + synthetic
    replies.set('/v1/policy/' + id + '?' + asked, { schema: '', study: id, synthetic, version: 1, grants: null, channels: null, always_ask: null })
    replies.set('/v1/budget?study=' + id + '&' + asked, { name: id + (synthetic ? '@synthetic' : '@real'),
      config: { schema: '', version: 1, studies: { 't01@synthetic': { cost: 9 }, 't01@real': { cost: 8 }, 't02@synthetic': { cost: 20 } }, channels: null, prices: null },
      status: { Consumed: i, Committed: 0, Queued: 0, Unknown: 0, Seconds: 0, Processes: 0, Count: 0, Limits: {} } })
  }
  replies.set('/v1/budget', {})
}
async function rules() {
  await press(by('desk-switch'))
  await press(by('desk-view-rules'))
}
async function limit(value: string) {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(by('budget-cost'), value)
    by('budget-cost')!.dispatchEvent(new Event('input', { bubbles: true }))
  })
  await press(by('budget-publish'))
  return calls('CONFIRM', '/v1/budget').at(-1)!.body as { config: { studies: object } }
}

test('有几个研究而还没选时不能改策略和额度；只有一个时就是它', async () => {
  world(pair())
  rulesOf('t01', 't02')
  await show()
  expect(dock()).toBeNull()
  await rules()
  for (const id of ['policy', 'budget', 'policy-publish', 'budget-publish']) expect(by(id), id).toBeNull()
  expect(by('desk')!.textContent).toContain('先在科技树选一个研究')
  expect(by('channel-probe-local')!.disabled).toBe(true)
  await act(async () => root.unmount())
  root = createRoot(document.body.appendChild(document.createElement('div')))
  world(tree())
  await show()
  await rules()
  expect(by('budget')!.textContent).toContain('合成问题')
})

test.each(['study:t02/true', 'study:t02/true:base', 'FAR'])('点选第二个研究的 %s，策略、额度和探测都换成它', async end => {
  const other = pair()
  other.studies[1].branches[0].runs = [far]
  world(other)
  rulesOf('t01', 't02')
  await show()
  // The first study was open before.
  await press(spot('BASE').querySelector('button'))
  await press(spot(end).querySelector('button'))
  expect(document.querySelector('.project')!.textContent).toContain('另一个问题')
  // Nothing of the first study stays open beside it.
  expect(spot(end).dataset.current).toBe('true')
  expect(by('ctx-study')!.textContent).not.toContain('t01')
  await rules()
  for (const id of ['policy', 'budget']) expect(by(id)!.textContent, id).toContain('另一个问题')
  for (const kind of [true, false]) expect(calls('GET', '/v1/policy/t01?synthetic=' + kind)).toEqual([])
  expect((await limit('88')).config.studies).toEqual({ 't01@synthetic': { cost: 9 }, 't01@real': { cost: 8 }, 't02@synthetic': { cost: 88 } })
  // The permission on record is that of the first study.
  expect(by('channel-local-authorized')!.dataset.passed).toBe('false')
  await press(by('channel-probe-local'))
  expect(calls('POST', '/v1/channels/local/probe').at(-1)!.body).toEqual({ study: 't02', synthetic: true })
})

test('在同一个研究里点选别的节点，打开的运行还在；授予记录属于本研究时算数', async () => {
  world(pair())
  rulesOf('t01', 't02')
  replies.set('/v1/runs/' + base.run_id + '/coefficient', distribution)
  await show()
  await press(spot('BASE').querySelector('[data-testid^=coef-]'))
  await press(spot('study:t01/true').querySelector('button'))
  expect(by('ctx-run')!.title).toBe(base.run_id)
  await rules()
  expect(by('channel-local-authorized')!.dataset.passed).toBe('true')
  expect((await limit('10')).config.studies).toEqual({ 't01@synthetic': { cost: 10 }, 't01@real': { cost: 8 }, 't02@synthetic': { cost: 20 } })
})

test('图上的采纳也按运行的摘要认，未定和已采纳并存时说明写的是已采纳的那一条', async () => {
  const trial = run('TRIAL', 6)
  const kept = (id: string, sha: string, status: string) => ({ id, run: trial.run_id, run_sha256: sha, status, by: id, at: '2026-12-08', scope: 'group', reason: '核对过', conflicts: [] })
  const plans = [plan('trial', 2, { run: trial.run_id })]
  world(tree(branch('prop-trial', 'base', trial)), plans, [kept('甲', 'sha-other', 'adopted')])
  await show()
  expect(spot('TRIAL').querySelector('.mark')!.textContent).toBe('试跑')
  await act(async () => root.unmount())
  root = createRoot(document.body.appendChild(document.createElement('div')))
  world(tree(branch('prop-trial', 'base', trial)), plans, [kept('乙', 'sha-trial', 'undetermined'), kept('丙', 'sha-trial', 'adopted')])
  await show()
  expect(spot('TRIAL').querySelector('.mark')!.textContent).toBe('已采纳')
  await press(spot('TRIAL').querySelector('button'))
  expect(dock().textContent).toContain('丙 于')
})

test('选了另一个研究后，之前点开而晚到的运行不再打开；没有再选时照常打开', async () => {
  world(pair())
  rulesOf('t01', 't02')
  for (const [other, now] of [[true, 't02'], [false, 't01']] as const) {
    let give!: (v: unknown) => void
    const reply = new Promise(resolve => { give = resolve })
    replies.set('/v1/runs/' + base.run_id + '/coefficient', reply)
    await show()
    await press(spot('BASE').querySelector('[data-testid^=coef-]'))
    if (other) await press(spot('study:t02/true').querySelector('button'))
    await act(async () => give(distribution))
    expect(document.querySelector('.project')!.textContent).toContain(other ? '另一个问题' : '合成问题')
    expect(by('ctx-run')!.title).toBe(other ? '' : base.run_id)
    await rules()
    expect(by('policy')!.textContent).toContain(now)
    await act(async () => root.unmount())
    root = createRoot(document.body.appendChild(document.createElement('div')))
  }
})

test('从工作台直接回到另一个研究的运行，之后读取失败关掉它，当前研究仍是那一个', async () => {
  world(pair())
  rulesOf('t01', 't02')
  replies.set('/v1/drafts', { drafts: [] }).set('/v1/ideas', { queries: null, drafts: [{ id: 'i1', text: '核对', source: { origin: 'x', conversation_id: 'c', event_id: 'e' }, received_at: '',
    target: { branch: 'base', node: 'x', version: far.run_id } }] })
  await show()
  await press(spot('study:t01/true').querySelector('button'))
  await press(by('desk-switch'))
  await press(by('desk-view-drafts'))
  await press(by('idea-go-i1'))
  const name = () => document.querySelector('.project')!.textContent
  expect(by('ctx-run')!.title).toBe(far.run_id)
  expect(name()).toContain('另一个问题')
  replies.set('/v1/locate', { error: { code: 'internal', message: '读不出来', run: null } })
  await press(by('map-switch-theory'))
  expect(by('ctx-run')!.title).toBe('')
  expect(name()).toContain('另一个问题')
})

test('编号相同的合成样例和真实研究是两个研究，来回切换都不沿用对方的运行和没发布的改动', async () => {
  const both = tree()
  both.studies.push({ id: 't01', question: '真的问题', synthetic: false, conflicts: [], branches: [branch('base', null, far)] })
  world(both)
  rulesOf('t01')
  await show()
  const sides = [{ node: 'study:t01/false', run: far, name: '真的问题', kind: '真实研究', cost: '8' }, { node: 'study:t01/true', run: base, name: '合成问题', kind: '合成样例', cost: '9' }]
  for (const [i, side] of [...sides, ...sides].entries()) {
    const other = sides[1 - i % 2]
    await press(spot(side.run.run_id).querySelector('button'))
    expect(document.querySelector('.project')!.textContent).toBe(side.name + side.kind)
    await rules()
    for (const id of ['policy', 'budget', 'channels']) expect(by(id)!.textContent, id).toContain(side.name + ' · t01 · ' + side.kind)
    expect(by('grant-new')?.textContent ?? side.run.run_id).toContain(side.run.run_id)
    // Nothing that was typed for one counts for the other.
    expect(by('budget-cost')!.value).toBe(side.cost)
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(by('budget-cost'), '77')
      by('budget-cost')!.dispatchEvent(new Event('input', { bubbles: true }))
    })
    await press(spot(other.node).querySelector('button'))
    expect(by('ctx-run')!.title).toBe('')
    expect(document.querySelector('.project')!.textContent).toBe(other.name + other.kind)
    expect(spot(other.node).dataset.current).toBe('true')
    expect(by('budget-cost')!.value).toBe(other.cost)
  }
})

test('采纳记录没有读到时，图上不说试跑还没有采纳', async () => {
  const trial = run('TRIAL', 6)
  for (const read of [true, false]) {
    world(tree(branch('prop-trial', 'base', trial)), [plan('trial', 2, { run: trial.run_id })])
    if (!read) replies.delete('/v1/adoptions')
    await show()
    await press(spot('TRIAL').querySelector('button'))
    expect(dock().textContent!.includes('还没有采纳')).toBe(read)
    expect(dock().textContent!.includes('没有读到采纳记录')).toBe(!read)
    await act(async () => root.unmount())
    root = createRoot(document.body.appendChild(document.createElement('div')))
  }
})
