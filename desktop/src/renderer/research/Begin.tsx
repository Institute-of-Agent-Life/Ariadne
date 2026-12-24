import { useState, type ReactNode } from 'react'
import { studyKey } from '../../api'
import { largest, starting, type Beginning, type Named, type Start, type StudyId } from '../../research'
import { Choice, Field, lines } from '../desk/parts'
import { newID } from '../desk/requests'
import { useSaved } from '../desk/useDesk'
import { Gem } from '../treeNode'
import { blankFive, FileList, FiveFields, Pick, questionOf, SceneFields } from './fields'
import { importPaper, pick, type Paper } from './importing'
import type { Research } from './useResearch'
import { drafts, Outcome, useWrite } from './writes'
import { beginIcons, editions, size } from './words'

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
  research: Pick<Research, 'list' | 'unlisted'>; study?: StudyId; open: (study: StudyId) => void; headed?: boolean; children?: ReactNode
}) {
  const [draft, setDraft] = useSaved<Draft>(study ? drafts.start(study) : drafts.begin, fresh())
  const [papers, setPapers] = useState<Paper[]>([])
  const [skipped, setSkipped] = useState<string[]>([])
  const [busy, setBusy] = useState('')
  const me = study ?? { id: draft.id, synthetic: draft.synthetic }
  const write = useWrite<Start>('starts', me)
  const edit = (next: Partial<Draft>) => setDraft({ ...draft, ...next })
  const mine = (s: { study: StudyId }) => studyKey(s.study) === studyKey(me)
  const lost = research.unlisted.some(mine), taken = lost || !!research.list?.some(mine)
  const wrong = !/^[a-z0-9][a-z0-9._-]{0,63}$/.test(me.id) && !study
  const { kind } = draft
  const words = kind === 'question' || kind === 'phenomenon'
  const ready = !taken && !wrong && (words ? !!draft.text.trim() : kind === 'data' ? !!draft.data.length : !!papers.length && papers.every(p => p.title.trim()))
  const shut = !!busy || !!write.waiting

  async function attempt(what: string, action: () => Promise<void>) {
    setBusy(what)
    write.setError('')
    try { await action() } catch (e) { write.setError((e as Error).message) } finally { setBusy('') }
  }
  const choose = (what: 'data' | 'folder' | 'papers') => attempt('正在读取所选文件…', async () => {
    const got = await pick(what)
    const big = got.files.filter(f => what === 'papers' && f.bytes > largest)
    setSkipped([...got.skipped, ...big.map(f => f.name + ' · 超过 ' + size(largest))])
    if (what === 'papers') {
      const list = got.files.filter(f => f.bytes <= largest && f.bytes)
      setPapers(old => [...old.filter(p => !list.some(f => f.sha256 === p.sha256)),
        ...list.map(f => ({ ...f, title: f.name.replace(/\.[^.]+$/, ''), edition: 'other' }))])
    } else if (got.files.length) edit({ data: [...draft.data.filter(f => !got.files.some(g => g.name === f.name)), ...got.files] })
  })
  const save = () => attempt('正在保存…', async () => {
    edit({}) // the id of the study outlives the window, so that nothing is imported twice
    const literature = []
    if (kind === 'literature' && !write.waiting) {
      for (const [i, paper] of papers.entries()) {
        const where = '正在导入 ' + (i + 1) + ' / ' + papers.length + ' · ' + paper.name
        try {
          literature.push({ ref: await importPaper(me, paper, part => setBusy(where + ' · ' + Math.floor(part * 100) + '%')) })
        } catch (e) { throw Error(paper.name + ' 没有导入 · ' + (e as Error).message) }
      }
    }
    const made = await write.send({ base_version: 0, kind, original: draft.text, question: kind === 'question' ? questionOf(draft.five) : null,
      phenomenon: kind === 'phenomenon' ? { scene: draft.scene, observation: '', falsifiers: lines(draft.falsifiers) } : null,
      literature: kind === 'literature' ? literature : null, data: kind === 'data' ? draft.data : null })
    if (!made) return
    setPapers([])
    open(made.ref.study)
  })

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
        {kind === 'phenomenon' && <details><summary>补充场景和否定条件，可以以后再写</summary><SceneFields {...draft} set={edit} /></details>}
        {kind === 'data' && <>
          <div className="zones"><Pick icon="table" id="start-pick-data" name="选择资料文件" takes="可以多选" onClick={() => choose('data')} />
            <Pick icon="folder" id="start-pick-folder" name="指向既有目录" takes="连同下面各层" onClick={() => choose('folder')} /></div>
          <FileList files={draft.data} skipped={skipped} />
          {!!draft.data.length && <p className="faint">共 {draft.data.length} 个文件。只登记名称、大小和摘要，不改动也不复制原文件。
            <button className="link" onClick={() => { edit({ data: [] }); setSkipped([]) }}>清空</button></p>}
        </>}
        {kind === 'literature' && <>
          <div className="zones"><Pick icon="book" id="start-pick-papers" name="选择文献" takes="PDF、网页或纯文本 · 可以多选" onClick={() => choose('papers')} /></div>
          {papers.map(p => <article key={p.sha256} className="paper-row" data-testid="start-paper">
            <Field id="start-paper-title" label={'题名 · ' + p.name + ' · ' + size(p.bytes)} value={p.title}
              set={title => setPapers(papers.map(x => x === p ? { ...x, title } : x))} />
            <Choice id="start-paper-edition" label="版本" value={p.edition} options={editions}
              set={edition => setPapers(papers.map(x => x === p ? { ...x, edition } : x))} />
            <button aria-label={'不导入 ' + p.name} onClick={() => setPapers(papers.filter(x => x !== p))}>移除</button>
          </article>)}
          <FileList files={[]} skipped={skipped} />
        </>}
        {wrong && <p className="warning">编号只能用小写字母、数字、点、横线和下划线，以字母或数字开头。</p>}
        {taken && !shut && <p className="warning">{lost ? '这个编号的研究已经有起点，只是现在读不到。' : '这个编号的研究已经有起点了。'}</p>}
        <div className="nature">
          {!study && <>
            <label><input type="radio" name="nature" data-testid="start-real" checked={!draft.synthetic} onChange={() => edit({ synthetic: false })} />真实研究</label>
            <label><input type="radio" name="nature" data-testid="start-synthetic" checked={draft.synthetic} onChange={() => edit({ synthetic: true })} />合成样例，用来练习</label>
            <details><summary>研究编号</summary>
              <Field id="start-id" label="运行声明里写同样的编号，运行就会接到这个研究下面" value={draft.id} set={id => edit({ id })} />
            </details>
          </>}
          <button className="primary" data-testid="start-save" disabled={!ready} onClick={save}>{study ? '保存起点' : '建立研究'}</button>
        </div>
      </section>
    </fieldset>
    {busy && <p role="status" data-testid="start-busy">{busy}</p>}
    {!busy && <Outcome write={write} again={save} />}
    {children}
  </div>
}

