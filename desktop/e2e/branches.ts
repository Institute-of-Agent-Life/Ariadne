import { execFileSync } from 'node:child_process'
import { cpSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync } from 'node:fs'
import { basename, join, resolve } from 'node:path'
import { _electron, expect, test as base, type ElectronApplication, type Locator, type Page, type TestInfo } from '@playwright/test'
import type { Authorization, Scope, Sweep } from '../src/branch'
import { opened, quiet, visible } from './desktop'

export const note = '合成端到端，非研究者授權'
export const focus = '08-2025-05'
export const months = ['03','04','05','06'].map(m => '08-2025-' + m)
export const text = '没问我就把内容改了，想要自己选。'
export const json = <T>(file: string): T => JSON.parse(readFileSync(file, 'utf8'))
export const dirs = (path: string) => readdirSync(path).filter(name => !name.startsWith('.'))

// What the window calls the scopes of a proposal.
const scopes = { record:'选中记录',group:'本组',class:'同类',batch:'整批',product:'整款产品',definition:'定义',cell:'两项组合' }

export class Study {
  app?: ElectronApplication
  page!: Page
  readonly ids: Record<string,string> = {}
  readonly runs: string
  readonly workspace: string
  readonly bin: string
  constructor(readonly root: string, readonly info: TestInfo) {
    this.runs = join(root,'runs')
    this.workspace = join(root,'workspace')
    mkdirSync(this.runs)
    mkdirSync(this.workspace)
    this.bin = process.env.ARIADNE_BIN!
    if (!this.bin) throw Error('缺少 ARIADNE_BIN')
    execFileSync('/usr/bin/python3',['--version'])
    execFileSync('Rscript',['--version'])
    const source = info.outputPath('samples')
    cpSync(resolve('../examples/p02-three-maps'),source,{
      recursive:true, filter:path => !basename(path).startsWith('._')
    })
    for (const [study,branch] of [['t01','base'],['t01','interaction'],['v86','merge']]) {
      const message = execFileSync(this.bin,['baseline','run','-manifest',join(source,study,branch+'.manifest.json'),
        '-runs',this.runs],{encoding:'utf8',timeout:90_000})
      const match = /^run (\S+) sha256 [a-f0-9]{64}$/.exec(message.trim())
      if (!match) throw Error(branch+' · '+message)
      this.ids[branch] = match[1]
    }
  }
  async launch(path = process.env.PATH!) {
    this.app = await _electron.launch({env:{...process.env,PATH:path} as Record<string,string>,args:[...quiet, '--user-data-dir='+join(this.root,'profile'),
      '--ARIADNE_RUNS='+this.runs,'--ARIADNE_WORKSPACE='+this.workspace]})
    this.page = await opened(this.app)
    this.page.setDefaultTimeout(15_000)
    // Observe only method and path. No request hooks or changes to fetch/IPC.
    await this.app.evaluate(() => {
      const paths: string[] = []
      Object.assign(globalThis,{ paths })
      process.getBuiltinModule('node:diagnostics_channel').subscribe('undici:request:create',
        (event: unknown) => {
          const {method,path} = (event as {request:{method:string;path:string}}).request
          if (method === 'POST') paths.push(path)
        })
    })
    await expect(this.id('coef-'+this.ids.base)).toBeVisible()
  }
  async posts(path: string) {
    return this.app!.evaluate((_, target) =>
      (globalThis as typeof globalThis & {paths:string[]}).paths.filter(p => p === target).length,'/v1/'+path)
  }
  id(name: string) { return this.page.getByTestId(name) }
  row(run: string) { return this.id('contrast-row-'+run) }
  async shot(name: string, target: Locator) {
    await visible(this.app!)
    await target.evaluate(node => node.scrollIntoView({block:'center',behavior:'instant'}))
    await this.page.screenshot({path:this.info.outputPath(name+'.png'),animations:'disabled'})
  }
  async open(run: string, term = 'x') {
    const button = this.id('coef-'+run)
    await expect(button).toContainText('('+term+')')
    await button.click()
    await expect(this.id('ctx-run')).toHaveAttribute('title',run)
    await expect(this.id('ctx-object')).toHaveText('系数 · '+term)
  }
  async select(run: string) {
    await this.open(run,run === this.ids.interaction ? 'x:nc' : 'x')
    await this.id('unit-cell-'+focus).click()
    for (const key of ['c00638','c00650']) {
      await this.id('unit-member-'+key).click()
      const original = this.id('record-text-'+key)
      await expect(original).toHaveText(text)
      expect(await original.evaluate(node => {
        const range = document.createRange()
        range.selectNodeContents(node)
        const sel = window.getSelection()!
        sel.removeAllRanges()
        sel.addRange(range)
        return sel.toString()
      })).toBe(text)
      await this.id('selection-add').click()
    }
    await this.id('selection-note').fill('同文是否来自不同事件？')
    await this.id('selection-save').click()
    await expect(this.id('selection-back')).toBeEnabled()
    await expect(this.id('lever-list')).toBeAttached()
  }
  async propose(scope:Scope|'cell', name:string, values:string[] = []) {
    if (scope !== 'cell') {
      await this.id('proposal-scope-'+scope).click()
      if (scope === 'batch' || scope === 'definition') await this.id('lever-value').selectOption(values[0])
      else for (const k of values) await this.id('lever-key-'+k).check()
    }
    for (const [k,v] of Object.entries({label:name,purpose:'核对'+name,by:'synthetic-test（非研究者）',reason:'比较'+name+'对入样和计数的影响'})) {
      await this.id('proposal-'+k).fill(v)
    }
    await this.id(scope === 'cell' ? 'proposal-combine' : 'proposal-new').click()
    const card = this.page.locator('article[data-testid^="proposal-prop-"]').filter({
      has:this.page.locator('label').filter({hasText:name+' · '+scopes[scope]})
    })
    await expect(card).toHaveCount(1)
    const id = (await card.getAttribute('data-testid'))!.slice('proposal-'.length)
    await this.id('preview-'+id).click()
    await expect(this.id('preview-panel')).toContainText(id)
    await expect(this.id('preview-panel')).toContainText(scope === 'cell' ? 'v1 · gap' : 'v1 · succeeded')
    return id
  }
  authorizations() {
    return dirs(join(this.workspace,'authorizations')).map(id =>
      json<Authorization>(join(this.workspace,'authorizations',id,'authorization.json')))
  }
  async authorize(ids:string[], screenshot?:string) {
    const count = await this.posts('authorizations')
    for (const id of ids) await this.id('check-'+id).check()
    await this.id('authorize').click()
    const dialog = this.id('authorization-dialog')
    await expect(dialog).toBeVisible()
    for (const id of ids) await expect(dialog).toContainText(id)
    await expect(dialog.locator('.group')).toHaveCount(ids[0].startsWith('sweep-') ? 48 : ids.length)
    await expect(dialog).toContainText('预览 v1')
    await dialog.getByLabel('授权备注').fill(note)
    expect(await this.posts('authorizations')).toBe(count)
    if (screenshot) await this.shot(screenshot,dialog.locator('h2'))
    await this.id('authorize-confirm').click()
    await expect(dialog).toHaveCount(0)
    await expect(this.id('branch-reload')).toBeEnabled()
    expect(await this.posts('authorizations')).toBe(count+1)
    const receipt = this.authorizations().find(a => a.items.some(i =>
      ('proposal' in i ? i.proposal : i.sweep) === ids[0]))!
    expect(receipt).toMatchObject({by:'desktop',note,limit:1})
    expect(receipt.items.map(i => 'proposal' in i ? i.proposal : i.sweep).sort()).toEqual([...ids].sort())
    console.log('授权',ids[0],receipt.id,receipt.by,receipt.note)
    return receipt.id
  }
  async run(id:string, gap=false) {
    await this.id('run-'+id).click()
    const card = this.id('proposal-'+id)
    const line = card.locator('.group p').filter({hasText:gap ? ' failed ' : ' succeeded '})
    await expect(line).toHaveCount(1,{timeout:30_000})
    const run = (await line.textContent())!.split(' ')[0]
    await expect(this.id('against-'+run)).toBeAttached()
    return run
  }
  async adopt(id:string, run:string, scope:'record'|'group') {
    await this.id('adoption-run-'+id).selectOption(run)
    await this.id('adopt-'+id).click()
    const checks = this.id('adoption-checks').locator('article').filter({hasText:id})
    for (const value of [run,'adopted · '+scope,'全局规则未变 · pass','范围外未放开 · pass','新批次未放开 · pass']) {
      await expect(checks).toContainText(value)
    }
    return checks
  }
  async contrast(ids:string[], unit=focus, key='c00650', grid:string[] = []) {
    const existing = this.page.locator('[data-testid^="against-"]:checked')
    const checked = await existing.evaluateAll(nodes => nodes.map(node => node.getAttribute('data-testid')!))
    for (const input of checked) if (!ids.includes(input.slice(8))) await this.id(input).uncheck()
    for (const run of ids) await this.id('against-'+run).check()
    await this.id('contrast-focus').fill(unit)
    await this.id('contrast-trace').fill(key)
    await this.id('contrast-grid').fill(grid.join(','))
    await this.id('contrast-submit').click()
    await expect(this.id('contrast-submit')).toBeEnabled({timeout:60_000})
    await expect(this.id('contrast-table').locator('[data-testid^="contrast-row-"]')).toHaveCount(ids.length+1)
    await expect(this.id('contrast-table')).toContainText('不是用戶行為的因果效應')
  }
  async createSweep() {
    await this.id('sweep-new').click()
    const scan = this.page.locator('article[data-testid^="sweep-sweep-"]')
    await expect(scan).toContainText('预期 48 个键',{timeout:90_000})
    const id = (await scan.getAttribute('data-testid'))!.slice(6)
    const sweep = json<Sweep>(join(this.workspace,'sweeps',id,'sweep.json'))
    expect(sweep.expected).toHaveLength(48)
    expect(new Set(sweep.expected).size).toBe(48)
    expect(sweep.base.run).toBe(this.ids.base)
    await expect(this.id('sweep-run')).toBeDisabled()
    await expect(this.id('sweep-summary')).toContainText('0 / 48')
    expect(await this.posts('sweeps/'+id+'/runs')).toBe(0)
    return sweep
  }
}

export const test = base.extend<{study:Study}>({
  study:async ({}, use, info) => {
    const root = mkdtempSync(join(process.env.ARIADNE_WORKSPACE!,'p03-'))
    let study:Study|undefined
    try {
      study = new Study(root,info)
      await study.launch()
      await use(study)
    } finally {
      await study?.app?.close()
      rmSync(root,{recursive:true,force:true})
    }
  }
})
