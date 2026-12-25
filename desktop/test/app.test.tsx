// @vitest-environment jsdom
import { act } from 'react'
import { createHash } from 'node:crypto'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { App } from '../src/renderer/App'
import { bad, distribution, maps, record, saved, stop, tree, unit } from './fixtures'
import type { Context, Submission } from '../src/api'

let root: Root
let replies: Map<string, unknown>
const request = vi.fn(async (_method: string, path: string, _body?: unknown): Promise<unknown> => {
  if (!replies.has(path)) throw Error('意外请求 ' + path)
  return replies.get(path)
})
beforeEach(() => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)
  window.ariadne = { request }
  request.mockReset()
  replies = new Map<string, unknown>([
    ['/v1/tree', tree], ['/v1/selections', { selections: [], damaged: [] }], ['/v1/starts', { studies: [] }],
    ['/v1/runs/r1/maps', maps], ['/v1/runs/r1/coefficient', distribution],
    ['/v1/runs/r2/coefficient', distribution], ['/v1/runs/r1/units/u1', unit],
    ['/v1/runs/r1/records/c1', record('c1')], ['/v1/runs/r1/records/c2', record('c2')],
    ['/v1/runs/r1/records/c3', record('c3')], ['/v1/selections/' + saved.id, saved]
  ])
  root = createRoot(document.body.appendChild(document.createElement('div')))
})
afterEach(async () => {
  await act(async () => root.unmount())
  document.body.replaceChildren()
  vi.unstubAllGlobals()
})
const find = (id: string) => document.querySelector<HTMLElement>('[data-testid="' + id + '"]')
function el(id: string) {
  const node = find(id)
  expect(node, id).toBeTruthy()
  return node!
}
const click = (id: string) => act(async () => {
  el(id).dispatchEvent(new MouseEvent('click', { bubbles: true }))
})
const show = () => act(async () => root.render(<App />))
const content = (id: string) => el(id).textContent!
const posts = (path: string) => request.mock.calls.filter(([m, p]) => m === 'POST' && p === path).map(c => c[2])
function locate(object: Context['object'] | null, highlight: string[], missing: string[] = []) {
  request.mockImplementationOnce(async (_, path, body) => {
    if (path !== '/v1/locate') throw Error(path)
    const { context, to } = body as { context: Context, to: string }
    return { context: { ...context, map: to, object: object ?? context.object }, highlight,
      candidates: highlight.length < 2 ? [] : highlight.map(id => ({ id,
        label: maps.theory.edges.find(edge => edge.id === id)?.term ?? id, relation: 'estimated_by' })),
      missing: missing.map(detail => ({ relation: to === 'tree' ? 'path_up' : context.object.kind + '_to_' + to,
        detail, actions: ['检查来源声明和对应的证据，补齐后重新运行'] })), back: context }
  })
}
test('空树、未归类与资格失效分别呈现', async () => {
  await show()
  expect(content('run-problem-r3')).toContain('清册已变更')
  expect(find('coef-r3')).toBeNull()
  expect(content('tree-run-r1')).toContain('r2')
  replies.set('/v1/tree', { studies: [], unassigned: [{ run_id: 'r1', eligibility: bad }] })
  replies.set('/v1/runs/r1/coefficient', { error: { code: 'ineligible', message: '不可追溯', run: bad } })
  await click('coef-r1')
  expect(document.querySelector('[role=alert]')?.textContent).toContain('清册已变更')
  expect(find('panel-coefficient')).toBeNull()
  expect(find('coef-r1')).toBeNull()
  expect(content('run-problem-r1')).toContain('清册已变更')
})
test('空目录不创建研究', async () => {
  replies.set('/v1/tree', { studies: [], unassigned: [] })
  await show()
  expect(document.body.textContent).toContain('没有可追溯的运行')
  expect(find('coef-r1')).toBeNull()
})
test('交互项定位、主动点击清锚、接受候选保锚、缺映射保留原对象', async () => {
  await show()
  await click('coef-r1')
  locate({ kind: 'flow_node', id: 'f-est' }, ['f-est'])
  await click('map-switch-flow')
  expect(el('flow-node-f-est').dataset.highlighted).toBe('true')
  locate({ kind: 'theory_edge', id: 'm-n-exy' }, ['m-n-exy'])
  await click('map-switch-theory')
  expect(el('theory-edge-m-n-exy').dataset.highlighted).toBe('true')
  expect(el('theory-edge-e-x-y').dataset.highlighted).not.toBe('true')
  expect(posts('/v1/locate')[1]).toMatchObject({ context: { anchor: { term: 'x:nc' },
    sample: ['u1'], time: { from: '2025-05', to: '2025-05' } } })
  await click('ctx-back')
  await click('flow-node-f-est')
  locate(null, ['e-x-y', 'e-a-y', 'm-n-exy'])
  await click('map-switch-theory')
  expect(el('candidates').querySelectorAll('button')).toHaveLength(3)
  expect(posts('/v1/locate').at(-1)).toMatchObject({ context: { anchor: null } })
  await click('candidate-m-n-exy')
  expect(el('theory-edge-m-n-exy').dataset.selected).toBe('true')
  locate(null, [], ['没有绑定'])
  await click('map-switch-flow')
  expect(posts('/v1/locate').at(-1)).toMatchObject({ context: { anchor: null, object: { id: 'm-n-exy' } } })
  expect(content('missing-item')).toContain('补齐后重新运行')
  expect(content('ctx-object')).toContain('m-n-exy')
  expect(el('ctx-object').dataset.selected).toBe('true')
  expect(request.mock.calls.filter(([m, p]) => m === 'POST' && p !== '/v1/locate')).toHaveLength(0)
})
async function drill() {
  await show()
  await click('coef-r1')
  await click('unit-cell-u1')
}
test('逐项停点、未知参与与未参与分开，兄弟项仍可用', async () => {
  await drill()
  expect(content('unit-counts')).toContain('未知')
  expect(content('unit-group-u1/g01')).toContain('c1')
  expect(content('unit-excluded')).toContain('逐条计数可恢复')
  expect(content('unit-numerator-members')).toContain('c1')
  expect(content('unit-denominator-members')).toContain('c1')
  expect(content('unit-member-c1')).toContain('未知')
  await click('unit-member-c3')
  expect(content('panel-stop')).toContain('unresolved_key')
  expect(find('record-text-c3')).toBeNull()
  expect(find('selection-add')?.hasAttribute('disabled') ?? true).toBe(true)
  await click('unit-member-c2')
  expect(content('panel-record')).toContain('未参与估计')
  expect(content('record-text-c2')).toBe('甲🌍原文')
  locate({ kind: 'coefficient', id: 'x:nc' }, ['x:nc'])
  await click('ctx-back')
  expect(posts('/v1/locate').at(-1)).toMatchObject({ context: { object: { kind: 'record', id: 'c2' } }, to: 'tree' })
  expect(el('coef-r1').dataset.selected).toBe('true')
})
function conflictUnit(check: string, detail: string, keys: string[], id = 'u1') {
  const missing = check === 'in_sample'
  const point = { ...stop, at: { level: missing ? 'sample' : 'unit', id },
    level: missing ? 'unit' : 'membership', reason: 'conflict', detail, keys }
  const row = { ...distribution.units[0], unit: id, status: 'conflict', kept: null, stop: point,
    ...missing && { product: null, time: null, in_sample: null } }
  replies.set('/v1/runs/r1/coefficient', { ...distribution, units: [row] })
  replies.set('/v1/runs/r1/units/' + encodeURIComponent(id), { ...unit, ...row, value: null, computable: null, weights: null,
    numerator: null, denominator: null, excluded: [], members: [], conflicts: [{ check, detail, keys }] })
}
test('F5 冲突不列成员，受阻返回停在运行', async () => {
  conflictUnit('in_sample', '入样名单与单位层不一致', ['u1'])
  await drill()
  expect(find('unit-member-c1')).toBeNull()
  expect(content('panel-unit')).toContain('入样名单与单位层不一致')
  locate({ kind: 'run', id: 'r1' }, ['r1'], ['u1：入样名单与单位层不一致'])
  await click('ctx-back')
  expect(el('tree-run-r1').dataset.selected).toBe('true')
  expect(el('coef-r1').dataset.selected).not.toBe('true')
  expect(el('tree-run-r1').dataset.highlighted).toBe('true')
  expect(el('coef-r1').dataset.highlighted).not.toBe('true')
  expect(content('panel-missing')).toContain('入样名单与单位层不一致')
})
test('整层缺失不把空值补零', async () => {
  replies.set('/v1/runs/r1/units/u1', { unit: 'u1', status: 'stopped', numerator: null,
    denominator: null, counts: null, members: [], groups: [], rule: null, value: null,
    stop: { ...stop, reason: 'missing_level', level: 'unit' } })
  await drill()
  expect(content('panel-stop')).toContain('missing_level')
  expect(content('panel-unit')).not.toContain('0%')
})
async function fragment(key: string) {
  await click('unit-member-' + key)
  const text = el('record-text-' + key).firstChild!
  window.getSelection()!.setBaseAndExtent(text, 3, text, 1)
  await click('selection-add')
}
async function note() {
  await act(async () => {
    const input = el('selection-note')
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(input, '研究原话')
    input.dispatchEvent(new Event('input', { bubbles: true }))
  })
}
test('跨记录码位与原运行不变，未确认重试沿用原请求', async () => {
  await drill()
  await fragment('c1')
  await fragment('c2')
  await note()
  await click('coef-r2')
  expect(el('selection-save').hasAttribute('disabled')).toBe(true)
  await click('coef-r1')
  request.mockResolvedValueOnce({ error: { code: 'internal', message: '未确认持久', run: null } })
  await click('selection-save')
  expect(document.body.textContent).toContain('未确认持久')
  expect(find('selection-card-' + saved.id)).toBeNull()
  const first = posts('/v1/selections')[0] as Submission
  expect(first.request_id).toMatch(/^[0-9a-f]{32}$/)
  expect(first.items).toEqual(['c1', 'c2'].map(record => ({ run: 'r1', record, start: 1, end: 2 })))
  expect(first.context.run).toBe('r1')
  const entry = published(first)
  replies.set('/v1/selections/' + entry.id, entry)
  request.mockResolvedValueOnce(entry)
  await click('selection-save')
  expect(posts('/v1/selections')[1]).toEqual(first)
  expect(content('selection-card-' + entry.id)).toContain('研究原话')
})
test('保存路径未核验或任一项受阻时禁用，显示损坏条目', async () => {
  const missing = unverified('run_missing')
  const blocked = { ...saved, id: 'sel-' + 'd'.repeat(32), status: 'path_blocked',
    items: [...saved.items, { ...saved.items[0], state: 'path_blocked', path_up: [], stop }] }
  replies.set('/v1/selections', { selections: [missing, blocked], damaged: [{ name: 'sel-bad', reason: '文件损坏' }] })
  await show()
  expect(document.body.textContent).toContain('文件损坏')
  for (const entry of [missing, blocked]) {
    expect(el('selection-card-' + entry.id).querySelector('button[disabled]')).toBeTruthy()
    expect(content('selection-status-' + entry.id)).toContain(entry.status)
  }
  expect(content('selection-card-' + missing.id)).toContain('未核验')
})
test('选区按逐项路径定位到系数', async () => {
  replies.set('/v1/selections', { selections: [saved], damaged: [] })
  await show()
  request.mockResolvedValueOnce(saved)
  locate({ kind: 'coefficient', id: 'x:nc' }, ['x:nc'])
  await click('selection-back')
  expect(posts('/v1/locate').at(-1)).toMatchObject({ context: { object: { kind: 'selection', id: saved.id } }, to: 'tree' })
  expect(el('coef-r1').dataset.highlighted).toBe('true')
  expect(el('selection-card-' + saved.id).querySelectorAll('[data-highlighted=true]').length).toBeGreaterThanOrEqual(4)
})

test('无法连接后重试，正常连接才显示真实树', async () => {
  request.mockResolvedValueOnce({ error: { code: 'internal', message: '启动失败', run: null } })
  await show()
  expect(document.body.textContent).toContain('启动失败')
  expect(find('tree-run-r1')).toBeNull()
  await act(async () => document.querySelector<HTMLButtonElement>('[role=alert] button')!.click())
  expect(content('tree-run-r1')).toContain('交互项')
  expect(document.querySelector('[role=alert]')).toBeNull()
})

test('接受候选保留交互锚，主动改选理论边重置锚', async () => {
  await show()
  await click('coef-r1')
  locate({ kind: 'theory_edge', id: 'm-n-exy' }, ['m-n-exy'])
  await click('map-switch-theory')
  locate(null, ['f-est', 'f-cov'])
  await click('map-switch-flow')
  await click('candidate-f-est')
  locate({ kind: 'theory_edge', id: 'm-n-exy' }, ['m-n-exy'])
  await click('map-switch-theory')
  expect(posts('/v1/locate').at(-1)).toMatchObject({ context: { anchor: { term: 'x:nc' } } })
  await click('theory-edge-e-x-y')
  locate(null, [], ['无映射'])
  await click('map-switch-flow')
  expect(posts('/v1/locate').at(-1)).toMatchObject({ context: { anchor: { term: 'x' } } })
})

test('记录无法解析且未返回单位时仍可查看已声明的兄弟项', async () => {
  replies.set('/v1/runs/r1/records/c3', { ...record('c3'), unit: null,
    stop })
  await drill()
  await click('unit-member-c3')
  expect(content('panel-stop')).toContain('unresolved_key')
  expect(find('record-text-c3')).toBeNull()
  await click('unit-member-c2')
  expect(content('record-text-c2')).toBe('甲🌍原文')
})

test('选区重读发现运行已失效，不发起定位', async () => {
  replies.set('/v1/selections', { selections: [saved], damaged: [] })
  replies.set('/v1/selections/' + saved.id, unverified('run_unverifiable'))
  await show()
  replies.set('/v1/tree', { studies: [], unassigned: [{ run_id: 'r1', eligibility: bad }] })
  replies.set('/v1/selections', { selections: [unverified('run_unverifiable')], damaged: [] })
  await click('selection-back')
  expect(posts('/v1/locate')).toEqual([])
  expect(el('selection-back').hasAttribute('disabled')).toBe(true)
  expect(content('selection-status-' + saved.id)).toContain('run_unverifiable')
})

test('乱序返回不会把旧系数绑定到新运行', async () => {
  await show()
  let finish!: (data: unknown) => void
  request.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
  await click('coef-r1')
  await click('coef-r2')
  await act(async () => finish({ ...distribution, label: '过期答复' }))
  expect(content('ctx-run')).toContain('r2')
  expect(content('panel-coefficient')).not.toContain('过期答复')
})

test('成员详情显示停点版本，不能将未知参与显示为参与估计', async () => {
  await drill()
  await click('unit-member-c1')
  expect(content('panel-record')).toContain('参与情况未知')
  expect(content('panel-stop')).toContain('v1')
  expect(content('panel-stop')).toContain('v2')
  expect(content('panel-record')).not.toContain('参与估计')
})

test('同名研究的合成与真实运行分列，短号能区分同一秒内的运行', async () => {
  const study = tree.studies[0]
  const branch = study.branches[0]
  const id = '20251213T113045.123456789Z-ABCDEFGHIJK'
  replies.set('/v1/tree', { ...tree, studies: [study, { ...study, synthetic: false, question: '真实问题',
    branches: [{ ...branch, runs: [{ ...branch.runs[0], run_id: id, comparable_runs: [] }] }] }] })
  replies.set('/v1/runs/' + id + '/coefficient', distribution)
  await show()
  await click('coef-' + id)
  expect(document.body.textContent).toContain('合成样例')
  expect(document.body.textContent).toContain('真实研究')
  expect(content('ctx-run')).toContain(id.slice(-8))
  expect(el('coef-r1').dataset.selected).not.toBe('true')
  expect(content('tree-run-' + id)).not.toContain('可比运行')
})

test('同一选区最多二十项，禁止框选跨出原文的范围', async () => {
  await drill()
  await click('unit-member-c2')
  const text = el('record-text-c2').firstChild!
  window.getSelection()!.setBaseAndExtent(text, 1, el('selection-add').firstChild!, 1)
  await click('selection-add')
  expect(document.querySelector('[role=alert]')?.textContent).toContain('本条评论')
  for (let i = 0; i < 20; i++) {
    window.getSelection()!.setBaseAndExtent(text, 1, text, 3)
    await click('selection-add')
  }
  expect(el('selection-add').hasAttribute('disabled')).toBe(true)
  await note()
  request.mockResolvedValueOnce({ error: { code: 'bad_request', run: null, message: '选区被拒绝' } })
  await click('selection-save')
  const first = posts('/v1/selections')[0] as Submission
  expect(first.items).toHaveLength(20)
  expect(el('selection-note').hasAttribute('disabled')).toBe(false)
  expect(document.body.textContent).toContain('选区被拒绝')
})

const unconfirmed = { error: { code: 'internal', run: null,
  message: '选区已写入但未确认持久，请沿用原请求编号重试' } }
const submissions = () => posts('/v1/selections') as Submission[]

function published(request: Submission) {
  const hash = createHash('sha256').update(request.context.run + '\n' + request.request_id).digest('hex')
  const items = request.items.map(piece => {
    const { text, path_up, stop } = record(piece.record)
    return { ...saved.items[0], ...piece, path_up, stop, state: stop ? 'path_blocked' : 'ok',
      text: Array.from(text!).slice(piece.start, piece.end).join(''),
      record_sha256: createHash('sha256').update(text!).digest('hex') }
  })
  return { ...saved, ...request, id: 'sel-' + hash.slice(0, 32), items,
    status: items.some(item => item.stop) ? 'path_blocked' : 'ok' }
}

async function firstUnconfirmed() {
  await drill()
  await fragment('c2')
  await note()
  request.mockResolvedValueOnce(unconfirmed)
  await click('selection-save')
  expect(content('selection-save')).toContain('未确认')
  return submissions()[0]
}

test('F1 未确认后暂时失格，再次提交仍是同一份请求', async () => {
  const first = await firstUnconfirmed()
  request.mockResolvedValueOnce({ error: { code: 'bad_request', run: null,
    message: '选区的运行不合格或研究、分支不匹配' } })
  await click('selection-save')
  expect.soft(el('selection-note').hasAttribute('disabled')).toBe(true)
  await click('coef-r1')
  const entry = published(first)
  replies.set('/v1/selections/' + entry.id, entry)
  request.mockImplementationOnce(async (_, __, body) => published(body as Submission))
  await click('selection-save')
  expect(submissions()).toEqual([first, first, first])
  expect(document.querySelectorAll('[data-testid^="selection-card-"]')).toHaveLength(1)
  expect(content('selection-card-' + published(first).id)).toContain('研究原话')
  expect(content('selection-save')).toBe('保存选区')
})

test('F1 重连读到未确认目录，仅在重试成功后启用返回', async () => {
  const first = await firstUnconfirmed()
  const entry = published(first)
  replies.set('/v1/selections', { selections: [entry], damaged: [] })
  request.mockRejectedValueOnce(Error('连接中断'))
  await click('coef-r1')
  await act(async () => document.querySelector<HTMLButtonElement>('.canvas [role=alert] button')!.click())
  const card = 'selection-card-' + entry.id
  replies.set('/v1/selections/' + entry.id, entry)
  expect.soft(content('selection-status-' + entry.id)).toContain('未确认')
  expect.soft(content(card)).not.toContain('路径已核实')
  expect.soft(el('selection-back').hasAttribute('disabled')).toBe(true)
  expect(el('selection-save').hasAttribute('disabled')).toBe(false)
  request.mockResolvedValueOnce(entry)
  await click('selection-save')
  expect(submissions()).toEqual([first, first])
  expect(document.querySelectorAll('[data-testid^="selection-card-"]')).toHaveLength(1)
  expect(content(card)).toContain('路径已核实')
  expect(el('selection-back').hasAttribute('disabled')).toBe(false)
})

function unverified(status: string) {
  return { ...saved, status, items: saved.items.map(item =>
    ({ ...item, saved_path_up: item.path_up, path_up: null, verified: false })) }
}

test.each(['run_missing', 'run_unverifiable'])('F2 失格后刷新选区并保留片段 %s', async status => {
  replies.set('/v1/selections', { selections: [saved], damaged: [] })
  await show()
  expect(el('selection-back').hasAttribute('disabled')).toBe(false)
  replies.set('/v1/runs/r1/coefficient', { error: { code: 'ineligible', message: '运行未通过资格核验', run: bad } })
  replies.set('/v1/tree', { studies: [], unassigned: status === 'run_missing' ? [] : [{ run_id: 'r1', eligibility: bad }] })
  replies.set('/v1/selections', { selections: [unverified(status)], damaged: [] })
  await click('coef-r1')
  expect(find('coef-r1')).toBeNull()
  expect.soft(el('selection-back').hasAttribute('disabled')).toBe(true)
  expect.soft(content('selection-status-' + saved.id)).toContain(status)
  const card = content('selection-card-' + saved.id)
  expect(card).toContain('🌍')
  expect(card).toContain('研究原话')
  expect.soft(card).not.toContain('路径已核实')
  expect(card).toContain('保存时路径 · 未核验')
})

test('F2 初次读取未核验选区时不展示保存时的 ok', async () => {
  replies.set('/v1/tree', { studies: [], unassigned: [] })
  replies.set('/v1/selections', { selections: [unverified('run_missing')], damaged: [] })
  await show()
  expect(content('selection-card-' + saved.id)).not.toContain('路径已核实')
  expect(el('selection-back').hasAttribute('disabled')).toBe(true)
})

test('F2 单卡重读发现失格时，同运行另一张卡也失去核验状态', async () => {
  const other = { ...saved, id: 'sel-' + 'd'.repeat(32), request_id: 'e'.repeat(32) }
  replies.set('/v1/selections', { selections: [saved, other], damaged: [] })
  await show()
  const invalid = unverified('run_unverifiable')
  replies.set('/v1/selections/' + saved.id, invalid)
  const second = { ...invalid, id: other.id, request_id: other.request_id }
  replies.set('/v1/selections', { selections: [invalid, second], damaged: [] })
  replies.set('/v1/tree', { studies: [], unassigned: [{ run_id: 'r1', eligibility: bad }] })
  await click('selection-back')
  expect(content('selection-card-' + other.id)).not.toContain('路径已核实')
  expect(find('coef-r1')).toBeNull()
  expect(posts('/v1/locate')).toEqual([])
})

test('F3 三候选往返保留顺序、关系、高亮及未选择的原语境', async () => {
  await show()
  await click('coef-r1')
  const estimate = { kind: 'flow_node', id: 'f-est' } as const
  locate(estimate, ['f-est'])
  await click('map-switch-flow')
  await click('flow-node-f-est')
  const ids = ['e-x-y', 'e-a-y', 'm-n-exy']
  locate(null, ids)
  await click('map-switch-theory')
  const choices = () => Array.from(document.querySelectorAll('[data-testid=candidates] button'),
    node => [node.getAttribute('data-testid'), node.textContent])
  const expected = ids.map((id, i) => ['candidate-' + id, ['x', 'a', 'x:nc'][i] + ' · estimated_by'])
  expect(choices()).toEqual(expected)
  locate(estimate, ['f-est'])
  await click('map-switch-flow')
  await click('ctx-back')
  expect.soft(choices()).toEqual(expected)
  expect.soft(ids.filter(id => el('theory-edge-' + id).dataset.highlighted === 'true')).toEqual(ids)
  expect(content('ctx-object')).toContain('f-est')
  expect(document.querySelector('svg [data-selected=true]')).toBeNull()
  locate(estimate, ['f-est'])
  await click('map-switch-flow')
  const sent = posts('/v1/locate')
  expect(sent.at(-1)).toEqual(sent[2])
  expect(sent.at(-1)).toMatchObject({ context: { map: 'theory', object: estimate, anchor: null,
    sample: ['u1'], time: { from: '2025-05', to: '2025-05' } } })
})

test('F3 零候选往返仍显示缺失关系与补齐动作', async () => {
  await show()
  await click('coef-r1')
  locate({ kind: 'theory_edge', id: 'm-n-exy' }, ['m-n-exy'])
  await click('map-switch-theory')
  await click('theory-node-x')
  locate(null, [], ['x 缺少与 flow 的对应关系'])
  await click('map-switch-flow')
  const original = content('missing-item')
  locate({ kind: 'theory_node', id: 'x' }, ['x'])
  await click('map-switch-theory')
  await click('ctx-back')
  expect(find('missing-item')?.textContent).toBe(original)
  expect(content('panel-missing')).toContain('检查来源声明和对应的证据')
  expect(content('ctx-object')).toContain('x')
  expect(find('candidates')).toBeNull()
})

test.each([
  { raw: '2025-05-01', expected: null },
  { raw: '2025-13', expected: null },
  { raw: '2025-00', expected: null },
  { raw: null, expected: null },
  { raw: '2025-05', expected: { from: '2025-03', to: '2025-05' } }
])('F4 时间 $raw 在定位与保存时使用合法范围或 null', async ({ raw, expected }) => {
  const row = distribution.units[0]
  replies.set('/v1/runs/r1/coefficient', { ...distribution, n: 2, units: [
    { ...row, time: raw }, { ...row, unit: 'u2', time: '2025-03' }
  ] })
  replies.set('/v1/runs/r1/units/u1', { ...unit, time: raw })
  await show()
  await click('coef-r1')
  if (raw) expect(content('unit-cell-u1')).toContain(raw)
  locate({ kind: 'flow_node', id: 'f-est' }, ['f-est'])
  await click('map-switch-flow')
  expect.soft(posts('/v1/locate')[0]).toMatchObject({ context: { time: expected, sample: ['u1', 'u2'] } })
  await click('ctx-back')
  await click('unit-cell-u1')
  if (raw) expect(content('panel-unit')).toContain(raw)
  await fragment('c2')
  await note()
  request.mockImplementationOnce(async (_, __, body) => {
    const entry = published(body as Submission)
    replies.set('/v1/selections/' + entry.id, entry)
    return entry
  })
  await click('selection-save')
  expect(submissions()[0].context.time).toEqual(expected)
})

test('F5 权重冲突停在已证实单位，不高亮系数', async () => {
  conflictUnit('weight', '成员权重与规则不符', ['c1'])
  await drill()
  expect(find('unit-member-c1')).toBeNull()
  locate({ kind: 'unit', id: 'u1' }, ['u1'], ['u1：成员权重与规则不符'])
  await click('ctx-back')
  expect(content('panel-missing')).toContain('u1：成员权重与规则不符')
  expect(content('panel-unit')).toContain('u1')
  expect.soft(el('panel-unit').dataset.selected).toBe('true')
  expect.soft(el('panel-unit').dataset.highlighted).toBe('true')
  expect(el('tree-run-r1').dataset.highlighted).not.toBe('true')
  expect(el('coef-r1').dataset.highlighted).not.toBe('true')
})

test('F5 单位键与系数项同名时只高亮单位', async () => {
  conflictUnit('weight', '成员权重与规则不符', ['c1'], 'x:nc')
  await show()
  await click('coef-r1')
  await click('unit-cell-x:nc')
  locate({ kind: 'unit', id: 'x:nc' }, ['x:nc'], ['x:nc：成员权重与规则不符'])
  await click('ctx-back')
  expect(el('panel-unit').dataset.highlighted).toBe('true')
  expect(el('coef-r1').dataset.highlighted).not.toBe('true')
})

test('F5 已解析原文上行受阻，仅高亮记录', async () => {
  await drill()
  await click('unit-member-c1')
  const detail = 'c1：来源不完整，无法核对首次出现或账号权重'
  locate({ kind: 'record', id: 'c1' }, ['c1'], [detail])
  await click('ctx-back')
  expect(content('panel-missing')).toContain(detail)
  expect(content('record-text-c1')).toBe('甲🌍原文')
  expect.soft(el('panel-record').dataset.selected).toBe('true')
  expect.soft(el('panel-record').dataset.highlighted).toBe('true')
  for (const id of ['panel-unit', 'tree-run-r1', 'coef-r1']) {
    expect(el(id).dataset.selected).not.toBe('true')
    expect(el(id).dataset.highlighted).not.toBe('true')
  }
})

const internal = { error: { code: 'internal', message: '无法读取证据或保存选区', run: null } }
const missingRun = { error: { code: 'not_found', message: '找不到请求的对象', run: null } }
const ineligibleSave = { error: { code: 'bad_request', message: '选区的运行不合格或研究、分支不匹配', run: null } }
const damage = (name: string) => ({ name, reason: '选区文件损坏或结构不符' })
const changed = (entry: typeof saved | ReturnType<typeof published>) => ({ ...entry, status: 'text_changed',
  items: entry.items.map(item => ({ ...item, path_up: null, stop: null, state: 'text_changed' })) })
const sibling = { ...saved, id: 'sel-' + 'd'.repeat(32), request_id: 'e'.repeat(32) }
const list = (selections: unknown[], damaged: unknown[] = []) =>
  replies.set('/v1/selections', { selections, damaged })
const button = (id: string) =>
  find('selection-card-' + id)?.querySelector<HTMLButtonElement>('[data-testid=selection-back]')
const reconnect = () => act(async () => {
  const retry = document.querySelector<HTMLButtonElement>('.canvas [role=alert] button')
  expect(retry).toBeTruthy()
  retry!.click()
})
function unavailable(id: string) {
  expect.soft(button(id)?.disabled ?? true).toBe(true)
  expect.soft(find('selection-card-' + id)?.textContent ?? '').not.toContain('路径已核实')
  expect.soft(find('coef-r1')?.dataset.highlighted).not.toBe('true')
}
function delayNext() {
  let finish!: (result: unknown) => void
  const pending = new Promise(resolve => { finish = resolve })
  request.mockImplementationOnce(() => pending)
  return (result: unknown) => act(async () => finish(result))
}

test.each(['GET', 'locate'])('r8 F1 加载后损坏，%s 500 移入 damaged，其他卡仍可用', async stage => {
  list([saved, sibling])
  await show()
  if (stage === 'GET') replies.set('/v1/selections/' + saved.id, internal)
  else replies.set('/v1/locate', internal)
  list([sibling], [damage(saved.id)])
  await act(async () => button(saved.id)!.click())
  unavailable(saved.id)
  expect(find('selection-card-' + saved.id)).toBeNull()
  expect(document.body.textContent).toContain(saved.id)
  expect(document.body.textContent).toContain(damage(saved.id).reason)
  expect(button(sibling.id)?.disabled).toBe(false)
  request.mockResolvedValueOnce(sibling)
  locate({ kind: 'coefficient', id: 'x:nc' }, ['x:nc'])
  await act(async () => button(sibling.id)!.click())
  expect(el('coef-r1').dataset.highlighted).toBe('true')
})

test('r8 F1 列表重读失败不恢复同运行的旧核验，重连可恢复', async () => {
  list([saved, sibling])
  await show()
  replies.set('/v1/selections/' + saved.id, internal)
  replies.set('/v1/selections', internal)
  await click('selection-back')
  unavailable(saved.id)
  unavailable(sibling.id)
  list([sibling], [damage(saved.id)])
  await reconnect()
  expect(find('selection-card-' + saved.id)).toBeNull()
  expect(button(sibling.id)?.disabled).toBe(false)
})

async function savingDuringReconnect() {
  await drill()
  await fragment('c2')
  await note()
  const finish = delayNext()
  await click('selection-save')
  const first = submissions()[0]
  const entry = published(first)
  expect(content('selection-save')).toContain('正在保存')
  request.mockRejectedValueOnce(Error('连接中断'))
  await click('coef-r1')
  return { first, entry, finish }
}

test('r8 F2 首次提交中与未确认期间均不可返回，原请求重试并读回才解锁', async () => {
  const { first, entry, finish } = await savingDuringReconnect()
  list([entry])
  replies.set('/v1/selections/' + entry.id, entry)
  await reconnect()
  unavailable(entry.id)
  await act(async () => button(entry.id)?.click())
  expect.soft(posts('/v1/locate')).toHaveLength(0)
  await finish(unconfirmed)
  unavailable(entry.id)
  await act(async () => button(entry.id)?.click())
  expect.soft(posts('/v1/locate')).toHaveLength(0)
  request.mockResolvedValueOnce(entry)
  const read = delayNext()
  await click('selection-save')
  expect(submissions()).toEqual([first, first])
  unavailable(entry.id)
  await read(entry)
  expect(button(entry.id)?.disabled).toBe(false)
  expect(content('selection-status-' + entry.id)).toContain('路径已核实')
})

test.each(['damaged', 'text_changed'])('r8 F2 迟到的 201 不覆盖 %s，当前读回 ok 才恢复', async state => {
  const { entry, finish } = await savingDuringReconnect()
  const broken = state === 'damaged'
  const newer = changed(entry)
  list(broken ? [] : [newer], broken ? [damage(entry.id)] : [])
  await reconnect()
  const read = delayNext()
  await finish(entry)
  function check() {
    unavailable(entry.id)
    expect.soft(document.body.textContent).toContain(broken ? damage(entry.id).reason : 'text_changed')
    expect.soft(posts('/v1/locate')).toHaveLength(0)
  }
  check()
  expect(request.mock.calls.at(-1)?.slice(0, 2)).toEqual(['GET', '/v1/selections/' + entry.id])
  await read(broken ? internal : newer)
  check()
  list([entry])
  replies.set('/v1/selections/' + entry.id, entry)
  if (!document.querySelector('.canvas [role=alert]')) {
    request.mockRejectedValueOnce(Error('连接中断'))
    await click('coef-r1')
  }
  await reconnect()
  expect(button(entry.id)?.disabled).toBe(false)
  expect(content('selection-status-' + entry.id)).toContain('路径已核实')
  expect(document.body.textContent).not.toContain(damage(entry.id).reason)
})

test('r8 F2 保存确认后首次读取未完成时禁止返回，失败不采用 POST 快照', async () => {
  await drill()
  await fragment('c2')
  await note()
  request.mockImplementationOnce(async (_, __, body) => published(body as Submission))
  const read = delayNext()
  await click('selection-save')
  const entry = published(submissions()[0])
  unavailable(entry.id)
  list([], [damage(entry.id)])
  await read(internal)
  unavailable(entry.id)
  expect(document.body.textContent).toContain(damage(entry.id).reason)
  expect(submissions()).toHaveLength(1)
  expect(content('selection-save')).toBe('保存选区')
})

test.each(['404', '400'])('r8 F3 运行失效 %s 重查整组卡片，保留片段和草稿', async code => {
  list([saved, sibling])
  await drill()
  await fragment('c2')
  await note()
  const missing = code === '404'
  const status = missing ? 'run_missing' : 'run_unverifiable'
  replies.set('/v1/tree', { studies: [], unassigned: missing ? [] : [{ run_id: 'r1', eligibility: bad }] })
  const invalid = unverified(status)
  list([invalid, { ...invalid, id: sibling.id, request_id: sibling.request_id }])
  request.mockResolvedValueOnce(missing ? missingRun : ineligibleSave)
  await click(missing ? 'coef-r1' : 'selection-save')
  expect.soft(find('coef-r1')).toBeNull()
  for (const id of [saved.id, sibling.id]) {
    unavailable(id)
    expect.soft(content('selection-status-' + id)).toContain(status)
    expect(content('selection-card-' + id)).toContain('🌍')
  }
  expect((el('selection-note') as HTMLTextAreaElement).value).toBe('研究原话')
  expect(el('selection-note').closest('section')?.textContent).toContain('🌍')
  replies.set('/v1/tree', tree)
  list([saved, sibling])
  await reconnect()
  expect(button(saved.id)?.disabled).toBe(false)
  await click('coef-r1')
  expect(el('selection-save').hasAttribute('disabled')).toBe(false)
})

test('r8 F3 一般范围错误不撤销当前核验、不丢草稿', async () => {
  list([saved])
  await drill()
  await fragment('c2')
  await note()
  const before = request.mock.calls.length
  request.mockResolvedValueOnce({ error: { code: 'bad_request', run: null, message: '选区记录无法核实或文字范围无效' } })
  await click('selection-save')
  expect(request.mock.calls.slice(before).map(([m, p]) => [m, p])).toEqual([['POST', '/v1/selections']])
  expect(button(saved.id)?.disabled).toBe(false)
  expect(content('selection-card-' + saved.id)).toContain('路径已核实')
  expect((el('selection-note') as HTMLTextAreaElement).value).toBe('研究原话')
  expect(el('selection-save').hasAttribute('disabled')).toBe(false)
})

test('r8 F3 404 后刷新尚未结束或失败时不能使用旧核验', async () => {
  list([saved, sibling])
  await show()
  request.mockResolvedValueOnce(missingRun)
  const refresh = delayNext()
  await click('coef-r1')
  unavailable(saved.id)
  unavailable(sibling.id)
  expect(request.mock.calls.at(-1)?.[1]).toBe('/v1/tree')
  await refresh(internal)
  unavailable(saved.id)
  unavailable(sibling.id)
})

test.each(['text_changed', 'list_error'])('r8 F3 locate 200 path_up 受阻保留原因，%s 不再可返回', async state => {
  list([saved])
  await show()
  const back = { ...saved.context, object: { kind: 'selection', id: saved.id } }
  replies.set('/v1/locate', { back, context: { ...back, map: 'tree', object: { kind: 'run', id: 'r1' } },
    candidates: [], highlight: ['r1'], missing: [{ relation: 'path_up',
      detail: 'c2：原文已改变', actions: ['检查原始记录与来源映射'] }] })
  if (state === 'list_error') replies.set('/v1/selections', internal)
  else list([changed(saved)])
  await click('selection-back')
  expect(content('panel-missing')).toContain('c2：原文已改变')
  expect(content('panel-missing')).toContain('检查原始记录与来源映射')
  unavailable(saved.id)
  expect.soft(request.mock.calls.filter(([m, p]) => m === 'GET' && p === '/v1/selections')).toHaveLength(2)
  if (state === 'text_changed') expect(content('selection-status-' + saved.id)).toContain(state)
  await act(async () => button(saved.id)?.click())
  expect(posts('/v1/locate')).toHaveLength(1)
})

test.each([2, 0])('r8 F4 受阻单位跨图返回恢复 %i 个候选及完整定位', count => historyCase(count))
test.each([2, 0])('P02-E F4 再点科技树仍能返回 %i 个候选的原图', count => historyCase(count, 'repeat'))
test.each([2, 0])('P02-E F5 maps 500 后直接重试恢复 %i 个候选的原图', count => historyCase(count, 'retry'))
test.each([2, 0])('P02-E F5 maps 500 后重连恢复 %i 个候选的原图', count => historyCase(count, 'reconnect'))
test('P02-E F5 返回时运行失格，停用历史及选区', () => historyCase(2, 'ineligible'))

async function historyCase(count: number, step?: 'repeat' | 'retry' | 'reconnect' | 'ineligible') {
  if (step === 'ineligible') list([saved])
  conflictUnit('weight', '成员权重与规则不符', ['c1'])
  const candidates = count ? [
    { id: 'x', label: '占比', relation: 'measured_by' },
    { id: 'a', label: '自主感', relation: 'measured_by' }
  ] : []
  const aggregate = { id: 'f-agg', label: '产品月占比', kind: 'aggregate', level: 'unit',
    available: true, stop: null, before: 1, after: 1 }
  replies.set('/v1/runs/r1/maps', { ...maps, flow: { ...maps.flow, nodes: [aggregate, ...maps.flow.nodes] },
    binds: [...maps.binds, ...candidates.map(c => ({ theory: c.id, flow: aggregate.id, relation: c.relation }))] })
  await drill()
  request.mockImplementationOnce(async (_, __, body) => {
    const { context } = body as { context: Context }
    return { context: { ...context, map: 'theory' }, back: context, candidates, highlight: candidates.map(c => c.id),
      missing: count ? [] : [{ relation: 'unit_to_theory', detail: 'u1 缺少与 theory 的对应关系',
        actions: ['检查来源声明和对应的证据，补齐后重新运行'] }] }
  })
  await click('map-switch-theory')
  const expected = () => {
    expect(el('map-switch-theory').getAttribute('aria-pressed')).toBe('true')
    expect(content('ctx-object')).toContain('u1')
    expect(document.querySelector('svg [data-selected=true]')).toBeNull()
    expect(Array.from(document.querySelectorAll('[data-testid=candidates] button'), b =>
      [b.getAttribute('data-testid'), b.textContent])).toEqual(candidates.map(c => ['candidate-' + c.id, c.label + ' · ' + c.relation]))
    for (const candidate of candidates) expect(el('theory-node-' + candidate.id).dataset.highlighted).toBe('true')
    if (!count) expect(content('panel-missing')).toContain('unit_to_theory · u1 缺少与 theory 的对应关系')
  }
  expected()
  const goTree = async () => {
    locate({ kind: 'unit', id: 'u1' }, ['u1'], ['u1：成员权重与规则不符'])
    await click('map-switch-tree')
    expect(el('panel-unit').dataset.highlighted).toBe('true')
  }
  await goTree()
  if (step === 'repeat') {
    await click('map-switch-tree')
    expect(posts('/v1/locate')).toHaveLength(2)
  } else if (step === 'ineligible') {
    request.mockResolvedValueOnce({ error: { code: 'ineligible', message: '运行未通过资格核验', run: bad } })
    replies.set('/v1/tree', { studies: [], unassigned: [{ run_id: 'r1', eligibility: bad }] })
    list([unverified('run_unverifiable')])
    await click('ctx-back')
    unavailable(saved.id)
    expect(find('coef-r1')).toBeNull()
    expect(el('ctx-back').hasAttribute('disabled')).toBe(true)
    return
  } else if (step) {
    request.mockResolvedValueOnce(internal)
    await click('ctx-back')
    expect(request.mock.calls.at(-1)?.[1]).toBe('/v1/runs/r1/maps')
    expect(document.querySelector('.canvas [role=alert]')?.textContent).toContain(internal.error.message)
    if (step === 'reconnect') await reconnect()
    expect(el('ctx-back').hasAttribute('disabled')).toBe(false)
  }
  await click('ctx-back')
  expect(posts('/v1/locate')).toHaveLength(2)
  expected()
  await goTree()
  const sent = posts('/v1/locate')
  expect(sent[2]).toEqual(sent[1])
  expect(sent[2]).toMatchObject({ context: { map: 'theory', object: { kind: 'unit', id: 'u1' },
    anchor: { term: 'x:nc' }, sample: ['u1'], time: { from: '2025-05', to: '2025-05' } } })
  await click('ctx-back')
  await click('ctx-back')
  expect(content('panel-unit')).toContain('成员权重与规则不符')
  expect(posts('/v1/locate')).toHaveLength(3)
  locate({ kind: 'unit', id: 'u1' }, ['u1'], ['u1：成员权重与规则不符'])
  await click('ctx-back')
  expect(posts('/v1/locate')).toHaveLength(4)
  expect(el('ctx-back').hasAttribute('disabled')).toBe(true)
}

test('r8 F2 迟到的单笔 ok 不能覆盖更新的 damaged 列表', async () => {
  const { entry, finish } = await savingDuringReconnect()
  const read = delayNext()
  await finish(entry)
  list([], [damage(entry.id)])
  await reconnect()
  await read(entry)
  expect(find('selection-card-' + entry.id)).toBeNull()
  expect(document.body.textContent).toContain(damage(entry.id).reason)
  expect(posts('/v1/locate')).toHaveLength(0)
})

test('r8 F3 列表读取中立即显示受阻说明，并清除上次返回的高亮', async () => {
  list([saved])
  await show()
  request.mockResolvedValueOnce(saved)
  locate({ kind: 'coefficient', id: 'x:nc' }, ['x:nc'])
  await click('selection-back')
  expect(el('coef-r1').dataset.highlighted).toBe('true')
  const back = { ...saved.context, object: { kind: 'selection', id: saved.id } }
  request.mockResolvedValueOnce(saved).mockResolvedValueOnce({
    back, context: { ...back, object: { kind: 'run', id: 'r1' } }, candidates: [], highlight: ['r1'],
    missing: [{ relation: 'path_up', detail: 'c2：原文已改变', actions: ['检查原始记录与来源映射'] }]
  }).mockResolvedValueOnce(tree)
  const finish = delayNext()
  await click('selection-back')
  unavailable(saved.id)
  expect.soft(find('panel-missing')?.textContent).toContain('c2：原文已改变')
  await finish(internal)
  unavailable(saved.id)
  expect(content('panel-missing')).toContain('c2：原文已改变')
})

test('r8 F3 选区列表重读失败时仍采用已读到的空树，保留未核验片段', async () => {
  list([saved])
  await show()
  replies.set('/v1/runs/r1/coefficient', missingRun)
  replies.set('/v1/tree', { studies: [], unassigned: [] })
  replies.set('/v1/selections', internal)
  await click('coef-r1')
  unavailable(saved.id)
  expect(content('selection-card-' + saved.id)).toContain('🌍')
  expect(find('coef-r1')).toBeNull()
})

test.each([
  ['record', 'ineligible'], ['record', 'missing'],
  ['coefficient', 'ineligible'], ['coefficient', 'missing']
])('P02-E r6 重连时树已失效、选区列表失败，撤下 %s 并保留草稿 (%s)', async (path, state) => {
  list([saved])
  await drill()
  await fragment('c2')
  await note()
  const blocked = path === 'record'
  if (blocked) await click('unit-member-c1')
  else await click('coef-r1')
  if (blocked) locate(null, [], ['c1 缺少与 theory 的对应关系'])
  else locate({ kind: 'theory_edge', id: 'm-n-exy' }, ['m-n-exy'])
  await click('map-switch-theory')
  if (blocked) locate({ kind: 'record', id: 'c1' }, ['c1'], ['c1：来源不完整，无法核对首次出现或账号权重'])
  else locate({ kind: 'coefficient', id: 'x:nc' }, ['x:nc'])
  await click('map-switch-tree')
  request.mockResolvedValueOnce(internal)
  await click('ctx-back')
  expect(request.mock.calls.at(-1)?.[1]).toBe('/v1/runs/r1/maps')
  expect(el('ctx-back').hasAttribute('disabled')).toBe(false)
  expect(find(blocked ? 'record-text-c1' : 'unit-cell-u1')).toBeTruthy()

  const invalid = { studies: [], unassigned: state === 'missing' ? [] : [{ run_id: 'r1', eligibility: bad }] }
  request.mockResolvedValueOnce(invalid)
  const finishList = delayNext()
  await reconnect()
  expect(request.mock.calls.slice(-2).map(call => call[1])).toEqual(['/v1/tree', '/v1/selections'])
  if (state === 'ineligible') expect(content('run-problem-r1')).toContain('清册已变更')
  else expect(find('tree-run-r1')).toBeNull()
  expect.soft(find(blocked ? 'selection-add' : 'unit-cell-u1')).toBeNull()
  await finishList(internal)
  expect(document.querySelector('.canvas [role=alert]')?.textContent).toContain(internal.error.message)
  unavailable(saved.id)
  expect(button(saved.id)?.disabled).toBe(true)
  expect(el('ctx-back').hasAttribute('disabled')).toBe(true)
  for (const id of ['coef-r1', 'panel-coefficient', 'unit-cell-u1', 'panel-record', 'record-text-c1', 'selection-add']) {
    expect.soft(find(id), id).toBeNull()
  }
  const editor = el('selection-note').closest('section')!
  expect(editor.textContent).toContain('r1 · c2 [1, 2)')
  expect(editor.textContent).toContain('1 / 20')
  expect((el('selection-note') as HTMLTextAreaElement).value).toBe('研究原话')
  expect.soft(el('selection-save').hasAttribute('disabled')).toBe(true)

  await reconnect()
  expect(el('ctx-back').hasAttribute('disabled')).toBe(true)
  expect(button(saved.id)?.disabled).toBe(false)
  await click('coef-r2')
  expect(el('selection-save').hasAttribute('disabled')).toBe(true)
  await click('coef-r1')
  expect(el('selection-save').hasAttribute('disabled')).toBe(false)
  request.mockResolvedValueOnce(unconfirmed)
  await click('selection-save')
  expect(submissions()[0].items).toEqual([{ run: 'r1', record: 'c2', start: 1, end: 2 }])
})
