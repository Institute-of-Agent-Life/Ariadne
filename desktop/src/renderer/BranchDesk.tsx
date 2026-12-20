import { BoundsPanel } from './BoundsPanel'
import { ContrastPanel } from './ContrastPanel'
import { useEffect, useRef, useState } from 'react'
import { api } from '../api'
import type { Adoption, Authorization, LeverState, ProposalState, SweepState, Description, Intent, Preview, Proposal, ProposalInput,
  Refusal, Result, Summary, Sweep } from '../branch'
import { changeText, ProposalForm, type ProposalProps } from './ProposalForm'
import { AdoptionChecks, PreviewPanel, SweepSummary } from './BranchEvidence'
import { useBranchWrites } from './branchRequests'

type Choice = { sweep: Sweep } | { proposals: { proposal: Proposal; preview: Preview }[] }
function Confirmation({ choice, cancel, confirm, busy }: {
  choice: Choice; cancel: () => void; confirm: (intent: Intent) => void; busy: boolean
}) {
  const [note, setNote] = useState('')
  const dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => { dialog.current?.showModal?.() }, [])
  const sweep = 'sweep' in choice ? choice.sweep : undefined
  const entries = 'sweep' in choice ? choice.sweep.entries : choice.proposals.map(({ proposal: p, preview }) => ({
    key: p.label, proposal: p.id, content_sha256: p.content_sha256, version: preview.version
  }))
  function accept() {
    if ('sweep' in choice) {
      confirm({ note, sweep: { id: choice.sweep.id, digest: choice.sweep.sweep_sha256 } })
    } else {
      confirm({ note, proposals: choice.proposals.map(({ proposal: p, preview }) =>
        ({ id: p.id, digest: p.content_sha256, base: p.base.run_sha256, version: preview.version })) })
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
    <label>授权备注<textarea value={note} onChange={e => setNote(e.target.value)} /></label>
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
  const { post, confirmIntent } = useBranchWrites()
  const [description, edit] = useState<Description>({ label: '', purpose: '', created_by: '', reason: '' })
  const [checked, setChecked] = useState<string[]>([])
  const [previews, setPreviews] = useState<Record<string, Preview>>({})
  const [shown, show] = useState<Preview>()
  const [choice, setChoice] = useState<Choice>()
  const [auths, setAuths] = useState<Authorization[]>([])
  const [results, setResults] = useState<Record<string, Result>>({})
  const [refusals, setRefusals] = useState<Refusal[]>([])
  const [sweep, setSweep] = useState<Sweep>()
  const [summary, setSummary] = useState<Summary>()
  const [adoptions, setAdoptions] = useState<Adoption[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const selected = proposals.filter(p => checked.includes(p.id))
  const sweeping = sweep && checked.includes(sweep.id)
  const sweepAuth = sweep && auths.find(a => a.items.length === 1 && a.items.some(i =>
    'sweep' in i && i.sweep === sweep.id && i.sweep_sha256 === sweep.sweep_sha256))
  const ready = (id: string) => authorizable(previews[id]?.status, !!previews[id]?.in_scope)
  const blocked = sweep?.entries.filter(e => previews[e.proposal] && !ready(e.proposal)) ?? []
  const canAuthorize = sweeping ? !blocked.length : selected.length > 0 && selected.every(p => ready(p.id))

  useEffect(() => {
    let active = true
    setBusy(true)
    setError('')
    setLevers(undefined)
    setStates([])
    setChecked([])
    setPreviews({})
    setAuths([])
    setResults({})
    show(undefined)
    const run = props.run
    Promise.allSettled([
      api<LeverState>('runs/' + encodeURIComponent(run) + '/levers'),
      api<{ proposals: ProposalState[] }>('proposals')
    ]).then(([base, list]) => {
      if (!active) return
      const failures = []
      if (base.status === 'rejected') failures.push(base.reason.message)
      else if (base.value.base.run !== run) failures.push('杠杆基准不符')
      else setLevers(base.value)
      if (list.status === 'rejected') failures.push(list.reason.message)
      else setStates(list.value.proposals.filter(s => s.proposal.base.run === run))
      setError(failures.join(' · '))
      setBusy(false)
    })
    return () => { active = false }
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
  function create(input: ProposalInput) {
    perform(async () => {
      const p = await post<Proposal>('proposals', input)
      if (p.base.run !== props.run || p.generated || p.scope !== input.scope) throw Error('提案与基准或范围不符')
      setStates(old => old.some(s => s.proposal.id === p.id) ? old : [...old, { proposal: p, previews: [], authorizations: [] }])
      if (input.scope === 'cell') setChecked([])
    })
  }
  function preview(p: Proposal) {
    perform(async () => {
      const v = await post<Preview>('proposals/' + p.id + '/previews')
      if (v.proposal !== p.id || v.content_sha256 !== p.content_sha256) throw Error('预览与提案不符')
      setStates(old => old.map(s => s.proposal.id === p.id ? { ...s, previews: [...new Set([...s.previews, v.version])] } : s))
      setPreviews({ ...previews, [p.id]: v })
      show(v)
    })
  }
  function ask() {
    if (!canAuthorize) return
    setChoice(sweep && sweeping ? { sweep } :
      { proposals: selected.map(p => ({ proposal: p, preview: previews[p.id] })) })
  }
  function confirm(intent: Intent) {
    perform(async () => {
      setChoice(undefined)
      const auth = await confirmIntent(intent)
      const matches = 'sweep' in intent ? auth.items.length === 1 && auth.items.every(i =>
        'sweep' in i && i.sweep === intent.sweep.id && i.sweep_sha256 === intent.sweep.digest)
        : auth.items.length === intent.proposals.length && intent.proposals.every(p => auth.items.some(i =>
          'proposal' in i && i.proposal === p.id && i.version === p.version &&
          i.content_sha256 === p.digest && i.base_run_sha256 === p.base))
      if (!matches || auth.limit !== 1) throw Error('授权回执与确认范围不符')
      setAuths([auth, ...auths])
      setChecked([])
    })
  }
  function readSummary(s: Sweep) {
    return api<SweepState>('sweeps/' + s.id).then(data => {
      if (data.sweep.id !== s.id || data.sweep.sweep_sha256 !== s.sweep_sha256) throw Error('扫描绑定不符')
      if (data.summary) displaySummary(s, data.summary)
      else setSummary(undefined)
    })
  }
  function displaySummary(s: Sweep, data: Summary) {
    if (data.sweep !== s.id || data.sweep_sha256 !== s.sweep_sha256) throw Error('摘要与扫描不符')
    setSummary(data)
  }
  function newSweep() {
    perform(async () => {
      const s = await post<Sweep>('sweeps', { base: props.run, lever: 'restore', each: 'unit' })
      if (s.base.run !== props.run || s.lever !== 'restore' || !s.expected.length ||
        s.entries.length !== s.expected.length || new Set(s.expected).size !== s.expected.length ||
        s.entries.some((e,i) => e.key !== s.expected[i])) throw Error('扫描基准或键不符')
      setSweep(s)
      setSummary(undefined)
      setChecked([])
      await readSummary(s)
    })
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
  return <section className="derive">
    {error && <p role="alert" className="warning">{error}</p>}
    {busy && <p role="status">正在处理…</p>}
    <fieldset disabled={busy || !!choice}>
      <button data-testid="branch-reload" onClick={() => setReload(n => n + 1)}>重读杠杆与提案</button>
      <ProposalForm {...props} levers={levers} description={description} edit={edit} checked={selected} create={create} />
      {states.map(state => {
        const { proposal: p, previews: versions, authorizations } = state
        if (p.generated) return null
        const v = previews[p.id]
        const version = v?.version ?? versions.at(-1)
        const auth = authorizations.find(a => a.version === version && a.used < a.limit && !a.sweep) ??
          auths.find(a => !authorizations.some(known => known.id === a.id) &&
            a.items.some(i => 'proposal' in i && i.proposal === p.id && i.version === version))
        const past = authorizations.flatMap(a => a.runs.flatMap(r => r.result ? [r.result] : []))
        const result = results[p.id] ?? (past.length === 1 ? past[0] : undefined)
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
          <button data-testid={'preview-' + p.id} onClick={() => preview(p)}>生成预览</button>
          {v && <button onClick={() => show(v)}>查看预览</button>}
          <button data-testid={'run-' + p.id} onClick={() => perform(async () => {
            const r = await post<Result>('proposals/' + p.id + '/runs', { authorization: auth?.id ?? '' })
            setResults({ ...results, [p.id]: r })
            await refresh(p)
          })}>运行</button>
          {result && <p>{result.status} · {result.run} · {result.gap}</p>}
          <button data-testid={'adopt-' + p.id} disabled={result?.status !== 'succeeded' || !description.created_by.trim()}
            onClick={() => perform(async () => {
              const a = await post<Adoption>('adoptions', { proposal: p.id, run: result.run, by: description.created_by })
              if (a.run !== result.run || a.run_sha256 !== result.run_sha256 || a.proposal !== p.id) throw Error('采纳回执与运行不符')
              setAdoptions([a, ...adoptions])
            })}>采纳</button>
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
      <button data-testid="sweep-new" disabled={!levers?.declaration.levers.some(l => l.id === 'restore')} onClick={newSweep}>建立扫描</button>
      {sweep && <article data-testid={'sweep-' + sweep.id}>
        <label><input type="checkbox" data-testid={'check-' + sweep.id} disabled={!!selected.length}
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
        <button data-testid="sweep-refresh" onClick={() => perform(() => readSummary(sweep))}>刷新摘要</button>
        <button data-testid="sweep-run" disabled={!sweepAuth || !!blocked.length || summary?.status === 'complete'}
          onClick={() => sweepAuth && perform(async () => displaySummary(sweep,
            await post<Summary>('sweeps/' + sweep.id + '/runs', { authorization: sweepAuth.id })))}>执行扫描</button>
      </article>}
      <button data-testid="authorize" disabled={!canAuthorize || !levers?.declaration.preview} onClick={ask}>授权运行</button>
      {!canAuthorize && <small>请勾选已通过范围核对的预览提案或一份扫描。</small>}
      {shown && <PreviewPanel preview={shown} />}
      {sweep && !summary && !error && <p data-testid="sweep-summary">尚无摘要 · 0 / {sweep.expected.length}</p>}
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
    {choice && <Confirmation choice={choice} cancel={() => setChoice(undefined)} confirm={confirm} busy={busy} />}
  </section>
}
