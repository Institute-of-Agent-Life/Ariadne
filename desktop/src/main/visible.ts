import type { Job, Task } from '../desk'
import { realpathSync } from 'node:fs'
import { isAbsolute, resolve } from 'node:path'

// What the page may see of an answer. The core also tells where credentials,
// runs and its token are, which only this process needs.
type Shape = true | [Shape] | { [name: string]: Shape }

const names = <T extends string>(...list: T[]) => Object.fromEntries(list.map(n => [n, true])) as Record<T, true>

const job: Record<keyof Job, Shape> = {
  ...names('job_id', 'request_id', 'task_id', 'parent', 'kind', 'tool', 'executor', 'exec', 'outcome', 'waiting', 'stop_requested', 'cost_state', 'cost',
    'note', 'accepted', 'proposal', 'content_sha256', 'code_change', 'context_id', 'pausable', 'background', 'risk', 'verdict', 'price'),
  args: names('library', 'price'),
  receipt: names('run', 'run_sha256', 'reason', 'ended_at'),
  resolution: names('outcome', 'reason', 'provider_id', 'usage', 'not_found', 'accept_risk')
}
const item = names('passed', 'at', 'version', 'command', 'request_id', 'detail', 'without')
const access = {
  ...names('executor', 'study', 'synthetic'), found: item, handshake: item, authenticated: item, authorized: item, sample_passed: item,
  steps: [names('name', 'passed', 'detail')] as [Shape]
}
const task: Record<keyof Task, Shape> = {
  ...names('state', 'paused', 'background', 'takeover'),
  task: names('task_id', 'study', 'synthetic', 'branch', 'selection', 'goal', 'channel', 'by', 'continues_from'),
  agent: {
    ...names('stopped', 'evidence', 'usage'),
    spec: names('kind', 'request_id', 'base_run', 'fields', 'limits'),
    inputs: [names('input_id')],
    turns: [{ ...names('n', 'job_id', 'exec', 'outcome', 'cost_state', 'cost', 'egress_id', 'model_requested', 'model_reported', 'text'),
      calls: [names('call_id', 'tool', 'outcome', 'reason', 'job_id', 'run')] }],
    handoff: { ...names('from_task', 'last_step', 'disagreements', 'gaps', 'unverified', 'forbidden', 'returned'), facts: [names('job_id', 'kind', 'run')] }
  },
  delegation: {
    ...names('provider', 'base_run', 'work_id', 'trial', 'confirmed', 'leftover'),
    result: { ...names('code_change', 'reasons'), changes: [names('path', 'op', 'kind')], exit: names('code') },
    observation: names('execution', 'artifacts', 'outcome', 'works', 'reasons'),
    cancellations: [names('work_id', 'state')]
  },
  jobs: [job]
}

// The first that fits counts. Any other answer holds nothing of the kind.
const shapes: [RegExp, Shape][] = [
  [/^core$/, names('pid')],
  [/^tasks\/[^/]+\/takeover$/, { ...names('takeover', 'cost', 'drafts'), jobs: [job] }],
  [/^tasks\/[^/]+\/(pause|resume|inputs)$/, names('task_id', 'paused', 'running', 'overruled', 'input_id')],
  [/^tasks\/[^/]+\/handback$/, names('handback', 'budget')],
  [/^tasks\/[^/]+(\/stop)?$/, task],
  [/^tasks$/, { tasks: [task], ...names('created', 'task_id', 'visible_copy') }],
  [/^jobs(\?.*)?$/, { jobs: [job] }],
  [/^(jobs\/.+|budget\/confirm)$/, job],
  [/^events\?/, { events: [names('seq', 'type', 'task_id', 'job_id', 'withheld')] }],
  [/^channels(\?.*)?$/, { channels: [{ ...names('id', 'provider', 'endpoint', 'problem', 'model'), access }] }],
  [/^channels\/[^/]+\/(probe|capability)$/, access],
  [/^egress\//, names('content')]
]

function keep(value: unknown, shape: Shape): unknown {
  if (shape === true || value === null || typeof value !== 'object') return value
  if (Array.isArray(shape)) return Array.isArray(value) ? value.map(v => keep(v, shape[0])) : undefined
  return Object.fromEntries(Object.entries(value).flatMap(([name, v]) => Object.hasOwn(shape, name) ? [[name, keep(v, shape[name])]] : []))
}
// The content of an event stays here. The page learns whether the core held it
// back. The note about a repair of the log never has any.
function marked(reply: unknown) {
  const { events } = Object(reply) as { events?: unknown }
  return { events: Array.isArray(events) ? events.map(e => ({ ...e, withheld: e?.data === null && e.type !== 'log_repaired' })) : null }
}
export function visible(path: string, reply: unknown) {
  const at = path.replace(/^\/v1\//, '')
  const shape = shapes.find(([pattern]) => pattern.test(at))?.[1]
  return !shape || reply && typeof reply === 'object' && 'error' in reply ? reply : keep(at.startsWith('events?') ? marked(reply) : reply, shape)
}

// The reason of a failed start stays, without the places on this machine.
export function hide(text: string, where: { bin: string; runs: string; workspace: string }) {
  const known = Object.entries({ bin: '[核心程序]', runs: '[运行目录]', workspace: '[工作区]' }).flatMap(([key, name]) => {
    const path = where[key as keyof typeof where]
    if (!isAbsolute(path) && !path.includes('/')) return []
    try { return [[path, name], [resolve(path), name], [realpathSync(path), name]] } catch { return [[path, name], [resolve(path), name]] }
  }).sort((a, b) => b[0].length - a[0].length)
  for (const [path, name] of known) text = text.replaceAll(path, name)
  return text
    // A path in a message of the system ends with a colon and may hold spaces.
    .replace(/(?<=\b(?:open|openat|stat|lstat|mkdir|mkdirat|rename|readlink|unlinkat|chdir|exec) )\/[^\n]*?(?=: )/g, '[路径]')
    .replace(/(?<![\w/.\]]|\w:(?=\/\/))\/[^\s"'“”‘’，。；：、（）()]+?(?=:?(?:[\s"'“”‘’，。；：、（）()]|$))/g, '[路径]')
    .replace(/[a-f0-9]{64}/gi, '[已隐藏]')
    .replace(/\b[A-Z][A-Z0-9_]*(TOKEN|KEY|SECRET|PASSWORD|CREDENTIAL)[A-Z0-9_]*\b/g, '[已隐藏]')
}
