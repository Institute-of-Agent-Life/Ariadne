import type { Eligibility } from './api'

export const questions = {
  duplicate_capture: '是否重复采集', same_account: '是否同一账号', same_event: '是否同一事件',
  same_phenomenon: '是否同一现象', original_speaker: '是否同一原始发言人', text_source: '是否同一文本来源'
}
export type Question = keyof typeof questions
type Facts = Record<string, Record<string, string>>
export interface Judgment {
  schema: string; id: string; version: number; at: string; selection_sha256: string; selection: string
  answers: Record<Question, { value: 'yes' | 'no' | 'undetermined'; basis: string }>
  fields?: string[]; missing_evidence: string[]; supersedes?: number
  matching_fields: Facts; conflicting_fields: Facts
}
export interface Base {
  run: string; run_sha256: string; manifest_sha256: string; levers_sha256: string; lineage_sha256: string; branch: string
}
export interface Change { lever: string; old?: string; new?: string; base?: string[]; add?: string[]; remove?: string[] }
export interface Description { label: string; purpose: string; reason: string; created_by: string }
export type Scope = 'record' | 'group' | 'class' | 'batch' | 'product' | 'definition'
export interface ProposalInput extends Description {
  base: { run: string }; scope: Scope | 'cell' | 'sweep' | 'code'; changes: Change[]
  selection?: { id: string; sha256?: string }; judgment?: { id: string; version: number; sha256?: string }
  parents?: string[]
  code?: { id: string; sha256: string; impact: { scope: string; keys: string[] } }
}
export interface Proposal extends ProposalInput {
  schema: string; id: string; request_id: string; base: Base; generated?: boolean; content_sha256: string; created_at: string
}
type Diff = { old: Record<string, string>; new: Record<string, string> }
export interface Preview {
  schema: string; proposal: string; content_sha256: string; version: number
  status: 'succeeded' | 'failed' | 'gap'; exit_code: number; error?: string; gap?: string; in_scope: boolean
  outside: string[] | null; outputs: Record<string, string>
  records: (Diff & { key: string; change: string })[]; counts: Record<string, number>
  units: (Diff & { unit: string })[]; unchanged_count: number; sample: { added: string[]; removed: string[] }
  downstream: { id: string; status: string }[]; near_misses: { key: string; reason: string }[]
}
export interface Pin {
  proposal: string; content_sha256: string; base_run_sha256: string; version: number; preview_sha256: string
}
export interface Authorization {
  schema: string; id: string; by: string; at: string; note: string; limit: number
  items: (Pin | { sweep: string; sweep_sha256: string })[]
}
export type Intent = { note: string } & (
  { proposals: { id: string; digest: string; base: string; version: number }[] } |
  { sweep: { id: string; digest: string } })
export interface Result {
  run: string; run_sha256: string; status: string; gap?: string; reason?: string; differences?: string
  refusal?: string // a code and what it is about
}
export interface Refusal {
  at: string; proposal: string; request_id: string; requested_by: string; reason: string; scope: string
  authorizations_checked: string[]
}
export interface Sweep {
  schema: string; id: string; base: Base; lever: string; expected: string[]; entries: (Pin & { key: string })[]
  sweep_sha256: string
}
type Row = Pin & Result & {
  key: string; eligibility: Eligibility; estimate: string; se: string; changed: boolean; reversed: boolean
}
export interface Summary {
  schema: string; request_ids?: string[]; request_id?: string; authorization?: string; sweep: string; sweep_sha256: string
  version: number; status: 'complete' | 'partial' | 'not_run'; expected: string[]
  rows: Row[]; failed: Row[]; unrun: Row[]; summary_sha256: string
}
export interface Adoption {
  schema: string; study: string; synthetic: boolean; id: string; proposal: string; run: string; run_sha256: string
  by: string; at: string; status: string; scope: string; reason: string; manifest_sha256: string; changes: Change[]
  priority: string; recheck: string; global: string; outside: string; batch: string; conflicts: string[]
}

// What was decided about exactly these bytes. A record that met an opposite
// decision is undetermined and settles nothing, so it counts last.
export function decision(list: Adoption[], run: string, sha?: string) {
  const mine = list.filter(a => a.run === run && a.run_sha256 === sha)
  return mine.find(a => a.status === 'adopted') ?? mine[0]
}

export interface Lever {
  id: string; label: string; kind: 'enum' | 'option' | 'set'; domain?: string
  values?: Record<string, { label?: string; argv?: string; rule?: { label: string } }>
}
export interface LeverState {
  base: Base
  declaration: { schema: string; study: string; levers: Lever[]; preview?: { append: string[]; outputs: string[] } }
  current: Record<string, string | string[]>
}
export interface AuthorizationState extends Pin {
  id: string; by: string; limit: number; used: number; sweep?: string; sweep_sha256?: string
  runs: { authorization: string; request_id: string; item: number; proposal: string; content_sha256: string
    base_run: string; base_run_sha256: string; preview: { version: number; sha256: string }
    sweep_key: string; result?: Result }[]
}
export interface ProposalState { proposal: Proposal; previews: number[]; authorizations: AuthorizationState[] }
export interface SweepState { sweep: Sweep; summary: Summary | null }
