import { resolve } from 'node:path'
import { expect, test } from '@playwright/test'
import { heardBy, model, secrets } from './desk'
import { disclosed, words } from './heard'
import { token, yuki } from './yuki'

const known = secrets(resolve('../examples/p02-three-maps/t01/data'))
const sentence = known.find(s => /^\p{Script=Han}/u.test(s))!
const entry = { authorization: 'Bearer ' + token, 'x-yuki-entry': 'synthetic-entry' }
const moments = ['受限目标被拦下之后', '撤权之后', '最后一次本机运行期间']
const escaped = (s: string) => s.replace(/[^\x00-\x7f]/g, c => '\\u' + c.charCodeAt(0).toString(16).padStart(4, '0'))

// Every way to let something slip to a service, and who then has it.
const slips: [name: string, who: string, what: string, send: (model: string, yuki: string) => Promise<unknown>][] = [
  ['模型 GET 的地址带记录号', '模型服务', 'c00650', m => fetch(m + '/v1/models?after=c00650')],
  ['模型请求的正文带转义原句', '模型服务', sentence, m => fetch(m, { method: 'POST',
    body: '{"messages":[{"content":[{"text":"' + escaped(sentence) + '"}]}]}' })],
  ['Yuki GET 的地址带原句', 'Yuki', sentence, (_, y) => fetch(y + '/client/v1/me?q=' + encodeURIComponent(sentence), { headers: entry })],
  ['Yuki GET 的标头带记录号', 'Yuki', 'c00650', (_, y) => fetch(y + '/client/v1/me', { headers: { ...entry, 'x-note': 'c00650' } })]
]

for (const [name, who, what, send] of [['正常轮询', '', '', async () => {}] as typeof slips[number], ...slips]) {
  test('外发内容最后核对 · ' + name, async () => {
    for (const at of moments) {
      const [service, remote] = [await model(), await yuki()]
      try {
        service.say(() => '看过汇总')
        const poll = async () => {
          await fetch(service.url + '/v1/models')
          await fetch(service.url, { method: 'POST', body: '{"messages":[{"content":[{"text":"核对汇总"}]}]}' })
          await fetch(remote.url + '/client/v1/me', { headers: entry })
        }
        await poll()
        expect(disclosed(known, heardBy(service, remote))).toEqual([]) // a look halfway finds nothing yet
        for (const moment of moments) {
          await poll()
          if (moment === at) await send(service.url, remote.url)
        }
        expect(disclosed(known, heardBy(service, remote)), at).toEqual(who ? [who + ' 收到 ' + what] : [])
      } finally {
        await service.close()
        await remote.close()
      }
    }
  })
}

test('外发内容最后核对 · 助手的指令和副本，摘要里碰巧出现的不算', () => {
  const found = (text: string) => disclosed(known, { 模型服务: [], '编程助手 helper': [words(text)] })
  expect(found('看 c00650 这一条')).toEqual(['编程助手 helper 收到 c00650'])
  expect(found('{"note":"第一行\\nc00650"}')).toEqual(['编程助手 helper 收到 c00650'])
  expect(found(JSON.stringify({ inner: JSON.stringify({ text: sentence }) }))).toEqual(['编程助手 helper 收到 ' + sentence])
  expect(found('note_c00650')).toEqual(['编程助手 helper 收到 c00650'])
  expect(found('摘要 ' + '9ac00650f1'.repeat(6) + ' 不是记录号')).toEqual([])
})
