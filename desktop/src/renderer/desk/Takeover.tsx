import { useEffect, useState } from 'react'
import { api } from '../../api'
import { eachStated, left, limitNames, stated, type DraftView, type Limits, type Status, type Task } from '../../desk'
import { unsaved, unsavedDrafts } from './local'
import { Field, kindOf, lines, Problem } from './parts'
import { write } from './requests'
import { useAction } from './useDesk'

const names = { changes: '我改了什么', exceptions: '要保留的例外', open: '没解决的问题', next: '接下来可以做的' }
type Lists = Record<keyof typeof names, string[] | null>
interface Reply { handback: Lists; budget: Status | null; unverified?: string }
export interface Handed extends Reply { takeover: string }

export function TakenOver({ task, by, after, handed }: {
  task: Task; by: string; after: () => Promise<unknown>; handed: (reply: Handed) => void
}) {
  const { by: who, at, branch, selection, jobs } = task.takeover!
  const unknown = task.jobs.filter(j => j.cost_state === 'unknown' || j.exec === 'unverified').length
  return <div data-testid="task-takeover-state">
    <p>{who} 于 {at} 接管。范围内不再派出新工作，其他分支照常。</p>
    <p>范围 · 研究 {task.task.study}（{kindOf(task.task.synthetic)}） · 分支 {branch} · {selection ? '选区 ' + selection : '不带选区'}，以及接续这项任务的工作</p>
    <p>这项任务的已知费用 {task.jobs.reduce((sum, j) => sum + j.cost, 0)}{unknown > 0 && ` · 另有 ${unknown} 项费用未知`}</p>
    {jobs.length > 0 && <p>接管时已向 {jobs.length} 项工作发出停止，结果以各自回执为准。</p>}
    <Held task={task.task.task_id} />
    <HandBack task={task} by={by} after={after} handed={handed} />
  </div>
}

// Drafts of the task: those in the core, and what only this machine has.
function Held({ task }: { task: string }) {
  const [list, setList] = useState<DraftView[]>()
  const { error, run } = useAction()
  useEffect(() => { void run(async () => setList((await api<{ drafts: DraftView[] | null }>('drafts?task=' + encodeURIComponent(task))).drafts ?? [])) }, [task])
  const mine = unsavedDrafts().filter(id => unsaved(id)?.task === task)
  const only = mine.filter(id => !list?.some(d => d.draft_id === id))
  const title = (id: string, label: unknown) => typeof label === 'string' && label ? label : id
  return <div data-testid="task-takeover-drafts">
    <h3>草稿</h3>
    {list?.map(d => <p key={d.draft_id}>{title(d.draft_id, d.content.label)} · 版本 {d.version}{mine.includes(d.draft_id) && ' · 本机有未保存的修改'}</p>)}
    {only.map(id => <p key={id}>{title(id, unsaved(id)?.content.label)} · {list ? '还没有保存过，只在本机' : '本机有未保存的修改'}</p>)}
    {list ? !list.length && !only.length && <p>没有草稿</p> : <p>没有读到已保存的草稿</p>}
    <Problem>{error}</Problem>
  </div>
}

function HandBack({ task, by, after, handed }: Parameters<typeof TakenOver>[0]) {
  const { busy, error, run } = useAction(after)
  const [form, setForm] = useState({ changes: '', exceptions: '', open: '', next: '' })
  const { takeover_id } = task.takeover!
  return <details data-testid="task-handback">
    <summary>交还任务</summary>
    <p>每行一条。换通道继续时，新任务只收到交接内容和这几条。</p>
    <small>写了单条评论的编号或原句，只准看汇总的通道就收不到这些决定。请用产品月和运行编号来说明。</small>
    <fieldset disabled={busy}>
    {(Object.keys(names) as (keyof typeof names)[]).map(key =>
      <Field key={key} id={'task-handback-' + key} label={names[key]} area value={form[key]}
        set={v => setForm({ ...form, [key]: v })} />)}
    <button className="primary" disabled={busy || !by.trim()} data-testid="task-handback-send"
      onClick={() => run(async () => handed({ takeover: takeover_id, ...await write<Reply>('tasks/' + task.task.task_id + '/handback', {
        takeover_id, by: by.trim(),
        changes: lines(form.changes), exceptions: lines(form.exceptions), open: lines(form.open), next: lines(form.next)
      }) }))}>交还并解除接管</button>
    </fieldset>
    <Problem>{error}</Problem>
  </details>
}

// What the next work of the study may still use. Only a study that certainly has no
// limit is said to have none.
function rest(s: Status) {
  const [older, each, olderEach] = [stated(s.older), eachStated(s.channels), eachStated(s.older_channels)]
  const amounts = Object.entries(left({ ...s, Limits: older ? s.older! : s.Limits })) as [keyof Limits, number][]
  return [
    s.unsaid ? '额度遗失过，本研究的上限还没有重新写明，新工作会被拒绝'
      : amounts.length ? amounts.map(([k, n]) => limitNames[k] + ' ' + n).join(' · ')
        : each || olderEach ? '只有通道的上限' : '没有设上限',
    ...older ? ['沿用以前只写编号的上限：' + older] : [],
    ...each ? ['通道上限 ' + each] : [], ...olderEach ? ['通道沿用以前只写编号的上限 ' + olderEach] : [],
    ...s.unclear?.length ? [`另有 ${s.unclear.length} 项工作的用量归属不明，可能也算在本研究`] : [],
    ...s.Unknown > 0 ? [`已预留的额度里，其中 ${s.Unknown} 的费用未知`] : []
  ].join('；')
}

// What the core stored for the next channel, and how the limits stand.
export function HandedBack({ handback, budget, unverified }: Handed) {
  return <div data-testid="task-handed">
    <h3>已交还</h3>
    {(Object.keys(names) as (keyof typeof names)[]).map(key =>
      <p key={key}>{names[key]} · {handback[key]?.length ? handback[key].join('；') : '没有写'}</p>)}
    <p>交还时本研究剩余额度 · {budget ? rest(budget) : '算不出来，新工作可能会被拒绝 · ' + (unverified ?? '')}</p>
  </div>
}
