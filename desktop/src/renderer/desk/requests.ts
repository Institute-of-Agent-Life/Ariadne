import { unwrap, type Method } from '../../api'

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

// The object that a path changes: a task, a job, a policy and so on.
const target = (path: string) => path.split('/').slice(0, 2).join('/')

// A write whose answer was lost is sent again with its id, so that it takes
// effect once. After another write to the same object the words may be the
// same but the wish is a new one.
function send<T>(method: Method, path: string, body: object, flat = false): Promise<T> {
  const key = [target(path), method, path, JSON.stringify(body)].join('\n')
  const entry = open.get(key) ?? { id: newID() }
  open.set(key, entry)
  entry.sent ??= window.ariadne.request(method, '/v1/' + path, flat
    ? { request_id: entry.id, ...body } : { request_id: entry.id, body }).then(unwrap<T>).then(value => {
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
// are one request, so both carry the id of the form.
export function order<T>(path: 'tasks' | 'delegations', id: string, body: object) {
  return window.ariadne.request('POST', '/v1/' + path, { request_id: id, ...body }).then(unwrap<T>)
}
// Moving a task to another channel happens in one step.
export const move = <T = unknown>(body: object) => send<T>('POST', 'tasks', body, true)
