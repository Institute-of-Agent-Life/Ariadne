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
  const papers = new Map<string, string>()
  async function read(list: { path: string; name: string }[], skipped: string[]) {
    const files: (Named & { path: string })[] = []
    for (const { path, name } of list) {
      try { files.push({ ...await described(path, name), path }) } catch { skipped.push(name + ' · 读不到') }
    }
    return files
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
      return { skipped, files: files.flatMap(({ path, ...f }) => {
        if (kind === 'data') return [f]
        const type = kinds[extname(path).toLowerCase()]
        if (!type) {
          skipped.push(f.name + ' · 只能读 PDF、HTML 和纯文本')
          return []
        }
        const handle = randomUUID()
        papers.set(handle, path)
        return [{ ...f, kind: type, handle }]
      }) }
    },
    // The core checks the whole against the digest that was taken when the file
    // was chosen, so a file that changed since is refused at the end.
    async chunk(handle: string, given: unknown) {
      const { upload_id: id, index } = (given ?? {}) as { upload_id?: unknown; index?: unknown }
      const path = papers.get(handle)
      if (!path) throw Error('请重新选择这个文件')
      if (typeof id !== 'string' || !/^upload-[a-f0-9]{32}$/.test(id) || !Number.isSafeInteger(index) || (index as number) < 0) throw Error('上传内容无效')
      const data = Buffer.alloc(chunkSize)
      let length = 0
      try {
        const file = await open(path)
        try {
          for (let got = -1; got && length < chunkSize; length += got) {
            got = (await file.read(data, length, chunkSize - length, (index as number) * chunkSize + length)).bytesRead
          }
        } finally { await file.close() }
      } catch { throw Error('文件读不到了，请重新选择') }
      if (!length) throw Error('文件比选择时短，请重新选择')
      return send('/v1/library/uploads/' + id + '/chunks', { index, data: data.subarray(0, length).toString('base64') })
    }
  }
}
