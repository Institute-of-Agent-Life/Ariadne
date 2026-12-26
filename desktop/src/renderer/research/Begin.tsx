import { useEffect, useRef, useState, type ReactNode } from 'react'
import { studyKey } from '../../api'
import { starting, type Beginning, type Named, type Start, type StudyId } from '../../research'
import { Field, lines, Problem } from '../desk/parts'
import { newID } from '../desk/requests'
import { Gem } from '../treeNode'
import { blankFive, FileList, FiveFields, Pick, questionOf, SceneFields } from './fields'
import { PaperRows, Stuck, useImport } from './Import'
import { pick } from './importing'
import { unborn, type Place } from './asking'
import { studyNode } from '../treeGraph'
import { useSaved, wordsOf } from '../desk/useDesk'
import type { Research } from './useResearch'
import { drafts, Outcome, useDraft, useWrite } from './writes'
import { beginIcons } from './words'

const hints: Record<Beginning, string> = {
  question: '一句疑问就够。变量和旧结果以后再补。', data: '先登记有哪些文件，还不解析内容。',
  literature: '先导入，之后逐页标原句。', phenomenon: '先记下你看到的，机制以后再证明。'
}
const asks: Record<Beginning, string> = {
  question: '你想弄清楚什么？', data: '想用这些资料看什么？可以留空', literature: '想从这些文献里弄清楚什么？可以留空', phenomenon: '你看到了什么？'
}
const fresh = () => ({ id: 's-' + newID().slice(0, 12), synthetic: false, kind: 'question' as Beginning, text: '', five: blankFive,
  scene: '', falsifiers: '', data: [] as Named[] })
type Draft = ReturnType<typeof fresh>

// Any of the four is enough to begin. A study that only has runs so far gets a
// start of its own in the same way.
export function Begin({ research, study, open, headed, children }: {
  research: Pick<Research, 'list' | 'unlisted' | 'read'>; study?: StudyId; open: (study: StudyId) => void; headed?: boolean; children?: ReactNode
}) {
  const name = drafts.begin(study)
  const [first] = useState(fresh)
  const [{ id, synthetic }] = useSaved<Draft>(name, first)
  const me = study ?? { id, synthetic }, at: Place = { path: 'starts', study: me, use: 'new', target: studyNode(me), form: name }
  const [draft, edit] = useDraft<Draft>(at, first)
  const write = useWrite<Start>(at, research.read)
  const bring = useImport(name, me)
  const foot = useRef<HTMLDivElement>(null)
  const mine = (s: { study: StudyId }) => studyKey(s.study) === studyKey(me)
  const lost = research.unlisted.some(mine), taken = lost || !!research.list?.some(mine)
  const wrong = !study && !/^[a-z0-9][a-z0-9-]{0,47}$/.test(me.id)
  const { kind } = draft
  // What was agreed about a file was about the study that this was going to be.
  const become = (next: Partial<StudyId>) => {
    edit(next)
    bring.reask()
  }
  const words = kind === 'question' || kind === 'phenomenon'
  const ready = !taken && !wrong && (words ? !!draft.text.trim() : kind === 'data' ? !!draft.data.length : bring.ready)
  const shut = write.shut || bring.shut
  const trouble = write.error || bring.error || !!write.waiting && !write.busy || !!bring.waiting && !bring.asking
  useEffect(() => { if (trouble) foot.current?.scrollIntoView?.({ block: 'nearest' }) }, [trouble])

  const choose = (what: 'data' | 'folder') => bring.attempt('正在读取所选文件…', async () => {
    const got = await pick(what)
    bring.setSkipped(got.skipped)
    if (got.files.length) edit({ data: [...draft.data.filter(f => !got.files.some(g => g.name === f.name)), ...got.files] })
  })
  const save = () => bring.attempt('正在保存…', async () => {
    edit({}) // the id of the study outlives the window, so that nothing is imported twice
    const was = wordsOf(name)
    const literature = kind === 'literature' ? (await bring.bring()).map(ref => ({ ref })) : null
    const made = await write.send({ base_version: unborn, kind, original: draft.text, question: kind === 'question' ? questionOf(draft.five) : null,
      phenomenon: kind === 'phenomenon' ? { scene: draft.scene, observation: '', falsifiers: lines(draft.falsifiers) } : null,
      literature, data: kind === 'data' ? draft.data : null }, { draft: [name, draft], was, done: () => bring.setSkipped([]) })
    if (made) open(made.ref.study)
  })
  const again = async () => {
    const made = await write.again()
    if (made) open(made.ref.study)
  }

  return <div className="begin" data-testid="start-begin">
    {!headed && <><h2>今天想研究什么？</h2><p>一句话就能开始，其余都可以以后补。</p></>}
    <fieldset disabled={shut}>
      <div className="ways" role="group" aria-label="从哪里开始">{(Object.keys(starting) as Beginning[]).map(k =>
        <button key={k} className="shape" data-testid={'start-kind-' + k} aria-pressed={kind === k} onClick={() => edit({ kind: k })}>
          <Gem icon={beginIcons[k]} /><b>{starting[k]}</b></button>)}</div>
      <section data-optional={!words}>
        <p className="faint">{hints[kind]}</p>
        <Field id="start-text" label={asks[kind]} area value={draft.text} set={text => edit({ text })} />
        {kind === 'question' && <details><summary>补充五栏，都可以空着</summary><FiveFields value={draft.five} set={five => edit({ five })} /></details>}
        {kind === 'phenomenon' && <details><summary>补充场景和否定条件，可以以后再写</summary><SceneFields scene={draft.scene} falsifiers={draft.falsifiers} set={edit} /></details>}
        {kind === 'data' && <>
          <div className="zones"><Pick icon="table" id="start-pick-data" name="选择资料文件" takes="可以多选" onClick={() => choose('data')} />
            <Pick icon="folder" id="start-pick-folder" name="指向既有目录" takes="连同下面各层" onClick={() => choose('folder')} /></div>
          <FileList files={draft.data} skipped={bring.skipped} />
          {!!draft.data.length && <p className="faint">共 {draft.data.length} 个文件。只登记名称、大小和摘要，不改动也不复制原文件。
            <button className="link" onClick={() => { edit({ data: [] }); bring.setSkipped([]) }}>清空</button></p>}
        </>}
        {kind === 'literature' && <><PaperRows bring={bring} next="，起点还没有建立" /><FileList files={[]} skipped={bring.skipped} /></>}
        {wrong && <p className="warning">编号只能用小写字母、数字和横线，以字母或数字开头，最多 48 个字。运行声明只认这样的编号。</p>}
        {taken && !shut && <p className="warning">{lost ? '这个编号的研究已经有起点，只是现在读不到。' : '这个编号的研究已经有起点了。'}</p>}
        <div className="nature">
          {!study && <>
            <label><input type="radio" name="nature" data-testid="start-real" checked={!draft.synthetic} onChange={() => become({ synthetic: false })} />真实研究</label>
            <label><input type="radio" name="nature" data-testid="start-synthetic" checked={draft.synthetic} onChange={() => become({ synthetic: true })} />合成样例，用来练习</label>
            <details><summary>研究编号</summary>
              <Field id="start-id" label="运行声明里写同样的编号，运行就会接到这个研究下面" value={draft.id} set={id => become({ id })} />
            </details>
          </>}
          <button className="primary" data-testid="start-save" disabled={!ready} onClick={save}>{study ? '保存起点' : '建立研究'}</button>
        </div>
      </section>
    </fieldset>
    <div ref={foot}>
      {bring.busy && !write.waiting && <p role="status" data-testid="start-busy">{bring.busy}</p>}
      {!bring.busy && <Problem>{bring.error}</Problem>}
      <Stuck bring={bring} />
      <Outcome write={write} again={again} />
    </div>
    {children}
  </div>
}
