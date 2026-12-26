// How a form writes one thing:
//   const at: Place = { path, study, use, target, form }
//     which form this is. target is a key of the tree, form the name of its draft or ''.
//   const [value, edit] = useDraft(at, blank)
//     the words of something new.
//   const draft = useDraftOn(at, seen, now, () => values)
//     the words of the next version. seen is what is on screen, now the same object if
//     the latest reading got it (Notes.now). draft.ready is the base_version, and is
//     missing until now was read and looked at. <Conflict draft={draft} …> says why.
//     What the form cannot change goes in a fifth argument: carry(value) gives it as now
//     has it, for a draft that moves on to that version.
//   const write = useWrite(at, research.read)
//     write.send({ base_version: draft.ready, … }, { draft: draft.source }) sends it.
//     <Outcome write={write} again={…write.again()} /> asks again without an answer.
//     One that reads anything between the press and send takes was = wordsOf(at.form)
//     first and gives it too, or it would write over what is typed while it reads.
//     A write whose body does not name the study says { wrapped: true }, and one that only
//     the researcher can decide { method: 'CONFIRM' } too.
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { api, studyKey, type Method } from '../../api'
import { isRef, type Base, type Obj, type Ref, type StudyId, type Verified } from '../../research'
import { drop, newID, unanswered, underway, useUnanswered, type Kept } from '../desk/requests'
import { save, savedAs, unsave, useSaved, wordsOf } from '../desk/useDesk'
import { Problem } from '../desk/parts'
import { baseOf, belongs, request, show, unborn, waitingOf, type Place } from './asking'

export const about = (s: StudyId) => 'study=' + encodeURIComponent(s.id) + '&synthetic=' + s.synthetic
// One version of an object, which may not be the latest any more.
export const version = <T extends { ref: Ref }>(path: string, r: Ref, sound: (x: T) => boolean = x => isRef(x?.ref)) =>
  api<Record<string, T[]>>(path + '?' + about(r.study) + '&id=' + encodeURIComponent(r.id) + '&version=' + r.version).then(all => {
    const found = Object.values(all).find(Array.isArray)?.[0]
    if (!found || !sound(found)) throw Error('v' + r.version + ' 的内容缺了必要的部分')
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
  // Without an id it is something new. No id begins with the mark that stands for it.
  about: (s: StudyId, what: string, id = '+') => what + '.' + studyKey(s) + '.' + id
}
// What the form said when the request was made.
function sentFrom<T>(k?: Kept): T | undefined {
  try { return k?.draft && JSON.parse(k.draft.text).v } catch { return undefined }
}
// The request of this form that has no answer yet.
export function useWaiting(at: Place) {
  const key = JSON.stringify(at)
  useEffect(() => show(JSON.parse(key)), [key])
  return useUnanswered().find(k => belongs(k, at))
}

type Body = Record<string, unknown> & { base_version?: Base }
// id goes on with a request that the core knows already. was is what the draft held
// when the button was pressed (wordsOf), for a form that reads something before it sends.
interface With { draft?: [name: string, value: unknown]; was?: string | null; names?: string[]; done?: () => void; method?: Method; wrapped?: boolean; id?: string }
// The request is fixed when the button is pressed. As long as nobody knows whether the
// core heard of it, the form stays shut and can only ask again with the very same
// request. An answer always updates the study it is about, but only a form that is
// still open hears of it.
export function useWrite<T = unknown>(at: Place, read: (study: StudyId) => Promise<unknown>) {
  const { path, study, use, target, form } = at
  const waiting = useWaiting(at)
  const [error, setError] = useState(''), [code, setCode] = useState<string>()
  const [ending, setEnding] = useState(false)
  const open = useRef(true)
  useEffect(() => {
    open.current = true
    return () => { open.current = false }
  }, [])
  async function go(k: Kept, before?: () => void, done?: () => void): Promise<Obj<T> | undefined> {
    setError('')
    setCode(undefined)
    try {
      before?.()
      const made = await request<Obj<T>>(k)
      done?.()
      setEnding(true)
      await read(study)
      return open.current ? made ?? {} as Obj<T> : undefined
    } catch (e) {
      // The form shows what there is now before it goes on.
      if ((e as { code?: string }).code === 'stale') await read(study)
      setCode((e as { code?: string }).code)
      setError((e as Error).message)
    } finally { setEnding(false) }
  }
  return {
    waiting, shut: !!waiting || ending, busy: !!waiting && underway(waiting.id), error, code, setError,
    async send(body: Body, { draft, was, names, done, method = 'POST', wrapped, id = newID() }: With = {}) {
      if (waitingOf(at)) return // a second press
      const old = unanswered().find(k => k.id === id) // another form sent it and heard nothing
      if (old) return underway(id) ? undefined : go(old, undefined, done)
      return go({ id, method, path, flat: !wrapped, body: wrapped ? body : { ...body, study }, names, place: { use, target, form, ...wrapped && { study } },
        draft: draft && { name: draft[0], text: JSON.stringify({ v: draft[1] }) } }, () => {
          // What was written in the meantime is not in the request, and stays.
          if (draft && (was === undefined || wordsOf(draft[0]) === was)) save(...draft)
        }, done)
    },
    async again(done?: () => void) {
      const old = waitingOf(at)
      return old && !underway(old.id) ? go(old, undefined, done) : undefined
    },
    forget: () => { if (waiting) drop(waiting.id) }
  }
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

// What a form shows: the words of its request that is not answered yet, or else the
// draft, which can be changed. An older draft may lack a field that came later.
export function useDraft<T extends object>(at: Place, now: T) {
  const waiting = useWaiting(at)
  const [saved, setSaved] = useSaved<T>(at.form, now)
  return [{ ...now, ...sentFrom<T>(waiting) ?? saved }, (next: Partial<T>) => {
    if (!waiting) setSaved({ ...savedAs<T>(at.form) ?? saved, ...next })
  }] as const
}

// The version that somebody had in front of them. An early draft kept no digest.
export interface Mark { version: number; sha256?: string }
export const markOf = ({ version, sha256 }: Ref): Mark => ({ version, sha256 })
export const same = (a: Mark, b: Mark) => a.version === b.version && (!a.sha256 || !b.sha256 || a.sha256 === b.sha256)

// A draft of the next version. It remembers the version that the researcher had
// in front of them, and is not saved on top of another one unseen.
export function useDraftOn<T extends object>(at: Place, seen: Obj<unknown> | undefined, now: Verified<Obj<unknown>> | undefined, values: () => T,
  carry?: (value: T) => Partial<T>) {
  interface On { base: Mark | number; v: T }
  const waiting = useWaiting(at), first = at.use === 'new'
  const [kept, setSaved] = useSaved<On | null>(at.form, null)
  const saved = sentFrom<On>(waiting) ?? kept
  const mark = (x: On['base'] | undefined): Mark => typeof x === 'number' ? { version: x } : x ?? (seen ? markOf(seen.ref) : { version: 0 })
  const value = { ...values(), ...saved?.v }, base = mark(saved?.base)
  const last = () => savedAs<On | null>(at.form) ?? { base, v: value }
  const latest = first ? unborn : baseOf(now, at)
  const behind = !first && latest !== undefined && !same(base, now!.ref)
  return {
    value, base, begun: !!saved, waiting: !!waiting, unread: !waiting && latest === undefined, stale: !waiting && behind,
    ready: waiting || behind ? undefined : latest, source: [at.form, { base, v: value }] as [string, On],
    edit: (next: Partial<T>) => { if (!waiting) setSaved({ base: last().base, v: { ...last().v, ...next } }) },
    // Only a draft on the version that is meant moves on.
    rebase: (to: Ref) => {
      const old = savedAs<On | null>(at.form)
      if (!waiting && old && same(mark(old.base), base)) setSaved({ base: markOf(to), v: { ...old.v, ...carry?.({ ...values(), ...old.v }) } })
    },
    drop: () => { if (!waiting) unsave(at.form) }
  }
}

// What saving makes. Until the latest version is known and was seen, it has no number.
export const nextOf = ({ ready }: { ready?: Base }) => ready === undefined ? '下一版' : ' v' + (ready + 1)

// Why a draft cannot be saved now. children is all of the newer version that the draft
// would replace, and whole says whether it could be read. Whoever agrees has seen that
// very version, so a later one is looked at again.
export function Conflict({ draft, now, whole = true, reread, children }: {
  draft: Pick<ReturnType<typeof useDraftOn>, 'base' | 'unread' | 'stale' | 'rebase' | 'drop'>; now?: Obj<unknown>; whole?: boolean; reread: () => void; children?: ReactNode
}) {
  if (draft.unread) return <p className="warning" role="alert" data-testid="start-base-unread">现在读不到最新的版本。你填的还留着，读到之前不能保存。 <button onClick={reread}>重读</button></p>
  if (!draft.stale || !now) return null
  const v = 'v' + now.ref.version
  return <section className="conflict" data-testid="start-outdated">
    <p className="warning" role="status">你填的内容{draft.base.version ? '是按 v' + draft.base.version + ' 写的' : '是在还没有保存过时写的'}，现在已经有 {v}。保存会用你填的换掉下面这些，先看过再决定。</p>
    <div data-testid="start-newer">{children}</div>
    {!whole && <p className="warning">{v} 有一部分没有读到，读到之前不能确认。</p>}
    <button disabled={!whole} onClick={() => draft.rebase(now.ref)}>看过 {v} 了，按我填的保存成下一版</button>
    <button onClick={draft.drop}>用 {v}，丢掉我填的</button>
  </section>
}
