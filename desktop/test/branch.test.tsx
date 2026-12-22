// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { Selection } from '../src/api'
import type { Proposal, Preview, Judgment, Sweep, Change } from '../src/branch'
import { requestCore } from '../src/main/core'
import { App } from '../src/renderer/App'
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
  localStorage.clear()
  window.ariadne = { request }
  request.mockClear()
  replies.clear()
  for (const name of ['base','merge','restore_one']) {
    const data = fixture<{base:{run:string}}>('levers_' + name)
    replies.set('GET /v1/runs/' + data.base.run + '/levers', data)
    if (name !== 'merge') replies.set('GET /v1/runs/' + data.base.run + '/coefficient',fixture('coefficient_' + name))
  }
  replies.set('GET /v1/proposals', fixture('proposals_empty'))
  replies.set('GET /v1/sweeps/' + sweep.id, fixture('before'))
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
  <BranchDesk key={p.base.run} run={p.base.run}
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
  expect(document.body.textContent).toContain('基准未提供该杠杆或旧值 · 定义')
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
    expect(disabled('adopt-' + p.id)).toBe(true)
    await fill('adoption-run-' + p.id,fixture<{run:string}>(name+'_result').run)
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
  replies.set('GET /v1/proposals',fixture('proposals_sweep_ready'))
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
  expect(el('preview-units').textContent).toContain('分子 2')
  expect(el('preview-units').textContent).toContain('分子 1')
})

test('restore-one 从 current.restore 初始化，仅提交显式移除的本组键', async () => {
  const entry = fixture<Selection>('restore_selection')
  await act(async () => root.render(<BranchDesk run={entry.context.run}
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
  // The codes are only in the part that has to be unfolded.
  const seen = el('contrast-table').cloneNode(true) as HTMLElement
  seen.querySelectorAll('.raw').forEach(node => node.remove())
  for (const v of ['清洗成员 · 有变化 · 排除（同文只计首条），权重 0 → 保留','入样 · 没有变化 · 入样 → 入样','变号']) expect(seen.textContent).toContain(v)
  for (const v of ['duplicate_text','same_value','determined','reversed · ','valid',one,all]) expect(seen.textContent).not.toContain(v)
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

async function app() {
  replies.set('GET /v1/tree', fixture('baseline_tree'))
  replies.set('GET /v1/selections', fixture('selections'))
  replies.set('GET /v1/selections/' + selection.id, fixture('selection_saved'))
  replies.set('POST /v1/locate', fixture('locate_selection'))
  await act(async () => root.render(<App />))
}
const openRun = (id: string) => act(async () => el('tree-run-' + id).querySelector('button')!.click())
const keys = () => Array.from(document.querySelectorAll<HTMLElement>('[data-testid^=lever-key-]'),
  e => e.dataset.testid!.slice('lever-key-'.length))
const describeProposal = async () => {
  for (const name of ['label','purpose','by','reason']) await fill('proposal-' + name, '测试')
}
const months = ['08-2025-03','08-2025-04','08-2025-05','08-2025-06']

test.each(['运行','系数','选区返回','restore-one'])('F1 %s 同类取完整入样差集并保留语境', async route => {
  const restore = route === 'restore-one'
  const run = restore ? fixture<Selection>('restore_selection').context.run : group.base.run
  await app()
  if (route === '选区返回') {
    await act(async () => el('selection-card-' + selection.id).querySelector<HTMLButtonElement>('[data-testid=selection-back]')!.click())
  } else if (route === '系数') await click('coef-' + run)
  else await openRun(run)
  const context = el('context-bar').textContent
  expect(el('ctx-sample').title.split('、').filter(Boolean)).toHaveLength(route === '选区返回' ? 1 : route === '系数' ? 48 : 0)
  await click('proposal-scope-class')
  const base = restore ? ['08-2025-05'] : []
  const add = months.filter(k => !base.includes(k))
  expect(keys()).toEqual(add)
  await describeProposal()
  for (const key of add) {
    expect(disabled('proposal-new')).toBe(true)
    await click('lever-key-' + key)
  }
  expect(el('context-bar').textContent).toBe(context)
  replies.set('POST /v1/proposals', fixture(restore ? 'class_restore_one' : 'class_base'))
  await click('proposal-new')
  expect(body()).toMatchObject({ base: { run }, scope: 'class', changes: [{ lever: 'restore', base, add, remove: [] }] })
})

test('F1 入样读取失败禁用同类，重读恢复', async () => {
  await app()
  await openRun(group.base.run)
  const path = 'GET /v1/runs/' + group.base.run + '/coefficient'
  replies.set(path, failure('internal','完整名单暂不可读'))
  await click('proposal-scope-class')
  await describeProposal()
  expect(document.body.textContent).toContain('完整名单暂不可读')
  expect(disabled('proposal-new')).toBe(true)
  replies.set(path, fixture('coefficient_base'))
  await click('branch-reload')
  expect(keys()).toEqual(months)
})

test.each(['提案','扫描'])('F2 %s 授权回执丢失后恢复备注与绑定，取消不发送', async kind => {
  if (kind === '扫描') {
    await desk()
    replies.set('POST /v1/sweeps', sweep)
    await click('sweep-new')
    await click('check-' + sweep.id)
  } else {
    for (const [p, name] of [[group,'group'],[record,'record']] as const) {
      await propose(p)
      await preview(p, name)
      await click('check-' + p.id)
    }
  }
  const note = '保留  非空备注\n仅本次'
  await click('authorize')
  await act(async () => {
    const box = el('authorization-dialog').querySelector('textarea')!
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value')!.set!.call(box,note)
    box.dispatchEvent(new Event('input',{ bubbles:true }))
  })
  const dialog = el('authorization-dialog').textContent
  const accepted = new Set<string>()
  const receipt = fixture(kind === '扫描' ? 'sweep_auth' : 'local_auth')
  const transport = vi.fn(async (_url: string, init: RequestInit) => {
    accepted.add(JSON.parse(String(init.body)).request_id)
    if (transport.mock.calls.length === 1) throw Error('回执丢失')
    return new Response(JSON.stringify(receipt))
  })
  vi.stubGlobal('fetch', transport)
  const forward = (_method: string, id: string, intent?: unknown) =>
    requestCore({ url: 'http://127.0.0.1:49200', token: 'ab'.repeat(32) }, 'AUTHORIZE', id, intent)
  request.mockImplementationOnce(forward)
  await click('authorize-confirm')
  expect(body()).toMatchObject({ note })
  await click('authorize')
  expect(el('authorization-dialog').querySelector('textarea')!.value).toBe(note)
  expect(el('authorization-dialog').textContent).toBe(dialog)
  await click('cancel-authorization')
  expect(intents()).toHaveLength(1)
  await desk(keep)
  await desk()
  await click('retry-authorization')
  expect(el('authorization-dialog').querySelector('textarea')!.value).toBe(note)
  expect(el('authorization-dialog').textContent).toBe(dialog)
  expect(intents()).toHaveLength(1)
  if (kind === '扫描') replies.set('GET /v1/proposals',fixture('proposals_sweep_ready'))
  request.mockImplementationOnce(forward)
  await click('authorize-confirm')
  expect(intents()).toHaveLength(2)
  expect(JSON.stringify(intents()[1])).toBe(JSON.stringify(intents()[0]))
  expect(transport).toHaveBeenCalledTimes(2)
  expect(transport.mock.calls[1][1].body).toBe(transport.mock.calls[0][1].body)
  expect(JSON.parse(String(transport.mock.calls[1][1].body))).toMatchObject({ note, confirm: '我授权运行这些提案' })
  expect(accepted.size).toBe(1)
})

test('F2 切换运行后重试预览只发布一个版本', async () => {
  await app()
  replies.set('GET /v1/proposals',fixture('proposals_manual'))
  await openRun(group.base.run)
  const path = '/v1/proposals/' + record.id + '/previews'
  const published = new Set()
  const send = () => {
    request.mockImplementationOnce(async (_m,_p,data) => {
      published.add(JSON.stringify(data))
      if (request.mock.calls.filter(([,p]) => p === path).length === 1) {
        throw Object.assign(Error('回执丢失'), { code: 'ECONNRESET' })
      }
      return fixture('record_preview_v1')
    })
    return click('preview-' + record.id)
  }
  await send()
  await openRun(keep.base.run)
  await openRun(group.base.run)
  await send()
  expect(request.mock.calls.filter(([,p]) => p === path)).toHaveLength(2)
  expect(published.size).toBe(1)
  expect(el('preview-panel').textContent).toContain('预览 v1')
})


test.each([
  ['未执行','proposals_sweep_ready',0],
  ['部分完成','proposals_sweep_partial',1],
  ['全部完成','proposals',48]
] as const)('F3 %s 重读和重挂载沿用逐键授权', async (_name, role, done) => {
  replies.set('GET /v1/proposals', fixture(role))
  replies.set('GET /v1/sweeps/' + sweep.id, fixture(done === 48 ? 'after' : 'before'))
  const check = () => {
    expect(el('sweep-summary').textContent).toContain(done + ' / 48')
    expect(disabled('sweep-run')).toBe(done === 48)
  }
  await desk()
  await selectGrant(grantA)
  check()
  await click('branch-reload')
  check()
  await desk(keep)
  await desk()
  expect(selectedGrant()).toBe(grantA)
  check()
  replies.set('POST /v1/sweeps/' + sweep.id + '/runs', fixture('sweep_result'))
  await click('sweep-run')
  if (done !== 48) expect(body()).toMatchObject({ authorization: fixture<{id:string}>('sweep_auth').id })
  else expect(request.mock.calls.filter(([m]) => m === 'POST')).toHaveLength(0)
  expect(el('sweep-summary').textContent).toContain('产品月表改变 42 支 · 变号 0 支')
  expect(disabled('sweep-run')).toBe(true)
  expect(intents()).toHaveLength(0)
})

const adopt = 'adopt-' + group.id
const selectRun = 'adoption-run-' + group.id
async function version(n: number) {
  replies.set('GET /v1/proposals/' + group.id + '/previews/' + n,fixture('group_preview_v' + n))
  await click('version-' + group.id + '-' + n)
}
test('F4 v2 不可采纳 v1，切回后须明确选中成功运行', async () => {
  replies.set('GET /v1/proposals', fixture('proposals_manual'))
  await desk()
  await fill('proposal-by',group.created_by)
  await version(2)
  expect(disabled(adopt)).toBe(true)
  await version(1)
  expect(disabled(adopt)).toBe(true)
  const run = fixture<{run:string}>('group_result').run
  await fill(selectRun,run)
  expect(disabled(adopt)).toBe(false)
  await version(2)
  expect(disabled(adopt)).toBe(true)
  await version(1)
  expect(disabled(adopt)).toBe(true)
  await fill(selectRun,run)
  replies.set('POST /v1/adoptions',fixture('group_adoption'))
  await click(adopt)
  expect(body()).toMatchObject({ run,proposal:group.id })
})

test('F4 多次成功运行重载后逐一选择并核对授权与预览', async () => {
  replies.set('GET /v1/proposals', fixture('proposals_multiple'))
  await desk()
  await click('branch-reload')
  await fill('proposal-by',group.created_by)
  await version(1)
  expect(disabled(adopt)).toBe(true)
  for (const [name,grant] of [['group','local'],['repeat','repeat']]) {
    const run = fixture<{run:string}>(name+'_result').run
    const auth = fixture<{id:string}>(grant+'_auth').id
    await fill(selectRun,run)
    const label = (el(selectRun) as HTMLSelectElement).selectedOptions[0].textContent!
    for (const text of [run,auth,'v1']) expect(label).toContain(text)
    replies.set('POST /v1/adoptions',fixture(name+'_adoption'))
    await click(adopt)
    expect(body()).toMatchObject({ run, proposal:group.id })
  }
})

test('F4 预留未完成与失败结果均不可选', async () => {
  replies.set('GET /v1/proposals', fixture('proposals_pending'))
  await desk()
  await version(1)
  await fill('proposal-by',group.created_by)
  expect(el('proposal-' + group.id).textContent).toContain('已预留')
  expect(el(selectRun).querySelectorAll('option')).toHaveLength(1)
  expect(disabled(adopt)).toBe(true)
  replies.set('GET /v1/proposals', fixture('proposals_manual'))
  await desk(cell)
  await fill('proposal-by',group.created_by)
  expect(el('adoption-run-' + cell.id).querySelectorAll('option')).toHaveLength(1)
  expect(disabled('adopt-' + cell.id)).toBe(true)
})

test('F1 尚未读到完整入样时说明原因并禁用', async () => {
  await app()
  await click('coef-' + group.base.run)
  let finish!: (v: unknown) => void
  replies.set('GET /v1/runs/' + group.base.run + '/coefficient',new Promise(resolve => { finish = resolve }))
  await click('proposal-scope-class')
  expect(document.body.textContent).toContain('正在读取完整入样名单')
  expect(disabled('proposal-new')).toBe(true)
  await act(async () => finish(fixture('coefficient_base')))
  expect(keys()).toEqual(months)
})

test('F2 重挂载后原样重试建案与建立扫描', async () => {
  await desk()
  await click('lever-key-08-2025-05')
  await describeProposal()
  for (const [button,path,role] of [['proposal-new','proposals','group_proposal'],['sweep-new','sweeps','sweep']]) {
    request.mockRejectedValueOnce(Error('回执丢失'))
    await click(button)
    const original = body()
    await desk(keep)
    await desk()
    replies.set('POST /v1/' + path,fixture(role))
    await click('retry-write')
    expect(JSON.stringify(body())).toEqual(JSON.stringify(original))
    expect(request.mock.calls.filter(([m,p]) => m === 'POST' && p === '/v1/' + path)).toHaveLength(2)
  }
})

test('重开窗口后没有答复的建案仍在，不自动重发，重试沿用原请求', async () => {
  await desk()
  await click('lever-key-08-2025-05')
  await describeProposal()
  request.mockRejectedValueOnce(Error('回执丢失'))
  await click('proposal-new')
  const original = body()
  await act(async () => root.unmount())
  window.ariadne = { request } // a new window has a bridge of its own
  root = createRoot(document.body.appendChild(document.createElement('div')))
  await desk()
  const posts = () => request.mock.calls.filter(([m]) => m === 'POST')
  expect(posts()).toHaveLength(1)
  replies.set('POST /v1/proposals', group)
  await click('retry-write')
  expect(posts()).toHaveLength(2)
  expect(JSON.stringify(body())).toEqual(JSON.stringify(original))
  expect(JSON.parse(localStorage.getItem('ariadne.branch.unanswered')!)).toEqual([])
})

test.each(['提案','扫描'])('F2 %s 已用额度后仍可重取原运行回执', async kind => {
  const scan = kind === '扫描'
  replies.set('GET /v1/proposals',fixture(scan ? 'proposals_sweep_ready' : 'proposals_authorized'))
  await desk()
  if (scan) await selectGrant(grantA)
  else await version(1)
  request.mockRejectedValueOnce(Error('回执丢失'))
  await click(scan ? 'sweep-run' : 'run-' + group.id)
  const original = request.mock.calls.filter(([m]) => m === 'POST').at(-1)!
  await desk(keep)
  replies.set('GET /v1/proposals',fixture('proposals'))
  replies.set('GET /v1/sweeps/' + sweep.id, fixture('after'))
  await desk()
  replies.set('POST ' + original[1],fixture(scan ? 'sweep_result' : 'group_result'))
  expect(disabled(scan ? 'sweep-run' : 'run-' + group.id)).toBe(true)
  await click('retry-write')
  const posts = request.mock.calls.filter(([m]) => m === 'POST')
  expect(posts).toHaveLength(2)
  expect(JSON.stringify(posts[1])).toBe(JSON.stringify(original))
  expect(intents()).toHaveLength(0)
})

test('F2 采纳回执丢失后重试原研究者与运行', async () => {
  replies.set('GET /v1/proposals', fixture('proposals_manual'))
  await desk()
  await version(1)
  await fill('proposal-by',group.created_by)
  await fill(selectRun,fixture<{run:string}>('group_result').run)
  request.mockRejectedValueOnce(Error('回执丢失'))
  await click(adopt)
  const original = body()
  await desk(keep)
  await desk()
  replies.set('POST /v1/adoptions',fixture('group_adoption'))
  await click('retry-write')
  expect(request.mock.calls.filter(([m]) => m === 'POST')).toHaveLength(2)
  expect(body()).toEqual(original)
  expect(el('adoption-checks').textContent).toContain(group.id)
})

test('F3 刚授权后重读保留执行入口，摘要失败先停用再恢复', async () => {
  await desk()
  replies.set('POST /v1/sweeps',sweep)
  await click('sweep-new')
  await click('check-' + sweep.id)
  await click('authorize')
  replies.set('AUTHORIZE',fixture('sweep_auth'))
  replies.set('GET /v1/proposals',fixture('proposals_sweep_ready'))
  await click('authorize-confirm')
  expect(disabled('sweep-run')).toBe(false)
  replies.set('GET /v1/proposals',fixture('proposals_sweep_ready'))
  await click('branch-reload')
  expect(disabled('sweep-run')).toBe(false)
  replies.set('GET /v1/sweeps/' + sweep.id,failure('internal','摘要读取失败'))
  await click('sweep-refresh')
  expect(disabled('sweep-run')).toBe(true)
  replies.set('GET /v1/sweeps/' + sweep.id,fixture('before'))
  await click('sweep-refresh')
  expect(disabled('sweep-run')).toBe(false)
  expect(intents()).toHaveLength(1)
})

function delayed(path: string) {
  let release!: (reply: unknown) => void
  replies.set(path, new Promise(resolve => { release = resolve }))
  return (name: string) => act(async () => release(fixture(name)))
}
const posts = () => request.mock.calls.filter(([m]) => m === 'POST')

test('r5 F1 建立扫描回执交给切回后的运行', async () => {
  await desk()
  const finish = delayed('POST /v1/sweeps')
  await click('sweep-new')
  await desk(keep)
  await desk()
  expect(document.querySelector('[data-testid=sweep-summary]')).toBeNull()
  await finish('sweep')
  expect(el('sweep-' + sweep.id).textContent).toContain('48')
  expect(el('sweep-summary').textContent).toContain('0 / 48')
  expect(disabled('sweep-run')).toBe(true)
  expect(posts()).toHaveLength(1)
})

test('r5 F1 执行回执替换切回后读到的部分进度，不再派发', async () => {
  replies.set('GET /v1/proposals',fixture('proposals_sweep_ready'))
  await desk()
  await selectGrant(grantA)
  const finish = delayed('POST /v1/sweeps/' + sweep.id + '/runs')
  await click('sweep-run')
  await desk(keep)
  replies.set('GET /v1/proposals',fixture('proposals_sweep_partial'))
  await desk()
  expect(el('sweep-summary').textContent).toContain('1 / 48')
  await finish('sweep_result')
  expect(el('sweep-summary').textContent).toContain('48 / 48')
  expect(disabled('sweep-run')).toBe(true)
  await click('sweep-run')
  expect(posts()).toHaveLength(1)
  expect(intents()).toHaveLength(0)
})

test('r5 F1 预览 409 切回后可见且不重发', async () => {
  replies.set('GET /v1/proposals', fixture('proposals_manual'))
  await desk()
  const finish = delayed('POST /v1/proposals/' + group.id + '/previews')
  await click('preview-' + group.id)
  await desk(keep)
  await desk()
  el('proposal-' + group.id)
  await finish('conflict')
  expect(document.querySelector('.derive [role=alert]')?.textContent ?? '').toContain('请求绑定冲突')
  expect(document.querySelector('[data-testid=retry-write]')).toBeNull()
  expect(posts()).toHaveLength(1)
})

test('r5 F1 离开期间收到预览，返回后只交付一次', async () => {
  replies.set('GET /v1/proposals',fixture('proposals_manual'))
  await desk()
  const finish = delayed('POST /v1/proposals/' + group.id + '/previews')
  await click('preview-' + group.id)
  await desk(keep)
  await finish('group_preview_v2')
  expect(document.querySelector('[data-testid=preview-panel]')).toBeNull()
  await desk()
  expect(el('preview-panel').textContent).toContain('预览 v2')
  await desk(keep)
  await desk()
  expect(document.querySelector('[data-testid=preview-panel]')).toBeNull()
  expect(posts()).toHaveLength(1)
})

test('r5 F1 回执先于重挂载的旧列表到达时保留完成摘要', async () => {
  replies.set('GET /v1/proposals',fixture('proposals_sweep_ready'))
  await desk()
  await selectGrant(grantA)
  const finish = delayed('POST /v1/sweeps/' + sweep.id + '/runs')
  await click('sweep-run')
  await desk(keep)
  const load = delayed('GET /v1/proposals')
  await desk()
  await finish('sweep_result')
  await load('proposals_sweep_partial')
  expect(el('sweep-summary').textContent).toContain('48 / 48')
  expect(disabled('sweep-run')).toBe(true)
  expect(posts()).toHaveLength(1)
})

async function selectGrant(id: string) {
  const select = Array.from(document.querySelectorAll('select')).find(node =>
    Array.from(node.options).some(option => option.value === id))
  expect(select).toBeTruthy()
  await act(async () => {
    select!.value = id
    select!.dispatchEvent(new Event('change', { bubbles: true }))
  })
}

test('r5 F2 A 完成、B 未执行，重读和切换后只用 B 运行', async () => {
  const a = fixture<{id:string}>('sweep_auth').id
  const b = fixture<{id:string}>('sweep_auth_b').id
  replies.set('GET /v1/proposals',fixture('proposals_dual_ready'))
  replies.set('GET /v1/sweeps/' + sweep.id,fixture('after'))
  await desk()
  for (const grant of [a,b,a,b]) {
    await selectGrant(grant)
    expect(document.body.textContent).not.toContain('摘要与扫描授权不符')
    expect(el('sweep-summary').textContent).toContain(grant === a ? '48 / 48' : '0 / 48')
    expect(disabled('sweep-run')).toBe(grant === a)
  }
  await click('branch-reload')
  await click('sweep-refresh')
  expect(el('sweep-summary').textContent).toContain('0 / 48')
  expect(disabled('sweep-run')).toBe(false)
  replies.set('POST /v1/sweeps/' + sweep.id + '/runs',fixture('sweep_result_b'))
  await click('sweep-run')
  expect(body()).toMatchObject({ authorization:b })
  expect(posts()).toHaveLength(1)
  expect(el('sweep-summary').textContent).toContain('48 / 48')
  expect(disabled('sweep-run')).toBe(true)
  expect(intents()).toHaveLength(0)
})

test('r5 F2 最新摘要属于 B 时，A 按逐键成功结果停用且不借用 B 的摘要', async () => {
  const a = fixture<{id:string}>('sweep_auth').id
  const b = fixture<{id:string}>('sweep_auth_b').id
  replies.set('GET /v1/proposals',fixture('proposals_dual_done'))
  replies.set('GET /v1/sweeps/' + sweep.id,fixture('after_b'))
  await desk()
  await selectGrant(b)
  expect(el('sweep-summary').textContent).toContain('摘要 v2')
  await selectGrant(a)
  expect(el('sweep-summary').textContent).toContain('48 / 48')
  expect(el('sweep-summary').textContent).not.toContain('摘要 v2')
  expect(disabled('sweep-run')).toBe(true)
  await click('sweep-refresh')
  expect(disabled('sweep-run')).toBe(true)
  expect(posts()).toHaveLength(0)
  expect(intents()).toHaveLength(0)
})

test('r5 F2 扫描执行 POST 的回执仍须匹配所选授权', async () => {
  const b = fixture<{id:string}>('sweep_auth_b').id
  replies.set('GET /v1/proposals',fixture('proposals_dual_ready'))
  replies.set('GET /v1/sweeps/' + sweep.id,fixture('after'))
  await desk()
  await selectGrant(b)
  replies.set('POST /v1/sweeps/' + sweep.id + '/runs',fixture('sweep_result'))
  await click('sweep-run')
  expect(posts()).toHaveLength(1)
  expect(body()).toMatchObject({ authorization:b })
  expect(document.body.textContent).toContain('摘要与扫描授权不符')
  expect(disabled('sweep-run')).toBe(true)
  expect(el('sweep-summary').textContent).toContain('0 / 48')
  expect(intents()).toHaveLength(0)
})

test('r5 F1 重挂载接收完成回执后切回对应的扫描授权', async () => {
  const a = fixture<{id:string}>('sweep_auth').id
  const b = fixture<{id:string}>('sweep_auth_b').id
  replies.set('GET /v1/proposals',fixture('proposals_dual_ready'))
  replies.set('GET /v1/sweeps/' + sweep.id,fixture('after'))
  await desk()
  await selectGrant(b)
  const finish = delayed('POST /v1/sweeps/' + sweep.id + '/runs')
  await click('sweep-run')
  expect(posts()).toHaveLength(1)
  await desk(keep)
  await desk()
  await finish('sweep_result_b')
  expect(el('sweep-summary').textContent).toContain('摘要 v2')
  expect(disabled('sweep-run')).toBe(true)
  expect(body()).toMatchObject({ authorization:b })
  replies.set('GET /v1/proposals',fixture('proposals_dual_done'))
  replies.set('GET /v1/sweeps/' + sweep.id,fixture('after_b'))
  await selectGrant(a)
  expect(el('sweep-summary').textContent).not.toContain('摘要 v2')
  expect(disabled('sweep-run')).toBe(true)
  expect(intents()).toHaveLength(0)
})

test('r5 F2 最新摘要的授权缺少逐键绑定时停用，重读后恢复', async () => {
  const a = fixture<{id:string}>('sweep_auth').id
  replies.set('GET /v1/proposals',fixture('proposals_sweep_ready'))
  replies.set('GET /v1/sweeps/' + sweep.id,fixture('after_b'))
  await desk()
  await selectGrant(grantA)
  expect(disabled('sweep-run')).toBe(true)
  expect(document.body.textContent).toContain('摘要与扫描授权不符')
  replies.set('GET /v1/proposals',fixture('proposals_dual_done'))
  await click('sweep-refresh')
  expect(el('sweep-summary').textContent).toContain('48 / 48')
  expect(el('sweep-summary').textContent).not.toContain('摘要 v2')
  expect(disabled('sweep-run')).toBe(true)
  await selectGrant(a)
  expect(disabled('sweep-run')).toBe(true)
  expect(posts()).toHaveLength(0)
  expect(intents()).toHaveLength(0)
})

const grantA = fixture<{id:string}>('sweep_auth').id
const grantB = fixture<{id:string}>('sweep_auth_b').id
const sweepGet = 'GET /v1/sweeps/' + sweep.id
const sweepPost = 'POST /v1/sweeps/' + sweep.id + '/runs'

test('P03-F 双授权依次完成，往返选择不退回旧进度', async () => {
  replies.set('GET /v1/proposals',fixture('proposals_dual_unused'))
  await desk()
  for (const [grant, result, after, list] of [
    [grantA,'sweep_result','after','proposals_dual_ready'],
    [grantB,'sweep_result_b','after_b','proposals_dual_done']
  ]) {
    await selectGrant(grant)
    expect(el('sweep-summary').textContent).toContain('0 / 48')
    replies.set(sweepPost,fixture(result))
    await click('sweep-run')
    expect(body()).toMatchObject({authorization:grant})
    replies.set(sweepGet,fixture(after))
    replies.set('GET /v1/proposals',fixture(list))
    expect(el('sweep-summary').textContent).toContain('48 / 48')
  }
  for (const id of [grantA,grantB,grantA,grantB]) {
    await selectGrant(id)
    expect(el('sweep-summary').textContent).toContain('48 / 48')
    expect(disabled('sweep-run')).toBe(true)
    await click('sweep-run')
  }
  expect(posts()).toHaveLength(2)
  expect(intents()).toHaveLength(0)
})

test('P03-F 切换授权时逐键读取失败不得沿用旧额度', async () => {
  replies.set('GET /v1/proposals',fixture('proposals_dual_unused'))
  await desk()
  replies.set(sweepGet,fixture('after_b'))
  replies.set('GET /v1/proposals',failure('internal','逐键读取失败'))
  await selectGrant(grantA)
  expect(disabled('sweep-run')).toBe(true)
  expect(document.body.textContent).toContain('逐键读取失败')
  replies.set('GET /v1/proposals',fixture('proposals_dual_done'))
  await click('sweep-refresh')
  expect(el('sweep-summary').textContent).toContain('48 / 48')
  expect(disabled('sweep-run')).toBe(true)
  expect(posts()).toHaveLength(0)
})

test('P03-F 重挂载列表失败后保留完成回执、原授权及重读入口', async () => {
  replies.set('GET /v1/proposals',fixture('proposals_sweep_ready'))
  await desk()
  await selectGrant(grantA)
  const finish = delayed(sweepPost)
  await click('sweep-run')
  await desk(keep)
  replies.set('GET /v1/proposals',failure('internal','列表暂不可读'))
  await desk()
  await finish('sweep_result')
  const completed = () => {
    expect(el('sweep-summary').textContent).toContain('48 / 48')
    expect(disabled('sweep-run')).toBe(true)
    expect(disabled('check-' + sweep.id)).toBe(true)
    expect(disabled('authorize')).toBe(true)
  }
  completed()
  expect(document.body.textContent).toContain('列表暂不可读')
  const listReads = () => request.mock.calls.filter(([,path]) => path === '/v1/proposals').length
  const before = listReads()
  for (const [name,role] of [['读取拦截记录','refusals'],['读取采纳记录','adoptions']]) {
    replies.set('GET /v1/' + role,fixture(role))
    const button = Array.from(document.querySelectorAll('button')).find(b => b.textContent === name)!
    await act(async () => button.click())
    expect(request.mock.calls.at(-1)?.slice(0,2)).toEqual(['GET','/v1/' + role])
    expect(listReads()).toBe(before)
    expect.soft(document.querySelector('.derive [role=alert]')?.textContent ?? '').toContain('列表暂不可读')
    expect(disabled('sweep-refresh')).toBe(false)
    completed()
  }
  replies.set(sweepGet,fixture('after'))
  await click('sweep-refresh')
  completed()
  expect(document.body.textContent).toContain('列表暂不可读')
  replies.set('GET /v1/proposals',fixture('proposals'))
  await click('sweep-refresh')
  completed()
  expect(document.body.textContent).not.toContain('列表暂不可读')
  expect(document.querySelector('option[value="' + grantA + '"]:checked')).toBeTruthy()
  expect(posts()).toHaveLength(1)
  expect(intents()).toHaveLength(0)
})


const selectedGrant = () => document.querySelector<HTMLOptionElement>('option[value^="auth-"]:checked')?.value
test('P03-F 多份扫描授权初次载入时等待研究者选择', async () => {
  replies.set('GET /v1/proposals',fixture('proposals_dual_unused'))
  await desk()
  expect(selectedGrant()).toBeUndefined()
  expect(document.querySelector('[data-testid="sweep-run"]')).toBeNull()
  await selectGrant(grantA)
  expect(selectedGrant()).toBe(grantA)
  expect(disabled('sweep-run')).toBe(false)
  expect(posts()).toHaveLength(0)
  expect(intents()).toHaveLength(0)
})

async function completeDuringOutage(id:string, result:string) {
  replies.set('GET /v1/proposals',fixture('proposals_dual_unused'))
  await desk()
  await selectGrant(id)
  const finish = delayed(sweepPost)
  await click('sweep-run')
  expect(body()).toMatchObject({authorization:id})
  await desk(keep)
  replies.set('GET /v1/proposals',failure('internal','列表暂不可读'))
  await desk()
  await finish(result)
  expect(el('sweep-summary').textContent).toContain('48 / 48')
  await click('branch-reload')
  expect(document.body.textContent).toContain('列表暂不可读')
}

function checkLockedSweep() {
  expect(el('sweep-summary').textContent).toContain('48 / 48')
  expect(disabled('sweep-run')).toBe(true)
  expect(disabled('check-' + sweep.id)).toBe(true)
  expect(disabled('authorize')).toBe(true)
  expect(disabled('sweep-refresh')).toBe(false)
  expect(posts()).toHaveLength(1)
  expect(intents()).toHaveLength(0)
}

test('P03-F 完整重读失败后恢复原授权的完成摘要，不改选未使用授权', async () => {
  await completeDuringOutage(grantA,'sweep_result')
  checkLockedSweep()
  replies.set('GET /v1/proposals',fixture('proposals_dual_ready'))
  replies.set(sweepGet,fixture('after'))
  await click('branch-reload')
  expect(selectedGrant()).toBe(grantA)
  expect(document.body.textContent).not.toContain('列表暂不可读')
  checkLockedSweep()
})

test('P03-F 完整重读仅剩另一份未使用授权时保留原回执，原授权恢复才解锁核验', async () => {
  // The single-grant HTTP snapshot contains only grantA, so select grantB here.
  await completeDuringOutage(grantB,'sweep_result_b')
  replies.set('GET /v1/proposals',fixture('proposals_sweep_ready'))
  replies.set(sweepGet,fixture('after_b'))
  await click('branch-reload')
  expect(selectedGrant()).not.toBe(grantA)
  expect(document.body.textContent).toContain('缺少扫描授权 · ' + grantB)
  expect(document.body.textContent).toContain('列表暂不可读')
  checkLockedSweep()
  const reads = () => request.mock.calls.filter(([,path]) => path === '/v1/proposals' || path === '/v1/sweeps/' + sweep.id)
  const before = reads().length
  await selectGrant(grantA)
  expect.soft(reads()).toHaveLength(before)
  for (const [name,role] of [['读取采纳记录','adoptions'],['读取拦截记录','refusals']]) {
    replies.set('GET /v1/' + role,fixture(role))
    const button = Array.from(document.querySelectorAll('button')).find(b => b.textContent === name)!
    await act(async () => button.click())
    expect(request.mock.calls.at(-1)?.slice(0,2)).toEqual(['GET','/v1/' + role])
    expect.soft(document.querySelector('.derive [role=alert]')?.textContent ?? '').toContain('缺少扫描授权 · ' + grantB)
    expect.soft(document.querySelector('.derive [role=alert]')?.textContent ?? '').toContain('列表暂不可读')
    expect.soft(document.querySelector('[data-testid="sweep-summary"]')?.textContent ?? '').toContain('48 / 48')
  }
  expect.soft(document.querySelector('option[value="' + grantA + '"]')?.closest('select')?.disabled).toBe(true)
  checkLockedSweep()
  replies.set('GET /v1/proposals',fixture('proposals_dual_done'))
  const verify = delayed(sweepGet)
  await click('branch-reload')
  expect(selectedGrant()).toBeUndefined()
  expect(document.body.textContent).toContain('列表暂不可读')
  expect(el('sweep-summary').textContent).toContain('48 / 48')
  await verify('after_b')
  expect(selectedGrant()).toBe(grantB)
  expect(document.querySelector('.derive [role=alert]')).toBeNull()
  checkLockedSweep()
})


test('r7 F1 只有一份授权也等研究者选择',async () => {
  replies.set('GET /v1/proposals',fixture('proposals_sweep_ready'))
  await desk()
  expect(selectedGrant()).toBeUndefined()
  expect(request.mock.calls.filter(([,p]) => p.includes('/sweeps/'))).toHaveLength(0)
  await selectGrant(grantA)
  expect(selectedGrant()).toBe(grantA)
  expect(disabled('sweep-run')).toBe(false)
})

test.each(['完整重读','切换运行后重挂载'])('r7 F1 选择 B 核验失败，%s 只剩 A 时不改选',async path => {
  replies.set('GET /v1/proposals',fixture('proposals_dual_unused'))
  await desk()
  replies.set(sweepGet,failure('internal','扫描读取失败'))
  await selectGrant(grantB)
  expect(document.body.textContent).toContain('扫描读取失败')
  if (path === '切换运行后重挂载') await desk(keep)
  replies.set('GET /v1/proposals',fixture('proposals_sweep_ready'))
  replies.set(sweepGet,fixture('before'))
  if (path === '切换运行后重挂载') await desk()
  else await click('branch-reload')
  expect.soft(selectedGrant()).not.toBe(grantA)
  const alert = document.querySelector('.derive [role=alert]')?.textContent ?? ''
  expect.soft(alert).toContain('缺少扫描授权 · ' + grantB)
  expect.soft(alert).toContain('扫描读取失败')
  expect.soft(document.querySelector('[data-testid="sweep-run"]:enabled')).toBeNull()
  expect.soft(request.mock.calls.filter(([,p]) => p.includes('/sweeps/'))).toHaveLength(1)
  replies.set('GET /v1/proposals',fixture('proposals_dual_unused'))
  await click('branch-reload')
  expect(selectedGrant()).toBe(grantB)
  expect(document.querySelector('.derive [role=alert]')).toBeNull()
  expect(disabled('sweep-run')).toBe(false)
  expect(posts()).toHaveLength(0)
  expect(intents()).toHaveLength(0)
})

test('r7 原执行请求重试也须先恢复选定授权', async () => {
  replies.set('GET /v1/proposals',fixture('proposals_dual_unused'))
  await desk()
  await selectGrant(grantB)
  request.mockRejectedValueOnce(Error('回执丢失'))
  await click('sweep-run')
  const original = body()
  replies.set('GET /v1/proposals',fixture('proposals_sweep_ready'))
  await click('branch-reload')
  expect(disabled('retry-write')).toBe(true)
  await click('retry-write')
  expect(posts()).toHaveLength(1)
  replies.set('GET /v1/proposals',fixture('proposals_dual_unused'))
  replies.set(sweepPost,fixture('sweep_result_b'))
  await click('sweep-refresh')
  expect(selectedGrant()).toBe(grantB)
  await click('retry-write')
  expect(posts()).toHaveLength(2)
  expect(body()).toEqual(original)
  expect(intents()).toHaveLength(0)
})

test('为一个选区填好改动和判断后又存了新选区，建案仍用原来那一个', async () => {
  await desk()
  await click('proposal-scope-group')
  await click('lever-key-' + group.changes[0].add![0])
  await fill('proposal-judgment', '1')
  for (const [key, value] of [['label', group.label], ['purpose', group.purpose], ['by', group.created_by], ['reason', group.reason]]) {
    await fill('proposal-' + key, value)
  }
  const newer = { ...selection, id: 'sel-' + 'd'.repeat(32) }
  await act(async () => root.render(<BranchDesk key={group.base.run} run={group.base.run} selections={[newer, selection]}
    judgments={[judgment, { ...judgment, selection: newer.id }]} />))
  replies.set('POST /v1/proposals', group)
  await click('proposal-new')
  expect(body()).toMatchObject({ selection: { id: selection.id }, judgment: { id: judgment.id, version: 1 } })
})

test('界限的计数只收能精确表示的整数', async () => {
  await desk()
  for (const [key, value] of [['a-positive', '0'], ['a-denominator', '5'], ['b-positive', '2'], ['b-denominator', '5']]) await fill('bounds-' + key, value)
  await fill('case-0', 'x')
  expect(disabled('bounds-submit')).toBe(false)
  for (const [key, value, good] of [['a-positive', '9007199254740995', '0'], ['b-positive', '1.5', '1'], ['b-denominator', '0', '9007199254740991']]) {
    await fill('bounds-' + key, value)
    expect(disabled('bounds-submit'), key).toBe(true)
    await fill('bounds-' + key, good)
    expect(disabled('bounds-submit'), key).toBe(false)
  }
})

test('本机存不下请求时，建案和授权都不送出，填好的内容还在', async () => {
  await propose(group)
  await preview(group, 'group')
  await click('check-' + group.id)
  request.mockClear()
  const room = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new DOMException('满了', 'QuotaExceededError') })
  await fill('proposal-reason', '另一句原话')
  await click('proposal-new')
  expect(request.mock.calls).toEqual([])
  expect(document.body.textContent).toContain('没有送出')
  expect((el('proposal-reason') as HTMLTextAreaElement).value).toBe('另一句原话')
  expect(document.querySelector('[data-testid=retry-write]')).toBeNull()
  await click('authorize')
  const note = document.querySelector<HTMLTextAreaElement>('[data-testid=authorization-dialog] textarea')!
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(note, '只跑一次')
    note.dispatchEvent(new Event('input', { bubbles: true }))
  })
  await click('authorize-confirm')
  expect(intents()).toEqual([])
  expect(el('authorization-dialog').textContent).toContain('没有送出')
  room.mockRestore()
  // With room again the same words go out, once, and are kept until answered.
  await click('authorize-confirm')
  expect(intents()).toHaveLength(1)
  expect(intents()[0][2]).toMatchObject({ note: '只跑一次' })
  expect(JSON.parse(localStorage.getItem('ariadne.branch.unanswered')!)).toHaveLength(1)
})
