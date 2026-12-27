import type { ReactNode } from 'react'
import { said, studyKey } from '../../api'
import { asked, wanting, type Start, type StudyId, type Unlisted } from '../../research'
import type { TreeActions } from '../Dock'
import type { Node } from '../treeGraph'
import { Act, FileList } from './fields'
import type { Notes } from './useResearch'
import { editions } from './words'

type Of<K extends Node['kind']> = Extract<Node, { kind: K }>

const Fact = ({ name, children }: { name: string; children?: ReactNode }) =>
  <p className="fact"><small>{name}</small> {children || <span className="lack">待补</span>}</p>

// A start, without the rest if a form around it already asks for that. In full it has
// everything that a form could replace. What nobody has written yet is named as missing.
export function StartFacts({ start, title, brief, full }: { start: Start; title?: string; brief?: boolean; full?: boolean }) {
  const { question, phenomenon: p, data, literature } = start
  return <div data-testid="start-facts">
    {start.original && start.original !== title && <blockquote data-testid="start-original">{start.original}</blockquote>}
    {(full || !brief && start.kind === 'question') && (Object.keys(asked) as (keyof typeof asked)[]).map(k => <Fact key={k} name={asked[k]}>{question?.[k]}</Fact>)}
    {(p || full) && <>
      {(full || p!.observation !== start.original || start.kind !== 'phenomenon') && <Fact name="观察">{p?.observation}</Fact>}
      {!brief && <><Fact name="场景">{p?.scene}</Fact>
        <Fact name="看到就说明不对">{p?.falsifiers.join('；')}</Fact></>}
    </>}
    {!!literature?.length && <Fact name="从文献开始">{literature.length} 份</Fact>}
    {!!data?.length && <details open={full}><summary>{data.length} 个资料文件，只登记了名称和摘要，还没有解析</summary><FileList files={data} /></details>}
  </div>
}

// Which studies have a start that nobody could read, and why. They are not studies
// without a start.
export const Lost = ({ list, reread, className = 'warning' }: { list: Unlisted[]; reread: () => void; className?: string }) => list.length ? <div className={className} role="alert" data-testid="start-unlisted">
  {list.map((u, i) => <p key={studyKey(u.study)}>研究 {u.study.id}（{u.study.synthetic ? '合成样例' : '真实研究'}）的起点没有读到 · {said(u)}
    {i === list.length - 1 && <button onClick={reread}>重读</button>}</p>)}
</div> : null

export function StartPart({ study, research, page, summary, children }: { study: Of<'study'>['study']; summary: ReactNode; children?: ReactNode } & Pick<TreeActions, 'research' | 'page'>) {
  const id = { id: study.id, synthetic: study.synthetic }
  const notes = research.notes[studyKey(study)]
  const lost = research.unlisted.filter(u => studyKey(u.study) === studyKey(id))
  const others = notes?.unread.filter(name => !lost.length || name !== '起点') ?? []
  const gaps = !!others.length && <p className="warning" role="alert">{others.join('、')}没有读到，下面可能不全 · {notes.why} <button onClick={() => void research.read(id)}>重读</button></p>
  if (!study.start) return <>{summary}<div><Lost list={lost} reread={() => void research.read()} />{gaps}</div><div className="acts">{children}
    {/* Until the starts were read, this one may only be unknown. */}
    {research.list && !research.error && !lost.length && <Act icon="pen" id="start-attach" onClick={() => page({ kind: 'begin', study: id })}>写下研究的起点</Act>}</div></>
  const start = notes?.start
  const lacks = start ? wanting(start.content.phenomenon) : []
  return <>
    <div>
      {start ? <><p><small data-testid="start-version">起点 v{start.ref.version}</small></p><StartFacts start={start.content} title={study.question} /></>
        : !notes?.unread.length && <p role="status">正在读取起点…</p>}
      {gaps}
    </div>
    {summary}
    <div className="acts">{children}
      {start && <>
        <Act icon="pen" id="start-edit" onClick={() => page({ kind: 'start', study: id })}>补充起点</Act>
        <Act icon="compass" id="start-direction" disabled={!!lacks.length} onClick={() => page({ kind: 'direction', study: id })}>列竞争解释</Act>
        {!!lacks.length && <small className="why" data-testid="start-wanting">列竞争解释之前，先在起点里补上：{lacks.join('、')}。</small>}
      </>}
    </div>
  </>
}

export function DirectionPart({ node, page }: { node: Of<'direction'> } & Pick<TreeActions, 'page'>) {
  const { ref, content, outlook } = node.direction
  return <>
    <div>{content.explanations.map(e => <p key={e.id}><small>解释</small> {e.text}</p>)}</div>
    <div className="side">
      {!outlook && <p className="lack">这次没有读到核心现在的判断。</p>}
      {outlook?.undecided && <p><b>{undecided(content.explanations.length)}</b></p>}
      <p><small>下一项检验</small> {content.next_test.what || <span className="lack">还没有写</span>}</p>
      <p><small>何时停下</small> {content.stop_when}</p>
    </div>
    <div className="acts"><Act icon="compass" main id="start-open-direction" onClick={() => page({ kind: 'direction', study: ref.study, id: ref.id })}>打开方向</Act></div>
  </>
}
export const undecided = (n: number) => (n === 2 ? '两种' : '这几种') + '解释暂时都成立'

export function PapersPart({ notes, study, page }: { notes: Notes; study: StudyId } & Pick<TreeActions, 'page'>) {
  return <>
    <div>{notes.sources.map(s => <p key={s.ref.id} data-testid="start-source">{s.content.title} <small>{editions[s.content.edition] ?? s.content.edition}{s.content.year ? ' · ' + s.content.year : ''}</small></p>)}</div>
    <div className="side">{notes.works === null && <p className="lack">有文献没有读到，独立来源数无法核实。</p>}
      {notes.works === undefined && <p className="lack">{notes.state.sources === 'withheld' ? '内容暂时不能显示' : '这次没有读到文献'}，左边是之前读到的，篇数和独立来源数没有核实。</p>}{!!notes.works && notes.works.independent < notes.works.articles && <p>有几篇是同一份资料，合并后只算 {notes.works.independent} 份独立来源。</p>}</div>
    <div className="acts"><Act icon="book" main id="lib-open" onClick={() => page({ kind: 'library', study: { id: study.id, synthetic: study.synthetic } })}>打开文献</Act></div>
  </>
}
