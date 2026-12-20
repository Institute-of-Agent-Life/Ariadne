import { useEffect, useRef, useState, type Ref } from 'react'
import { api, problems, type Archive, type CommentRecord, type Context, type Distribution,
  type Location, type MapName, type Maps, type Selection, type Tree, type Unit } from '../api'
import { DistributionPanel, RecordPanel, UnitPanel } from './Evidence'
import { Diagram, ResearchTree } from './Maps'
import { canReturn, Card, useDraft } from './Selections'

const names = { tree: '科技树', theory: '理论图', flow: '流程图' }
const objects = { run: '运行', coefficient: '系数', flow_node: '流程节点', theory_node: '理论节点',
  theory_edge: '理论边', unit: '产品月', record: '评论', selection: '选区' }

interface Navigation extends Location {
  previous?: Navigation
}

interface View {
  context?: Context
  location?: Navigation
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
  const [tree, setTree] = useState<Tree>()
  const [archive, setArchive] = useState<Archive>({ selections: [], damaged: [] })
  const [view, setView] = useState<View>({})
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  const sidebar = useRef<HTMLElement>(null)
  const latest = useRef(0)
  const { context: ctx, location, maps, unit, record, distribution } = view
  const map = ctx?.map ?? 'tree'
  const highlight = location?.highlight ?? []
  const eligibleRuns = new Set(tree?.studies?.flatMap(s => s.branches).flatMap(b => b.runs)
    .filter(run => !problems(run.eligibility).length).map(run => run.run_id))
  const eligible = !!ctx && eligibleRuns.has(ctx.run)
  const detail = ctx && ['unit', 'record', 'selection'].includes(ctx.object.kind)

  function updateCard(entry: Selection) {
    setArchive(prev => ({ ...prev, selections: [entry, ...prev.selections.filter(s => s.id !== entry.id)] }))
  }
  const draft = useDraft(ctx, updateCard)

  // A slower response from a previous click must never replace the active run.
  async function navigate(load: () => Promise<View>) {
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
        setError(problem.message)
        setView({})
        if (problem.code === 'ineligible') {
          // The archive may have changed since the tree was opened.
          setTree(undefined)
          await refresh().catch((error: Error) => {
            if (id === latest.current) setError(problem.message + ' · ' + error.message)
          })
        }
      }
    } finally {
      if (id === latest.current) setLoading(false)
    }
  }

  async function refresh() {
    const id = latest.current
    const data = await api<Tree>('tree')
    const cards = await api<Archive>('selections')
    if (id === latest.current) {
      setTree(data)
      setArchive({ selections: cards.selections ?? [], damaged: cards.damaged ?? [] })
    }
    return {}
  }
  function start() { navigate(refresh) }
  useEffect(start, [])

  async function load(context: Context, result?: Navigation): Promise<View> {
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

  function locate(to: MapName, entry?: Selection) {
    navigate(async () => {
      let context = ctx
      if (entry) {
        const id = latest.current
        const fresh = await api<Selection>('selections/' + encodeURIComponent(entry.id))
        if (id !== latest.current) return {}
        if (fresh.status === 'run_missing' || fresh.status === 'run_unverifiable') {
          setTree(undefined)
          await refresh()
          if (id !== latest.current) return {}
        }
        updateCard(fresh)
        if (!canReturn(fresh)) return {}
        context = { ...fresh.context, object: { kind: 'selection', id: fresh.id } }
      }
      if (!context) return {}
      const result = await api<Location>('locate', { context, to })
      const previous = !entry && context.map !== to ? location : undefined
      const next = await load(result.context, { ...result, previous })
      if (entry && result.context.object.kind === 'coefficient') next.returned = entry.id
      return next
    })
  }

  function back() {
    if (detail && map === 'tree') locate('tree')
    else if (location) navigate(() => load(location.back, location.previous))
    else if (ctx) locate('tree')
  }

  function drill(kind: 'record' | 'unit', id: string) {
    if (ctx) navigate(() => load({ ...ctx, object: { kind, id } }))
  }
  function choose(object: Context['object'], anchor: Context['anchor'], accepted = false) {
    if (!ctx) return
    latest.current++
    setLoading(false)
    const context = { ...ctx, object, anchor }
    setView({ context, maps, location: accepted && location
      ? { ...location, context, highlight: [object.id], candidates: [] } : undefined })
  }
  function accept(id: string) {
    if (!ctx || !maps) return
    const kind = map === 'flow' ? 'flow_node' : maps.theory.edges.some(edge => edge.id === id)
      ? 'theory_edge' : 'theory_node'
    choose({ kind, id }, ctx.anchor, true)
  }

  useEffect(() => {
    if (sidebar.current) sidebar.current.scrollTop = 0
  }, [record, unit, distribution, view.returned])

  const returned = archive.selections.find(entry => entry.id === view.returned)
  const card = (entry: Selection) => <Card key={entry.id} entry={entry}
    eligible={eligibleRuns.has(entry.context.run)}
    pending={draft.pending?.context.run === entry.context.run && draft.pending.request_id === entry.request_id}
    returned={entry === returned} open={() => locate('tree', entry)} />
  return <>
    <header ref={glassRef} data-glass data-testid="context-bar">
      <strong>Ariadne</strong>
      <button data-testid="ctx-back" onClick={back}
        disabled={!ctx || (!location && !detail && map === 'tree')}>返回</button>
      <span data-testid="ctx-study">研究 <b>{ctx?.study || '—'}</b></span>
      <span data-testid="ctx-branch">分支 <b>{ctx?.branch || '—'}</b></span>
      <span data-testid="ctx-run" title={ctx?.run}>运行 <b>{ctx?.run.slice(-10) ?? '—'}</b></span>
      <span data-testid="ctx-object" data-selected={!!ctx}>
        {ctx ? objects[ctx.object.kind] + ' · ' + ctx.object.id : '未选择对象'}
      </span>
      <span data-testid="ctx-sample" title={ctx?.sample.join('、')}>样本 <b>{ctx?.sample.length || '—'}</b></span>
      <span data-testid="ctx-time">时间 <b>{ctx?.time ? ctx.time.from + ' 至 ' + ctx.time.to : '—'}</b></span>
    </header>
    <main>
      <div className="canvas">
        <nav>{(Object.keys(names) as MapName[]).map(name =>
          <button key={name} data-testid={'map-switch-' + name} aria-pressed={map === name}
            disabled={!eligible || map === name && !detail} onClick={() => locate(name)}>{names[name]}</button>)}</nav>
        {loading && <p role="status">正在读取…</p>}
        {error && <div className="warning" role="alert">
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
        {tree && map === 'tree' && <ResearchTree tree={tree} context={ctx} highlight={highlight}
          open={context => navigate(() => load(context))} />}
        {ctx && maps && <Diagram maps={maps} context={ctx} highlight={highlight}
          select={(object, term) => choose(object, term ? { term } : null)} />}
      </div>
      {tree && <aside ref={sidebar}>
        {returned && card(returned)}
        {distribution && <DistributionPanel data={distribution} open={id => drill('unit', id)} />}
        {record && <RecordPanel data={record} object={ctx?.object} highlight={highlight}
          add={node => draft.add(node, record.key)} disabled={draft.disabled} />}
        {record && draft.editor}
        {unit && <UnitPanel data={unit} object={ctx?.object} highlight={highlight} open={id => drill('record', id)} />}
        {!record && draft.editor}
        {archive.damaged.map(item => <p className="warning" key={item.name}>{item.name} · {item.reason}</p>)}
        {archive.selections.filter(entry => entry !== returned).map(card)}
      </aside>}
    </main>
  </>
}
