// What the core keeps about a study before and beside its runs.
export interface StudyId { id: string; synthetic: boolean }
export interface Ref { study: StudyId; kind: string; id: string; version: number; sha256: string }
export interface Obj<T> { ref: Ref; content: T }

export const starting = { question: '写问题', data: '放资料', literature: '放文献', phenomenon: '记现象' }
export type Beginning = keyof typeof starting
export const asked = { subject: '研究对象', comparison: '与什么比较', expected_difference: '预期的差异', time_order: '时间先后', missing_evidence: '还缺的证据' }
export type Question = Record<keyof typeof asked, string | null>
export interface Observed { scene: string; observation: string; falsifiers: string[] }
export interface Named { name: string; bytes: number; sha256: string }
export interface Start {
  kind: Beginning; original: string; question: Question | null
  phenomenon: (Observed & { state: 'note' | 'complete' }) | null
  literature: { ref: Ref }[] | null
  data: (Named & { status: string })[] | null
  wordings: { text: string }[]
}
// text is what the study began with, whatever kind of beginning that was.
// What a phenomenon still lacks before anybody can explain it. A question is not
// what somebody saw.
export function wanting({ kind, original, phenomenon: p }: Start) {
  const seen = !!p?.observation.trim() && (kind === 'phenomenon' || p.observation !== original)
  return [...seen ? [] : ['看到了什么'], ...p?.scene.trim() ? [] : ['在什么场景'], ...p?.state === 'complete' || p?.falsifiers.length ? [] : ['至少一条否定条件']]
}
export interface Listed { study: StudyId; start: Ref; text: string; has_runs: boolean }
// What a list had to leave out: a study, or an object of the study that was asked about.
export interface Unread { id: string; code: string; message: string }
export interface Unlisted { study: StudyId; code: string; message: string }

export const leanings = { unspecified: '先放着', note: '笔记', ask: '想讨论', propose: '想改模型', run: '想跑一次' }
export type Leaning = keyof typeof leanings
export interface Thought { text: string; anchor: Ref; node: string; kind: Leaning }

export interface Cite { ref: Ref; parts: { passages: number[] | null; statistics: number[] | null } }
export type Sign = '+' | '-' | '0' | '?'
export interface Explanation {
  id: string; text: string; mechanism: string; predictions: { observation: string; expected: Sign }[] | null
  support: Cite[] | null; against: Cite[] | null
}
export interface Watch { id: string; text: string; measurable: 'yes' | 'no' | 'pending' }
export interface Direction {
  phenomenon: Ref; explanations: Explanation[]
  observations: (Watch & { evidence: (Cite & { favors: string; by: Ref })[] })[]
  gaps: string[] | null; next_test: { what: string; cost: string; observations: string[] | null }
  stop_when: string; searched: (Ref | string)[] | null
}
// What the core can say about a direction now. The window never works it out.
export interface Outlook {
  theory: Record<string, 'distinguishes' | 'shared' | 'unknown'>
  competing: boolean; supported: string[]; undecided: boolean; next_test: string[]
  unusable: { explanation: string; ref: Ref; reasons: string[] | null }[]
  // Every piece of evidence in the order of the observations, and whether it counts now.
  evidence: { observation: string; ref: Ref; ok: boolean; reasons: string[] | null }[]
}
// Without an outlook, what the core says about the direction now is not known.
export type Directed = Obj<Direction> & { outlook?: Outlook }

export interface Source { title: string; year: number | null; edition: string; file: { sha256: string; kind: string } }
export type Sourced = Obj<Source> & { status: unknown[] }
// work names the group that each source belongs to. One group counts once.
export interface Works { articles: number; independent: number; work?: Record<string, string> }

// Whether an object has what the window cannot do without. The core checks more.
export type Any = Record<string, any> | null | undefined
export const texts = (x: Any, ...names: string[]) => !!x && names.every(n => typeof x[n] === 'string')
export const list = (x: unknown, good: (x: Any) => boolean = () => true) => Array.isArray(x) && x.every(good)
export const none = (x: unknown, good?: (x: Any) => boolean) => x === null || list(x, good)
export const named = (r: Any) => texts(r, 'kind', 'id') && Number.isInteger(r!.version)
export const held = (good: (c: Record<string, any>) => boolean) => (x: Any) => !!x && named(x.ref) && !!x.content && good(x.content)
export const sound = {
  start: held(c => c.kind in starting && typeof c.original === 'string' && none(c.data, f => texts(f, 'name')) && none(c.literature) &&
    (c.phenomenon === null || texts(c.phenomenon, 'scene', 'observation', 'state') && list(c.phenomenon.falsifiers))),
  ideas: held(c => texts(c, 'text', 'node') && c.kind in leanings && named(c.anchor)),
  directions: (x: Any) => held(c => named(c.phenomenon) && c.explanations?.length > 0 && typeof c.stop_when === 'string' && texts(c.next_test, 'what', 'cost') &&
    none(c.next_test.observations) && none(c.gaps) && none(c.searched) &&
    list(c.explanations, e => texts(e, 'id', 'text') && none(e!.predictions) && none(e!.support) && none(e!.against)) &&
    list(c.observations, o => texts(o, 'id', 'text') && list(o!.evidence, e => named(e?.ref))))(x) &&
    !!x!.outlook?.theory && ['supported', 'next_test', 'unusable', 'evidence'].every(k => list(x!.outlook[k])),
  sources: held(c => texts(c, 'title', 'edition') && texts(c.file, 'sha256'))
}

// Files that the researcher chose in a dialog of the system. The page never
// learns where they are, only a handle for those that it may import.
export interface Picked { files: (Named & { handle?: string; kind?: string })[]; skipped: string[] }
export const chunkSize = 4 * 1024 * 1024
export const largest = 128 * 1024 * 1024
