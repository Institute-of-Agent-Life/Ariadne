import { api, unwrap } from '../../api'
import { chunkSize, type Obj, type Picked, type Ref, type Source, type Sourced, type StudyId, type Unread } from '../../research'
import { about } from './writes'

export type Paper = Picked['files'][number] & { title: string; edition: string }
export const pick = (kind: 'data' | 'folder' | 'papers') => window.ariadne.request('PICK', kind).then(unwrap<Picked>)

// The id follows from what is sent. So the same file goes on where it stopped,
// also after the window was closed and the file was chosen again.
async function named(kind: string, ...parts: string[]) {
  const sum = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(JSON.stringify(parts)))
  return kind + '-' + [...new Uint8Array(sum).slice(0, 16)].map(b => b.toString(16).padStart(2, '0')).join('')
}

async function upload(study: StudyId, { name, bytes, sha256, handle }: Paper, progress: (part: number) => void) {
  const id = await named('upload', study.id, String(study.synthetic), name, sha256)
  const state = await api<{ upload_id: string; received: number[] }>('library/uploads', { request_id: id, study, name, size: bytes, sha256 })
  const all = Math.ceil(bytes / chunkSize), got = new Set(state.received)
  progress(got.size / all)
  for (let index = 0; index < all; index++) {
    if (got.has(index)) continue
    await window.ariadne.request('CHUNK', handle!, { upload_id: state.upload_id, index }).then(unwrap)
    progress(got.add(index).size / all)
  }
  await api('library/uploads/' + state.upload_id + '/finish', {})
}

// importPaper brings one file into the library of a study and returns what the
// core calls it. A file that is there already is not added a second time. sure says
// that the researcher knows it is none of those that cannot be read.
export async function importPaper(study: StudyId, paper: Paper, progress: (part: number) => void, sure = false): Promise<Ref> {
  await upload(study, paper, progress)
  const { sources, unread } = await api<{ sources: Sourced[]; unread?: Unread[] }>('library/sources?' + about(study))
  const there = sources.find(s => s.content.file.sha256 === paper.sha256)
  if (there) return there.ref
  if (unread?.length && !sure) throw Error('有 ' + unread.length + ' 篇文献读不到，不知道这个文件是不是已经在里面')
  const { title, edition, sha256 } = paper
  const file = { sha256, kind: paper.kind! }
  const made = await api<Obj<Source>>('library/sources', { request_id: await named('source', study.id, String(study.synthetic), title, edition, sha256), study,
    id: '', base_version: 0, title, authors: [], year: null, venue: '', doi: '', edition, file, data_id: '', relations: [], allow_full_egress: false })
  return made.ref
}
