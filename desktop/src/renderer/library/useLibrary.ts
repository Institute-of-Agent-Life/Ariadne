import { useCallback, useEffect, useRef, useState } from 'react'
import { api, said, studyKey } from '../../api'
import { shaped, type Aligned, type Claimed, type Database, type Paper, type Quoted, type ReviewLine, type Search } from '../../library'
import type { Obj, StudyId, Unread, Works } from '../../research'
import { about } from '../research/writes'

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
export interface Library extends Lists {
  study: StudyId; works?: Works | null; executor: string
  read: Partial<Record<Name, true>>; lacks: Partial<Record<Name, Lack>>
  reload: (...only: Name[]) => Promise<void>
}
const none: Lists = { sources: [], passages: [], claims: [], alignments: [], reviews: [], searches: [], databases: [] }
const every = Object.keys(none) as Name[]

// The core writes an empty list as null in some places.
function whole(name: Name, list: unknown): unknown {
  if (name === 'sources') return (list as Paper[]).map(s => ({ ...s, status: s.status ?? [] }))
  if (name === 'claims') return (list as Claimed[]).map(c => ({ ...c, content: { ...c.content, passages: c.content.passages ?? [], statistics: c.content.statistics ?? [] } }))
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
  const [state, setState] = useState<Omit<Library, 'study' | 'reload'>>({ ...none, executor: '', read: {}, lacks: {} })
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
      let next: Partial<typeof state> = {}, lack: Lack | undefined, got = true
      try {
        const reply = await api<Partial<Record<string, unknown>> & { works?: Works | null; executor?: string; unread?: Unread[] }>('library/' + name + '?' + about(study))
        const list = reply[name === 'alignments' ? 'objects' : name] // these come as they are stored
        if (!Array.isArray(list)) throw Error('核心的回复里没有' + listNames[name])
        // One that is not whole must not take the page with it.
        const good = list.filter(shaped[name]), bad = list.filter(x => !shaped[name](x))
        const unread = [...reply.unread ?? [], ...bad.map((x): Unread => ({ id: (x as Paper | null)?.ref?.id ?? '一项', code: 'internal', message: '内容缺了必要的部分' }))]
        next = { [name]: whole(name, good), ...name === 'sources' && { works: bad.length ? null : reply.works }, ...name === 'databases' && { executor: reply.executor ?? '' } }
        if (unread.length) lack = { all: false, names: unread.map(u => u.id), why: [...new Set(unread.map(said))].join(' · ') }
      } catch (e) {
        got = false
        lack = { all: true, names: [], why: (e as Error).message }
      }
      if (turns.current[name] !== mine) return
      setState(old => ({ ...old, ...got ? next : unsure(name, old), read: got ? { ...old.read, [name]: true } : old.read, lacks: { ...old.lacks, [name]: lack } }))
    }))
  }, [studyKey(study)])
  useEffect(() => { void reload() }, [reload])
  return { ...state, study, reload }
}
