import { studyKey, unwrap } from '../../api'
import { chunkSize, type Obj, type Picked, type Ref, type Source, type Sourced, type StudyId, type Unread, type Verified } from '../../research'
import { unanswered, type Kept } from '../desk/requests'
import { noteKey } from '../treeGraph'
import { belongs, brings, request, studyOf, unborn, type Paper, type Place } from './asking'
import { heldAs } from './held'
import { reading } from './useResearch'
import { about } from './writes'

export const pick = (kind: 'data' | 'folder' | 'papers') => window.ariadne.request('PICK', kind).then(unwrap<Picked>)
// The handles of the files that were chosen in this window. They are never stored.
export const handleOf = (sha256: string) => heldAs<Record<string, string>>('handles')?.[sha256]
export const importing = (study: StudyId, form: string): Place => ({ path: 'library/sources', study, use: 'import', target: noteKey(study, 'papers'), form })

// What the library of a study says about a file that is about to come in: the articles
// that have this very file under another title or edition, and what could not be read to
// compare. The researcher answers for exactly that: of names the study, the file, every
// reference that was on screen, and the title and edition that were typed.
export interface Question { study: StudyId; sha256: string; there: Verified<Sourced>[]; unread: Unread[]; answer?: Answer }
interface Answer { how: 'keep' | 'renew' | 'new'; ref?: Ref; of: string }
export type Named = Pick<Paper, 'title' | 'edition'>
export const basis = (q: Question, { title, edition }: Named) =>
  JSON.stringify([studyKey(q.study), q.sha256, q.there.map(s => s.ref), q.unread.map(u => [u.id, u.code]), title, edition])
export class Undecided extends Error {
  constructor(message: string, readonly question: Question) { super(message) }
}

// The id follows from what is sent. So the same file goes on where it stopped,
// also after the window was closed and the file was chosen again.
async function named(kind: string, ...parts: string[]) {
  const sum = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(JSON.stringify(parts)))
  return kind + '-' + [...new Uint8Array(sum).slice(0, 16)].map(b => b.toString(16).padStart(2, '0')).join('')
}

type Step = Omit<Kept, 'names' | 'place' | 'method'>
async function upload(study: StudyId, { name, bytes, sha256 }: Paper, ask: <T>(step: Step) => Promise<T>, progress: (part: number) => void) {
  const all = Math.ceil(bytes / chunkSize)
  const size = (index: number) => Math.min(chunkSize, bytes - index * chunkSize)
  // One whose parts cannot be those of this file never gets whole. It is left
  // behind for another.
  for (let round = 0; round < 10; round++) {
    const id = await named('upload', study.id, String(study.synthetic), name, sha256, ...round ? [String(round)] : [])
    const state = await ask<{ upload_id: string; received: number[]; bytes: number }>({ id, path: 'library/uploads', flat: true, body: { study, name, size: bytes, sha256 } })
    const got = new Set(state.received)
    if (state.received.some(i => i >= all) || state.received.reduce((sum, i) => sum + size(i), 0) !== state.bytes) continue
    progress(got.size / all)
    for (let index = 0; index < all; index++) {
      if (got.has(index)) continue
      const handle = handleOf(sha256)
      if (!handle) throw Error('要接着传，请重新选择这个文件')
      await window.ariadne.request('CHUNK', handle, { upload_id: state.upload_id, index }).then(unwrap).catch((e: Error) => {
        throw Error(e.message + '。已收到的部分会保留，再按一次会接着传')
      })
      progress(got.add(index).size / all)
    }
    await ask({ id: await named('finish', state.upload_id), path: 'library/uploads/' + state.upload_id + '/finish', bare: true, body: { study } })
    return
  }
  throw Error('之前收到的部分都和这个文件对不上')
}

// importPaper brings one file into the library of a study and returns what the
// core calls it. A file that is there already is not added a second time, and what
// the library says about it is only changed if the researcher wants that. Nobody is asked
// about the very same article. Once somebody was, only an answer that still holds goes on.
export async function importPaper(study: StudyId, form: string, paper: Paper, answer: Answer | undefined, progress: (part: number) => void): Promise<Ref> {
  const { title, edition, sha256, name, kind } = paper, at = importing(study, form)
  const ask = <T,>(step: Step) => request<T>({ ...step, method: 'POST', names: [name], place: { use: at.use, target: at.target, form } })
  const asked = unanswered().find(k => brings(k) && k.path === 'library/sources' && studyKey(studyOf(k)) === studyKey(study) && (k.body.file as Source['file']).sha256 === sha256)
  if (asked && !belongs(asked, at)) throw Error('这个文件在别处的导入还没有答复，请先在待答清单里问清楚')
  if (asked) return (await request<Obj<Source>>(asked)).ref
  await upload(study, paper, ask, progress)
  const { good, unread } = await reading<Sourced>('library/sources?' + about(study), 'sources', 'sources')
  const there = good.filter(s => s.content.file.sha256 === sha256), question: Question = { study, sha256, there, unread }
  const agreed = answer?.of === basis(question, paper) ? answer : undefined
  const same = there.find(s => s.content.title === title && s.content.edition === edition)
  if (same && !answer && !paper.asked) return same.ref
  if (!agreed && there.length) throw new Undecided(same ? '库里已经有这个文件，请重新决定' : '库里已经有这个文件，写的题名或版本不一样', question)
  if (!agreed && unread.length) throw new Undecided('有 ' + unread.length + ' 篇文献读不到，不知道这个文件是不是已经在里面', question)
  if (!agreed && (answer || paper.asked)) throw new Undecided('库里的情况和问你的时候不一样，请重新决定', question)
  const old = agreed && there.find(s => s.ref.id === agreed.ref?.id)
  if (old && agreed.how === 'keep') return old.ref
  const { schema: _, extraction: __, ...rest } = (old?.content ?? { authors: [], year: null, venue: '', doi: '', file: { sha256, kind },
    data_id: '', relations: [], allow_full_egress: false }) as Record<string, unknown>
  const base = old?.ref.version ?? unborn
  const id = await named('source', study.id, String(study.synthetic), title, edition, sha256, ...old ? [old.ref.id, String(base)] : [])
  return (await ask<Obj<Source>>({ id, path: 'library/sources', flat: true, body: { study, id: old?.ref.id ?? '', base_version: base, ...rest, title, edition } })).ref
}
