import { useEffect, useState } from 'react'
import { ask, drop, ofResearch, starts, useUnanswered, type Kept } from './requests'

function wish({ path, body }: Kept) {
  const [kind, id, action] = path.split('/')
  if (action === 'inputs') return '补充说明 · ' + body.text
  if (action === 'review') return '请求独立复核 · ' + id
  if (action === 'capability') return '接入样例 · ' + id
  return kind === 'proposals' ? '提出方案 · ' + body.label : '开始任务 · ' + body.goal
}

// The researcher decided these, and nobody knows whether the core heard of it.
// The same request once more takes effect only once, so a new window asks again
// by itself. What came of it stays on screen.
export function Unanswered({ after, enter }: { after: () => Promise<unknown>; enter: (task: string) => Promise<unknown> }) {
  const open = useUnanswered().filter(k => !k.flying && !ofResearch(k))
  const [ends, setEnds] = useState<{ id: string; text: string; task?: string }[]>([])
  async function again(k: Kept) {
    const end = (text: string, task?: string) => setEnds(old => [...old, { id: k.id, text: wish(k) + ' · ' + text, task }])
    try {
      const { task_id } = await ask<{ task_id?: string }>(k)
      end('核心已确认', starts(k) ? task_id : undefined)
      await after()
    } catch (e) {
      if ((e as { answered?: boolean }).answered) end('没有接受 · ' + (e as Error).message)
    }
  }
  useEffect(() => { for (const k of open) void again(k) }, [])
  if (!open.length && !ends.length) return null
  return <section className="warning" role="status" data-testid="unanswered">
    {open.map(k => <p key={k.id}>{wish(k)} · 待核实 · {k.held ?? '没有收到答复，不知道核心是否已经接下'}。
      <button data-testid="unanswered-retry" onClick={() => again(k)}>用原请求再核对</button>
      <button data-testid="unanswered-drop" title="核心如果已经接下，这件事仍会进行" onClick={() => drop(k.id)}>不再追问</button></p>)}
    {ends.map(e => <p key={e.id}>{e.text}
      {e.task && <button data-testid="unanswered-open" onClick={() => enter(e.task!)}>去看</button>}
      <button onClick={() => setEnds(ends.filter(x => x !== e))}>知道了</button></p>)}
  </section>
}
