import { execFileSync, spawnSync } from 'node:child_process'
import { chmodSync, cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import type { AddressInfo } from 'node:net'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { expect } from '@playwright/test'
import { Study, test as base } from './branches'
import { token, yuki } from './yuki'

// A second program, written without the research scripts, computes the answer
// again from the same input. It returns what differs.
const python = '/usr/bin/python3'
const agents = resolve('../examples/p04-agents')
export function recheck(study: Study, out: string, restore: string[] = []) {
  const answer = execFileSync(python, ['-I', join(agents, 'oracle.py'), '--data', study.info.outputPath('samples', 't01', 'data'),
    '--rule', 'text', ...restore.length ? ['--restore', ...restore] : []], { encoding: 'utf8' })
  const file = study.info.outputPath('oracle.json')
  writeFileSync(file, answer)
  const { status, stdout } = spawnSync(python, ['-I', join(agents, 'compare.py'), '--oracle', file, '--run', out], { encoding: 'utf8' })
  return { status, differences: stdout.trim() }
}
// broken runs a copy of the study, with a fault if a patch is named.
export function broken(study: Study, patch = '') {
  const copy = join(mkdtempSync(join(study.root, 'copy-')), 't01')
  cpSync(study.info.outputPath('samples', 't01'), copy, { recursive: true })
  if (patch) execFileSync('/usr/bin/patch', ['-s', '-p0', '-i', join(agents, 'mutants', patch)], { cwd: copy })
  mkdirSync(join(copy, 'out'), { recursive: true })
  writeFileSync(join(copy, 'out', 'estimate.txt'), execFileSync(python, ['scripts/pipeline.py', 'text'], { cwd: copy }))
  return join(copy, 'out')
}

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
  let word: ((content: string) => string | Promise<string>) | undefined
  const server = createServer(async (request, response) => {
    response.setHeader('request-id', 'e2e-' + (requests.length + 1))
    response.setHeader('content-type', 'application/json')
    if (request.method === 'GET') return response.end('{"data":[]}')
    let body = ''
    for await (const part of request) body += part
    const content = (JSON.parse(body) as { messages: { content: { text: string }[] }[] }).messages
      .flatMap(m => m.content).map(p => p.text).join('\n')
    requests.push(content)
    const next: Script['turns'][number] | undefined = word ? { response: { text: await word(content), tool_calls: [] } } : turns.shift()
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
      word = undefined
    },
    // Every answer from now on is made from what the model was sent.
    say(answer: (content: string) => string | Promise<string>) { word = answer },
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
  yuki!: Awaited<ReturnType<typeof yuki>>

  channel(id: string, vendor = 'synthetic') {
    const dir = join(this.workspace, 'channel-settings')
    mkdirSync(dir, { recursive: true })
    const secret = join(this.root, id + '.secret')
    writeFileSync(secret, 'synthetic-' + id + '-0123456789', { mode: 0o600 })
    writeFileSync(join(dir, id + '.json'), JSON.stringify({ id, provider: 'anthropic', endpoint: this.service.url,
      model: { vendor, name: 'fixture', version: '1' }, max_tokens: 1000, credential: { file: secret } }), { mode: 0o600 })
  }
  paired(id = 'yuki') {
    const file = join(this.root, id + '.secret')
    writeFileSync(file, token + '\n', { mode: 0o600 })
    this.settings({ id, provider: 'yuki', endpoint: this.yuki.url, entry: 'synthetic-entry', device_id: 'device-1',
      instance_id: 'instance-1', credential: { file }, conversation: 'notes', timeout_seconds: 5 })
  }
  // The sandbox lets an assistant write to its copy and to temporary folders only,
  // so what it notes about itself has to be there.
  readonly tools = mkdtempSync(join(tmpdir(), 'ariadne-helpers-'))
  launches(id: string) {
    const file = join(this.tools, id, 'launches')
    return existsSync(file) ? readFileSync(file, 'utf8').trim().split('\n').length : 0
  }
  // helper is a coding assistant on this machine. It does what its body says.
  helper(id: string, { found = true, login = true } = {}) {
    const dir = join(this.tools, id)
    mkdirSync(dir)
    cpSync(join(agents, 'assist', 'fake_assist.py'), join(dir, 'agent.py'))
    if (found) {
      writeFileSync(join(dir, 'tool'), `#!/bin/sh
T='${dir}'
case "$1" in --version) echo 'synthetic 1'; exit;; --login-status) exit ${login ? 0 : 1};; esac
echo run >>"$T/launches"
agent() { /usr/bin/python3 -I "$T/agent.py" "$1" "$PWD"; }
. "$T/body"
`)
      chmodSync(join(dir, 'tool'), 0o700)
    }
    this.settings({ id, provider: 'assist', adapter: 'fake', path: join(dir, 'tool'), version: '1',
      model: { vendor: 'synthetic', name: 'synthetic', version: '1' }, limit_seconds: 60 })
  }
  does(id: string, body: string) { writeFileSync(join(this.tools, id, 'body'), body + '\n') }
  settings(channel: { id: string } & Record<string, unknown>) {
    const dir = join(this.workspace, 'channel-settings')
    mkdirSync(dir, { recursive: true })
    writeFileSync(join(dir, channel.id + '.json'), JSON.stringify(channel), { mode: 0o600 })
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
  async allow(id: string, selections: string[], actions = ['model_call', 'read_summary', 'propose', 'preview', 'run_derived'], level = 'trial') {
    await this.view('rules')
    await this.id('channel-probe-' + id).click()
    await expect(this.id('channel-' + id + '-found')).toHaveAttribute('data-passed', 'true')
    await this.id('policy-autonomy-' + id).selectOption(level)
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
    await expect(this.id('channel-' + id + '-authorized')).toHaveAttribute('data-passed', 'true')
    await this.page.locator('[data-testid^="price-' + id + '/"]').fill('1000')
    const version = Number(/\d+/.exec(await this.id('budget').locator('h2').innerText())![0])
    await this.id('budget-publish').click()
    await expect(this.id('budget').locator('h2')).toContainText('版本 ' + (version + 1))
  }

  // start looks at what would leave the machine and then sends it.
  async start(channel: string, selection: string, goal: string, trial = false) {
    await this.view('new')
    await this.id('task-new-channel').selectOption(channel)
    await this.id('task-new-selection').selectOption(selection)
    await this.id('task-new-goal').fill(goal)
    await this.id('task-new-by').fill('synthetic-test')
    if (trial) await this.id('task-new-trial').check()
    await this.id('task-new-look').click()
    await this.id('task-new-start').click({ timeout: 30_000 })
    const state = this.page.locator('.canvas [data-testid^="task-state-"]')
    await expect(this.id('desk').locator('.canvas h2').first()).toHaveText(goal)
    return (await state.getAttribute('data-testid'))!.slice('task-state-'.length)
  }

  // post sends an order through the bridge of the window, without a form.
  async post<T>(path: string, body: object) {
    const reply = await this.page.evaluate(([path, body]) => window.ariadne.request('POST', '/v1/' + path, body), [path, body] as const)
    expect(reply).not.toHaveProperty('error')
    return reply as T
  }

  // closing asks the window to go, as its red button does.
  closing() { return this.app!.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].close()) }
  async core() {
    return (await this.page.evaluate(() => window.ariadne.request('GET', '/v1/core')) as { pid?: number }).pid
  }
  // restart leaves neither the window nor the core.
  async restart(path?: string) {
    const pid = await this.core()
    await this.app!.close()
    if (pid) try { process.kill(pid, 'SIGTERM') } catch { /* it went with the window */ }
    await this.launch(path)
    expect(await this.core()).not.toBe(pid)
  }

  // accept records what this scene proved with stand-ins. The real channel stays
  // open, whatever happened here. The core has to read the record back.
  async accept(path: 'direct' | 'assist' | 'yuki' | 't11-real', runs: string[], missing: string[]) {
    let last = 0
    for (;;) {
      const { events } = await this.page.evaluate(n => window.ariadne.request('GET', '/v1/events?after=' + n), last) as { events: { seq: number }[] | null }
      if (!events?.length) break
      last = events.at(-1)!.seq
    }
    const record = JSON.stringify({ schema: 'ariadne.acceptance/v1', path,
      synthetic: { status: 'pass', evidence: ['测试 ' + this.info.title, ...runs.map(r => '运行 ' + r), '事件至 ' + last] },
      real: { status: 'pending', missing } }, null, 2)
    mkdirSync(join(this.workspace, 'acceptance'), { recursive: true })
    for (const dir of [join(this.workspace, 'acceptance'), this.info.outputPath()]) writeFileSync(join(dir, path + '.json'), record, { mode: 0o600 })
    if (await this.id('desk').isHidden()) await this.id('desk-switch').click()
    await this.view('rules') // reads the records again
    await expect(this.id('acceptance-' + path + '-synthetic')).toHaveAttribute('data-status', 'pass')
    await expect(this.id('acceptance-' + path + '-real')).toHaveAttribute('data-status', 'pending')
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
    const remote = await yuki()
    try {
      study = new DeskStudy(root, info)
      study.service = service
      study.yuki = remote
      study.channel('local')
      await study.launch()
      await use(study)
      expect(remote.strange).toEqual([])
    } finally {
      writeFileSync(info.outputPath('page.txt'), await study?.page.locator('body').innerText().catch(String) ?? '')
      writeFileSync(info.outputPath('requests.txt'), service.requests.join('\n\n=====\n\n'))
      // Work that a failed test left open would hold the window.
      const core = await study?.page.evaluate(() => window.ariadne.request('GET', '/v1/core')).catch(() => undefined) as { pid?: number } | undefined
      if (core?.pid) process.kill(core.pid, 'SIGTERM')
      await study?.app?.close()
      await service.close()
      await remote.close()
      for (const dir of [root, study?.tools]) if (dir) rmSync(dir, { recursive: true, force: true, maxRetries: 20, retryDelay: 250 }) // the core may still end
    }
  }
})
