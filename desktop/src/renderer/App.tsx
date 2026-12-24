import type { Adoption, Description, Judgment, ProposalState } from '../branch'
import { BranchDesk } from './BranchDesk'
import { useEffect, useMemo, useRef, useState, type Ref } from 'react'
import { api, reasons, studyKey, type CommentRecord, type Context, type Distribution,
  type Location, type MapName, type Maps, type Selection, type Submission, type Unit } from '../api'
import { Desk } from './desk/Desk'
import { DistributionPanel, RecordPanel, UnitPanel } from './Evidence'
import { Icon, Logo } from './icons'
import { Diagram } from './Maps'
import { Outline, ResearchTree } from './ResearchTree'
import type { StudyId } from '../research'
import { Boundary } from './Boundary'
import { ResearchPage } from './research/ResearchPage'
import type { Page } from './research/pages'
import { useResearch } from './research/useResearch'
import { Waiting } from './research/Waiting'
import { Card, useDraft } from './Selections'
import { runFailure, runUnavailable, useSelectionState, verified } from './selectionState'
import { ran, rooted, type Plans } from './treeGraph'
import { newCamera } from './useField'
import { short } from './words'

const names = { tree: '科技树', theory: '理论图', flow: '流程图' }
const objects = { run: '运行', coefficient: '系数', flow_node: '流程节点', theory_node: '理论节点',
  theory_edge: '理论边', unit: '产品月', record: '评论', selection: '选区' }

interface Frame {
  context: Context
  location?: Location
}

interface View {
  context?: Context
  location?: Location
  history?: Frame[]
  maps?: Maps
  distribution?: Distribution
  unit?: Unit
  record?: CommentRecord
  returned?: string
}

function contextRange(data: Distribution) {
  const times = data.units.map(row => row.time)
  let time: Context['time'] = null
  if (times.length && times.every((t): t is string => t !== null && /^\d{4}-(0[1-9]|1[0-2])$/.test(t))) {
    times.sort()
    time = { from: times[0], to: times[times.length - 1] }
  }
  return {
    sample: data.units.map(row => row.unit),
    time
  }
}

export function App({ glassRef }: { glassRef?: Ref<HTMLElement> }) {
  const { tree, eligible, cards, write, dispatch, refresh, read } = useSelectionState()
  const research = useResearch()
  const whole = useMemo(() => tree && rooted(tree, research.list), [tree, research.list])
  const [page, setPage] = useState<Page>()
  const [judgments, setJudgments] = useState<Record<string, Judgment[]>>({})
  const [view, setView] = useState<View>({})
  const [chosen, setChosen] = useState('')
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  const [desk, setDesk] = useState<'never' | 'open' | 'hidden'>('never')
  const [seed, setSeed] = useState<{ run: string; description: Description }>()
  const [plans, setPlans] = useState<Plans>()
  const [side, setSide] = useState<'shut' | 'side' | 'wide'>('side')
  const [aim, setAim] = useState('')
  const camera = useRef(newCamera())
  const [sought, setSought] = useState<{ proposal: string; at: number }>()
  const [fresh, setFresh] = useState(0)
  const made = useRef({ now: 0, shown: 0 })
  const sidebar = useRef<HTMLElement>(null)
  const latest = useRef(0)
  const { context: ctx, location, maps, unit, record, distribution } = view
  const map = ctx?.map ?? 'tree'
  const highlight = location?.highlight ?? []
  const history = view.history ?? []
  // The tree can revoke evidence before the selection list finishes. Discard
  // the entire evidence view at that point, leaving the draft in useDraft.
  const evidenceRun = history.at(-1)?.context.run ?? (ctx?.object.kind === 'run' ? undefined : ctx?.run)
  if (tree && evidenceRun && !eligible.has(evidenceRun)) setView({})
  const detail = ctx && ['unit', 'record'].includes(ctx.object.kind)
  const direct = detail && !location
  const draft = useDraft(ctx, write, save)

  async function recheck(run: string, reason: string) {
    setError(reason)
    try {
      await refresh(run)
    } catch (error) {
      setError([reason, (error as Error).message].filter(Boolean).join(' · '))
    }
  }

  async function confirmRead(id: string, run: string) {
    try {
      const current = await read(id)
      if (current && runUnavailable(current)) await recheck(run, '')
    } catch (error) {
      await recheck(run, (error as Error).message)
    }
  }

  async function save(request: Submission) {
    const run = request.context.run
    dispatch({ type: 'submit', request })
    let receipt: Selection
    try {
      receipt = await api<Selection>('selections', request)
    } catch (error) {
      const problem = error as Error & { code?: string }
      // A rejection on retry cannot rule out an earlier publication.
      const uncertain = write || !problem.code || problem.code === 'internal'
      dispatch({ type: uncertain ? 'unconfirmed' : 'finish', request })
      if (runFailure(problem) || problem.code === 'conflict') {
        setView(current => current.context?.run === run ? {} : current)
        await recheck(run, problem.message)
      }
      throw error
    }
    dispatch({ type: 'finish', request })
    void confirmRead(receipt.id, run)
  }

  // A slower response from a previous click must never replace the active run.
  async function navigate(load: () => Promise<View>, run = ctx?.run, mode: 'open' | 'selection' | 'back' = 'open') {
    const id = ++latest.current
    setLoading(true)
    setError('')
    try {
      const next = await load()
      if (id === latest.current) {
        setView(next)
        if (next.context?.map === 'tree' && next.context.object.kind === 'coefficient') {
          requestAnimationFrame(() => document.querySelector('[data-testid^="coef-"][data-selected=true]')
            ?.scrollIntoView?.({ block: 'nearest' }))
        }
      }
    } catch (err) {
      if (id === latest.current) {
        const problem = err as Error & { code?: string }
        if (run && (mode === 'selection' || runFailure(problem))) {
          setView({})
          await recheck(run, problem.message)
        } else {
          // A transient read failure must not consume the pending return.
          if (mode !== 'back') setView({})
          setError(problem.message)
        }
      }
    } finally {
      if (id === latest.current) setLoading(false)
    }
  }

  function learn(states: ProposalState[], adoptions: Adoption[], problem?: string, unread?: boolean, stale = false) {
    // Neither archive forgets an entry, so what one reader found is added to
    // what is already known.
    setPlans(old => ({
      states: [...new Map([...old?.states ?? [], ...states].map(s => [s.proposal.id, s])).values()],
      adoptions: [...new Map([...old?.adoptions ?? [], ...adoptions].map(a => [a.id, a])).values()],
      error: problem ?? old?.error, unread: unread ?? old?.unread, stale: problem === undefined ? old?.stale : stale
    }))
  }
  async function readPlans() {
    const [list, kept] = await Promise.allSettled([
      api<{ proposals: ProposalState[] }>('proposals'), api<{ adoptions: Adoption[] }>('adoptions')])
    learn(list.status === 'fulfilled' ? list.value.proposals ?? [] : [], kept.status === 'fulfilled' ? kept.value.adoptions ?? [] : [],
      [list, kept].some(r => r.status === 'rejected') ? ['提案或采纳记录没有读到，图上可能缺少它们', ...reasons([list, kept])].join(' · ') : '', kept.status === 'rejected')
  }
  // Reads the tree again without leaving what is open.
  async function regrow() {
    try {
      await refresh().then(() => Promise.all([readPlans(), research.read()]))
    } catch (error) {
      learn([], [], '科技树没有更新 · ' + (error as Error).message, undefined, true)
    }
  }

  function start() {
    navigate(async () => {
      const grown = refresh()
      if (!plans) void readPlans()
      await grown
      void research.read()
      if (plans) void readPlans()
      return { history }
    }, ctx?.run, history.length ? 'back' : 'open')
  }
  useEffect(start, [])

  async function load(context: Context, result?: Location): Promise<View> {
    const base = { context, location: result }
    const path = 'runs/' + encodeURIComponent(context.run) + '/'
    const { kind, id } = context.object
    const sameRun = ctx?.run === context.run
    if (context.map !== 'tree') {
      return { ...base, maps: sameRun && maps ? maps : await api<Maps>(path + 'maps') }
    }
    if (kind === 'coefficient') {
      const data = await api<Distribution>(path + 'coefficient')
      return { ...base, distribution: data,
        context: result || context.sample.length ? context : { ...context, ...contextRange(data) } }
    }
    if (kind === 'unit') return { ...base, unit: await api<Unit>(path + 'units/' + encodeURIComponent(id)) }
    if (kind === 'record') {
      const data = await api<CommentRecord>(path + 'records/' + encodeURIComponent(id))
      // Keep the declared siblings even if the record itself could not be resolved.
      const member = sameRun && unit?.members?.some(item => item.key === id)
      return { ...base, record: data, unit: member ? unit : undefined }
    }
    return base
  }

  function locate(to: MapName, entry?: Selection, from = ctx) {
    if (entry && cards.get(entry.id)?.phase !== 'verified') return
    navigate(async () => {
      const id = latest.current
      let context = from
      if (entry) {
        const fresh = await read(entry.id)
        if (!fresh || id !== latest.current) return {}
        if (!verified(fresh)) {
          if (runUnavailable(fresh)) await recheck(fresh.context.run, '')
          return {}
        }
        context = { ...fresh.context, object: { kind: 'selection', id: fresh.id } }
      }
      if (!context) return {}
      const result = await api<Location>('locate', { context, to })
      if (id !== latest.current) return {}
      const blocked = result.missing.some(item => item.relation === 'path_up') ||
        (context.object.kind === 'selection' && (result.context.object.kind === 'run' || result.missing.length > 0))
      if (blocked) void recheck(context.run, '')
      const next = await load(result.context, result)
      if (!entry && from && from.map !== to) next.history = [...history, { context: from, location: from === ctx ? location : undefined }]
      if (entry && !blocked && result.context.object.kind === 'coefficient') next.returned = entry.id
      return next
    }, entry?.context.run ?? from?.run, entry ? 'selection' : 'open')
  }

  function back() {
    const frame = history.at(-1)
    if (frame) {
      navigate(async () => ({
        ...await load(frame.context, frame.location), history: history.slice(0, -1)
      }), frame.context.run, 'back')
    } else if (direct) locate('tree')
  }

  function open(context: Context) {
    setPage(undefined)
    setSide(old => old === 'shut' ? 'side' : old)
    setAim('')
    navigate(() => load(context), context.run)
  }
  // One study is worked on at a time. Whatever is open belongs to it, and what
  // was still being read was asked for before this choice.
  function enter(next: string) {
    latest.current++
    setLoading(false)
    setChosen(next)
    if (ctx && next !== key) setView({})
  }
  // The panel at the side works on the open run, so open it before pointing there.
  function point(context: Context, target: string) {
    if (ctx?.run === context.run) setSide(old => old === 'shut' ? 'side' : old)
    else open(context)
    if (target.includes('fieldset')) setSide('wide')
    setAim(target)
  }
  useEffect(() => {
    const target = aim && sidebar.current?.querySelector(aim)
    if (!target) return
    target.scrollIntoView?.({ block: 'start' })
    setAim('')
  })

  function drill(kind: 'record' | 'unit', id: string) {
    if (ctx) navigate(() => load({ ...ctx, object: { kind, id } }))
  }
  function choose(object: Context['object'], anchor: Context['anchor'], accepted = false) {
    if (!ctx) return
    latest.current++
    setLoading(false)
    const context = { ...ctx, object, anchor }
    setView({ context, maps, history, location: accepted && location
      ? { ...location, context, highlight: [object.id], candidates: [] } : undefined })
  }
  function accept(id: string) {
    if (!ctx || !maps) return
    const kind = map === 'flow' ? 'flow_node' : maps.theory.edges.some(edge => edge.id === id)
      ? 'theory_edge' : 'theory_node'
    choose({ kind, id }, ctx.anchor, true)
  }

  // What a helper made meanwhile is on the map when the researcher comes back.
  function leaveDesk() {
    setDesk('hidden')
    if (made.current.now === made.current.shown) return
    made.current.shown = made.current.now
    setFresh(n => n + 1)
    void regrow()
  }

  // The desk leads back to the tree: to a run, perhaps with a correction to
  // propose or a proposal to decide on.
  function lead(run: string, to?: Description | string) {
    for (const study of tree?.studies ?? []) {
      const branch = study.branches.find(b => b.runs.some(r => r.run_id === run))
      if (!branch) continue
      if (typeof to === 'string') setSought({ proposal: to, at: Date.now() })
      else if (to) setSeed({ run, description: to })
      leaveDesk()
      setPage(undefined)
      setSide(old => old === 'shut' ? 'side' : old)
      return void navigate(() => load({ study: study.id, branch: branch.id, run, map: 'tree', object: { kind: 'run', id: run },
        anchor: null, sample: [], time: null }), run)
    }
    leaveDesk()
    setError('科技树里没有这个运行 · ' + run)
  }

  // A run is in one study only, so an open run says which one this is.
  const home = (run: string) => whole?.studies.find(s => s.branches.some(b => b.runs.some(r => r.run_id === run)))
  const study = ctx ? home(ctx.run) : whole?.studies.find(s => studyKey(s) === chosen) ??
    (whole?.studies.length === 1 ? whole.studies[0] : undefined)
  const key = study && studyKey(study)
  // The study that a page is about to begin has no name yet, and is not the last one.
  const named = page?.kind === 'begin' && !page.study ? undefined : study
  if (ctx && key && key !== chosen) setChosen(key)
  const planned = plans?.states.find(s => s.proposal.id === ctx?.branch)?.proposal.label
  function turn(name: MapName) {
    const stood = page
    setPage(undefined)
    if (desk === 'open') leaveDesk()
    if (name !== map || desk !== 'open' && !stood) locate(name)
  }

  // A page is about one study, so nothing of another one stays open beside it.
  function turnTo(next: Page) {
    if (next.kind !== 'begin') enter(studyKey(next.study))
    setPage(next)
  }
  function begun(study: StudyId) {
    camera.current = { ...newCamera(), cells: camera.current.cells } // the tree turns to it
    enter(studyKey(study))
    setPage(undefined)
  }

  useEffect(() => {
    if (sidebar.current) sidebar.current.scrollTop = 0
  }, [record, unit, distribution, view.returned])

  // Nothing to show at the side until a run is open or something was kept.
  const bare = !ctx && !cards.size && draft.idle
  const renderCard = (id: string) => <Card key={id} card={cards.get(id)!}
    onJudgments={versions => setJudgments(old => ({ ...old, [id]: versions }))}
    returned={id === view.returned} open={entry => locate('tree', entry)} />
  return <>
    <header ref={glassRef} data-glass data-testid="context-bar">
      <div className="bar">
        <span className="brand"><Logo /><strong>Ariadne</strong></span>
        <span className="project">{named
          ? <><b title={named.question}>{named.question}</b><span className="chip">{named.synthetic ? '合成样例' : '真实研究'}</span></>
          : !!whole?.studies.length && <b>{whole.studies.length} 个研究</b>}</span>
        <nav>
          {(Object.keys(names) as MapName[]).map(name => {
            const known = !!ctx && eligible.has(ctx.run)
            return <button key={name} data-testid={'map-switch-' + name} aria-pressed={map === name && desk !== 'open' && !page}
              title={known || name === map ? undefined : '先在科技树里打开一个合格的运行'}
              disabled={desk === 'open' ? !known && map !== name : name === 'tree' && page ? false : !known || map === name && !page && (!direct || history.length > 0)}
              onClick={() => turn(name)}><Icon name={name} />{names[name]}</button>
          })}
          <button data-testid="lib-switch" aria-pressed={page?.kind === 'library' && desk !== 'open'} disabled={!study || !named} title={study ? undefined : '先在科技树里选一个研究'}
            onClick={() => { if (desk === 'open') leaveDesk(); if (study) turnTo({ kind: 'library', study: { id: study.id, synthetic: study.synthetic } }) }}><Icon name="book" />文献</button>
          <button data-testid="desk-switch" aria-pressed={desk === 'open'}
            onClick={() => desk === 'open' ? leaveDesk() : setDesk('open')}>
            <Icon name={desk === 'open' ? 'undo' : 'desk'} />{desk === 'open' ? '回到研究图' : '工作'}</button>
        </nav>
      </div>
      <div className="place">
        <button data-testid="ctx-back" onClick={back} disabled={!history.length && !direct}><Icon name="undo" />返回</button>
        <span data-testid="ctx-study">研究 <b>{ctx?.study || named?.id || '—'}</b></span>
        <span data-testid="ctx-branch" title={ctx?.branch}>分支 <b>{(planned ?? ctx?.branch) || '—'}</b></span>
        <span data-testid="ctx-run" title={ctx?.run}>运行 <b>{ctx ? short(ctx.run) : '—'}</b></span>
        <span data-testid="ctx-object" data-selected={!!ctx} title={ctx?.object.id}>
          {ctx ? objects[ctx.object.kind] + ' · ' + (ctx.object.kind === 'run' ? short(ctx.object.id) : ctx.object.id) : '未选择对象'}
        </span>
        <span data-testid="ctx-sample" title={ctx?.sample.join('、')}>样本 <b>{ctx?.sample.length || '—'}</b></span>
        <span data-testid="ctx-time">时间 <b>{ctx?.time ? ctx.time.from + ' 至 ' + ctx.time.to : '—'}</b></span>
      </div>
    </header>
    {desk !== 'never' && <Desk hidden={desk !== 'open'} lead={lead} onMade={n => { made.current.now = n }} place={{ study: study?.id ?? '', synthetic: study?.synthetic, question: study?.question, studies: whole?.studies, studyOf: home,
      run: study && ctx?.run || '', selections: [...cards.values()].flatMap(c => c.phase === 'verified' && study && c.entry.context.run === ctx?.run
        ? [{ id: c.entry.id, note: c.entry.note, units: [...new Set(c.entry.items.map(i => i.unit))] }] : []) }} />}
    <main hidden={desk === 'open'}>
      <div className="canvas stage">
        {loading && !tree && <Outline />}
        {loading && <p role="status" className="busy" data-first={!tree}>正在读取…</p>}
        {error && <div className="warning" role="alert" data-first={!tree}>
          {tree ? '读取失败' : '无法读取核心数据'} · {error}
          <button onClick={start}>重新连接</button>
        </div>}
        {!!location?.missing?.length && <section className="warning" data-testid="panel-missing">
          <h2>缺少对应关系</h2>
          {location.missing.map((item, i) => <p key={i} data-testid="missing-item">
            {item.relation} · {item.detail} {item.actions?.join('、')}</p>)}
        </section>}
        {!!location?.candidates?.length && <section data-testid="candidates">
          <h2>请选择对应对象</h2>
          {location.candidates.map(item => <button key={item.id} data-testid={'candidate-' + item.id}
            onClick={() => accept(item.id)}>{item.label} · {item.relation}</button>)}
        </section>}
        {whole && <Waiting read={research.read} />}
        {page && <Boundary key={JSON.stringify(page)} leave={() => setPage(undefined)}><ResearchPage page={page} research={research} turn={setPage} begun={begun}
          runs={ran(page.study && whole?.studies.find(s => studyKey(s) === studyKey(page.study!)), plans?.stale)} /></Boundary>}
        {whole && !page && map === 'tree' && <Boundary><ResearchTree tree={whole} research={research} page={turnTo} begun={begun} plans={plans} study={key} enter={enter} context={ctx} highlight={highlight} camera={camera}
          reread={() => void regrow()} open={open} go={(to, from) => locate(to, undefined, from)} aside={point} desk={() => setDesk('open')} /></Boundary>}
        {ctx && maps && !page && <Diagram maps={maps} context={ctx} highlight={highlight}
          select={(object, term) => choose(object, term ? { term } : null)} />}
      </div>
      {tree && !bare && !page && side === 'shut' && <button className="unfold" onClick={() => setSide('side')}><Icon name="side" />证据与派生</button>}
      {tree && <aside ref={sidebar} hidden={bare || !!page || side === 'shut'} data-wide={side === 'wide'}>
        <div className="tools">
          <button aria-pressed={side === 'wide'} onClick={() => setSide(side === 'wide' ? 'side' : 'wide')}><Icon name="wide" />加宽</button>
          <button onClick={() => setSide('shut')}><Icon name="close" />收起</button>
        </div>
        {view.returned && cards.has(view.returned) && renderCard(view.returned)}
        {distribution && <DistributionPanel data={distribution} open={id => drill('unit', id)} />}
        {record && <RecordPanel data={record} object={ctx?.object} highlight={highlight}
          add={node => draft.add(node, record.key)} disabled={draft.disabled} />}
        {record && draft.editor}
        {unit && <UnitPanel data={unit} object={ctx?.object} highlight={highlight} open={id => drill('record', id)} />}
        {!record && draft.editor}
        {[...cards.keys()].filter(id => id !== view.returned).map(renderCard)}
        {ctx && eligible.has(ctx.run) && <BranchDesk sought={sought?.proposal} fresh={fresh} key={ctx.run + (sought?.at ?? '') + (seed?.run === ctx.run ? JSON.stringify(seed.description) : '')}
          run={ctx.run} seed={seed?.run === ctx.run ? seed.description : undefined}
          selections={[...cards.values()].flatMap(c => c.phase === 'verified' ? [c.entry] : [])}
          judgments={Object.values(judgments).flat()} grown={learn} ran={() => void regrow()} />}
      </aside>}
    </main>
  </>
}
