import type { AuthorizationState, Pin, ProposalState, Summary, Sweep } from '../branch'

export interface SweepGrant {
  id: string
  sweep: string
  digest: string
  members: { state: ProposalState; grant: AuthorizationState }[]
}

export function sweepGrants(states: ProposalState[]) {
  const grants = new Map<string, SweepGrant>()
  for (const state of states) {
    for (const grant of state.authorizations) {
      if (!grant.sweep || !grant.sweep_sha256) continue
      const group = grants.get(grant.id) ?? {
        id: grant.id, sweep: grant.sweep, digest: grant.sweep_sha256, members: []
      }
      group.members.push({ state, grant })
      grants.set(grant.id, group)
    }
  }
  return [...grants.values()]
}

function matches(a: Pin, b: Pin) {
  return a.proposal === b.proposal && a.content_sha256 === b.content_sha256 &&
    a.base_run_sha256 === b.base_run_sha256 && a.version === b.version && a.preview_sha256 === b.preview_sha256
}

export function validateSweep(s: Sweep, run: string) {
  if (s.base.run !== run || s.lever !== 'restore' || !s.expected.length ||
    s.entries.length !== s.expected.length || new Set(s.expected).size !== s.expected.length ||
    new Set(s.entries.map(e => e.proposal)).size !== s.entries.length ||
    s.entries.some((e,i) => e.key !== s.expected[i] || e.base_run_sha256 !== s.base.run_sha256)) {
    throw Error('扫描基准或键不符')
  }
}

// GET sweeps validates the expected sample against the archive. Match every
// entry to the same grant before offering to resume, even without a summary.
export function progress(s: Sweep, group: SweepGrant) {
  const members = new Map(group.members.map(m => [m.state.proposal.id, m]))
  if (group.sweep !== s.id || group.digest !== s.sweep_sha256 || group.members.length !== s.expected.length) {
    throw Error('扫描授权或键数不符')
  }
  let completed = 0
  for (const e of s.entries) {
    const member = members.get(e.proposal)
    if (!member) throw Error('缺少扫描键授权 · ' + e.key)
    const { state, grant } = member
    const p = state.proposal
    if (!p.generated || p.scope !== 'sweep' || p.content_sha256 !== e.content_sha256 ||
      p.base.run_sha256 !== e.base_run_sha256 || p.changes.length !== 1 || p.changes[0].lever !== s.lever ||
      p.changes[0].add?.length !== 1 || p.changes[0].add[0] !== e.key || !state.previews.includes(e.version) ||
      !matches(grant,e) || grant.sweep !== s.id || grant.sweep_sha256 !== s.sweep_sha256 ||
      grant.limit !== 1 || grant.used !== grant.runs.length || grant.used > 1 ||
      grant.runs.some(r => r.sweep_key !== e.key || r.proposal !== p.id || r.authorization !== group.id ||
        r.content_sha256 !== p.content_sha256 || r.base_run !== s.base.run || r.base_run_sha256 !== e.base_run_sha256 ||
        r.preview.version !== e.version || r.preview.sha256 !== e.preview_sha256)) {
      throw Error('扫描键绑定不符 · ' + e.key)
    }
    if (grant.runs[0]?.result?.status === 'succeeded') completed++
  }
  return { id: group.id, completed }
}

export function validateSummary(s: Sweep, data: Summary) {
  const rows = [...data.rows, ...data.failed, ...data.unrun]
  const byKey = new Map(rows.map(row => [row.key, row]))
  if (data.sweep !== s.id || data.sweep_sha256 !== s.sweep_sha256 ||
    data.expected.length !== s.expected.length || rows.length !== s.expected.length ||
    s.entries.some((e,i) => {
      const row = byKey.get(e.key)
      return data.expected[i] !== e.key || !row || !matches(e,row)
    })) throw Error('摘要与扫描不符')
}
