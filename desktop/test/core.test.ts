import { readFileSync } from 'node:fs'
import { afterEach, expect, test, vi } from 'vitest'
import { handshake, options, openCore, requestCore } from '../src/main/core'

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
    'channels', 'acceptance', 'egress/e-1', 'policy/t01', 'budget?study=t01', 'grant-objects/r1?study=t01&selection=sel-1']
  const writes = ['tasks', 'delegations', 'drafts', 'tasks/a/inputs', 'tasks/a/pause', 'tasks/a/resume', 'tasks/a/stop',
    'tasks/a/takeover', 'tasks/a/handback', 'jobs/j/stop', 'jobs/j/pause', 'jobs/j/resolve', 'jobs/j/review', 'channels/c/probe',
    'channels/c/capability', 'channels/c/ideas']
  for (const path of reads) await requestCore(address, 'GET', '/v1/' + path)
  for (const path of writes) await requestCore(address, 'POST', '/v1/' + path, {})
  expect(send).toHaveBeenCalledTimes(reads.length + writes.length)
  for (const path of ['events/stream', 'tasks/../core', 'jobs?task=a&x=1', 'tasks/a/inputs', 'grant-objects/r1']) {
    await expect(requestCore(address, 'GET', '/v1/' + path)).rejects.toThrow()
  }
  for (const path of ['core', 'jobs', 'channels', 'tasks/a', 'ideas']) {
    await expect(requestCore(address, 'POST', '/v1/' + path, {})).rejects.toThrow()
  }
  expect(send).toHaveBeenCalledTimes(reads.length + writes.length)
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
