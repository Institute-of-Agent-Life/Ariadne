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

function fixture<T>(name: string): T {
  return JSON.parse(readFileSync('test/fixtures/p03/' + name + '.json', 'utf8'))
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
const body = () => request.mock.calls.at(-1)![2]
const intents = () => request.mock.calls.filter(([m]) => m === 'AUTHORIZE')
const failure = (code: string, message: string) => ({ error: { code, message, run: null } })

test('身份六问逐项给出依据，补证重开保留旧版本和字段差异', async () => {
  const update = vi.fn()
  replies.set('GET /v1/judgments?selection=' + selection.id, null)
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

// Supply only the edited delta from a real proposal. No lever or proposal-state GET.
const desk = (p = group, change?: Change) => act(async () => root.render(
  <BranchDesk run={p.base.run} sample={sweep.expected} change={change}
    selections={p.base.run === group.base.run ? [selection] : []} judgments={[judgment]} />))
async function propose(p: Proposal) {
  await desk(p, p.changes[0])
  await click('proposal-scope-' + p.scope)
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
  expect(document.body.textContent).toContain('待 P03-D')
  await desk(group, record.changes[0])
  expect(disabled('proposal-new')).toBe(true)
  expect(document.body.textContent).toContain('restore')
  await desk(group, group.changes[0])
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
  replies.set('POST /v1/proposals/' + group.id + '/runs', failure('unauthorized', '没有匹配授权或额度已用尽'))
  replies.set('GET /v1/refusals', [fixture('refusal')])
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
