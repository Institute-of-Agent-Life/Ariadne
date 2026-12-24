import { useState } from 'react'
import { api, studyKey } from '../../api'
import type { Obj, StudyId } from '../../research'
import { ask, drop, newID, useUnanswered, type Kept } from '../desk/requests'
import { savedAs, unsave, useSaved } from '../desk/useDesk'
import { Problem } from '../desk/parts'

export const about = (s: StudyId) => 'study=' + encodeURIComponent(s.id) + '&synthetic=' + s.synthetic
export const studyOf = (k: Kept) => k.body.study as StudyId
// One version of an object, which may not be the latest any more.
export const version = <T,>(path: string, r: { study: StudyId; id: string; version: number }) =>
  api<Record<string, T[]>>(path + '?' + about(r.study) + '&id=' + encodeURIComponent(r.id) + '&version=' + r.version).then(all => Object.values(all)[0][0])

// Where the words of a form are kept until the core has them. The name holds
// the study and says whether it is synthetic, so no draft turns up in another.
export const drafts = {
  begin: 'start',
  start: (s: StudyId) => 'start.' + studyKey(s),
  idea: (s: StudyId, node: string) => 'idea.' + studyKey(s) + '.' + node,
  direction: (s: StudyId, id = '') => 'direction.' + studyKey(s) + '.' + id,
  claim: (s: StudyId, id = 'new') => 'claim.' + studyKey(s) + '.' + id,
  alignment: (s: StudyId, id = 'new') => 'alignment.' + studyKey(s) + '.' + id
}
// Once the core has a request, the draft that it came from is done with.
export function settled(k: Kept) {
  const study = studyOf(k)
  if (k.path === 'directions') unsave(drafts.direction(study, String(k.body.id)))
  else if (k.path === 'ideas' && !k.body.base_version) unsave(drafts.idea(study, String(k.body.node)))
  else if (k.path === 'library/claims') unsave(drafts.claim(study, k.body.base_version ? String(k.body.id) : undefined))
  else if (k.path === 'library/alignments') unsave(drafts.alignment(study, k.body.base_version ? String(k.body.id) : undefined))
  else if (k.path === 'starts') {
    unsave(drafts.start(study))
    if (savedAs<{ id?: string }>(drafts.begin)?.id === study.id) unsave(drafts.begin)
  }
}

// One form writes one thing. As long as nobody knows whether the core heard of
// it, the form stays shut and can only ask again with the very same request.
export function useWrite<T = unknown>(path: string, study: StudyId, mine: (body: Kept['body']) => boolean = () => true) {
  const waiting = useUnanswered().find(k => k.path === path && studyKey(studyOf(k)) === studyKey(study) && mine(k.body))
  const [error, setError] = useState('')
  async function send(body: Record<string, unknown> = {}): Promise<Obj<T> | undefined> {
    const k: Kept = waiting ?? { id: newID(), method: 'POST', path, flat: true, body: { ...body, study } }
    setError('')
    try {
      const made = await ask<Obj<T>>(k)
      settled(k)
      return made
    } catch (e) {
      setError((e as Error).message)
    }
  }
  return { waiting, busy: !!waiting?.flying, error, setError, send, forget: () => { if (waiting) drop(waiting.id) } }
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

// A draft of the next version. It remembers the version that the researcher had
// in front of them, and is not saved on top of another one unseen.
export function useDraftOn<T extends object>(name: string, latest: number, now: () => T) {
  const [saved, setSaved] = useSaved<{ base: number; v: T } | null>(name, null)
  const value = saved?.v ?? now(), base = saved?.base ?? latest
  return {
    value, base, stale: base !== latest,
    edit: (next: Partial<T>) => setSaved({ base, v: { ...value, ...next } }),
    rebase: (to = latest) => { if (saved) setSaved({ base: to, v: value }) },
    drop: () => unsave(name)
  }
}
export function Outdated({ draft, latest }: { draft: { base: number; stale: boolean; rebase: () => void; drop: () => void }; latest: number }) {
  if (!draft.stale) return null
  return <div className="warning" role="status" data-testid="start-outdated">
    你填的内容是按 v{draft.base} 写的，现在已经有 v{latest}。先看过下面的新版本，再决定怎么保存。
    <button onClick={() => draft.rebase()}>看过了，按我填的保存成下一版</button>
    <button onClick={draft.drop}>用新版本，丢掉我填的</button>
  </div>
}
