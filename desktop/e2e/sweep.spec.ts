import { spawn } from 'node:child_process'
import { randomUUID } from 'node:crypto'
import { once } from 'node:events'
import { join } from 'node:path'
import { createInterface } from 'node:readline'
import { expect } from '@playwright/test'
import type { Authorization, Sweep } from '../src/branch'
import { test, dirs, note, type Study } from './branches'

// The UI intentionally stops offering a second grant. Only this fresh synthetic
// workspace gets the two initial grants, while the Electron app is closed.
async function seedPair(d:Study, sweep:Sweep) {
  expect(sweep.base.run).toBe(d.ids.base)
  expect(sweep.expected).toHaveLength(48)
  expect(await d.posts('authorizations')).toBe(0)
  await d.app!.close()
  d.app = undefined
  const core = spawn(d.bin,['serve','-runs',d.runs,'-workspace',d.workspace])
  const exit = once(core,'close')
  const lines = createInterface({input:core.stdout})
  try {
    const [line] = await once(lines,'line')
    const {url,token} = JSON.parse(line)
    if (!/^http:\/\/127\.0\.0\.1:\d+$/.test(url)) throw Error('核心未绑定本机回环地址')
    const items = [{sweep:sweep.id,sweep_sha256:sweep.sweep_sha256}]
    const ids:string[] = []
    for (let i=0;i<2;i++) {
      const response = await fetch(url+'/v1/authorizations',{
        method:'POST',redirect:'error',signal:AbortSignal.timeout(15_000),
        headers:{Authorization:'Bearer '+token,'Content-Type':'application/json'},
        body:JSON.stringify({items,request_id:randomUUID().replaceAll('-',''),note,confirm:'我授权运行这些提案'})
      })
      expect(response.status).toBe(200)
      const grant = await response.json() as Authorization
      expect(grant).toMatchObject({by:'desktop',note,items,limit:1})
      ids.push(grant.id)
    }
    expect(ids[0]).not.toBe(ids[1])
    expect(d.authorizations().map(a => a.id).sort()).toEqual([...ids].sort())
    return ids
  } finally {
    lines.close()
    core.stdin.end()
    const stop = setTimeout(() => core.kill('SIGTERM'),5000)
    try { expect((await exit)[0]).toBe(0) } finally { clearTimeout(stop) }
  }
}

test('T01 扫描双授权：同一挂载内完成 A、B 后往返选择，只有两次执行',async ({study:d}) => {
  test.setTimeout(360_000)
  await d.open(d.ids.base)
  const sweep = await d.createSweep()
  const [a,b] = await seedPair(d,sweep)
  await d.launch()
  await d.open(d.ids.base)
  const select = d.page.getByLabel('已授权扫描')
  await expect(select.locator('option')).toHaveCount(2)
  const generated = d.page.locator('article[data-testid^="generated-"]')
  await expect(generated).toHaveCount(48)
  const cards = await generated.allTextContents()
  for (const e of sweep.entries) {
    const matches = cards.filter(card => card.includes(e.proposal))
    expect(matches).toHaveLength(1)
    for (const id of [a,b]) {
      expect(matches[0]).toContain('授权 '+id+' · desktop '+sweep.id+' · 预览 v1 · 已用 0 / 1')
    }
  }
  const target = 'sweeps/'+sweep.id+'/runs'
  const summary = d.id('sweep-summary')
  const button = d.id('sweep-run')
  async function choose(id:string) {
    await select.selectOption(id)
    await expect(d.id('branch-reload')).toBeEnabled({timeout:30_000})
    await expect(select).toHaveValue(id)
  }
  expect(await d.posts(target)).toBe(0)
  for (const [i,id] of [a,b].entries()) {
    await choose(id)
    await expect(summary).toContainText('0 / 48')
    await expect(button).toBeEnabled()
    await d.shot('before-'+i,select)
    await button.click()
    await expect(summary).toContainText('48 / 48 · complete',{timeout:180_000})
    await expect(summary).toContainText('摘要 v'+(i+1))
    await expect(button).toBeDisabled()
    expect(dirs(join(d.workspace,'authorizations',id,'uses','0')).sort()).toEqual(sweep.expected.map(k => k+'.json').sort())
    expect(await d.posts(target)).toBe(i+1)
    await d.shot('done-'+i,summary.locator('h3'))
  }
  for (const [i,id] of [a,b,a,b].entries()) {
    await choose(id)
    await expect(summary).toContainText('48 / 48')
    await expect(button).toBeDisabled()
    if (id === a) await expect(summary).not.toContainText('摘要 v2')
    else await expect(summary).toContainText('摘要 v2')
    if (i<2) await d.shot('return-'+i,select)
  }
  expect(await d.posts(target)).toBe(2)
  expect(await d.posts('authorizations')).toBe(0)
  expect(d.authorizations()).toHaveLength(2)
})
