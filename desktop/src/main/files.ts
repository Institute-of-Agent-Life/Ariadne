import type { Named, Picked } from '../research'
import { chunkSize } from '../research'
import { createHash, randomUUID } from 'node:crypto'
import { createReadStream } from 'node:fs'
import { open, readdir } from 'node:fs/promises'
import { basename, extname, join } from 'node:path'

export type Kind = 'data' | 'folder' | 'papers'
const kinds: Record<string, string> = { '.pdf': 'pdf', '.html': 'html', '.htm': 'html', '.txt': 'text', '.md': 'text' }
export const readable = Object.keys(kinds).map(e => e.slice(1))
const most = 10_000

async function described(path: string, name: string): Promise<Named> {
  const sum = createHash('sha256')
  let bytes = 0
  for await (const part of createReadStream(path)) {
    sum.update(part as Buffer)
    bytes += (part as Buffer).length
  }
  return { name, bytes, sha256: sum.digest('hex') }
}

// Only files that lie in the folder itself count. A link could lead anywhere.
async function walk(root: string) {
  const files: string[] = [], skipped: string[] = []
  const rest = ['']
  for (let dir = rest.pop(); dir !== undefined; dir = rest.pop()) {
    let list
    try { list = await readdir(join(root, dir), { withFileTypes: true }) } catch {
      skipped.push((dir || '所选目录') + ' · 读不到')
      continue
    }
    for (const entry of list.sort((a, b) => a.name < b.name ? -1 : 1)) {
      const name = dir ? dir + '/' + entry.name : entry.name
      if (entry.name.startsWith('.')) continue
      if (entry.name.toLowerCase() === 'secrets') skipped.push(name + ' · 不读这个目录')
      else if (entry.isDirectory()) rest.push(name)
      else if (entry.isFile()) files.push(name)
      else skipped.push(name + ' · 是链接或特殊文件')
    }
    if (files.length > most) throw Error('这个目录超过 ' + most + ' 个文件，请选小一点的目录')
  }
  return { files: files.sort(), skipped }
}

// picking opens a dialog of the system and reads what the researcher chose. The
// places stay in this process.
export function picking(choose: (kind: Kind) => Promise<string[]>, send: (path: string, body: unknown) => Promise<unknown>) {
  const papers = new Map<string, { path: string; bytes: number }>()
  async function read(list: { path: string; name: string }[], skipped: string[]) {
    const files: (Named & { path: string })[] = []
    for (const { path, name } of list) {
      try { files.push({ ...await described(path, name), path }) } catch { skipped.push(name + ' · 读不到') }
    }
    return files
  }
  // One name can stand for one file only, and nobody but the researcher knows which.
  function apart(files: Named[], skipped: string[]) {
    const clash = new Set(files.filter(f => files.some(g => g.name === f.name && g.sha256 !== f.sha256)).map(f => f.name))
    for (const name of clash) skipped.push(name + ' · 有同名但内容不同的文件，请分开选')
    return files.filter((f, i) => !clash.has(f.name) && files.findIndex(g => g.name === f.name) === i)
  }
  return {
    async pick(kind: string): Promise<Picked> {
      if (kind !== 'data' && kind !== 'folder' && kind !== 'papers') throw Error('选取方式无效')
      const chosen = await choose(kind)
      if (kind === 'folder') {
        if (!chosen.length) return { files: [], skipped: [] }
        if (basename(chosen[0]).toLowerCase() === 'secrets') return { files: [], skipped: ['secrets · 不读这个目录'] }
        const found = await walk(chosen[0])
        const files = await read(found.files.map(name => ({ path: join(chosen[0], name), name })), found.skipped)
        return { files: files.map(({ path: _, ...f }) => f), skipped: found.skipped }
      }
      const skipped: string[] = []
      const files = await read(chosen.map(path => ({ path, name: basename(path) })), skipped)
      if (kind === 'data') return { files: apart(files.map(({ path: _, ...f }) => f), skipped), skipped }
      const first = new Map<string, string>() // by digest, which is what an article goes by
      return { skipped, files: files.flatMap(({ path, ...f }) => {
        const type = kinds[extname(path).toLowerCase()]
        if (!type) {
          skipped.push(f.name + ' · 只能读 PDF、HTML 和纯文本')
          return []
        }
        if (first.has(f.sha256)) {
          skipped.push(f.name + ' · 和 ' + first.get(f.sha256) + ' 内容相同，只留一份')
          return []
        }
        first.set(f.sha256, f.name)
        const handle = randomUUID()
        papers.set(handle, { path, bytes: f.bytes })
        return [{ ...f, kind: type, handle }]
      }) }
    },
    // A file that got shorter or longer since it was chosen is not sent at all. The
    // core checks the whole against the digest from then, so other changes are
    // refused at the end.
    async chunk(handle: string, given: unknown) {
      const { upload_id: id, index } = (given ?? {}) as { upload_id?: unknown; index?: unknown }
      const paper = papers.get(handle)
      if (!paper) throw Error('请重新选择这个文件')
      if (typeof id !== 'string' || !/^upload-[a-f0-9]{32}$/.test(id) || !Number.isSafeInteger(index) || (index as number) < 0) throw Error('上传内容无效')
      const from = (index as number) * chunkSize, size = Math.min(chunkSize, paper.bytes - from)
      if (size <= 0) throw Error('上传内容无效')
      const data = Buffer.alloc(size)
      let length = 0, now
      try {
        const file = await open(paper.path)
        try {
          for (let got = -1; got && length < size; length += got) got = (await file.read(data, length, size - length, from + length)).bytesRead
          now = (await file.stat()).size
        } finally { await file.close() }
      } catch { throw Error('文件读不到了，请重新选择') }
      if (length !== size || now !== paper.bytes) throw Error('文件和选择时不一样长，请重新选择')
      return send('/v1/library/uploads/' + id + '/chunks', { index, data: data.toString('base64') })
    }
  }
}
