import { useCallback, useEffect, useRef, useState } from 'react'
import { api, said, studyKey } from '../../api'
import { sameRef, shaped, wholeDue, wholeFigures, type Aligned, type Claimed, type Database, type Due, type Figures, type Paper, type Quoted, type ReviewLine, type Search } from '../../library'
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
// The very version that a reference names, and never another one in its place. Until
// it is read there is neither, and why says that it could not be.
export interface Found<T> { got?: T; why?: string }
export interface Library extends Lists {
  now: Partial<Now>
  study: StudyId; works?: Works | null; executor: string
  due?: Due[] | null // what a review may keep, as the latest reading of the reviews says
  paper: (ref: Ref) => Found<Paper>; passage: (ref: Ref) => Found<Quoted>; claim: (ref: Ref) => Found<Claimed>; figures: (ref: Ref) => Found<Figures>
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
  if (name === 'reviews') return { due: undefined }
  return {}
}

// What the lists do not have is read when it is first asked about, which may be while a
// page is drawn: each is asked for once, and the answer comes later. What a version says
// never changes, but what may be done with it does, so all are read again with the list.
function useFound(state: Lists & Pick<Library, 'read' | 'lacks'>, open: { current: boolean }) {
  interface Kept { name: Name; found: Found<unknown>; get: () => Promise<unknown>; turn: number }
  const kept = useRef(new Map<string, Kept>()), [, draw] = useState(0)
  const look = async (k: Kept) => {
    const mine = ++k.turn
    const found = await k.get().then(got => ({ got }), e => ({ why: (e as Error).message }))
    if (mine !== k.turn) return
    k.found = found
    if (open.current) draw(n => n + 1)
  }
  const ask = <T,>(name: Name, key: string, get: () => Promise<T>) => {
    let k = kept.current.get(key)
    if (!k) {
      kept.current.set(key, k = { name, found: {}, get, turn: 0 })
      void look(k)
    }
    return k.found as Found<T>
  }
  const at = <N extends 'sources' | 'passages' | 'claims'>(name: N) => (ref: Ref): Found<Lists[N][number]> => {
    const got = (state[name] as Lists[N][number][]).find(x => sameRef(x.ref, ref))
    if (got) return { got }
    if (!state.read[name] && !state.lacks[name]) return {} // the list is on its way
    return ask(name, JSON.stringify(ref), async () => (whole(name, [await version('library/' + name, ref, shaped[name])]) as Lists[N])[0])
  }
  return {
    paper: at('sources'), passage: at('passages'), claim: at('claims'),
    figures: (ref: Ref) => ask('passages', 'numbers' + JSON.stringify(ref), async () => {
      const got = await api<Figures>('library/passages/' + encodeURIComponent(ref.id) + '/numbers?' + about(ref.study) + '&version=' + ref.version)
      if (!wholeFigures(got)) throw Error('核心给出的数缺了必要的部分')
      return got
    }),
    again: (names: Name[]) => Promise.all([...kept.current.values()].filter(k => names.includes(k.name)).map(look))
  }
}

// Each list is read on its own. One that fails says so and leaves the others.
// left hears of a change that was answered after the page was closed.
export function useLibrary(study: StudyId, left: (study: StudyId) => Promise<unknown>): Library {
  const [state, setState] = useState<Omit<Library, 'study' | 'reload' | 'paper' | 'passage' | 'claim' | 'figures'>>({ ...none, now: {}, executor: '', read: {}, lacks: {} })
  const turns = useRef<Partial<Record<Name, number>>>({})
  const open = useRef(true)
  useEffect(() => {
    open.current = true
    return () => { open.current = false }
  }, [])
  const { again, ...found } = useFound(state, open), rest = useRef(again)
  rest.current = again
  const reload = useCallback(async (...only: Name[]) => {
    if (!open.current) return void await left(study)
    const names = only.length ? only : every
    await Promise.all([rest.current(names), ...names.map(async name => {
      const mine = turns.current[name] = (turns.current[name] ?? 0) + 1
      let next: Partial<Lists & Pick<Library, 'works' | 'executor' | 'due'>> = {}, lack: Lack | undefined, got = true
      try {
        const reply = await api<Partial<Record<string, unknown>> & { works?: Works | null; executor?: string; due?: unknown; unread?: Unread[] }>('library/' + name + '?' + about(study))
        const list = reply[name === 'alignments' ? 'objects' : name] // these come as they are stored
        if (!Array.isArray(list)) throw Error('核心的回复里没有' + listNames[name])
        // One that is not whole must not take the page with it.
        const good = list.filter(shaped[name]), bad = list.filter(x => !shaped[name](x))
        const unread = [...reply.unread ?? [], ...bad.map((x): Unread => ({ id: nameOf(x as Named), code: 'internal', message: '内容缺了必要的部分' }))]
        next = { [name]: whole(name, good), ...name === 'sources' && { works: unread.length || !countable(reply.works) ? null : reply.works }, ...name === 'databases' && { executor: reply.executor ?? '' },
          ...name === 'reviews' && { due: !unread.length && wholeDue(reply.due) ? reply.due : null } }
        if (unread.length) lack = { all: false, names: unread.map(u => u.id), why: [...new Set(unread.map(said))].join(' · ') }
      } catch (e) {
        got = false
        lack = { all: true, names: [], why: (e as Error).message }
      }
      if (turns.current[name] !== mine) return
      setState(old => ({ ...old, ...got ? next : unsure(name, old), now: { ...old.now, [name]: next[name] }, read: got ? { ...old.read, [name]: (old.read[name] ?? 0) + 1 } : old.read, lacks: { ...old.lacks, [name]: lack } }))
    })])
  }, [studyKey(study)])
  useEffect(() => { void reload() }, [reload])
  // A request that is asked about from elsewhere may be about this study.
  useEffect(() => {
    const hear = (about: StudyId) => studyKey(about) === studyKey(study) ? reload() : undefined
    alsoRead.add(hear)
    return () => { alsoRead.delete(hear) }
  }, [reload])
  return { ...state, ...found, study, reload }
}
