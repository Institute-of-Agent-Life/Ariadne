import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import type { AddressInfo } from 'node:net'
import { join } from 'node:path'
import { expect } from '@playwright/test'
import { Study, test as base } from './branches'

interface Script { turns: { response: { text: string; tool_calls: { id: string; name: string; arguments: Record<string, unknown> }[] } }[] }
// The model learns the number of its nth tool call from the state it is shown.
export const toolCall = (n: number) => (content: string) =>
  [...content.matchAll(/"job_id":"(job-[a-f0-9]{32})","kind":"tool_call"/g)][n - 1]?.[1]
type Names = Record<string, (content: string) => string | undefined>

// A model service on this machine. It speaks the protocol of a real provider,
// so the core uses the same code as for a paid one.
export async function model() {
  const requests: string[] = []
  let turns: Script['turns'] = []
  let names: Names = {}
  let hold: Promise<void> | undefined
  const server = createServer(async (request, response) => {
    response.setHeader('request-id', 'e2e-' + (requests.length + 1))
    response.setHeader('content-type', 'application/json')
    if (request.method === 'GET') return response.end('{"data":[]}')
    let body = ''
    for await (const part of request) body += part
    const content = (JSON.parse(body) as { messages: { content: { text: string }[] }[] }).messages
      .flatMap(m => m.content).map(p => p.text).join('\n')
    requests.push(content)
    const next = turns.shift()
    if (!next) return response.writeHead(400).end('{}')
    await hold
    // $name in a script stands for something that only this run knows.
    const args = (v: Record<string, unknown>) => JSON.parse(JSON.stringify(v).replace(/"\$([a-z_]+)"/g, (_, name: string) => {
      const value = names[name]?.(content)
      if (!value) throw Error('模拟模型找不到 ' + name)
      return JSON.stringify(value)
    })) as unknown
    response.end(JSON.stringify({
      type: 'message', model: 'fixture', stop_reason: next.response.tool_calls.length ? 'tool_use' : 'end_turn',
      content: [{ type: 'text', text: next.response.text }, ...next.response.tool_calls.map(c =>
        ({ type: 'tool_use', id: c.id, name: c.name, input: args(c.arguments) }))],
      usage: { input_tokens: 100, output_tokens: 20 }
    }))
  })
  await new Promise<void>(ready => server.listen(0, '127.0.0.1', ready))
  return {
    requests, url: 'http://127.0.0.1:' + (server.address() as AddressInfo).port,
    play(file: string, known: Names = {}) {
      turns = (JSON.parse(readFileSync('../examples/p04-agents/' + file, 'utf8')) as Script).turns
      names = known
    },
    // The next answer waits until the returned function is called.
    pause() {
      let go!: () => void
      hold = new Promise(next => { go = next })
      return () => { hold = undefined; go() }
    },
    close: () => new Promise(done => server.close(done))
  }
}
type Service = Awaited<ReturnType<typeof model>>

export class DeskStudy extends Study {
  service!: Service

  channel(id: string) {
    const dir = join(this.workspace, 'channel-settings')
    mkdirSync(dir, { recursive: true })
    const secret = join(this.root, id + '.secret')
    writeFileSync(secret, 'synthetic-' + id + '-0123456789', { mode: 0o600 })
    writeFileSync(join(dir, id + '.json'), JSON.stringify({ id, provider: 'anthropic', endpoint: this.service.url,
      model: { vendor: 'synthetic', name: 'fixture', version: '1' }, max_tokens: 1000, credential: { file: secret } }), { mode: 0o600 })
  }
  async view(name: 'work' | 'new' | 'rules' | 'drafts') { await this.id('desk-view-' + name).click() }

  // columns names the data columns once. The forms share them.
  async columns(form: string) {
    const box = this.id(form).locator('details', { has: this.page.getByTestId('fields-key') }).last()
    if (!await box.getAttribute('open').then(v => v !== null)) await box.locator('summary').first().click()
    for (const [k, v] of Object.entries({ key: 'comment_id', account: 'account', text: 'text', label: 'label', relations: 'unit,product,month' })) {
      await box.getByTestId('fields-' + k).fill(v)
    }
  }

  // allow gives a channel what a trial needs, as the researcher would.
  // Whole batches have no selection, so they need a permission of their own.
  async allow(id: string, selections: string[], actions = ['model_call', 'read_summary', 'propose', 'preview', 'run_derived']) {
    await this.view('rules')
    await this.id('channel-probe-' + id).click()
    await expect(this.id('channel-' + id + '-found')).toHaveAttribute('data-passed', 'true')
    await this.id('policy-autonomy-' + id).selectOption('trial')
    await this.id('policy-egress-' + id).selectOption('summary')
    const card = this.id('policy-channel-' + id)
    await card.locator('summary').click()
    await card.getByTestId('grant-scope').selectOption('both')
    for (const selection of selections) {
      for (const action of actions) await card.getByTestId('grant-' + action).check()
      await card.getByTestId('grant-selection').selectOption(selection)
      await card.getByTestId('grant-add').click()
      await expect(card.locator('[data-testid^="policy-grant-"]')).toHaveCount(actions.length * (selections.indexOf(selection) + 1))
    }
    await expect(this.id('policy-changed')).toBeVisible()
    await this.id('policy-publish').click()
    await expect(this.id('policy-changed')).toHaveCount(0)
    await this.id('price-' + id + '/model_call').fill('1000')
    await this.id('budget-publish').click()
    await expect(this.id('budget').locator('h2')).toContainText('版本 1')
  }

  async qualify(id: string, proposal: string) {
    this.service.play('capability/model_pass.json', { proposal: () => proposal })
    const box = this.id('channel-sample-' + id)
    await box.locator('summary').first().click()
    await box.getByTestId('channel-sample-proposal').selectOption(proposal)
    await this.columns('channel-sample-' + id)
    await box.getByTestId('channel-sample-by').fill('synthetic-test')
    await box.getByTestId('channel-sample-run').click()
    await expect(box.getByTestId('channel-sample-run')).toHaveText('运行样例', { timeout: 60_000 })
    const card = await this.id('channel-' + id).innerText()
    expect(await this.id('channel-' + id + '-sample_passed').getAttribute('data-passed'), card).toBe('true')
  }
}

export const test = base.extend<{ study: DeskStudy }>({
  study: async ({}, use, info) => {
    const root = mkdtempSync(join(process.env.ARIADNE_WORKSPACE!, 'p04-'))
    let study: DeskStudy | undefined
    const service = await model()
    try {
      study = new DeskStudy(root, info)
      study.service = service
      study.channel('local')
      await study.launch()
      await use(study)
    } finally {
      writeFileSync(info.outputPath('page.txt'), await study?.page.locator('body').innerText().catch(String) ?? '')
      writeFileSync(info.outputPath('requests.txt'), service.requests.join('\n\n=====\n\n'))
      // Work that a failed test left open would hold the window.
      const core = await study?.page.evaluate(() => window.ariadne.request('GET', '/v1/core')).catch(() => undefined) as { pid?: number } | undefined
      if (core?.pid) process.kill(core.pid, 'SIGTERM')
      await study?.app?.close()
      await service.close()
      rmSync(root, { recursive: true, force: true })
    }
  }
})
