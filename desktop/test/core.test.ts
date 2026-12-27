import { mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { afterEach, expect, onTestFinished, test, vi } from 'vitest'
import { inexact } from '../src/desk'
import { connection, handshake, options, openCore, requestCore, storage } from '../src/main/core'
import { visible } from '../src/main/visible'

vi.mock('node:child_process', () => ({ spawn: vi.fn() }))

const token = 'ab'.repeat(32)
const address = { url: 'http://127.0.0.1:49200', token }
afterEach(() => { vi.unstubAllGlobals() })

test('启动参数可覆盖环境，缺项会指出变量名', () => {
  expect(options(['--ARIADNE_BIN=/a b', '--ARIADNE_RUNS', 'runs'], {
    ARIADNE_BIN: '/old', ARIADNE_WORKSPACE: 'w'
  })).toEqual({ bin: '/a b', runs: 'runs', workspace: 'w' })
  expect(() => options([], {})).toThrow('ARIADNE_BIN')
})

test('每个工作区有自己的页面储存，同一工作区的不同写法是同一份', () => {
  const root = mkdtempSync(join(tmpdir(), 'ariadne-'))
  onTestFinished(() => rmSync(root, { recursive: true }))
  mkdirSync(join(root, 'a'))
  mkdirSync(join(root, 'b'))
  symlinkSync(join(root, 'a'), join(root, 'link'))
  const of = (workspace: string) => storage([], { ARIADNE_BIN: 'x', ARIADNE_RUNS: 'r', ARIADNE_WORKSPACE: workspace })
  const a = of(join(root, 'a'))
  expect(a).toMatch(/^persist:[a-f0-9]{32}$/)
  expect(of(join(root, 'link'))).toBe(a)
  expect(of(root + '/b/../a/')).toBe(a)
  expect(of(join(root, 'b'))).not.toBe(a)
  expect(of(join(root, 'none'))).not.toBe(a)
  expect(storage([], {})).toBeUndefined()
})

test('只接受回环地址和完整令牌，错误不回显握手', () => {
  expect(handshake(JSON.stringify(address))).toEqual(address)
  expect(handshake(JSON.stringify({ url: 'http://[::1]:1234', token })).token).toBe(token)
  for (const invalid of ['bad', JSON.stringify({ ...address, token: 'abc' }),
    JSON.stringify({ url: 'http://example.org:8000', token })]) {
    expect(() => handshake(invalid)).toThrow('握手')
    expect(() => handshake(invalid)).not.toThrow(token)
  }
})

test('主进程仅向核心转发接口请求，不跟随重定向，保留错误结构', async () => {
  const problem = { error: { code: 'conflict', message: '选区冲突', run: null } }
  const send = vi.fn().mockResolvedValue(new Response(JSON.stringify(problem), { status: 409 }))
  vi.stubGlobal('fetch', send)
  for (const path of ['https://example.org', '//example.org', '/v1/../x', '/v1/selections/x']) {
    await expect(requestCore(address, 'POST', path, {})).rejects.toThrow()
  }
  expect(send).not.toHaveBeenCalled()
  expect(await requestCore(address, 'POST', '/v1/selections', { note: '原话' })).toEqual(problem)
  expect(send).toHaveBeenCalledWith(address.url + '/v1/selections', expect.objectContaining({
    method: 'POST', redirect: 'error', body: '{"note":"原话"}',
    headers: expect.objectContaining({ Authorization: 'Bearer ' + token })
  }))
})

async function child() {
  const { PassThrough } = await import('node:stream')
  const { EventEmitter } = await import('node:events')
  const proc = Object.assign(new EventEmitter(), { stdout: new PassThrough(), stderr: new PassThrough(), kill: vi.fn() })
  const { spawn } = await import('node:child_process')
  vi.mocked(spawn).mockReturnValueOnce(proc as unknown as ReturnType<typeof spawn>)
  return { proc, spawn }
}

test('完整首行前不发请求，启动命令退出后核心照常可用，连不上时说明核心已退出', async () => {
  const { proc, spawn } = await child()
  const send = vi.fn().mockImplementation(async () => new Response(JSON.stringify({ studies: [], unassigned: [] })))
  vi.stubGlobal('fetch', send)
  const core = openCore({ bin: 'ariadne', runs: 'r', workspace: 'w' })
  expect(spawn).toHaveBeenCalledWith('ariadne', ['serve', '-detach', '-runs', 'r', '-workspace', 'w'], expect.anything())
  const pending = core.request('GET', '/v1/tree')
  proc.stdout.write(JSON.stringify(address))
  expect(send).not.toHaveBeenCalled()
  proc.stdout.write('\n')
  expect(await pending).toEqual({ studies: [], unassigned: [] })
  proc.emit('close', 0)
  await core.request('GET', '/v1/tree')
  expect(send).toHaveBeenCalledTimes(2)
  send.mockRejectedValue(Object.assign(TypeError('fetch failed'), { cause: { code: 'ECONNREFUSED' } }))
  await expect(core.request('GET', '/v1/tree')).rejects.toThrow('核心已退出')
})

test('启动失败时给出核心的诊断，不含令牌', async () => {
  const { proc } = await child()
  const core = openCore({ bin: 'ariadne', runs: 'r', workspace: 'w' })
  const pending = core.request('GET', '/v1/tree')
  proc.stderr.write('工作区正被使用 ' + token)
  await new Promise(setImmediate)
  proc.emit('close', 1)
  await expect(pending).rejects.toThrow('工作区正被使用 [已隐藏]')
})

test('停止核心前向它本身确认进程号', async () => {
  const { proc } = await child()
  const kill = vi.spyOn(process, 'kill').mockImplementation((_pid, signal) => {
    if (signal === 0) throw Error('gone')
    return true
  })
  const send = vi.fn().mockImplementation(async () => new Response(JSON.stringify({ pid: 4321 })))
  vi.stubGlobal('fetch', send)
  const core = openCore({ bin: 'ariadne', runs: 'r', workspace: 'w' })
  proc.stdout.write(JSON.stringify(address) + '\n')
  await core.stop()
  expect(send).toHaveBeenCalledWith(address.url + '/v1/core', expect.anything())
  expect(kill.mock.calls[0]).toEqual([4321, 'SIGTERM'])
  send.mockImplementation(async () => new Response('{}'))
  await expect(core.stop()).rejects.toThrow('进程')
  expect(kill.mock.calls.filter(c => c[1] === 'SIGTERM')).toHaveLength(1)
  kill.mockRestore()
})

test('扩大权限的决定只能经确认通道发出，确认语由主进程填写', async () => {
  const send = vi.fn().mockImplementation(async () => new Response('{}'))
  vi.stubGlobal('fetch', send)
  const id = 'd'.repeat(32)
  for (const [path, phrase] of [['policy/t01', '我確認這份策略'], ['budget', '我確認這份額度與價格'],
    ['budget/confirm', '我接受這次費用'], ['jobs/job-1/resume', '我批准繼續這項工作']]) {
    await requestCore(address, 'CONFIRM', '/v1/' + path, { request_id: id, body: { x: 1, confirm: '別的' } })
    const [url, init] = send.mock.calls.at(-1)!
    expect([url, init.method, JSON.parse(init.body)]).toEqual([address.url + '/v1/' + path, 'POST',
      { request_id: id, body: { x: 1, confirm: phrase } }])
  }
  const count = send.mock.calls.length
  for (const path of ['policy/t01', 'budget', 'budget/confirm']) {
    await expect(requestCore(address, 'POST', '/v1/' + path, { request_id: id, body: {} })).rejects.toThrow()
  }
  await expect(requestCore(address, 'POST', '/v1/jobs/job-1/resume', { request_id: id, body: { confirm: '我批准繼續這項工作' } }))
    .rejects.toThrow()
  await expect(requestCore(address, 'CONFIRM', '/v1/tasks/a/stop', { request_id: id, body: {} })).rejects.toThrow()
  expect(send).toHaveBeenCalledTimes(count)
  await requestCore(address, 'POST', '/v1/jobs/job-1/resume', { request_id: id, body: {} })
  expect(send).toHaveBeenCalledTimes(count + 1)
})

test('任务、通道和草稿的读写路径逐项放行', async () => {
  const send = vi.fn().mockImplementation(async () => new Response('{}'))
  vi.stubGlobal('fetch', send)
  const reads = ['core', 'tasks', 'tasks/agent-1', 'jobs', 'jobs?task=agent-1', 'jobs/job-1', 'events?after=0', 'drafts', 'ideas',
    'channels', 'channels?study=t01&synthetic=true', 'channels?study=t01&synthetic=false', 'acceptance', 'egress/e-1', 'policy/t01?synthetic=true', 'policy/t01?synthetic=false',
    'budget?study=t01&synthetic=true', 'budget?study=t01&synthetic=false&channel=local', 'grant-objects/r1?study=t01&selection=sel-1']
  const writes = ['tasks', 'delegations', 'drafts', 'tasks/a/inputs', 'tasks/a/pause', 'tasks/a/resume', 'tasks/a/stop',
    'tasks/a/takeover', 'tasks/a/handback', 'jobs/j/stop', 'jobs/j/pause', 'jobs/j/resolve', 'jobs/j/review', 'channels/c/probe',
    'channels/c/capability', 'channels/c/ideas']
  for (const path of reads) await requestCore(address, 'GET', '/v1/' + path)
  for (const path of writes) await requestCore(address, 'POST', '/v1/' + path, {})
  expect(send).toHaveBeenCalledTimes(reads.length + writes.length)
  for (const path of ['events/stream', 'tasks/../core', 'jobs?task=a&x=1', 'tasks/a/inputs', 'grant-objects/r1',
    'policy/t01', 'policy/t01?synthetic=', 'policy/t01?synthetic=1', 'policy/t01?synthetic=true&x=1', 'policy/t01?synthetic=true&synthetic=false',
    'budget?study=t01', 'budget?study=t01&synthetic=yes', 'budget?synthetic=true', 'tasks/a?synthetic=true',
    'channels?study=t01', 'channels?synthetic=true', 'channels?study=t01&synthetic=1', 'channels?study=t01&synthetic=true&x=1']) {
    await expect(requestCore(address, 'GET', '/v1/' + path)).rejects.toThrow()
  }
  for (const path of ['core', 'jobs', 'channels', 'tasks/a']) {
    await expect(requestCore(address, 'POST', '/v1/' + path, {})).rejects.toThrow()
  }
  expect(send).toHaveBeenCalledTimes(reads.length + writes.length)
})

test('起点、想法、方向和导入的路径逐项放行，分块只能由主进程送出', async () => {
  const send = vi.fn().mockImplementation(async () => new Response('{}'))
  vi.stubGlobal('fetch', send)
  const of = '?study=reply&synthetic=true', upload = '/v1/library/uploads/upload-' + 'a'.repeat(32)
  const read = ['/v1/starts', '/v1/starts' + of, '/v1/starts' + of + '&id=start&version=2', '/v1/ideas' + of, '/v1/directions' + of, '/v1/library/sources' + of,
    ...['sources', 'passages', 'claims', 'alignments'].map(k => '/v1/library/' + k + of + '&id=x1&version=2'), ...['reviews', 'searches', 'databases'].map(k => '/v1/library/' + k + of),
    '/v1/library/passages/p1/numbers' + of, '/v1/library/passages/p1/numbers' + of + '&version=2', '/v1/library/sources/s1/pages/12' + of + '&part=text&version=1', '/v1/library/sources/s1/pages/1' + of + '&part=image', '/v1/library/sources/s1/changes' + of + '&from=s0&from_version=1&version=2']
  const written = ['/v1/starts', '/v1/starts/reply/files', '/v1/ideas', '/v1/directions', '/v1/library/uploads', upload + '/finish', '/v1/library/sources',
    '/v1/library/passages', '/v1/library/claims', '/v1/library/claims/c1/adopt', '/v1/library/alignments', '/v1/library/reviews', '/v1/library/searches', '/v1/library/searches/job-1/screening', '/v1/library/sources/s1/status']
  for (const path of read) await requestCore(address, 'GET', path)
  for (const path of written) await requestCore(address, 'POST', path, {})
  await requestCore(address, 'CHUNK', upload + '/chunks', { index: 0, data: '' })
  expect(send).toHaveBeenCalledTimes(read.length + written.length + 1)
  for (const [method, path] of [['GET', '/v1/starts?study=reply'], ['GET', '/v1/starts' + of + '&version=2'], ['GET', '/v1/ideas' + of + '&x=1'],
    ['GET', '/v1/starts?study=a/b&synthetic=true'], ['GET', '/v1/starts/reply'], ['POST', '/v1/starts/reply'], ['POST', '/v1/ideas' + of],
    ['POST', upload + '/chunks'], ['POST', upload], ['GET', upload], ['CHUNK', '/v1/starts'], ['CHUNK', upload + '/finish'], ['POST', '/v1/library/sources/s1'],
    ['GET', '/v1/library/reviews' + of + '&id=1'], ['GET', '/v1/library/passages/p1/numbers'], ['GET', '/v1/library/claims/p1/numbers' + of], ['POST', '/v1/library/passages/p1/numbers'], ['GET', '/v1/library/sources/s1/pages/0' + of + '&part=text'], ['GET', '/v1/library/sources/s1/pages/1' + of + '&part=file'], ['GET', '/v1/library/sources/s1/pages/1' + of],
    ['GET', '/v1/library/sources/s1/changes' + of], ['GET', '/v1/library/sources/../../core' + of], ['GET', '/v1/library/coding' + of], ['POST', '/v1/library/databases'], ['POST', '/v1/library/claims/c1/delete'],
    ['POST', '/v1/library/searches/job-1'], ['GET', '/v1/library/claims'], ['GET', '/v1/research-decisions' + of], ['POST', '/v1/suggestions'],
    ['PICK', 'papers']]) {
    await expect(requestCore(address, method, path, {}), method + ' ' + path).rejects.toThrow('接口路径或方法无效')
  }
  expect(send).toHaveBeenCalledTimes(read.length + written.length + 1)
})

test('已有研究的编号照核心的规则最多两百个字，工作和任务的编号不变', async () => {
  const send = vi.fn().mockImplementation(async () => new Response('{}'))
  vi.stubGlobal('fetch', send)
  const routes = (id: string): [string, string][] => [['GET', 'starts?study=' + id + '&synthetic=false'], ['GET', 'directions?study=' + id + '&synthetic=true&id=d-1&version=2'], ['GET', 'ideas?study=' + id + '&synthetic=false'],
    ['GET', 'library/sources?study=' + id + '&synthetic=false'], ['POST', 'starts/' + id + '/files'], ['GET', 'policy/' + id + '?synthetic=false'], ['CONFIRM', 'policy/' + id], ['GET', 'budget?study=' + id + '&synthetic=false'], ['GET', 'channels?study=' + id + '&synthetic=true'], ['GET', 'grant-objects/r1?study=' + id]]
  const ask = (method: string, path: string) => requestCore(address, method, '/v1/' + path, method === 'CONFIRM' ? { request_id: 'g', body: {} } : {})
  for (const id of [48, 49, 128, 129, 200].map(n => 'a'.repeat(n)).concat('A.b_c-1')) for (const [method, path] of routes(id)) await ask(method, path)
  expect(send).toHaveBeenCalledTimes(6 * routes('a').length)
  for (const id of ['a'.repeat(201), '.a', '-a', 'a%2Fb']) for (const [method, path] of routes(id)) {
    await expect(ask(method, path), method + ' ' + path).rejects.toThrow(method === 'CONFIRM' ? '确认内容无效' : '接口路径或方法无效')
  }
  for (const path of ['tasks/', 'jobs/']) {
    await ask('GET', path + 'a'.repeat(128))
    await expect(ask('GET', path + 'a'.repeat(129))).rejects.toThrow('接口路径或方法无效')
  }
})

test('文献里的编号照核心的规则最多两百个字，检索的工作编号不变', async () => {
  const send = vi.fn().mockImplementation(async () => new Response('{}'))
  vi.stubGlobal('fetch', send)
  const of = '?study=reply&synthetic=true'
  const routes = (id: string): [string, string][] => [...['starts', 'directions', 'library/sources', 'library/passages', 'library/claims', 'library/alignments'].map((k): [string, string] => ['GET', k + of + '&id=' + id + '&version=2']),
    ['GET', 'library/passages/' + id + '/numbers' + of + '&version=1'], ['GET', 'library/sources/' + id + '/pages/1' + of + '&part=text&version=1'], ['GET', 'library/sources/' + id + '/changes' + of + '&from=s0'], ['GET', 'library/sources/s0/changes' + of + '&from=' + id],
    ['POST', 'library/sources/' + id + '/status'], ['POST', 'library/claims/' + id + '/adopt']]
  const ask = (method: string, path: string) => requestCore(address, method, '/v1/' + path, {})
  const lengths = [1, 128, 129, 200]
  for (const n of lengths) for (const [method, path] of routes('a'.repeat(n))) await ask(method, path)
  expect(send).toHaveBeenCalledTimes(lengths.length * routes('a').length)
  for (const id of ['a'.repeat(201), '.a', 'a%2Fb', '..']) for (const [method, path] of routes(id)) await expect(ask(method, path), method + ' ' + path).rejects.toThrow('接口路径或方法无效')
  await ask('POST', 'library/searches/' + 'a'.repeat(128) + '/screening')
  await expect(ask('POST', 'library/searches/' + 'a'.repeat(129) + '/screening')).rejects.toThrow('接口路径或方法无效')
})

test('显式回环 HTTP 默认端口有效', async () => {
  const local = { ...address, url: 'http://127.0.0.1:80' }
  expect(handshake(JSON.stringify(local))).toEqual(local)
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('{}')))
  expect(await requestCore(local, 'GET', '/v1/tree')).toEqual({})
})

test('授权只能通过确认意图由主进程构造，普通 POST 和混选被拒绝', async () => {
  const auth = JSON.parse(readFileSync('test/fixtures/p03/cell_auth.json', 'utf8'))
  const pin = auth.items[0]
  const send = vi.fn().mockResolvedValue(new Response(JSON.stringify(auth)))
  vi.stubGlobal('fetch', send)
  const id = 'a'.repeat(32)
  const intent = { note: auth.note, proposals: [{ id: pin.proposal, digest: pin.content_sha256,
    base: pin.base_run_sha256, version: pin.version }] }
  await expect(requestCore(address, 'POST', '/v1/authorizations', { confirm: '我授权运行这些提案' })).rejects.toThrow()
  await expect(requestCore(address, 'AUTHORIZE', id, { ...intent, sweep: { id: 'sweep-a', digest: id + id } })).rejects.toThrow()
  expect(send).not.toHaveBeenCalled()
  expect(await requestCore(address, 'AUTHORIZE', id, intent)).toEqual(auth)
  expect(send).toHaveBeenCalledWith(address.url + '/v1/authorizations', expect.objectContaining({ method: 'POST' }))
  expect(JSON.parse(send.mock.calls[0][1].body)).toEqual({ request_id: id, note: intent.note,
    confirm: '我授权运行这些提案', items: [{ proposal: pin.proposal, version: pin.version,
      content_sha256: pin.content_sha256, base_run_sha256: pin.base_run_sha256 }] })
})

test('扫描授权只转发固定摘要，预览和运行严格区分读写路径', async () => {
  const auth = JSON.parse(readFileSync('test/fixtures/p03/sweep_auth.json', 'utf8'))
  const pin = auth.items[0]
  const send = vi.fn().mockImplementation(async () => new Response(JSON.stringify(auth)))
  vi.stubGlobal('fetch', send)
  const id = 'b'.repeat(32)
  const intent = { note: auth.note, sweep: { id: pin.sweep, digest: pin.sweep_sha256 } }
  await requestCore(address, 'AUTHORIZE', id, intent)
  expect(JSON.parse(send.mock.calls[0][1].body)).toEqual({ request_id: id, note: auth.note,
    items: auth.items, confirm: '我授权运行这些提案' })
  const proposal = '/v1/proposals/prop-' + id
  for (const path of [proposal + '/runs', '/v1/sweeps/' + pin.sweep + '/runs', '/v1/authorizations']) {
    await expect(requestCore(address, 'GET', path)).rejects.toThrow()
  }
  await expect(requestCore(address, 'POST', '/v1/proposals/prop-' + id + '/previews/1', {})).rejects.toThrow()
  expect(send).toHaveBeenCalledTimes(1)
})

test('主进程放行杠杆、提案状态和只读计算，禁止反向方法', async () => {
  const send = vi.fn(async () => new Response('{}'))
  vi.stubGlobal('fetch', send)
  for (const [method, paths] of [
    ['GET', ['runs/r1/levers', 'proposals', 'proposals/prop-' + 'e'.repeat(32)]],
    ['POST', ['contrast', 'contrast/verify', 'bounds']]
  ] as const) {
    for (const path of paths) {
      await requestCore(address, method, '/v1/' + path, {})
      if (path !== 'proposals') {
        await expect(requestCore(address, method === 'GET' ? 'POST' : 'GET', '/v1/' + path, {})).rejects.toThrow()
      }
    }
  }
  expect(send).toHaveBeenCalledTimes(6)
})

const secret = '/home/someone/研究 资料/runs'
const jobRecord = { schema: 'ariadne.job/v1', job_id: 'job-1', request_id: 'r', task_id: 'agent-1', parent: 'job-0', kind: 'yuki', executor: 'fp', exec: 'exited', outcome: 'succeeded',
  waiting: null, stop_requested: false, cost_state: 'unknown', cost: 0, accepted: 'event-1', pausable: false, background: false, risk: null, verdict: null,
  runs: secret, args: { path: secret, library: 'one', price: 3 }, price: 0, evidence: { execution: 'present' }, yuki: { origin: secret, payload: {} },
  receipt: { run: 'run-1', run_sha256: 'a', scripts: { [secret]: 'b' } }, resolution: { outcome: 'succeeded', reason: '电话核对', provider_id: '', usage: null, exit_evidence: secret } }
const taskRecord = { task: { task_id: 'agent-1', study: 't01', synthetic: false, branch: 'base', selection: '', goal: '核对', channel: 'local', by: '我', request_id: 'r' },
  agent: { task: {}, stopped: false, turns: [{ n: 1, job_id: 'job-1', text: '好', calls: [{ call_id: 'c', tool: 'preview', outcome: 'succeeded', run: 'run-1' }] }], inputs: [],
    evidence: [{ name: 'plan', state: 'present', evidence: ['prop-1'] }], usage: { settled: 1, held: 0, unverified: 0 },
    spec: { kind: 'task', request_id: 'asked-1', base_run: 'r1', fields: { Key: 'id' }, limits: { turns: 8 },
      channel: { id: 'local', credential: { file: secret, env: 'SYNTHETIC_API_KEY' }, script: secret } } },
  delegation: { provider: 'yuki', base_run: 'r1', confirmed: true, access: { recipient: secret }, observation: null, cancellations: [], leftover: '', result: null },
  state: { state: 'completed' }, paused: false, background: false, takeover: null, jobs: [jobRecord] }

test('窗口只收到面板要用的栏位：没有凭据来源、运行目录和令牌档位置', async () => {
  const { proc } = await child()
  const replies: Record<string, unknown> = {
    'GET /v1/core': { protocol: 'p', pid: 4321, url: address.url, token_file: secret, runs: secret },
    'GET /v1/tasks': { tasks: [taskRecord] }, 'GET /v1/tasks/agent-1': taskRecord, 'POST /v1/tasks/agent-1/stop': taskRecord,
    'POST /v1/tasks/agent-1/takeover': { takeover: { takeover_id: 'take-1', branch: 'base' }, jobs: [jobRecord], cost: 3, drafts: [] },
    'GET /v1/jobs': { jobs: [jobRecord] }, 'GET /v1/jobs?task=agent-1': { jobs: [jobRecord] }, 'GET /v1/jobs/job-1': jobRecord,
    'POST /v1/jobs/job-1/stop': jobRecord, 'CONFIRM /v1/budget/confirm': jobRecord,
    'GET /v1/events?after=0': { events: [{ seq: 7, task_id: 'agent-1', type: 'exited', data: jobRecord }] },
    'GET /v1/channels': { channels: [{ id: 'local', provider: 'assist', problem: '', endpoint: '', model: { name: 'm' },
      access: { executor: 'fp', study: 't01', synthetic: true, found: { passed: true, detail: '有' }, identity: { executor: { tool: { path: secret } } } } }] },
    'GET /v1/channels?study=t01&synthetic=true': { channels: [{ id: 'local', access: { executor: 'fp', authorized: { passed: true }, identity: { path: secret } } }] },
    'POST /v1/channels/local/probe': { executor: 'fp', identity: { path: secret } },
    'GET /v1/egress/e1': { record: { path: secret }, content: '发出的原文' }
  }
  let reply: unknown
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(reply))))
  const core = openCore({ bin: 'ariadne', runs: secret, workspace: 'w' })
  proc.stdout.write(JSON.stringify(address) + '\n')
  const got: Record<string, any> = {}
  for (const [key, value] of Object.entries(replies)) {
    reply = value
    const [method, path] = key.split(' ')
    got[key] = await core.request(method, path, { request_id: 'x', body: {} })
    expect(JSON.stringify(got[key]), key).not.toMatch(/研究 资料|SYNTHETIC|token_file|credential/)
  }
  expect(got['GET /v1/core']).toEqual({ pid: 4321 })
  expect(got['GET /v1/events?after=0']).toEqual({ events: [{ seq: 7, task_id: 'agent-1', job_id: undefined, type: 'exited', withheld: false }] })
  expect(got['GET /v1/egress/e1']).toEqual({ content: '发出的原文' })
  expect(got['GET /v1/tasks'].tasks[0].task.synthetic).toBe(false)
  const task = got['GET /v1/tasks'].tasks[0]
  expect(task).toMatchObject({ task: { goal: '核对', synthetic: false }, agent: { spec: { request_id: 'asked-1', base_run: 'r1', limits: { turns: 8 } }, turns: [{ text: '好', calls: [{ run: 'run-1' }] }],
    evidence: [{ evidence: ['prop-1'] }] }, delegation: { confirmed: true }, state: { state: 'completed' },
    jobs: [{ job_id: 'job-1', parent: 'job-0', accepted: 'event-1', receipt: { run: 'run-1' }, resolution: { reason: '电话核对' } }] })
  expect(got['GET /v1/tasks/agent-1']).toEqual(task)
  expect(got['GET /v1/jobs'].jobs[0]).toMatchObject({ args: { library: 'one', price: 3 }, price: 0 })
  expect(got['POST /v1/tasks/agent-1/takeover']).toMatchObject({ takeover: { branch: 'base' }, cost: 3, drafts: [] })
  expect(got['GET /v1/channels'].channels[0].access).toMatchObject({ synthetic: true, found: { detail: '有' } })
  // An answer without the usual fields and a refusal arrive as they are.
  reply = { error: { code: 'conflict', message: '冲突', run: null } }
  expect(await core.request('GET', '/v1/tasks')).toEqual(reply)
  reply = { error: { code: 'internal', message: 'open ' + secret + '/a.json: permission denied', run: null } }
  expect(await core.request('GET', '/v1/tasks')).toEqual({ error: { code: 'internal', message: 'open [运行目录]/a.json: permission denied', run: null } })
})

test('事件的内容不进窗口，只说哪几条被核心扣下', async () => {
  const at = { task_id: '', job_id: '', at: '2026-01-01T00:00:00Z' }
  const events = [{ ...at, seq: 1, type: 'exited', data: { estimate: '0.4321' } }, { ...at, seq: 2, type: 'exited', data: null }, { ...at, seq: 3, type: 'log_repaired', data: null }]
  const told = visible('/v1/events?after=0', { events }) as { events: { seq: number; withheld: boolean }[] }
  expect(told.events.map(e => [e.seq, e.withheld])).toEqual([[1, false], [2, true], [3, false]])
  expect(JSON.stringify(told)).not.toContain('0.4321')
  expect(visible('/v1/events?after=0', { events: null })).toEqual({ events: null })
})

test('启动失败的说明遮掉本机路径，保留原因', async () => {
  const where = { bin: '/Applications/工 具/ariadne', runs: secret, workspace: '/mnt/disk one/ws' }
  const said = async (text: string) => {
    const { proc } = await child()
    const pending = openCore(where).request('GET', '/v1/tree')
    if (text.startsWith('spawn')) proc.emit('error', Object.assign(Error(text), { code: 'ENOENT' }))
    else {
      proc.stderr.write(text)
      await new Promise(setImmediate)
      proc.emit('close', 2)
    }
    return pending.then(() => '', (e: Error) => e.message)
  }
  expect(await said('spawn ' + where.bin + ' ENOENT')).toBe('spawn [核心程序] ENOENT')
  expect(await said('无法打开工作区: open ' + where.workspace + ': permission denied')).toBe('无法打开工作区: open [工作区]: permission denied')
  expect(await said('open /home/a b/c d.json: no such file or directory')).toBe('open [路径]: no such file or directory')
  expect(await said('读不到“/private/tmp/x/token”，SYNTHETIC_API_KEY 没有设置')).toBe('读不到“[路径]”，[已隐藏] 没有设置')
  expect(await said('invalid token in core.json')).toBe('invalid token in core.json')
  expect(await said('运行目录与工作区不能相同或互相包含')).toBe('运行目录与工作区不能相同或互相包含')
  expect(await said('listen tcp 127.0.0.1:80: bind: address already in use')).toContain('127.0.0.1:80: bind: address already in use')
})

test('只有连线被拒或启动失败才算核心不在', async () => {
  const list = async (fail: unknown) => {
    const { proc } = await child()
    vi.stubGlobal('fetch', vi.fn(async () => { throw fail }))
    const core = openCore({ bin: 'ariadne', runs: 'r', workspace: 'w' })
    proc.stdout.write(JSON.stringify(address) + '\n')
    return core.work().then(() => 'read', (e: { gone?: boolean }) => !!e.gone)
  }
  const refused = Object.assign(TypeError('fetch failed'), { cause: { code: 'ECONNREFUSED' } })
  expect(await list(refused)).toBe(true)
  expect(await list(new DOMException('timeout', 'TimeoutError'))).toBe(false)
  expect(await list(Object.assign(TypeError('fetch failed'), { cause: { code: 'ECONNRESET' } }))).toBe(false)
  // A core that is just ending drops the connection before it refuses new ones.
  const { proc } = await child()
  vi.stubGlobal('fetch', vi.fn().mockRejectedValue(refused).mockRejectedValueOnce(Object.assign(TypeError('fetch failed'), { cause: { code: 'UND_ERR_SOCKET' } })))
  const ending = openCore({ bin: 'ariadne', runs: 'r', workspace: 'w' })
  proc.stdout.write(JSON.stringify(address) + '\n')
  await expect(ending.work()).rejects.toMatchObject({ gone: true })
  const failed = await child()
  const core = openCore({ bin: 'ariadne', runs: 'r', workspace: 'w' })
  failed.proc.emit('close', 2)
  await expect(core.work()).rejects.toMatchObject({ gone: true })
  const odd = await child()
  const unclear = openCore({ bin: 'ariadne', runs: 'r', workspace: 'w' })
  odd.proc.stdout.write('bad\n')
  await expect(unclear.work()).rejects.not.toHaveProperty('gone')
})

test('读科技树逾时后重接失败，关窗时问的仍是上次答复过的核心', async () => {
  const made = [{ request: vi.fn() }, { request: vi.fn() }, { request: vi.fn() }]
  let n = 0
  const core = connection(() => made[n++])
  expect(core.last()).toBeUndefined()
  made[0].request.mockResolvedValueOnce('tree').mockRejectedValue(Error('timeout'))
  await core.request('GET', '/v1/tree')
  await expect(core.request('GET', '/v1/tree')).rejects.toThrow('timeout')
  expect(core.last()).toBe(made[0])
  made[1].request.mockRejectedValue(Object.assign(Error('启动失败'), { gone: true }))
  await expect(core.request('GET', '/v1/tree')).rejects.toThrow('启动失败')
  expect(n).toBe(2)
  expect(core.last()).toBe(made[0])
  // A core that answers takes its place.
  made[2].request.mockResolvedValue('tree')
  await core.request('GET', '/v1/tree')
  expect(core.last()).toBe(made[2])
})

test('核心原文里超出精确范围的整数，读进来后认得出来', async () => {
  const text = (n: string) => '{"config":{"version":1,"studies":{"t02":{"cost":' + n + '}}}}'
  const read = async (n: string) => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(text(n))))
    return inexact(await requestCore(address, 'GET', '/v1/budget?study=t01&synthetic=true'))
  }
  expect(await read('9007199254740991')).toEqual([])
  for (const n of ['9007199254740992', '9007199254740993', '9007199254740995', '9223372036854775807', '-9007199254740993']) {
    expect(await read(n), n).toEqual(['config · 研究 · t02 · 费用'])
  }
})
