import { useCallback, useRef, useState } from 'react'
import { api, reasons, studyKey } from '../../api'
import type { Directed, Listed, Obj, Sourced, Start, StudyId, Thought, Works } from '../../research'
import { about } from './writes'

// What is known about one study beside its runs. unread names what the latest
// reading did not get, so that old or missing things are not taken for all.
export interface Notes {
  start?: Obj<Start>; ideas: Obj<Thought>[]; directions: Directed[]; sources: Sourced[]; works?: Works; unread: string[]; why: string
}
export const nothing: Notes = { ideas: [], directions: [], sources: [], unread: [], why: '' }
export interface Research { list?: Listed[]; notes: Record<string, Notes>; error: string; read: (only?: StudyId) => Promise<void> }

export function useResearch(): Research {
  const [list, setList] = useState<Listed[]>()
  const [notes, setNotes] = useState<Record<string, Notes>>({})
  const [error, setError] = useState('')
  const turns = useRef<Record<string, number>>({})
  const turn = (key: string) => {
    const mine = turns.current[key] = (turns.current[key] ?? 0) + 1
    return () => turns.current[key] === mine
  }
  const readStudy = useCallback(async (study: StudyId) => {
    const key = studyKey(study), latest = turn(key), q = '?' + about(study)
    const [start, ideas, directions, sources] = await Promise.allSettled([
      api<{ objects: Obj<Start>[] }>('starts' + q), api<{ objects: Obj<Thought>[] }>('ideas' + q),
      api<{ directions: Directed[] }>('directions' + q), api<{ sources: Sourced[]; works: Works }>('library/sources' + q)])
    if (!latest()) return
    setNotes(all => {
      const old = all[key] ?? nothing
      const names = { 起点: start, 想法: ideas, 方向: directions, 文献: sources }
      return { ...all, [key]: {
        start: start.status === 'fulfilled' ? start.value.objects[0] : old.start,
        ideas: ideas.status === 'fulfilled' ? ideas.value.objects : old.ideas,
        directions: directions.status === 'fulfilled' ? directions.value.directions : old.directions,
        ...sources.status === 'fulfilled' ? { sources: sources.value.sources, works: sources.value.works } : { sources: old.sources, works: old.works },
        unread: Object.entries(names).flatMap(([name, r]) => r.status === 'rejected' ? [name] : []),
        why: reasons(Object.values(names)).join(' · ')
      } }
    })
  }, [])
  const read = useCallback(async (only?: StudyId) => {
    const latest = turn('')
    try {
      const { studies } = await api<{ studies: Listed[] }>('starts')
      if (latest()) {
        setList(studies)
        setError('')
      }
      await Promise.all(studies.filter(s => !only || studyKey(s.study) === studyKey(only)).map(s => readStudy(s.study)))
    } catch (e) {
      if (latest()) setError((e as Error).message)
    }
  }, [readStudy])
  return { list, notes, error, read }
}
