import { spawn } from 'node:child_process'
import { createInterface } from 'node:readline'

export function options(args: string[], env: NodeJS.ProcessEnv) {
  function read(name: string) {
    const flag = args.findIndex(arg => new RegExp('^-{0,2}' + name + '(=|$)').test(arg))
    const value = flag < 0 ? env[name] : args[flag].includes('=')
      ? args[flag].slice(args[flag].indexOf('=') + 1) : args[flag + 1]
    if (!value || /^--?ARIADNE_/.test(value)) throw Error('缺少 ' + name)
    return value
  }
  return { bin: read('ARIADNE_BIN'), runs: read('ARIADNE_RUNS'), workspace: read('ARIADNE_WORKSPACE') }
}

interface Address { url: string; token: string }

export function handshake(line: string): Address {
  try {
    const { url, token } = JSON.parse(line)
    if (typeof url === 'string' && /^http:\/\/(127\.0\.0\.1|\[::1\]):[1-9]\d{0,4}$/.test(url) &&
        Number(url.slice(url.lastIndexOf(':') + 1)) <= 65535 &&
        typeof token === 'string' && /^[a-f0-9]{64}$/i.test(token)) {
      return { url, token }
    }
  } catch { /* Never forward the startup line to the renderer. */ }
  throw Error('核心握手无效')
}

const readPath = /^\/v1\/(tree|selections(\/[^/?#]+)?|runs\/[^/?#]+\/(maps|coefficient|(units|records)\/[^/?#]+|trace\?[^#]+))$/

export async function requestCore(address: Address, method: string, path: string, body?: unknown) {
  if (typeof path !== 'string' || !(method === 'GET' && readPath.test(path) ||
      method === 'POST' && ['/v1/locate', '/v1/selections'].includes(path)) ||
      new URL(path, address.url).href !== new URL(address.url).origin + path) throw Error('接口路径或方法无效')
  const response = await fetch(address.url + path, {
    method, redirect: 'error', signal: AbortSignal.timeout(60_000),
    headers: { Authorization: 'Bearer ' + address.token, 'Content-Type': 'application/json' },
    body: method === 'POST' ? JSON.stringify(body) : undefined
  })
  return response.json()
}

export function startCore({ bin, runs, workspace }: ReturnType<typeof options>) {
  const child = spawn(bin, ['serve', '-runs', runs, '-workspace', workspace])
  let diagnostic = ''
  let closed = false
  function stop() {
    if (!closed && child.pid && !child.killed) {
      child.stdin.end()
      child.kill('SIGTERM')
    }
  }
  child.stderr.setEncoding('utf8').on('data', text => {
    diagnostic = (diagnostic + text).slice(-4096)
  })
  const ready = new Promise<Address>((resolve, reject) => {
    const lines = createInterface({ input: child.stdout })
    const timer = setTimeout(() => {
      reject(Error('核心启动超时'))
      stop()
    }, 15000)
    lines.once('line', line => {
      clearTimeout(timer)
      try { resolve(handshake(line)) } catch (error) { reject(error); stop() }
    })
    child.once('error', reject)
    child.once('close', (code, signal) => {
      closed = true
      clearTimeout(timer)
      reject(Error(diagnostic.trim().replace(/[a-f0-9]{64}/gi, '[已隐藏]') || '核心退出 ' + (code ?? signal)))
    })
  }).catch((error: Error) => error)
  return {
    stop,
    async request(method: string, path: string, body?: unknown) {
      const address = await ready
      if (address instanceof Error) throw address
      if (closed) throw Error('核心已退出')
      return requestCore(address, method, path, body)
    }
  }
}
