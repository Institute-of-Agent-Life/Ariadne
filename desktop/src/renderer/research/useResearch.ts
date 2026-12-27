import { useCallback, useRef, useState } from 'react'
import { api, reasons, said, studyKey } from '../../api'
import { isRef, isStudy, sound, type Directed, type Listed, type Obj, type Sourced, type Start, type StudyId, type Thought, type Unlisted, type Unread, type Verified, type Works } from '../../research'
import { about } from './writes'

const kinds = { start: '起点', ideas: '想法', directions: '方向', sources: '文献' }
type Kind = keyof typeof kinds
// How the latest reading went. Only what was read in full can be said to be empty.
export type Reading = 'waiting' | 'read' | 'partly' | 'failed' | 'withheld'
// What is known about one study beside its runs. What was read once stays when a
// later reading fails, but nothing that the core worked out from it: a direction
// loses its outlook, and works is undefined. It is null if the core cannot count
// them. unread names what the latest reading did not get, and why. now has only what
// the latest reading got. Nothing else may be written on.
export interface Notes {
  now: { start?: Verified<Obj<Start>>; ideas: Verified<Obj<Thought>>[]; directions: Verified<Directed>[] }
  start?: Obj<Start>; ideas: Obj<Thought>[]; directions: Directed[]; sources: Sourced[]; works?: Works | null
  state: Record<Kind, Reading>; unread: string[]; why: string
}
export const nothing: Notes = { now: { ideas: [], directions: [] }, ideas: [], directions: [], sources: [], unread: [], why: '',
  state: { start: 'waiting', ideas: 'waiting', directions: 'waiting', sources: 'waiting' } }
// unlisted are the studies that have a start which the core could not read.
export interface Research { list?: Listed[]; unlisted: Unlisted[]; notes: Record<string, Notes>; error: string; read: (only?: StudyId) => Promise<void> }

export const countable = (w: Works | null | undefined) => !!w && Number.isInteger(w.articles) && Number.isInteger(w.independent)
// One object that cannot be shown must not take the others with it. As long as one is
// missing, nobody can check a count of them.
export async function reading<T>(path: string, list: string, kind: Kind) {
  const reply = await api<Record<string, unknown>>(path), found = reply[list]
  if (!Array.isArray(found)) throw Error('核心的回复里没有' + kinds[kind])
  const good = found.filter(sound[kind]) as Verified<T>[]
  const bad = found.filter(x => !sound[kind](x)).map((x): Unread => ({ id: String((x as Obj<unknown> | null)?.ref?.id ?? '一项'), code: 'internal', message: '内容缺了必要的部分' }))
  const unread = [...(reply.unread as (Unread | null)[] | null ?? []).map((u): Unread => u ?? { id: '一项', code: 'internal', message: '没有说明原因' }), ...bad]
  return { good, unread, works: unread.length || !countable(reply.works as Works) ? null : reply.works as Works }
}
const stateOf = (r: PromiseSettledResult<{ unread: Unread[] }>): Reading =>
  r.status === 'fulfilled' ? r.value.unread.length ? 'partly' : 'read' : (r.reason as { code?: string }).code === 'unrecorded' ? 'withheld' : 'failed'

export function useResearch(): Research {
  const [list, setList] = useState<Listed[]>()
  const [unlisted, setUnlisted] = useState<Unlisted[]>([])
  const [notes, setNotes] = useState<Record<string, Notes>>({})
  const [error, setError] = useState('')
  const turns = useRef<Record<string, number>>({})
  const known = useRef<StudyId[]>([])
  const asked = useRef(0), listed = useRef(0) // the latest reading of the list that took effect
  const begun = useRef(new Set<string>()) // the studies that were read, or are being read
  const turn = (key: string) => {
    const mine = turns.current[key] = (turns.current[key] ?? 0) + 1
    return () => turns.current[key] === mine
  }
  const readStudy = useCallback(async (study: StudyId) => {
    const key = studyKey(study), latest = turn(key), q = '?' + about(study)
    begun.current.add(key)
    const [start, ideas, directions, sources] = await Promise.allSettled([
      reading<Obj<Start>>('starts' + q, 'objects', 'start'), reading<Obj<Thought>>('ideas' + q, 'objects', 'ideas'),
      reading<Directed>('directions' + q, 'directions', 'directions'), reading<Sourced>('library/sources' + q, 'sources', 'sources')])
    if (!latest()) return
    setNotes(all => {
      const old = all[key] ?? nothing
      const parts = { start, ideas, directions, sources }
      const left = (Object.keys(kinds) as Kind[]).flatMap(k => {
        const r = parts[k]
        return r.status === 'fulfilled' ? r.value.unread.map(u => ({ ...u, name: u.id === 'start' ? kinds[k] : kinds[k] + '（' + u.id + '）' })) : []
      })
      const got = <T,>(r: PromiseSettledResult<{ good: T[] }>) => r.status === 'fulfilled' ? r.value.good : []
      return { ...all, [key]: {
        now: { start: got(start)[0], ideas: got(ideas), directions: got(directions) },
        start: start.status === 'fulfilled' ? start.value.good[0] ?? old.start : old.start,
        ideas: ideas.status === 'fulfilled' ? ideas.value.good : old.ideas,
        directions: directions.status === 'fulfilled' ? directions.value.good : old.directions.map(({ outlook: _, ...d }) => d),
        ...sources.status === 'fulfilled' ? { sources: sources.value.good, works: sources.value.works } : { sources: old.sources },
        state: { start: stateOf(start), ideas: stateOf(ideas), directions: stateOf(directions), sources: stateOf(sources) },
        unread: [...(Object.keys(kinds) as Kind[]).filter(k => parts[k].status === 'rejected').map(k => kinds[k]), ...left.map(u => u.name)],
        why: [...new Set([...reasons(Object.values(parts)), ...left.map(said)])].join(' · ')
      } }
    })
  }, [])
  const read = useCallback(async (only?: StudyId) => {
    const mine = ++asked.current
    // One that was overtaken still counts, unless a later one was there first.
    const first = () => mine > listed.current && !!(listed.current = mine)
    try {
      const { studies, unread } = await api<{ studies: Listed[] | null; unread: Unlisted[] | null }>('starts')
      if (![...studies ?? [], ...unread ?? []].every(s => isStudy(s?.study)) || !(studies ?? []).every(s => isRef(s.start) && typeof s.text === 'string')) throw Error('核心列出的研究缺了必要的部分')
      if (first()) {
        known.current = [...studies ?? [], ...unread ?? []].map(s => s.study)
        setList(studies ?? [])
        setUnlisted(unread ?? [])
        setError('')
      }
    } catch (e) {
      if (first()) setError((e as Error).message)
    }
    // Without the list, those that are known are still read again. What was asked about
    // one study may also be the first to tell of others.
    await Promise.all(known.current.filter(s => !only || studyKey(s) === studyKey(only) || !begun.current.has(studyKey(s))).map(readStudy))
  }, [readStudy])
  return { list, unlisted, notes, error, read }
}
