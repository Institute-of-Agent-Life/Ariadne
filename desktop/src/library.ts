import { held, list, named, none, sound, texts, type Any, type Obj, type Ref, type Source } from './research'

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
export type Standing = 'active' | 'corrected' | 'retracted'
export interface StatusLine {
  seq: number; status: Standing; reason: string; through: number; at: string
  affected: { source: string; page: number; paragraph: number; cell: [number, number, number] }[] | null
  impact: { passages: Ref[] | null; claims: { claim: Ref; state: 'needs_review' | 'partly_affected' | 'unchanged'; hint: boolean }[] | null
    direct: { user: Ref; element: string }[] | null; indirect: { user: Ref; element: string }[] | null }
}
export type Paper = Obj<Article> & { status: StatusLine[] }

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
// The opened reviews that no line settles.
export function pending(all: ReviewLine[]) {
  const done = new Set(all.flatMap(l => l.settles ?? []))
  return all.filter(l => l.kind === 'opened' && !done.has(l.seq))
}

export interface Database { id: string; disciplines: string[]; lookup: boolean; price: number; allowed: string[] }
export interface Query { library: string; discipline: string; query: string; filters: Record<string, string> | null }
export type SearchState = 'prepared' | 'sent' | 'finished' | 'unverified' | 'not_run' | 'awaiting_adapter' | 'unsettled' | 'closed'
export interface Listing { title: string; doi: string; access: 'full' | 'abstract' | 'none'; source: Ref | null }
export interface Search {
  job: string; state: SearchState; query: Query; labels: string[]; empty: string; problem: string; request_id: string; asks: number | null
  record: (Query & { at: string; results: Listing[] | null; not_obtained: string[] | null; usage: Record<string, number> | null; provider_request_id: string }) | null
  screening: Obj<{ result: number; decision: 'include' | 'exclude'; reason: string }[] | null> | null
}

export interface Changes {
  paragraphs: { old: { page: number; paragraph: number; text: string } | null; new: { page: number; paragraph: number; text: string } | null }[] | null
  cells: [number, number, number][] | null
}

export const sameRef = (a: Ref, b: Ref) => a.kind === b.kind && a.id === b.id && a.version === b.version && a.sha256 === b.sha256

const judged = (x: Any) => typeof x?.usable?.ok === 'boolean'
// Whether an entry has what the page cannot do without. The core checks more.
export const shaped: Record<string, (x: any) => boolean> = {
  sources: sound.sources,
  passages: x => judged(x) && held(c => named(c.source) && list(c.span) && texts(c, 'quote', 'check') && texts(c.context, 'before', 'after') && Number.isInteger(c.loc?.page))(x),
  claims: x => judged(x) && held(c => texts(c, 'text', 'relation', 'strength', 'status') && !!c.scope && none(c.passages, p => named(p?.ref)) && none(c.statistics, s => texts(s, 'kind', 'value')))(x),
  alignments: held(c => list(c.claims, named) && list(c.rows, r => texts(r, 'dimension') && list(r!.cells, e => texts(e, 'text', 'state') && named(e!.claim))) && none(c.conflicts, k => list(k?.claims, named))),
  reviews: x => Number.isInteger(x?.seq) && texts(x, 'kind', 'state') && named(x.target),
  searches: x => texts(x, 'job', 'state') && texts(x.query, 'library', 'query'),
  databases: x => texts(x, 'id') && list(x.disciplines) && list(x.allowed)
}
