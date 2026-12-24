import { useCallback, useEffect, useRef, useState } from 'react'
import { api, said, studyKey } from '../../api'
import type { Aligned, Claimed, Database, Paper, Quoted, ReviewLine, Search } from '../../library'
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

// Each list is read on its own. One that fails says so and leaves the others.
export function useLibrary(study: StudyId): Library {
  const [state, setState] = useState<Omit<Library, 'study' | 'reload'>>({ ...none, executor: '', read: {}, lacks: {} })
  const turns = useRef<Partial<Record<Name, number>>>({})
  const reload = useCallback(async (...only: Name[]) => {
    await Promise.all((only.length ? only : every).map(async name => {
      const mine = turns.current[name] = (turns.current[name] ?? 0) + 1
      let next: Partial<typeof state> = {}, lack: Lack | undefined, got = true
      try {
        const reply = await api<Lists & { works?: Works | null; executor?: string; unread?: Unread[] }>('library/' + name + '?' + about(study))
        next = { [name]: whole(name, reply[name]), ...name === 'sources' && { works: reply.works }, ...name === 'databases' && { executor: reply.executor ?? '' } }
        if (reply.unread?.length) lack = { all: false, names: reply.unread.map(u => u.id), why: [...new Set(reply.unread.map(said))].join(' · ') }
      } catch (e) {
        got = false
        lack = { all: true, names: [], why: (e as Error).message }
      }
      if (turns.current[name] !== mine) return
      setState(old => ({ ...old, ...next, read: got ? { ...old.read, [name]: true } : old.read, lacks: { ...old.lacks, [name]: lack } }))
    }))
  }, [studyKey(study)])
  useEffect(() => { void reload() }, [reload])
  return { ...state, study, reload }
}
