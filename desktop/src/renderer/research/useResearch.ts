import { useCallback, useRef, useState } from 'react'
import { api, reasons, said, studyKey } from '../../api'
import type { Directed, Listed, Obj, Sourced, Start, StudyId, Thought, Unlisted, Unread, Works } from '../../research'
import { about } from './writes'

// What is known about one study beside its runs. unread names what the latest
// reading did not get, so that old or missing things are not taken for all.
// works is null if the core cannot count them.
export interface Notes {
  start?: Obj<Start>; ideas: Obj<Thought>[]; directions: Directed[]; sources: Sourced[]; works?: Works | null; unread: string[]; why: string
}
export const nothing: Notes = { ideas: [], directions: [], sources: [], unread: [], why: '' }
// unlisted are the studies that have a start which the core could not read.
export interface Research { list?: Listed[]; unlisted: Unlisted[]; notes: Record<string, Notes>; error: string; read: (only?: StudyId) => Promise<void> }

export function useResearch(): Research {
  const [list, setList] = useState<Listed[]>()
  const [unlisted, setUnlisted] = useState<Unlisted[]>([])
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
      api<{ objects: Obj<Start>[]; unread: Unread[] }>('starts' + q), api<{ objects: Obj<Thought>[]; unread: Unread[] }>('ideas' + q),
      api<{ directions: Directed[]; unread: Unread[] }>('directions' + q), api<{ sources: Sourced[]; works: Works | null; unread: Unread[] }>('library/sources' + q)])
    if (!latest()) return
    setNotes(all => {
      const old = all[key] ?? nothing
      const names = Object.entries({ 起点: start, 想法: ideas, 方向: directions, 文献: sources })
      const left = names.flatMap(([name, r]) => r.status === 'fulfilled' ? (r.value.unread ?? []).map(u => ({ ...u, name: u.id === 'start' ? name : name + ' ' + u.id })) : [])
      return { ...all, [key]: {
        start: start.status === 'fulfilled' ? start.value.objects[0] ?? old.start : old.start,
        ideas: ideas.status === 'fulfilled' ? ideas.value.objects : old.ideas,
        directions: directions.status === 'fulfilled' ? directions.value.directions : old.directions,
        ...sources.status === 'fulfilled' ? { sources: sources.value.sources, works: sources.value.works } : { sources: old.sources, works: old.works },
        unread: [...names.flatMap(([name, r]) => r.status === 'rejected' ? [name] : []), ...left.map(u => u.name)],
        why: [...new Set([...reasons(names.map(([, r]) => r)), ...left.map(said)])].join(' · ')
      } }
    })
  }, [])
  const read = useCallback(async (only?: StudyId) => {
    const latest = turn('')
    try {
      const { studies, unread = [] } = await api<{ studies: Listed[]; unread: Unlisted[] }>('starts')
      if (latest()) {
        setList(studies)
        setUnlisted(unread)
        setError('')
      }
      await Promise.all([...studies, ...unread].filter(s => !only || studyKey(s.study) === studyKey(only)).map(s => readStudy(s.study)))
    } catch (e) {
      if (latest()) setError((e as Error).message)
    }
  }, [readStudy])
  return { list, unlisted, notes, error, read }
}
