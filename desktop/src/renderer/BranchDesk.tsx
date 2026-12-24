import { BoundsPanel } from './BoundsPanel'
import { ContrastPanel } from './ContrastPanel'
import { useEffect, useRef, useState } from 'react'
import { api } from '../api'
import type { Adoption, Authorization, LeverState, ProposalState, SweepState, Description, Intent, Preview, Proposal,
  Refusal, Summary, Sweep } from '../branch'
import { changeText, ProposalForm, scopeName, type ProposalProps } from './ProposalForm'
import { AdoptionChecks, PreviewPanel, SweepSummary } from './BranchEvidence'
import { sweepGrants, validateSweep } from './sweepRecovery'
import { canExecute, checking, choose, fail, locked, missing, receive, unselected, verify, type GrantState } from './sweepGrant'
import { useBranchWrites, type Choice, type Operation } from './branchRequests'
import { outcome, Raw, short } from './words'

function retryDetails(op: Exclude<Operation, { kind: '授权运行' }>) {
  switch (op.kind) {
    case '建立提案': return [op.input.label, op.input.reason, ...op.input.changes.map(c => changeText(c)), ...(op.input.parents ?? [])].join(' · ')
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
  const [problem, setProblem] = useState('')
  const dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => { dialog.current?.showModal?.() }, [])
  const sweep = 'sweep' in choice ? choice.sweep : undefined
  const entries = 'sweep' in choice ? choice.sweep.entries : choice.proposals.map(({ proposal: p, version }) => ({
    key: p.label, proposal: p.id, content_sha256: p.content_sha256, version
  }))
  function accept() {
    try {
      confirm(choice.retry ?? { note, ...'sweep' in choice
        ? { sweep: { id: choice.sweep.id, digest: choice.sweep.sweep_sha256 } }
        : { proposals: choice.proposals.map(({ proposal: p, version }) =>
          ({ id: p.id, digest: p.content_sha256, base: p.base.run_sha256, version })) } })
    } catch (e) {
      setProblem((e as Error).message)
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
    {problem && <p role="alert" className="warning">{problem}</p>}
    <button disabled={busy} data-testid="cancel-authorization" onClick={cancel}>取消</button>
    <button disabled={busy} data-testid="authorize-confirm" onClick={accept}>再次确认授权</button>
  </dialog>
}

export function authorizable(status: Preview['status'] | undefined, inScope: boolean) {
  return inScope && (status === 'succeeded' || status === 'gap')
}

const reveal = (card: HTMLElement | null) => card?.scrollIntoView?.({ block: 'center' })

export function BranchDesk({ seed, sought, fresh, grown, ran, ...props }: ProposalProps & {
  seed?: Description; sought?: string; fresh?: number
  grown?: (states: ProposalState[], adoptions: Adoption[]) => void; ran?: () => void
}) {
  const [levers, setLevers] = useState<LeverState>()
  const [states, setStates] = useState<ProposalState[]>([])
  const proposals = states.map(s => s.proposal).filter(p => !p.generated)
  const [reload, setReload] = useState(0)
  const { submit, pending, sending, grant, setGrant, receipt, acknowledge } = useBranchWrites(props.run)
  const [description, edit] = useState<Description>(seed ?? { label: '', purpose: '', created_by: '', reason: '' })
  const [checked, setChecked] = useState<string[]>([])
  const [previews, setPreviews] = useState<Record<string, Preview>>({})
  const [shown, show] = useState<Preview>()
  const [choice, setChoice] = useState<DialogChoice>()
  const [auths, setAuths] = useState<Authorization[]>([])
  const [chosenRuns, setChosenRuns] = useState<Record<string, string>>({})
  const [refusals, setRefusals] = useState<Refusal[]>([])
  const { sweep, summary, target } = grant
  const grants = sweepGrants(states)
  const [adoptions, setAdoptions] = useState<Adoption[]>([])
  const [busy, setBusy] = useState(true)
  const mounted = useRef(false)
  const [error, setError] = useState('')
  const verified = grant.phase === 'verified' ? grant : undefined
  const selected = proposals.filter(p => checked.includes(p.id))
  const sweeping = sweep && checked.includes(sweep.id)
  const sweepComplete = summary?.status === 'complete' || !!sweep && grant.completed === sweep.expected.length
  const draft = grant.phase === 'draft' && !grants.some(g => g.sweep === sweep?.id)
  const ready = (id: string) => authorizable(previews[id]?.status, !!previews[id]?.in_scope)
  const blocked = sweep?.entries.filter(e => previews[e.proposal] && !ready(e.proposal)) ?? []
  const canAuthorize = sweeping ? draft && !blocked.length : selected.length > 0 && selected.every(p => ready(p.id))

  useEffect(() => {
    mounted.current = true
    let active = true
    setBusy(true)
    setError('')
    setLevers(undefined)
    setStates([])
    setChecked([])
    setPreviews({})
    setAuths([])
    const check = checking(grant)
    setGrant(check)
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
      if (list.status === 'rejected') setGrant(fail(check, list.reason.message))
      else {
        const local = list.value.proposals.filter(s => s.proposal.base.run === run)
        setStates(local)
        await loadGrant(check, local, () => active)
        if (!active) return
        // Who comes to decide on a proposal sees the preview that was made for it.
        const asked = local.find(s => s.proposal.id === sought)
        if (asked?.previews.length) await viewVersion(asked.proposal, asked.previews.at(-1)!)
          .catch((e: Error) => failures.push(e.message))
        if (!active) return
      }
      setError(failures.join(' · '))
      setBusy(false)
    })
    return () => { active = false; mounted.current = false }
  }, [props.run, reload])

  useEffect(() => { grown?.(states, adoptions) }, [states, adoptions])
  // Work that a helper finished adds proposals and runs. What the researcher
  // has checked or looked at stays.
  useEffect(() => {
    if (!fresh) return
    let active = true
    api<{ proposals: ProposalState[] }>('proposals').then(({ proposals }) => {
      if (active) setStates(proposals.filter(s => s.proposal.base.run === props.run))
    }, (e: Error) => { if (active) setError(e.message) })
    return () => { active = false }
  }, [props.run, fresh])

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
        try { await readRefusals() } catch (e) { setError([failure.message, '拦截记录读取失败', (e as Error).message].join(' · ')) }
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
    setError('')
    try { void submit(op) } catch (e) { setError((e as Error).message) }
  }
  // The dialog keeps what was written until the request is on its way.
  function authorize(intent: Intent) {
    if (busy || sending || !choice) return
    void submit({ kind: '授权运行', intent, choice })
    setChoice(undefined)
    setError('')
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
          setChecked([])
          if ('sweep' in op.choice) {
            const s = op.choice.sweep
            await loadGrant(choose(grant, { id: auth.id, sweep: s.id, digest: s.sweep_sha256 }))
          } else setAuths([auth, ...auths])
          break
        }
        case '运行提案':
          ran?.()
          await refresh(op.proposal)
          break
        case '建立扫描': {
          const s = value as Sweep
          validateSweep(s, props.run)
          setChecked([])
          await loadGrant({ phase: 'checking', sweep: s, errors: [] })
          break
        }
        case '执行扫描': {
          ran?.()
          try { setGrant(receive(grant, op.sweep, op.authorization, value as Summary)) }
          catch (e) { setGrant(fail(grant, (e as Error).message)) }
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

  async function loadGrant(check: GrantState, initial?: ProposalState[], active = () => mounted.current) {
    const id = check.target?.sweep ?? check.sweep?.id
    if (!id) return setGrant(unselected)
    // Pin the choice before either GET. No read may choose a different grant.
    setGrant(check)
    setChecked([])
    try {
      let available = sweepGrants(initial ?? states)
      if (initial && check.target && !available.some(g => g.id === check.target?.id)) {
        return setGrant(missing(check))
      }
      const data = await api<SweepState>('sweeps/' + id)
      if (!active()) return
      if (!initial && check.target) {
        // A switch may follow another grant's execution on the same mount.
        const list = await api<{ proposals: ProposalState[] }>('proposals')
        if (!active()) return
        const local = list.proposals.filter(s => s.proposal.base.run === props.run)
        setStates(local)
        available = sweepGrants(local)
      }
      setGrant(verify(check, props.run, data, available))
    } catch (e) {
      if (active()) setGrant(fail(check, (e as Error).message))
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
        {a.runs.map(r => r.result ? <details key={r.request_id}>
          <summary>{r.result.run && '运行 ' + short(r.result.run) + ' · '}{outcome(r.result)}</summary>
          <p>{[r.result.run, r.result.status, r.result.gap, r.result.run_sha256].join(' ')}</p>
        </details> : <p key={r.request_id}>已预留，等待结果</p>)}
      </div>)}
      <button data-testid={'refresh-' + p.id} onClick={() => perform(() => refresh(p))}>刷新提案状态</button>
    </>
  }
  const generated = states.filter(s => s.proposal.generated)
  const alerts = [...grant.errors, error].filter(Boolean)
  return <section className="derive">
    {alerts.length > 0 && <p role="alert" className="warning">{[...new Set(alerts)].join(' · ')}</p>}
    {(busy || sending) && <p role="status">正在处理…</p>}
    <fieldset disabled={busy || sending || !!choice}>
      {pending.map(({ id, operation: op }) => <div key={id} className="warning">
        <p>{op.kind} · 回执未确认 · {id}</p>
        {op.kind === '授权运行'
          ? <button data-testid="retry-authorization" disabled={'sweep' in op.choice && locked(grant)}
              onClick={() => setChoice({ ...op.choice, retry: op.intent })}>重新确认原授权</button>
          : <>
            <small>{retryDetails(op)}</small>
            <button data-testid="retry-write" disabled={op.kind === '执行扫描' ? verified?.target.id !== op.authorization :
              op.kind === '建立扫描' && locked(grant)} onClick={() => execute(op)}>重试原请求</button>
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
        return <article key={p.id} data-testid={'proposal-' + p.id} data-selected={p.id === sought}
          ref={p.id === sought ? reveal : undefined}>
          <label><input type="checkbox" data-testid={'check-' + p.id} checked={checked.includes(p.id)}
            disabled={!!sweeping} onChange={e => setChecked(e.target.checked ? [...checked, p.id] : checked.filter(id => id !== p.id))} />
            <span title={p.scope}>{p.label} · {scopeName(p.scope)}</span></label>
          <p>{p.purpose}</p><blockquote>{p.reason}</blockquote>
          {p.changes.map(c => <p key={c.lever}>{changeText(c)}</p>)}
          {p.code && <p>改过的代码 · {p.code.id} · 预计影响 {p.code.impact.keys.join('、') || '全部'}</p>}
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
          <Raw lines={[p.id + ' · ' + p.scope, p.content_sha256]} />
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
      <button data-testid="sweep-new" disabled={locked(grant) || !levers?.declaration.levers.some(l => l.id === 'restore')}
        onClick={() => execute({ kind: '建立扫描', base: props.run })}>建立扫描</button>
      {target && !verified && <p>待核验授权 · {target.id}</p>}
      {grants.length > 0 && <label>已授权扫描<select disabled={locked(grant)} value={verified?.target.id ?? ''}
        onChange={e => {
          const selected = grants.find(g => g.id === e.target.value)
          if (selected && !locked(grant)) perform(() => loadGrant(choose(grant, selected)))
        }}>
        {!verified && <option value="">选择已有扫描</option>}
        {grants.map(g => <option key={g.id} value={g.id}>{g.sweep} · {g.id}</option>)}
      </select></label>}
      {sweep && <article data-testid={'sweep-' + sweep.id}>
        <label><input type="checkbox" data-testid={'check-' + sweep.id} disabled={!!selected.length || !draft}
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
      </article>}
      {(sweep || target) && <>
        <button data-testid="sweep-refresh" onClick={() => perform(() => loadGrant(checking(grant)))}>刷新摘要</button>
        <button data-testid="sweep-run" disabled={!canExecute(grant) || !!blocked.length ||
          pending.some(({ operation: op }) => op.kind === '执行扫描' && op.sweep.id === sweep?.id)}
          onClick={() => verified && execute({ kind: '执行扫描', sweep: verified.sweep, authorization: verified.target.id })}>
          {sweepComplete ? '扫描已完成' : verified?.completed || summary?.status === 'partial' ? '继续扫描' : '执行扫描'}</button>
      </>}
      <button data-testid="authorize" disabled={!canAuthorize || !levers?.declaration.preview} onClick={ask}>授权运行</button>
      {!canAuthorize && <small>请勾选已通过范围核对的预览提案或一份扫描。</small>}
      {shown && <PreviewPanel preview={shown} />}
      {sweep && (verified || draft || grant.completed !== undefined && !sending) && !summary && <p data-testid="sweep-summary">
        {locked(grant) ? '上次核验' : verified ? '此授权暂无可用摘要' : '尚无摘要'} · 已成功 {grant.completed ?? 0} / {sweep.expected.length}</p>}
      {summary && <SweepSummary data={summary} />}
      <div data-testid="refusals">
        <button onClick={() => perform(readRefusals)}>读取拦截记录</button>
        {refusals.map((r,i) => <p key={i}>{r.at} · {r.proposal} · {scopeName(r.scope)} · {r.requested_by} · {r.reason}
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
      confirm={authorize} busy={busy} />}
  </section>
}
