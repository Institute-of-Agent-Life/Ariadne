import { useCallback, useEffect, useRef, useState } from 'react'
import { api, said, studyKey } from '../../api'
import { shaped, type Aligned, type Claimed, type Database, type Paper, type Quoted, type ReviewLine, type Search } from '../../library'
import type { Obj, Ref, StudyId, Unread, Verified, Works } from '../../research'
import { alsoRead } from '../research/asking'
import { countable } from '../research/useResearch'
import { about, version } from '../research/writes'

export interface Lists {
  sources: Paper[]; passages: Quoted[]; claims: Claimed[]; alignments: Obj<Aligned>[]; reviews: ReviewLine[]; searches: Search[]; databases: Database[]
}
export type Name = keyof Lists
export const listNames: Record<Name, string> = {
  sources: '文献', passages: '摘录', claims: '主张', alignments: '对齐表', reviews: '复核记录', searches: '检索', databases: '可以检索的数据库'
}
// What the latest reading of a list did not get. all says that it got nothing, so
// that what is shown is older, or missing. names are the entries that it left out.
export interface Lack { all: boolean; names: string[]; why: string }
// now has only the lists that the latest reading got. A version, an amount or a count
// that goes back to the core comes from there.
export interface Now extends Pick<Lists, 'reviews' | 'databases'> {
  sources: Verified<Paper>[]; passages: Verified<Quoted>[]; claims: Verified<Claimed>[]; alignments: Verified<Obj<Aligned>>[]
  searches: (Search & { screening: Verified<NonNullable<Search['screening']>> | null })[]
}
export interface Library extends Lists {
  now: Partial<Now>
  study: StudyId; works?: Works | null; executor: string
  read: Partial<Record<Name, number>> // how often each list was read
  lacks: Partial<Record<Name, Lack>>
  reload: (...only: Name[]) => Promise<void>
}
const none: Lists = { sources: [], passages: [], claims: [], alignments: [], reviews: [], searches: [], databases: [] }
const every = Object.keys(none) as Name[]

type Named = { ref?: { id?: unknown }; job?: unknown; id?: unknown; seq?: unknown } | null
const nameOf = (x: Named) => String(x?.ref?.id ?? x?.job ?? x?.id ?? x?.seq ?? '一项')
// The core writes an empty list as null in some places.
const filled = (c: Claimed): Claimed => ({ ...c, content: { ...c.content, passages: c.content.passages ?? [], statistics: c.content.statistics ?? [] } })
// One version of a claim, which may not be the latest any more.
export const claimAt = async (ref: Ref) => filled(await version<Claimed>('library/claims', ref, shaped.claims))
function whole(name: Name, list: unknown): unknown {
  if (name === 'sources') return (list as Paper[]).map(s => ({ ...s, status: s.status ?? [] }))
  if (name === 'claims') return (list as Claimed[]).map(filled)
  if (name === 'searches') return (list as Search[]).map(s => ({ ...s, labels: s.labels ?? [] }))
  return list
}

// What was read before stays, but no verdict of the core on it.
function unsure(name: Name, old: Lists): Partial<Library> {
  const usable = { ok: false, reasons: ['not_read_again'] }
  if (name === 'sources') return { works: undefined }
  if (name === 'claims') return { claims: old.claims.map(c => ({ ...c, usable, missing: usable.reasons })) }
  if (name === 'passages') return { passages: old.passages.map(q => ({ ...q, usable })) }
  return {}
}

// Each list is read on its own. One that fails says so and leaves the others.
// left hears of a change that was answered after the page was closed.
export function useLibrary(study: StudyId, left: (study: StudyId) => Promise<unknown>): Library {
  const [state, setState] = useState<Omit<Library, 'study' | 'reload'>>({ ...none, now: {}, executor: '', read: {}, lacks: {} })
  const turns = useRef<Partial<Record<Name, number>>>({})
  const open = useRef(true)
  useEffect(() => {
    open.current = true
    return () => { open.current = false }
  }, [])
  const reload = useCallback(async (...only: Name[]) => {
    if (!open.current) return void await left(study)
    await Promise.all((only.length ? only : every).map(async name => {
      const mine = turns.current[name] = (turns.current[name] ?? 0) + 1
      let next: Partial<Lists & Pick<Library, 'works' | 'executor'>> = {}, lack: Lack | undefined, got = true
      try {
        const reply = await api<Partial<Record<string, unknown>> & { works?: Works | null; executor?: string; unread?: Unread[] }>('library/' + name + '?' + about(study))
        const list = reply[name === 'alignments' ? 'objects' : name] // these come as they are stored
        if (!Array.isArray(list)) throw Error('核心的回复里没有' + listNames[name])
        // One that is not whole must not take the page with it.
        const good = list.filter(shaped[name]), bad = list.filter(x => !shaped[name](x))
        const unread = [...reply.unread ?? [], ...bad.map((x): Unread => ({ id: nameOf(x as Named), code: 'internal', message: '内容缺了必要的部分' }))]
        next = { [name]: whole(name, good), ...name === 'sources' && { works: unread.length || !countable(reply.works) ? null : reply.works }, ...name === 'databases' && { executor: reply.executor ?? '' } }
        if (unread.length) lack = { all: false, names: unread.map(u => u.id), why: [...new Set(unread.map(said))].join(' · ') }
      } catch (e) {
        got = false
        lack = { all: true, names: [], why: (e as Error).message }
      }
      if (turns.current[name] !== mine) return
      setState(old => ({ ...old, ...got ? next : unsure(name, old), now: { ...old.now, [name]: next[name] }, read: got ? { ...old.read, [name]: (old.read[name] ?? 0) + 1 } : old.read, lacks: { ...old.lacks, [name]: lack } }))
    }))
  }, [studyKey(study)])
  useEffect(() => { void reload() }, [reload])
  // A request that is asked about from elsewhere may be about this study.
  useEffect(() => {
    const hear = (about: StudyId) => studyKey(about) === studyKey(study) ? reload() : undefined
    alsoRead.add(hear)
    return () => { alsoRead.delete(hear) }
  }, [reload])
  return { ...state, study, reload }
}
