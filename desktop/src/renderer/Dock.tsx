import { problems, type Conflicts, type Context, type MapName, type Run } from '../api'
import { decision, type Adoption } from '../branch'
import { Icon, type IconName } from './icons'
import { AddIdea, IdeaPart } from './research/Ideas'
import { DirectionPart, PapersPart, StartPart } from './research/Parts'
import type { Page, Research } from './research/pages'
import { noRuns } from './research/words'
import { changeText, scopeName } from './ProposalForm'
import { ran, results, type Node, type Plans } from './treeGraph'
import { outcome, word } from './words'
import { authorized, caption, MarkChip, runContext, RunValue } from './treeNode'

export interface TreeActions {
  open: (context: Context) => void
  go: (to: MapName, from: Context) => void
  aside: (context: Context, target: string) => void
  desk: () => void
  page: (page: Page) => void
  research: Research
}
type RunNode = Extract<Node, { kind: 'run' }>
type Part<K extends Node['kind']> = { node: Extract<Node, { kind: K }>; nodes: Node[] } & TreeActions

function Act({ icon, main, children, onClick }: { icon: IconName; main?: boolean; children: string; onClick: () => void }) {
  return <button className={main ? 'primary' : undefined} onClick={onClick}><Icon name={icon} />{children}</button>
}

const contextOf = (n: RunNode) => runContext(n.run.run_id, n.study?.id, n.branch?.id)
const name = ({ branch, run }: RunNode) => branch?.label ?? '运行 ' + run.run_id.slice(-10)
const usable = (run?: Run) => !!run?.coefficient && !problems(run.eligibility).length
const runsOf = (nodes: Node[], branch?: Node) => nodes.filter((n): n is RunNode => n.kind === 'run' && !!branch && n.parent === branch.key)

function coefficient(n: RunNode): Context {
  const term = n.run.coefficient!.term
  return { ...contextOf(n), object: { kind: 'coefficient', id: term }, anchor: { term } }
}

function Conflict({ list }: { list?: Conflicts }) {
  return list?.map(entry => <p className="warning" key={entry.field}>{entry.field} 声明不一致 · {entry.runs.join('、')}</p>)
}

function Estimate({ run, label }: { run: Run; label?: string }) {
  const c = run.coefficient
  if (!c) return null
  return <p className="estimate">{label && <small>{label}</small>}<b>{c.estimate ?? '未知'}</b>
    <small>{c.label} ({c.term}) · 标准误 {c.se ?? '未知'} · N {c.n ?? '未知'}</small></p>
}

function RunActions({ node, open, go, aside, desk }: { node: RunNode } & TreeActions) {
  if (!usable(node.run)) return null
  return <div className="acts">
    <Act icon="table" main onClick={() => open(coefficient(node))}>打开系数</Act>
    <Act icon="theory" onClick={() => go('theory', contextOf(node))}>看理论图</Act>
    <Act icon="flow" onClick={() => go('flow', contextOf(node))}>看流程图</Act>
    {node.mark !== 'quarantined' && <>
      <Act icon="fork" onClick={() => aside(contextOf(node), '.derive')}>派生分支</Act>
      <Act icon="wide" onClick={() => aside(contextOf(node), '.derive > fieldset + fieldset')}>对照运行</Act>
      <Act icon="desk" onClick={() => { open(contextOf(node)); desk() }}>交给助手</Act>
    </>}
  </div>
}

function meaning({ mark, run, plan }: RunNode, adoptions: Adoption[], unread?: boolean) {
  const result = plan && results(plan).find(r => r.run === run.run_id)
  const kept = decision(adoptions, run.run_id, result?.run_sha256)
  switch (mark) {
    case 'verified': return '封存、运行、提取和来源声明都已核对。'
    case 'trial': return '由提案派生的试跑，' + (unread ? '没有读到采纳记录。' : '还没有采纳。')
    case 'adopted': return kept!.by + ' 于 ' + kept!.at.slice(0, 16).replace('T', ' ') + ' UTC 采纳，范围 ' + scopeName(kept!.scope) + '。' + kept!.reason
    case 'undetermined': return '采纳还没有定论，等待裁决。' + (kept!.conflicts ?? []).join('、')
    case 'quarantined': return '输出和授权时的预览不一致，已经隔离，不能作为依据。' + (result?.differences ? '差异 ' + result.differences : '')
    case 'failed': return [...new Set([run.eligibility.run.status, result?.status ?? ''].filter(Boolean).map(word)), result?.gap].filter(Boolean).join(' · ')
    case 'unread': return '没有读到这条分支的提案状态，先不要当作已核对的结果。'
    default: return ''
  }
}

function Changes({ plan }: { plan?: Extract<Node, { kind: 'proposal' }>['plan'] }) {
  if (!plan) return null
  const p = plan.proposal
  return <>
    {p.changes.map(c => <p key={c.lever}><small>改动</small> {changeText(c)}</p>)}
    <blockquote>{p.reason}</blockquote>
  </>
}

function StudyPart({ node, nodes, plans, open, ...actions }: Part<'study'> & { plans?: Plans }) {
  const mine = nodes.filter(n => n.band === node.key)
  const count = (kind: Node['kind']) => mine.filter(n => n.kind === kind).length
  const has = ran(node.study, plans?.stale)
  const first = mine.find((n): n is RunNode => n.kind === 'run' && usable(n.run))
  return <StartPart study={node.study} {...actions} summary={
    <div className="side">
      <p>{has === 'yes' ? <>{count('branch')} 条分支 · {count('run')} 次运行{plans && !plans.error && ' · ' + count('proposal') + ' 项提案还没有运行'}</> : noRuns[has]}</p>
      <Conflict list={node.study.conflicts} />
      {node.study.start && node.study.declared && node.study.declared !== node.study.question && <p><small>运行声明的问题</small> {node.study.declared}</p>}
    </div>}>
    {first && <Act icon="table" main onClick={() => open(coefficient(first))}>打开最早的系数</Act>}
  </StartPart>
}

function BranchPart({ node, nodes, ...actions }: Part<'branch'>) {
  const run = runsOf(nodes, node).at(-1)
  const above = runsOf(nodes, nodes.find(n => n.key === node.parent)).at(-1)
  const comparable = above && run?.run.comparable_runs?.includes(above.run.run_id)
  return <>
    <div>
      {run && <Estimate run={run.run} label="本分支" />}
      {above && (comparable ? <Estimate run={above.run} label={'来自 ' + name(above)} />
        : <p><small>来自 {name(above)}，两次运行没有声明为可比。</small></p>)}
    </div>
    <div className="side">
      <p>{node.branch.purpose}</p>
      <Changes plan={node.plan} />
      <Conflict list={node.branch.conflicts} />
    </div>
    {run && <RunActions node={run} {...actions} />}
  </>
}

function RunPart({ node, nodes, adoptions, unread, ...actions }: Part<'run'> & { adoptions: Adoption[]; unread?: boolean }) {
  const errors = problems(node.run.eligibility)
  const peers = nodes.filter((n): n is RunNode => n.kind === 'run' && !!node.run.comparable_runs?.includes(n.run.run_id))
  return <>
    <div>
      {!errors.length && <Estimate run={node.run} />}
      {errors.map(e => <p key={e} className="warning">{e}</p>)}
      <small className="id">{node.run.run_id}</small>
    </div>
    <div className="side">
      <p>{meaning(node, adoptions, unread)}</p>
      {!!peers.length && <p><small>可比运行</small> {peers.map(p =>
        <button key={p.key} className="link" title={p.run.run_id} onClick={() => actions.open(contextOf(p))}>{name(p)}</button>)}</p>}
    </div>
    <RunActions node={node} {...actions} />
  </>
}

function ProposalPart({ node, aside }: Part<'proposal'>) {
  const { proposal: p, previews } = node.plan
  const last = results(node.plan).at(-1)
  return <>
    <div>
      <p>{p.purpose}</p>
      <p>{previews.length ? '已有预览 ' + previews.map(n => 'v' + n).join('、') : '尚未预览'} · {authorized(node)}</p>
      {last && <p className="warning">{[outcome(last), last.reason && word(last.reason), last.differences].filter(Boolean).join(' · ')}</p>}
      <small className="id">{p.id}</small>
    </div>
    <div className="side"><Changes plan={node.plan} /></div>
    {node.study && <div className="acts"><Act icon="fork" main onClick={() =>
      aside(runContext(p.base.run, node.study!.id, p.base.branch), '[data-testid="proposal-' + p.id + '"]')}>去处理提案</Act></div>}
  </>
}

function SweepPart({ node, context, highlight, open, aside }: Part<'sweep'> & { context?: Context; highlight: string[] }) {
  const branch = node.items[0].plan.proposal.base.branch
  return <>
    <div className="shoal">{node.items.map(({ plan, branch, mark }) => {
      const run = branch?.runs[0]
      const label = plan.proposal.label
      if (!run) return <article key={plan.proposal.id}><b>{label}</b><MarkChip mark={mark} /></article>
      const id = run.run_id
      const here = context?.run === id && context.object.kind === 'run'
      return <article key={plan.proposal.id} data-testid={'tree-run-' + id} data-selected={here} data-highlighted={here && highlight.includes(id)}>
        <button className="link" onClick={() => open(runContext(id, node.study?.id, branch.id))}>{label}</button><MarkChip mark={mark} />
        <RunValue run={run} context={context} highlight={highlight} open={open} study={node.study?.id} branch={branch.id} />
      </article>
    })}</div>
    {node.study && <div className="acts"><Act icon="fork" main onClick={() =>
      aside(runContext(node.base, node.study!.id, branch), '[data-testid=sweep-new]')}>去处理扫描</Act></div>}
  </>
}

// Says what the chosen node is and offers what can be done from there.
export function Dock({ node, nodes, plans, context, highlight, ...actions }: TreeActions & {
  node: Node; nodes: Node[]; plans?: Plans; context?: Context; highlight: string[]
}) {
  const shared = { nodes, ...actions }
  const [title, sub, code] = node.kind === 'run'
    ? [node.branch ? node.branch.label : '未归类的运行', '运行 ' + node.run.run_id.slice(-10), node.run.run_id] : caption(node)
  return <div className="dock" data-testid="tree-dock" data-kind={node.kind} role="region" aria-label="选中的节点">
    <div className="title"><h2>{node.kind === 'idea' ? '想法' : title}</h2>{node.kind !== 'idea' && <span className="chip" title={code}>{sub}</span>}
      {node.mark && <MarkChip mark={node.mark} note={node.kind === 'proposal' && node.mark === 'proposal' ? authorized(node) : undefined} />}</div>
    {node.kind !== 'idea' && node.study?.start && <AddIdea key={node.key} study={node.study.start.study} node={node} research={actions.research} />}
    {node.kind === 'idea' && <IdeaPart key={node.key} node={node} {...shared} />}
    {node.kind === 'direction' && <DirectionPart node={node} {...shared} />}
    {node.kind === 'papers' && <PapersPart notes={node.notes} study={node.study} {...shared} />}
    {node.kind === 'study' && <StudyPart node={node} plans={plans} {...shared} />}
    {node.kind === 'branch' && <BranchPart node={node} {...shared} />}
    {node.kind === 'run' && <RunPart node={node} adoptions={plans?.adoptions ?? []} unread={plans?.unread} {...shared} />}
    {node.kind === 'proposal' && <ProposalPart node={node} {...shared} />}
    {node.kind === 'sweep' && <SweepPart node={node} context={context} highlight={highlight} {...shared} />}
  </div>
}
