import { useMemo, useSyncExternalStore } from 'react'
import { api, unwrap, type Method } from '../../api'
import type { Channel, Job, Task } from '../../desk'
import type { StudyId } from '../../research'
import { stands } from '../library/agreed'
import { persist } from '../persist'

interface Open { id: string; sent?: Promise<unknown> }
const open = new Map<string, Open>()

// Letters only. The id of a permission is checked like text that leaves the
// machine, and hexadecimal digits can look like the key of a record.
const letters = (hex: string) => hex.replace(/./g, c => String.fromCharCode('g'.charCodeAt(0) + parseInt(c, 16)))
export const newID = () => letters(crypto.randomUUID().replaceAll('-', ''))
// Everything else may have had an effect.
const refused = ['bad_request', 'unauthorized', 'forbidden', 'restricted', 'not_found', 'ineligible', 'conflict', 'stale', 'access', 'settings', 'sandbox',
  'taken_over', 'risk', 'budget', 'limit', 'draft_conflict', 'refused', 'digest', 'study', 'unsupported', 'file', 'payload_too_large', 'incomplete']
// open_job is an earlier search for the same that is still open. The new one was
// not even registered.
export const definite = (error: unknown) => refused.includes((error as { code?: string }).code ?? '') || !!(error as { reply?: { open_job?: string } }).reply?.open_job

// A request that makes something new or costs money, as it was sent. It stays on
// this machine until the core has answered it, also when the window is gone.
// task is known if the core named it before the request. executor is the program
// that the researcher decided on. The request itself only names its channel.
// draft is the form that the request was made from, as it stood then, and names
// are the files that it is about. place says which form it belongs to, and names the
// study if what is sent does not. The core gets none of these, and of a bare one
// nothing.
export interface Kept {
  id: string; method: Method; path: string; body: Record<string, unknown>; flat?: boolean; bare?: boolean; task?: string; executor?: string
  draft?: { name: string; text: string }; names?: string[]; place?: { use: string; target: string; form: string; study?: StudyId }
}
const box = 'ariadne.unanswered'
const lasting = /^(proposals|tasks|delegations|tasks\/[^/]+\/inputs|jobs\/[^/]+\/review|channels\/[^/]+\/capability)$/
// These have their own place, next to what they are about.
export const ofResearch = (k: Kept) => !!k.place?.study || /^(starts|ideas|directions|library)(\/|$)/.test(k.path)
export const starts = (k: Kept) => k.path === 'tasks' || k.path === 'delegations'
const flying = new Map<string, Promise<unknown>>()
const held = new Map<string, string>() // why a request was not sent again
const watchers = new Set<() => void>()
const watch = (changed: () => void) => { watchers.add(changed); return () => { watchers.delete(changed) } }

export const underway = (id: string) => flying.has(id)
export function unanswered(): Kept[] {
  try { return JSON.parse(localStorage.getItem(box) ?? '[]') } catch { return [] }
}
const notify = () => { for (const changed of watchers) changed() }
export function drop(id: string) {
  for (const [key, entry] of open) if (entry.id === id) open.delete(key)
  held.delete(id)
  // One that stays by mistake is sent again as it was, which changes nothing.
  try { persist(box, unanswered().filter(k => k.id !== id)) } catch { /* no room */ }
  notify()
}
// Requests without an answer. Those that are still under way are marked.
export function useUnanswered() {
  const now = useSyncExternalStore(watch, () => JSON.stringify([localStorage.getItem(box), [...flying.keys()], [...held]]))
  return useMemo(() => unanswered().map(k => ({ ...k, flying: flying.has(k.id), held: held.get(k.id) })), [now])
}

export const deliver = <T>({ id, method, path, body, flat, bare }: Kept) =>
  window.ariadne.request(method, '/v1/' + path, bare ? {} : flat ? { request_id: id, ...body } : { request_id: id, body }).then(unwrap<T>)

// The other side may have the order already, and nothing may invite a second
// one. Only the core knows whether it was confirmed.
async function confirmed(task?: string) {
  try {
    return !!task && (await api<Task>('tasks/' + encodeURIComponent(task))).delegation?.confirmed === true
  } catch { return false }
}

// The channel that a request would start new work on. Other requests stay on
// this machine, or belong to work that keeps the program it began with.
function channelOf({ path, body }: Kept) {
  const [kind, id, action] = path.split('/')
  return kind === 'channels' ? id : kind === 'tasks' && !id || kind === 'delegations' || action === 'review' ? String(body.channel) : ''
}
// Those who show channels read them again when one turns out to be another program.
export const rereads = new Set<() => Promise<unknown>>()
async function swapped(k: Kept) {
  const channel = channelOf(k)
  if (!channel) return ''
  const { channels } = await api<{ channels: Channel[] }>('channels')
  const now = channels.find(c => c.id === channel)?.access?.executor
  if (now && now === k.executor) return ''
  await Promise.allSettled([...rereads].map(read => read()))
  return '「' + channel + '」' + (now ? '的执行程序已经换了' : '现在的执行程序还没有探测过')
}
// What the core has on record of a request, whoever would answer a new one.
async function recorded({ id, path, task }: Kept): Promise<{ task_id?: string } | undefined> {
  try {
    if (path === 'delegations') return await confirmed(task) ? { task_id: task } : undefined
    if (path.startsWith('jobs/')) {
      const sum = new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(id)))
      const name = 'review-' + letters([...sum.slice(0, 16)].map(b => b.toString(16).padStart(2, '0')).join(''))
      return (await api<{ jobs: Job[] }>('jobs')).jobs.some(j => j.request_id === name) ? {} : undefined
    }
    const made = (await api<{ tasks: Task[] }>('tasks')).tasks.find(t => t.agent?.spec.request_id === id)
    return made && { task_id: made.task.task_id }
  } catch { return undefined }
}

// ask stores a request and then sends it, or sends it again as it was. A name
// can stand for another program by then, and that one was not decided on.
export async function ask<T>(k: Kept): Promise<T> {
  const now = flying.get(k.id)
  if (now) return now as Promise<T>
  const old = unanswered().find(x => x.id === k.id)
  const sent = (old ? again<T>(old) : first<T>(k)).finally(() => {
    flying.delete(k.id)
    notify()
  })
  flying.set(k.id, sent)
  notify()
  return sent
}
// It is kept before anything else, so that a second press finds it, and is let go
// if it turns out that it may not be sent.
async function first<T>(k: Kept) {
  const { id, method, path, body, flat, bare, task, executor, draft, names, place } = k
  persist(box, [...unanswered(), { id, method, path, body, flat, bare, task, executor, draft, names, place }])
  const why = await swapped(k).then(why => why && why + '，没有送出。请重新查看后再决定',
    e => '没有核对到通道的执行程序，所以没有送出 · ' + (e as Error).message)
  if (!why) return settle<T>(k)
  drop(id)
  throw Error(why)
}
function hold(k: Kept, why: string): never {
  held.set(k.id, why)
  throw Error(why)
}
async function again<T>(k: Kept) {
  held.delete(k.id)
  const now = await stands(k).catch(e => hold(k, '没有核对到这次检索现在的情况，所以没有重送 · ' + (e as Error).message))
  if (now && !now.done && !now.over) hold(k, now.why)
  if (now) drop(k.id)
  if (now?.done) return {} as T
  if (now) throw Object.assign(Error(now.why), { answered: true })
  const why = await swapped(k).catch(e => hold(k, '没有核对到通道的执行程序，所以没有重送 · ' + (e as Error).message))
  if (!why) return settle<T>(k)
  const done = await recorded(k)
  if (!done) hold(k, why + '，核心里也没有查到这个请求，所以没有重送。要做这件事，请先不再追问，再重新查看并确认')
  drop(k.id)
  return done as T
}
async function settle<T>(k: Kept): Promise<T> {
  try {
    const value = await deliver<T>(k)
    drop(k.id)
    return value
  } catch (e) {
    const error = e as Error & { code?: string }
    const known = error.code === 'unverified' && await confirmed(k.task)
    const answered = known || definite(error)
    if (answered) drop(k.id)
    if (known) return { task_id: k.task } as T
    throw Object.assign(error, { answered })
  }
}

// The object that a path changes: a task, a job, a policy and so on.
const target = (path: string) => path.split('/').slice(0, 2).join('/')

// A write whose answer was lost is sent again with its id, so that it takes
// effect once. After another write to the same object the words may be the
// same but the wish is a new one.
function send<T>(method: Method, path: string, body: object, flat = false, executor?: string): Promise<T> {
  const text = JSON.stringify(body)
  const key = [target(path), method, path, text].join('\n')
  const lasts = method === 'POST' && lasting.test(path)
  const entry = open.get(key) ?? { id: lasts && unanswered().find(k => k.path === path && JSON.stringify(k.body) === text)?.id || newID() }
  open.set(key, entry)
  const request = { id: entry.id, method, path, body: JSON.parse(text), flat, executor }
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
// executor is the program behind the channel that the researcher saw.
export const write = <T = unknown>(path: string, body: object = {}, executor?: string) => send<T>('POST', path, body, false, executor)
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
export const move = <T = unknown>(body: object, executor?: string) => send<T>('POST', 'tasks', body, true, executor)
