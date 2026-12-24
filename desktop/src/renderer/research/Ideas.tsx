import { useState } from 'react'
import { studyKey } from '../../api'
import { leanings, type Leaning, type Ref, type StudyId, type Thought } from '../../research'
import { Field } from '../desk/parts'
import { useUnanswered } from '../desk/requests'
import { savedAs } from '../desk/useDesk'
import { Icon } from '../icons'
import type { TreeActions } from '../Dock'
import type { Node } from '../treeGraph'
import { runContext } from '../treeNode'
import { Act } from './fields'
import type { Research } from './useResearch'
import { drafts, Outcome, useDraft, useWrite } from './writes'

function Leanings({ id, value, shut, set }: { id: string; value: Leaning; shut?: boolean; set: (kind: Leaning) => void }) {
  return <div className="picks" role="group" aria-label="打算怎么用">{(Object.keys(leanings) as Leaning[]).map(k =>
    <button key={k} data-testid={id + k} aria-pressed={value === k} disabled={shut || value === k} onClick={() => set(k)}>{leanings[k]}</button>)}</div>
}

const kindNames: Record<string, string> = { start: '起点', direction: '方向', model: '模型' }
const naming = (r: Ref) => (kindNames[r.kind] ?? r.kind) + ' v' + r.version
interface Form { text: string; kind: Leaning; anchor?: Ref }
const blank: Form = { text: '', kind: 'unspecified' }

// The words hang beside the version that was there when the first of them was
// written, until the researcher moves them.
export function AddIdea({ study, node, research }: { study: StudyId; node: Node; research: Research }) {
  const name = drafts.idea(study, node.key)
  const [form, setForm] = useDraft<Form>(name, blank, useUnanswered().find(k => k.draft?.name === name))
  const [open, setOpen] = useState(!!form.text)
  const now = node.kind === 'direction' ? node.direction.ref : research.notes[studyKey(study)]?.start?.ref
  const anchor = form.anchor ?? now
  const write = useWrite<Thought>('ideas', study, research.read, b => b.node === node.key && !b.base_version)
  const edit = (next: Partial<Form>) => setForm({ ...savedAs<Form>(name)?.text.trim() ? undefined : { anchor: now }, ...next })
  async function save() {
    if (await write.send({ id: '', base_version: 0, text: form.text, anchor, node: node.key, kind: form.kind }, { draft: [name, { ...form, anchor }] })) setOpen(false)
  }
  if (!open && !write.waiting) return <div className="jot"><button data-testid="idea-add" disabled={!anchor} onClick={() => setOpen(true)}><Icon name="chat" />加入想法</button></div>
  return <div className="jot" data-open="true">
    <fieldset disabled={write.shut}>
      <Field id="idea-text" label="想到什么就写什么。只会记在这里，不会改动模型，也不会运行" area autoFocus={!form.text} value={form.text} set={text => edit({ text })} />
      {anchor && now && anchor.version !== now.version && <p className="faint" data-testid="idea-older">动笔时是{naming(anchor)}，会记在它旁边。现在已经是 v{now.version}。
        <button onClick={() => edit({ anchor: now })}>改记在 v{now.version} 旁边</button></p>}
      <div className="ends"><Leanings id="idea-lean-" value={form.kind} set={kind => edit({ kind })} />
        <button onClick={() => setOpen(false)}>先收起</button>
        <button className="primary" data-testid="idea-save" disabled={!form.text.trim() || !anchor} onClick={save}>记下</button></div>
    </fieldset>
    <Outcome write={write} again={save} />
  </div>
}

type IdeaNode = Extract<Node, { kind: 'idea' }>

export function IdeaPart({ node, nodes, aside, desk, research }: { node: IdeaNode; nodes: Node[] } & TreeActions) {
  const { ref, content } = node.idea
  const own = research.notes[studyKey(ref.study)]
  const now = content.anchor.kind === 'start' ? own?.start?.ref.version : own?.directions.find(d => d.ref.id === content.anchor.id)?.ref.version
  const write = useWrite<Thought>('ideas', ref.study, research.read, b => b.id === ref.id)
  const run = nodes.find((n): n is Extract<Node, { kind: 'run' }> => n.kind === 'run' && n.study === node.study && (node.parent === n.key || n.parent === node.parent))
  const lean = (kind: Leaning) => void write.send({ id: ref.id, base_version: ref.version, ...content, kind })
  return <>
    <div>
      <blockquote data-testid="idea-words">{content.text}</blockquote>
      <p><small data-testid="idea-anchor">记在{naming(content.anchor)} 旁{!!now && now > content.anchor.version && '，现在已经是 v' + now}</small></p>
      {node.lost && <p className="warning">当时挂的节点现在不在图上，先放在研究下面。</p>}
    </div>
    <div className="side">
      <Leanings id="idea-kind-" value={write.waiting ? write.waiting.body.kind as Leaning : content.kind} shut={write.shut} set={lean} />
      {content.kind === 'run' && !run && <p>这个想法旁边还没有运行。有了基准运行，才能提出方案并授权试跑。</p>}
      {content.kind === 'propose' && <p>已记下。改模型之前，会先让你看清要增删哪些路径。</p>}
      <Outcome write={write} again={() => void write.send()} />
    </div>
    {(content.kind === 'ask' || content.kind === 'run' && run) && <div className="acts">
      {content.kind === 'ask' ? <Act icon="desk" main id="idea-go" onClick={desk}>到「工作」里交给助手</Act>
        : <Act icon="fork" main id="idea-go" onClick={() => aside(runContext(run!.run.run_id, run!.study?.id, run!.branch?.id), '.derive')}>提出方案，再授权</Act>}
    </div>}
  </>
}
