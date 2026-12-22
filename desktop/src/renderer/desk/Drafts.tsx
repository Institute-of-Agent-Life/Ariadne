import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from '../../api'
import type { Description } from '../../branch'
import { mergeDraft, type Content, type Draft, type DraftConflict, type DraftView, type Pick, type Task } from '../../desk'
import { Choice, Field, Problem } from './parts'
import { newID, write } from './requests'
import { useAction, useSaved } from './useDesk'

const names: Record<string, string> = { label: '显示名', text: '正文', rule: '规则', exceptions: '例外', open: '未解决' }
const word = (v: unknown) => v === undefined ? '（没有这一项）' : typeof v === 'string' ? v : JSON.stringify(v)

// What is not saved yet lives on this machine, so that a crash loses nothing.
interface Local { base: number; task: string; content: Content }
const place = (id: string) => 'ariadne.draft.' + id
function unsaved(id: string): Local | undefined {
  try { return JSON.parse(localStorage.getItem(place(id)) ?? '') } catch { return undefined }
}
const conflictOf = (e: unknown) =>
  (e as { code?: string }).code === 'draft_conflict' ? (e as { reply: DraftConflict }).reply : undefined

// A correction starts a proposal of its own. The task and its work stay.
export type OpenBranch = (run: string, description: Description) => void

export function Drafts({ tasks, branch }: { tasks: Task[]; branch: OpenBranch }) {
  const [list, setList] = useState<DraftView[]>([])
  const [open, setOpen] = useState<{ id: string; task: string }>()
  const [task, setTask] = useState('')
  const { busy, error, run } = useAction()
  const load = useCallback(async () => setList((await api<{ drafts: DraftView[] | null }>('drafts')).drafts ?? []), [])
  useEffect(() => { void run(load) }, [load])
  // A draft that never reached the core is known only here.
  const lost = Object.keys(localStorage).filter(k => k.startsWith(place('')))
    .map(k => k.slice(place('').length)).filter(id => !list.some(d => d.draft_id === id))
  return <section className="derive" data-testid="drafts">
    <h2>草稿</h2>
    <button disabled={busy} data-testid="draft-reload" onClick={() => run(load)}>重新读取</button>
    {list.map(d => <p key={d.draft_id}>
      <button data-testid={'draft-open-' + d.draft_id} onClick={() => setOpen({ id: d.draft_id, task: d.task_id })}>
        {word(d.content.label ?? d.draft_id)} · 版本 {d.version}</button>
      {unsaved(d.draft_id) && <small> 本机有未保存的修改</small>}</p>)}
    {lost.map(id => <p key={id}><button data-testid={'draft-recover-' + id}
      onClick={() => setOpen({ id, task: unsaved(id)?.task ?? '' })}>恢复未保存的草稿 · {id}</button></p>)}
    <Choice id="draft-task" label="给哪个任务写草稿" empty="请选择" value={task} set={setTask}
      options={Object.fromEntries(tasks.map(t => [t.task.task_id, t.task.goal || t.task.task_id]))} />
    <button data-testid="draft-new" disabled={!task} onClick={() => setOpen({ id: 'draft-' + newID(), task })}>新草稿</button>
    <Problem>{error}</Problem>
    {open && <Editor key={open.id} id={open.id} task={open.task} view={list.find(d => d.draft_id === open.id)}
      run={tasks.find(t => t.task.task_id === open.task)?.agent?.spec.base_run} saved={load} branch={branch} />}
  </section>
}

function Editor({ id, task, view, run: base, saved, branch }: {
  id: string; task: string; view?: DraftView; run?: string; saved: () => Promise<void>; branch: OpenBranch
}) {
  const [start] = useState(() => {
    const mine = unsaved(id)
    return { version: mine?.base ?? view?.version ?? 0, recovered: !!mine,
      content: mine?.content ?? view?.content ?? { label: '', text: '' } }
  })
  const [content, setContent] = useState<Content>(start.content)
  const [version, setVersion] = useState(start.version)
  const [clash, setClash] = useState<DraftConflict>()
  const [picks, setPicks] = useState<Record<string, Pick>>({})
  const [by, setBy] = useSaved('by', '')
  const [state, setState] = useState(start.recovered ? '已恢复本机未保存的内容' : '')
  const { busy, error, run } = useAction()
  const latest = useRef(content)
  latest.current = content

  function change(next: Content) {
    setContent(next)
    localStorage.setItem(place(id), JSON.stringify({ base: version, task, content: next }))
    setState('未保存')
  }
  const save = (next: Content, on: number) => run(async () => {
    try {
      const d = await write<Draft>('drafts', { draft_id: id, task_id: task, base_version: on, by: by.trim(), content: next })
      setVersion(d.version)
      setClash(undefined)
      setPicks({})
      if (JSON.stringify(latest.current) === JSON.stringify(next)) {
        localStorage.removeItem(place(id))
        setState('已保存版本 ' + d.version)
      } else {
        // Typing went on while this was saved. The rest starts from it.
        localStorage.setItem(place(id), JSON.stringify({ base: d.version, task, content: latest.current }))
      }
      await saved()
    } catch (e) {
      const both = conflictOf(e)
      if (!both) throw e
      setClash(both)
      setState('别人先保存了')
    }
  })
  // A pause in typing saves. A conflict or a missing name waits for a person.
  useEffect(() => {
    if (state !== '未保存' || clash || busy || !by.trim() || error) return
    const timer = setTimeout(() => void save(content, version), 1200)
    return () => clearTimeout(timer)
  }, [content, version, state, clash, busy, by, error])

  const merged = clash && mergeDraft(clash, picks)
  const fields = Object.keys(content)
  return <article data-testid={'draft-' + id}>
    <small>{id} · 基于版本 {version}</small> <span role="status" data-testid="draft-state">{busy ? '正在保存…' : state}</span>
    {fields.map(k => typeof content[k] === 'string' || content[k] === undefined
      ? <Field key={k} id={'draft-field-' + k} label={names[k] ?? k} area={k !== 'label'} value={String(content[k] ?? '')}
        set={v => change({ ...content, [k]: v })} />
      : <p key={k}>{names[k] ?? k} · {word(content[k])}</p>)}
    {['rule', 'exceptions', 'open'].filter(k => !fields.includes(k)).map(k =>
      <button key={k} onClick={() => change({ ...content, [k]: '' })}>加上{names[k]}</button>)}
    <Field id="draft-by" label="研究者" value={by} set={setBy} />
    {!clash && <button data-testid="draft-save" disabled={busy || !by.trim() || state !== '未保存' && !start.recovered}
      onClick={() => save(content, version)}>现在保存</button>}
    {view && <>
      {!!view.changed?.length && <p data-testid="draft-changed">和接管时相比改了 {view.changed.map(k => names[k] ?? k).join('、')}</p>}
      {view.invalid_jobs.length > 0 && <p className="warning" data-testid="draft-invalid">
        这些步骤的结果将失效 · {view.invalid_jobs.join('、')}</p>}
    </>}
    {clash && <div className="warning" data-testid="draft-conflict">
      <h3>同一份草稿有两个新版本</h3>
      <p>只有一方改过的地方会自动保留。两边都改过的，请逐项选。</p>
      {(clash.fields ?? []).map(k => <div key={k} data-testid={'draft-conflict-' + k}>
        <h3>{names[k] ?? k}</h3>
        <p>共同起点 · {word(clash.start.content?.[k])}</p>
        {([['theirs', clash.theirs], ['yours', clash.yours]] as const).map(([side, d]) => <label key={side}>
          <input type="radio" name={'pick-' + id + k} checked={picks[k] === side} data-testid={'draft-pick-' + k + '-' + side}
            onChange={() => setPicks({ ...picks, [k]: side })} />
          {side === 'theirs' ? '已保存 · ' + d.by : '我的'} · {word(d.content[k])}</label>)}
      </div>)}
      <button className="primary" data-testid="draft-merge" disabled={busy || !merged}
        onClick={() => { setContent(merged!); latest.current = merged!; void save(merged!, clash.theirs.version) }}>按选择合并</button>
      <button data-testid="draft-both" disabled={busy} onClick={() => run(async () => {
        await write<Draft>('drafts', { draft_id: 'draft-' + newID(), task_id: task, base_version: 0, by: by.trim(), content })
        localStorage.removeItem(place(id))
        setContent(clash.theirs.content)
        latest.current = clash.theirs.content
        setVersion(clash.theirs.version)
        setClash(undefined)
        setState('两份都已保留')
        await saved()
      })}>两份都保留</button>
    </div>}
    {base && <>
      <button data-testid="draft-branch" onClick={() => branch(base, { label: String(content.label ?? ''), purpose: '接管后的修正',
        reason: String(content.text ?? ''), created_by: by.trim() })}>另开修正分支</button>
      <small>到科技树用派生表单建立新提案，正文带作理由。原任务和已有工作不变。</small>
    </>}
    <Problem>{error}</Problem>
  </article>
}
