import type { CSSProperties } from 'react'
import { problems, type Context, type Run } from '../api'
import { leanings } from '../research'
import { Icon, type IconName } from './icons'
import { scopeName } from './ProposalForm'
import { marks, type Mark, type Node } from './treeGraph'
import { began, beginIcons } from './research/words'
import { word } from './words'

export function runContext(run: string, study = '', branch = ''): Context {
  return { study, branch, run, map: 'tree', object: { kind: 'run', id: run }, anchor: null, sample: [], time: null }
}

export function MarkChip({ mark, note }: { mark: Mark; note?: string }) {
  return <span className="mark" data-mark={mark}><Icon name={marks[mark][0]} />{marks[mark][1]}{note && ' · ' + note}</span>
}

export function Gem({ icon }: { icon: IconName }) {
  return <svg className="gem" viewBox="0 0 78 78" aria-hidden="true">
    <g className="ring"><circle cx="39" cy="39" r="38" strokeDasharray="1 5" /><circle cx="39" cy="39" r="36" strokeDasharray="37 19.55" /></g>
    <path className="outer" d="M39 6 68 22.5V55.5L39 72 10 55.5V22.5Z" />
    <path className="inner" d="M39 11 63 25V53L39 67 15 53V25Z" />
    <path className="light" d="M39 6 68 22.5 63 25 39 11 15 25 10 22.5Z" />
    <svg x="26" y="26" width="26" height="26" viewBox="0 0 24 24"><Icon name={icon} /></svg>
  </svg>
}

export const authorized = (node: Extract<Node, { kind: 'proposal' }>) => {
  const auth = node.plan.authorizations
  if (auth.some(a => a.runs.some(r => !r.result))) return '等待结果'
  return auth.some(a => a.used < a.limit) ? '已授权，待运行' : auth.length ? '额度已用尽' : '未授权'
}

// Not run yet, so the way there is only sketched.
export const dashed = (node: Node) => node.kind === 'proposal' || node.kind === 'direction' || node.kind === 'sweep' && node.mark === 'proposal'

const icons: Record<Node['kind'], IconName> = { study: 'book', branch: 'fork', run: 'lab', proposal: 'idea', sweep: 'table',
  idea: 'chat', direction: 'compass', papers: 'book' }

export function Spot({ node, at, current, context, highlight, pick, open }: {
  node: Node; at: { x: number; y: number }; current: boolean; context?: Context; highlight: string[]
  pick: () => void; open: (context: Context) => void
}) {
  const style: CSSProperties = { left: at.x, top: at.y }
  const shared = { 'data-node': node.key, 'data-kind': node.kind, 'data-mark': node.mark, 'data-current': current, 'data-dashed': dashed(node), style }
  const gem = <Gem icon={node.kind === 'run' ? marks[node.mark!][0] : node.kind === 'study' && node.began ? beginIcons[node.began] : icons[node.kind]} />
  if (node.kind === 'run') {
    const { run, mark } = node
    const id = run.run_id
    const here = context?.run === id && context.object.kind === 'run'
    return <article {...shared} className="spot" data-testid={'tree-run-' + id} data-selected={here} data-highlighted={here && highlight.includes(id)}>
      <button className="shape" title={id} aria-current={current} onClick={() => { pick(); open(runContext(id, node.study?.id, node.branch?.id)) }}>
        {gem}<span className="sr">{id} · {word(run.eligibility.run.status)}</span></button>
      <MarkChip mark={mark!} />
      <RunValue run={run} context={context} highlight={highlight} open={context => { pick(); open(context) }} study={node.study?.id} branch={node.branch?.id} />
      {!!run.comparable_runs?.length && <span className="sr">可比运行　{run.comparable_runs.join('、')}</span>}
    </article>
  }
  const [title, sub, code] = caption(node)
  const conflicts = node.kind === 'study' ? node.study.conflicts : node.kind === 'branch' ? node.branch.conflicts : []
  return <article {...shared} className="spot" data-testid={'tree-node-' + node.key}>
    <button className="shape" title={code ? title + ' · ' + code : title} aria-current={current} onClick={pick}>{gem}<b>{title}</b><small>{sub}</small></button>
    {node.kind === 'proposal' && <MarkChip mark={node.mark!} note={node.mark === 'proposal' ? authorized(node) : undefined} />}
    {node.kind === 'sweep' && <MarkChip mark={node.mark!} />}
    {!!conflicts?.length && <span className="mark" data-mark="broken"><Icon name="alert" />声明不一致</span>}
  </article>
}

export function caption(node: Exclude<Node, { kind: 'run' }>): [title: string, sub: string, code?: string] {
  switch (node.kind) {
    case 'study': {
      const { question, synthetic, id } = node.study
      return [question, (synthetic ? '合成样例' : '真实研究') + ' · ' + (node.began ? '从' + began[node.began] + '开始' : id), id]
    }
    case 'idea': return [node.idea.content.text, '想法 · ' + leanings[node.idea.content.kind]]
    case 'direction': {
      const { explanations } = node.direction.content
      const { outlook } = node.direction
      return [explanations.map(e => e.text).join(' / '), !outlook ? explanations.length + ' 个解释 · 这次没有读到' : outlook.competing ? explanations.length + ' 个竞争解释 · 预期' : '1 个解释 · 预期', node.direction.ref.id]
    }
    case 'papers': {
      const { sources, works, state } = node.notes
      return ['文献', works === undefined ? state.sources === 'withheld' ? '内容暂时不能显示' : '这次没有读到' : works ? works.articles + ' 篇 · ' + works.independent + ' 份独立来源' : '读到 ' + sources.length + ' 篇 · 独立来源数无法核实']
    }
    case 'branch': return [node.branch.label, node.plan ? scopeName(node.plan.proposal.scope) : node.branch.runs.length + ' 次运行', node.branch.id]
    case 'proposal': return [node.plan.proposal.label, scopeName(node.plan.proposal.scope), node.plan.proposal.id]
    case 'sweep': return ['逐组恢复扫描', '已运行 ' + node.items.filter(i => i.mark !== 'proposal').length + ' / ' + node.items.length]
  }
}

export function RunValue({ run, context, highlight, open, study, branch }: {
  run: Run; context?: Context; highlight: string[]; open: (context: Context) => void; study?: string; branch?: string
}) {
  const { run_id: id, coefficient: coef } = run
  const errors = problems(run.eligibility)
  if (errors.length || !coef) {
    const text = errors.join(' · ') || '无可用系数'
    return <p className="problem" title={text} data-testid={'run-problem-' + id}>{text}</p>
  }
  const active = context?.run === id && context.object.kind === 'coefficient'
  return <button className="value" data-testid={'coef-' + id} title={coef.label + ' (' + coef.term + ')'}
    data-selected={active && context.object.id === coef.term} data-highlighted={active && highlight.includes(coef.term)}
    onClick={() => open({ ...runContext(id, study, branch), object: { kind: 'coefficient', id: coef.term }, anchor: { term: coef.term } })}>
    <b>{coef.estimate ?? '未知'}</b><span>{coef.label} ({coef.term})</span>
    <small>标准误 {coef.se ?? '未知'} · N {coef.n ?? '未知'}</small>
  </button>
}
