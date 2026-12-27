import { problems, studyKey, type Run, type Tree } from '../api'
import { decision, type Adoption, type ProposalState, type Result } from '../branch'
import type { Beginning, Directed, Listed, Obj, StudyId, Thought } from '../research'
import type { IconName } from './icons'
import type { Notes } from './research/useResearch'

// unread: the latest reading of the adoptions failed, so one that is not here says nothing.
// stale: the tree itself was not read again, so it says nothing about now.
export interface Plans { states: ProposalState[]; adoptions: Adoption[]; error?: string; unread?: boolean; stale?: boolean }
type Study = Tree['studies'][number]
type Branch = Study['branches'][number]

export const marks = {
  verified: ['shield', '已核对'], trial: ['lab', '试跑'], proposal: ['idea', '提案'], adopted: ['flag', '已采纳'],
  undetermined: ['clock', '采纳未定'], failed: ['close', '失败'], quarantined: ['barred', '隔离'],
  broken: ['alert', '核对未过'], unread: ['alert', '状态未读到']
} satisfies Record<string, [IconName, string]>
export type Mark = keyof typeof marks

export interface SweepItem { plan: ProposalState; branch?: Branch; mark: Mark }
export type Node = { key: string; band: string; born: string; parent?: string; from?: string; mark?: Mark } & (
  | { kind: 'study'; study: Study; began?: Beginning }
  | { kind: 'branch'; study: Study; branch: Branch; plan?: ProposalState }
  | { kind: 'run'; study?: Study; branch?: Branch; plan?: ProposalState; run: Run }
  | { kind: 'proposal'; study?: Study; plan: ProposalState }
  | { kind: 'sweep'; study?: Study; base: string; items: SweepItem[] }
  | { kind: 'idea'; study: Study; idea: Obj<Thought>; lost: boolean }
  | { kind: 'direction'; study: Study; direction: Directed }
  | { kind: 'papers'; study: Study; notes: Notes }
)

// A study is known from its start, from its runs or from both. With a start,
// the words that it began with are the root, and the runs grow from there.
export function rooted(tree: Tree, starts: Listed[] = []): Tree {
  const left = new Map(starts.map(s => [studyKey(s.study), s]))
  const studies = tree.studies?.map(study => {
    const start = left.get(studyKey(study))
    left.delete(studyKey(study))
    return start ? { ...study, question: start.text, declared: study.question, start } : study
  }) ?? []
  return { ...tree, studies: [...studies, ...[...left.values()].map(start => ({ ...start.study, question: start.text, conflicts: [], branches: [], start }))] }
}

export const runKey = (id: string) => 'run:' + id
export const studyNode = (study: StudyId) => 'study:' + studyKey(study)
// Two objects of a study can have one id if they are of different kinds, so the
// key names the study, the kind and the id. The place of an idea is stored as such
// a key.
export const noteKey = (study: StudyId, kind: 'direction' | 'idea' | 'papers' | 'source' | 'claim' | 'alignment' | 'review' | 'search', id = '') => studyNode(study) + '/' + kind + (kind === 'papers' ? '' : '/' + id)

// Finds the node of the same study that an idea was written at. An early key had no
// kind in it. What the idea is about says which of two is meant.
function stood({ ref: { study }, content: { node, anchor } }: Obj<Thought>, own: ReadonlySet<string>) {
  const root = studyNode(study) + '/', id = node.startsWith(root) ? node.slice(root.length) : undefined
  const old = id && noteKey(study, 'direction', id)
  const found = old && own.has(old) && (id !== 'papers' || anchor.kind === 'direction') ? old : node
  return own.has(found) ? found : undefined
}

// Whether a study has runs. The list of starts and the tree are read apart, and
// neither is taken for a no if the other says yes.
export type Ran = 'yes' | 'no' | 'untold' | 'unread'
export const ran = (study: Study | undefined, stale?: boolean): Ran =>
  study?.branches.length ? 'yes' : study?.start?.has_runs ? 'untold' : stale || !study ? 'unread' : 'no'

// Runs carry a compact time in their names and proposals an ISO time.
function stamp(text: string) {
  const time = /(\d{4})-?(\d\d)-?(\d\d)T(\d\d):?(\d\d):?(\d\d)(?:\.(\d+))?/.exec(text)
  return time ? time.slice(1, 7).join('') + (time[7] ?? '').padEnd(9, '0') : ''
}
const earliest = (times: string[]) => times.filter(Boolean).sort()[0] ?? ''

export const results = (plan: ProposalState) =>
  plan.authorizations.flatMap(a => a.runs.flatMap(r => r.result ? [r.result] : []))
const resultMark = (result: Result): Mark => result.reason === 'preview_mismatch' ? 'quarantined'
  : result.status === 'succeeded' ? 'trial' : 'failed'

// The tree itself does not say which runs were quarantined or adopted, so a
// derived run whose proposal could not be read must not pass as checked.
function runMark(run: Run, branch: Branch | undefined, plan: ProposalState | undefined, adoptions: Adoption[]): Mark {
  const result = plan && results(plan).find(r => r.run === run.run_id)
  const outcome = result ? resultMark(result) : 'trial'
  if (outcome !== 'trial') return outcome
  if (!run.eligibility.run.ok) return 'failed'
  if (problems(run.eligibility).length) return 'broken'
  const kept = decision(adoptions, run.run_id, result?.run_sha256)
  if (kept) return kept.status === 'adopted' ? 'adopted' : 'undetermined'
  return plan ? 'trial' : branch && derived(branch) ? 'unread' : 'verified'
}

export const derived = (branch: { id: string }) => branch.id.startsWith('prop-')

// Without plans it is not known yet which runs are trials or belong to one
// sweep, so derived branches wait for them.
export function grow(tree: Tree, known?: Plans, notes: Record<string, Notes> = {}): Node[] {
  const { states, adoptions } = known ?? { states: [], adoptions: [] }
  const plans = new Map(states.map(s => [s.proposal.id, s]))
  const nodes: Node[] = []
  const home = new Map<string, { study: Study; branch: string; band: string }>()
  const sweeps = new Map<string, SweepItem[]>()
  const planted = new Set<string>()

  for (const study of tree.studies ?? []) {
    const band = studyNode(study)
    const key = (id: string) => band + ':' + id
    const ids = new Set(study.branches.map(b => b.id))
    const above = (id: string | null) => {
      const up = plans.get(id ?? '')?.proposal
      return !id || !ids.has(id) ? band : up?.generated ? 'sweep:' + up.base.run : key(id)
    }
    nodes.push({ kind: 'study', key: band, band, study, began: notes[studyKey(study)]?.start?.content.kind,
      born: earliest(study.branches.flatMap(b => b.runs.map(r => stamp(r.run_id)))) })
    for (const branch of study.branches.toReversed()) {
      if (!known && derived(branch)) continue
      const own = plans.get(branch.id)
      planted.add(branch.id)
      const runs = branch.runs.toReversed().map(run => ({ run, mark: runMark(run, branch, own, adoptions) }))
      if (own?.proposal.generated) {
        const base = own.proposal.base.run
        sweeps.set(base, [...sweeps.get(base) ?? [], { plan: own, branch, mark: runs.at(-1)?.mark ?? 'trial' }])
        for (const { run } of runs) home.set(run.run_id, { study, branch: 'sweep:' + base, band })
        continue
      }
      const born = earliest([stamp(own?.proposal.created_at ?? ''), ...branch.runs.map(r => stamp(r.run_id))])
      nodes.push({ kind: 'branch', key: key(branch.id), band, born, parent: above(branch.parent), study, branch, plan: own, mark: runs.at(-1)?.mark,
        from: own && runKey(own.proposal.base.run) })
      for (const { run, mark } of runs) {
        home.set(run.run_id, { study, branch: key(branch.id), band })
        nodes.push({ kind: 'run', key: runKey(run.run_id), band, born: stamp(run.run_id), parent: key(branch.id),
          study, branch, plan: own, run, mark })
      }
    }
  }
  for (const plan of states) {
    const { id, generated, base, created_at } = plan.proposal
    if (planted.has(id)) continue
    const last = results(plan).at(-1)
    const mark = last ? resultMark(last) : 'proposal'
    const at = home.get(base.run)
    if (generated) sweeps.set(base.run, [...sweeps.get(base.run) ?? [], { plan, mark }])
    else nodes.push({ kind: 'proposal', key: (at?.band ?? 'loose') + ':' + id, band: at?.band ?? 'loose', born: stamp(created_at),
      parent: at?.branch, from: at && runKey(base.run), study: at?.study, plan, mark })
  }
  for (const [base, items] of sweeps) {
    const at = home.get(base)
    nodes.push({ kind: 'sweep', key: 'sweep:' + base, band: at?.band ?? 'loose', parent: at?.branch, from: at && runKey(base),
      born: earliest(items.map(i => stamp(i.plan.proposal.created_at))), study: at?.study, base, items,
      mark: items.every(i => i.mark === 'proposal') ? 'proposal' : 'trial' })
  }
  for (const run of (tree.unassigned ?? []).toReversed()) {
    nodes.push({ kind: 'run', key: runKey(run.run_id), band: 'loose', born: stamp(run.run_id), run, mark: runMark(run, undefined, undefined, adoptions) })
  }
  // The core gives these no time, so they come after what has one.
  for (const study of tree.studies ?? []) {
    const own = notes[studyKey(study)]
    if (!own) continue
    const band = studyNode(study), late = { band, born: '~' }
    if (own.sources.length || own.works === null || own.works?.articles) nodes.push({ kind: 'papers', key: noteKey(study, 'papers'), parent: band, study, notes: own, ...late })
    for (const direction of own.directions) nodes.push({ kind: 'direction', key: noteKey(study, 'direction', direction.ref.id), parent: band, study, direction, ...late })
    const keys = new Set(nodes.filter(n => n.band === band).map(n => n.key))
    for (const idea of own.ideas) {
      const at = stood(idea, keys)
      nodes.push({ kind: 'idea', key: noteKey(study, 'idea', idea.ref.id), parent: at ?? band, study, idea, lost: !at, ...late })
    }
  }
  return nodes.sort((a, b) => a.born < b.born ? -1 : a.born > b.born ? 1 : 0)
}

export interface Cell { col: number; row: number; band: string; wide: boolean }
const across = 5

// Every node is given the free cell nearest to its parent, oldest first, and
// keeps it. A node that comes later never moves one that is already there.
export function place(nodes: Node[], kept: ReadonlyMap<string, Cell>) {
  const cells = new Map(kept)
  const bands = new Map<string, Node[]>()
  for (const node of nodes) {
    const band = bands.get(node.band)
    if (band) band.push(node)
    else bands.set(node.band, [node])
  }
  const order = [...bands.keys()].sort((a, b) => Number(a === 'loose') - Number(b === 'loose'))
  for (const band of order) {
    const others = [...cells.values()].filter(c => c.band !== band)
    const seats = new Map([...cells].filter(([, c]) => c.band === band))
    const fresh = !seats.size
    const closed = new Set(fresh ? [] : others.map(c => c.row))
    seatBand(bands.get(band)!, seats, closed)
    // A new study is laid out on its own and then put below the others.
    const shift = fresh && others.length
      ? Math.max(...others.map(c => c.row)) + 2 - Math.min(...[...seats.values()].map(c => c.row)) : 0
    for (const [key, cell] of seats) cells.set(key, { ...cell, row: cell.row + shift })
  }
  return cells
}

function seatBand(nodes: Node[], seats: Map<string, Cell>, closed: Set<number>) {
  const byKey = new Map(nodes.map(n => [n.key, n]))
  const holders = new Map<string, string>()
  const hold = (key: string, { col, row, wide }: Cell) => {
    holders.set(col + ',' + row, key)
    // The cell beside a branch waits for its first run.
    if (wide) holders.set(col + 1 + ',' + row, holders.get(col + 1 + ',' + row) ?? key)
  }
  seats.forEach((cell, key) => hold(key, cell))
  const free = (col: number, row: number, parent?: string) => {
    const holder = holders.get(col + ',' + row)
    return !closed.has(row) && (!holder || holder === parent)
  }
  const above = (node: Node) => byKey.get(node.parent ?? '')
  function seat(node: Node) {
    // A parent in a ring of declared parents has no seat yet. It counts as none.
    const parent = seats.get(above(node)?.key ?? '')
    const wide = node.kind === 'branch' || node.kind === 'proposal' || node.kind === 'sweep'
    let cell: Cell | undefined
    for (let i = 0; !cell; i++) {
      const spot = parent
        ? { col: parent.col + (wide && above(node)!.kind !== 'study' ? 2 : 1), row: parent.row + Math.ceil(i / 2) * (i % 2 ? 1 : -1) }
        : node.band === 'loose' ? { col: i % across, row: Math.floor(i / across) } : { col: wide ? 1 : 0, row: i }
      if (free(spot.col, spot.row, node.kind === 'run' ? node.parent : undefined) && (!wide || node.band === 'loose' || free(spot.col + 1, spot.row))) {
        cell = { ...spot, band: node.band, wide: wide && node.band !== 'loose' }
      }
    }
    seats.set(node.key, cell)
    hold(node.key, cell)
  }
  // Parents are seated first. A chain can be longer than the call stack is deep.
  for (const node of nodes) {
    const chain = new Set<Node>()
    for (let n: Node | undefined = node; n && !seats.has(n.key) && !chain.has(n); n = above(n)) chain.add(n)
    for (const n of [...chain].reverse()) seat(n)
  }
}
