import { priced } from './desk'
import { held, isRef, list, none, oneOf, sound, text, texts, words, type Any, type Obj, type Ref, type Source } from './research'

// What the core keeps about the literature of a study. Spans count code points.
export type Span = [number, number]
export interface Verdict { ok: boolean; reasons: string[] | null }
export interface Paragraph { text: string; sha256: string; lines: Span[] | null }
export interface Cell { table: number; row: number; col: number; start: Span; row_header: string; col_header: string; text: string; unsure?: boolean }
// A page with the text "none" is only a picture.
export interface PageText { page: { page: number; text: 'layer' | 'none'; paragraphs: Paragraph[] | null }; pages: number; cells: Cell[] | null }

export const relationsOf = { preprint_of: '是它的预印本', published_as: '正式发表为', corrects: '更正了', shares_data: '用同一份数据' }
export type Relation = { kind: keyof typeof relationsOf; source: Ref }
export interface Article extends Source {
  authors: string[] | null; venue: string; doi: string; data_id: string; relations: Relation[] | null; allow_full_egress: boolean
}
export const standings = { corrected: '更正', retracted: '撤稿', active: '恢复有效' }
export type Standing = keyof typeof standings
export interface StatusLine {
  seq: number; status: Standing; reason: string; through: number; at: string
  affected: { source: string; page: number; paragraph: number; cell: [number, number, number] }[] | null
  impact: { passages: Ref[] | null; claims: { claim: Ref; state: 'needs_review' | 'partly_affected' | 'unchanged'; hint: boolean }[] | null
    direct: { user: Ref; element: string }[] | null; indirect: { user: Ref; element: string }[] | null }
}
// How one version stands after all of them. A place of page 0 is the whole file. If
// some are restored while the state is not active, it is restored in part only.
export interface Condition { state: Standing; restored: boolean; places: Placed[] }
// Two versions can have a page and a paragraph of the same number in different files.
// versions are those that the file of the place belongs to.
export interface Placed { page: number; paragraph: number; cell: [number, number, number]; state: Standing; versions: number[] }
export type Paper = Obj<Article> & { status: StatusLine[]; standing: Condition }

export interface TableAt { table: number; row: number; col: number; row_header: string; col_header: string }
export interface Excerpt {
  source: Ref; loc: { page: number; paragraph: number; table: TableAt | null; figure: string | null }; quote: string; span: Span
  corrected: { text: string } | null; row_label_span: Span | null; column_confirmed: boolean
}
export interface Passage extends Excerpt {
  context: { before: string; after: string }; check: 'ok' | 'quote_mismatch'; table_check: 'ok' | 'unverifiable' | 'confirmed_by_researcher' | null
  origin?: Ref
}
export type Quoted = Obj<Passage> & { usable: Verdict }
export const longestQuote = 300

export const relations = { association: '相关', causal: '因果', descriptive: '描述', definition: '定义', theoretical: '理论' }
export const designs = { experiment: '实验', survey: '调查', archival: '档案数据', interview: '访谈', meta: '元分析', theory: '理论推导' }
export const strengths = { strong: '强', moderate: '中等', weak: '弱', unclear: '说不清' }
export const roles = { support: '支持', against: '反对', background: '只作背景' }
export const statistics = { coef: '系数', corr: '相关', mean_diff: '均值差', share: '比例', other: '其他' }
export type Role = keyof typeof roles
export interface Statistic {
  kind: keyof typeof statistics; value: string; unit: 'raw' | 'percent'; interval: [string, string] | null; passage: Ref; value_span: Span; interval_span: Span | null
}
export interface Statement {
  text: string; relation: keyof typeof relations; constructs: (Ref | string)[] | null; measure: string | null
  scope: { population: string; setting: string; time: string; design: keyof typeof designs; n: number | null }
  passages: { ref: Ref; role: Role }[]; boundary: string; strength: keyof typeof strengths
  refutes: { proposition: string; form: 'universal' } | null; inference_scope: string; measurable: 'yes' | 'no' | 'pending'
}
export interface Claim extends Statement {
  statistics: (Statistic & { check: 'ok' | 'value_mismatch' })[]; status: 'draft' | 'adopted'; origin?: Ref; decided_by?: unknown
}
export type Claimed = Obj<Claim> & { direction: 'unverified' | ''; missing: string[] | null; usable: Verdict }

export const dimensions = { population: '对象', definition: '定义', time: '时间', design: '设计', statistic: '统计量', proposition: '命题' }
export type Dimension = keyof typeof dimensions
export const cellStates = { same: '一致', different: '不同', unknown: '不知道' }
export interface Aligned {
  claims: Ref[]; rows: { dimension: Dimension; cells: { claim: Ref; text: string; state: keyof typeof cellStates; passages: Ref[] | null }[] }[]
  conflicts: { text: string; claims: Ref[] }[] | null
}

export interface Parts { passages: number[] | null; statistics: number[] | null }
export interface ReviewLine {
  seq: number; kind: 'opened' | 'settled'; target: Ref; state: string; correction?: Ref; passages?: Ref[]
  settles?: number[]; keep?: Parts; reason?: string; at?: string
}
// What may be kept of a claim that waits for a review. A number stands with the
// passage that prints it, whose place is in with. problem says why it cannot be told.
export interface Due { target: Ref; settles: number[]; passages: Verdict[] | null; statistics: Verdict[] | null; with: number[] | null; problem: string }
// The opened reviews that no line settles.
export function pending(all: ReviewLine[]) {
  const done = new Set(all.flatMap(l => l.settles ?? []))
  return all.filter(l => l.kind === 'opened' && !done.has(l.seq))
}

export interface Database { id: string; disciplines: string[]; lookup: boolean; price: number; allowed: string[] }
export interface Query { library: string; discipline: string; query: string; filters: Record<string, string> | null }
// Two that ask for the same are paid for twice.
export const alike = (a: Query, b: Query) => { const key = ({ filters, ...q }: Query) => JSON.stringify([q.library, q.discipline, q.query.trim(), Object.entries(filters ?? {}).sort()]); return key(a) === key(b) }
const searchStates = { prepared: 1, sent: 1, finished: 1, unverified: 1, not_run: 1, awaiting_adapter: 1, unsettled: 1, closed: 1 }
export type SearchState = keyof typeof searchStates
export interface Listing { title: string; doi: string; access: 'full' | 'abstract' | 'none'; source: Ref | null }
export interface Search {
  job: string; state: SearchState; query: Query; labels: string[]; empty: string; problem: string; request_id: string
  asks: number | null; agreed: number | null // the price that waits for the researcher, or that they accepted and that was not sent since
  record: (Query & { at: string; results: Listing[] | null; not_obtained: string[] | null; usage: Record<string, number> | null; provider_request_id: string }) | null
  screening: Obj<{ result: number; decision: 'include' | 'exclude'; reason: string }[] | null> | null
}

export interface Changes {
  paragraphs: { old: { page: number; paragraph: number; text: string } | null; new: { page: number; paragraph: number; text: string } | null }[] | null
  cells: [number, number, number][] | null
}

// The numbers that a statistic can be taken from, as the core finds them in a quote.
export interface Figures { numbers: { value: string; span: Span; percent: boolean }[]; intervals: { values: [string, string]; span: Span; percent: boolean }[] }

export const sameRef = (a: Ref, b: Ref) => a.kind === b.kind && a.id === b.id && a.version === b.version && a.sha256 === b.sha256

const whole = (x: unknown) => Number.isInteger(x), span = (x: unknown) => list(x, whole) && (x as Span).length === 2
const verdict = (v: Any) => typeof v?.ok === 'boolean' && none(v.reasons, text)
const judged = (x: Any) => verdict(x?.usable)
const parts = (p: Any) => none(p?.passages, whole) && none(p!.statistics, whole)
const standing = (c: Any) => oneOf(c?.state, standings) && typeof c!.restored === 'boolean' && list(c!.places, p => whole(p?.page) && whole(p!.paragraph) && list(p!.cell, whole) && p!.cell.length === 3 && list(p!.versions, whole) && oneOf(p!.state, standings))
const table = (t: Any) => t === null || [t?.table, t?.row, t?.col].every(whole) && texts(t, 'row_header', 'col_header')
const impact = (i: Any) => !!i && none(i.passages, isRef) && none(i.claims, c => isRef(c?.claim) && text(c!.state)) && none(i.direct, u => isRef(u?.user)) && none(i.indirect, u => isRef(u?.user))
// Whether an entry has what the page shows of it. The core checks more.
export const shaped: Record<string, (x: any) => boolean> = {
  sources: (x: Any) => sound.sources(x) && held(c => texts(c, 'venue', 'doi', 'data_id') && text(c.file.kind) && none(c.authors, text) && none(c.relations, r => oneOf(r?.kind, relationsOf) && isRef(r!.source)))(x) &&
    standing(x!.standing) && none(x!.status, l => whole(l?.seq) && oneOf(l!.status, standings) && texts(l, 'reason', 'at') && impact(l!.impact)),
  passages: x => judged(x) && held(c => isRef(c.source) && span(c.span) && texts(c, 'quote', 'check') && texts(c.context, 'before', 'after') && whole(c.loc?.page) && whole(c.loc.paragraph) && table(c.loc.table) &&
    (c.corrected === null || texts(c.corrected, 'text')))(x),
  claims: x => judged(x) && none(x.missing, text) && held(c => texts(c, 'text', 'boundary', 'inference_scope') && oneOf(c.relation, relations) && oneOf(c.strength, strengths) && oneOf(c.status, { draft: 1, adopted: 1 }) &&
    texts(c.scope, 'population', 'setting', 'time') && oneOf(c.scope.design, designs) && (c.scope.n === null || whole(c.scope.n)) && (c.refutes === null || texts(c.refutes, 'proposition')) &&
    none(c.constructs, (k: unknown) => words(k) || isRef(k as Any)) && none(c.passages, p => isRef(p?.ref) && oneOf(p!.role, roles)) &&
    none(c.statistics, s => oneOf(s?.kind, statistics) && texts(s, 'value', 'unit', 'check') && (s!.interval === null || list(s!.interval, text)) && isRef(s!.passage) && span(s!.value_span) && (s!.interval_span === null || span(s!.interval_span))))(x),
  alignments: held(c => list(c.claims, isRef) && list(c.rows, r => oneOf(r?.dimension, dimensions) && list(r!.cells, e => text(e?.text) && oneOf(e!.state, cellStates) && isRef(e!.claim) && none(e!.passages, isRef))) &&
    none(c.conflicts, k => text(k?.text) && list(k!.claims, isRef))),
  reviews: x => whole(x?.seq) && oneOf(x.kind, { opened: 1, settled: 1 }) && text(x.state) && isRef(x.target) && [x.reason, x.at].every(t => t === undefined || text(t)) &&
    (x.kind === 'opened' || parts(x.keep)) && (x.correction === undefined || isRef(x.correction)) && (x.passages === undefined || list(x.passages, isRef)) && (x.settles === undefined || list(x.settles, whole)),
  searches: x => texts(x, 'job', 'problem', 'empty', 'request_id') && oneOf(x.state, searchStates) && texts(x.query, 'library', 'discipline', 'query') && (x.query.filters === null || typeof x.query.filters === 'object' && Object.values(x.query.filters).every(text)) && none(x.labels, text) &&
    (x.agreed === null || priced(x.agreed)) &&
    (x.record === null || texts(x.record, 'at') && none(x.record.results, r => texts(r, 'title', 'doi') && oneOf(r!.access, { full: 1, abstract: 1, none: 1 }) && (r!.source === null || isRef(r!.source))) && none(x.record.not_obtained, text)) &&
    (x.screening === null || isRef(x.screening?.ref) && none(x.screening.content, y => whole(y?.result) && texts(y, 'decision', 'reason'))),
  databases: x => texts(x, 'id') && list(x.disciplines, text) && list(x.allowed, text)
}
export const wholeDue = (x: unknown): x is Due[] => list(x, d => isRef(d?.target) && list(d!.settles, whole) && text(d!.problem) &&
  (d!.problem ? true : list(d!.passages, verdict) && list(d!.statistics, verdict) && list(d!.with, whole) && d!.with.length === d!.statistics.length))
export const wholeFigures = (x: Any): x is Figures => list(x?.numbers, f => text(f?.value) && span(f!.span) && typeof f!.percent === 'boolean') &&
  list(x!.intervals, i => list(i?.values, text) && i!.values.length === 2 && span(i!.span) && typeof i!.percent === 'boolean')
// The same for a page, and for what differs between two versions.
export const wholePage = (x: Any): x is PageText => whole(x?.pages) && oneOf(x!.page?.text, { layer: 1, none: 1 }) && none(x!.page.paragraphs, p => text(p?.text) && none(p!.lines, span)) &&
  none(x!.cells, c => table(c) && text(c!.text))
export const wholeChanges = (x: Any): x is Changes => none(x?.paragraphs, p => !!p && [p.old, p.new].every(y => y === null || text(y?.text) && whole(y.page) && whole(y.paragraph))) &&
  none(x!.cells, (c: unknown) => list(c, whole) && (c as number[]).length === 3)
