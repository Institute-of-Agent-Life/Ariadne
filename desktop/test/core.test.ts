import { afterEach, expect, test, vi } from 'vitest'
import { handshake, options, requestCore, startCore } from '../src/main/core'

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

test('完整首行前不发请求，核心关闭后停止转发，退出时关闭管道并发 SIGTERM', async () => {
  const { PassThrough } = await import('node:stream')
  const { EventEmitter } = await import('node:events')
  const proc = Object.assign(new EventEmitter(), {
    pid: 123, stdin: new PassThrough(), stdout: new PassThrough(), stderr: new PassThrough(), kill: vi.fn()
  })
  const { spawn } = await import('node:child_process')
  vi.mocked(spawn).mockReturnValueOnce(proc as unknown as ReturnType<typeof spawn>)
  const send = vi.fn().mockResolvedValue(new Response(JSON.stringify({ studies: [], unassigned: [] })))
  vi.stubGlobal('fetch', send)
  const core = startCore({ bin: 'ariadne', runs: 'r', workspace: 'w' })
  expect(spawn).toHaveBeenCalledWith('ariadne', ['serve', '-runs', 'r', '-workspace', 'w'])
  const pending = core.request('GET', '/v1/tree')
  proc.stdout.write(JSON.stringify(address))
  expect(send).not.toHaveBeenCalled()
  proc.stdout.write('\n')
  expect(await pending).toEqual({ studies: [], unassigned: [] })
  core.stop()
  expect(proc.stdin.writableEnded).toBe(true)
  expect(proc.kill).toHaveBeenCalledWith('SIGTERM')
  proc.emit('close', 0)
  await expect(core.request('GET', '/v1/tree')).rejects.toThrow('核心已退出')
  expect(send).toHaveBeenCalledTimes(1)
})

test('显式回环 HTTP 默认端口有效', async () => {
  const local = { ...address, url: 'http://127.0.0.1:80' }
  expect(handshake(JSON.stringify(local))).toEqual(local)
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('{}')))
  expect(await requestCore(local, 'GET', '/v1/tree')).toEqual({})
})
