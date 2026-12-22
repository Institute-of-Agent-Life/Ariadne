import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { api } from '../../api'
import { running, type Job, type Task } from '../../desk'

export interface DeskState { tasks: Task[]; jobs: Job[]; error: string; ready: boolean }

export async function readWork() {
  const [tasks, jobs] = await Promise.all([api<{ tasks: Task[] }>('tasks'), api<{ jobs: Job[] }>('jobs')])
  return { tasks: tasks.tasks, jobs: jobs.jobs }
}

// The event log says cheaply whether anything changed. A task that is being
// advanced also changes without an event.
export function useDesk(pause = 1500) {
  const [state, setState] = useState<DeskState>({ tasks: [], jobs: [], error: '', ready: false })
  const version = useRef(0)
  const moving = useRef(true)
  const refresh = useCallback(async () => {
    const mine = ++version.current
    const next = await readWork()
    if (mine !== version.current) return
    moving.current = next.tasks.some(t => t.state.state === 'running') || next.jobs.some(running)
    setState({ ...next, error: '', ready: true })
  }, [])
  useEffect(() => {
    let live = true
    let after = 0
    let timer: ReturnType<typeof setTimeout>
    async function look() {
      try {
        const { events } = await api<{ events: { seq: number }[] | null }>('events?after=' + after)
        if (!live) return
        if (events?.length || moving.current) await refresh()
        after = events?.at(-1)?.seq ?? after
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
const listen = (changed: () => void) => { forms.add(changed); return () => { forms.delete(changed) } }
export function useSaved<T>(name: string, initial: T) {
  const key = 'ariadne.' + name
  const saved = useSyncExternalStore(listen, () => localStorage.getItem(key))
  const [first] = useState(initial)
  const value = useMemo<T>(() => {
    try { return { v: first, ...JSON.parse(saved ?? '{}') }.v } catch { return first }
  }, [saved, first])
  return [value, (next: T) => {
    localStorage.setItem(key, JSON.stringify({ v: next }))
    for (const changed of forms) changed()
  }] as const
}
