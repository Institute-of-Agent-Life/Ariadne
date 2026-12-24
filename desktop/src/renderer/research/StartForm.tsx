import { useState } from 'react'
import { studyKey } from '../../api'
import type { Obj, Picked, Start, StudyId } from '../../research'
import { lines, Problem } from '../desk/parts'
import { useUnanswered } from '../desk/requests'
import { FileList, fiveOf, FiveFields, Pick, questionOf, SceneFields, Sheet } from './fields'
import { pick } from './importing'
import { StartFacts } from './Parts'
import type { Research } from './useResearch'
import { drafts, Outcome, Outdated, useDraftOn, useWrite } from './writes'

const nothing: Picked = { files: [], skipped: [] }

// The words of the start stay as they were. Everything around them can grow.
export function StartForm({ study, start, research, close }: { study: StudyId; start: Obj<Start>; research: Research; close: () => void }) {
  const { content: now, ref } = start, p = now.phenomenon
  const name = drafts.start(study)
  // A question may have been taken for what was seen. It is asked for again.
  const own = now.kind === 'phenomenon' || p?.observation !== now.original
  const draft = useDraftOn(name, ref.version, () => ({ five: fiveOf(now.question), seen: own ? p?.observation ?? '' : '', scene: p?.scene ?? '',
    falsifiers: (p?.falsifiers ?? []).join('\n') }), useUnanswered().find(k => k.draft?.name === name))
  const { five, seen, scene, falsifiers } = draft.value
  const [picked, setPicked] = useState(nothing)
  const [trouble, setTrouble] = useState('')
  const [reading, setReading] = useState(false)
  const write = useWrite<Start>('starts', study, research.read)
  const more = useWrite<Start>('starts/' + study.id + '/files', study, research.read)
  const filled = questionOf(five), some = Object.values(filled).some(Boolean)
  const files = more.waiting ? more.waiting.body.files as Picked['files'] : picked.files

  async function save() {
    const made = await write.send({ base_version: draft.base, kind: now.kind, original: now.original,
      question: some || now.question ? filled : null,
      phenomenon: p || [seen, scene, falsifiers].some(x => x.trim()) ? { scene, observation: seen, falsifiers: lines(falsifiers) } : null,
      literature: now.literature, data: now.data?.map(({ name, bytes, sha256 }) => ({ name, bytes, sha256 })) ?? null }, { draft: draft.source })
    if (made) close()
  }
  async function choose(kind: 'data' | 'folder') {
    setReading(true)
    setTrouble('')
    try { setPicked(await pick(kind)) } catch (e) { setTrouble((e as Error).message) } finally { setReading(false) }
  }
  async function add() {
    const made = await more.send({ base_version: ref.version, files: picked.files }, { names: picked.files.map(f => f.name), done: () => setPicked(nothing) })
    // The files are a version of their own, and leave what is typed above as it is.
    if (made?.ref.version === ref.version + 1 && draft.base === ref.version) draft.rebase(made.ref.version)
  }
  const shut = write.shut || more.shut
  return <Sheet crumb="研究的起点" title={now.original || research.list?.find(s => studyKey(s.study) === studyKey(study))?.text || study.id} close={close}>
    <section><h3>现在的起点 · v{ref.version}</h3><StartFacts start={now} brief={!draft.stale} full={draft.stale} /><p className="faint">原话不改写。要换个说法，回到树上另记一条想法。</p></section>
    <Outdated draft={draft} latest={ref.version} />
    <fieldset disabled={shut}>
      <section><h3>现象</h3><SceneFields seen={now.kind === 'phenomenon' ? undefined : seen} scene={scene} falsifiers={falsifiers} set={draft.edit} /></section>
      <section><h3>问题的五栏</h3><FiveFields value={five} set={five => draft.edit({ five })} /></section>
      <div className="save"><button className="primary" data-testid="start-revise" disabled={draft.stale} onClick={save}>保存成 v{draft.base + 1}</button></div>
    </fieldset>
    <Outcome write={write} again={save} />
    <section>
      <h3>再登记资料</h3>
      <fieldset disabled={shut || reading}>
        <div className="zones"><Pick icon="table" id="start-pick-data" name="选择资料文件" takes="可以多选" onClick={() => choose('data')} />
          <Pick icon="folder" id="start-pick-folder" name="指向既有目录" takes="连同下面各层" onClick={() => choose('folder')} /></div>
        <FileList files={files} skipped={picked.skipped} />
        {!!files.length && <button className="primary" data-testid="start-add-files" onClick={add}>登记这 {files.length} 个文件</button>}
      </fieldset>
      {reading && <p role="status">正在读取所选文件…</p>}
      <Problem>{trouble}</Problem>
      <Outcome write={more} again={add} />
    </section>
  </Sheet>
}
