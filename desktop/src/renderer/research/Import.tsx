import { studyKey } from '../../api'
import { largest, type Ref, type StudyId } from '../../research'
import { Choice, Field } from '../desk/parts'
import { ask, drop, underway, useUnanswered } from '../desk/requests'
import { Pick } from './fields'
import { brings, heldAs, importPaper, pick, Undecided, useHeld, type Paper } from './importing'
import { settled, studyOf } from './writes'
import { editions, size } from './words'

const none: never[] = []

// useImport holds the articles that were chosen in one form until all of them are
// in the library. name is that of the form.
export function useImport(name: string, study: StudyId) {
  const [papers, setPapers] = useHeld<Paper[]>('papers.' + name, none)
  const [skipped, setSkipped] = useHeld<string[]>('skipped.' + name, none)
  const [busy, setBusy] = useHeld('busy.' + name, '')
  const [error, setError] = useHeld('error.' + name, '')
  const waiting = useUnanswered().find(k => brings(k) && studyKey(studyOf(k)) === studyKey(study))
  const change = (paper: Paper, next: Partial<Paper>) =>
    setPapers((heldAs<Paper[]>('papers.' + name) ?? none).map(p => p.sha256 === paper.sha256 ? { ...p, ...next } : p))
  async function attempt(what: string, action: () => Promise<void>) {
    if (heldAs('busy.' + name)) return
    setBusy(what)
    setError('')
    try { await action() } catch (e) { setError((e as Error).message) } finally { setBusy('') }
  }
  const fit = (p: Paper) => !!p.title.trim() && (!!p.answer || !p.there && !p.unread)
  async function one(paper: Paper, i: number, of: number) {
    const where = '正在导入 ' + (i + 1) + ' / ' + of + ' · ' + paper.name
    try {
      return await importPaper(study, paper, part => setBusy(where + ' · ' + Math.floor(part * 100) + '%'))
    } catch (e) {
      if (e instanceof Undecided) change(paper, { there: undefined, unread: undefined, answer: undefined, ...e.about })
      const open = (e as { answered?: boolean }).answered === false
      throw Object.assign(Error(paper.name + (open ? ' 还不清楚是否导入了 · ' : ' 没有导入 · ') + (e as Error).message), { open })
    }
  }
  return {
    papers, setPapers, change, skipped, setSkipped, busy, error, waiting, attempt, shut: !!busy || !!waiting,
    ready: !!papers.length && papers.every(fit), fit: papers.filter(fit).length,
    choose: () => attempt('正在读取所选文件…', async () => {
      const got = await pick('papers'), list = got.files.filter(f => f.bytes <= largest && f.bytes)
      setSkipped([...got.skipped, ...got.files.filter(f => f.bytes > largest).map(f => f.name + ' · 超过 ' + size(largest))])
      setPapers([...papers.filter(p => !list.some(f => f.sha256 === p.sha256)), ...list.map(f => ({ ...f, title: f.name.replace(/\.[^.]+$/, ''), edition: 'other' }))])
    }),
    // Either all of them, for a study that begins with them, or none counts.
    async bring() {
      const refs: Ref[] = []
      for (const [i, paper] of papers.entries()) refs.push(await one(paper, i, papers.length))
      return refs
    },
    // One that fails does not keep the next from coming in. One without an answer
    // does, as it has to be asked about first.
    async each() {
      const list = papers.filter(fit)
      let done = 0
      for (const [i, paper] of list.entries()) {
        change(paper, { note: undefined })
        try {
          await one(paper, i, list.length)
          done++
          setPapers((heldAs<Paper[]>('papers.' + name) ?? none).filter(p => p.sha256 !== paper.sha256))
        } catch (e) {
          if ((e as { open?: boolean }).open) throw e
          change(paper, { note: (e as Error).message })
        }
      }
      return done
    },
    // The step that is without an answer, once more. What comes after it follows
    // when the researcher saves.
    again: () => attempt('正在核对…', async () => {
      if (!waiting) return
      await ask(waiting)
      settled(waiting)
    }),
    asking: !!waiting && underway(waiting.id),
    forget: () => { if (waiting) drop(waiting.id) }
  }
}

export function PaperRows({ bring: { papers, setPapers, change, choose } }: { bring: ReturnType<typeof useImport> }) {
  return <>
    <div className="zones"><Pick icon="book" id="start-pick-papers" name="选择文献" takes="PDF、网页或纯文本 · 可以多选" onClick={choose} /></div>
    {papers.map(p => <article key={p.sha256} className="paper-row" data-testid="start-paper">
      <Field id="start-paper-title" label={'题名 · ' + p.name + ' · ' + size(p.bytes)} value={p.title} set={title => change(p, { title })} />
      <Choice id="start-paper-edition" label="版本" value={p.edition} options={editions} set={edition => change(p, { edition })} />
      <button aria-label={'不导入 ' + p.name} onClick={() => setPapers(papers.filter(x => x !== p))}>移除</button>
      {p.note && !p.there && !p.unread && <p className="lack" role="status" data-testid="start-paper-note">{p.note}</p>}
      {p.there && <div className="warning" role="status" data-testid="start-paper-there">
        库里已经有这个文件：《{p.there.content.title}》 · {editions[p.there.content.edition] ?? p.there.content.edition} · v{p.there.ref.version}。
        {p.answer ? <p>会把这一份改成你填的题名和版本，存成 v{p.there.ref.version + 1}。</p> : <>
          <button onClick={() => change(p, { title: p.there!.content.title, edition: p.there!.content.edition, there: undefined })}>用已有的</button>
          <button disabled={!p.title.trim()} onClick={() => change(p, { answer: 'renew' })}>按我填的改过再导入</button></>}
      </div>}
      {!!p.unread && <div className="warning" role="status" data-testid="start-paper-unread">有 {p.unread} 篇文献读不到，不知道这个文件是不是已经在里面。
        {p.answer ? <p>会当作新的一篇导入。</p> : <button onClick={() => change(p, { answer: 'new' })}>确定不在里面，照样导入</button>}</div>}
    </article>)}
  </>
}

export function Stuck({ bring: { waiting, asking, busy, again, forget } }: { bring: ReturnType<typeof useImport> }) {
  if (!waiting || asking || busy) return null
  return <div className="warning" role="status" data-testid="start-unanswered">
    导入文献 {waiting.names?.join('、')}{waiting.body.title ? '《' + waiting.body.title + '》' + (editions[String(waiting.body.edition)] ?? '') : ''} 没有收到答复，不知道核心是否已经接下。确认之前不能改内容。
    <button onClick={again}>用原请求再问一次</button>
    <button title="核心如果已经接下，内容仍会保存" onClick={forget}>不再追问</button>
  </div>
}
