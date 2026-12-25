import { useEffect, useRef, useState } from 'react'
import type { Context, Edge, FlowNode, Maps, TheoryNode } from '../api'
import { StopPanel } from './Evidence'
import { word } from './words'

type Point = { x: number; y: number }
const kinds: Record<string, string> = {
  construct: '构念', control: '控制', mediator: '中介', moderator: '调节变量', effect: '效应',
  moderation: '调节', mediation: '中介', source: '来源', cleaning: '清洗', aggregate: '汇总',
  sample: '入样', estimate: '估计', input: '输入', transform: '变换'
}
const relations: Record<string, string> = {
  measured_by: '测量', cleaned_by: '清洗', transformed_by: '变换', estimated_by: '估计'
}
const card = { w: 194, h: 72 }

// Rank by declared edges, each node as close as possible to what it feeds. An
// edge that skips ranks gets a lane of its own, so no card covers it.
// Moderation arrows terminate at the target edge's midpoint, and a moderator
// sits beside that point, outside the ranks.
function layout(nodes: TheoryNode[], edges: Edge[], down: boolean, gap: number) {
  const moderations = edges.filter(e => e.kind === 'moderation'), paths = edges.filter(e => e.kind !== 'moderation')
  const moderators = [...new Set(moderations.map(e => e.from))]
  const remaining = new Set(nodes.map(n => n.id).filter(id => !moderators.includes(id)))
  const ranks: string[][] = []
  while (remaining.size) {
    const ready = [...remaining].filter(id => !paths.some(e => e.from === id && remaining.has(e.to)))
    const rank = ready.length ? ready : [...remaining]
    ranks.unshift(rank)
    rank.forEach(id => remaining.delete(id))
  }
  const rankOf = (id: string) => ranks.findIndex(rank => rank.includes(id))
  const lanes = new Map(paths.map(edge => {
    const from = rankOf(edge.from), to = rankOf(edge.to)
    return [edge.id, Array.from({ length: Math.max(0, to - from - 1) }, (_, i) => {
      const lane = JSON.stringify([edge.id, from + i + 1])
      ranks[from + i + 1].push(lane)
      return lane
    })]
  }))

  const along = down ? card.h + 50 : card.w + gap
  const across = down ? card.w + 24 : card.h + 42
  const widest = Math.max(1, ...ranks.map(r => r.length))
  const lead = moderators.length && !down ? 120 : 0
  const spots = new Map<string, Point>()
  ranks.forEach((rank, i) => rank.forEach((id, j) => spots.set(id, down
    ? { x: 16 + (j + (widest - rank.length) / 2) * across + card.w / 2, y: 16 + i * along + card.h / 2 }
    : { x: 16 + i * along + card.w / 2, y: 16 + lead + j * across + card.h / 2 })))
  const ways = new Map(paths.flatMap(edge => {
    const way = [edge.from, ...lanes.get(edge.id)!, edge.to].map(id => spots.get(id))
    return way.every(p => !!p) ? [[edge.id, way]] : []
  }))
  const centers = new Map([...ways].map(([id, way]) => {
    const a = way[Math.floor((way.length - 1) / 2)], b = way[Math.ceil((way.length - 1) / 2)]
    return [id, { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }]
  }))
  const side = 16 + widest * across
  moderators.forEach((id, i) => {
    const target = centers.get(moderations.find(e => e.from === id)!.to)
    spots.set(id, down ? { x: side + 24 + card.w / 2, y: (target?.y ?? 60) + i * (card.h + 20) }
      : { x: Math.max(card.w / 2 + 16, target?.x ?? 0) + i * (card.w + 24), y: 16 + card.h / 2 })
  })
  const all = [...spots.values()]
  return { spots, ways, centers, width: Math.max(...all.map(p => p.x)) + card.w / 2 + 16, height: Math.max(...all.map(p => p.y)) + card.h / 2 + 16 }
}

function subtitle(node: TheoryNode | FlowNode) {
  if (!('available' in node)) return kinds[node.kind]
  const counts = node.before != null || node.after != null ? ' · ' + (node.before ?? '未知') + ' → ' + (node.after ?? '未知') : ''
  return kinds[node.kind] + counts + (node.available ? '' : ' · 追溯停止')
}

// The letter and the colour follow from the declared kind and edges.
function role(node: TheoryNode | FlowNode, edges: Edge[]) {
  if ('available' in node) return node.available ? ['', node.kind === 'estimate' ? 'gold' : 'blue'] : ['', 'red']
  if (node.kind === 'moderator') return ['W', 'purple']
  if (node.kind === 'mediator') return ['M', 'mint']
  if (node.kind === 'control') return ['C', 'plain']
  return edges.some(e => e.to === node.id) ? ['Y', 'gold'] : ['X', 'blue']
}

// A Chinese character is about twice as wide as a letter.
const measure = (text: string) => [...text].reduce((sum, c) => sum + (c.charCodeAt(0) > 255 ? 1 : .56), 0)
function short(text: string) {
  if (measure(text) <= 11) return text
  const letters = [...text]
  while (measure(letters.join('')) > 9.8) letters.pop()
  return letters.join('') + '…'
}

export function Diagram({ maps, context, highlight, select }: {
  maps: Maps; context: Context; highlight: string[]; select: (obj: Context['object'], term?: string) => void
}) {
  const theory = context.map === 'theory'
  const { nodes, edges } = theory ? maps.theory : maps.flow
  const box = useRef<HTMLDivElement>(null)
  const [room, setRoom] = useState<{ width: number; height: number }>()
  useEffect(() => {
    if (!box.current || typeof ResizeObserver === 'undefined') return
    const watch = new ResizeObserver(([entry]) => setRoom(entry.contentRect))
    watch.observe(box.current)
    return () => watch.disconnect()
  }, [])
  // Reads from left to right unless it would come out larger from top to bottom.
  const gap = theory ? 190 : 44
  const across = layout(nodes, edges, false, gap), upright = layout(nodes, edges, true, gap)
  const fit = (o: typeof across) => room ? Math.min(room.width / o.width, room.height / o.height) : 1
  const down = fit(across) < .9 && fit(upright) > fit(across)
  const { width, height, spots, ways, centers } = down ? upright : across
  const joints = new Set(edges.filter(e => e.kind === 'moderation').map(e => e.to))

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
  function route(edge: Edge) {
    const center = centers.get(edge.kind === 'moderation' ? edge.to : edge.id)
    if (edge.kind === 'moderation') {
      const at = spots.get(edge.from)
      if (!at || !center) return
      const from = down ? { x: at.x - card.w / 2, y: at.y } : { x: at.x, y: at.y + card.h / 2 }
      const far = Math.hypot(center.x - from.x, center.y - from.y) || 1
      const end = { x: center.x - (center.x - from.x) * 12 / far, y: center.y - (center.y - from.y) * 12 / far }
      return { d: 'M' + from.x + ' ' + from.y + 'L' + end.x + ' ' + end.y, x: (from.x + end.x) / 2, y: (from.y + end.y) / 2 }
    }
    const way = ways.get(edge.id)
    if (!way || !center) return
    const half = down ? card.h / 2 : card.w / 2
    let d = ''
    way.forEach((p, i) => {
      const near = down ? { x: p.x, y: p.y - half } : { x: p.x - half, y: p.y }
      const far = down ? { x: p.x, y: p.y + half } : { x: p.x + half, y: p.y }
      if (!i) return d = 'M' + far.x + ' ' + far.y
      const last = way[i - 1]
      const mid = down ? (last.y + p.y) / 2 : (last.x + p.x) / 2
      d += down ? 'C' + last.x + ' ' + mid + ' ' + p.x + ' ' + mid + ' ' + near.x + ' ' + near.y
        : 'C' + mid + ' ' + last.y + ' ' + mid + ' ' + p.y + ' ' + near.x + ' ' + near.y
      if (i < way.length - 1) d += 'L' + far.x + ' ' + far.y
    })
    return { d, ...center }
  }

  return <div className="chart">
    <div className="legend"><h2>{theory ? '理论图' : '流程图'}</h2>
      {theory ? <><span className="effect">影响路径</span><span className="moderation">调节作用</span><span className="control">控制</span></>
        : <><span className="effect">数据流向</span><span className="stopped">追溯停止</span></>}</div>
    <div className="paper" ref={box}>
      <svg viewBox={'0 0 ' + width + ' ' + height} className="diagram" style={{ minWidth: width * .72, minHeight: height * .72, maxWidth: width * 1.25, maxHeight: height * 1.25 }}>
        <defs><marker id="arrow" orient="auto" markerUnits="userSpaceOnUse" markerWidth="11" markerHeight="10" refX="9" refY="5">
          <path d="M0,0 L10,5 L0,10 L3,5 Z" fill="context-stroke" />
        </marker></defs>
        {edges.map(edge => {
          const line = route(edge)
          if (!line) return null
          const text = theory ? kinds[edge.kind!] + ' ' + edge.term : ''
          const w = 22 + measure(text) * 12.5
          // A joint holds the middle of its line, so that label moves aside.
          const x = joints.has(edge.id) ? line.x - w / 2 - 15 : line.x
          return <g key={edge.id} {...theory && action('theory_edge', edge.id, edge.term)} data-kind={edge.kind ?? 'effect'}>
            <path d={line.d} className="under" /><path d={line.d} className="link" markerEnd="url(#arrow)" />
            {theory && <>
              <path d={line.d} className="reach" />
              {joints.has(edge.id) && <circle className="joint" cx={line.x} cy={line.y} r="8" />}
              <rect className="tag" x={x - w / 2} y={line.y - 11} width={w} height="22" rx="11" />
              <text x={x} y={line.y + 4.5} className="term">{text}</text>
            </>}
          </g>
        })}
        {nodes.map(node => {
          const { x, y } = spots.get(node.id)!
          const [letter, hue] = role(node, edges)
          const left = x - card.w / 2, top = y - card.h / 2
          return <g key={node.id} {...action(theory ? 'theory_node' : 'flow_node', node.id)} data-hue={hue}>
            <title>{node.label}</title>
            <rect className="card" x={left} y={top} width={card.w} height={card.h} rx="12" />
            {letter && <><rect className="badge" x={left + 13} y={top + 12} width="20" height="20" rx="5" />
              <text className="letter" x={left + 23} y={top + 26.5}>{letter}</text></>}
            <text x={left + (letter ? 40 : 14)} y={top + 26.5} className="subtitle">{subtitle(node)}</text>
            <text x={left + 14} y={top + 53} className="label">{short(node.label)}</text>
          </g>
        })}
      </svg>
    </div>
    <Inspector maps={maps} context={context} />
  </div>
}

function Inspector({ maps, context: { object } }: { maps: Maps; context: Context }) {
  const { theory, flow, binds } = maps
  const node = theory.nodes.find(n => n.id === object.id)
  const edge = theory.edges.find(e => e.id === object.id)
  const step = flow.nodes.find(n => n.id === object.id)
  const name = (id: string) => {
    const link = theory.edges.find(e => e.id === id)
    return link ? kinds[link.kind!] + ' ' + link.term : theory.nodes.find(n => n.id === id)?.label ?? flow.nodes.find(n => n.id === id)?.label ?? id
  }
  if (object.kind === 'flow_node' && step) {
    const [what, detail] = step.detail ? ['', step.detail] : step.terms ? ['目标项', step.terms.join(' · ')] : step.file ? ['文件', step.file] : ['层级', word(step.level ?? '')]
    return <div className="dock" data-testid="map-dock">
      <div className="title"><h2>{step.label}</h2><span className="chip">{subtitle(step)}</span></div>
      <div><p><small>{what}</small> {detail} {step.key && <><small>键</small> {step.key}</>}</p><StopPanel stop={step.stop} /></div>
      <div className="side">{binds.filter(b => b.flow === step.id).map((b, i) =>
        <p key={i}><small>{relations[b.relation]}</small> {name(b.theory)}</p>)}</div>
    </div>
  }
  if (object.kind === 'theory_node' && node || object.kind === 'theory_edge' && edge) return <div className="dock" data-testid="map-dock">
    <div className="title"><h2>{edge ? name(edge.from) + ' → ' + name(edge.to) : node!.label}</h2>
      <span className="chip">{edge ? name(edge.id) : kinds[node!.kind]}</span></div>
    <div>{binds.filter(b => b.theory === object.id).map((b, i) =>
      <p key={i}><small>由</small> {name(b.flow)} <small>{relations[b.relation]}</small></p>)}
      {!binds.some(b => b.theory === object.id) && <p>来源声明里没有把它连到任何流程节点。</p>}</div>
  </div>
  return <div className="dock" data-testid="map-dock"><p>点一个节点{object.kind.startsWith('flow') ? '' : '或连线'}，看它和另一张图怎样对应。</p></div>
}
