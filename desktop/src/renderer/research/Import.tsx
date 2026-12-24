import { studyKey } from '../../api'
import { largest, type Ref, type StudyId } from '../../research'
import { Choice, Field } from '../desk/parts'
import { drop, underway } from '../desk/requests'
import { savedAs, useSaved } from '../desk/useDesk'
import { importOf, note, request, type Bringing, type Paper } from './asking'
import { Pick } from './fields'
import { heldAs, hold, useHeld } from './held'
import { basis, handleOf, importing, importPaper, pick, Undecided, type Named, type Question } from './importing'
import { useWaiting } from './writes'
import { editions, size } from './words'

const none: string[] = [], nobody: Record<string, Question> = {}, silent: Record<string, string> = {}

// useImport holds the articles that were chosen in one form until all of them are
// in the library. form is the name of its draft. What was typed and what the library
// has of them already outlives the window. The files have to be chosen again then.
export function useImport(form: string, study: StudyId) {
  const [{ papers }, store] = useSaved<Bringing>(importOf(form), { study, papers: [] })
  const [handles] = useHeld<Record<string, string>>('handles', {})
  const [asks, setAsks] = useHeld('asks.' + form, nobody)
  const [skipped, setSkipped] = useHeld('skipped.' + form, none)
  const [busy, setBusy] = useHeld('busy.' + form, '')
  const [error, setError] = useHeld('error.' + form, '')
  const [notes, setNotes] = useHeld('notes.' + form, silent)
  const waiting = useWaiting(importing(study, form))
  const now = () => savedAs<Bringing>(importOf(form))?.papers ?? []
  const setPapers = (papers: Paper[]) => store({ study, papers })
  const mine = (ref: Ref) => studyKey(ref.study) === studyKey(study)
  const done = (p: Paper) => p.done && mine(p.done.ref) && p.done.title === p.title && p.done.edition === p.edition ? p.done.ref : undefined
  // A question is about one study. In another one it was never asked.
  const question = (p: Paper) => asks[p.sha256] && studyKey(asks[p.sha256].study) === studyKey(study) ? asks[p.sha256] : undefined
  async function attempt(what: string, action: () => Promise<void>) {
    if (heldAs('busy.' + form)) return
    setBusy(what)
    setError('')
    try { await action() } catch (e) { setError((e as Error).message) } finally { setBusy('') }
  }
  const fit = (p: Paper) => !!done(p) || !!p.title.trim() && p.sha256 in handles && (!question(p) || !!question(p)!.answer)
  async function one(paper: Paper, i: number, of: number) {
    const where = '正在导入 ' + (i + 1) + ' / ' + of + ' · ' + paper.name
    try {
      const ref = done(paper) ?? await importPaper(study, form, paper, question(paper)?.answer, part => {
        note(form, paper.sha256, { part })
        setBusy(where + ' · ' + Math.floor(part * 100) + '%')
      })
      note(form, paper.sha256, { done: { ref, title: paper.title, edition: paper.edition } })
      return ref
    } catch (e) {
      if (e instanceof Undecided) {
        note(form, paper.sha256, { asked: true })
        setAsks({ ...heldAs('asks.' + form), [paper.sha256]: e.question })
      }
      const open = (e as { answered?: boolean }).answered === false
      throw Object.assign(Error(paper.name + (open ? ' 还不清楚是否导入了 · ' : ' 没有导入 · ') + (e as Error).message), { open })
    }
  }
  return {
    papers, setPapers, skipped, setSkipped, busy, error, waiting, attempt, shut: !!busy || !!waiting, question, done,
    chosen: (p: Paper) => p.sha256 in handles,
    // Other words need another decision.
    change: (p: Paper, next: Partial<Named>) => {
      note(form, p.sha256, next)
      if (asks[p.sha256]) setAsks({ ...asks, [p.sha256]: { ...asks[p.sha256], answer: undefined } })
    },
    answer: (q: Question, how: 'keep' | 'renew' | 'new', as: Named, ref?: Ref) => setAsks({ ...asks, [q.sha256]: { ...q, answer: { how, ref, of: basis(q, as) } } }),
    reask: () => setAsks(nobody),
    remove: (p: Paper) => {
      const { [p.sha256]: _, ...rest } = asks
      setAsks(rest)
      setPapers(papers.filter(x => x.sha256 !== p.sha256))
    },
    ready: !!papers.length && papers.every(fit), fit: papers.filter(fit).length, said: (p: Paper) => notes[p.sha256],
    choose: () => attempt('正在读取所选文件…', async () => {
      const got = await pick('papers'), list = got.files.filter(f => f.bytes <= largest && f.bytes), old = now()
      setSkipped([...got.skipped, ...got.files.filter(f => f.bytes > largest).map(f => f.name + ' · 超过 ' + size(largest))])
      hold('handles', { ...handles, ...Object.fromEntries(list.map(f => [f.sha256, f.handle!])) })
      // One that was chosen before goes on where it stopped, whatever its file is called now.
      setPapers([...old, ...list.filter(f => !old.some(p => p.sha256 === f.sha256)).map(f => (
        { name: f.name, bytes: f.bytes, sha256: f.sha256, kind: f.kind!, title: f.name.replace(/\.[^.]+$/, ''), edition: 'other', part: 0 }))])
    }),
    // Either all of them, for a study that begins with them, or none counts.
    async bring() {
      const refs: Ref[] = [], all = now()
      setPapers(all) // with the study that they are for
      for (const [i, paper] of all.entries()) refs.push(await one(paper, i, all.length))
      return refs
    },
    // One that fails does not keep the next from coming in. One without an answer
    // does, as it has to be asked about first.
    async each() {
      const all = now().filter(fit)
      setNotes(silent)
      setPapers(now())
      for (const [i, paper] of all.entries()) {
        try { await one(paper, i, all.length) } catch (e) {
          if ((e as { open?: boolean }).open) throw e
          setNotes({ ...heldAs('notes.' + form), [paper.sha256]: (e as Error).message })
        }
      }
    },
    // Takes those off the list that are in the library, and says how many.
    clear() {
      const all = now(), left = all.filter(p => !done(p))
      setPapers(left)
      setAsks(Object.fromEntries(Object.entries(heldAs<typeof asks>('asks.' + form) ?? {}).filter(([sha256]) => left.some(p => p.sha256 === sha256))))
      return all.length - left.length
    },
    // The step that is without an answer, once more. What comes after it follows
    // when the researcher saves.
    again: () => attempt('正在核对…', async () => { if (waiting) await request(waiting) }),
    asking: !!waiting && underway(waiting.id),
    forget: () => { if (waiting) drop(waiting.id) }
  }
}

export function PaperRows({ bring, next = '' }: { bring: ReturnType<typeof useImport>; next?: string }) {
  const { papers, change, choose, answer, shut } = bring
  return <>
    <div className="zones"><Pick icon="book" id="start-pick-papers" name="选择文献" takes="PDF、网页或纯文本 · 可以多选" onClick={choose} /></div>
    {papers.map(p => {
      const q = bring.question(p), agreed = q?.answer, title = (s: Question['there'][number]) => '《' + s.content.title + '》 · ' + (editions[s.content.edition] ?? s.content.edition) + ' · v' + s.ref.version
      return <article key={p.sha256} className="paper-row" data-testid="start-paper">
        <Field id="start-paper-title" label={'题名 · ' + p.name + ' · ' + size(p.bytes)} value={p.title} set={title => change(p, { title })} />
        <Choice id="start-paper-edition" label="版本" value={p.edition} options={editions} set={edition => change(p, { edition })} />
        <button aria-label={'不导入 ' + p.name} onClick={() => bring.remove(p)}>移除</button>
        {bring.done(p) ? <p className="faint" data-testid="start-paper-done">已经在库里{next}。</p>
          : !bring.chosen(p) && !shut && <p className="warning" role="status" data-testid="start-paper-again">{p.part > 0 ? '上次传到 ' + Math.floor(p.part * 100) + '%。' : ''}窗口关过，请重新选择这个文件，再接着导入。填过的题名和版本还在。</p>}
        {!q && bring.said(p) && <p className="lack" role="status" data-testid="start-paper-note">{bring.said(p)}</p>}
        {q && <div className="warning" role="status" data-testid={q.there.length ? 'start-paper-there' : 'start-paper-unread'}>
          {q.there.map(s => <p key={s.ref.id}>库里已经有这个文件：{title(s)}。{!agreed && <>
            <button onClick={() => {
              change(p, { title: s.content.title, edition: s.content.edition })
              answer(q, 'keep', s.content, s.ref)
            }}>用已有的</button>
            <button disabled={!p.title.trim()} onClick={() => answer(q, 'renew', p, s.ref)}>按我填的改过再导入</button></>}</p>)}
          {!!q.unread.length && <p>有 {q.unread.length} 篇文献读不到，不知道这个文件是不是已经在里面。{!agreed && !q.there.length && <button onClick={() => answer(q, 'new', p)}>确定不在里面，照样导入</button>}</p>}
          {!agreed && !q.there.length && !q.unread.length && <p>这次没有在库里找到这个文件，和问你的时候不一样。<button onClick={() => answer(q, 'new', p)}>当作新的一篇导入</button></p>}
          {agreed && <p>{agreed.how === 'keep' ? '会用库里已有的这一份，不改它。' : agreed.how === 'new' ? '会当作新的一篇导入。'
            : '会把 ' + title(q.there.find(s => s.ref.id === agreed.ref!.id)!) + ' 改成你填的题名和版本，存成 v' + (agreed.ref!.version + 1) + '。'}</p>}
        </div>}
      </article>
    })}
  </>
}

export function Stuck({ bring: { waiting, asking, busy, again, forget }, after }: { bring: ReturnType<typeof useImport>; after?: () => unknown }) {
  if (!waiting || asking || busy) return null
  return <div className="warning" role="status" data-testid="start-unanswered">
    导入文献 {waiting.names?.join('、')}{waiting.body.title ? '《' + waiting.body.title + '》' + (editions[String(waiting.body.edition)] ?? '') : ''} 没有收到答复，不知道核心是否已经接下。确认之前不能改内容。
    <button onClick={async () => { await again(); after?.() }}>用原请求再问一次</button>
    <button title="核心如果已经接下，内容仍会保存" onClick={forget}>不再追问</button>
  </div>
}
