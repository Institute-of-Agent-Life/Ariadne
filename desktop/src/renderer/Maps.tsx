import { problems, type Conflicts, type Context, type Edge, type FlowNode, type Maps,
  type Run, type TheoryNode, type Tree } from '../api'
import { StopPanel } from './Evidence'

function Differences({ list }: { list: Conflicts }) {
  return list?.map(entry => <p className="warning" key={entry.field}>
    {entry.field} 声明不一致 · {entry.runs.join('、')}</p>)
}

export function ResearchTree({ tree, context, highlight, open }: {
  tree: Tree; context?: Context; highlight: string[]; open: (ctx: Context) => void
}) {
  function row(run: Run, study = '', branch = '') {
    const { run_id: id, coefficient: coef } = run
    const errors = problems(run.eligibility)
    const active = context?.run === id
    const base: Context = {
      study, branch, run: id, map: 'tree', object: { kind: 'run', id },
      anchor: null, sample: [], time: null
    }
    return <article key={id} data-testid={'tree-run-' + id}
      data-selected={active && context.object.kind === 'run'}
      data-highlighted={active && context.object.kind === 'run' && highlight.includes(id)}>
      <button className="run" onClick={() => open(base)}>{id} · {run.eligibility.run.status}</button>
      {errors.length > 0 || !coef
        ? <p className="warning" data-testid={'run-problem-' + id}>{errors.join(' · ') || '无可用系数'}</p>
        : <button className="coefficient" data-testid={'coef-' + id}
          data-selected={active && context.object.kind === 'coefficient' && context.object.id === coef.term}
          data-highlighted={active && context.object.kind === 'coefficient' && highlight.includes(coef.term)}
          onClick={() => open({ ...base, object: { kind: 'coefficient', id: coef.term }, anchor: { term: coef.term } })}>
          <span>{coef.label} ({coef.term})</span><b>{coef.estimate ?? '未知'}</b>
          <small>标准误 {coef.se ?? '未知'} · N {coef.n ?? '未知'}</small>
        </button>}
      {!!run.comparable_runs?.length && <small>可比运行　{run.comparable_runs.join('、')}</small>}
    </article>
  }
  if (!tree.studies?.length && !tree.unassigned?.length) return <p className="empty">没有可追溯的运行</p>
  return <>
    {tree.studies?.map(study => <section key={study.id + '/' + study.synthetic}>
      <small>{study.synthetic ? '合成样例' : '真实研究'}　{study.id}</small>
      <h2>{study.question}</h2>
      <Differences list={study.conflicts} />
      {study.branches.map(branch => <div className="branch" key={branch.id}>
        <h3>{branch.label} <small>{branch.parent && branch.parent + ' → '}{branch.id}</small></h3>
        <p>{branch.purpose}</p>
        <Differences list={branch.conflicts} />
        {branch.runs.map(run => row(run, study.id, branch.id))}
      </div>)}
    </section>)}
    {!!tree.unassigned?.length && <section><h2>未归类</h2>{tree.unassigned.map(run => row(run))}</section>}
  </>
}

type Point = { x: number; y: number }
const kinds: Record<string, string> = {
  construct: '构念', control: '控制', mediator: '中介', moderator: '调节变量', effect: '效应',
  moderation: '调节', mediation: '中介', source: '来源', cleaning: '清洗', aggregate: '汇总',
  sample: '入样', estimate: '估计', input: '输入', transform: '变换'
}

// Rank by declared edges. Moderation arrows terminate at the target edge's midpoint.
function layout(nodes: TheoryNode[], edges: Edge[]) {
  const moderators = new Set(edges.filter(e => e.kind === 'moderation').map(e => e.from))
  const points = new Map<string, Point>()
  const remaining = new Set(nodes.map(n => n.id).filter(id => !moderators.has(id)))
  const rows: string[][] = []
  while (remaining.size) {
    const ready = [...remaining].filter(id => !edges.some(e => e.to === id && remaining.has(e.from)))
    const row = ready.length ? ready : [...remaining]
    rows.push(row)
    row.forEach(id => remaining.delete(id))
  }
  const width = 258 * Math.max(2, ...rows.map(row => row.length)) + (moderators.size ? 230 : 0)
  rows.forEach((row, i) => row.forEach((id, j) => points.set(id, {
    x: (width - (moderators.size ? 230 : 0)) * (j + .5) / row.length, y: 60 + i * 150
  })))
  Array.from(moderators).forEach((id, i) => points.set(id, { x: width - 116, y: 135 + 150 * i }))
  const centers = new Map<string, Point>()
  for (const edge of edges.filter(e => e.kind !== 'moderation')) {
    const a = points.get(edge.from), b = points.get(edge.to)
    if (a && b) centers.set(edge.id, { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 })
  }
  return { width, height: Math.max(rows.length * 150, moderators.size * 150 + 54), points, centers }
}

function subtitle(node: TheoryNode | FlowNode) {
  if (!('available' in node)) return kinds[node.kind]
  const counts = node.before != null || node.after != null ? ' · ' + (node.before ?? '未知') + ' → ' + (node.after ?? '未知') : ''
  return kinds[node.kind] + counts + (node.available ? '' : ' · 追溯停止')
}

export function Diagram({ maps, context, highlight, select }: {
  maps: Maps; context: Context; highlight: string[]; select: (obj: Context['object'], term?: string) => void
}) {
  const theory = context.map === 'theory'
  const { nodes, edges } = theory ? maps.theory : maps.flow
  const { width, height, points, centers } = layout(nodes, edges)
  const chosen = theory ? null : maps.flow.nodes.find(node => node.id === context.object.id)
  function action(kind: Context['object']['kind'], id: string, term?: string) {
    const activate = () => select({ kind, id }, term)
    return {
      role: 'button', tabIndex: 0, 'data-testid': kind.replace('_', '-') + '-' + id,
      'data-highlighted': highlight.includes(id),
      'data-selected': context.object.kind === kind && context.object.id === id,
      onClick: activate,
      onKeyDown: (event: React.KeyboardEvent) => { if (event.key === 'Enter' || event.key === ' ') activate() }
    }
  }
  return <section>
    <h2>{theory ? '理论图' : '流程图'}</h2>
    <svg viewBox={'0 0 ' + width + ' ' + height} className="diagram" style={{ minWidth: width * .78 }}>
      <defs><marker id="arrow" orient="auto" markerWidth="7" markerHeight="7" refX="7" refY="3">
        <path d="M0,0 L7,3 L0,6 Z" fill="context-stroke" />
      </marker></defs>
      {edges.map(edge => {
        const a = points.get(edge.from)
        const target = edge.kind === 'moderation' ? centers.get(edge.to) : points.get(edge.to)
        if (!a || !target) return null
        const dx = a.x - target.x, dy = a.y - target.y
        const inset = edge.kind === 'moderation' ? 0 : 1 / Math.max(Math.abs(dx) / 112, Math.abs(dy) / 38, 1)
        const b = { x: target.x + dx * inset, y: target.y + dy * inset }
        const line = { x1: a.x, y1: a.y, x2: b.x, y2: b.y }
        return <g key={edge.id} {...theory && action('theory_edge', edge.id, edge.term)}>
          <line {...line} className="link" markerEnd="url(#arrow)" />
          {theory && <>
            <line {...line} stroke="transparent" strokeWidth="20" />
            <text x={(a.x + target.x) / 2} y={(a.y + target.y) / 2 - 6}>
              {kinds[edge.kind!]} {edge.term}
            </text>
          </>}
        </g>
      })}
      {nodes.map(node => {
        const { x, y } = points.get(node.id)!
        return <g key={node.id} {...action(theory ? 'theory_node' : 'flow_node', node.id)}>
          <title>{node.label}</title>
          <rect x={x - 112} y={y - 38} width="224" height="76" rx="13" />
          <text x={x} y={y - 8}>{node.label.length > 14 ? node.label.slice(0, 13) + '…' : node.label}</text>
          <text x={x} y={y + 17} className="subtitle">{subtitle(node)}</text>
        </g>
      })}
    </svg>
    {chosen && <div>
      <h3>{chosen.label}</h3>
      <p>{chosen.detail ?? chosen.terms?.join(' · ') ?? chosen.file ?? chosen.level} {chosen.key}</p>
      <StopPanel stop={chosen.stop} />
    </div>}
  </section>
}
