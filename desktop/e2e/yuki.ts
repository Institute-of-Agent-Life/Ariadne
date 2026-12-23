import { createHash } from 'node:crypto'
import { createServer, type ServerResponse } from 'node:http'
import type { AddressInfo } from 'node:net'
import { hear, type Heard } from './heard'

export const token = 'synthetic-yuki-0123456789'
interface Work { state: string; revision: number; active: boolean }
interface Sent { request_id: string; text: string; attachments: unknown[]; agent_target: { input_version: string } }

// Python writes the payload with sorted keys and ASCII escapes. The core has to
// agree with it.
const digest = (v: unknown) => createHash('sha256').update(JSON.stringify(v)
  .replace(/[\u007f-\uffff]/g, c => '\\u' + c.charCodeAt(0).toString(16).padStart(4, '0'))).digest('hex')

// A Yuki service on this machine. It keeps every request that reaches it, what
// it accepted by request id, and what a real one would not know.
export async function yuki() {
  const accepted = new Map<string, Sent>()
  const heard: Heard[] = []
  let admitted = 0
  const strange: string[] = []
  const works = new Map<string, Work>([['w1', { state: 'succeeded', revision: 2, active: false }]])
  let events: object[] = []
  let line: 'up' | 'down' | 'drops' | 'strays' = 'up'
  const content = (id: string) => 'synthetic result of ' + id + '\n'
  const server = createServer(async (request, response: ServerResponse) => {
    const { body } = await hear(request, heard)
    if (line === 'down') return void request.socket.destroy()
    const url = new URL(request.url!, 'http://localhost')
    const path = url.pathname
    const reply = (v: object, status = 200) => void response.writeHead(status, { 'content-type': 'application/json' }).end(JSON.stringify(v))
    if (request.headers.authorization !== 'Bearer ' + token || request.headers['x-yuki-entry'] !== 'synthetic-entry') {
      strange.push('no credentials ' + path)
      return reply({ error: 'unauthorized' }, 401)
    }
    const [, id, rest] = /^\/client\/v1\/works\/([^/]+)(\/\w+)?$/.exec(path) ?? []
    const work = works.get(id)
    const shown = (id: string, w: Work) => ({ work_id: id, reason: null, ...w })
    if (request.method === 'GET' && path === '/client/v1/me') {
      return reply({ person_id: 'person-1', request_person_id: 'requester-1', binding_id: 'synthetic-entry', conversation_id: 'chat-1', added_later: true })
    }
    if (request.method === 'POST' && path === '/client/v1/messages') {
      const sent = JSON.parse(body) as Sent
      const replay = accepted.has(sent.request_id)
      if (!replay) {
        accepted.set(sent.request_id, sent)
        admitted++
      }
      if (line === 'drops') { line = 'down'; return void request.socket.destroy() }
      const conversation_id = line === 'strays' ? 'chat-2' : 'chat-1'
      return reply({ event_id: 'event-1', conversation_id, replay })
    }
    if (request.method === 'GET' && path.startsWith('/client/v1/requests/')) {
      const sent = accepted.get(path.slice('/client/v1/requests/'.length))
      if (!sent) return reply({ error: 'not_found' }, 404)
      return reply({ operation: 'message', target: null, agent_target: sent.agent_target,
        payload_hash: digest(['message', null, { attachments: sent.attachments, text: sent.text }]),
        turn: { state: 'ended', outcome: 'reply' }, works: [...works].map(([id, w]) => shown(id, w)),
        input_disposition: 'open', adopted_work: null })
    }
    if (request.method === 'GET' && work && !rest) {
      return reply({ ...shown(id, work), artifact: { id: 'report-' + id, sha256: createHash('sha256').update(content(id)).digest('hex') } })
    }
    if (request.method === 'GET' && work && rest === '/steps') return reply({ steps: [{ operation_id: 'op-' + id }] })
    if (request.method === 'GET' && path.startsWith('/agents/v1/operations/op-')) {
      return reply({ operation_id: path.split('/').at(-1), device_id: 'device-1', instance_id: 'instance-1',
        input_version: [...accepted.values()].at(-1)!.agent_target.input_version })
    }
    if (request.method === 'GET' && path.startsWith('/client/v1/artifacts/report-')) return reply({ content: content(path.split('report-')[1]) })
    if (request.method === 'GET' && path === '/client/v1/conversations/notes/events') {
      return reply({ events: url.searchParams.get('after') ? [] : events })
    }
    strange.push(request.method + ' ' + path)
    reply({ error: 'not_found' }, 404)
  })
  await new Promise<void>(ready => server.listen(0, '127.0.0.1', ready))
  const asked = '/client/v1/requests/'
  const posts = () => heard.filter(h => h.method === 'POST')
  const questions = () => heard.filter(h => h.method === 'GET' && h.url.startsWith(asked))
  return {
    accepted, heard, strange, works, url: 'http://127.0.0.1:' + (server.address() as AddressInfo).port,
    posts: () => posts().length,
    // Every try counts, also one that got no answer. The service lets a request
    // in once, and a repeated one keeps its id.
    sent: () => ({ attempts: posts().length, admitted, ids: new Set(posts().map(h => /"request_id":"([^"]*)"/.exec(h.body)?.[1])).size }),
    queries: () => questions().length,
    asked: () => [...new Set(questions().map(h => h.url.slice(asked.length)))],
    pages: () => heard.filter(h => h.url.startsWith('/client/v1/conversations/')).length,
    // drops takes the next message and is gone before it answers. strays names
    // another conversation in its receipts.
    line(state: typeof line) { line = state },
    // What the researcher wrote into the conversation, in order.
    wrote(...texts: [id: string, text: string][]) {
      events = texts.map(([event_id, text]) => ({ event_id, direction: 'inbound', author: 'person', person_id: 'requester-1',
        binding_id: 'elsewhere', text, attachments: [] }))
    },
    close: () => new Promise(done => { server.close(done); server.closeAllConnections() })
  }
}
