import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from '../../api'
import type { Adoption } from '../../branch'
import { running, taskMark, type Channel, type Place, type Task } from '../../desk'
import { Channels } from './Channels'
import { Drafts, type Lead } from './Drafts'
import { AcceptancePanel, Ideas } from './Ideas'
import { NewTask } from './NewTask'
import { Chip, Problem } from './parts'
import { rereads } from './requests'
import { BudgetPanel, PolicyPanel } from './Rules'
import { JobCard, TaskCard } from './Tasks'
import { Unanswered } from './Unanswered'
import { useAction, useDesk } from './useDesk'
import { short } from '../words'

const views = { work: '任务', new: '新任务', rules: '通道与权限', drafts: '草稿与想法' }

// One sweep makes a task for every group, all with the same goal. They stand in
// the list as one entry, where the newest of them is.
function grouped(tasks: Task[]) {
  const out = new Map<string, Task[]>()
  for (const t of tasks.toReversed()) {
    const { by, study, synthetic, branch, task_id } = t.task
    const key = by === 'sweep' ? JSON.stringify([study, synthetic, branch]) : task_id
    out.set(key, [...out.get(key) ?? [], t])
  }
  return [...out.values()]
}

function tally(tasks: Task[]) {
  const counts = new Map<string, { mark: ReturnType<typeof taskMark>[0]; n: number }>()
  for (const [mark, text] of tasks.map(taskMark)) counts.set(text, { mark, n: (counts.get(text)?.n ?? 0) + 1 })
  return [...counts].map(([text, { mark, n }]) => <Chip key={text} mark={mark}>{text} {n}</Chip>)
}

export function Desk({ place, hidden, lead, onMade }: {
  place: Place; hidden: boolean; lead: Lead; onMade?: (results: number) => void
}) {
  const desk = useDesk()
  const [view, setView] = useState<keyof typeof views>('work')
  const [picked, setPicked] = useState('')
  const [channels, setChannels] = useState<Channel[]>([])
  const [tick, setTick] = useState(0)
  const { error, run } = useAction()
  // What a channel may do is read for one study. An answer about the one before it
  // comes too late.
  const { study, synthetic } = place
  const asked = useRef(0)
  const readChannels = useCallback(async () => {
    const n = ++asked.current
    const r = await api<{ channels: Channel[] }>('channels' + (study && '?study=' + encodeURIComponent(study) + '&synthetic=' + !!synthetic))
    if (n !== asked.current) return
    setChannels(r.channels)
    setTick(n => n + 1)
  }, [study, synthetic])
  // A sample that ended changes what its channel may do.
  const ended = desk.jobs.filter(j => ['exited', 'unverified', 'abandoned'].includes(j.exec)).length
  useEffect(() => { void run(readChannels) }, [readChannels, ended])
  useEffect(() => {
    rereads.add(readChannels)
    return () => { rereads.delete(readChannels) }
  }, [readChannels])
  // Decisions are made on the map. What was read before it was opened is no
  // longer known.
  const [adoptions, setAdoptions] = useState<Adoption[]>()
  const [unread, setUnread] = useState('')
  useEffect(() => {
    if (hidden) return setAdoptions(undefined)
    let live = true
    api<{ adoptions: Adoption[] }>('adoptions').then(r => {
      if (!live) return
      setAdoptions(r.adoptions ?? [])
      setUnread('')
    }, (e: Error) => {
      if (!live) return
      setAdoptions(undefined)
      setUnread(e.message)
    })
    return () => { live = false }
  }, [hidden, ended])
  const fresh = desk.reads && !desk.error ? desk.reads : undefined
  const task = desk.tasks.find(t => t.task.task_id === picked) ?? desk.tasks.at(-1)
  // Runs and previews that a helper finished belong on the map as well.
  const made = desk.jobs.filter(j => j.exec === 'exited' && ['run', 'preview'].includes(j.kind)).length
  useEffect(() => { if (desk.ready) onMade?.(made) }, [desk.ready, made])
  // What is open stays open when a newer task arrives.
  useEffect(() => { if (desk.ready && !picked && task) setPicked(task.task.task_id) }, [desk.ready, picked, task])
  // An answer that comes late opens nothing once the researcher went elsewhere.
  const spot = view === 'work' ? view + picked : view
  const latest = useRef(spot)
  latest.current = spot
  const enter = async (id: string) => {
    await desk.refresh()
    if (latest.current !== spot) return
    setPicked(id)
    setView('work')
  }
  const known = new Set(desk.tasks.map(t => t.task.task_id))
  const loose = desk.jobs.filter(j => !known.has(j.task_id))
  const open = loose.filter(j => running(j) || j.exec === 'registered' || j.exec === 'unverified')
  const entry = (t: Task, name = t.task.goal || t.task.task_id) => {
    const [mark, text] = taskMark(t)
    const id = t.task.task_id
    return <p key={id}><button data-testid={'task-open-' + id} data-selected={t === task && view === 'work'}
      onClick={() => { setPicked(id); setView('work') }}>{name}</button> <Chip mark={mark}>{text}</Chip></p>
  }
  return <main hidden={hidden} data-testid="desk">
    <div className="canvas">
      <nav>{(Object.keys(views) as (keyof typeof views)[]).map(k =>
        <button key={k} data-testid={'desk-view-' + k} aria-pressed={view === k} onClick={() => {
          setView(k)
          if (k !== 'drafts') void run(readChannels) // a finished sample changes what a channel may do
        }}>{views[k]}</button>)}</nav>
      {desk.error && <p role="alert" className="warning" data-testid="desk-stale">
        {desk.ready ? '读不到最新状态，下面可能已经过时' : '读不到任务和工作'} · {desk.error}</p>}
      {desk.withheld > 0 && <p role="status" className="warning" data-testid="desk-withheld">
        有 {desk.withheld} 条活动记录的内容暂时不能显示。活动日志写不进，或者分不清内容属于哪个研究，核心就先不给出来。记录没有丢，恢复后会自动读到。</p>}
      {unread && <p className="warning" role="alert" data-testid="desk-adoptions">没有读到采纳记录 · {unread}</p>}
      <Problem>{error}</Problem>
      <Unanswered after={desk.refresh} enter={enter} />
      {view === 'work' && (task ? <TaskCard key={task.task.task_id} task={task} adoptions={adoptions} place={place} channels={channels} fresh={fresh} after={desk.refresh} lead={lead} enter={enter} />
        : <p className="empty">{fresh ? '还没有交给助手的任务' : desk.error ? '任务还没有读到' : '正在读取…'}</p>)}
      <div hidden={view !== 'new'}><NewTask place={place} channels={channels} after={enter} /></div>
      {view === 'rules' && <>
        <Channels place={place} list={channels} after={readChannels} />
        <PolicyPanel place={place} channels={channels} after={readChannels} />
        <BudgetPanel place={place} channels={channels} />
      </>}
      {view === 'drafts' && <>
        <Drafts tasks={desk.tasks} lead={lead} />
        <Ideas studies={place.studies} studyOf={place.studyOf} tick={tick} tasks={desk.tasks} known={!!fresh} lead={lead} open={enter} />
      </>}
    </div>
    <aside>
      <section data-testid="task-list">
        <h2>任务</h2>
        {grouped(desk.tasks).map(group => group.length === 1 ? entry(group[0]) : <details key={group.at(-1)!.task.task_id} className="group" data-testid="task-group">
          <summary>逐组恢复扫描 · {group.length} 项 {tally(group)}</summary>
          {group.map(t => entry(t, '提案 ' + short(t.jobs.find(j => j.proposal)?.proposal ?? t.task.task_id)))}
        </details>)}
      </section>
      {open.length > 0 && <section data-testid="job-list">
        <h2>不属于助手任务的工作</h2>
        {open.map(j => <JobCard key={j.job_id} job={j} channels={channels} fresh={fresh} after={desk.refresh} />)}
      </section>}
      <AcceptancePanel tick={tick} />
    </aside>
  </main>
}
