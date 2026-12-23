import { useState } from 'react'
import { studyKey } from '../../api'
import type { Obj, Picked, Start, StudyId } from '../../research'
import { lines, Problem } from '../desk/parts'
import { FileList, fiveOf, FiveFields, Pick, questionOf, SceneFields, Sheet } from './fields'
import { pick } from './importing'
import { StartFacts } from './Parts'
import type { Research } from './useResearch'
import { drafts, Outcome, Outdated, useDraftOn, useWrite } from './writes'

// The words of the start stay as they were. Everything around them can grow.
export function StartForm({ study, start, research, close }: { study: StudyId; start: Obj<Start>; research: Research; close: () => void }) {
  const { content: now, ref } = start
  const draft = useDraftOn(drafts.start(study), ref.version, () => ({ five: fiveOf(now.question), scene: now.phenomenon?.scene ?? '',
    falsifiers: (now.phenomenon?.falsifiers ?? []).join('\n') }))
  const { five, scene, falsifiers } = draft.value
  const [picked, setPicked] = useState<Picked>({ files: [], skipped: [] })
  const [trouble, setTrouble] = useState('')
  const [reading, setReading] = useState(false)
  const write = useWrite<Start>('starts', study)
  const more = useWrite<Start>('starts/' + study.id + '/files', study)
  const filled = questionOf(five), some = Object.values(filled).some(Boolean)

  async function save() {
    const p = now.phenomenon, seen = scene.trim() || falsifiers.trim() || p
    const made = await write.send({ base_version: ref.version, kind: now.kind, original: now.original,
      question: some || now.question ? filled : null,
      phenomenon: seen ? { scene, observation: p?.observation ?? '', falsifiers: lines(falsifiers) } : null,
      literature: now.literature, data: now.data?.map(({ name, bytes, sha256 }) => ({ name, bytes, sha256 })) ?? null })
    if (made) await research.read(study).then(close)
  }
  async function choose(kind: 'data' | 'folder') {
    setReading(true)
    setTrouble('')
    try { setPicked(await pick(kind)) } catch (e) { setTrouble((e as Error).message) } finally { setReading(false) }
  }
  async function add() {
    const made = await more.send({ base_version: ref.version, files: picked.files })
    if (!made) return
    setPicked({ files: [], skipped: [] })
    // The files are a version of their own, and leave what is typed above as it is.
    if (!draft.stale) draft.rebase(made.ref.version)
    await research.read(study)
  }
  const shut = !!write.waiting || !!more.waiting
  return <Sheet crumb="研究的起点" title={now.original || research.list?.find(s => studyKey(s.study) === studyKey(study))?.text || study.id} close={close}>
    <section><h3>现在的起点 · v{ref.version}</h3><StartFacts start={now} brief={!draft.stale} /><p className="faint">原话不改写。要换个说法，回到树上另记一条想法。</p></section>
    <Outdated draft={draft} latest={ref.version} />
    <fieldset disabled={shut}>
      <section><h3>现象</h3><SceneFields scene={scene} falsifiers={falsifiers} set={draft.edit} /></section>
      <section><h3>问题的五栏</h3><FiveFields value={five} set={five => draft.edit({ five })} /></section>
      <div className="save"><button className="primary" data-testid="start-revise" disabled={draft.stale} onClick={save}>保存成 v{ref.version + 1}</button></div>
    </fieldset>
    <Outcome write={write} again={save} />
    <section>
      <h3>再登记资料</h3>
      <fieldset disabled={shut || reading}>
        <div className="zones"><Pick icon="table" id="start-pick-data" name="选择资料文件" takes="可以多选" onClick={() => choose('data')} />
          <Pick icon="folder" id="start-pick-folder" name="指向既有目录" takes="连同下面各层" onClick={() => choose('folder')} /></div>
        <FileList {...picked} />
        {!!picked.files.length && <button className="primary" data-testid="start-add-files" onClick={add}>登记这 {picked.files.length} 个文件</button>}
      </fieldset>
      {reading && <p role="status">正在读取所选文件…</p>}
      <Problem>{trouble}</Problem>
      <Outcome write={more} again={add} />
    </section>
  </Sheet>
}
