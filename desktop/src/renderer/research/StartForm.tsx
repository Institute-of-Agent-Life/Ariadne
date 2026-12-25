import { useState } from 'react'
import { studyKey } from '../../api'
import { repeated, wanting, type Obj, type Picked, type Start, type StudyId, type Verified } from '../../research'
import { lines, Problem } from '../desk/parts'
import { studyNode } from '../treeGraph'
import { baseOf, type Place } from './asking'
import { FileList, fiveOf, FiveFields, Pick, questionOf, SceneFields, Sheet } from './fields'
import { pick } from './importing'
import { StartFacts } from './Parts'
import type { Research } from './useResearch'
import { size } from './words'
import { Conflict, drafts, markOf, nextOf, Outcome, same, useDraftOn, useWrite, type Mark } from './writes'

// The words of the start stay as they were. Everything around them can grow. start is
// what was read last, and latest the same if the latest reading got it.
export function StartForm({ study, start, latest, research, close }: { study: StudyId; start: Obj<Start>; latest?: Verified<Obj<Start>>; research: Research; close: () => void }) {
  const { content: now, ref } = start, p = now.phenomenon
  const at: Place = { path: 'starts', study, use: 'revise', target: studyNode(study), form: drafts.start(study) }
  const draft = useDraftOn(at, start, latest, () => ({ five: fiveOf(now.question), seen: p?.observation ?? '', scene: p?.scene ?? '',
    falsifiers: (p?.falsifiers ?? []).join('\n'), sure: false }),
  () => now.kind === 'phenomenon' ? { seen: p?.observation ?? '' } : {})
  const { five, seen, scene, falsifiers, sure } = draft.value
  const write = useWrite<Start>(at, research.read)
  const filled = questionOf(five), some = Object.values(filled).some(Boolean)
  const phenomenon = { scene, observation: seen, falsifiers: lines(falsifiers) }
  // A question may have been taken for what was seen. Only the researcher knows, and
  // has to say so before it counts as an observation.
  const copied = repeated(now) && seen === now.original
  const unsure = copied && !sure && !wanting({ ...phenomenon, state: 'complete' }).length
  const reread = () => void research.read(study)

  async function save() {
    if (!draft.ready || !latest) return
    const { kind, original, question, literature, data } = latest.content
    const made = await write.send({ base_version: draft.ready, kind, original, question: some || question ? filled : null,
      phenomenon: latest.content.phenomenon || [seen, scene, falsifiers].some(x => x.trim()) ? phenomenon : null,
      literature, data: data?.map(({ name, bytes, sha256 }) => ({ name, bytes, sha256 })) ?? null }, { draft: draft.source })
    if (made) close()
  }
  return <Sheet crumb="研究的起点" title={now.original || research.list?.find(s => studyKey(s.study) === studyKey(study))?.text || study.id} close={close}>
    {!draft.stale && <section><h3>{latest ? '现在的起点' : '之前读到的起点'} · v{ref.version}</h3><StartFacts start={now} brief /><p className="faint">原话不改写。要换个说法，回到树上另记一条想法。</p></section>}
    <Conflict draft={draft} now={latest} reread={reread}><h3>现在的起点 · v{ref.version}</h3><StartFacts start={now} full /></Conflict>
    <fieldset disabled={write.shut}>
      <section><h3>现象</h3><SceneFields seen={now.kind === 'phenomenon' ? undefined : seen} scene={scene} falsifiers={falsifiers} set={draft.edit} />
        {copied && <label className="warning" data-testid="start-copied"><input type="checkbox" data-testid="start-sure" checked={sure} onChange={e => draft.edit({ sure: e.target.checked })} />
          「你看到了什么」和原话一样。原话如果是一个问题，请改写成看到的事；如果这就是你看到的，请勾选确认。</label>}</section>
      <section><h3>问题的五栏</h3><FiveFields value={five} set={five => draft.edit({ five })} /></section>
      <div className="save"><button className="primary" data-testid="start-revise" disabled={!draft.ready || unsure} onClick={save}>保存成{nextOf(draft)}</button>
        {unsure && <span className="faint">还差：确认看到了什么</span>}</div>
    </fieldset>
    <Outcome write={write} again={async () => { if (await write.again()) close() }} />
    <MoreFiles study={study} latest={latest} research={research} added={(was, made) => { if (same(draft.base, was)) draft.rebase(made.ref) }} />
  </Sheet>
}

interface Chosen extends Picked { base?: Mark; agreed?: string }
const nothing: Chosen = { files: [], skipped: [] }
const print = (f: { bytes: number; sha256: string }) => size(f.bytes) + ' · 摘要 ' + f.sha256.slice(0, 8)

// Files are chosen while a version is on screen, and add to that one. If there is
// another by then, or one of them takes the place of a file with the same name, the
// researcher sees both before anything is sent.
function MoreFiles({ study, latest, research, added }: { study: StudyId; latest?: Verified<Obj<Start>>; research: Research; added: (was: Mark, made: Obj<Start>) => void }) {
  const at: Place = { path: 'starts/' + study.id + '/files', study, use: 'files', target: studyNode(study), form: '' }
  const write = useWrite<Start>(at, research.read)
  const [picked, setPicked] = useState(nothing)
  const [trouble, setTrouble] = useState('')
  const [reading, setReading] = useState(false)
  const files = write.waiting ? write.waiting.body.files as Picked['files'] : picked.files
  const base = baseOf(latest, at), chosen = !!picked.files.length && !write.waiting
  const moved = chosen && !!latest && !!picked.base && !same(picked.base, latest.ref)
  const swaps = chosen ? (latest?.content.data ?? []).flatMap(old => {
    const next = picked.files.find(f => f.name === old.name)
    return next && next.sha256 !== old.sha256 ? [{ old, next }] : []
  }) : []
  const seen = latest && JSON.stringify(latest.ref), asks = (moved || !!swaps.length) && picked.agreed !== seen
  async function choose(kind: 'data' | 'folder') {
    setReading(true)
    setTrouble('')
    try { setPicked({ ...await pick(kind), base: latest && markOf(latest.ref) }) } catch (e) { setTrouble((e as Error).message) } finally { setReading(false) }
  }
  async function add() {
    if (!base || !latest || asks) return
    const made = await write.send({ base_version: base, files: picked.files }, { names: picked.files.map(f => f.name), done: () => setPicked(nothing) })
    // The files are a version of their own, and leave what is typed above as it is.
    if (made?.ref.version === base + 1) added(latest.ref, made)
  }
  return <section>
    <h3>再登记资料</h3>
    <fieldset disabled={write.shut || reading || !base}>
      <div className="zones"><Pick icon="table" id="start-pick-data" name="选择资料文件" takes="可以多选" onClick={() => choose('data')} />
        <Pick icon="folder" id="start-pick-folder" name="指向既有目录" takes="连同下面各层" onClick={() => choose('folder')} /></div>
      <FileList files={files} skipped={picked.skipped} />
      {base && asks && <div className="warning" role="status" data-testid="start-files-outdated">
        {moved && <p>你选文件时起点是 v{picked.base!.version}，现在已经是 v{latest!.ref.version}。</p>}
        {swaps.length ? <><p>登记之后，v{latest!.ref.version} 里这 {swaps.length} 个同名文件的记录会换成你选的：</p>
          <ul>{swaps.map(({ old, next }) => <li key={old.name}><b>{old.name}</b> 现在 {print(old)} → 换成 {print(next)}</li>)}</ul></> : <p>你选的文件会加在 v{latest!.ref.version} 上，不换掉已有的文件。</p>}
        <button onClick={() => setPicked({ ...picked, agreed: seen })}>看过了，按我选的登记</button>
      </div>}
      {!!files.length && <button className="primary" data-testid="start-add-files" disabled={asks} onClick={add}>登记这 {files.length} 个文件</button>}
    </fieldset>
    {!base && !write.waiting && <p className="warning" role="alert" data-testid="start-files-unread">现在读不到最新的起点。{chosen && '选过的文件还留着，'}读到之前不能登记。 <button onClick={() => void research.read(study)}>重读</button></p>}
    {reading && <p role="status">正在读取所选文件…</p>}
    <Problem>{trouble}</Problem>
    <Outcome write={write} again={async () => {
      const was = write.waiting!.body.base_version as number, made = await write.again()
      if (made?.ref.version === was + 1) added({ version: was }, made)
    }} />
  </section>
}
