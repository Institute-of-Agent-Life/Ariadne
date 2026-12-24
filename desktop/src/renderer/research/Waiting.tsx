import { useEffect, useState } from 'react'
import type { StudyId } from '../../research'
import { ask, drop, ofResearch, useUnanswered, type Kept } from '../desk/requests'
import { naming } from './fields'
import { settled, studyOf } from './writes'

const named = ({ path, body, names = [] }: Kept) => {
  if (path === 'ideas') return '想法 · ' + body.text
  if (path === 'directions') return '方向 · ' + (body.explanations as { text: string }[]).map(e => e.text).join(' / ')
  if (path === 'library/searches') return '检索 · ' + body.query
  if (path === 'library/passages') return '摘录 · ' + body.quote
  if (path === 'library/claims') return '主张 · ' + body.text
  if (/^starts\/.+\/files$/.test(path)) return '登记资料 · ' + naming((body.files as { name: string }[]).map(f => f.name))
  if (path.startsWith('library/uploads')) return '导入文献 · ' + naming(names)
  if (path === 'library/sources') return (names.length ? '导入文献 · ' + naming(names) : '书目 · ') + '《' + body.title + '》'
  if (path === 'library/alignments') return '对齐表'
  if (path === 'library/reviews') return '复核 · ' + body.reason
  if (path.endsWith('/adopt')) return '采纳主张 · ' + body.reason
  if (path.endsWith('/status')) return '更正或撤稿 · ' + body.reason
  if (path.endsWith('/screening')) return '检索结果的筛选'
  if (path !== 'starts') return '文献 · ' + studyOf({ body } as Kept).id
  return '研究的起点 · ' + (body.original || studyOf({ body } as Kept).id)
}
const ended = ({ path }: Kept) => path.startsWith('library/uploads') ? '文件还没有登记成文献，请重新选择它再导入' : '核心已确认'

// These only keep what the researcher wrote or chose. Anything that could cost
// money, such as a search, is never sent again without the researcher.
const free = /^(starts(\/[^/]+\/files)?|ideas|directions|library\/(sources|passages|claims|alignments)|library\/uploads(\/[^/]+\/finish)?)$/

// What an earlier window sent without hearing back. The same request takes
// effect only once, so a new window asks again by itself.
// The form that wrote an idea is still there and tells of it.
export function Waiting({ read, told }: { read: (study: StudyId) => Promise<void>; told: boolean }) {
  const open = useUnanswered().filter(ofResearch)
  const [mine] = useState(() => open.map(k => k.id))
  const [ends, setEnds] = useState<{ id: string; text: string }[]>([])
  async function again(k: Kept) {
    try {
      await ask(k)
      settled(k)
      setEnds(old => [...old, { id: k.id, text: named(k) + ' · ' + ended(k) }])
      await read(studyOf(k))
    } catch (e) {
      if ((e as { code?: string }).code === 'stale') await read(studyOf(k))
      if ((e as { answered?: boolean }).answered) setEnds(old => [...old, { id: k.id, text: named(k) + ' · 没有接受 · ' + (e as Error).message }])
    }
  }
  useEffect(() => { for (const k of open) if (!k.flying && free.test(k.path)) void again(k) }, [])
  const left = open.filter(k => !k.flying && (!free.test(k.path) || !told && (k.path !== 'ideas' || mine.includes(k.id))))
  if (!left.length && !ends.length) return null
  return <section className="warning" role="status" data-testid="start-waiting">
    {left.map(k => <p key={k.id}>{named(k)} · 没有收到答复，不知道核心是否已经接下。
      <button onClick={() => again(k)}>用原请求再问一次</button>
      <button title="核心如果已经接下，内容仍会保存" onClick={() => drop(k.id)}>不再追问</button></p>)}
    {ends.map(e => <p key={e.id}>{e.text} <button onClick={() => setEnds(ends.filter(x => x !== e))}>知道了</button></p>)}
  </section>
}
