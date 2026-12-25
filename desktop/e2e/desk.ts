import { execFileSync, spawnSync } from 'node:child_process'
import { chmodSync, cpSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import type { AddressInfo } from 'node:net'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { expect } from '@playwright/test'
import { Acceptance, lastLook } from './acceptance'
import { Study, test as base } from './branches'
import { disclosed, hear, told, words, type Heard, type Received } from './heard'
import { token, yuki } from './yuki'

const python = '/usr/bin/python3'
const agents = resolve('../examples/p04-agents')
// broken runs a copy of the study, with a fault if a patch or a coefficient is
// named. The coefficient is changed only in what the run printed.
export function broken(study: Study, { patch = '', shift = '' } = {}) {
  const copy = join(mkdtempSync(join(study.root, 'copy-')), 't01')
  cpSync(study.info.outputPath('samples', 't01'), copy, { recursive: true })
  if (patch) execFileSync('/usr/bin/patch', ['-s', '-p0', '-i', join(agents, 'mutants', patch)], { cwd: copy })
  mkdirSync(join(copy, 'out'), { recursive: true })
  const printed = execFileSync(python, ['scripts/pipeline.py', 'text'], { cwd: copy, encoding: 'utf8' }).split('\n').map(line => {
    const [name, value, ...rest] = line.split(' ')
    return name === shift ? [name, (Number(value) + 0.001).toFixed(12), ...rest].join(' ') : line
  }).join('\n')
  writeFileSync(join(copy, 'out', 'estimate.txt'), printed)
  return join(copy, 'out')
}

interface Answer { text: string; tool_calls: { id: string; name: string; arguments: Record<string, unknown> }[] }
interface Script { turns: { response: Answer }[] }
export const script = (file: string) =>
  (JSON.parse(readFileSync(join(agents, file), 'utf8')) as Script).turns.map(t => t.response)
// The model learns the number of its nth tool call from the state it is shown.
export const toolCall = (n: number) => (content: string) =>
  [...content.matchAll(/"job_id":"(job-[a-f0-9]{32})","kind":"tool_call"/g)][n - 1]?.[1]
type Names = Record<string, (content: string) => string | undefined>

// A model service on this machine. It speaks the protocol of a real provider,
// so the core uses the same code as for a paid one.
export async function model() {
  const requests: string[] = []
  const heard: Heard[] = []
  let turns: Answer[] = []
  let names: Names = {}
  let hold: Promise<void> | undefined
  let word: ((content: string) => string | Answer | Promise<string | Answer>) | undefined
  const server = createServer(async (request, response) => {
    const { body } = await hear(request, heard)
    response.setHeader('content-type', 'application/json')
    if (request.method === 'GET') return response.end('{"data":[]}')
    const content = (JSON.parse(body) as { messages: { content: { text: string }[] }[] }).messages
      .flatMap(m => m.content).map(p => p.text).join('\n')
    response.setHeader('request-id', 'e2e-' + requests.push(content))
    const said = word ? await word(content) : turns.shift()
    const next = typeof said === 'string' ? { text: said, tool_calls: [] } : said
    if (!next) return response.writeHead(400).end('{}')
    await hold
    // $name in a script stands for something that only this run knows.
    const args = (v: Record<string, unknown>) => JSON.parse(JSON.stringify(v).replace(/"\$([a-z_]+)"/g, (_, name: string) => {
      const value = names[name]?.(content)
      if (!value) throw Error('模拟模型找不到 ' + name)
      return JSON.stringify(value)
    })) as unknown
    response.end(JSON.stringify({
      type: 'message', model: 'fixture', stop_reason: next.tool_calls.length ? 'tool_use' : 'end_turn',
      content: [{ type: 'text', text: next.text }, ...next.tool_calls.map(c =>
        ({ type: 'tool_use', id: c.id, name: c.name, input: args(c.arguments) }))],
      usage: { input_tokens: 100, output_tokens: 20 }
    }))
  })
  await new Promise<void>(ready => server.listen(0, '127.0.0.1', ready))
  return {
    requests, heard, url: 'http://127.0.0.1:' + (server.address() as AddressInfo).port,
    play(file: string, known: Names = {}) {
      turns = script(file)
      names = known
      word = undefined
    },
    // Every answer from now on is made from what the model was sent.
    say(answer: NonNullable<typeof word>, known: Names = {}) {
      word = answer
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
type Remote = Awaited<ReturnType<typeof yuki>>
export const heardBy = (service: Service, remote: Remote): Received => ({ 模型服务: service.heard.map(told), Yuki: remote.heard.map(told) })
// secrets are the sentences, record numbers and accounts of a study.
export const secrets = (data: string) => JSON.parse(execFileSync(python, ['-I', '-c', `import csv, glob, json, sys
found = {}
for name in sorted(glob.glob(sys.argv[1] + "/[!.]*.csv")):
    with open(name, encoding="utf-8-sig", newline="") as file:
        for row in csv.DictReader(file):
            found.update((row[k], 1) for k in ("comment_id", "account", "text") if row.get(k))
print(json.dumps(list(found)))`, data], { encoding: 'utf8' })) as string[]

interface Order { path: string; body: string; status: number; reply: unknown }

// The core reads the whole base run again before it shows what would leave. The
// window itself gives up on that after a minute.
export const shows = 70_000

export class DeskStudy extends Study {
  service!: Service
  yuki!: Remote
  record!: Acceptance

  // A second program, written without the research scripts, computes the answer
  // again from the same input. Both answers and what differs are kept.
  recheck(what: string, out: string, restore: string[] = []) {
    const files = this.record.files('oracle.json', 'run.json', 'differences.txt')
    const [oracle, run, differences] = files.map(f => join(this.record.dir, f))
    writeFileSync(oracle, execFileSync(python, ['-I', join(agents, 'oracle.py'), '--data', this.info.outputPath('samples', 't01', 'data'),
      '--rule', 'text', ...restore.length ? ['--restore', ...restore] : []], { encoding: 'utf8' }))
    const { status, stdout } = spawnSync(python, ['-I', join(agents, 'compare.py'), '--oracle', oracle, '--run', out, '--save', run], { encoding: 'utf8' })
    writeFileSync(differences, stdout)
    const found = stdout.trim()
    this.record.keep('核对 ' + what + ' · ' + (status ? '有差异 ' : '') + found.split('\n')[0], files)
    return { status, differences: found }
  }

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
  // heard is all that an assistant was given, for each launch: its arguments,
  // its environment, what came on standard input, and its copy with the names.
  private heard(id: string) {
    const files = (dir: string): string[] => readdirSync(dir, { withFileTypes: true })
      .flatMap(f => [f.name, ...f.isDirectory() ? files(join(dir, f.name)) : f.isFile() ? [readFileSync(join(dir, f.name), 'utf8')] : []])
    return Array.from({ length: this.launches(id) }, (_, i) => join(this.tools, id, 'heard-' + (i + 1))).flatMap(files).map(words)
  }
  private readonly helpers: string[] = []
  private readonly secrets = secrets(this.info.outputPath('samples', 't01', 'data'))
  received(): Received {
    return { ...heardBy(this.service, this.yuki), ...Object.fromEntries(this.helpers.map(id => ['编程助手 ' + id, this.heard(id)])) }
  }
  // withheld looks through everything that left until now, whatever came of it.
  // How often something was sent is another question, which each scene asks.
  withheld() {
    const got = this.received()
    expect(disclosed(this.secrets, got)).toEqual([])
    return Object.entries(got).map(([who, texts]) => who + ' ' + texts.length + ' 份').join('，') + ' · ' + this.secrets.length + ' 条原句、记录号和账号'
  }
  // The statistics program of this machine, behind a door that a test can hold
  // shut. It notes every estimate that begins.
  private readonly statistics = (() => {
    const dir = join(this.tools, 'bin')
    mkdirSync(dir)
    const real = execFileSync('/usr/bin/which', ['Rscript'], { encoding: 'utf8' }).trim()
    writeFileSync(join(dir, 'Rscript'), `#!/bin/sh
case "$*" in *estimate.R*) echo run >>'${dir}/estimates'; while [ -e '${dir}/shut' ]; do sleep 0.2; done;; esac
exec '${real}' "$@"
`, { mode: 0o700 })
    return dir
  })()
  estimates() {
    const file = join(this.statistics, 'estimates')
    return existsSync(file) ? readFileSync(file, 'utf8').trim().split('\n').length : 0
  }
  // hold keeps every estimate from ending until the returned function is called.
  hold() {
    const door = join(this.statistics, 'shut')
    writeFileSync(door, '')
    return () => rmSync(door, { force: true })
  }
  async launch(path = this.statistics + ':' + process.env.PATH!) {
    await super.launch(path)
    // Orders to the core pass unchanged. They are kept with their answers.
    await this.app!.evaluate(() => {
      const orders: Order[] = []
      Object.assign(globalThis, { orders })
      const send = globalThis.fetch
      globalThis.fetch = async (url, options) => {
        const response = await send(url, options)
        if (options?.method === 'POST') {
          orders.push({ path: new URL(String(url)).pathname, body: String(options.body), status: response.status, reply: await response.clone().json() })
        }
        return response
      }
    })
  }
  // orders lists what this window sent to one address of the core.
  async orders(path: string) {
    return (await this.app!.evaluate(() => (globalThis as typeof globalThis & { orders: Order[] }).orders)).filter(o => o.path === '/v1/' + path)
  }

  // helper is a coding assistant on this machine. It does what its body says.
  helper(id: string, { found = true, login = true } = {}) {
    const dir = join(this.tools, id)
    mkdirSync(dir)
    this.helpers.push(id)
    cpSync(join(agents, 'assist', 'fake_assist.py'), join(dir, 'agent.py'))
    if (found) {
      writeFileSync(join(dir, 'tool'), `#!/bin/sh
T='${dir}'
case "$1" in --version) echo 'synthetic 1'; exit;; --login-status) exit ${login ? 0 : 1};; esac
echo run >>"$T/launches"
H="$T/heard-$(($(/usr/bin/wc -l <"$T/launches")))"
/bin/mkdir "$H"
{ printf '%s\\n' "$@"; env; /bin/cat; } >"$H/order"
/bin/cp -R "$PWD" "$H/copy"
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
    await this.id('task-new-start').click({ timeout: shows })
    const state = this.page.locator('.canvas [data-testid^="task-state-"]')
    await expect(this.id('desk').locator('.canvas h2').first()).toHaveText(goal)
    return (await state.getAttribute('data-testid'))!.slice('task-state-'.length)
  }

  // permit allows the one run that a task asks for and lets the task go on.
  async permit(task: string) {
    await this.id('task-authorize').click()
    const card = this.page.locator('article[data-testid^="proposal-prop-"][data-selected=true]')
    await expect(card).toBeInViewport({ timeout: 30_000 })
    await this.authorize([(await card.getAttribute('data-testid'))!.slice('proposal-'.length)])
    await this.id('desk-switch').click()
    await this.id('task-go-on').click()
    await expect(this.id('task-' + task)).toBeVisible()
  }

  // request reads through the bridge of the window.
  async request<T>(path: string) {
    const reply = await this.page.evaluate(path => window.ariadne.request('GET', path), '/v1/' + path)
    expect(reply, path).not.toHaveProperty('error')
    return reply as T
  }

  // order goes through the bridge of the window, without a form.
  order(path: string, body: object) {
    return this.page.evaluate(([path, body]) => window.ariadne.request('POST', '/v1/' + path, body), [path, body] as const)
  }
  // post is an order that has to be taken.
  async post<T>(path: string, body: object) {
    const reply = await this.order(path, body)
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

  // crash ends the window and the core at one moment, as a power cut would.
  async crash() {
    const pid = (await this.core())!
    const gone = this.app!.waitForEvent('close')
    process.kill(pid, 'SIGKILL')
    this.app!.process().kill('SIGKILL')
    await gone
  }

  // accept ends a scene. Only a path whose scenes all passed is shown so, and
  // the real channel stays as it was. The core has to read the records back.
  async accept(runs: string[] = []) {
    let last = 0
    for (;;) {
      const { events } = await this.page.evaluate(n => window.ariadne.request('GET', '/v1/events?after=' + n), last) as { events: { seq: number }[] | null }
      if (!events?.length) break
      last = events.at(-1)!.seq
    }
    this.record.note([...runs.map(r => '运行 ' + r), '事件至 ' + last].join(' · '))
    expect(this.yuki.strange).toEqual([])
    // Nothing waits between this look and the record.
    this.record.note('写纪录前查过全部外发内容 · ' + this.withheld())
    this.record.did(lastLook)
    this.record.pass()
    const records = this.record.paths.map(path => this.record.write(join(this.workspace, 'acceptance'), path))
    if (await this.id('desk').isHidden()) await this.id('desk-switch').click()
    await this.view('rules') // reads the records again
    for (const { path, synthetic, real } of records) {
      const shown = this.id('acceptance-' + path + '-synthetic')
      await expect(shown).toHaveAttribute('data-status', synthetic.status)
      await expect(shown).toContainText('场景通过 · ' + this.info.title)
      await expect(this.id('acceptance-' + path + '-real')).toHaveAttribute('data-status', real.status)
    }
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
    // The list can still show an earlier reading when the answer is there.
    await expect(this.id('channel-' + id + '-sample_passed')).toHaveAttribute('data-passed', 'true')
  }
}

export const test = base.extend<{ study: DeskStudy }>({
  study: async ({}, use, info) => {
    const root = mkdtempSync(join(process.env.ARIADNE_WORKSPACE!, 'p04-'))
    let study: DeskStudy | undefined
    const record = new Acceptance(join(info.project.outputDir, 'acceptance'), info.title)
    const service = await model()
    const remote = await yuki()
    try {
      study = new DeskStudy(root, info)
      study.service = service
      study.yuki = remote
      study.record = record
      for (const path of record.paths) record.write(join(study.workspace, 'acceptance'), path)
      study.channel('local')
      await study.launch()
      await use(study)
      expect(remote.strange).toEqual([])
      study.withheld() // also what came after the record
    } catch (error) {
      record.fail()
      throw error
    } finally {
      if (info.status !== info.expectedStatus) record.fail()
      writeFileSync(info.outputPath('page.txt'), await study?.page.locator('body').innerText().catch(String) ?? '')
      writeFileSync(info.outputPath('requests.txt'), service.requests.join('\n\n=====\n\n'))
      // Work that a failed test left open would hold the window.
      const core = await study?.page.evaluate(() => window.ariadne.request('GET', '/v1/core')).catch(() => undefined) as { pid?: number } | undefined
      if (core?.pid) process.kill(core.pid, 'SIGTERM')
      await study?.app?.close()
      await service.close()
      await remote.close()
      // The door goes first, so that a run it holds can end. The core may still end too.
      for (const dir of [study?.tools, root]) if (dir) rmSync(dir, { recursive: true, force: true, maxRetries: 20, retryDelay: 250 })
    }
  }
})
