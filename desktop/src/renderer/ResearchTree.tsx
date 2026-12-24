import { useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type RefObject } from 'react'
import { studyKey, type Context, type Tree } from '../api'
import type { StudyId } from '../research'
import { Dock, type TreeActions } from './Dock'
import { Icon } from './icons'
import { Begin } from './research/Begin'
import { Lost } from './research/Parts'
import { grow, place, runKey, type Node, type Plans } from './treeGraph'
import { dashed, Spot } from './treeNode'
import { pad, pitch, useField, type Camera } from './useField'

const radius = (node: Node) => node.kind === 'run' ? 27 : 34

// Stands where the tree will be until the first reading is done.
export function Outline() {
  return <svg className="outline" viewBox="0 0 520 90" aria-hidden="true">
    <path d="M82 45H232M288 45H438" />
    {[54, 260, 466].map(x => <path key={x} d={'M' + x + ' 15 l26 15 v30 l-26 15 l-26 -15 v-30 z'} />)}
  </svg>
}

type Props = TreeActions & {
  tree: Tree; plans?: Plans; study?: string; enter: (study: string) => void; context?: Context; highlight: string[]; camera: RefObject<Camera>; reread: () => void; begun: (study: StudyId) => void
}
export function ResearchTree(props: Props) {
  if (props.tree.studies?.length || props.tree.unassigned?.length) return <Field {...props} />
  // Without the list of starts nobody can say that there is no study.
  const { list, unlisted, error } = props.research
  if (list) return <div className="opening"><Begin research={props.research} open={props.begun}>
    {error && <p className="warning" role="alert">研究的起点没有读到，可能已经有研究 · {error} <button onClick={props.reread}>重读</button></p>}
    <Lost list={unlisted} reread={props.reread} />
    {props.plans?.error && <p className="warning" role="alert">{props.plans.error} <button onClick={props.reread}>重读</button></p>}
    {!error && !props.plans?.stale && !unlisted.length && <p className="faint">这里还没有可追溯的运行。完成第一次基准运行后，分支会从研究的起点长出来。
      <button className="link" onClick={props.reread}>重新读取</button></p>}
  </Begin></div>
  return error ? <div className="blank" role="alert">
    <Icon name="alert" />
    <h2>研究的起点没有读到</h2>
    <p>{error}</p>
    <button onClick={props.reread}>重新读取</button>
  </div> : <Outline />
}

function Field({ tree, plans, study, enter, context, highlight, camera, reread, begun, ...actions }: Props) {
  const { notes, error, unlisted } = actions.research
  const nodes = useMemo(() => grow(tree, plans, notes), [tree, plans, notes])
  const cells = useMemo(() => camera.current.cells = place(nodes, camera.current.cells), [nodes])
  const byKey = new Map(nodes.map(n => [n.key, n]))
  const [pick, setPick] = useState<{ key: string; context?: Context }>()
  // Opening a run anywhere in the window moves the tree there as well.
  const holder = nodes.find(n => context && (n.key === runKey(context.run) ||
    n.kind === 'sweep' && n.items.some(i => i.branch?.runs.some(r => r.run_id === context.run))))
  const current = pick?.context === context && byKey.get(pick?.key ?? '') || holder ||
    (tree.studies?.length ? nodes.find(n => n.kind === 'study' && studyKey(n.study) === study) : nodes[0])
  const seen = nodes.map(n => cells.get(n.key)!)
  const edge = { col: Math.min(...seen.map(c => c.col)), row: Math.min(...seen.map(c => c.row)) }
  const size = { x: (Math.max(...seen.map(c => c.col)) - edge.col + 1) * pitch.x, y: (Math.max(...seen.map(c => c.row)) - edge.row + 1) * pitch.y }
  const at = (key: string) => {
    const { col, row } = cells.get(key)!
    return { x: (col - edge.col + .5) * pitch.x, y: (row - edge.row) * pitch.y + 44 }
  }
  const field = useField(camera, size, edge)
  const { view, zoom } = field

  const lit = new Set<string>()
  for (let n: Node | undefined = current; n && !lit.has(n.key); n = byKey.get(n.from ?? '') ?? byKey.get(n.parent ?? '')) lit.add(n.key)

  const spot = (key?: string) => [...view.current?.querySelectorAll<HTMLElement>('[data-node]') ?? []].find(e => e.dataset.node === key)
  const show = () => spot(current?.key)?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
  // Follows the size of the view until the researcher takes over. A pick only changes
  // what lies below the tree, so the nodes stay under the pointer unless the window grew.
  const frame = (grown = false) => {
    if (camera.current.moved || context || pick && !grown) return show()
    const first = current ?? nodes[0], all = near(nodes.map(n => n.key))
    if (field.holds(all, .8)) field.fit(all, .8)
    else field.fit(near(nodes.filter(n => n.band === first.band).map(n => n.key)), .42, at(first.key).y)
    if (pick) requestAnimationFrame(show)
  }
  const latest = useRef(frame)
  latest.current = frame
  useEffect(() => {
    if (plans && !camera.current.moved) latest.current()
  }, [!plans])
  useEffect(() => {
    if (pick || context) show()
  }, [current?.key])
  useEffect(() => {
    if (!view.current || typeof ResizeObserver === 'undefined') return
    const area = () => innerWidth + 'x' + innerHeight
    let first = true, was = area()
    const watch = new ResizeObserver(() => {
      const grown = was !== area()
      was = area()
      if (first) first = false
      else latest.current(grown)
    })
    watch.observe(view.current)
    return () => watch.disconnect()
  }, [])

  function near(keys: string[]) {
    const points = keys.map(at)
    const xs = points.map(p => p.x), ys = points.map(p => p.y)
    return { x: Math.min(...xs) - pitch.x / 2, y: Math.min(...ys) - 44, w: Math.max(...xs) - Math.min(...xs) + pitch.x, h: Math.max(...ys) - Math.min(...ys) + pitch.y }
  }
  useLayoutEffect(() => {
    if (camera.current.zoom) field.restore()
    else frame()
  }, [])

  function choose(node: Node) {
    // Another study closes what is open, so the pick stands beside nothing.
    const home = node.study && studyKey(node.study)
    setPick({ key: node.key, context: home && home !== study ? undefined : context })
    if (home) enter(home)
  }

  function step(event: React.KeyboardEvent) {
    const way = { ArrowRight: [1, 0], ArrowLeft: [-1, 0], ArrowDown: [0, 1], ArrowUp: [0, -1] }[event.key]
    const from = (event.target as HTMLElement).closest<HTMLElement>('[data-node]')?.dataset.node
    if (!way || !from) return
    event.preventDefault()
    const a = at(from)
    const next = nodes.flatMap(n => {
      const b = at(n.key), dx = b.x - a.x, dy = b.y - a.y
      const ahead = dx * way[0] + dy * way[1], aside = Math.abs(dx * way[1] + dy * way[0])
      return ahead > 0 ? [{ key: n.key, far: ahead + aside * 2 }] : []
    }).sort((p, q) => p.far - q.far)[0]
    spot(next?.key)?.querySelector('button')?.focus()
  }

  return <div className="field">
    <div className="view" ref={view} data-testid="tree-view" {...field.drag} onScroll={field.remember} onKeyDown={step}>
      <div style={{ width: size.x * zoom + pad.x * 2, height: size.y * zoom + pad.y * 2 }}>
        <div className="world" data-far={zoom < .6} style={{ '--up': Math.min(1.7, Math.max(1, .75 / zoom)), width: size.x, height: size.y, transform: 'translate(' + pad.x + 'px,' + pad.y + 'px) scale(' + zoom + ')' } as CSSProperties}>
          <svg className="links" width={size.x} height={size.y} aria-hidden="true">
            {nodes.map(n => {
              const from = byKey.get(n.from ?? '') ?? byKey.get(n.parent ?? '')
              if (!from) return null
              const a = at(from.key), b = at(n.key)
              // A child branch leaves from beyond its parent's own run. Up and down
              // go through the gap between two columns of captions.
              const beyond = from.kind === 'branch' && n.kind !== 'run' ? pitch.x : 0
              const start = a.x + (lit.has(n.key) ? radius(from) : beyond + 27)
              const turn = a.x + beyond + 64, end = b.x - 64, mid = (turn + end) / 2
              const d = 'M' + start + ' ' + a.y + 'H' + turn + 'C' + mid + ' ' + a.y + ' ' + mid + ' ' + b.y + ' ' + end + ' ' + b.y + 'H' + (b.x - radius(n))
              return <g key={n.key} data-link={n.key} data-dashed={dashed(n)} data-lit={lit.has(n.key)}>
                <path className="halo" d={d} /><path className="line" d={d} />{lit.has(n.key) && !dashed(n) && <path className="flow" d={d} />}
              </g>
            })}
          </svg>
          {nodes.some(n => n.band === 'loose') && <p className="band" style={{ left: 20, top: near(nodes.filter(n => n.band === 'loose').map(n => n.key)).y - 34 }}>未归类</p>}
          {nodes.map(n => <Spot key={n.key} node={n} at={at(n.key)} current={n === current} context={context} highlight={highlight}
            pick={() => choose(n)} open={actions.open} />)}
        </div>
      </div>
    </div>
    <button className="new" data-testid="start-new" onClick={() => actions.page({ kind: 'begin' })}><Icon name="add" />新研究</button>
    {error && <p className="unread" role="alert"><Icon name="alert" /> 研究的起点没有读到，图上可能缺少研究 · {error} <button onClick={reread}>重读</button></p>}
    {!error && <Lost className="unread" list={unlisted} reread={reread} />}
    <div className="overlay"><p className="hint">{!plans ? <span role="status">正在读取提案、派生分支和采纳记录…</span> : plans.error
      ? <><Icon name="alert" /> <span role="status">{plans.error}</span> <button onClick={reread}>重读</button></>
      : '拖动平移，滚轮缩放，方向键换节点'}</p>
    <div className="zoom" role="group" aria-label="缩放">
      <button aria-label="缩小" onClick={() => field.scale(zoom / 1.2)}><Icon name="minus" /></button>
      <output>{Math.round(zoom * 100)}%</output>
      <button aria-label="放大" onClick={() => field.scale(zoom * 1.2)}><Icon name="add" /></button>
      <button aria-label="适应画面" title="适应画面" onClick={() => field.fit(near(nodes.map(n => n.key)), .3)}><Icon name="fit" /></button>
      <button aria-label="回到选中节点" title="回到选中节点" onClick={() => current && field.center(at(current.key))}><Icon name="center" /></button>
    </div></div>
    {current && <Dock node={current} nodes={nodes} plans={plans} context={context} highlight={highlight} {...actions} />}
  </div>
}
