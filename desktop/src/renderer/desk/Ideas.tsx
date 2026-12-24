import { useEffect, useState } from 'react'
import { api, studyKey } from '../../api'
import type { ProposalState } from '../../branch'
import { about, taskMark, type Acceptance, type Idea, type Place, type Query, type Task } from '../../desk'
import type { Lead } from './Drafts'
import { Chip, Problem } from './parts'
import { useAction } from './useDesk'

// What still needs the researcher. A question from a conversation is answered
// here only, because nothing is sent back.
function Open({ of, studyOf, tasks, lead, open }: { of: Query; tasks: Task[]; lead: Lead; open: (task: string) => unknown } & Pick<Place, 'studyOf'>) {
  const [proposals, setProposals] = useState<ProposalState[]>()
  const { error, run } = useAction()
  useEffect(() => { void run(async () => setProposals((await api<{ proposals: ProposalState[] | null }>('proposals')).proposals ?? [])) }, [])
  const waiting = tasks.filter(t => ['waiting', 'unverified', 'blocked'].includes(taskMark(t)[0]))
  const asks = waiting.filter(t => about(t.task, of))
  const unsaid = waiting.filter(t => t.task.study === of.study && t.task.synthetic === undefined).length
  const all = (proposals ?? []).filter(p => p.previews.length && !p.authorizations.length)
  const undecided = all.filter(p => {
    const home = studyOf?.(p.proposal.base.run)
    return home && about({ study: home.id, synthetic: home.synthetic }, of)
  })
  const unknown = all.filter(p => !studyOf?.(p.proposal.base.run)).length
  return <>
    {asks.map(t => <p key={t.task.task_id}>任务 · {t.task.goal || t.task.task_id} · {taskMark(t)[1]}
      <button data-testid={'pending-task-' + t.task.task_id} onClick={() => open(t.task.task_id)}>去看</button></p>)}
    {undecided.map(({ proposal: p }) => <p key={p.id}>方案 · {p.label} · 预览过，还没有授权
      <button data-testid={'pending-proposal-' + p.id} onClick={() => lead(p.base.run, p.id)}>去看</button></p>)}
    {unsaid > 0 && <p>还有 {unsaid} 个任务没有写明是真实研究还是合成样例，不知道属于哪一个</p>}
    {unknown > 0 && <p>还有 {unknown} 个方案的基准运行不在科技树里，不知道属于哪个研究</p>}
    {proposals && !asks.length && !undecided.length && !unsaid && !unknown && <p>现在没有等你决定的任务或方案</p>}
    <Problem>{error}</Problem>
  </>
}

// A question from before does not say which of the two studies with its id it is about.
const kind = (q: Query) => q.synthetic === undefined ? '没有写明是真实研究还是合成样例，不知道属于哪一个' : q.synthetic ? '合成样例' : '真实研究'

// What arrived in a conversation stays a draft. Nothing here can start work.
export function Ideas({ tick, tasks, lead, open, studyOf }: {
  tick: number; tasks: Task[]; lead: Lead; open: (task: string) => unknown
} & Pick<Place, 'studyOf'>) {
  const [read, setList] = useState<{ drafts: Idea[]; queries: Query[] }>()
  const list = read ?? { drafts: [], queries: [] }
  const { error, run } = useAction()
  useEffect(() => {
    void run(async () => {
      const r = await api<{ drafts: Idea[] | null; queries: Query[] | null }>('ideas')
      setList({ drafts: r.drafts ?? [], queries: r.queries ?? [] })
    })
  }, [tick])
  return <section data-testid="ideas">
    <h2>对话带来的想法</h2>
    {read && !list.drafts.length && <p>还没有收到</p>}
    {list.drafts.map(d => <article key={d.id} data-testid={'idea-' + d.id}>
      {d.withheld ? <p className="warning">内容没有通过披露检查，原文没有保存</p> : <blockquote>{d.text}</blockquote>}
      <small>{d.source.origin} · 对话 {d.source.conversation_id} · 事件 {d.source.event_id} · {d.received_at}</small>
      <p>指向 · {d.target.branch} / {d.target.node}</p>
      {!d.target_missing && <button data-testid={'idea-go-' + d.id} onClick={() => lead(d.target.version)}>回到这个分支</button>}
      {d.target_missing && <p className="warning">收到时找不到指向的节点</p>}
      {d.source_changed && <p className="warning">来源后来改过内容，这里保留第一次收到的</p>}
      <small>状态 · 待我决定</small>
    </article>)}
    {list.queries.map(q => <p key={q.id} data-testid={'query-' + q.id}>对话里问过「{q.study}」（{kind(q)}）的待决事项 · {q.received_at}</p>)}
    {[...new Map(list.queries.filter(q => q.synthetic !== undefined).map(q => [studyKey({ id: q.study, synthetic: !!q.synthetic }), q])).entries()].map(([key, q]) => <article key={key} data-testid={'pending-' + key}>
      <h3>等你决定 · {q.study} · {kind(q)}</h3>
      <small>只在这里显示，不会回复到对话里。</small>
      <Open of={q} studyOf={studyOf} tasks={tasks} lead={lead} open={open} />
    </article>)}
    <Problem>{error}</Problem>
  </section>
}

const paths: Record<string, string> = { direct: '直连模型', assist: '编程助手', yuki: 'Yuki', 't11-real': '真实换通道' }
export function AcceptancePanel({ tick }: { tick: number }) {
  const [read, setList] = useState<Acceptance[]>()
  const list = read ?? []
  const { error, run } = useAction()
  useEffect(() => {
    void run(async () => setList((await api<{ acceptance: Acceptance[] }>('acceptance')).acceptance))
  }, [tick])
  const passed = (k: 'synthetic' | 'real') => list.filter(a => a[k].status === 'pass').length
  return <section data-testid="acceptance">
    <details>
      <summary>验收 · {read ? <>合成 {passed('synthetic')} / {list.length} · 真实 {passed('real')} / {list.length}</> : '还没有读到记录'}</summary>
      <p>合成检查通过，不代表真实通道已经验证。</p>
    {list.map(a => <article key={a.path} data-testid={'acceptance-' + a.path}>
      <h3>{paths[a.path] ?? a.path}</h3>
      {(['synthetic', 'real'] as const).map(k => <p key={k} data-testid={'acceptance-' + a.path + '-' + k} data-status={a[k].status}>
        {k === 'synthetic' ? '合成' : '真实'} <Chip mark={{ pass: 'done', fail: 'blocked', pending: 'waiting' }[a[k].status] as 'done'}>
          {{ pass: '通过', fail: '未通过', pending: '待补' }[a[k].status]}</Chip>
        <small> {[...a[k].evidence ?? [], ...(a[k].missing ?? []).map(m => '缺 ' + m)].join('；')}</small></p>)}
    </article>)}
    </details>
    <Problem>{error}</Problem>
  </section>
}
