import { useEffect, useRef, useState } from 'react'
import { api, studyKey } from '../../api'
import type { Obj, Ref, StudyId } from '../../research'
import { ask, drop, newID, unanswered, underway, useUnanswered, type Kept } from '../desk/requests'
import { save, savedAs, unsave, useSaved, wordsOf } from '../desk/useDesk'
import { Problem } from '../desk/parts'

export const about = (s: StudyId) => 'study=' + encodeURIComponent(s.id) + '&synthetic=' + s.synthetic
export const studyOf = (k: Kept) => k.body.study as StudyId
// One version of an object, which may not be the latest any more.
export const version = <T extends { ref: Ref }>(path: string, r: Ref) =>
  api<Record<string, T[]>>(path + '?' + about(r.study) + '&id=' + encodeURIComponent(r.id) + '&version=' + r.version).then(all => {
    const [found] = Object.values(all)[0]
    if (found.ref.sha256 !== r.sha256) throw Error('读到的 v' + r.version + ' 不是当时引用的那一份')
    return found
  })

// Where the words of a form are kept until the core has them. The name holds
// the study and says whether it is synthetic, so no draft turns up in another.
export const drafts = {
  begin: (s?: StudyId) => s ? 'begin.' + studyKey(s) : 'start',
  start: (s: StudyId) => 'start.' + studyKey(s),
  idea: (s: StudyId, node: string) => 'idea.' + studyKey(s) + '.' + node,
  direction: (s: StudyId, id = '') => 'direction.' + studyKey(s) + '.' + id,
  // what is a claim, an alignment and so on, or what is done with one.
  about: (s: StudyId, what: string, id = 'new') => what + '.' + studyKey(s) + '.' + id
}
// Once the core has a request, the draft that it came from is done with, unless
// something else was written there since.
export function settled({ draft }: Kept) {
  if (draft && wordsOf(draft.name) === draft.text) unsave(draft.name)
}
// What the form said when the request was made.
function sentFrom<T>(k?: Kept): T | undefined {
  try { return k?.draft && JSON.parse(k.draft.text).v } catch { return undefined }
}

interface With { draft?: [name: string, value: unknown]; names?: string[]; done?: () => void }
// One form writes one thing. The request is fixed when the button is pressed. As
// long as nobody knows whether the core heard of it, the form stays shut and can
// only ask again with the very same request. An answer always updates the study it
// is about, but only a form that is still open hears of it.
export function useWrite<T = unknown>(path: string, study: StudyId, read: (study: StudyId) => Promise<unknown>, mine: (body: Kept['body']) => boolean = () => true) {
  const match = (k: Kept) => k.path === path && studyKey(studyOf(k)) === studyKey(study) && mine(k.body)
  const waiting = useUnanswered().find(match)
  const [error, setError] = useState('')
  const [ending, setEnding] = useState(false)
  const open = useRef(true)
  useEffect(() => {
    open.current = true
    return () => { open.current = false }
  }, [])
  async function send(body: Record<string, unknown> = {}, { draft, names, done }: With = {}): Promise<Obj<T> | undefined> {
    const old = unanswered().find(match)
    if (old && underway(old.id)) return // a second press
    const k: Kept = old ?? { id: newID(), method: 'POST', path, flat: true, body: { ...body, study }, names,
      draft: draft && { name: draft[0], text: JSON.stringify({ v: draft[1] }) } }
    setError('')
    try {
      if (!old && draft) save(...draft)
      const made = await ask<Obj<T>>(k)
      settled(k)
      done?.()
      setEnding(true)
      await read(study)
      return open.current ? made : undefined
    } catch (e) {
      // Somebody was faster. The form shows what there is now before it goes on.
      if ((e as { code?: string }).code === 'stale') await read(study)
      setError((e as Error).message)
    } finally { setEnding(false) }
  }
  return { waiting, shut: !!waiting || ending, busy: !!waiting && underway(waiting.id), error, setError, send, forget: () => { if (waiting) drop(waiting.id) } }
}

// again sends the same request and does what the form does after an answer.
export function Outcome({ write, again }: { write: Pick<ReturnType<typeof useWrite>, 'waiting' | 'busy' | 'error' | 'forget'>; again: () => void }) {
  return <>
    <Problem>{write.error}</Problem>
    {write.waiting && (write.busy ? <p role="status">正在保存…</p> : <div className="warning" role="status" data-testid="start-unanswered">
      没有收到答复，不知道核心是否已经接下。确认之前不能改内容。
      <button onClick={again}>用原请求再问一次</button>
      <button title="核心如果已经接下，内容仍会保存" onClick={write.forget}>不再追问</button>
    </div>)}
  </>
}

// What a form shows: the words of a request that is not answered yet, or else the
// draft, which can be changed. An older draft may lack a field that came later.
export function useDraft<T extends object>(name: string, now: T, waiting?: Kept) {
  const [saved, setSaved] = useSaved<T>(name, now)
  return [{ ...now, ...sentFrom<T>(waiting) ?? saved }, (next: Partial<T>) => {
    if (!waiting) setSaved({ ...savedAs<T>(name) ?? saved, ...next })
  }] as const
}

// A draft of the next version. It remembers the version that the researcher had
// in front of them, and is not saved on top of another one unseen.
export function useDraftOn<T extends object>(name: string, latest: number, now: () => T, waiting?: Kept) {
  interface On { base: number; v: T }
  const [kept, setSaved] = useSaved<On | null>(name, null)
  const sent = sentFrom<On>(waiting), saved = sent ?? kept
  const value = { ...now(), ...saved?.v }, base = saved?.base ?? latest
  const last = () => savedAs<On | null>(name) ?? { base, v: value }
  return {
    value, base, stale: !waiting && base !== latest, source: [name, { base, v: value }] as [string, On],
    edit: (next: Partial<T>) => { if (!waiting) setSaved({ base: last().base, v: { ...last().v, ...next } }) },
    // Only a draft on the version that is meant moves on.
    rebase: (to: number) => {
      const old = savedAs<On | null>(name)
      if (!waiting && old?.base === base) setSaved({ base: to, v: old.v })
    },
    drop: () => { if (!waiting) unsave(name) }
  }
}
// The new version has to be on the page below, in full. The button stands for that
// one only.
export function Outdated({ draft, latest }: { draft: { base: number; stale: boolean; rebase: (to: number) => void; drop: () => void }; latest: number }) {
  if (!draft.stale) return null
  return <div className="warning" role="status" data-testid="start-outdated">
    你填的内容是按 v{draft.base} 写的，现在已经有 v{latest}。先看过现在的 v{latest}，再决定怎么保存。
    <button onClick={() => draft.rebase(latest)}>看过 v{latest} 了，按我填的保存成下一版</button>
    <button onClick={draft.drop}>用 v{latest}，丢掉我填的</button>
  </div>
}
