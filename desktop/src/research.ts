// What the core keeps about a study before and beside its runs.
export interface StudyId { id: string; synthetic: boolean }
export interface Ref { study: StudyId; kind: string; id: string; version: number; sha256: string }
export interface Obj<T> { ref: Ref; content: T }
// The version that a write goes by. Only an object of the latest reading that went
// well has one. What stays on screen when a reading fails is an Obj and no more.
declare const checked: unique symbol
export type Base = number & { readonly [checked]: true }
export type Verified<T> = T & { ref: { version: Base } }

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
// What a phenomenon still lacks before anybody can explain it. It is the same for
// a new direction, for one that is changed and for one that moves to another version.
export function wanting(p: Start['phenomenon']) {
  const lacks = [...p?.observation.trim() ? [] : ['看到了什么'], ...p?.scene.trim() ? [] : ['在什么场景'],
    ...p?.falsifiers.some(f => f.trim()) ? [] : ['至少一条否定条件']]
  return lacks.length || p!.state === 'complete' ? lacks : ['再保存一次，确认上面这些']
}
// Whether what was seen only repeats the first words, which may have been a question.
// Once the core calls it complete, the researcher has said that it is what they saw.
export const repeated = ({ kind, original, phenomenon: p }: Start) =>
  kind !== 'phenomenon' && p?.state === 'note' && !!p.observation.trim() && p.observation === original
// text is what the study began with, whatever kind of beginning that was.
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

// Whether an object has what the window shows of it. The core checks more.
export type Any = Record<string, any> | null | undefined
export const text = (x: unknown): x is string => typeof x === 'string'
export const texts = (x: Any, ...names: string[]) => !!x && names.every(n => text(x[n]))
export const list = <T = Any>(x: unknown, good: (x: T) => boolean) => Array.isArray(x) && x.every(good)
export const none = <T = Any>(x: unknown, good: (x: T) => boolean) => x === null || list(x, good)
export const words = (x: unknown) => text(x) && !!x.trim()
export const oneOf = (x: unknown, names: object) => text(x) && Object.hasOwn(names, x)
export const isStudy = (s: Any) => texts(s, 'id') && typeof s!.synthetic === 'boolean'
export const isRef = (r: Any) => isStudy(r?.study) && words(r!.kind) && words(r!.id) && Number.isInteger(r!.version) && words(r!.sha256)
export const cited = (x: Any) => isRef(x?.ref)
const why = (x: Any) => isRef(x?.ref) && none(x!.reasons, text)
export const held = (good: (c: Record<string, any>) => boolean) => (x: Any) => !!x && isRef(x.ref) && x.ref.version > 0 && !!x.content && good(x.content)
const signs = { '+': 1, '-': 1, '0': 1, '?': 1 }, measured = { yes: 1, no: 1, pending: 1 }, theories = { distinguishes: 1, shared: 1, unknown: 1 }
export const sound = {
  start: held(c => oneOf(c.kind, starting) && text(c.original) && none(c.data, f => texts(f, 'name', 'sha256') && Number.isFinite(f!.bytes)) && none(c.literature, cited) &&
    (c.question === null || !!c.question && Object.keys(asked).every(k => c.question[k] === null || text(c.question[k]))) &&
    (c.phenomenon === null || texts(c.phenomenon, 'scene', 'observation', 'state') && list(c.phenomenon.falsifiers, text))),
  ideas: held(c => texts(c, 'text', 'node') && oneOf(c.kind, leanings) && isRef(c.anchor)),
  directions: (x: Any) => held(c => isRef(c.phenomenon) && c.explanations?.length > 0 && text(c.stop_when) && texts(c.next_test, 'what', 'cost') &&
    none(c.next_test.observations, text) && none(c.gaps, text) && none(c.searched, (s: unknown) => words(s) || isRef(s as Any) && (s as Ref).kind === 'search') &&
    list(c.explanations, e => texts(e, 'id', 'text', 'mechanism') && none(e!.predictions, p => texts(p, 'observation') && oneOf(p!.expected, signs)) && none(e!.support, cited) && none(e!.against, cited)) &&
    (c.searched?.length > 0 || c.explanations.some((e: Explanation) => e.support?.length || e.against?.length)) &&
    list(c.observations, o => texts(o, 'id', 'text') && oneOf(o!.measurable, measured) && list(o!.evidence, e => cited(e) && texts(e, 'favors'))))(x) &&
    !!x!.outlook?.theory && x!.content.observations.every((o: Watch) => oneOf(x!.outlook.theory[o.id], theories)) &&
    list(x!.outlook.supported, text) && list(x!.outlook.next_test, text) && list(x!.outlook.unusable, u => why(u) && texts(u, 'explanation')) && list(x!.outlook.evidence, e => why(e) && texts(e, 'observation')),
  sources: held(c => texts(c, 'title', 'edition') && texts(c.file, 'sha256') && (c.year === null || Number.isFinite(c.year)))
}

// Files that the researcher chose in a dialog of the system. The page never
// learns where they are, only a handle for those that it may import.
export interface Picked { files: (Named & { handle?: string; kind?: string })[]; skipped: string[] }
export const chunkSize = 4 * 1024 * 1024
export const largest = 128 * 1024 * 1024
