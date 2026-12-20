// @vitest-environment jsdom
import { act } from 'react'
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
  request.mockClear()
  replies = new Map<string, unknown>([
    ['/v1/tree', tree], ['/v1/selections', { selections: [], damaged: [] }],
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
      candidates: highlight.length < 2 ? [] : highlight.map(id => ({ id, label: id, relation: 'estimated_by' })),
      missing: missing.map(detail => ({ relation: 'measured_by', detail, actions: ['补充声明'] })), back: context }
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
  expect(content('missing-item')).toContain('补充声明')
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
test('冲突不列成员，受阻返回停在运行', async () => {
  replies.set('/v1/runs/r1/units/u1', { ...unit, status: 'conflict',
    conflicts: [{ check: 'weights', detail: '权重不符', keys: ['c1'] }] })
  await drill()
  expect(find('unit-member-c1')).toBeNull()
  expect(content('panel-unit')).toContain('权重不符')
  locate({ kind: 'run', id: 'r1' }, ['r1'], ['权重不符'])
  await click('ctx-back')
  expect(el('tree-run-r1').dataset.selected).toBe('true')
  expect(el('coef-r1').dataset.selected).not.toBe('true')
  expect(content('panel-missing')).toContain('权重不符')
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
  request.mockResolvedValueOnce({ ...saved, request_id: first.request_id })
  await click('selection-save')
  expect(posts('/v1/selections')[1]).toEqual(first)
  expect(content('selection-card-' + saved.id)).toContain('研究原话')
})
test('保存路径未核验或任一项受阻时禁用，显示损坏条目', async () => {
  const missing = { ...saved, status: 'run_missing',
    items: [{ ...saved.items[0], path_up: undefined, saved_path_up: saved.items[0].path_up, verified: false }] }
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
  replies.set('/v1/selections/' + saved.id, { ...saved, status: 'run_unverifiable' })
  await show()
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
