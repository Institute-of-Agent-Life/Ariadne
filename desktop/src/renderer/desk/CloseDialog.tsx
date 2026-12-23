import { useEffect, useRef, useState } from 'react'
import { unwrap } from '../../api'
import { held, running, undecided, unfinished, type Work } from '../../desk'
import { Problem } from './parts'
import { write } from './requests'
import { readWork, useAction, useNames } from './useDesk'
import { plain } from './words'

const again = (ms: number) => new Promise(next => setTimeout(next, ms))
type Way = 'pause' | 'stop'
interface Left { job_id: string; reason: string }

// A pause names the work that it did not hold. A turn that was sent is only
// waited for. Anything else was meant to be held and goes on.
async function settled(left: Left[]) {
  if (!left.length) return
  const { jobs } = await readWork()
  const loose = left.filter(l => {
    const j = jobs.find(j => j.job_id === l.job_id)
    return !j || running(j) && j.pausable && !held(j)
  })
  if (loose.length) throw Error('没有停住 · ' + loose.map(l => l.job_id + ' ' + l.reason).join('；'))
}

// The main process holds the window until every piece of work was decided.
export function CloseDialog() {
  const [ask, setAsk] = useState<{ quit: boolean }>()
  const [work, setWork] = useState<Work[]>()
  const [ways, setWays] = useState<Record<string, Way>>({})
  const box = useRef<HTMLDialogElement>(null)
  const names = useNames((work ?? []).map(w => w.proposal))
  const { busy, error, run } = useAction()
  const read = async () => {
    setWork(undefined) // what cannot be read again is no longer known
    const { tasks, jobs } = await readWork()
    setWork(unfinished(tasks, jobs))
  }
  useEffect(() => {
    let live = true
    async function wait() {
      while (live) {
        try {
          const next = unwrap<{ quit: boolean }>(await window.ariadne.request('CLOSING', ''))
          if (!live) return
          setWays({})
          setWork(undefined)
          setAsk(next)
          void run(read)
        } catch { await again(1000) }
      }
    }
    void wait()
    return () => { live = false }
  }, [])
  useEffect(() => {
    if (ask && !box.current?.open) box.current?.showModal?.()
  }, [ask])
  if (!ask) return null
  const open = undecided(work ?? [])
  const ready = !!work && open.every(w => ways[w.id])
  const leave = (how = '') => window.ariadne.request('LEAVE', how).then(unwrap)
  return <dialog ref={box} className="close" data-testid="close-dialog" onCancel={() => setAsk(undefined)}>
    <h2>{ask.quit ? '退出前' : '关窗前'}{error && !work ? '读不到还有哪些工作' : '还有工作'}</h2>
    {!work && !error && <p role="status">正在读取…</p>}
    {work?.map(w => <article key={w.id} data-testid={'close-dialog-' + w.id}>
      <b title={w.label}>{names[w.proposal ?? ''] ? plain(w.kind) + ' · ' + names[w.proposal!] : w.label}</b>
      {w.stopping && <p className="warning">停止请求已发出，还没有确认</p>}
      {w.settled ? !w.stopping && <p>已暂停，不会再推进</p>
        : w.background ? <p>策略允许，离开后继续</p> : <>
          {(['pause', 'stop'] as const).map(k => <label key={k}><input type="radio" name={'close-' + w.id}
            data-testid={'close-dialog-' + k + '-' + w.id} checked={ways[w.id] === k} disabled={busy || k === 'pause' && !!w.noPause}
            onChange={() => setWays({ ...ways, [w.id]: k })} />{k === 'pause' ? '暂停' : '停止这项工作'}</label>)}
          {(w.noPause || w.detail) && <small>{w.noPause || w.detail}</small>}
        </>}
    </article>)}
    {work && !work.length && <p>现在没有还在运行的工作了</p>}
    <Problem>{error}</Problem>
    <div>
      <button className="primary" data-testid="close-dialog-stay" disabled={busy} onClick={() => setAsk(undefined)}>保持窗口打开</button>
      <button data-testid="close-dialog-leave" disabled={busy || !ready} onClick={() => run(async () => {
        try {
          const left: Left[] = []
          for (const w of open) left.push(...(await write<{ running?: Left[] }>(w.path + '/' + ways[w.id])).running ?? [])
          await settled(left)
          await leave()
        } catch (e) {
          await read().catch(() => undefined)
          throw e
        }
      })}>{open.length ? '按选择处理并离开' : '离开'}</button>
      {error && !work && <>
        <button data-testid="close-dialog-retry" disabled={busy} onClick={() => run(read)}>重新读取</button>
        <button data-testid="close-dialog-anyway" disabled={busy} onClick={() => run(() => leave('anyway'))}>仍然离开，核心保持原状</button></>}
    </div>
  </dialog>
}
