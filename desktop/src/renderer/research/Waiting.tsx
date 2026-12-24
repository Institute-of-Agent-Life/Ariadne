import { useEffect, useState, useSyncExternalStore } from 'react'
import { asked, leanings, type Leaning, type StudyId } from '../../research'
import { drop, ofResearch, useUnanswered, type Kept } from '../desk/requests'
import { belongs, brings, placeOf, request, shownNow, studyOf, watchShown, type Place } from './asking'
import { naming } from './fields'
import { editions } from './words'

const files = (x: unknown) => naming((x as { name: string }[] | null ?? []).map(f => f.name))
const kinds: Record<string, string> = { starts: '研究的起点', ideas: '想法', directions: '方向' }
// What a request is for, about which study, and the first of its words.
function named(k: Kept) {
  const { path, body, names = [] } = k, { study, use } = placeOf(k), [kind] = path.split('/')
  const what = brings(k) ? '导入文献' : use === 'files' ? '登记资料' : kinds[kind] ? (use === 'revise' ? '修改' : '新建') + kinds[kind] : '文献'
  const words = path === 'ideas' ? body.text : path === 'directions' ? (body.explanations as { text: string }[]).map(e => e.text).join(' / ') : use === 'files' ? files(body.files)
    : brings(k) ? naming(names) + (body.title ? '《' + body.title + '》' : '') : body.original
  return [what, '研究 ' + study?.id + '（' + (study?.synthetic ? '合成样例' : '真实研究') + '）', ...words ? [words] : []].join(' · ')
}
// The rest of what it would write, so that nobody has to guess which one it is.
function content({ path, body }: Kept) {
  const p = body.phenomenon as { scene: string; observation: string; falsifiers: string[] } | null, q = body.question as Record<string, string | null> | null
  const list = (x: unknown, name: string) => ((x ?? []) as { text: string }[]).map((e): [string, unknown] => [name, e.text])
  const rows: [string, unknown][] = path === 'starts' ? [['原话', body.original], ...Object.entries(asked).map(([k, name]): [string, unknown] => [name, q?.[k]]),
    ['看到了什么', p?.observation], ['场景', p?.scene], ['看到就说明不对', p?.falsifiers.join('；')], ['资料', files(body.data)]]
    : path === 'ideas' ? [['想法', body.text], ['打算', leanings[body.kind as Leaning]]]
      : path === 'directions' ? [...list(body.explanations, '解释'), ...list(body.observations, '观测'), ['什么时候停下', body.stop_when]]
        : path === 'library/sources' ? [['题名', body.title], ['版本', editions[String(body.edition)]]]
          : path === 'library/searches' ? [['数据库', body.library], ['检索式', body.query]] : []
  const base = Number(body.base_version)
  return [...base ? [['按哪一版改', 'v' + base] as [string, unknown]] : [], ...rows].filter(([, x]) => x)
}
const ended = ({ path }: Kept) => path.startsWith('library/uploads') ? '文件还没有登记成文献，请重新选择它再导入' : '核心已确认'

// These only keep what the researcher wrote or chose. Anything that could cost
// money, such as a search, is never sent again without the researcher.
const free = /^(starts(\/[^/]+\/files)?|ideas|directions|library\/sources|library\/uploads(\/[^/]+\/finish)?)$/

// What an earlier window sent without hearing back. The same request takes
// effect only once, so a new window asks again by itself. A form on screen tells of
// its own request. Every other one is listed here, whatever else is open.
export function Waiting({ read }: { read: (study: StudyId) => Promise<void> }) {
  const open = useUnanswered().filter(ofResearch)
  const shown = JSON.parse(useSyncExternalStore(watchShown, shownNow)) as Place[]
  const [ends, setEnds] = useState<{ id: string; text: string }[]>([])
  async function again(k: Kept) {
    try {
      await request(k)
      setEnds(old => [...old, { id: k.id, text: named(k) + ' · ' + ended(k) }])
      await read(studyOf(k))
    } catch (e) {
      if ((e as { code?: string }).code === 'stale') await read(studyOf(k))
      if ((e as { answered?: boolean }).answered) setEnds(old => [...old, { id: k.id, text: named(k) + ' · 没有接受 · ' + (e as Error).message }])
    }
  }
  useEffect(() => { for (const k of open) if (!k.flying && free.test(k.path)) void again(k) }, [])
  const left = open.filter(k => !k.flying && !shown.some(at => belongs(k, at)))
  if (!left.length && !ends.length) return null
  return <section className="warning" role="status" data-testid="start-waiting">
    {left.map(k => {
      const rows = content(k)
      return <div key={k.id} data-testid="start-waiting-one"><p>{named(k)} · 没有收到答复，不知道核心是否已经接下。</p>
        {!!rows.length && <details><summary>当时送出的内容</summary>{rows.map(([name, x], i) => <p key={i}><small>{name}</small> {String(x)}</p>)}</details>}
        <button onClick={() => again(k)}>用原请求再问一次</button>
        <button title="核心如果已经接下，内容仍会保存" onClick={() => drop(k.id)}>不再追问</button></div>
    })}
    {ends.map(e => <p key={e.id}>{e.text} <button onClick={() => setEnds(ends.filter(x => x !== e))}>知道了</button></p>)}
  </section>
}
