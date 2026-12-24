import { useSyncExternalStore } from 'react'
import { api, studyKey, unwrap } from '../../api'
import { chunkSize, type Obj, type Picked, type Ref, type Source, type Sourced, type StudyId, type Unread } from '../../research'
import { ask, unanswered, type Kept } from '../desk/requests'
import { about, studyOf } from './writes'

// there is what the library has for the very same file under another title or
// edition, and unread how many of its articles could not be read to compare. The
// researcher answers both.
export type Paper = Picked['files'][number] & { title: string; edition: string; there?: Obj<Source>; unread?: number; answer?: 'renew' | 'new'; note?: string }
export const pick = (kind: 'data' | 'folder' | 'papers') => window.ariadne.request('PICK', kind).then(unwrap<Picked>)

// What was chosen and what is on its way outlive the page that shows it, as the
// handles of the files do. They end with the window.
export const held = new Map<string, unknown>()
const watchers = new Set<() => void>()
const watch = (changed: () => void) => { watchers.add(changed); return () => { watchers.delete(changed) } }
export const heldAs = <T,>(name: string) => held.get(name) as T | undefined
export function useHeld<T>(name: string, nothing: T) {
  const value = useSyncExternalStore(watch, () => held.has(name) ? held.get(name) as T : nothing)
  return [value, (next: T) => {
    held.set(name, next)
    for (const changed of watchers) changed()
  }] as const
}

// The steps that bring in a file, each of which may be left without an answer.
export const brings = ({ path, names }: Kept) => !!names && (path === 'library/sources' || /^library\/uploads(\/[^/]+\/finish)?$/.test(path))

// The id follows from what is sent. So the same file goes on where it stopped,
// also after the window was closed and the file was chosen again.
async function named(kind: string, ...parts: string[]) {
  const sum = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(JSON.stringify(parts)))
  return kind + '-' + [...new Uint8Array(sum).slice(0, 16)].map(b => b.toString(16).padStart(2, '0')).join('')
}

async function upload(study: StudyId, { name, bytes, sha256, handle }: Paper, progress: (part: number) => void) {
  const all = Math.ceil(bytes / chunkSize), names = [name]
  const size = (index: number) => Math.min(chunkSize, bytes - index * chunkSize)
  // One whose parts cannot be those of this file never gets whole. It is left
  // behind for another.
  for (let round = 0; round < 10; round++) {
    const id = await named('upload', study.id, String(study.synthetic), name, sha256, ...round ? [String(round)] : [])
    const state = await ask<{ upload_id: string; received: number[]; bytes: number }>({ id, method: 'POST', path: 'library/uploads', flat: true, names,
      body: { study, name, size: bytes, sha256 } })
    const got = new Set(state.received)
    if (state.received.some(i => i >= all) || state.received.reduce((sum, i) => sum + size(i), 0) !== state.bytes) continue
    progress(got.size / all)
    for (let index = 0; index < all; index++) {
      if (got.has(index)) continue
      await window.ariadne.request('CHUNK', handle!, { upload_id: state.upload_id, index }).then(unwrap)
      progress(got.add(index).size / all)
    }
    await ask({ id: await named('finish', state.upload_id), method: 'POST', path: 'library/uploads/' + state.upload_id + '/finish', bare: true, names, body: { study } })
    return
  }
  throw Error('之前收到的部分都和这个文件对不上')
}

export class Undecided extends Error {
  constructor(message: string, readonly about: Pick<Paper, 'there' | 'unread'>) { super(message) }
}

// importPaper brings one file into the library of a study and returns what the
// core calls it. A file that is there already is not added a second time, and what
// the library says about it is only changed if the researcher wants that.
export async function importPaper(study: StudyId, paper: Paper, progress: (part: number) => void): Promise<Ref> {
  const { title, edition, sha256, name } = paper
  const made = async (k: Kept) => (await ask<Obj<Source>>(k)).ref
  const asked = unanswered().find(k => k.path === 'library/sources' && studyKey(studyOf(k)) === studyKey(study) && (k.body.file as Source['file']).sha256 === sha256)
  if (asked) return made(asked)
  await upload(study, paper, progress)
  const { sources, unread } = await api<{ sources: Sourced[]; unread?: Unread[] }>('library/sources?' + about(study))
  const there = sources.find(s => s.content.file.sha256 === sha256)
  if (there && there.content.title === title && there.content.edition === edition) return there.ref
  if (there && (paper.answer !== 'renew' || paper.there?.ref.version !== there.ref.version)) {
    throw new Undecided('库里已经有这个文件，写的题名或版本不一样', { there })
  }
  if (!there && unread?.length && paper.answer !== 'new') {
    throw new Undecided('有 ' + unread.length + ' 篇文献读不到，不知道这个文件是不是已经在里面', { unread: unread.length })
  }
  const { schema: _, extraction: __, ...old } = (there?.content ?? { authors: [], year: null, venue: '', doi: '', file: { sha256, kind: paper.kind! },
    data_id: '', relations: [], allow_full_egress: false }) as Record<string, unknown>
  const base = there?.ref.version ?? 0
  const id = await named('source', study.id, String(study.synthetic), title, edition, sha256, ...there ? [there.ref.id, String(base)] : [])
  return made({ id, method: 'POST', path: 'library/sources', flat: true, names: [name], body: { study, id: there?.ref.id ?? '', base_version: base, ...old, title, edition } })
}
