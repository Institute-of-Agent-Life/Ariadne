import type { ReactNode } from 'react'
import type { Mark } from '../../desk'
import { roles, type Claimed, type Paper, type Quoted, type Role } from '../../library'
import type { Ref, StudyId } from '../../research'
import { Chip } from '../desk/parts'
import type { Kept } from '../desk/requests'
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

export const latestOf = <T extends { ref: Ref }>(list: T[], ref: Ref) => list.find(x => x.ref.id === ref.id && x.ref.kind === ref.kind)
export const titled = (lib: Library, ref: Ref) => latestOf<Paper>(lib.sources, ref)?.content.title ?? '没有读到的文献 ' + ref.id

// Why a passage may not carry anything, in the words of its kind.
export function passageMark(q: Quoted): [text: string, mark: Mark] {
  if (q.content.check === 'quote_mismatch') return ['引文与原文不符', 'blocked']
  if (q.content.table_check === 'unverifiable') return ['表格位置未核', 'waiting']
  if (!q.usable.ok) return [why(q.usable.reasons) || '现在不能用作依据', 'blocked']
  if (q.content.corrected) return ['与你抄录的文字相符', 'done'] // nothing compared it with the picture
  return [q.content.table_check === 'confirmed_by_researcher' ? '引文相符，列由你确认' : '引文与原文相符', 'done']
}

export function PassageCard({ q, lib, role, open, children }: { q: Quoted; lib: Library; role?: Role; open?: (q: Quoted) => void; children?: ReactNode }) {
  const [text, mark] = passageMark(q), { context, quote, source } = q.content
  return <div className="quoted" data-testid={'lib-passage-' + q.ref.id} data-bad={mark !== 'done'}>
    <p className="cite">{role && <Chip mark="ended">{roles[role]}</Chip>} <Chip id="lib-check" mark={mark}>{text}</Chip>
      <small>{titled(lib, source)} · {place(q)}{lib.study.synthetic && ' · 合成'}</small></p>
    <blockquote>{q.content.check === 'ok' && <span className="around">{context.before}</span>}<b>{quote}</b>{q.content.check === 'ok' && <span className="around">{context.after}</span>}</blockquote>
    {q.content.check !== 'ok' && <p className="lack">原文这个位置没有这段文字。它只留作记录，不能连到任何路径。</p>}
    {(open || children) && <div className="acts">{open && <button onClick={() => open(q)}>看原页</button>}{children}</div>}
  </div>
}

// A passage that a claim cites, which the list may not have.
export function Cited({ lib, at, role, open }: { lib: Library; at: Ref; role?: Role; open?: (q: Quoted) => void }) {
  const q = latestOf(lib.passages, at)
  return q ? <PassageCard q={q} lib={lib} role={role} open={open} /> : <p className="lack" data-testid="lib-cite-unread">{role && roles[role] + ' · '}这条摘录没有读到（{at.id}），不能核对。</p>
}

export const claimName = (lib: Library, ref: Ref) => latestOf<Claimed>(lib.claims, ref)?.content.text ?? '没有读到的主张 ' + ref.id

// While nobody knows whether a request arrived, its form shows what was sent.
export const sentAs = <T,>(waiting: Kept | undefined, now: T): T => waiting ? waiting.body as T : now
export const day = (at: string) => at && new Date(at).toLocaleString('zh-CN', { dateStyle: 'medium', timeStyle: 'short' })
export type Go = (view: { tab: Tab; source?: Ref; page?: number }) => void
export const tabs = { papers: '文献', claims: '主张', reviews: '待复核', searches: '检索', alignments: '矛盾对齐' }
export type Tab = keyof typeof tabs
export interface TabProps { lib: Library; go: Go; study: StudyId }
