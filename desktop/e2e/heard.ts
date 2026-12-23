import type { IncomingMessage } from 'node:http'

// One request as a service got it. The address and the body stay apart, because
// each has its own way to write a sentence down.
export interface Heard { method: string; url: string; headers: string[]; body: string }

// hear keeps a request from its first line on, before anything is decided about
// it, also one that breaks off or gets no answer.
export async function hear(request: IncomingMessage, all: Heard[]) {
  request.setEncoding('utf8') // a character can be split between two parts
  const heard = { method: request.method!, url: request.url!, headers: request.rawHeaders, body: '' }
  all.push(heard)
  for await (const part of request) heard.body += part
  return heard
}

// words is what a text says to a reader: the text itself, every string of the
// JSON in it, however deep, and all of it once more without escapes.
export function words(text: string): string {
  const said = (v: unknown): string[] => typeof v === 'string' ? [v, ...inside(v)] : v && typeof v === 'object' ? Object.entries(v).flat().flatMap(said) : []
  const inside = (s: string): string[] => { try { return said(JSON.parse(s)) } catch { return [] } }
  const all = [text, ...inside(text)].join('\n')
  return all + '\n' + all.replace(/\\+u([\da-f]{4})/gi, (_, code: string) => String.fromCharCode(parseInt(code, 16))).replace(/\\+[nrt]/g, ' ')
}

const address = (url: string) => { try { return decodeURIComponent(url.replaceAll('+', ' ')) } catch { return url } }
// Node reads headers as Latin-1.
export const told = ({ url, headers, body }: Heard) =>
  [url, address(url), ...headers, ...headers.map(h => Buffer.from(h, 'latin1').toString()), body].map(words).join('\n')

// What each receiver got until now, every text as told or words gives it.
export type Received = { [who: string]: string[] }

// disclosed names each receiver with what it should not have got. Digests and
// random ids go first, because one of them can contain a record number by chance.
export const disclosed = (secrets: string[], got: Received) => Object.entries(got).flatMap(([who, texts]) => {
  const all = texts.join('\n').replace(/[\da-f-]{32,}/gi, ' ')
  return secrets.filter(s => all.includes(s)).map(s => who + ' 收到 ' + s)
})
