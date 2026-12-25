import type { Listed } from './research'

export type MapName = 'tree' | 'theory' | 'flow'
export interface Context {
  study: string
  branch: string
  run: string
  map: MapName
  object: {
    kind: 'run' | 'coefficient' | 'theory_node' | 'theory_edge' | 'flow_node' | 'unit' | 'record' | 'selection'
    id: string
  }
  anchor: { term: string } | null
  sample: string[]
  time: { from: string; to: string } | null
}
export interface Location {
  context: Context
  back: Context
  highlight: string[]
  candidates: { id: string; label: string; relation: string }[]
  missing: { relation: string; detail: string; actions: string[] }[]
}
type Check = { ok: boolean; reason: string | null }
export interface Eligibility { archive: Check; run: Check & { status: string }; extract: Check; lineage: Check }
export interface Coefficient {
  term: string; label: string; estimate: string | null; se: string | null; n: number | null
}
export interface Run {
  run_id: string
  eligibility: Eligibility
  coefficient?: Coefficient | null
  comparable_runs?: string[]
}
export type Conflicts = { field: string; runs: string[] }[]
// A sample and a real study can share an id. The core tells them apart by both,
// and so does everything here that asks whether two studies are the same.
export const studyKey = (s: { id: string; synthetic: boolean }) => s.id + '/' + s.synthetic
export interface Tree {
  studies: {
    id: string; question: string; synthetic: boolean; conflicts: Conflicts
    // Added by the window: where the study began, and what its runs call it.
    start?: Listed; declared?: string
    branches: {
      id: string; parent: string | null; label: string; purpose: string; conflicts: Conflicts; runs: Run[]
    }[]
  }[]
  unassigned: Run[]
}

interface Versions { rule_version: string | null; label_version: string | null; source: string | null }
export interface Stop {
  at: { level: string; id: string }
  level: string; reason: string; keys: string[]; versions: Versions; detail: string
}
export interface TheoryNode { id: string; kind: string; label: string }
export interface FlowNode extends TheoryNode {
  available: boolean; stop: Stop | null; before: number | null; after: number | null
  level?: string; file?: string; key?: string; detail?: string; terms?: string[]
}
export interface Edge { id: string; from: string; to: string; kind?: string; term?: string }
export interface Maps {
  theory: { nodes: TheoryNode[]; edges: Edge[] }
  flow: { nodes: FlowNode[]; edges: Edge[] }
  binds: { theory: string; flow: string; relation: string }[]
  rules: Record<string, Rule>
}
interface Rule { label: string; dedupe: string; weights: string; missing: string; threshold: string; restore: string }
interface UnitSummary {
  unit: string; product: string | null; time: string | null; in_sample: boolean | null
  status: 'verified' | 'conflict' | 'partial' | 'stopped'
}
export interface Distribution extends Coefficient {
  units: (UnitSummary & { members: number | null; kept: number | null })[]
}
export interface Counts {
  members: number; sources_verified: number; complete: boolean
  accounts: number | null; texts: number | null; accounts_verified: number; texts_verified: number
}
type FractionPart = { value: string; members: string[] } | null
export interface Unit extends UnitSummary {
  value: string | null; computable: boolean | null; numerator: FractionPart; denominator: FractionPart
  excluded: { key: string; reason_code: string; reason: string }[]
  weights: Record<string, string> | null
  rule: (Rule & { code: string }) | null
  rule_version: string | null; label_version: string | null
  counts: (Counts & { independent_events: 'unknown' }) | null
  groups: (Counts & { group: string; representative: string; status: 'verified' | 'conflict' })[]
  members: { key: string; kept: boolean; participates: boolean | null; status: string; stop: Stop | null }[]
  conflicts: { check: string; detail: string; keys: string[] }[]
  missing_total: number | null; missing_keys: string[]; stop?: Stop | null
}
export type Path = { level: string; id: string; label: string }[]
export interface CommentRecord {
  key: string; text: string | null; account: string | null; source: string | null; unit: string | null
  membership: {
    kept: boolean; reason_code: string; reason: string; weight: string; in_numerator: boolean
    group: string; representative: string; rule: string; rule_version: string; label_version: string
  } | null
  participates: boolean | null; path_up: Path; stop: Stop | null
}
export interface Fragment { run: string; record: string; start: number; end: number }
export interface Submission { request_id: string; context: Context; items: Fragment[]; note: string }
export interface Selection extends Submission {
  schema: 'ariadne.selection/v1'; id: string; created_at: string; question: string; synthetic: boolean
  items: (Fragment & Versions & {
    text: string; record_sha256: string; unit: string; state: 'ok' | 'text_changed' | 'source_missing' | 'path_blocked'
    path_up: Path | null; stop: Stop | null; saved_path_up?: Path; verified?: boolean
  })[]
  status: 'ok' | 'text_changed' | 'source_missing' | 'path_blocked' | 'run_unverifiable' | 'run_missing'
}
export interface Archive { selections: Selection[]; damaged: { name: string; reason: string }[] }

// The columns of the archived records.
export interface Fields { key: string; account: string; text: string; label: string; relations: string[] }

// CONFIRM adds the phrase of a decision in the main process. CLOSING answers
// once the researcher wants to close the window, and LEAVE lets it close. PICK
// lets the researcher choose files, and CHUNK sends a part of a chosen one.
export type Method = 'GET' | 'POST' | 'AUTHORIZE' | 'CONFIRM' | 'CLOSING' | 'LEAVE' | 'PICK' | 'CHUNK'
declare global {
  interface Window { ariadne: { request(method: Method, path: string, body?: unknown): Promise<unknown> } }
}

export function problems(checks: Eligibility) {
  const names = { archive: '封存', run: '运行', extract: '提取', lineage: '来源声明' }
  return (Object.keys(names) as (keyof Eligibility)[]).flatMap(key =>
    checks[key].ok ? [] : [names[key] + ' · ' + (checks[key].reason ?? '未通过')])
}

export async function api<T>(path: string, body?: unknown): Promise<T> {
  const reply = await window.ariadne.request(body === undefined ? 'GET' : 'POST', '/v1/' + path, body)
  return unwrap<T>(reply)
}

// Why some of several readings failed, each reason once.
export const reasons = (list: PromiseSettledResult<unknown>[]) =>
  [...new Set(list.flatMap(r => r.status === 'rejected' ? [(r.reason as Error).message] : []))]

// The core gives no result that it cannot note as seen. The rest of its work goes on.
export const said = ({ code, message }: { code: string; message: string }) => (code === 'unrecorded' ? '内容暂时不能显示 · ' : '') + message

export function unwrap<T>(reply: unknown): T {
  if (reply && typeof reply === 'object' && 'error' in reply && reply.error && typeof reply.error === 'object') {
    const error = reply.error as { code: string; message: string; run: Eligibility | null }
    throw Object.assign(Error([said(error), ...error.run ? problems(error.run) : []].join(' · ')),
      { code: error.code, reply })
  }
  return reply as T
}
