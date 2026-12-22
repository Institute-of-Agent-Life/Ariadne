import { useMemo, useSyncExternalStore } from 'react'
import { api, unwrap, type Method } from '../../api'
import type { Task } from '../../desk'
import { persist } from '../persist'

interface Open { id: string; sent?: Promise<unknown> }
const open = new Map<string, Open>()

// Letters only. The id of a permission is checked like text that leaves the
// machine, and hexadecimal digits can look like the key of a record.
export const newID = () => crypto.randomUUID().replaceAll('-', '')
  .replace(/./g, c => String.fromCharCode('g'.charCodeAt(0) + parseInt(c, 16)))
// Everything else may have had an effect.
const refused = ['bad_request', 'unauthorized', 'forbidden', 'restricted', 'not_found', 'ineligible', 'conflict', 'stale', 'access', 'settings', 'sandbox',
  'taken_over', 'risk', 'budget', 'limit', 'draft_conflict']
export const definite = (error: unknown) => refused.includes((error as { code?: string }).code ?? '')

// A request that makes something new or costs money, as it was sent. It stays on
// this machine until the core has answered it, also when the window is gone.
// task is known if the core named it before the request.
export interface Kept { id: string; method: Method; path: string; body: Record<string, unknown>; flat?: boolean; task?: string }
const box = 'ariadne.unanswered'
const lasting = /^(proposals|tasks|delegations|tasks\/[^/]+\/inputs|jobs\/[^/]+\/review|channels\/[^/]+\/capability)$/
export const starts = (k: Kept) => k.path === 'tasks' || k.path === 'delegations'
const flying = new Map<string, Promise<unknown>>()
const watchers = new Set<() => void>()
const watch = (changed: () => void) => { watchers.add(changed); return () => { watchers.delete(changed) } }

function unanswered(): Kept[] {
  try { return JSON.parse(localStorage.getItem(box) ?? '[]') } catch { return [] }
}
const notify = () => { for (const changed of watchers) changed() }
export function drop(id: string) {
  for (const [key, entry] of open) if (entry.id === id) open.delete(key)
  // One that stays by mistake is sent again as it was, which changes nothing.
  try { persist(box, unanswered().filter(k => k.id !== id)) } catch { /* no room */ }
  notify()
}
// Requests without an answer. Those that are still under way are marked.
export function useUnanswered() {
  const now = useSyncExternalStore(watch, () => (localStorage.getItem(box) ?? '') + '\n' + [...flying.keys()].join())
  return useMemo(() => unanswered().map(k => ({ ...k, flying: flying.has(k.id) })), [now])
}

export const deliver = <T>({ id, method, path, body, flat }: Kept) =>
  window.ariadne.request(method, '/v1/' + path, flat ? { request_id: id, ...body } : { request_id: id, body }).then(unwrap<T>)

// The other side may have the order already, and nothing may invite a second
// one. Only the core knows whether it was confirmed.
async function confirmed(task?: string) {
  try {
    return !!task && (await api<Task>('tasks/' + encodeURIComponent(task))).delegation?.confirmed === true
  } catch { return false }
}

// ask stores a request and then sends it, or sends it again as it was.
export async function ask<T>(k: Kept): Promise<T> {
  const now = flying.get(k.id)
  if (now) return now as Promise<T>
  const { id, method, path, body, flat, task } = k
  if (!unanswered().some(x => x.id === id)) persist(box, [...unanswered(), { id, method, path, body, flat, task }])
  const sent = settle<T>(k)
  flying.set(id, sent)
  notify()
  return sent
}
async function settle<T>(k: Kept): Promise<T> {
  try {
    const value = await deliver<T>(k)
    flying.delete(k.id)
    drop(k.id)
    return value
  } catch (e) {
    const error = e as Error & { code?: string }
    const known = error.code === 'unverified' && await confirmed(k.task)
    const answered = known || definite(error)
    flying.delete(k.id)
    if (answered) drop(k.id)
    else notify()
    if (known) return { task_id: k.task } as T
    throw Object.assign(error, { answered })
  }
}

// The object that a path changes: a task, a job, a policy and so on.
const target = (path: string) => path.split('/').slice(0, 2).join('/')

// A write whose answer was lost is sent again with its id, so that it takes
// effect once. After another write to the same object the words may be the
// same but the wish is a new one.
function send<T>(method: Method, path: string, body: object, flat = false): Promise<T> {
  const text = JSON.stringify(body)
  const key = [target(path), method, path, text].join('\n')
  const lasts = method === 'POST' && lasting.test(path)
  const entry = open.get(key) ?? { id: lasts && unanswered().find(k => k.path === path && JSON.stringify(k.body) === text)?.id || newID() }
  open.set(key, entry)
  const request = { id: entry.id, method, path, body: JSON.parse(text), flat }
  entry.sent ??= (lasts ? ask<T>(request) : deliver<T>(request)).then(value => {
    for (const other of open.keys()) if (other.startsWith(target(path) + '\n')) open.delete(other)
    return value
  }, error => {
    entry.sent = undefined
    if (definite(error)) open.delete(key)
    throw error
  })
  return entry.sent as Promise<T>
}
export const write = <T = unknown>(path: string, body: object = {}) => send<T>('POST', path, body)
// A proposal keeps its request id at the top as well.
export const propose = <T = unknown>(body: object) => send<T>('POST', 'proposals', body, true)
// The main process adds the phrase of the decision.
export const decide = <T = unknown>(path: string, body: object) => send<T>('CONFIRM', path, body)

// A new task shows first what would leave the machine. Asking and confirming
// are one request, so both carry the id of the form. This is the asking.
export function order<T>(path: 'tasks' | 'delegations', id: string, body: object) {
  return window.ariadne.request('POST', '/v1/' + path, { request_id: id, ...body }).then(unwrap<T>)
}
// Moving a task to another channel happens in one step.
export const move = <T = unknown>(body: object) => send<T>('POST', 'tasks', body, true)
