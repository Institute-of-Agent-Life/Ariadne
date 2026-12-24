import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { api } from '../../api'
import { running, type Job, type Task } from '../../desk'
import type { ProposalState } from '../../branch'
import { persist } from '../persist'

// withheld counts what the log tells without its content, and reads the readings that
// went well.
export interface DeskState { reads: number; tasks: Task[]; jobs: Job[]; error: string; ready: boolean; withheld: number }
interface Happened { seq: number; task_id?: string; withheld?: boolean }

export async function readWork() {
  const [tasks, jobs] = await Promise.all([api<{ tasks: Task[] }>('tasks'), api<{ jobs: Job[] }>('jobs')])
  return { tasks: tasks.tasks, jobs: jobs.jobs }
}

// The event log says cheaply whether anything changed. A task that is being
// advanced also changes without an event.
export function useDesk(pause = 1500) {
  const [state, setState] = useState<DeskState>({ tasks: [], jobs: [], error: '', ready: false, withheld: 0, reads: 0 })
  const version = useRef(0)
  const moving = useRef(true)
  const began = useRef(new Map<string, number>())
  const refresh = useCallback(async () => {
    const mine = ++version.current
    const next = await readWork().catch(e => {
      // What is on screen is older than this from now on.
      if (mine === version.current) setState(s => ({ ...s, error: (e as Error).message }))
      throw e
    })
    if (mine !== version.current) return
    moving.current = next.tasks.some(t => t.state.state === 'running') || next.jobs.some(running)
    // Task ids are random. The log tells which came first.
    const order = (t: Task) => began.current.get(t.task.task_id) ?? Infinity
    next.tasks.sort((a, b) => order(a) === order(b) ? 0 : order(a) - order(b))
    setState(s => ({ ...next, error: '', ready: true, withheld: s.withheld, reads: s.reads + 1 }))
  }, [])
  useEffect(() => {
    let live = true
    let after = 0
    let seen = 0
    let timer: ReturnType<typeof setTimeout>
    async function look() {
      try {
        const events = (await api<{ events: Happened[] | null }>('events?after=' + after)).events ?? []
        if (!live) return
        for (const e of events) if (e.task_id && !began.current.has(e.task_id)) began.current.set(e.task_id, e.seq)
        const kept = events.filter(e => e.withheld)
        setState(s => s.withheld === kept.length ? s : { ...s, withheld: kept.length })
        const last = events.at(-1)?.seq ?? after
        if (last > seen || moving.current) await refresh()
        seen = last
        after = kept.length ? kept[0].seq - 1 : last // until they can be read
      } catch (e) {
        // Old work stays on screen, but never without a word.
        if (live) setState(s => ({ ...s, error: (e as Error).message }))
        moving.current = true
      }
      if (live) timer = setTimeout(look, pause)
    }
    void look()
    return () => { live = false; clearTimeout(timer) }
  }, [refresh, pause])
  return { ...state, refresh }
}

// Names that the researcher gave to proposals. One that cannot be read is left
// out, and its number stands for it.
export function useNames(proposals: (string | undefined)[]) {
  const [names, setNames] = useState<Record<string, string>>({})
  const missing = [...new Set(proposals.filter(id => id && !(id in names)))].sort().join(' ')
  useEffect(() => {
    if (!missing) return
    let live = true
    api<{ proposals: ProposalState[] }>('proposals').then(({ proposals }) => {
      if (live) setNames(Object.fromEntries(proposals.map(({ proposal: p }) => [p.id, p.label])))
    }).catch(() => undefined)
    return () => { live = false }
  }, [missing])
  return names
}

// Runs one action at a time and keeps its error next to the button.
export function useAction(after?: () => Promise<unknown> | void) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function run(action: () => Promise<unknown>) {
    setBusy(true)
    setError('')
    try {
      await action()
      await after?.()
      return true
    } catch (e) {
      setError((e as Error).message)
      return false
    } finally {
      setBusy(false)
    }
  }
  return { busy, error, run, setError }
}

// Words that the researcher would otherwise type again and again. They stay on
// this machine, and every form that is open shows the same ones.
const forms = new Set<() => void>()
export function unsave(name: string) {
  localStorage.removeItem('ariadne.' + name)
  for (const changed of forms) changed()
}
export const wordsOf = (name: string) => localStorage.getItem('ariadne.' + name)
export function savedAs<T>(name: string): T | undefined {
  try { return JSON.parse(wordsOf(name) ?? '{}').v } catch { return undefined }
}
export function save(name: string, v: unknown) {
  persist('ariadne.' + name, { v })
  for (const changed of forms) changed()
}
const listen = (changed: () => void) => { forms.add(changed); return () => { forms.delete(changed) } }
export function useSaved<T>(name: string, initial: T) {
  const key = 'ariadne.' + name
  const saved = useSyncExternalStore(listen, () => localStorage.getItem(key))
  const [first] = useState(initial)
  const value = useMemo<T>(() => {
    try { return { v: first, ...JSON.parse(saved ?? '{}') }.v } catch { return first }
  }, [saved, first])
  return [value, (next: T) => save(name, next)] as const
}
