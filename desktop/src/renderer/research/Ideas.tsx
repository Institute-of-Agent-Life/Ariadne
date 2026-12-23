import { useState } from 'react'
import { studyKey } from '../../api'
import { leanings, type Leaning, type StudyId, type Thought } from '../../research'
import { Field } from '../desk/parts'
import { useSaved } from '../desk/useDesk'
import { Icon } from '../icons'
import type { TreeActions } from '../Dock'
import { runKey, type Node } from '../treeGraph'
import { runContext } from '../treeNode'
import { Act } from './fields'
import type { Research } from './useResearch'
import { drafts, Outcome, useWrite } from './writes'

function Leanings({ id, value, shut, set }: { id: string; value: Leaning; shut?: boolean; set: (kind: Leaning) => void }) {
  return <div className="picks" role="group" aria-label="打算怎么用">{(Object.keys(leanings) as Leaning[]).map(k =>
    <button key={k} data-testid={id + k} aria-pressed={value === k} disabled={shut || value === k} onClick={() => set(k)}>{leanings[k]}</button>)}</div>
}

// The words hang beside the version that was there when they were written.
export function AddIdea({ study, node, research }: { study: StudyId; node: string; research: Research }) {
  const [form, setForm] = useSaved<{ text: string; kind: Leaning }>(drafts.idea(study, node), { text: '', kind: 'unspecified' })
  const [open, setOpen] = useState(!!form.text)
  const own = research.notes[studyKey(study)]
  const anchor = own?.directions.find(d => node.endsWith('/' + d.ref.id))?.ref ?? own?.start?.ref
  const write = useWrite<Thought>('ideas', study, b => b.node === node && !b.base_version)
  async function save() {
    if (!await write.send({ id: '', base_version: 0, text: form.text, anchor, node, kind: form.kind })) return
    setOpen(false)
    await research.read(study)
  }
  if (!open && !write.waiting) return <div className="jot"><button data-testid="idea-add" disabled={!anchor} onClick={() => setOpen(true)}><Icon name="chat" />加入想法</button></div>
  return <div className="jot" data-open="true">
    <fieldset disabled={!!write.waiting}>
      <Field id="idea-text" label="想到什么就写什么。只会记在这里，不会改动模型，也不会运行" area autoFocus={!form.text} value={form.text} set={text => setForm({ ...form, text })} />
      <div className="ends"><Leanings id="idea-lean-" value={form.kind} set={kind => setForm({ ...form, kind })} />
        <button onClick={() => setOpen(false)}>先收起</button>
        <button className="primary" data-testid="idea-save" disabled={!form.text.trim() || !anchor} onClick={save}>记下</button></div>
    </fieldset>
    <Outcome write={write} again={save} />
  </div>
}

type IdeaNode = Extract<Node, { kind: 'idea' }>
const kindNames: Record<string, string> = { start: '起点', direction: '方向', model: '模型' }

export function IdeaPart({ node, nodes, aside, desk, research }: { node: IdeaNode; nodes: Node[] } & TreeActions) {
  const { ref, content } = node.idea
  const own = research.notes[studyKey(ref.study)]
  const now = content.anchor.kind === 'start' ? own?.start?.ref.version : own?.directions.find(d => d.ref.id === content.anchor.id)?.ref.version
  const write = useWrite<Thought>('ideas', ref.study, b => b.id === ref.id)
  const lost = !nodes.some(n => n.key === content.node)
  const run = nodes.find((n): n is Extract<Node, { kind: 'run' }> => n.kind === 'run' && n.study === node.study &&
    (content.node === runKey(n.run.run_id) || n.parent === content.node))
  async function lean(kind: Leaning) {
    if (await write.send({ id: ref.id, base_version: ref.version, ...content, kind })) await research.read(ref.study)
  }
  return <>
    <div>
      <blockquote data-testid="idea-words">{content.text}</blockquote>
      <p><small data-testid="idea-anchor">记在{kindNames[content.anchor.kind] ?? content.anchor.kind} v{content.anchor.version} 旁{!!now && now > content.anchor.version && '，现在已经是 v' + now}</small></p>
      {lost && <p className="warning">当时挂的节点现在不在图上，先放在研究下面。</p>}
    </div>
    <div className="side">
      <Leanings id="idea-kind-" value={content.kind} shut={!!write.waiting} set={lean} />
      {content.kind === 'run' && !run && <p>这个想法旁边还没有运行。有了基准运行，才能提出方案并授权试跑。</p>}
      {content.kind === 'propose' && <p>已记下。改模型之前，会先让你看清要增删哪些路径。</p>}
      <Outcome write={write} again={() => void write.send().then(done => done && research.read(ref.study))} />
    </div>
    {(content.kind === 'ask' || content.kind === 'run' && run) && <div className="acts">
      {content.kind === 'ask' ? <Act icon="desk" main id="idea-go" onClick={desk}>到「工作」里交给助手</Act>
        : <Act icon="fork" main id="idea-go" onClick={() => aside(runContext(run!.run.run_id, run!.study?.id, run!.branch?.id), '.derive')}>提出方案，再授权</Act>}
    </div>}
  </>
}
