import { useEffect, useState } from 'react'
import { api, type Fields } from '../../api'
import type { Channel, Place } from '../../desk'
import { Choice, Field, Problem } from './parts'
import { newID, order } from './requests'
import { useAction, useSaved } from './useDesk'

// These work with their own program or service. The rest are model endpoints.
export const outer = (c?: Channel) => c?.provider === 'yuki' || c?.provider === 'assist'
interface Shown { sha: string; task?: string; parts: { id: string; text: string | null }[] }

export const columns = { key: '记录键', account: '账号列', text: '原文列', label: '标签列', relations: '关系列，逗号分隔' }
export function useFields(study: string) {
  const [text, setText] = useSaved<Record<keyof Fields, string>>('fields.' + study,
    { key: '', account: '', text: '', label: '', relations: '' })
  const fields: Fields = { ...text, relations: text.relations.split(/[,，]/).map(s => s.trim()).filter(Boolean) }
  const form = <details><summary>数据列</summary>
    {(Object.keys(columns) as (keyof Fields)[]).map(k => <Field key={k} id={'fields-' + k} label={columns[k]}
      value={text[k]} set={v => setText({ ...text, [k]: v })} />)}
  </details>
  return { fields, form, missing: !fields.key || !fields.text }
}

// Nothing leaves the machine before the researcher has seen it. Any change to
// the form asks for a new look, under a new id.
export function NewTask({ place, channels, after }: { place: Place; channels: Channel[]; after: (task: string) => Promise<unknown> }) {
  const [id, setID] = useState(newID)
  const [shown, setShown] = useState<Shown>()
  const [form, setForm] = useState({ channel: '', goal: '', selection: '', turns: '8', cost: '', work: '', trial: false })
  const [by, setBy] = useSaved('by', '')
  const { busy, error, run } = useAction()
  const { fields, form: columnsForm, missing } = useFields(place.study)
  // Other forms can change these words too.
  useEffect(again, [JSON.stringify(fields), by])
  const channel = channels.find(c => c.id === form.channel)
  const outside = outer(channel)
  function edit(next: Partial<typeof form>) {
    setForm({ ...form, ...next })
    again()
  }
  function again() {
    setShown(undefined)
    setID(newID())
  }
  const body = {
    channel: form.channel, study: place.study, base_run: place.run, fields, selection: form.selection,
    goal: form.goal.trim(), by: by.trim(),
    ...outside ? { trial: form.trial, ...form.work.trim() && { work_id: form.work.trim() } }
      : { limits: { turns: Number(form.turns), ...Number(form.cost) > 0 && { cost: Number(form.cost) } } }
  }
  const sent = async (id: string) =>
    ({ id, text: (await api<{ content: string | null }>('egress/' + encodeURIComponent(id))).content })
  const look = () => run(async () => {
    if (outside) {
      const r = await order<{ task_id: string; content: { id: string }[]; content_sha256: string }>('delegations', id, body)
      setShown({ sha: r.content_sha256, task: r.task_id, parts: await Promise.all(r.content.map(p => sent(p.id))) })
    } else {
      const { visible_copy: c } = await order<{ visible_copy: { id: string; sha256: string } }>('tasks', id, body)
      setShown({ sha: c.sha256, parts: [await sent(c.id)] })
    }
  })
  const start = () => run(async () => {
    const { task_id } = await order<{ task_id: string }>(outside ? 'delegations' : 'tasks', id,
      { ...body, [outside ? 'content_sha256' : 'copy_sha256']: shown!.sha }).catch(e => {
      // The other side may have the order already. Its task tells, and the form
      // must not invite a second one.
      if (outside && shown!.task && e.code === 'unverified') return { task_id: shown!.task }
      throw e
    })
    setForm({ ...form, goal: '' })
    again()
    await after(task_id)
  })
  const ready = place.run && form.channel && form.goal.trim() && by.trim() && !missing && (outside || Number(form.turns) > 0)
  return <section className="derive" data-testid="task-new">
    <h2>交给助手</h2>
    <small>基准运行 · {place.run || '先在科技树选一个运行'}</small>
    <Choice id="task-new-channel" label="通道" empty="请选择" value={form.channel} set={v => edit({ channel: v })}
      options={Object.fromEntries(channels.map(c => [c.id, c.id + ' · ' + c.provider]))} />
    {channel && !channel.access?.sample_passed.passed && <p className="warning">这个通道还没有通过样例，正式任务会被拒绝。</p>}
    <Field id="task-new-goal" label="要做的事" area value={form.goal} set={v => edit({ goal: v })} />
    <Choice id="task-new-selection" label="选区" empty="不限选区" value={form.selection} set={v => edit({ selection: v })}
      options={Object.fromEntries(place.selections.map(s => [s.id, s.note + ' · ' + s.id]))} />
    {outside ? <>
      <label><input type="checkbox" data-testid="task-new-trial" checked={form.trial}
        onChange={e => edit({ trial: e.target.checked })} />作为接入样例</label>
      {channel?.provider === 'yuki' && <Field id="task-new-work" label="接到已有的 Yuki 工作，可留空" value={form.work}
        set={v => edit({ work: v })} />}
    </> : <>
      <Field id="task-new-turns" label="最多回合" type="number" min={1} value={form.turns} set={v => edit({ turns: v })} />
      <Field id="task-new-cost" label="费用上限，可留空" type="number" min={1} value={form.cost} set={v => edit({ cost: v })} />
    </>}
    {columnsForm}
    <Field id="task-new-by" label="研究者" value={by} set={setBy} />
    <button data-testid="task-new-look" disabled={busy || !ready} onClick={look}>查看将要外发的内容</button>
    {shown && <div data-testid="task-new-shown">
      <h3>将要外发的内容</h3>
      {shown.parts.map(p => <blockquote key={p.id} className="sent">{p.text ?? '内容读不到，不能确认'}</blockquote>)}
      <small>摘要 · {shown.sha}</small>
      <button className="primary" data-testid="task-new-start" onClick={start}
        disabled={busy || shown.parts.some(p => p.text === null)}>确认外发并开始</button>
    </div>}
    <Problem>{error}</Problem>
  </section>
}
