import type { Summary, Sweep, SweepState } from '../branch'
import { progress, validateSummary, validateSweep, type SweepGrant } from './sweepRecovery'

type Target = Pick<SweepGrant, 'id' | 'sweep' | 'digest'>
// The target is the researcher's choice. Only verified carries execution rights.
// Keep the last receipt and unresolved diagnostics while rechecking that choice.
type Evidence = { target?: Target; sweep?: Sweep; summary?: Summary; completed?: number; errors: string[] }
export type GrantState = Evidence & (
  | { phase: 'unselected' }
  | { phase: 'draft'; sweep: Sweep }
  | { phase: 'checking' }
  | { phase: 'verified'; target: Target; sweep: Sweep; grant: SweepGrant; completed: number }
  | { phase: 'missing' | 'failed' }
)

export const unselected: GrantState = { phase: 'unselected', errors: [] }

export function locked(state: GrantState) {
  return !!state.target && state.phase !== 'verified'
}

export function canExecute(state: GrantState) {
  return state.phase === 'verified' && state.completed < state.sweep.expected.length &&
    state.summary?.status !== 'complete'
}

export function checking({ target, sweep, summary, completed, errors }: GrantState): GrantState {
  return { phase: 'checking', target, sweep, summary, completed, errors }
}

export function choose(state: GrantState, { id, sweep, digest }: Target): GrantState {
  if (locked(state)) return state
  if (id === state.target?.id) return checking(state)
  return { phase: 'checking', target: { id, sweep, digest }, errors: [],
    sweep: state.sweep?.id === sweep ? state.sweep : undefined }
}

export function fail(state: GrantState, message: string): GrantState {
  return { ...checking(state), phase: 'failed', errors: [...new Set([...state.errors, message])] }
}

export function missing(state: GrantState): GrantState {
  return { ...fail(state, '缺少扫描授权 · ' + state.target?.id), phase: 'missing' }
}

export function verify(state: GrantState, run: string, data: SweepState, grants: SweepGrant[]): GrantState {
  const { target } = state
  const { sweep, summary } = data
  validateSweep(sweep, run)
  if (sweep.id !== (target?.sweep ?? state.sweep?.id) ||
      sweep.sweep_sha256 !== (target?.digest ?? state.sweep?.sweep_sha256)) throw Error('扫描绑定不符')
  const grant = grants.find(g => g.id === target?.id)
  if (target && !grant) return missing(state)
  if (summary) validateSummary(sweep, summary)
  // The latest summary may belong to another grant. Check its binding, but
  // never borrow its progress or select its owner.
  if (summary?.authorization && summary.authorization !== target?.id) {
    const owner = grants.find(g => g.id === summary.authorization)
    if (!owner) throw Error('摘要与扫描授权不符')
    progress(sweep, owner)
  }
  if (!target || !grant) return { phase: 'draft', sweep, errors: [] }
  const { completed } = progress(sweep, grant)
  const own = summary?.authorization === target.id ? summary : undefined
  const last = state.summary
  return { phase: 'verified', target, sweep, grant, completed, errors: [],
    summary: last && (!own || last.version > own.version) ? last : own }
}

export function receive(state: GrantState, sweep: Sweep, id: string, summary: Summary): GrantState {
  validateSummary(sweep, summary)
  if (summary.authorization !== id || state.target?.id !== id || state.target.sweep !== sweep.id ||
      state.target.digest !== sweep.sweep_sha256) throw Error('摘要与扫描授权不符')
  return { ...state, sweep, summary, completed: summary.rows.length }
}
