import { mkdirSync, mkdtempSync, rmSync } from 'node:fs'
import { join } from 'node:path'
import { _electron, expect, test as base, type ElectronApplication, type Page, type TestInfo } from '@playwright/test'
import type { Context, MapName } from '../src/api'
import { prepare } from './study'

type Study = ReturnType<typeof prepare>
type LocateRequest = { context: Context; to: MapName }

// Starts the app with a window that nobody at the computer notices. An error in its
// main process ends it, and thrown here it fails the test that is running, even one
// that is only closing the window.
export async function launch(args: string[], env?: Record<string, string>) {
  const app = await _electron.launch({ env, args: ['-r', join(import.meta.dirname, 'quiet.cjs'), '.', ...args] })
  let said = ''
  app.process().stderr?.on('data', part => { said += part })
  // Later, so that Playwright has noticed the end as well.
  app.process().once('exit', code => { if (code === 70) setImmediate(() => { throw Error('主进程出错\n' + said) }) })
  return app
}

// Nothing is painted while the window is minimized or hidden, and a picture
// would wait for it until the test runs out of time.
export const visible = (app: ElectronApplication) => app.evaluate(({ BrowserWindow }) => {
  for (const win of BrowserWindow.getAllWindows()) {
    if (win.isMinimized()) win.restore()
    win.showInactive()
  }
})

class Desktop {
  app?: ElectronApplication
  page!: Page
  constructor(readonly study: Study, readonly info: TestInfo, readonly profile: string) {}

  async launch() {
    const workspace = join(this.profile, 'workspace')
    mkdirSync(workspace, { recursive: true })
    this.app = await launch(['--user-data-dir=' + join(this.profile, 'user-data'),
      '--ARIADNE_RUNS=' + this.study.runs, '--ARIADNE_WORKSPACE=' + workspace])
    this.page = await this.app.firstWindow()
    // The context bar doesn't expose anchor. Observe only locate bodies, in
    // the main process, forwarding every request and response unchanged.
    await this.app.evaluate(() => {
      const locates: LocateRequest[] = []
      Object.assign(globalThis, { locates })
      const send = globalThis.fetch
      globalThis.fetch = (url, options) => {
        if (String(url).endsWith('/v1/locate')) locates.push(JSON.parse(String(options?.body)))
        return send(url, options)
      }
    })
    await expect(this.page.locator('[data-testid^="coef-"]')).toHaveCount(11)
  }

  async close() {
    await this.app?.close()
    this.app = undefined
  }

  id(name: string) { return this.page.getByTestId(name) }

  async request<T>(path: string, body?: unknown) {
    const reply = await this.page.evaluate(({ path, body }) =>
      window.ariadne.request(body === undefined ? 'GET' : 'POST', '/v1/' + path, body), { path, body })
    expect(reply, path).not.toHaveProperty('error')
    return reply as T
  }

  async shot(name: string, focus?: string) {
    await visible(this.app!)
    if (focus) await this.id(focus).scrollIntoViewIfNeeded()
    await this.page.screenshot({ path: this.info.outputPath(name + '.png'), animations: 'disabled' })
  }

  async context(branch: string, object: string) {
    const run = this.study.ids[branch]
    await expect(this.id('ctx-run')).toHaveAttribute('title', run)
    await expect(this.id('ctx-branch')).toHaveText('分支 ' + branch)
    await expect(this.id('ctx-study')).toHaveText('研究 t01')
    await expect(this.id('ctx-object')).toHaveText(object)
    await expect(this.id('ctx-sample')).toHaveText('样本 48')
    await expect(this.id('ctx-sample')).toHaveAttribute('title', sample.join('、'))
    await expect(this.id('ctx-time')).toHaveText('时间 2025-03 至 2025-06')
  }

  async coefficient(branch: string) {
    const term = branch === 'interaction' ? 'x:nc' : 'x'
    const button = this.id('coef-' + this.study.ids[branch])
    await expect(button).toContainText('(' + term + ')')
    await button.click()
    await expect(button).toHaveAttribute('data-selected', 'true')
    await expect(this.id('panel-coefficient').locator('.metric')).toContainText(term)
    await this.context(branch, '系数 · ' + term)
  }

  async switchMap(branch: string, to: MapName, object: Context['object'], anchor: string | null) {
    const from = await this.page.locator('nav [aria-pressed=true]').getAttribute('data-testid')
    const button = this.id('map-switch-' + to)
    await button.click()
    await expect(button).toHaveAttribute('aria-pressed', 'true')
    const sent = await this.app!.evaluate(() =>
      (globalThis as typeof globalThis & { locates: LocateRequest[] }).locates.at(-1))
    expect(sent).toEqual({ to, context: {
      study: 't01', branch, run: this.study.ids[branch], map: from!.slice('map-switch-'.length),
      object, anchor: anchor ? { term: anchor } : null, sample, time: { from: '2025-03', to: '2025-06' }
    } })
  }

  async highlights(...ids: string[]) {
    const marked = this.page.locator('svg [data-highlighted=true]')
    await expect(marked).toHaveCount(ids.length)
    for (const id of ids) await expect(this.id(id)).toHaveAttribute('data-highlighted', 'true')
  }
}

// The T01 fixture declares twelve products in each of four months.
export const sample = ['03', '04', '05', '06'].flatMap(month =>
  Array.from({ length: 12 }, (_, i) => String(i + 1).padStart(2, '0') + '-2025-' + month))

export const test = base.extend<{ desktop: Desktop }, { study: Study }>({
  study: [async ({}, use, info) => {
    if (!process.env.ARIADNE_RUNS) throw Error('缺少 ARIADNE_RUNS')
    const runs = mkdtempSync(join(process.env.ARIADNE_RUNS, 'p02-'))
    try {
      await use(prepare(info.project.outputDir, runs))
    } finally {
      rmSync(runs, { recursive: true, force: true })
    }
  }, { scope: 'worker', timeout: 180_000 }],
  desktop: async ({ study }, use, info) => {
    if (!process.env.ARIADNE_WORKSPACE) throw Error('缺少 ARIADNE_WORKSPACE')
    const profile = mkdtempSync(join(process.env.ARIADNE_WORKSPACE, 'p02-'))
    const desktop = new Desktop(study, info, profile)
    try {
      await desktop.launch()
      await use(desktop)
    } finally {
      await desktop.close()
      rmSync(profile, { recursive: true, force: true })
    }
  }
})

export type { Desktop }
