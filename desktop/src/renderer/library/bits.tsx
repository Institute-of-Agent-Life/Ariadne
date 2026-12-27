import type { ReactNode } from 'react'
import type { Mark } from '../../desk'
import { roles, statistics, type Quoted, type Role, type Statistic } from '../../library'
import type { Ref, StudyId } from '../../research'
import { Chip } from '../desk/parts'
import { reason } from '../research/words'
import { place } from './text'
import { listNames, type Library, type Name } from './useLibrary'

// What was not read, and why. What is still on screen may be older or incomplete.
export function Missing({ lib, of }: { lib: Library; of: Name[] }) {
  const lacks = of.flatMap(name => lib.lacks[name] ? [{ name, ...lib.lacks[name] }] : [])
  if (!lacks.length) return null
  return <div className="warning" role="alert" data-testid="lib-unread">
    {lacks.map(l => <p key={l.name}><b>{l.all ? listNames[l.name] + '没有读到' : l.names.filter(Boolean).length
      ? l.names.filter(Boolean).length + ' 条' + listNames[l.name] + '读不到（' + l.names.filter(Boolean).join('、') + '）' : '可能还有' + listNames[l.name] + '没有列出'}</b> · {l.why}
      {l.all && lib.read[l.name] && ' · 下面是上次读到的，可能已经旧了'}</p>)}
    <button onClick={() => void lib.reload(...lacks.map(l => l.name))}>重读</button>
  </div>
}
// An empty list is only empty once it was read, and read whole.
export const Empty = ({ lib, name, children }: { lib: Library; name: Name; children: ReactNode }) =>
  lib[name].length || lib.lacks[name] ? null : lib.read[name] ? <p className="faint" data-testid="lib-empty">{children}</p> : <p role="status">正在读取{listNames[name]}…</p>

export const why = (codes: string[] | null) => (codes ?? []).map(reason).join('；')

// Four things that must not be taken for one another: who proposed it, whether a
// program ran, what the comparison with the original says, and who took it over.
export function Stages({ list }: { list: [name: string, value: string, mark: Mark][] }) {
  return <span className="stages">{list.map(([name, value, mark]) => <Chip key={name} mark={mark}>{name} · {value}</Chip>)}</span>
}

// A later version than the one that a reference names. It is only ever said to be
// there: what the reference means comes from lib.passage and the like.
export const later = <T extends { ref: Ref }>(list: T[] | undefined, ref: Ref) => list?.find(x => x.ref.id === ref.id && x.ref.kind === ref.kind && x.ref.version > ref.version)
const named = (what: string, ref: Ref, why?: string) => (why ? '没有读到的' : '') + what + ' ' + ref.id + ' v' + ref.version
export function titled(lib: Library, ref: Ref) {
  const { got, why } = lib.paper(ref)
  return got?.content.title ?? named('文献', ref, why)
}

// What is known about a passage: whether its words are those of the original, whether
// its place in a table is, and whether it may serve as evidence now. None of them
// stands for another.
export type Judged = [id: string, text: string, mark: Mark]
const said = ['quote_mismatch', 'table_unverified']
export function judged(q: Quoted): Judged[] {
  const { check, corrected, table_check: table } = q.content, rest = (q.usable.reasons ?? []).filter(code => !said.includes(code.split(':')[0]))
  return [check !== 'ok' ? ['lib-check', '引文与原文不符', 'blocked'] : ['lib-check', corrected ? '与你抄录的文字相符' : '引文与原文相符', 'done'], // nothing compared a copy with the picture
    ...table ? [table === 'unverifiable' ? ['lib-table-check', '表格位置未核', 'waiting'] : ['lib-table-check', table === 'ok' ? '表格位置相符' : '列由你确认', 'done']] as Judged[] : [],
    q.usable.ok ? ['lib-usable', '现在可作依据', 'done'] : ['lib-usable', ['现在不能作依据', why(rest)].filter(Boolean).join(' · '), 'blocked']]
}
export const Judgments = ({ q }: { q: Quoted }) => <>{judged(q).map(([id, text, mark]) => <Chip key={id} id={id} mark={mark}>{text}</Chip>)}</>

export function PassageCard({ q, lib, role, open, children }: { q: Quoted; lib: Library; role?: Role; open?: (q: Quoted) => void; children?: ReactNode }) {
  const { context, quote, source } = q.content
  return <div className="quoted" data-testid={'lib-passage-' + q.ref.id} data-bad={judged(q).some(([, , mark]) => mark !== 'done')}>
    <p className="cite">{role && <Chip mark="ended">{roles[role]}</Chip>} <Judgments q={q} />
      <small>{titled(lib, source)}{later(lib.sources, source) && '（v' + source.version + '）'} · {place(q)}{lib.study.synthetic && ' · 合成'}</small></p>
    <blockquote>{q.content.check === 'ok' && <span className="around">{context.before}</span>}<b>{quote}</b>{q.content.check === 'ok' && <span className="around">{context.after}</span>}</blockquote>
    {q.content.check !== 'ok' && <p className="lack">原文这个位置没有这段文字。它只留作记录，不能连到任何路径。</p>}
    {(open || children) && <div className="acts">{open && <button onClick={() => open(q)}>看原页</button>}{children}</div>}
  </div>
}

// A passage as a claim cites it, whatever became of it since.
export function Cited({ lib, at, role, open }: { lib: Library; at: Ref; role?: Role; open?: (q: Quoted) => void }) {
  const { got: q, why } = lib.passage(at), next = later(lib.passages, at)
  if (q) return <>{next && <p className="lack" data-testid="lib-cite-older">引用的是这条摘录的 v{at.version}，就是下面这一版。现在已有 v{next.ref.version}。</p>}<PassageCard q={q} lib={lib} role={role} open={open} /></>
  return why ? <p className="lack" data-testid="lib-cite-unread">{role && roles[role] + ' · '}引用的摘录 {at.id} v{at.version} 没有读到，不能核对 · {why}</p> : <p role="status">正在读取摘录 {at.id} v{at.version}…</p>
}

export function claimName(lib: Library, ref: Ref) {
  const { got, why } = lib.claim(ref)
  return got?.content.text ?? named('主张', ref, why)
}

// What became of the versions that something rests on. Nobody can say that they looked at
// one that is still being read, or that could not be.
export function unseen(lib: Library, list: Ref[]) {
  const found = list.map(ref => ({ ref, ...lib.passage(ref) }))
  return { waits: found.filter(f => !f.got && !f.why).map(f => f.ref), lost: found.filter(f => !f.got && f.why).map(f => f.ref) }
}
export const versions = (list: Ref[]) => [...new Set(list.map(r => r.id + ' v' + r.version))].join('、')
export function Unseen({ lib, id, list, children }: { lib: Library; id: string; list: Ref[]; children: ReactNode }) {
  const { waits, lost } = unseen(lib, list)
  return <>
    {!!waits.length && <p role="status" data-testid={id + '-waits'}>还在读取 {versions(waits)}，读到之前{children}。</p>}
    {!!lost.length && <p className="lack" data-testid={id + '-lost'}>没有读到 {versions(lost)}，所以{children}。 <button onClick={() => void lib.reload('passages')}>重读</button></p>}
  </>
}

// Names each number of a list: what it is, its value with the unit and the interval, and
// the version that prints it. Where two still read the same, their places tell them apart.
type Numbered = Pick<Statistic, 'value' | 'unit' | 'interval' | 'passage' | 'value_span' | 'interval_span'> & { kind?: Statistic['kind'] }
const stands = ([from, to]: [number, number]) => '第 ' + (from + 1) + ' 至 ' + to + ' 字'
const parts: ((s: Numbered) => string)[] = [
  s => (s.kind ? statistics[s.kind] + ' ' : '') + s.value + (s.unit === 'percent' && !/[%％]/.test(s.value) ? '%' : '') + (s.interval ? ' [' + s.interval.join(', ') + ']' : '') + ' · 取自 ' + s.passage.id + ' v' + s.passage.version,
  s => ' ' + stands(s.value_span), s => s.interval_span ? '，区间在' + stands(s.interval_span) : ''
]
export function numbered(list: Numbered[], beside: Numbered[] = []): string[] {
  const upTo = (s: Numbered, n: number) => parts.slice(0, n).map(part => part(s)).join('')
  return list.map(s => {
    const others = [...list, ...beside].filter(x => upTo(x, parts.length) !== upTo(s, parts.length))
    let n = 1
    while (others.some(x => upTo(x, n) === upTo(s, n))) n++
    return upTo(s, n)
  })
}

export const day = (at: string) => at && new Date(at).toLocaleString('zh-CN', { dateStyle: 'medium', timeStyle: 'short' })
export type Go = (view: { tab: Tab; source?: Ref; page?: number }) => void
export const tabs = { papers: '文献', claims: '主张', reviews: '待复核', searches: '检索', alignments: '矛盾对齐' }
export type Tab = keyof typeof tabs
export interface TabProps { lib: Library; go: Go; study: StudyId }
