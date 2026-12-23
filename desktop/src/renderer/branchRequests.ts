import { useSyncExternalStore } from 'react'
import { unselected, type GrantState } from './sweepGrant'
import { api, unwrap } from '../api'
import { persist } from './persist'
import type { Intent, Proposal, ProposalInput, Result, Sweep } from '../branch'

export type Choice = { sweep: Sweep } | { proposals: { proposal: Proposal; version: number }[] }
export type Operation =
  | { kind: '建立提案'; input: ProposalInput }
  | { kind: '生成预览'; proposal: Proposal }
  | { kind: '授权运行'; intent: Intent; choice: Choice }
  | { kind: '运行提案'; proposal: Proposal; authorization: string }
  | { kind: '建立扫描'; base: string }
  | { kind: '执行扫描'; sweep: Sweep; authorization: string }
  | { kind: '采纳'; proposal: string; result: Result; by: string; version: number; authorization: string }

function request(op: Operation): [string, object] {
  switch (op.kind) {
    case '建立提案': return ['proposals', op.input]
    case '生成预览': return ['proposals/' + op.proposal.id + '/previews', {}]
    case '授权运行': return ['AUTHORIZE', op.intent]
    case '运行提案': return ['proposals/' + op.proposal.id + '/runs', { authorization: op.authorization }]
    case '建立扫描': return ['sweeps', { base: op.base, lever: 'restore', each: 'unit' }]
    case '执行扫描': return ['sweeps/' + op.sweep.id + '/runs', { authorization: op.authorization }]
    case '采纳': return ['adoptions', { proposal: op.proposal, run: op.result.run, by: op.by }]
  }
}

// One renderer session spans run changes and dialog/desk remounts. Keep the
// serialized request as well as the bindings needed to display a retry. What
// has no answer yet also outlives the window, and waits there for a person.
type Receipt = { id: string; operation: Operation } & (
  { value: unknown } | { error: unknown; retry: boolean }
)
interface Write {
  receipt?: Receipt
  path: string; body: string; run: string; id: string; operation?: Operation; sending: boolean
}
const box = 'ariadne.branch.unanswered'
function stored(): Write[] {
  try { return JSON.parse(localStorage.getItem(box) ?? '[]') } catch { return [] }
}
function store(writes: Write[]) {
  const open = writes.filter(w => !w.receipt || 'error' in w.receipt && w.receipt.retry)
  persist(box, open.map(w => ({ ...w, receipt: undefined, sending: false })))
}
const sessions = new WeakMap<Window['ariadne'], ReturnType<typeof createSession>>()

function createSession(bridge: Window['ariadne']) {
  let writes = stored()
  const grants = new Map<string, GrantState>()
  function setGrant(run: string, state: GrantState) {
    grants.set(run, state)
    listeners.forEach(notify => notify())
  }
  const listeners = new Set<() => void>()
  function subscribe(listener: () => void) {
    listeners.add(listener)
    return () => { listeners.delete(listener) }
  }
  function update(id: string, next?: Write) {
    writes = writes.filter(w => w.id !== id)
    if (next) writes.push(next)
    // A request that stays by mistake is sent again as it was.
    try { store(writes) } catch { /* no room */ }
    listeners.forEach(notify => notify())
  }

  function acknowledge(receipt: Receipt) {
    const write = writes.find(w => w.receipt === receipt)
    if (!write) return
    update(write.id, 'error' in receipt && receipt.retry ? { ...write, receipt: undefined } : undefined)
  }

  function send<T>(run: string, path: string, fields: object): Promise<T>
  function send(run: string, path: string, fields: object, operation: Operation): Promise<void>
  // Throws at once if the request cannot be stored.
  function send(run: string, path: string, fields: object, operation?: Operation) {
    const body = JSON.stringify(fields)
    const previous = writes.find(w => w.run === run && w.path === path && w.body === body)
    if (previous?.sending || previous?.receipt) throw Error('正在等待原请求回执')
    const write = previous ?? { path, body, run, id: crypto.randomUUID().replaceAll('-', ''), operation, sending: false }
    if (!previous) store([...writes, write])
    update(write.id, { ...write, sending: true })
    return settle(write, path, operation)
  }
  async function settle(write: Write, path: string, operation?: Operation) {
    try {
      const payload = JSON.parse(write.body)
      const value = path === 'AUTHORIZE'
        ? unwrap(await bridge.request('AUTHORIZE', write.id, payload))
        : await api(path, { ...payload, request_id: write.id })
      if (!operation) {
        update(write.id)
        return value
      }
      update(write.id, { ...write, sending: false, receipt: { id: write.id, operation, value } })
    } catch (error) {
      const code = (error as { code?: string }).code
      // Transport failures can have codes too (e.g. ECONNRESET). Only
      // definite API rejections end this operation without a receipt.
      const rejected = ['bad_request','unauthorized','forbidden','not_found','ineligible','conflict','stale'].includes(code ?? '')
      if (!operation) {
        update(write.id, rejected ? undefined : { ...write, sending: false })
        throw error
      }
      update(write.id, { ...write, sending: false, receipt: { id: write.id, operation, error, retry: !rejected } })
    }
  }
  return { grants, setGrant, send, acknowledge, subscribe, snapshot: () => writes }
}

export function useBranchWrites(run = '') {
  const bridge = window.ariadne
  let session = sessions.get(bridge)
  if (!session) {
    session = createSession(bridge)
    sessions.set(bridge, session)
  }
  const { grants, setGrant, send, acknowledge, subscribe, snapshot } = session
  const grant = useSyncExternalStore(subscribe, () => grants.get(run) ?? unselected)
  const current = useSyncExternalStore(subscribe, snapshot).filter(w => w.run === run)
  return {
    grant, setGrant: (next: GrantState) => setGrant(run, next),
    receipt: current.find(w => w.receipt)?.receipt,
    acknowledge,
    sending: current.some(w => w.sending || w.receipt),
    pending: current.flatMap(w => !w.sending && !w.receipt && w.operation ? [{ id: w.id, operation: w.operation }] : []),
    submit: (op: Operation) => send(run, ...request(op), op),
    post: <T>(path: 'judgments', fields: object) => send<T>(run, path, fields)
  }
}
