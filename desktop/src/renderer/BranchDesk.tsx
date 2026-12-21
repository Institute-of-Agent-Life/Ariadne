import { BoundsPanel } from './BoundsPanel'
import { ContrastPanel } from './ContrastPanel'
import { useEffect, useRef, useState } from 'react'
import { api } from '../api'
import type { Adoption, Authorization, LeverState, ProposalState, SweepState, Description, Intent, Preview, Proposal,
  Refusal, Summary, Sweep } from '../branch'
import { changeText, ProposalForm, type ProposalProps } from './ProposalForm'
import { AdoptionChecks, PreviewPanel, SweepSummary } from './BranchEvidence'
import { progress, sweepGrants, validateSummary, validateSweep, type SweepGrant } from './sweepRecovery'
import { useBranchWrites, type Choice, type Operation } from './branchRequests'

function retryDetails(op: Exclude<Operation, { kind: '授权运行' }>) {
  switch (op.kind) {
    case '建立提案': return [op.input.label, op.input.reason, ...op.input.changes.map(changeText), ...(op.input.parents ?? [])].join(' · ')
    case '生成预览': return op.proposal.id
    case '运行提案': return op.proposal.id + ' · ' + op.authorization
    case '建立扫描': return op.base
    case '执行扫描': return op.sweep.id + ' · ' + op.authorization
    case '采纳': return [op.by, op.proposal, op.result.run, op.authorization, '预览 v' + op.version].join(' · ')
  }
}

type DialogChoice = Choice & { retry?: Intent }

function sameChoice(a: Choice, b: Choice) {
  if ('sweep' in a) return 'sweep' in b && a.sweep.id === b.sweep.id && a.sweep.sweep_sha256 === b.sweep.sweep_sha256
  return 'proposals' in b && a.proposals.length === b.proposals.length &&
    a.proposals.every(x => b.proposals.some(y => x.proposal.id === y.proposal.id &&
      x.proposal.content_sha256 === y.proposal.content_sha256 && x.version === y.version))
}

function Confirmation({ choice, cancel, confirm, busy }: {
  choice: DialogChoice; cancel: () => void; confirm: (intent: Intent) => void; busy: boolean
}) {
  const [note, setNote] = useState(choice.retry?.note ?? '')
  const dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => { dialog.current?.showModal?.() }, [])
  const sweep = 'sweep' in choice ? choice.sweep : undefined
  const entries = 'sweep' in choice ? choice.sweep.entries : choice.proposals.map(({ proposal: p, version }) => ({
    key: p.label, proposal: p.id, content_sha256: p.content_sha256, version
  }))
  function accept() {
    if (choice.retry) return confirm(choice.retry)
    if ('sweep' in choice) {
      confirm({ note, sweep: { id: choice.sweep.id, digest: choice.sweep.sweep_sha256 } })
    } else {
      confirm({ note, proposals: choice.proposals.map(({ proposal: p, version }) =>
        ({ id: p.id, digest: p.content_sha256, base: p.base.run_sha256, version })) })
    }
  }
  return <dialog ref={dialog} data-testid="authorization-dialog" aria-label="授权运行"
    onCancel={e => { e.preventDefault(); if (!busy) cancel() }}>
    <h2>确认授权运行</h2>
    <p>仅授权以下 {entries.length} 项，每项一次。确认后仍需手动运行。</p>
    {sweep && <p>{sweep.id} · {sweep.sweep_sha256}</p>}
    {entries.map(e => <div key={e.proposal} className="group">
      <b>{e.key} · 预览 v{e.version}</b>
      <p>{e.proposal}</p><small>{e.content_sha256}</small>
    </div>)}
    <label>授权备注<textarea readOnly={!!choice.retry} value={note} onChange={e => setNote(e.target.value)} /></label>
    <button disabled={busy} data-testid="cancel-authorization" onClick={cancel}>取消</button>
    <button disabled={busy} data-testid="authorize-confirm" onClick={accept}>再次确认授权</button>
  </dialog>
}

export function authorizable(status: Preview['status'] | undefined, inScope: boolean) {
  return inScope && (status === 'succeeded' || status === 'gap')
}

export function BranchDesk(props: ProposalProps) {
  const [levers, setLevers] = useState<LeverState>()
  const [states, setStates] = useState<ProposalState[]>([])
  const proposals = states.map(s => s.proposal).filter(p => !p.generated)
  const [reload, setReload] = useState(0)
  const { submit, pending, sending, active: writing, receipt, acknowledge } = useBranchWrites(props.run)
  const [description, edit] = useState<Description>({ label: '', purpose: '', created_by: '', reason: '' })
  const [checked, setChecked] = useState<string[]>([])
  const [previews, setPreviews] = useState<Record<string, Preview>>({})
  const [shown, show] = useState<Preview>()
  const [choice, setChoice] = useState<DialogChoice>()
  const [auths, setAuths] = useState<Authorization[]>([])
  const [chosenRuns, setChosenRuns] = useState<Record<string, string>>({})
  const [refusals, setRefusals] = useState<Refusal[]>([])
  const [sweep, setSweep] = useState<Sweep>()
  const grants = sweepGrants(states)
  const [restored, setRestored] = useState<ReturnType<typeof progress>>()
  const [sweepReady, setSweepReady] = useState(false)
  const [summary, setSummary] = useState<Summary>()
  const [adoptions, setAdoptions] = useState<Adoption[]>([])
  const [busy, setBusy] = useState(true)
  const mounted = useRef(false)
  const [error, setError] = useState('')
  const [listIssue, setListIssue] = useState<{ message?: string; missing?: string }>({})
  // A controlled select without a matching option would display the first grant.
  const selectedGrant = sweepReady ? grants.find(g => g.id === restored?.id) : undefined
  const selected = proposals.filter(p => checked.includes(p.id))
  const sweeping = sweep && checked.includes(sweep.id)
  const sweepAuth = restored ?? (sweep && auths.find(a => a.items.length === 1 && a.items.some(i =>
    'sweep' in i && i.sweep === sweep.id && i.sweep_sha256 === sweep.sweep_sha256)))
  const sweepComplete = summary ? summary.status === 'complete' : !!restored && restored.completed === sweep?.expected.length
  const ready = (id: string) => authorizable(previews[id]?.status, !!previews[id]?.in_scope)
  const blocked = sweep?.entries.filter(e => previews[e.proposal] && !ready(e.proposal)) ?? []
  const canAuthorize = sweeping ? sweepReady && !sweepAuth && !blocked.length : selected.length > 0 && selected.every(p => ready(p.id))

  useEffect(() => {
    mounted.current = true
    let active = true
    setBusy(true)
    setError('')
    setLevers(undefined)
    setStates([])
    setChecked([])
    setPreviews({})
    // The desk is keyed by run. A reload invalidates permission to execute,
    // not the last confirmed receipt or the researcher's choice of grant.
    setAuths(auths.filter(a => a.id === sweepAuth?.id))
    setSweepReady(false)
    if (!sweepAuth) {
      setSweep(undefined)
      setSummary(undefined)
    }
    setChosenRuns({})
    show(undefined)
    const run = props.run
    Promise.allSettled([
      api<LeverState>('runs/' + encodeURIComponent(run) + '/levers'),
      api<{ proposals: ProposalState[] }>('proposals')
    ]).then(async ([base, list]) => {
      if (!active) return
      const failures = []
      if (base.status === 'rejected') failures.push(base.reason.message)
      else if (base.value.base.run !== run) failures.push('杠杆基准不符')
      else setLevers(base.value)
      if (list.status === 'rejected') setListIssue(old => ({ ...old, message: list.reason.message }))
      else {
        const local = list.value.proposals.filter(s => s.proposal.base.run === run)
        setStates(local)
        const available = sweepGrants(local)
        const retries = pending.flatMap(({ operation }) => operation.kind === '执行扫描' ? [operation.authorization] : [])
        const preferred = writing?.kind === '执行扫描' ? writing.authorization :
          sweepAuth?.id ?? (retries.length === 1 ? retries[0] : undefined)
        const grant = preferred ? available.find(g => g.id === preferred) :
          !retries.length && available.length === 1 ? available[0] : undefined
        if (preferred && !grant) {
          setListIssue(old => ({ ...old, missing: preferred }))
        } else if (grant) {
          try { await restoreSweep(grant, available, () => active) }
          catch (e) { failures.push((e as Error).message) }
          if (!active) return
        } else setListIssue({})
      }
      setError(failures.join(' · '))
      setBusy(false)
    })
    return () => { active = false; mounted.current = false }
  }, [props.run, reload])

  async function refresh(p: Proposal) {
    const status = await api<ProposalState>('proposals/' + p.id)
    const { proposal } = status
    if (proposal.id !== p.id || proposal.base.run !== props.run || proposal.content_sha256 !== p.content_sha256) {
      throw Error('提案状态绑定不符')
    }
    setStates(old => old.map(s => s.proposal.id === p.id ? status : s))
  }
  async function viewVersion(p: Proposal, n: number) {
    const v = await api<Preview>('proposals/' + p.id + '/previews/' + n)
    if (v.proposal !== p.id || v.content_sha256 !== p.content_sha256 || v.version !== n) throw Error('预览版本不符')
    setChosenRuns(old => ({ ...old, [p.id]: '' }))
    setPreviews({ ...previews, [p.id]: v })
    show(v)
  }
  async function perform(action: () => Promise<void>) {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      await action()
    } catch (e) {
      const failure = e as Error & { code?: string }
      setError(failure.message)
      if (['unauthorized','stale','bad_request'].includes(failure.code ?? '')) {
        try { await readRefusals() } catch { setError(failure.message + ' · 拦截记录读取失败') }
      }
    } finally {
      setBusy(false)
    }
  }
  async function readRefusals() {
    setRefusals((await api<{ refusals: Refusal[] }>('refusals')).refusals)
  }
  function ask() {
    if (!canAuthorize) return
    const next = sweep && sweeping ? { sweep } :
      { proposals: selected.map(p => ({ proposal: p, version: previews[p.id].version })) }
    const retry = pending.find(({ operation: op }) => op.kind === '授权运行' && sameChoice(next, op.choice))?.operation
    setChoice(retry?.kind === '授权运行' ? { ...retry.choice, retry: retry.intent } : next)
  }
  function execute(op: Operation) {
    if (busy || sending) return
    if (op.kind === '授权运行') setChoice(undefined)
    setError('')
    void submit(op)
  }

  // Apply the receipt after this mount has loaded its baseline. If the desk
  // unmounts during a follow-up read, the next mount still owns the receipt.
  useEffect(() => {
    if (!receipt || busy) return
    void perform(async () => {
      if ('error' in receipt) throw receipt.error
      const { operation: op, value } = receipt
      switch (op.kind) {
        case '建立提案': {
          const p = value as Proposal
          if (p.base.run !== props.run || p.generated || p.scope !== op.input.scope) throw Error('提案与基准或范围不符')
          setStates(old => old.some(s => s.proposal.id === p.id) ? old : [...old, { proposal: p, previews: [], authorizations: [] }])
          if (op.input.scope === 'cell') setChecked([])
          break
        }
        case '生成预览': {
          const p = op.proposal
          const v = value as Preview
          if (v.proposal !== p.id || v.content_sha256 !== p.content_sha256) throw Error('预览与提案不符')
          setStates(old => old.map(s => s.proposal.id === p.id ? { ...s, previews: [...new Set([...s.previews, v.version])] } : s))
          setChosenRuns(old => ({ ...old, [p.id]: '' }))
          setPreviews({ ...previews, [p.id]: v })
          show(v)
          break
        }
        case '授权运行': {
          const { intent } = op
          const auth = value as Authorization
          const matches = 'sweep' in intent ? auth.items.length === 1 && auth.items.every(i =>
            'sweep' in i && i.sweep === intent.sweep.id && i.sweep_sha256 === intent.sweep.digest)
            : auth.items.length === intent.proposals.length && intent.proposals.every(p => auth.items.some(i =>
              'proposal' in i && i.proposal === p.id && i.version === p.version &&
              i.content_sha256 === p.digest && i.base_run_sha256 === p.base))
          if (!matches || auth.limit !== 1) throw Error('授权回执与确认范围不符')
          setAuths([auth, ...auths])
          setChecked([])
          if ('sweep' in op.choice && op.choice.sweep.id !== sweep?.id) {
            setRestored(undefined)
            setSweep(op.choice.sweep)
            await readSummary(op.choice.sweep, auth.id)
          }
          break
        }
        case '运行提案':
          await refresh(op.proposal)
          break
        case '建立扫描': {
          const s = value as Sweep
          validateSweep(s, props.run)
          setRestored(undefined)
          setSweep(s)
          setChecked([])
          await readSummary(s)
          break
        }
        case '执行扫描': {
          const data = value as Summary
          validateSummary(op.sweep, data)
          if (data.authorization !== op.authorization) throw Error('摘要与扫描授权不符')
          const grant = grants.find(g => g.id === op.authorization)
          if (grant) progress(op.sweep, grant)
          // The confirmed POST still pins the grant if the remount's GET failed.
          setRestored({ id: op.authorization, completed: data.rows.length })
          setSweep(op.sweep)
          setSweepReady(!!grant || sweepAuth?.id === op.authorization)
          setSummary(data)
          break
        }
        case '采纳': {
          const a = value as Adoption
          if (a.run !== op.result.run || a.run_sha256 !== op.result.run_sha256 || a.proposal !== op.proposal) {
            throw Error('采纳回执与运行不符')
          }
          setAdoptions([a, ...adoptions.filter(old => old.id !== a.id)])
          break
        }
      }
    }).finally(() => {
      if (mounted.current) acknowledge(receipt)
    })
  }, [receipt, busy, acknowledge])

  async function restoreSweep(grant: SweepGrant, initial?: SweepGrant[], active = () => true) {
    const pinned = sweepAuth?.id === grant.id && sweep
    if (!pinned) {
      setRestored(undefined)
      setSweep(undefined)
      setSummary(undefined)
    }
    setSweepReady(false)
    setChecked([])
    const data = await api<SweepState>('sweeps/' + grant.sweep)
    if (!active()) return
    validateSweep(data.sweep, props.run)
    if (pinned && (pinned.id !== data.sweep.id || pinned.sweep_sha256 !== data.sweep.sweep_sha256)) {
      throw Error('扫描绑定不符')
    }
    setRestored(progress(data.sweep, grant))
    setSweep(data.sweep)
    // On a switch the mounted list can predate either execution.
    const available = initial ?? (data.summary?.authorization === grant.id
      ? grants : await refreshGrant(data.sweep, grant.id))
    if (data.summary) displaySummary(data.sweep, data.summary, grant.id, available)
    if (initial) setListIssue({})
    setSweepReady(true)
  }
  async function refreshGrant(s: Sweep, id: string) {
    const list = await api<{ proposals: ProposalState[] }>('proposals').catch(e => {
      setListIssue(old => ({ ...old, message: e.message }))
      throw e
    })
    const local = list.proposals.filter(state => state.proposal.base.run === props.run)
    const available = sweepGrants(local)
    const selected = available.find(g => g.id === id)
    setStates(local)
    if (!selected) {
      setListIssue(old => ({ ...old, missing: id }))
      throw Error('缺少扫描授权 · ' + id)
    }
    setRestored(progress(s, selected))
    setListIssue({})
    return available
  }
  async function readSummary(s: Sweep, grant?: string) {
    setSweepReady(false)
    if (summary?.sweep !== s.id || summary.authorization !== grant) setSummary(undefined)
    const data = await api<SweepState>('sweeps/' + s.id)
    validateSweep(data.sweep, props.run)
    if (data.sweep.id !== s.id || data.sweep.sweep_sha256 !== s.sweep_sha256) throw Error('扫描绑定不符')
    const available = grant && (grant === restored?.id || listIssue.message || listIssue.missing)
      ? await refreshGrant(s, grant) : grants
    if (data.summary) displaySummary(s, data.summary, grant, available)
    if (data.summary?.authorization !== grant || !data.summary) setSummary(undefined)
    setSweepReady(true)
  }
  function displaySummary(s: Sweep, data: Summary, grant: string | undefined, available: SweepGrant[]) {
    validateSummary(s, data)
    // GET returns the newest summary across all grants. A different owner
    // must also be bound to this sweep, but cannot supply our progress.
    if (data.authorization === grant) setSummary(data)
    else if (data.authorization) {
      const owner = available.find(g => g.id === data.authorization)
      if (!owner) throw Error('摘要与扫描授权不符')
      progress(s, owner)
    }
  }
  function statusDetails({ proposal: p, previews: versions, authorizations }: ProposalState) {
    const version = previews[p.id]?.version ?? versions.at(-1)
    return <>
      <div>预览版本 {versions.map(n => <button key={n} data-testid={'version-' + p.id + '-' + n}
        aria-pressed={version === n} onClick={() => perform(() => viewVersion(p,n))}>v{n}</button>)}</div>
      {authorizations.map(a => <div key={a.id} className="group">
        <p>授权 {a.id} · {a.by} {a.sweep} · 预览 v{a.version} · 已用 {a.used} / {a.limit}</p>
        <small>{a.preview_sha256}</small>
        {a.runs.map(r => <p key={r.request_id}>{r.result
          ? [r.result.run, r.result.status, r.result.gap, r.result.run_sha256].join(' ') : '已预留，等待结果'}</p>)}
      </div>)}
      <button data-testid={'refresh-' + p.id} onClick={() => perform(() => refresh(p))}>刷新提案状态</button>
    </>
  }
  const generated = states.filter(s => s.proposal.generated)
  const alerts = [listIssue.message, listIssue.missing && '缺少扫描授权 · ' + listIssue.missing, error].filter(Boolean)
  return <section className="derive">
    {alerts.length > 0 && <p role="alert" className="warning">{[...new Set(alerts)].join(' · ')}</p>}
    {(busy || sending) && <p role="status">正在处理…</p>}
    <fieldset disabled={busy || sending || !!choice}>
      {pending.map(({ id, operation: op }) => <div key={id} className="warning">
        <p>{op.kind} · 回执未确认 · {id}</p>
        {op.kind === '授权运行'
          ? <button data-testid="retry-authorization"
              onClick={() => setChoice({ ...op.choice, retry: op.intent })}>重新确认原授权</button>
          : <>
            <small>{retryDetails(op)}</small>
            <button data-testid="retry-write" onClick={() => execute(op)}>重试原请求</button>
          </>}
      </div>)}
      <button data-testid="branch-reload" onClick={() => setReload(n => n + 1)}>重读杠杆与提案</button>
      <ProposalForm {...props} levers={levers} description={description} edit={edit} checked={selected} create={input => execute({ kind: '建立提案', input })} />
      {states.map(state => {
        const { proposal: p, previews: versions, authorizations } = state
        if (p.generated) return null
        const v = previews[p.id]
        const version = v?.version ?? versions.at(-1)
        const auth = authorizations.find(a => a.version === version && a.used < a.limit && !a.sweep) ??
          auths.find(a => !authorizations.some(known => known.id === a.id) &&
            a.items.some(i => 'proposal' in i && i.proposal === p.id && i.version === version))
        const candidates = authorizations.flatMap(a => a.version !== version || a.sweep ? [] :
          a.runs.flatMap(r => r.result?.status === 'succeeded' && r.result.run && r.authorization === a.id &&
            r.proposal === p.id && r.base_run === p.base.run && r.base_run_sha256 === p.base.run_sha256 &&
            r.content_sha256 === p.content_sha256 && r.preview.version === version && r.preview.sha256 === a.preview_sha256
            ? [{ grant: a.id, result: r.result }] : []))
        const chosen = candidates.find(c => c.result.run === chosenRuns[p.id])
        return <article key={p.id} data-testid={'proposal-' + p.id}>
          <label><input type="checkbox" data-testid={'check-' + p.id} checked={checked.includes(p.id)}
            disabled={!!sweeping} onChange={e => setChecked(e.target.checked ? [...checked, p.id] : checked.filter(id => id !== p.id))} />
            {p.label} · {p.scope}</label>
          <p>{p.purpose}</p><blockquote>{p.reason}</blockquote>
          {p.changes.map(c => <p key={c.lever}>{changeText(c)}</p>)}
          <small>{p.id} · {p.content_sha256}</small>
          {statusDetails(state)}
          <p>{version ? '预览 v' + version : '尚未预览'} · {auth ? '授权 ' + auth.id :
            authorizations.some(a => a.version === version) ? '额度已用尽' : '未授权'}</p>
          <button data-testid={'preview-' + p.id} onClick={() => execute({ kind: '生成预览', proposal: p })}>生成预览</button>
          {v && <button onClick={() => show(v)}>查看预览</button>}
          <button data-testid={'run-' + p.id}
            disabled={pending.some(({ operation: op }) => op.kind === '运行提案' && op.proposal.id === p.id)}
            onClick={() => execute({ kind: '运行提案', proposal: p, authorization: auth?.id ?? '' })}>运行</button>
          <label>采纳运行<select data-testid={'adoption-run-' + p.id} value={chosen?.result.run ?? ''}
            disabled={!candidates.length} onChange={e => setChosenRuns({ ...chosenRuns, [p.id]: e.target.value })}>
            <option value="">{candidates.length ? '请选择成功运行' : '此版本无成功运行'}</option>
            {candidates.map(c => <option key={c.result.run} value={c.result.run}>
              {c.result.run} · 授权 {c.grant} · 预览 v{version}
            </option>)}
          </select></label>
          <button data-testid={'adopt-' + p.id} disabled={!chosen || !description.created_by.trim()}
            onClick={() => chosen && version && execute({ kind: '采纳', proposal: p.id, result: chosen.result,
              by: description.created_by, authorization: chosen.grant, version })}>采纳</button>
        </article>
      })}
      {levers && !levers.declaration.preview && <p className="warning">研究没有声明预览，不能授权。</p>}
      <h3>逐组恢复扫描</h3>
      {!!generated.length && <details>
        <summary>扫描提案与用量 · {generated.length}</summary>
        {generated.map(state => <article key={state.proposal.id} data-testid={'generated-' + state.proposal.id}>
          <b>{state.proposal.label}</b><p>{state.proposal.id}</p>
          {statusDetails(state)}
        </article>)}
      </details>}
      <button data-testid="sweep-new" disabled={!levers?.declaration.levers.some(l => l.id === 'restore')}
        onClick={() => execute({ kind: '建立扫描', base: props.run })}>建立扫描</button>
      {grants.length > 0 && <label>已授权扫描<select value={selectedGrant?.id ?? ''}
        onChange={e => {
          const selected = grants.find(g => g.id === e.target.value)
          if (selected) perform(() => restoreSweep(selected))
        }}>
        {!selectedGrant && <option value="">选择已有扫描</option>}
        {grants.map(g => <option key={g.id} value={g.id}>{g.sweep} · {g.id}</option>)}
      </select></label>}
      {sweep && <article data-testid={'sweep-' + sweep.id}>
        <label><input type="checkbox" data-testid={'check-' + sweep.id} disabled={!!selected.length || !!sweepAuth || !sweepReady}
          checked={!!sweeping} onChange={e => setChecked(e.target.checked ? [sweep.id] : [])} />
          预期 {sweep.expected.length} 个键 · {sweep.id}</label>
        <details><summary>逐支预览</summary>
          {sweep.entries.map(e => <div className="group" key={e.key}>
            <button data-testid={'sweep-preview-' + e.key} onClick={() => perform(async () => {
              const v = await api<Preview>('proposals/' + e.proposal + '/previews/' + e.version)
              if (v.proposal !== e.proposal || v.version !== e.version || v.content_sha256 !== e.content_sha256) {
                throw Error('预览与扫描键不符')
              }
              setPreviews({ ...previews, [e.proposal]: v })
              show(v)
            })}>{e.key} · 预览 v{e.version}</button>
            <small>{e.proposal} · {e.preview_sha256}</small>
          </div>)}
        </details>
        {!!blocked.length && <p className="warning">以下键的预览未通过 · {blocked.map(e => e.key).join('、')}</p>}
        <button data-testid="sweep-refresh" onClick={() => perform(() => readSummary(sweep, sweepAuth?.id))}>刷新摘要</button>
        <button data-testid="sweep-run" disabled={!sweepReady || !sweepAuth || !!blocked.length ||
          sweepComplete || pending.some(({ operation: op }) =>
            op.kind === '执行扫描' && op.sweep.id === sweep.id)}
          onClick={() => sweepAuth && execute({ kind: '执行扫描', sweep, authorization: sweepAuth.id })}>
          {sweepComplete ? '扫描已完成' : restored?.completed || summary?.status === 'partial' ? '继续扫描' : '执行扫描'}</button>
      </article>}
      <button data-testid="authorize" disabled={!canAuthorize || !levers?.declaration.preview} onClick={ask}>授权运行</button>
      {!canAuthorize && <small>请勾选已通过范围核对的预览提案或一份扫描。</small>}
      {shown && <PreviewPanel preview={shown} />}
      {sweep && sweepReady && !summary && <p data-testid="sweep-summary">
        {sweepAuth ? '此授权暂无可用摘要' : '尚无摘要'} · 已成功 {restored?.completed ?? 0} / {sweep.expected.length}</p>}
      {summary && <SweepSummary data={summary} />}
      <div data-testid="refusals">
        <button onClick={() => perform(readRefusals)}>读取拦截记录</button>
        {refusals.map((r,i) => <p key={i}>{r.at} · {r.proposal} · {r.scope} · {r.requested_by} · {r.reason}
          <small> 请求 {r.request_id} · 已查授权 {r.authorizations_checked?.join('、') || '无'}</small></p>)}
      </div>
      <button onClick={() => perform(async () => setAdoptions((await api<{ adoptions: Adoption[] }>('adoptions')).adoptions))}>读取采纳记录</button>
      {!!adoptions.length && <div data-testid="adoption-checks">
        {adoptions.map(a => <AdoptionChecks key={a.id} value={a} />)}
      </div>}
    </fieldset>
    <ContrastPanel base={props.run} states={states} summary={summary} />
    <BoundsPanel />
    {choice && <Confirmation choice={choice} cancel={() => setChoice(undefined)}
      confirm={intent => execute({ kind: '授权运行', intent, choice })} busy={busy} />}
  </section>
}
