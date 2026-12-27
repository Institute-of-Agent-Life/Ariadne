import { unwrap } from '../api'
import type { Intent } from '../branch'
import { unfinished, type Job, type Task, type Work } from '../desk'
import { hide, visible } from './visible'
import { spawn } from 'node:child_process'
import { createHash } from 'node:crypto'
import { realpathSync } from 'node:fs'
import { resolve } from 'node:path'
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

// The page keeps drafts and requests without an answer, and sends some of them
// again. They belong to one workspace, so each has a storage of its own.
export function storage(args: string[], env: NodeJS.ProcessEnv) {
  let workspace
  try { workspace = options(args, env).workspace } catch { return undefined } // the page tells what is missing
  try { workspace = realpathSync.native(workspace) } catch { workspace = resolve(workspace) }
  return 'persist:' + createHash('sha256').update(workspace).digest('hex').slice(0, 32)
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

const branchRead = /^\/v1\/(judgments\?selection=sel-[a-f0-9]{32}|runs\/[^/?#]+\/levers|proposals(\/prop-[a-f0-9]{32}(\/previews\/[1-9]\d*)?)?|sweeps\/sweep-[a-z0-9]+|refusals|adoptions)$/
const branchWrite = /^\/v1\/(contrast(\/verify)?|bounds|judgments|proposals|proposals\/prop-[a-f0-9]{32}\/(previews|runs)|sweeps|sweeps\/sweep-[a-z0-9]+\/runs|adoptions)$/

const id = '[A-Za-z0-9][A-Za-z0-9._-]{0,127}'
// A study that is there already, and what the literature of one holds, may have any
// name that the core allows. A real study and a synthetic one can have the same.
const known = '[A-Za-z0-9][A-Za-z0-9._-]{0,199}'
const kind = 'synthetic=(true|false)'
const deskRead = RegExp(`^/v1/((tasks|jobs|drafts|egress|code-changes|code-grants)/${id}|(jobs|drafts)\\?task=${id}|core|tasks|jobs|drafts|channels(\\?study=${known}&${kind})?|ideas|acceptance|policy/${known}\\?${kind}|budget\\?study=${known}&${kind}(&channel=${id})?|grant-objects/${id}\\?study=${known}(&selection=${id})?|events\\?after=\\d{1,15})$`)
const deskWrite = RegExp(`^/v1/(tasks|delegations|drafts|tasks/${id}/(inputs|pause|resume|stop|takeover|handback)|jobs/${id}/(stop|pause|resume|resolve|review)|channels/${id}/(probe|capability|ideas))$`)

const study = `study=${known}&${kind}`
const version = '&version=[1-9]\\d{0,8}'
const researchRead = RegExp(`^/v1/(starts|(starts|directions|library/(sources|passages|claims|alignments))\\?${study}(&id=${known}(${version})?)?|ideas\\?${study}` +
  `|library/(reviews|searches|databases)\\?${study}|library/passages/${known}/numbers\\?${study}(${version})?|library/sources/${known}/pages/[1-9]\\d{0,5}\\?${study}&part=(text|image)(${version})?` +
  `|library/sources/${known}/changes\\?${study}&from=${known}(&from_version=[1-9]\\d{0,8})?(${version})?)$`)
const researchWrite = RegExp(`^/v1/(starts|starts/${known}/files|ideas|directions|library/uploads|library/uploads/upload-[a-f0-9]{32}/finish` +
  `|library/(sources|passages|claims|alignments|reviews|searches)|library/sources/${known}/status|library/claims/${known}/adopt|library/searches/${id}/screening)$`)
const chunks = /^\/v1\/library\/uploads\/upload-[a-f0-9]{32}\/chunks$/

// A decision that widens what others may do names only its object and content.
const phrases: [RegExp, string][] = [
  [RegExp(`^/v1/policy/${known}$`), '我確認這份策略'],
  [/^\/v1\/budget$/, '我確認這份額度與價格'],
  [/^\/v1\/budget\/confirm$/, '我接受這次費用'],
  [RegExp(`^/v1/jobs/${id}/resume$`), '我批准繼續這項工作']
]
function confirmation(path: string, given: unknown) {
  const phrase = phrases.find(([pattern]) => pattern.test(path))?.[1]
  const { request_id, body } = (given ?? {}) as { request_id?: unknown; body?: unknown }
  if (!phrase || !body || typeof body !== 'object') throw Error('确认内容无效')
  return { request_id, body: { ...body, confirm: phrase } }
}
// Without the phrase the core refuses. A plain resume of a held process has none.
const confirms = (given: unknown) => 'confirm' in Object((given as { body?: unknown } | undefined)?.body)

// The existing preload exposes one function. A confirmation intent has no URL,
// HTTP method, arbitrary authorization items, limit or confirmation phrase.
function authorization(id: string, intent: Intent) {
  const digest = /^[a-f0-9]{64}$/
  if (!/^[a-f0-9]{32}$/.test(id) || typeof intent?.note !== 'string' ||
      ('sweep' in intent) === ('proposals' in intent)) throw Error('授权范围无效')
  let items
  if ('sweep' in intent) {
    const s = intent.sweep
    if (!/^sweep-[a-z0-9]+$/.test(s.id) || !digest.test(s.digest)) throw Error('扫描绑定无效')
    items = [{ sweep: s.id, sweep_sha256: s.digest }]
  } else {
    const list = intent.proposals
    if (!Array.isArray(list) || !list.length || new Set(list.map(p => p.id)).size !== list.length) {
      throw Error('请选择不同提案')
    }
    items = list.map(p => {
      if (!/^prop-[a-f0-9]{32}$/.test(p.id) || !digest.test(p.digest) || !digest.test(p.base) ||
          !Number.isSafeInteger(p.version) || p.version < 1) throw Error('提案绑定无效')
      return { proposal: p.id, content_sha256: p.digest, base_run_sha256: p.base, version: p.version }
    })
  }
  return { request_id: id, items, note: intent.note, confirm: '我授权运行这些提案' }
}

// These answer only after a script, a program or a model did.
const slow = /^\/v1\/(library\/(uploads|sources|searches)$|library\/sources\/[^/]+\/pages\/|library\/uploads\/[^/]+\/finish$|sweeps|contrast|proposals|delegations|channels\/|jobs\/[^/]+\/(resume|review)|budget\/confirm)/

export async function requestCore(address: Address, method: string, path: string, body?: unknown, wait = slow.test(path) ? 600_000 : 60_000) {
  if (typeof path !== 'string') throw Error('接口路径无效')
  if (method === 'AUTHORIZE') {
    body = authorization(path, body as Intent)
    method = 'POST'
    path = '/v1/authorizations'
  } else if (method === 'CONFIRM') {
    body = confirmation(path, body)
    method = 'POST'
  } else if (method === 'CHUNK' && chunks.test(path)) {
    method = 'POST' // read from a file by this process, never handed in by the page
  } else if (!(method === 'GET' && (readPath.test(path) || branchRead.test(path) || deskRead.test(path) || researchRead.test(path)) ||
      method === 'POST' && !confirms(body) &&
      (['/v1/locate', '/v1/selections'].includes(path) || branchWrite.test(path) || deskWrite.test(path) || researchWrite.test(path))) ||
      new URL(path, address.url).href !== new URL(address.url).origin + path) throw Error('接口路径或方法无效')
  const response = await fetch(address.url + path, {
    method, redirect: 'error', signal: AbortSignal.timeout(wait),
    headers: { Authorization: 'Bearer ' + address.token, 'Content-Type': 'application/json' },
    body: method === 'POST' ? JSON.stringify(body) : undefined
  })
  return response.json()
}

function alive(pid: number) {
  try { process.kill(pid, 0); return true } catch { return false }
}

// Only a refused connection and a failed start prove that there is no core.
const gone = (reason: string) => Object.assign(Error(reason), { gone: true })

// The core outlives the window. This command prints how to reach the one that
// serves the workspace and starts it only if there is none.
function attach(where: ReturnType<typeof options>) {
  const { bin, runs, workspace } = where
  const child = spawn(bin, ['serve', '-detach', '-runs', runs, '-workspace', workspace], { stdio: ['ignore', 'pipe', 'pipe'] })
  let diagnostic = ''
  child.stderr.setEncoding('utf8').on('data', text => {
    diagnostic = (diagnostic + text).slice(-4096)
  })
  return new Promise<Address>((resolve, reject) => {
    const timer = setTimeout(() => {
      child.kill('SIGTERM')
      reject(Error('核心启动超时'))
    }, 40_000)
    createInterface({ input: child.stdout }).once('line', line => {
      clearTimeout(timer)
      try { resolve(handshake(line)) } catch (error) { reject(error) }
    })
    child.once('error', error => { clearTimeout(timer); reject(gone(hide(error.message, where))) })
    child.once('close', (code, signal) => {
      clearTimeout(timer)
      const reason = hide(diagnostic.trim(), where) || '核心退出 ' + (code ?? signal)
      reject(code ? gone(reason) : Error(reason))
    })
  })
}

export function openCore(where: ReturnType<typeof options>) {
  const ready = attach(where).catch((error: Error) => error)
  async function ask(method: string, path: string, body?: unknown, wait?: number) {
    const address = await ready
    if (address instanceof Error) throw address
    try {
      return await requestCore(address, method, path, body, wait)
    } catch (error) {
      if ((error as { cause?: { code?: string } }).cause?.code === 'ECONNREFUSED') throw gone('核心已退出')
      throw error
    }
  }
  // The window waits for this before it goes, so it is not asked for long.
  async function look(path: string, tries = 5): Promise<unknown> {
    try {
      return await ask('GET', path, undefined, 10_000)
    } catch (error) {
      // A core that is ending drops its connections before it refuses new ones.
      if (!(error as { cause?: unknown }).cause || !tries) throw error
      await new Promise(next => setTimeout(next, 200))
      return look(path, tries - 1)
    }
  }
  return {
    async request(method: string, path: string, body?: unknown) {
      const reply = visible(path, await ask(method, path, body)) as { error?: { message?: unknown } } | null
      const text = reply?.error?.message
      return typeof text === 'string' ? { ...reply, error: { ...reply!.error, message: hide(text, where) } } : reply
    },
    async work(): Promise<Work[]> {
      const [tasks, jobs] = await Promise.all([look('/v1/tasks'), look('/v1/jobs')])
      return unfinished(unwrap<{ tasks: Task[] }>(tasks).tasks, unwrap<{ jobs: Job[] }>(jobs).jobs)
    },
    // Only a core that answers for itself is asked to end.
    async stop() {
      const address = await ready
      if (address instanceof Error) return
      const { pid } = await requestCore(address, 'GET', '/v1/core') as { pid: number }
      if (!Number.isSafeInteger(pid) || pid < 2) throw Error('核心没有说明自己的进程')
      process.kill(pid, 'SIGTERM')
      for (let i = 0; i < 100 && alive(pid); i++) await new Promise(next => setTimeout(next, 100))
    }
  }
}

// The next reading of the tree after a failed one looks for the core again. The
// one that answered last may still be at work, whatever becomes of that, so it
// is the one to be asked before the window goes.
export function connection<T extends { request(method: string, path: string, body?: unknown): Promise<unknown> }>(open: () => T) {
  let core: T | undefined
  let answered: T | undefined
  let lost = false
  return {
    last: () => answered ?? core,
    async request(method: string, path: string, body?: unknown) {
      if (!core || lost && path === '/v1/tree') {
        core = open()
        lost = false
      }
      const mine = core
      try {
        const reply = await mine.request(method, path, body)
        if (mine === core) answered = mine
        return reply
      } catch (error) {
        if (path === '/v1/tree') lost = true
        throw error
      }
    }
  }
}
