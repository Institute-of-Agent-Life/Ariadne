import { useEffect, useState, useSyncExternalStore } from 'react'
import type { Policy } from '../../desk'
import { relations, standings, type Excerpt, type Standing } from '../../library'
import { asked, leanings, type Leaning, type Ref, type StudyId } from '../../research'
import { agreedOn } from '../library/agreed'
import { drop, ofResearch, useUnanswered, type Kept } from '../desk/requests'
import { alsoRead, belongs, brings, placeOf, request, shownNow, studyOf, watchShown, type Place } from './asking'
import { naming } from './fields'
import { editions } from './words'

const files = (x: unknown) => naming((x as { name: string }[] | null ?? []).map(f => f.name))
const kinds: Record<string, string> = { 'starts': '研究的起点', 'ideas': '想法', 'directions': '方向', 'library/sources': '书目', 'library/claims': '主张', 'library/alignments': '对齐表' }
const acts: Record<string, string> = { files: '登记资料', status: '更正或撤稿', adopt: '采纳主张', screening: '检索结果的筛选', passages: '摘录', searches: '检索', reviews: '复核', confirm: '确认检索的费用', resolve: '了结检索' }
// What a request is for, about which study, and the first of its words.
function named(k: Kept) {
  const { path, body, names = [] } = k, { study, use } = placeOf(k)
  const what = brings(k) ? '导入文献' : kinds[path] ? (use === 'revise' ? '修改' : '新建') + kinds[path] : path.startsWith('policy/') ? '允许检索文献库' : acts[path.split('/').at(-1)!] ?? '文献'
  const words = path === 'directions' ? (body.explanations as { text: string }[]).map(e => e.text).join(' / ') : path.endsWith('/files') ? files(body.files)
    : brings(k) ? naming(names) + (body.title ? '《' + body.title + '》' : '') : body.original ?? body.text ?? body.title ?? body.query ?? body.quote ?? body.reason
  return [what, '研究 ' + study?.id + '（' + (study?.synthetic ? '合成样例' : '真实研究') + '）', ...words ? [words] : []].join(' · ')
}
// The rest of what it would write, so that nobody has to guess which one it is.
function content(k: Kept) {
  const { path, body } = k
  const p = body.phenomenon as { scene: string; observation: string; falsifiers: string[] } | null, q = body.question as Record<string, string | null> | null
  const list = (x: unknown, name: string) => ((x ?? []) as { text: string }[]).map((e): [string, unknown] => [name, e.text])
  const refs = (x: unknown) => ((x ?? []) as Ref[]).map(r => r.id + ' v' + r.version).join('、')
  const kinds: Record<string, () => [string, unknown][]> = {
    'starts': () => [['原话', body.original], ...Object.entries(asked).map(([k, name]): [string, unknown] => [name, q?.[k]]),
      ['看到了什么', p?.observation], ['场景', p?.scene], ['看到就说明不对', p?.falsifiers.join('；')], ['资料', files(body.data)]],
    'ideas': () => [['想法', body.text], ['打算', leanings[body.kind as Leaning]]],
    'directions': () => [...list(body.explanations, '解释'), ...list(body.observations, '观测'), ['什么时候停下', body.stop_when]],
    'library/sources': () => [['题名', body.title], ['版本', editions[String(body.edition)]], ['作者', (body.authors as string[] | null)?.join('、')], ['年份', body.year], ['刊物', body.venue], ['DOI', body.doi]],
    'library/searches': () => [['数据库', body.library], ['学科', body.discipline], ['检索式', body.query], ...Object.entries(body.filters ?? {})],
    'library/passages': () => [['原句', body.quote], ['文献', refs([body.source])], ['第几页', (body.loc as Excerpt['loc']).page]],
    'library/claims': () => [['主张', body.text], ['关系', relations[body.relation as keyof typeof relations]], ['依据', refs((body.passages as { ref: Ref }[]).map(p => p.ref))], ['边界', body.boundary]],
    'library/alignments': () => [['主张', refs(body.claims)], ...list(body.conflicts, '矛盾')],
    'library/reviews': () => [['复核的主张', refs([body.target])], ['结果', body.state === 'kept' ? '仍然成立' : '要改写'], ['理由', body.reason]],
    adopt: () => [['采纳的主张', path.split('/')[2]], ['理由', body.reason]],
    status: () => [['文献', path.split('/')[2]], ['发生了什么', standings[body.status as Standing]], ['依据', body.reason]],
    // Of a policy, the grant that the request adds is what the researcher decided.
    policy: () => { const g = (body.policy as Policy).grants?.at(-1), l = g?.object.runless?.libraries?.[0]; return [['数据库', l?.id], ['学科', l?.disciplines.join('、')], ['到什么时候', g && new Date(g.expires_at).toLocaleString('zh-CN')]] },
    'budget/confirm': () => [['检索', body.job_id], ['检索式', agreedOn(k)?.query], ['数据库', agreedOn(k)?.library], ['费用', body.amount === 0 ? '免费' : body.amount]],
    resolve: () => [['检索', path.split('/')[1]], ['供应方的编号', body.provider_id], ['实际费用', body.usage === null ? '没有找到账单，承担风险' : String(body.usage)], ['依据', body.reason]],
    screening: () => [['检索', path.split('/')[2]], ['决定了几条', (body.results as unknown[]).length]]
  }
  const base = Number(body.base_version), rows = (kinds[path] ?? kinds[path.startsWith('policy/') ? 'policy' : path.split('/').at(-1)!])?.() ?? []
  return [...base ? [['按哪一版改', 'v' + base] as [string, unknown]] : [], ...rows].filter(([, x]) => x)
}
const ended = ({ path }: Kept) => path.startsWith('library/uploads') ? '文件还没有登记成文献，请重新选择它再导入' : '核心已确认'

// These only keep what the researcher wrote or chose. Anything that could cost
// money, such as a search, is never sent again without the researcher.
const free = /^(starts(\/[^/]+\/files)?|ideas|directions|library\/(sources|passages|claims|alignments)|library\/uploads(\/[^/]+\/finish)?)$/

// What an earlier window sent without hearing back. The same request takes
// effect only once, so a new window asks again by itself. A form on screen tells of
// its own request. Every other one is listed here, whatever else is open.
export function Waiting({ read }: { read: (study: StudyId) => Promise<void> }) {
  const open = useUnanswered().filter(ofResearch)
  const shown = JSON.parse(useSyncExternalStore(watchShown, shownNow)) as Place[]
  const [ends, setEnds] = useState<{ id: string; text: string }[]>([])
  const reread = (study: StudyId) => Promise.all([read(study), ...[...alsoRead].map(f => f(study))])
  async function again(k: Kept) {
    try {
      await request(k)
      setEnds(old => [...old, { id: k.id, text: named(k) + ' · ' + ended(k) }])
      await reread(studyOf(k))
    } catch (e) {
      if ((e as { code?: string }).code === 'stale') await reread(studyOf(k))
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
        {k.held && <p className="lack">{k.held}</p>}
        <button onClick={() => again(k)}>用原请求再问一次</button>
        <button title="核心如果已经接下，内容仍会保存" onClick={() => drop(k.id)}>不再追问</button></div>
    })}
    {ends.map(e => <p key={e.id}>{e.text} <button onClick={() => setEnds(ends.filter(x => x !== e))}>知道了</button></p>)}
  </section>
}
