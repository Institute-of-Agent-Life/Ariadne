import { readFileSync } from 'node:fs'
import { expect, test } from 'vitest'
import type { ProposalState, SweepState } from '../src/branch'
import { sweepGrants } from '../src/renderer/sweepRecovery'
import { checking, choose, fail, missing, receive, verify, unselected, canExecute } from '../src/renderer/sweepGrant'

function fixture<T>(role: string): T {
  return JSON.parse(readFileSync('test/fixtures/p03/' + role + '.json', 'utf8'))
}
const before = fixture<SweepState>('before')
const after = fixture<SweepState>('after')
const run = before.sweep.base.run
const grants = (role: string) => sweepGrants(fixture<{proposals: ProposalState[]}>(role).proposals)
const unused = grants('proposals_dual_unused')
const a = unused.find(g => g.id === after.summary!.authorization)!
const b = unused.find(g => g.id !== a.id)!

test('缺失时回执只补回原摘要，其他授权不能清除错误或解锁执行', () => {
  const failed = fail(choose(unselected,a),'列表暂不可读')
  const lost = missing(failed)
  const completed = receive(lost,after.sweep,a.id,after.summary!)
  expect(completed.phase).toBe('missing')
  expect(completed.summary).toBe(after.summary)
  expect(completed.errors).toEqual(['列表暂不可读','缺少扫描授权 · ' + a.id])
  expect(choose(completed,b)).toBe(completed)
  expect(canExecute(completed)).toBe(false)
  const restored = verify(checking(completed),run,after,grants('proposals_dual_ready'))
  expect(restored.phase).toBe('verified')
  expect(restored.target?.id).toBe(a.id)
  expect(restored.errors).toEqual([])
  expect(canExecute(restored)).toBe(false)
})

test('选定和逐键核验分开，读失败与错配回执都不能赋予执行资格', () => {
  const chosen = choose(unselected,b)
  expect(chosen.target?.id).toBe(b.id)
  expect(canExecute(chosen)).toBe(false)
  const failed = fail(chosen,'读取失败')
  expect(choose(failed,a)).toBe(failed)
  expect(canExecute(failed)).toBe(false)
  expect(() => receive(failed,after.sweep,a.id,after.summary!)).toThrow('摘要与扫描授权不符')
  const ready = verify(checking(failed),run,before,unused)
  expect(canExecute(ready)).toBe(true)
  expect(canExecute(checking(ready))).toBe(false)
})
