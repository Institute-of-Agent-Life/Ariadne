import { createHash } from 'node:crypto'
import { mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { afterEach, beforeEach, expect, onTestFinished, test, vi } from 'vitest'
import { picking } from '../src/main/files'
import { chunkSize } from '../src/research'

let root: string
let chosen: string[]
const send = vi.fn(async (_path: string, _body: unknown) => ({}))
const files = picking(async () => chosen, send)
const sha = (data: string | Buffer) => createHash('sha256').update(data).digest('hex')
beforeEach(() => {
  root = mkdtempSync(join(tmpdir(), 'ariadne-files-'))
  send.mockClear()
})
afterEach(() => rmSync(root, { recursive: true }))
const id = 'upload-' + 'a'.repeat(32)

test('目录只登记名称、大小和摘要，不读隐藏项和 secrets，不跟着链接走', async () => {
  const outside = mkdtempSync(join(tmpdir(), 'ariadne-outside-'))
  onTestFinished(() => rmSync(outside, { recursive: true }))
  writeFileSync(join(outside, 'far.csv'), 'x')
  for (const dir of ['sub', 'secrets', '.git']) {
    mkdirSync(join(root, dir))
    writeFileSync(join(root, dir, 'in.csv'), dir)
  }
  writeFileSync(join(root, 'a.csv'), 'a,b')
  writeFileSync(join(root, '.env'), 'k')
  symlinkSync(join(outside, 'far.csv'), join(root, 'link.csv'))
  symlinkSync(outside, join(root, 'linked'))
  chosen = [root]
  const got = await files.pick('folder')
  expect(got.files).toEqual([{ name: 'a.csv', bytes: 3, sha256: sha('a,b') }, { name: 'sub/in.csv', bytes: 3, sha256: sha('sub') }])
  expect(got.skipped).toEqual(['link.csv · 是链接或特殊文件', 'linked · 是链接或特殊文件', 'secrets · 不读这个目录'])
  expect(JSON.stringify(got)).not.toContain(root)
  chosen = [join(root, 'secrets')]
  expect(await files.pick('folder')).toEqual({ files: [], skipped: ['secrets · 不读这个目录'] })
})

test('页面拿不到文献的路径，只能按编号送出选过的文件，一次一块', async () => {
  const data = Buffer.alloc(chunkSize + 5, 'z')
  chosen = [join(root, 'paper.PDF'), join(root, 'note.docx')]
  writeFileSync(chosen[0], data)
  writeFileSync(chosen[1], 'n')
  const got = await files.pick('papers')
  expect(got.skipped).toEqual(['note.docx · 只能读 PDF、HTML 和纯文本'])
  expect(got.files).toEqual([{ name: 'paper.PDF', bytes: data.length, sha256: sha(data), kind: 'pdf', handle: expect.any(String) }])
  expect(JSON.stringify(got)).not.toContain(root)
  const { handle } = got.files[0]
  await files.chunk(handle!, { upload_id: id, index: 1 })
  expect(send).toHaveBeenCalledWith('/v1/library/uploads/' + id + '/chunks', { index: 1, data: Buffer.from('zzzzz').toString('base64') })
  await expect(files.chunk(handle!, { upload_id: id, index: 2 })).rejects.toThrow('无效')
  await expect(files.chunk(chosen[0], { upload_id: id, index: 0 })).rejects.toThrow('重新选择')
  await expect(files.chunk(handle!, { upload_id: '../x', index: 0 })).rejects.toThrow('无效')
  await expect(files.chunk(handle!, { upload_id: id, index: -1 })).rejects.toThrow('无效')
  expect(send).toHaveBeenCalledTimes(1)
})

test('一次选入的资料同名而内容不同时都不收，内容相同时只留一份', async () => {
  const paths = ['one', 'two', 'three'].map(dir => join(root, dir, 'a.csv'))
  paths.forEach((path, i) => {
    mkdirSync(join(path, '..'))
    writeFileSync(path, i === 1 ? 'B' : 'A')
  })
  writeFileSync(join(root, 'b.csv'), 'b')
  const other = { name: 'b.csv', bytes: 1, sha256: sha('b') }, clash = ['a.csv · 有同名但内容不同的文件，请分开选']
  for (const [order, files_, skipped] of [[[0, 1], [other], clash], [[1, 0], [other], clash], [[0, 2, 1], [other], clash], [[0, 2], [{ name: 'a.csv', bytes: 1, sha256: sha('A') }, other], []]] as const) {
    chosen = [...order.map(i => paths[i]), join(root, 'b.csv')]
    expect(await files.pick('data'), order.join()).toEqual({ files: files_, skipped })
  }
})

test('一次选入的文献内容相同时只留第一份，说明略过了哪一份', async () => {
  for (const name of ['a.pdf', 'b.pdf']) writeFileSync(join(root, name), 'same')
  writeFileSync(join(root, 'c.pdf'), 'other')
  chosen = ['b.pdf', 'a.pdf', 'c.pdf'].map(name => join(root, name))
  const got = await files.pick('papers')
  expect(got.files.map(f => f.name)).toEqual(['b.pdf', 'c.pdf'])
  expect(got.skipped).toEqual(['a.pdf · 和 b.pdf 内容相同，只留一份'])
})

test('选过之后变短或变长的文件一块也不送，恢复原样后可以接着送', async () => {
  const data = Buffer.alloc(chunkSize + 5, 'z')
  chosen = [join(root, 'a.pdf')]
  writeFileSync(chosen[0], data)
  const { handle } = (await files.pick('papers')).files[0]
  for (const other of [data.subarray(0, 5), data.subarray(0, chunkSize), Buffer.concat([data, data])]) {
    writeFileSync(chosen[0], other)
    for (const index of [0, 1]) await expect(files.chunk(handle!, { upload_id: id, index }), other.length + ' ' + index).rejects.toThrow('重新选择')
  }
  expect(send).not.toHaveBeenCalled()
  writeFileSync(chosen[0], data)
  for (const index of [0, 1]) await files.chunk(handle!, { upload_id: id, index })
  expect(send).toHaveBeenCalledTimes(2)
})

test('没有选就什么也不返回，不认识的方式不打开对话框', async () => {
  chosen = []
  expect(await files.pick('folder')).toEqual({ files: [], skipped: [] })
  expect(await files.pick('papers')).toEqual({ files: [], skipped: [] })
  await expect(files.pick('/etc')).rejects.toThrow('无效')
})
