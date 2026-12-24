import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, test as base, type ElectronApplication, type Locator, type Page, type TestInfo } from '@playwright/test'
import type { Obj, StudyId } from '../src/research'
import { launch, visible } from './desktop'

// A window on a workspace of its own, with a real core behind it.
export class Lab {
  app!: ElectronApplication
  page!: Page
  readonly runs: string
  readonly workspace: string
  constructor(readonly root: string, readonly info: TestInfo) {
    this.runs = join(root, 'runs')
    this.workspace = join(root, 'workspace')
    mkdirSync(this.runs)
    mkdirSync(this.workspace)
  }
  async launch() {
    this.app = await launch(['--user-data-dir=' + join(this.root, 'profile'),
      '--ARIADNE_RUNS=' + this.runs, '--ARIADNE_WORKSPACE=' + this.workspace])
    this.page = await this.app.firstWindow()
    this.page.setDefaultTimeout(15_000)
  }
  async close() { await this.app?.close() }
  async reopen() {
    await this.close()
    await this.launch()
  }
  id(name: string) { return this.page.getByTestId(name) }
  node(kind: string) { return this.page.locator('.spot[data-kind=' + kind + ']') }
  pick(kind: string, text: string) { return this.node(kind).filter({ hasText: text }).getByRole('button').first().click() }
  // The dialog of the system cannot be driven, so it answers as if these had
  // been chosen. Everything after it is real.
  async choose(...paths: string[]) {
    await this.app.evaluate(({ dialog }, filePaths) => { dialog.showOpenDialog = async () => ({ canceled: false, filePaths }) }, paths)
  }
  async get<T>(path: string) {
    const reply = await this.page.evaluate(path => window.ariadne.request('GET', '/v1/' + path), path)
    expect(reply, path).not.toHaveProperty('error')
    return reply as T
  }
  // What somebody else writes meanwhile, in another window of the same core.
  async post<T>(path: string, body: object) {
    const reply = await this.page.evaluate(([path, body]) => window.ariadne.request('POST', '/v1/' + path, body), [path, { request_id: 'other-' + ++this.others, ...body }] as const)
    expect(reply, path).not.toHaveProperty('error')
    return reply as Obj<T>
  }
  private others = 0
  async study(): Promise<StudyId> { return (await this.get<{ studies: { study: StudyId }[] }>('starts')).studies[0].study }
  async objects<T>(kind: string) {
    const s = await this.study()
    return (await this.get<{ objects: Obj<T>[] }>(kind + '?study=' + s.id + '&synthetic=' + s.synthetic)).objects
  }
  // begin writes the first sentence of a practice study.
  async begin(kind: string, text: string) {
    await this.id('start-kind-' + kind).click()
    await this.id('start-text').fill(text)
    await this.id('start-synthetic').check()
    await this.id('start-save').click()
    await expect(this.node('study')).toHaveCount(1)
  }
  async open(summary: string) { await this.page.locator('summary', { hasText: summary }).click() }
  async size(width: number, height: number) {
    await this.app.evaluate(({ BrowserWindow }, [w, h]) => BrowserWindow.getAllWindows()[0].setContentSize(w, h), [width, height])
    await visible(this.app)
    await expect.poll(() => this.page.evaluate(() => innerWidth)).toBe(width)
  }
  async shot(name: string, focus?: Locator) {
    for (const [width, height] of [[1440, 900], [1024, 700]]) {
      await this.size(width, height)
      await focus?.scrollIntoViewIfNeeded()
      const file = width + 'x' + height + '-' + name + '.png'
      await this.page.screenshot({ path: process.env.ARIADNE_SHOTS ? join(process.env.ARIADNE_SHOTS, file) : this.info.outputPath(file), animations: 'disabled' })
    }
  }
}

// Two scripted databases for synthetic studies. The answer to "lost" goes missing,
// and only the first can be asked what became of it.
function connect(workspace: string) {
  mkdirSync(join(workspace, 'library-scripts'))
  const hits = [['full', '合成文章甲'], ['abstract', '合成文章乙'], ['none', '合成文章丙']].map(([access, title], i) => ({ title, doi: '10.1/synthetic-' + (i + 1), access }))
  const found = { hits, usage: { requests: 1 }, provider_request_id: 'p-1' }
  for (const [id, lookup] of [['synthetic-one', true], ['synthetic-two', false]] as const) {
    writeFileSync(join(workspace, 'library-scripts', id + '.json'), JSON.stringify({ schema: 'ariadne.library-script/v1',
      about: { id, disciplines: ['psychology'], lookup, price: 3 }, answers: { 'reply speed': found, lost: found, nothing: { ...found, hits: [] } }, lose: ['lost'] }))
  }
}

export const test = base.extend<{ lab: Lab; databases: boolean }>({
  databases: [false, { option: true }],
  lab: async ({ databases }, use, info) => {
    if (!process.env.ARIADNE_WORKSPACE) throw Error('缺少 ARIADNE_WORKSPACE')
    const root = mkdtempSync(join(process.env.ARIADNE_WORKSPACE, 'p10-'))
    const lab = new Lab(root, info)
    if (databases) connect(lab.workspace)
    try {
      await lab.launch()
      await use(lab)
    } finally {
      await lab.close()
      rmSync(root, { recursive: true, force: true })
    }
  }
})
