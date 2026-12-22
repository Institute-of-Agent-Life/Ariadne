import { useCallback, useEffect, useState } from 'react'
import { api } from '../../api'
import type { Description } from '../../branch'
import { contested, differing, mergeDraft, type Content, type Draft, type DraftConflict, type DraftView, type Pick, type Task } from '../../desk'
import { forget, keep, unsaved, unsavedDrafts } from './local'
import { Choice, Field, Problem } from './parts'
import { newID, write } from './requests'
import { useAction, useSaved } from './useDesk'

const names: Record<string, string> = { label: '显示名', text: '正文', rule: '规则', exceptions: '例外', open: '未解决' }
const word = (v: unknown) => v === undefined ? '（没有这一项）' : typeof v === 'string' ? v : JSON.stringify(v)

const conflictOf = (e: unknown) =>
  (e as { code?: string }).code === 'draft_conflict' ? (e as { reply: DraftConflict }).reply : undefined

// A correction starts a proposal of its own. The task and its work stay.
export type Lead = (run: string, to?: Description | string) => void

export function Drafts({ tasks, lead }: { tasks: Task[]; lead: Lead }) {
  const [read, setList] = useState<DraftView[]>()
  const list = read ?? []
  const [open, setOpen] = useState<{ id: string; task: string }>()
  const [task, setTask] = useState('')
  const { busy, error, run } = useAction()
  const load = useCallback(async () => setList((await api<{ drafts: DraftView[] | null }>('drafts')).drafts ?? []), [])
  useEffect(() => { void run(load) }, [load])
  // A draft that never reached the core is known only here.
  const lost = unsavedDrafts().filter(id => !list.some(d => d.draft_id === id))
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
    {open && <Editor key={open.id} id={open.id} task={open.task} listed={!!read} view={list.find(d => d.draft_id === open.id)}
      run={tasks.find(t => t.task.task_id === open.task)?.agent?.spec.base_run} saved={load} lead={lead} />}
  </section>
}

function Editor({ id, task, listed, view, run: base, saved, lead }: {
  id: string; task: string; listed: boolean; view?: DraftView; run?: string; saved: () => Promise<void>; lead: Lead
}) {
  const [start] = useState(() => {
    const mine = unsaved(id)
    return { version: mine?.base ?? view?.version ?? 0, recovered: !!mine,
      content: mine?.content ?? view?.content ?? { label: '', text: '' } }
  })
  const [content, setContent] = useState<Content>(start.content)
  const [version, setVersion] = useState(start.version)
  const [recovered, setRecovered] = useState(start.recovered)
  const [clash, setClash] = useState<DraftConflict>()
  const [picks, setPicks] = useState<Record<string, Pick>>({})
  const [by, setBy] = useSaved('by', '')
  const [state, setState] = useState(start.recovered ? '已恢复本机未保存的内容' : '')
  const { busy, error, run } = useAction()

  function change(name: string, value: string) {
    const next = { ...content, [name]: value }
    setContent(next)
    keep(id, { ...unsaved(id), base: version, task, content: next })
    // What was picked was another text.
    setPicks(({ [name]: _, ...rest }) => rest)
    setState('未保存')
  }
  function settle(now: Draft, next: Content) {
    setContent(next)
    setVersion(now.version)
    setClash(undefined)
    setRecovered(false)
  }
  // The core now holds a version that has dealt with the text mine. What was
  // typed since then is an edit of mine, and is never dropped.
  function follow(now: Draft, mine: Content, done: string) {
    const typed = unsaved(id)?.content ?? mine
    setPicks({})
    if (!differing(typed, mine).length) {
      forget(id)
      settle(now, now.content)
      return setState(done)
    }
    const three = { start: { ...now, content: mine }, theirs: now, yours: { ...now, content: typed }, fields: null }
    setState('未保存')
    if (contested(mine, now.content, typed).length) {
      keep(id, { base: version, task, content: typed })
      return setClash(three)
    }
    const next = mergeDraft(three, {})!
    keep(id, { base: now.version, task, content: next })
    settle(now, next)
  }
  // Another version with the same text is this one, whose answer was lost.
  async function put(draft: string, next: Content, on: number) {
    try {
      return await write<Draft>('drafts', { draft_id: draft, task_id: task, base_version: on, by: by.trim(), content: next })
    } catch (e) {
      const theirs = conflictOf(e)?.theirs
      if (theirs && !differing(theirs.content, next).length) return theirs
      throw e
    }
  }
  const save = (next: Content, on: number) => run(async () => {
    try {
      const d = await put(id, next, on)
      follow(d, content, '已保存版本 ' + d.version)
      await saved()
    } catch (e) {
      const both = conflictOf(e)
      if (!both) throw e
      // The text on screen still comes from where the first conflict began.
      setClash({ ...both, start: clash?.start ?? both.start })
      setPicks({})
      setState('别人先保存了')
    }
  })
  const keepBoth = (theirs: Draft) => run(async () => {
    const copy = unsaved(id)?.copy ?? 'draft-' + newID()
    keep(id, { base: version, task, content, copy })
    try {
      await put(copy, content, 0)
    } catch (e) {
      // An earlier try had arrived with an older text. This one follows it.
      const older = conflictOf(e)?.theirs
      if (!older) throw e
      await put(copy, content, older.version)
    }
    follow(theirs, content, '两份都已保留')
    await saved()
  })
  // A pause in typing saves. A conflict or a missing name waits for a person.
  useEffect(() => {
    if (state !== '未保存' || clash || busy || !by.trim() || error) return
    const timer = setTimeout(() => void save(content, version), 1200)
    return () => clearTimeout(timer)
  }, [content, version, state, clash, busy, by, error])

  const fought = clash && contested(clash.start.content ?? {}, clash.theirs.content, content)
  const merged = clash && mergeDraft({ ...clash, yours: { ...clash.yours, content }, fields: fought! }, picks)
  const fields = Object.keys(content)
  return <article data-testid={'draft-' + id}>
    <small>{id} · 基于版本 {version}</small> <span role="status" data-testid="draft-state">{busy ? '正在保存…' : state}</span>
    {fields.map(k => typeof content[k] === 'string' || content[k] === undefined
      ? <Field key={k} id={'draft-field-' + k} label={names[k] ?? k} area={k !== 'label'} value={String(content[k] ?? '')}
        set={v => change(k, v)} />
      : <p key={k}>{names[k] ?? k} · {word(content[k])}</p>)}
    {['rule', 'exceptions', 'open'].filter(k => !fields.includes(k)).map(k =>
      <button key={k} onClick={() => change(k, '')}>加上{names[k]}</button>)}
    <Field id="draft-by" label="研究者" value={by} set={setBy} />
    {!clash && <button data-testid="draft-save" disabled={busy || !by.trim() || state !== '未保存' && !recovered}
      onClick={() => save(content, version)}>现在保存</button>}
    {recovered && !clash && <div className="warning" data-testid="draft-recovered">
      {!view ? <p>{listed ? '这份草稿还没有保存过，只在本机。' : '没有读到已保存的草稿，不知道核心里是否有更新的版本。'}</p> : <>
        <p>本机有没保存的内容，基于版本 {version}。核心里现在是版本 {view.version}。</p>
        {differing(view.content, content).map(k => <div key={k}>
          <h3>{names[k] ?? k}</h3>
          <p>已保存 · {view.by} · {word(view.content[k])}</p><p>本机 · {word(content[k])}</p>
        </div>)}
        {!differing(view.content, content).length && <p>两边内容相同。</p>}
        <button data-testid="draft-use-saved" disabled={busy} onClick={() => {
          forget(id)
          settle(view, view.content)
          setState('')
        }}>改用已保存的，放弃本机这份</button>
      </>}
    </div>}
    {view && <>
      {!!view.changed?.length && <p data-testid="draft-changed">和接管时相比改了 {view.changed.map(k => names[k] ?? k).join('、')}</p>}
      {view.invalid_jobs.length > 0 && <p className="warning" data-testid="draft-invalid">
        这些步骤的结果将失效 · {view.invalid_jobs.join('、')}</p>}
    </>}
    {clash && <div className="warning" data-testid="draft-conflict">
      <h3>同一份草稿有两个新版本</h3>
      <p>只有一方改过的地方会自动保留。两边都改过的，请逐项选。</p>
      {fought!.map(k => <div key={k} data-testid={'draft-conflict-' + k}>
        <h3>{names[k] ?? k}</h3>
        <p>共同起点 · {word(clash.start.content?.[k])}</p>
        {([['theirs', clash.theirs.content], ['yours', content]] as const).map(([side, text]) => <label key={side}>
          <input type="radio" name={'pick-' + id + k} checked={picks[k] === side} data-testid={'draft-pick-' + k + '-' + side}
            onChange={() => setPicks({ ...picks, [k]: side })} />
          {side === 'theirs' ? '已保存 · ' + clash.theirs.by : '我的'} · {word(text[k])}</label>)}
      </div>)}
      <button className="primary" data-testid="draft-merge" disabled={busy || !merged}
        onClick={() => save(merged!, clash.theirs.version)}>按选择合并</button>
      <button data-testid="draft-both" disabled={busy} onClick={() => keepBoth(clash.theirs)}>两份都保留</button>
    </div>}
    {base && <>
      <button data-testid="draft-branch" onClick={() => lead(base, { label: String(content.label ?? ''), purpose: '接管后的修正',
        reason: String(content.text ?? ''), created_by: by.trim() })}>另开修正分支</button>
      <small>到科技树用派生表单建立新提案，正文带作理由。原任务和已有工作不变。</small>
    </>}
    <Problem>{error}</Problem>
  </article>
}
