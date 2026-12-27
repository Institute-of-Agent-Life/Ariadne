import { studyKey } from '../../api'
import type { Base, Obj, Ref, StudyId, Verified } from '../../research'
import { ask, unanswered, type Kept } from '../desk/requests'
import { save, savedAs, unsave, wordsOf } from '../desk/useDesk'
import { noteKey, studyNode } from '../treeGraph'
import { heldAs, hold } from './held'

// Which form a request belongs to: what it is for, the object that it makes or
// changes, and the draft that it came from. Only that form is locked by it, shows
// its words and asks again for it. target is a key of the tree, which holds the study
// and says whether it is synthetic.
export type Use = 'new' | 'revise' | 'files' | 'import'
export interface Place { path: string; study: StudyId; use: Use; target: string; form: string }

export const studyOf = (k: Kept) => k.place?.study ?? k.body.study as StudyId
// The steps that bring in a file, each of which may be left without an answer.
export const brings = ({ path, names }: Kept) => !!names && (path === 'library/sources' || /^library\/uploads(\/[^/]+\/finish)?$/.test(path))
// One that an earlier program kept does not say it, so it follows from what is sent.
export function placeOf(k: Kept): Place {
  const { path, body, place } = k, study = studyOf(k), id = String(body.id ?? ''), form = k.draft?.name ?? ''
  const use: Use = body.base_version ? 'revise' : 'new'
  return { path, study, ...place as Pick<Place, 'use' | 'target' | 'form'> | undefined ?? (
    brings(k) ? { use: 'import', target: noteKey(study, 'papers'), form }
      : path === 'ideas' || path === 'directions' ? { use, target: noteKey(study, path === 'ideas' ? 'idea' : 'direction', id), form }
        : { use: path.endsWith('/files') ? 'files' : use, target: studyNode(study), form }) }
}
// An import takes several steps, each with a path of its own.
export function belongs(k: Kept, to: Place) {
  if (!studyOf(k)) return false
  const { path, use, target, form } = placeOf(k)
  return use === to.use && target === to.target && form === to.form && (use === 'import' || path === to.path)
}
export const waitingOf = (to: Place) => unanswered().find(k => belongs(k, to))

// The version of an object that the core refused to build on. Until a later one was
// read, nothing on screen is the latest, whatever a reading says.
const outdated = (target: string) => 'outdated.' + target
export const baseOf = (now: Verified<Obj<unknown>> | undefined, { target }: Pick<Place, 'target'>): Base | undefined =>
  now && now.ref.version > (heldAs<number>(outdated(target)) ?? 0) ? now.ref.version : undefined
// An object that something new may be about: the latest reading has it, and the core did
// not say since that there is a later one.
export const fresh = <T extends Verified<Obj<unknown>>>(now: T | undefined, target: string) => baseOf(now, { target }) === undefined ? undefined : now
// What is not there yet has no version.
export const unborn = 0 as Base

// The files of an import, kept until its form is done with. Where they are is not
// among it.
export interface Paper {
  name: string; bytes: number; sha256: string; kind: string; title: string; edition: string
  part: number; asked?: boolean; done?: { ref: Ref; title: string; edition: string }
}
export interface Bringing { study: StudyId; papers: Paper[] }
export const importOf = (form: string) => 'import.' + form
export function note(form: string, sha256: string, next: Partial<Paper>) {
  const all = savedAs<Bringing>(importOf(form))
  if (all) save(importOf(form), { ...all, papers: all.papers.map(p => p.sha256 === sha256 ? { ...p, ...next } : p) })
}

// Asks, and does what follows from the answer, whoever asked. The draft that a request
// came from is done with, unless something else was written there since.
export async function request<T>(k: Kept): Promise<T> {
  const { use, target, form } = placeOf(k)
  try {
    const made = await ask<T>(k)
    if (k.draft && wordsOf(k.draft.name) === k.draft.text) {
      unsave(k.draft.name)
      unsave(importOf(k.draft.name))
    }
    if (use === 'import' && k.path === 'library/sources') {
      note(form, (k.body.file as { sha256: string }).sha256, { done: { ref: (made as Obj<unknown>).ref, title: String(k.body.title), edition: String(k.body.edition) } })
    }
    return made
  } catch (e) {
    // What was agreed to is no draft. It is only kept for as long as nobody knows.
    if (k.path === 'budget/confirm' && k.draft && !unanswered().some(x => x.id === k.id)) unsave(k.draft.name)
    // Somebody was faster.
    if ((e as { code?: string }).code === 'stale') hold(outdated(target), Math.max(Number(k.body.base_version ?? 0), heldAs<number>(outdated(target)) ?? 0))
    throw e
  }
}

// What reads a study again, beside the research page, when a request that no form on
// screen owns was answered.
export const alsoRead = new Set<(study: StudyId) => Promise<unknown> | undefined>()

// The forms on screen. Each tells of its own request, so a list has only the others.
const shown = new Map<object, Place>()
const watchers = new Set<() => void>()
const changed = () => { for (const f of watchers) f() }
export const watchShown = (f: () => void) => { watchers.add(f); return () => { watchers.delete(f) } }
export const shownNow = () => JSON.stringify([...shown.values()])
export function show(at: Place) {
  const me = {}
  shown.set(me, at)
  changed()
  return () => {
    shown.delete(me)
    changed()
  }
}
