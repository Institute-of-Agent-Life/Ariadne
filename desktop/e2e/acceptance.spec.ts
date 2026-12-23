import { mkdirSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test } from '@playwright/test'
import { Acceptance, type Entry, type Path, type Plan } from './acceptance'

const scenes: Plan = {
  'A 第一个场景': { paths: ['direct'], steps: ['一', '二'] },
  'B 第二个场景': { paths: ['direct', 'yuki'], steps: ['三'] }
}
const folder = () => {
  const root = test.info().outputPath('records')
  mkdirSync(root, { recursive: true })
  return mkdtempSync(join(root, 'record-'))
}
const read = (dir: string, path: Path = 'direct') => JSON.parse(readFileSync(join(dir, path + '.json'), 'utf8')) as Entry

test('验收纪录先写未通过，每个场景的每一步都做过才通过', () => {
  const dir = folder()
  const a = new Acceptance(dir, 'A 第一个场景', scenes)
  expect(read(dir).synthetic).toMatchObject({ status: 'fail', evidence: ['场景未通过 · A 第一个场景'] })
  a.did('一')
  expect(() => a.pass()).toThrow('二')
  expect(() => a.did('三')).toThrow('没有这一步')
  expect(read(dir).synthetic.status).toBe('fail')
  a.did('二')
  a.pass()
  // One scene of two is not the path.
  expect(read(dir).synthetic.status).toBe('fail')
  expect(read(dir).synthetic.missing).toEqual(['B 第二个场景 · 没有完成 三'])
  const b = new Acceptance(dir, 'B 第二个场景', scenes)
  b.did('三')
  expect(read(dir, 'yuki').synthetic.status).toBe('fail')
  b.pass()
  for (const path of ['direct', 'yuki'] as const) expect(read(dir, path).synthetic).toMatchObject({ status: 'pass', missing: [] })
  // What fails after its last step, or starts once more, takes the path with it.
  b.fail()
  for (const path of ['direct', 'yuki'] as const) expect(read(dir, path).synthetic.status).toBe('fail')
  b.pass()
  new Acceptance(dir, 'A 第一个场景', scenes)
  expect(read(dir).synthetic.status).toBe('fail')
  expect(read(dir, 'yuki').synthetic.status).toBe('pass')
  expect(() => new Acceptance(dir, 'C 没有登记的场景', scenes)).toThrow('没有这个场景')
})

test('验收纪录不改动真实通道已有的结论', () => {
  for (const real of [{ status: 'pass', evidence: ['合成占位 一'] }, { status: 'fail', evidence: ['合成占位 二'], missing: ['合成占位 三'] }]) {
    const dir = folder()
    writeFileSync(join(dir, 'yuki.json'), JSON.stringify({ schema: 'ariadne.acceptance/v1', path: 'yuki',
      synthetic: { status: 'pass', evidence: ['旧结论'] }, real }))
    const b = new Acceptance(dir, 'B 第二个场景', scenes)
    expect(read(dir, 'yuki')).toMatchObject({ synthetic: { status: 'fail' } })
    b.did('三')
    b.pass()
    expect(read(dir, 'yuki').synthetic.status).toBe('pass')
    expect(read(dir, 'yuki').real).toEqual(real)
    expect(read(dir).real.status).toBe('pending')
  }
})

test('每次核对各有自己的文件，纪录写明文件名与摘要', () => {
  const dir = folder()
  const b = new Acceptance(dir, 'B 第二个场景', scenes)
  const names = [b.files('oracle.json', 'run.json'), b.files('oracle.json', 'run.json')]
  expect(new Set(names.flat()).size).toBe(4)
  writeFileSync(join(dir, names[0][0]), 'one')
  b.keep('核对 PASS', [names[0][0]])
  expect(read(dir, 'yuki').synthetic.evidence!.at(-1)).toBe('B · 核对 PASS · checks/B-1-oracle.json sha256 ' +
    '7692c3ad3540bb803c020b3aee66cd8887123234ea0c6e7143c0add73ff431ed')
})
