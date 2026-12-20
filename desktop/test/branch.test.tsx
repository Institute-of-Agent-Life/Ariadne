// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { Selection } from '../src/api'
import type { Proposal, Preview, Judgment, Sweep, Change } from '../src/branch'
import { Card } from '../src/renderer/Selections'
import { authorizable, BranchDesk } from '../src/renderer/BranchDesk'
import { scopeProblem } from '../src/renderer/ProposalForm'

const rawFixtures = new Map<string, string>()
function fixture<T>(name: string): T {
  if (!rawFixtures.has(name)) rawFixtures.set(name, readFileSync('test/fixtures/p03/' + name + '.json', 'utf8'))
  return JSON.parse(rawFixtures.get(name)!)
}
const selection = fixture<Selection>('selection')
const judgment = fixture<Judgment>('judgment_v1')
const group = fixture<Proposal>('group_proposal')
const record = fixture<Proposal>('record_proposal')
const keep = fixture<Proposal>('keep_proposal')
const definition = fixture<Proposal>('definition_proposal')
const cell = fixture<Proposal>('cell_proposal')
const sweep = fixture<Sweep>('sweep')
const previews = fixture<Record<string, Preview>>('sweep_previews')
let root: Root
const replies = new Map<string, unknown>()
const request = vi.fn(async (method: string, path: string, _body?: unknown) => {
  const key = method === 'AUTHORIZE' ? method : method + ' ' + path
  if (!replies.has(key)) throw Error('意外请求 ' + key)
  return replies.get(key)
})
beforeEach(() => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)
  window.ariadne = { request }
  request.mockClear()
  replies.clear()
  for (const name of ['base','merge','restore_one']) {
    const data = fixture<{base:{run:string}}>('levers_' + name)
    replies.set('GET /v1/runs/' + data.base.run + '/levers', data)
  }
  replies.set('GET /v1/proposals', fixture('proposals_empty'))
  for (const state of fixture<{proposals: {proposal: Proposal}[]}>('proposals_manual').proposals) {
    replies.set('GET /v1/proposals/' + state.proposal.id, state)
  }
  root = createRoot(document.body.appendChild(document.createElement('div')))
})
afterEach(async () => {
  await act(async () => root.unmount())
  document.body.replaceChildren()
  vi.unstubAllGlobals()
})
function el(id: string) {
  const node = document.querySelector<HTMLElement>('[data-testid="' + id + '"]')
  expect(node, id).toBeTruthy()
  return node!
}
const click = (id: string) => act(async () => el(id).click())
const disabled = (id: string) => (el(id) as HTMLButtonElement).disabled
const fill = (id: string, value: string) => act(async () => {
  const node = el(id)
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(node), 'value')!.set!.call(node, value)
  node.dispatchEvent(new Event(node instanceof HTMLSelectElement ? 'change' : 'input', { bubbles: true }))
})
const body = () => request.mock.calls.findLast(([method]) => method !== 'GET')![2]
const intents = () => request.mock.calls.filter(([m]) => m === 'AUTHORIZE')
const failure = (code: string, message: string) => ({ error: { code, message, run: null } })

test('身份六问逐项给出依据，补证重开保留旧版本和字段差异', async () => {
  const update = vi.fn()
  replies.set('GET /v1/judgments?selection=' + selection.id, fixture('judgments_empty'))
  replies.set('POST /v1/judgments', judgment)
  await act(async () => root.render(<Card card={{ phase: 'verified', entry: selection }} returned={false}
    open={vi.fn()} onJudgments={update} />))
  await click('judge-' + selection.id)
  expect(disabled('judgment-save')).toBe(true)
  for (const [key, answer] of Object.entries(judgment.answers)) {
    await fill('judgment-' + key, answer.value)
    expect(disabled('judgment-save')).toBe(true)
    await fill('basis-' + key, answer.basis)
  }
  await fill('missing-evidence', '独立事件记录')
  await click('judgment-save')
  expect(body()).toMatchObject({ request_id: expect.stringMatching(/^[a-f0-9]{32}$/), selection: selection.id,
    answers: judgment.answers, missing_evidence: judgment.missing_evidence })
  expect(el('selection-card-' + selection.id).textContent).toContain('source_batch')
  expect(el('selection-card-' + selection.id).textContent).toContain('account')
  replies.set('POST /v1/judgments', fixture('judgment_v2'))
  await fill('judgment-same_account', 'no')
  await fill('basis-same_account', '账号字段不同')
  await click('judgment-save')
  expect(body()).toMatchObject({ supersedes: 1 })
  expect(el('judgment-v1').textContent).toContain('独立事件记录')
  expect(el('judgment-v2').textContent).toContain('账号字段不同')
})

test('范围只看增删键，拒绝跨运行、跨单位、未选键和混用杠杆', () => {
  const run = group.base.run
  const scope = (kind: Parameters<typeof scopeProblem>[0], change: Change, entry = selection) =>
    scopeProblem(kind, change, run, entry, sweep.expected)
  expect(scope('record', record.changes[0])).toBe('')
  expect(scope('record', { lever: 'restore_record', add: ['c00639'] })).toBeTruthy()
  expect(scope('group', group.changes[0], { ...selection, context: { ...selection.context, run: keep.base.run } })).toBeTruthy()
  expect(scope('group', group.changes[0], { ...selection, items: [selection.items[0],
    { ...selection.items[1], unit: '08-2025-03' }] })).toBeTruthy()
  expect(scope('group', { lever: 'restore', base: ['08-2025-05'], remove: ['08-2025-05'] })).toBe('')
  expect(scope('product', { lever: 'exclude_product', add: ['08'] })).toBe('')
  expect(scope('product', { lever: 'exclude_product', add: ['09'] })).toBeTruthy()
  expect(scope('class', group.changes[0])).toBeTruthy()
  expect(scope('class', { lever: 'restore', base: ['08-2025-05'], add: ['08-2025-03','08-2025-04','08-2025-06'] })).toBe('')
  expect(scope('batch', definition.changes[0])).toBeTruthy()
  expect(scope('definition', keep.changes[0])).toBeTruthy()
})

const desk = (p = group) => act(async () => root.render(
  <BranchDesk key={p.base.run} run={p.base.run} sample={sweep.expected}
    selections={p.base.run === group.base.run ? [selection] : []} judgments={[judgment]} />))
async function propose(p: Proposal) {
  await desk(p)
  await click('proposal-scope-' + p.scope)
  const change = p.changes[0]
  if (change.new) await fill('lever-value', change.new)
  for (const key of change.add ?? []) await click('lever-key-' + key)
  await fill('proposal-label', p.label)
  await fill('proposal-purpose', p.purpose)
  await fill('proposal-by', p.created_by)
  await fill('proposal-reason', p.reason)
  replies.set('POST /v1/proposals', p)
  await click('proposal-new')
  el('proposal-' + p.id)
}
async function preview(p: Proposal, name: string) {
  replies.set('POST /v1/proposals/' + p.id + '/previews', fixture(name + '_preview_v1'))
  await click('preview-' + p.id)
}
test('派生缺输入或范围不合时停用，保留原话、选区和判断版本并显示建案错误', async () => {
  await desk()
  await click('proposal-scope-group')
  expect(disabled('proposal-new')).toBe(true)
  expect(document.body.textContent).toContain('增删键')
  await click('proposal-scope-definition')
  expect(disabled('proposal-new')).toBe(true)
  expect(document.body.textContent).toContain('definition')
  await click('proposal-scope-group')
  await fill('proposal-judgment', '1')
  await propose(group)
  expect(body()).toMatchObject({ scope: 'group', base: { run: group.base.run }, selection: { id: selection.id },
    judgment: { id: judgment.id, version: 1 }, reason: group.reason, changes: group.changes })
  replies.set('POST /v1/proposals', failure('bad_request', '范围不合'))
  await fill('proposal-reason', '保留这句原话')
  await click('proposal-new')
  expect(document.body.textContent).toContain('范围不合')
  expect((el('proposal-reason') as HTMLTextAreaElement).value).toBe('保留这句原话')
})

test('预览列出记录、单位、入样、近例和未重算下游，未授权运行显示核心拦截', async () => {
  await propose(group)
  await preview(group, 'group')
  expect(el('preview-records').textContent).toContain('c00650')
  expect(el('preview-records').textContent).toContain('duplicate_text')
  expect(el('preview-units').textContent).toContain('60.714')
  expect(el('preview-panel').textContent).toContain('入样')
  expect(el('preview-panel').textContent).toContain('08-2025-03')
  expect(el('preview-downstream').textContent).toContain('未重算')
  replies.set('POST /v1/proposals/' + group.id + '/runs', fixture('unauthorized'))
  replies.set('GET /v1/refusals', fixture('refusals'))
  await click('run-' + group.id)
  expect(el('refusals').textContent).toContain('没有匹配授权或额度已用尽')
  expect(el('refusals').textContent).toContain(group.id)
  expect(intents()).toHaveLength(0)
})

test('两提案二次确认才授权，运行和采纳分开，逐项展示核对', async () => {
  for (const [p, name] of [[group,'group'],[record,'record']] as const) {
    await propose(p)
    await click('check-' + p.id)
    expect(disabled('authorize')).toBe(true)
    await preview(p, name)
  }
  await click('authorize')
  expect(el('authorization-dialog').textContent).toContain(group.content_sha256)
  expect(el('authorization-dialog').textContent).toContain(record.content_sha256)
  expect(el('authorization-dialog').textContent).toContain('v1')
  await click('cancel-authorization')
  expect(intents()).toHaveLength(0)
  await click('authorize')
  replies.set('AUTHORIZE', fixture('local_auth'))
  await click('authorize-confirm')
  expect(intents()).toHaveLength(1)
  expect(intents()[0][2]).not.toHaveProperty('confirm')
  expect(request.mock.calls.some(([,p]) => p.endsWith('/runs'))).toBe(false)
  for (const [p, name] of [[group,'group'],[record,'record']] as const) {
    replies.set('POST /v1/proposals/' + p.id + '/runs', fixture(name + '_result'))
    await click('run-' + p.id)
    expect(body()).toMatchObject({ authorization: fixture<{id:string}>('local_auth').id })
    replies.set('POST /v1/adoptions', fixture(name + '_adoption'))
    await click('adopt-' + p.id)
    expect(body()).toMatchObject({ proposal: p.id, run: fixture<{run:string}>(name+'_result').run })
    expect(el('adoption-checks').textContent).toContain(p.id)
    for (const label of ['全局规则','范围外','新批次','例外先於規則','基準清單']) {
      expect(el('adoption-checks').textContent).toContain(label)
    }
  }
})

test('不同杠杆组合为 cell，缺依据可授权，失败运行不能采纳', async () => {
  await propose(keep)
  await click('check-' + keep.id)
  expect(disabled('proposal-combine')).toBe(true)
  await propose(definition)
  await click('check-' + definition.id)
  await fill('proposal-reason', cell.reason)
  await fill('proposal-label', cell.label)
  replies.set('POST /v1/proposals', cell)
  await click('proposal-combine')
  expect(body()).toMatchObject({ scope: 'cell', parents: [keep.id, definition.id] })
  await preview(cell, 'cell')
  expect(el('preview-panel').textContent).toContain('c00002')
  await click('check-' + cell.id)
  await click('authorize')
  replies.set('AUTHORIZE', fixture('cell_auth'))
  await click('authorize-confirm')
  replies.set('POST /v1/proposals/' + cell.id + '/runs', fixture('cell_result'))
  await click('run-' + cell.id)
  expect(el('proposal-' + cell.id).textContent).toContain('缺依據')
  expect(disabled('adopt-' + cell.id)).toBe(true)
})

test('扫描按键读取预览，整项确认后执行并显示真实完成度和摘要', async () => {
  await propose(group)
  replies.set('POST /v1/sweeps', sweep)
  replies.set('GET /v1/sweeps/' + sweep.id, fixture('before'))
  await click('sweep-new')
  expect(el('sweep-' + sweep.id).textContent).toContain('48')
  expect(disabled('sweep-run')).toBe(true)
  for (const e of sweep.entries) {
    replies.set('GET /v1/proposals/' + e.proposal + '/previews/' + e.version, previews[e.key])
    await click('sweep-preview-' + e.key)
    expect(el('preview-panel').textContent).toContain(e.proposal)
  }
  await click('check-' + group.id)
  expect(disabled('check-' + sweep.id)).toBe(true)
  await click('check-' + group.id)
  await click('check-' + sweep.id)
  expect(disabled('check-' + group.id)).toBe(true)
  await click('authorize')
  expect(el('authorization-dialog').textContent).toContain(sweep.sweep_sha256)
  expect(el('authorization-dialog').textContent).toContain(sweep.entries[47].content_sha256)
  replies.set('AUTHORIZE', fixture('sweep_auth'))
  await click('authorize-confirm')
  expect(disabled('sweep-run')).toBe(false)
  replies.set('POST /v1/sweeps/' + sweep.id + '/runs', fixture('sweep_result'))
  await click('sweep-run')
  expect(el('sweep-summary').textContent).toContain('48 / 48')
  expect(el('sweep-summary').textContent).toContain('产品月表改变 42 支 · 变号 0 支')
  expect(el('sweep-summary').textContent).toContain('-0.217616347929')
})

test('授权失败须再确认，未确认的同一操作沿用编号', async () => {
  await propose(keep)
  await propose(definition)
  await click('check-' + keep.id)
  await click('check-' + definition.id)
  replies.set('POST /v1/proposals', cell)
  await click('proposal-combine')
  await preview(cell, 'cell')
  await click('check-' + cell.id)
  await click('authorize')
  replies.set('AUTHORIZE', failure('internal', '回执未确认'))
  await click('authorize-confirm')
  expect(document.body.textContent).toContain('回执未确认')
  expect(intents()).toHaveLength(1)
  await click('authorize')
  expect(intents()).toHaveLength(1)
  replies.set('AUTHORIZE', fixture('cell_auth'))
  await click('authorize-confirm')
  expect(intents()[1]).toEqual(intents()[0])
  expect(el('proposal-' + cell.id).textContent).toContain(fixture<{id:string}>('cell_auth').id)
})

test('预览换版后旧授权不能用于新版，不匹配的授权回执不能解锁', async () => {
  for (const [p, name] of [[group,'group'],[record,'record']] as const) {
    await propose(p)
    await preview(p, name)
    await click('check-' + p.id)
  }
  replies.set('AUTHORIZE', fixture('local_auth'))
  await click('authorize')
  await click('authorize-confirm')
  replies.set('POST /v1/proposals/' + group.id + '/previews', fixture('group_preview_v2'))
  await click('preview-' + group.id)
  expect(el('proposal-' + group.id).textContent).toContain('未授权')
  await click('check-' + group.id)
  await click('authorize')
  expect(el('authorization-dialog').textContent).toContain('v2')
  await click('authorize-confirm')
  expect(document.body.textContent).toContain('授权回执与确认范围不符')
  expect(el('proposal-' + group.id).textContent).toContain('未授权')
})

test('扫描摘要读取失败保留固定键，重读恢复，不接受错键预览', async () => {
  await desk()
  replies.set('POST /v1/sweeps', sweep)
  const url = 'GET /v1/sweeps/' + sweep.id
  replies.set(url, failure('internal', '暂时不可读'))
  await click('sweep-new')
  expect(document.body.textContent).toContain('暂时不可读')
  expect(disabled('sweep-run')).toBe(true)
  replies.set(url, fixture('before'))
  await click('sweep-refresh')
  expect(el('sweep-summary').textContent).toContain('0 / 48')
  const [a,b] = sweep.entries
  const path = 'GET /v1/proposals/' + a.proposal + '/previews/' + a.version
  replies.set(path, previews[b.key])
  await click('sweep-preview-' + a.key)
  expect(document.body.textContent).toContain('预览与扫描键不符')
  expect(document.querySelector('[data-testid=preview-panel]')).toBeNull()
  replies.set(path, previews[a.key])
  await click('sweep-preview-' + a.key)
  expect(el('preview-panel').textContent).toContain(a.proposal)
  expect(intents()).toHaveLength(0)
})

test('缺声明或预览失败、范围外变化都不能授权，缺依据完整版本可以', () => {
  expect(authorizable(undefined, false)).toBe(false)
  expect(authorizable('failed', true)).toBe(false)
  expect(authorizable('succeeded', false)).toBe(false)
  expect(authorizable('gap', false)).toBe(false)
  expect(authorizable('gap', true)).toBe(true)
})

test('定义预览保留未定标签和旧值', async () => {
  await propose(definition)
  await preview(definition, 'definition')
  expect(el('preview-records').textContent).toContain('c00002')
  expect(el('preview-records').textContent).toContain('label_state undetermined')
  expect(el('preview-units').textContent).toContain('numerator 2')
  expect(el('preview-units').textContent).toContain('numerator 1')
})

test('restore-one 从 current.restore 初始化，仅提交显式移除的本组键', async () => {
  const entry = fixture<Selection>('restore_selection')
  await act(async () => root.render(<BranchDesk run={entry.context.run} sample={sweep.expected}
    selections={[entry]} judgments={[]} />))
  const id = 'lever-key-08-2025-05'
  expect((el(id) as HTMLInputElement).checked).toBe(true)
  expect(el('lever-current').textContent).toContain('08-2025-05')
  for (const name of ['label','purpose','by','reason']) await fill('proposal-' + name, '测试')
  expect(disabled('proposal-new')).toBe(true)
  await click(id)
  expect(disabled('proposal-new')).toBe(false)
  replies.set('POST /v1/proposals', fixture('conflict'))
  await click('proposal-new')
  expect(body()).toMatchObject({ base: { run: entry.context.run }, changes: [{
    lever: 'restore', base: ['08-2025-05'], add: [], remove: ['08-2025-05']
  }] })
  expect(document.body.textContent).toContain('请求绑定冲突')
  expect(request.mock.calls.filter(([m]) => m === 'POST')).toHaveLength(1)
})

test('网络重试沿用写请求号，409 不自动重发，下次独立操作换号', async () => {
  await desk()
  await click('proposal-scope-batch')
  expect(el('lever-current').textContent).toContain('text')
  await fill('lever-value', 'all')
  for (const name of ['label','purpose','by','reason']) await fill('proposal-' + name, '测试')
  request.mockRejectedValueOnce(Error('网络中断'))
  await click('proposal-new')
  const first = body()
  expect(first).toMatchObject({ changes: [{ lever: 'dedupe', old: 'text', new: 'all' }] })
  expect(document.body.textContent).toContain('网络中断')
  replies.set('POST /v1/proposals', fixture('conflict'))
  await click('proposal-new')
  expect(body()).toEqual(first)
  expect(request.mock.calls.filter(([m]) => m === 'POST')).toHaveLength(2)
  replies.set('POST /v1/proposals', fixture('global_proposal'))
  await click('proposal-new')
  expect(body()).not.toEqual(first)
})

test('重载提案和单项状态区分两个预览、授权绑定与已用额度', async () => {
  replies.set('GET /v1/proposals', fixture('proposals'))
  await desk()
  const id = 'proposal-' + group.id
  const check = () => {
    const text = el(id).textContent!
    for (const word of ['v1','v2','已用 1 / 1',fixture<{id:string}>('local_auth').id,
      fixture<{run:string}>('group_result').run, 'succeeded']) expect(text).toContain(word)
  }
  check()
  replies.set('GET /v1/proposals/' + group.id, fixture('proposal_status_group'))
  await click('refresh-' + group.id)
  expect(request.mock.calls.at(-1)?.[1]).toBe('/v1/proposals/' + group.id)
  check()
  replies.set('GET /v1/proposals/' + group.id + '/previews/1', fixture('group_preview_v1'))
  await click('version-' + group.id + '-1')
  expect(el('preview-panel').textContent).toContain('预览 v1')
  expect(document.querySelector('[data-testid="proposal-' + sweep.entries[0].proposal + '"]')).toBeNull()
  expect(intents()).toHaveLength(0)
})

test('杠杆暂时不可读时禁用，重读后同类增量来自全部入样月份', async () => {
  const path = 'GET /v1/runs/' + group.base.run + '/levers'
  replies.set(path, failure('internal','杠杆读取失败'))
  await desk()
  expect(document.body.textContent).toContain('杠杆读取失败')
  expect(disabled('proposal-new')).toBe(true)
  replies.set(path, fixture('levers_base'))
  await click('branch-reload')
  await click('proposal-scope-class')
  for (const name of ['label','purpose','by','reason']) await fill('proposal-' + name, '测试')
  for (const unit of ['03','04','05']) await click('lever-key-08-2025-' + unit)
  expect(disabled('proposal-new')).toBe(true)
  await click('lever-key-08-2025-06')
  expect(disabled('proposal-new')).toBe(false)
})

test('对照固定共同祖先与完整扫描，切换参考行差值反向，重放显示精确差异并恢复', async () => {
  const table = fixture<{request: {against:string[]; sweep:string}}>('contrast')
  replies.set('GET /v1/proposals', fixture('proposals'))
  await desk()
  const [one,all] = table.request.against
  await click('against-' + one)
  await click('against-' + all)
  await fill('contrast-sweep', table.request.sweep)
  await fill('contrast-focus','08-2025-05')
  await fill('contrast-trace','c00650')
  replies.set('POST /v1/contrast', table)
  await click('contrast-submit')
  expect(body()).toEqual(table.request)
  const row = el('contrast-row-' + one).textContent!
  for (const v of ['48','592','17/28','60.714','-0.293375927104','0.040590998729',
    '-0.372934284613','-0.213817569595','0.051953968896','duplicate_text','changed']) expect(row).toContain(v)
  expect(el('contrast-row-' + all).textContent).toContain('單組恢復 48 支中變號 0 支')
  expect(el('contrast-table').textContent).toContain('不是用戶行為的因果效應')
  replies.set('POST /v1/contrast/verify', fixture('contrast_verify_bad'))
  await click('contrast-verify')
  expect(body()).toEqual(table)
  expect(el('verify-result').textContent).toContain('$.rows[1].delta')
  replies.set('POST /v1/contrast/verify', fixture('contrast_verify_ok'))
  await click('contrast-verify')
  expect(el('verify-result').textContent).toContain('重放通过')
  expect(el('verify-result').textContent).not.toContain('delta')
  replies.set('POST /v1/contrast', fixture('contrast_ref'))
  await click('contrast-ref-' + one)
  expect(body()).toEqual({ ...table.request, ref: one })
  expect(el('contrast-row-' + group.base.run).textContent).toContain('-0.051953968896')
  expect(document.querySelector('[data-testid=verify-result]')).toBeNull()
})

test('样本不同不补差值，四格缺依据保留退出码和逐节点追踪', async () => {
  replies.set('GET /v1/proposals', fixture('proposals_manual'))
  await desk()
  const product = fixture<{run:string}>('product_result')
  await click('against-' + product.run)
  replies.set('POST /v1/contrast', fixture('contrast_product'))
  await click('contrast-submit')
  expect(el('contrast-row-' + product.run).textContent).toContain('樣本不同')
  expect(el('contrast-row-' + product.run).textContent).toContain('差值 —')
  await desk(keep)
  const grid = fixture<{request:{grid:string[]}}>('contrast_grid')
  for (const run of grid.request.grid) await click('against-' + run)
  await fill('contrast-grid',grid.request.grid.join(','))
  await fill('contrast-trace','c00002')
  replies.set('POST /v1/contrast', grid)
  await click('contrast-submit')
  expect(body()).toEqual(grid.request)
  expect(el('contrast-grid-result').textContent).toContain('缺依據')
  expect(el('contrast-row-' + grid.request.grid[2]).textContent).toContain('退出码 3')
  expect(el('contrast-row-' + grid.request.grid[2]).textContent).toContain('c00002')
})

test('界限提交 T03 五列约束，逐列核对计数、极值、赋值及固定提示，失败后可重算', async () => {
  const spec = JSON.parse(readFileSync('../examples/p03-bounds/t03.json','utf8'))
  const outcome = fixture<{ cases: {id:string; legal:number; a_more:number; tie:number; b_more:number
    min_pp:number; max_pp:number; min_assignment:Record<string,number>; max_assignment:Record<string,number>}[] }>('bounds_t03')
  await desk()
  await click('bounds-synthetic')
  for (const g of spec.groups) {
    for (const name of ['positive','denominator']) await fill('bounds-' + g.id + '-' + name,String(g[name]))
    await fill('bounds-' + g.id + '-unknown',g.unknown.join(','))
  }
  for (const [index, c] of spec.cases.entries()) {
    if (index) await click('bounds-add-case')
    await fill('case-' + index,c.id)
    for (const [j, constraint] of c.constraints.entries()) {
      await click('add-constraint-' + index)
      for (const [field,v] of Object.entries(constraint)) await fill([field,index,j].join('-'),String(v))
    }
    delete c.expected
  }
  replies.set('POST /v1/bounds',failure('bad_request','约束无效'))
  await click('bounds-submit')
  expect(body()).toEqual(spec)
  expect(el('bounds-panel').textContent).toContain('约束无效')
  replies.set('POST /v1/bounds',outcome)
  await click('bounds-submit')
  expect(body()).toEqual(spec)
  expect(el('bounds-panel').textContent).toContain('共享賬號本身不是同標的依據')
  for (const r of outcome.cases) {
    const text = el('bounds-row-' + r.id).textContent!
    expect(text).toContain('合法 ' + r.legal + ' · 甲多 ' + r.a_more + ' · 平局 ' + r.tie + ' · 乙多 ' + r.b_more)
    expect(text).toContain('最小 ' + r.min_pp)
    expect(text).toContain('最大 ' + r.max_pp)
    for (const assignment of [r.min_assignment,r.max_assignment]) {
      expect(text).toContain(Object.entries(assignment).map(([k,v]) => k + '=' + v).join('、'))
    }
  }
  await fill('value-1-0','0')
  expect(document.querySelector('[data-testid=bounds-row-independent]')).toBeNull()
})

test('重载未用授权后按绑定版本运行，单笔读回更新额度和结果', async () => {
  replies.set('GET /v1/proposals',fixture('proposals_authorized'))
  await desk()
  const id = 'proposal-' + group.id
  expect(el(id).textContent).toContain('已用 0 / 1')
  expect(el('lever-list').textContent).toContain('restore_record')
  replies.set('GET /v1/proposals/' + group.id + '/previews/1',fixture('group_preview_v1'))
  await click('version-' + group.id + '-1')
  replies.set('POST /v1/proposals/' + group.id + '/runs',fixture('group_result'))
  await click('run-' + group.id)
  expect(body()).toMatchObject({ authorization: fixture<{id:string}>('local_auth').id })
  expect(el(id).textContent).toContain('已用 1 / 1')
  expect(el(id).textContent).toContain(fixture<{run:string}>('group_result').run)
  expect(intents()).toHaveLength(0)
})

test('扫描生成提案只读显示逐键授权、预览和运行，不提供单支授权入口', async () => {
  replies.set('GET /v1/proposals', fixture('proposals'))
  await desk()
  const e = sweep.entries[0]
  const row = el('generated-' + e.proposal)
  expect(row.textContent).toContain(e.key)
  expect(row.textContent).toContain('已用 1 / 1')
  expect(row.textContent).toContain(sweep.id)
  expect(row.textContent).toContain('succeeded')
  expect(row.querySelector('input[type=checkbox]')).toBeNull()
  expect(row.querySelector('[data-testid^=run-]')).toBeNull()
  expect(intents()).toHaveLength(0)
})
