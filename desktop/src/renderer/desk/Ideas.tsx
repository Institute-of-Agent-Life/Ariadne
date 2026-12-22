import { useEffect, useState } from 'react'
import { api } from '../../api'
import type { Acceptance, Idea, Query } from '../../desk'
import { Chip, Problem } from './parts'
import { useAction } from './useDesk'

// What arrived in a conversation stays a draft. Nothing here can start work.
export function Ideas({ tick }: { tick: number }) {
  const [list, setList] = useState<{ drafts: Idea[]; queries: Query[] }>({ drafts: [], queries: [] })
  const { error, run } = useAction()
  useEffect(() => {
    void run(async () => {
      const r = await api<{ drafts: Idea[] | null; queries: Query[] | null }>('ideas')
      setList({ drafts: r.drafts ?? [], queries: r.queries ?? [] })
    })
  }, [tick])
  return <section data-testid="ideas">
    <h2>对话带来的想法</h2>
    {!list.drafts.length && <p>还没有收到</p>}
    {list.drafts.map(d => <article key={d.id} data-testid={'idea-' + d.id}>
      {d.withheld ? <p className="warning">内容没有通过披露检查，原文没有保存</p> : <blockquote>{d.text}</blockquote>}
      <small>{d.source.origin} · 对话 {d.source.conversation_id} · 事件 {d.source.event_id} · {d.received_at}</small>
      <p>指向 · {d.target.branch} / {d.target.node}</p>
      {d.target_missing && <p className="warning">收到时找不到指向的节点</p>}
      {d.source_changed && <p className="warning">来源后来改过内容，这里保留第一次收到的</p>}
      <small>状态 · 待我决定</small>
    </article>)}
    {list.queries.map(q => <p key={q.id} data-testid={'query-' + q.id}>对话里问过「{q.study}」的待决事项 · {q.received_at}</p>)}
    <Problem>{error}</Problem>
  </section>
}

const paths: Record<string, string> = { direct: '直连模型', assist: '编程助手', yuki: 'Yuki', 't11-real': '真实换通道' }
export function AcceptancePanel({ tick }: { tick: number }) {
  const [list, setList] = useState<Acceptance[]>([])
  const { error, run } = useAction()
  useEffect(() => {
    void run(async () => setList((await api<{ acceptance: Acceptance[] }>('acceptance')).acceptance))
  }, [tick])
  return <section data-testid="acceptance">
    <h2>验收</h2>
    <p>合成检查通过，不代表真实通道已经验证。</p>
    {list.map(a => <article key={a.path} data-testid={'acceptance-' + a.path}>
      <h3>{paths[a.path] ?? a.path}</h3>
      {(['synthetic', 'real'] as const).map(k => <p key={k} data-testid={'acceptance-' + a.path + '-' + k} data-status={a[k].status}>
        {k === 'synthetic' ? '合成' : '真实'} <Chip mark={{ pass: 'done', fail: 'blocked', pending: 'waiting' }[a[k].status] as 'done'}>
          {{ pass: '通过', fail: '未通过', pending: '待补' }[a[k].status]}</Chip>
        <small> {[...a[k].evidence ?? [], ...(a[k].missing ?? []).map(m => '缺 ' + m)].join('；')}</small></p>)}
    </article>)}
    <Problem>{error}</Problem>
  </section>
}
