import { useEffect, useRef, useState } from 'react'
import { api, type Fields } from '../../api'
import { whole, type Channel, type Place } from '../../desk'
import { Amount, Choice, Field, lost, Picked, placeKey, Problem } from './parts'
import { ask, newID, order, starts, useUnanswered } from './requests'
import { useSaved } from './useDesk'

// These work with their own program or service. The rest are model endpoints.
export const outer = (c?: Channel) => c?.provider === 'yuki' || c?.provider === 'assist'
interface Order { id: string; path: 'tasks' | 'delegations'; goal: string; executor?: string; body: Record<string, unknown> }
// What the researcher saw, and the very order that they saw it for.
interface Shown { order: Order; sha: string; task?: string; parts: { id: string; text: string | null }[] }

export const columns = { key: '记录键', account: '账号列', text: '原文列', label: '标签列', relations: '关系列，逗号分隔' }
export function useFields(place: Place) {
  const [text, setText] = useSaved<Record<keyof Fields, string>>('fields.' + placeKey(place),
    { key: '', account: '', text: '', label: '', relations: '' })
  const fields: Fields = { ...text, relations: text.relations.split(/[,，]/).map(s => s.trim()).filter(Boolean) }
  const form = <details><summary>数据列</summary>
    {(Object.keys(columns) as (keyof Fields)[]).map(k => <Field key={k} id={'fields-' + k} label={columns[k]}
      value={text[k]} set={v => setText({ ...text, [k]: v })} />)}
  </details>
  return { fields, form, missing: !fields.key || !fields.text }
}

// Nothing leaves the machine before the researcher has seen it. Any change to
// the order asks for a new look, under a new id.
export function NewTask({ place, channels, after }: { place: Place; channels: Channel[]; after: (task: string) => Promise<unknown> }) {
  const [shown, setShown] = useState<Shown>()
  const [form, setForm] = useState({ channel: '', goal: '', selection: '', turns: '8', cost: '', work: '', trial: false })
  const [by, setBy] = useSaved('by', '')
  const [looking, setLooking] = useState('')
  const [starting, setStarting] = useState(false)
  const [error, setError] = useState('')
  const { fields, form: columnsForm, missing } = useFields(place)
  const channel = channels.find(c => c.id === form.channel)
  const outside = outer(channel)
  const turns = whole(form.turns), cost = whole(form.cost)
  const edit = (next: Partial<typeof form>) => setForm(old => ({ ...old, ...next }))
  const now: Omit<Order, 'id'> = { path: outside ? 'delegations' : 'tasks', goal: form.goal.trim(), executor: channel?.access?.executor, body: {
    channel: form.channel, study: place.study, base_run: place.run, fields, selection: form.selection,
    goal: form.goal.trim(), by: by.trim(),
    ...outside ? { trial: form.trial, ...form.work.trim() && { work_id: form.work.trim() } }
      : { limits: { turns, cost } }
  } }
  const ready = place.run && channel && form.goal.trim() && by.trim() && !missing && !lost(place, form.selection) && (outside || turns && !Number.isNaN(cost))
  // What was seen holds for the program that it was made for, and no longer
  // than everything it names can be chosen.
  const key = JSON.stringify([now, !!ready])
  const latest = useRef({ key, id: '' })
  if (!latest.current.id || latest.current.key !== key) latest.current = { key, id: newID() }
  const { id } = latest.current
  useEffect(() => {
    setShown(undefined)
    setError('')
  }, [id])
  const open = useUnanswered().some(k => starts(k) && k.id !== id)

  const sent = async (id: string) =>
    ({ id, text: (await api<{ content: string | null }>('egress/' + encodeURIComponent(id))).content })
  async function look() {
    const order: Order = { ...now, id }
    setLooking(id)
    setError('')
    try {
      const next = await seen(order)
      if (latest.current.id === id) setShown(next)
    } catch (e) {
      if (latest.current.id === id) setError((e as Error).message)
    } finally {
      setLooking(other => other === id ? '' : other)
    }
  }
  async function seen(o: Order): Promise<Shown> {
    if (o.path === 'delegations') {
      const r = await order<{ task_id: string; content: { id: string }[]; content_sha256: string }>(o.path, o.id, o.body)
      return { order: o, sha: r.content_sha256, task: r.task_id, parts: await Promise.all(r.content.map(p => sent(p.id))) }
    }
    const { visible_copy: c } = await order<{ visible_copy: { id: string; sha256: string } }>(o.path, o.id, o.body)
    return { order: o, sha: c.sha256, parts: [await sent(c.id)] }
  }
  async function start({ order: { id, path, goal, executor, body }, sha, task }: Shown) {
    if (latest.current.id !== id) return // something changed since, and the button is about to go
    setStarting(true)
    setError('')
    try {
      const { task_id } = await ask<{ task_id: string }>({ id, method: 'POST', path, flat: true, task, executor,
        body: { ...body, [path === 'delegations' ? 'content_sha256' : 'copy_sha256']: sha } })
      // Only the words that were sent are done with.
      setForm(old => old.goal.trim() === goal ? { ...old, goal: '' } : old)
      await after(task_id)
    } catch (e) {
      setError((latest.current.id === id ? '' : '刚才确认的「' + goal + '」 · ') + (e as Error).message)
    } finally {
      setStarting(false)
    }
  }
  return <section className="derive" data-testid="task-new">
    <h2>交给助手</h2>
    <small>基准运行 · {place.run || '先在科技树选一个运行'}</small>
    <Choice id="task-new-channel" label="通道" empty="请选择" value={form.channel} set={v => edit({ channel: v })}
      options={Object.fromEntries(channels.map(c => [c.id, c.id + ' · ' + c.provider]))} />
    {channel && !channel.access?.sample_passed.passed && <p className="warning">这个通道还没有通过样例，正式任务会被拒绝。</p>}
    <Field id="task-new-goal" label="要做的事" area value={form.goal} set={v => edit({ goal: v })} />
    <Picked id="task-new-selection" empty="不限选区" place={place} value={form.selection} set={v => edit({ selection: v })} />
    {outside ? <>
      <label><input type="checkbox" data-testid="task-new-trial" checked={form.trial}
        onChange={e => edit({ trial: e.target.checked })} />作为接入样例</label>
      {channel?.provider === 'yuki' && <Field id="task-new-work" label="接到已有的 Yuki 工作，可留空" value={form.work}
        set={v => edit({ work: v })} />}
    </> : <>
      <Amount id="task-new-turns" label="最多回合" value={form.turns} set={v => edit({ turns: v })} />
      <Amount id="task-new-cost" label="费用上限，可留空" value={form.cost} set={v => edit({ cost: v })} />
    </>}
    {!outside && Number.isNaN(cost) && <p className="warning">费用上限要填正整数，或者留空。</p>}
    {columnsForm}
    <Field id="task-new-by" label="研究者" value={by} set={setBy} />
    <button data-testid="task-new-look" disabled={looking === id || !ready} onClick={look}>查看将要外发的内容</button>
    {shown?.order.id === id && <div data-testid="task-new-shown">
      <h3>将要外发的内容</h3>
      {shown.parts.map(p => <blockquote key={p.id} className="sent">{p.text ?? '内容读不到，不能确认'}</blockquote>)}
      <small>摘要 · {shown.sha}</small>
      <button className="primary" data-testid="task-new-start" onClick={() => start(shown)}
        disabled={starting || open || !ready || shown.parts.some(p => p.text === null)}>确认外发并开始</button>
      {open && <p className="warning">上一次启动还没有得到答复。先在页面上方重试核对，或放弃追问。</p>}
    </div>}
    <Problem>{error}</Problem>
  </section>
}
