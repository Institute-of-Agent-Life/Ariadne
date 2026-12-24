import { useEffect, useRef, useState } from 'react'
import { api } from '../../api'
import { longestQuote, type Cell, type Excerpt, type PageText, type Paper, type Passage, type Quoted, type Span, shaped, wholePage } from '../../library'
import type { Ref } from '../../research'
import { Field, Problem } from '../desk/parts'
import { newID } from '../desk/requests'
import { useSaved } from '../desk/useDesk'
import { Act } from '../research/fields'
import { editions } from '../research/words'
import { noteKey } from '../treeGraph'
import { unborn } from '../research/asking'
import { about, drafts, Outcome, useWrite, version } from '../research/writes'
import { Missing, passageMark, PassageCard, type Go } from './bits'
import { length, lineOf, pieces, places, selected, slice, tables } from './text'
import type { Library } from './useLibrary'

// What the researcher is about to keep. A quote that stands nowhere can be kept
// too: the core says that it does not match, and nothing may rest on it.
interface Pick { paragraph: number; cell?: Cell; quote: string; span?: Span }
const blank: Pick = { paragraph: 0, quote: '' }

export function Reader({ lib, at, page: first = 1, go }: { lib: Library; at: Ref; page?: number; go: Go }) {
  const paper = lib.sources.find(s => s.ref.id === at.id)
  // A passage can cite an older version of the record, and its file.
  const [n, setN] = useState(first), [got, setGot] = useState<PageText>(), [image, setImage] = useState<string>()
  const [error, setError] = useState(''), [view, setView] = useState<'text' | 'image'>('text')
  const [picked, setPicked] = useState<Pick>(blank)
  const turn = useRef(0)
  // One sentence at a time, whatever page is open. Until it is answered the pages
  // can be turned and nothing else can be marked.
  const write = useWrite<Passage>({ path: 'library/passages', study: lib.study, use: 'new', target: noteKey(lib.study, 'source', at.id), form: drafts.about(lib.study, 'passage', at.id + '.' + at.version) }, () => lib.reload('passages'))
  async function load(page: number) {
    const mine = ++turn.current
    setN(page)
    setGot(undefined)
    setImage(undefined)
    setPicked(blank)
    setError('')
    const path = 'library/sources/' + encodeURIComponent(at.id) + '/pages/' + page + '?' + about(lib.study) + '&part='
    try {
      const next = await api<PageText>(path + 'text&version=' + at.version)
      if (mine !== turn.current) return
      if (!wholePage(next)) throw Error('这一页的内容缺了必要的部分')
      setGot(next)
      const none = next.page.text === 'none'
      setView(none ? 'image' : 'text')
      if (paper?.content.file.kind !== 'pdf') return
      const { png } = await api<{ png: string }>(path + 'image&version=' + at.version)
      if (mine === turn.current) setImage(png)
    } catch (e) {
      if (mine === turn.current) setError((e as Error).message)
    }
  }
  useEffect(() => { void load(first); return () => { turn.current++ } }, [at.id, at.version])
  const back = <Act icon="undo" id="lib-shut" onClick={() => go({ tab: 'papers' })}>回文献列表</Act>
  const title = paper?.content.title ?? '没有读到的文献 ' + at.id
  if (!got) return <><div className="bar">{back}<b>{title}</b></div>
    {error ? <div className="warning" role="alert" data-testid="lib-page-unread"><b>这一页没有读到</b> · {error}<p>文献还在资料库里，但现在不能显示，也不能从这里标段落。</p><button onClick={() => void load(n)}>重新读取</button></div>
      : <p role="status">正在读取第 {n} 页…</p>}</>
  const none = got.page.text === 'none', mine = lib.passages.filter(q => q.content.source.id === at.id && q.content.loc.page === n)
  return <>
    <Missing lib={lib} of={['passages']} />
    <div className="bar">{back}<b title={title}>{title}</b>{paper && <small>{editions[paper.content.edition] ?? paper.content.edition}{lib.study.synthetic && ' · 合成'}</small>}<span className="gap" />
      {image && !none && <span className="picks" role="group" aria-label="看哪一面"><button aria-pressed={view === 'text'} onClick={() => setView('text')}>文字</button><button aria-pressed={view === 'image'} data-testid="lib-image" onClick={() => setView('image')}>原页</button></span>}
      <button data-testid="lib-prev" aria-label="上一页" disabled={n <= 1} onClick={() => void load(n - 1)}>‹</button>
      <span data-testid="lib-page">第 {n} / {got.pages} 页</span>
      <button data-testid="lib-next" aria-label="下一页" disabled={n >= got.pages} onClick={() => void load(n + 1)}>›</button></div>
    <Problem>{error && '原页图没有读到 · ' + error}</Problem>
    <div className="reader">
      <section className="sheetpage" data-testid="lib-page-text">
        {view === 'image' ? image ? <img src={'data:image/png;base64,' + image} alt={title + ' 第 ' + n + ' 页的原页图'} /> : !error && <p role="status">正在读取原页图…</p>
          : <Text got={got} n={n} marked={mine} picked={picked} pick={write.shut ? undefined : setPicked} />}
      </section>
      <div>
        <Mark key={n} lib={lib} write={write} source={paper && paper.ref.version === at.version ? paper.ref : at} paper={paper} got={got} n={n} picked={picked} pick={setPicked} />
        <section data-testid="lib-page-passages"><h3>这一页的摘录</h3>
          {!mine.length && <p className="faint">还没有。选一句，再按保存。</p>}
          {mine.map(q => <PassageCard key={q.ref.id} q={q} lib={lib} />)}
        </section>
      </div>
    </div>
  </>
}

function Text({ got, n, marked, picked, pick }: { got: PageText; n: number; marked: Quoted[]; picked: Pick; pick?: (p: Pick) => void }) {
  const list = got.page.paragraphs ?? []
  const boxes = tables(n === 1 ? got.cells ?? [] : [])
  // A passage may come from another file that this source had before. It is marked
  // only where its words stand.
  return <>
    <p className="faint">拖选一句，或点段落左边的编号选整段。有底色的是已经标过的。</p>
    {list.map((p, i) => {
      const at = i + 1
      const marks = marked.filter(q => q.content.loc.paragraph === at && !q.content.loc.table && q.content.check === 'ok' && slice(p.text, q.content.span) === q.content.quote).map(q => ({ span: q.content.span, id: q.ref.id }))
      const now = picked.paragraph === at && !picked.cell && picked.span ? [{ span: picked.span, id: '' }] : []
      const choose = () => pick?.({ paragraph: at, quote: p.text, span: [0, length(p.text)] })
      return <div className="para" key={at}>
        <button aria-label={'选第 ' + at + ' 段'} aria-pressed={picked.paragraph === at && !picked.cell} data-testid={'lib-paragraph-' + at} disabled={!pick} onClick={choose}>{at}</button>
        <p onMouseUp={e => { const s = selected(e.currentTarget); if (s) pick?.({ paragraph: at, ...s }) }}>{pieces(p.text, [...marks, ...now]).map((x, j) =>
          x.ids.length ? <mark key={j} data-now={x.ids.includes('')}>{x.text}</mark> : x.text)}</p>
      </div>
    })}
    {boxes.map(({ table, rows }) => <div className="scroll" key={table}><p><small>表 {table} · 点一格就连同行名和列名一起记下</small></p><table data-testid={'lib-table-' + table}>
      <thead><tr><th />{rows[0]?.map(c => <th key={c.col}>{c.col_header}</th>)}</tr></thead>
      <tbody>{rows.map(row => <tr key={row[0].row}><th>{row[0].row_header}</th>{row.map(c => <td key={c.col}><button data-testid={'lib-cell-' + table + '-' + c.row + '-' + c.col}
        aria-label={c.row_header + '，' + c.col_header + '，' + c.text} aria-pressed={picked.cell === c} data-kept={marked.some(q => q.content.check === 'ok' && q.content.loc.table?.table === table && q.content.loc.table.row === c.row && q.content.loc.table.col === c.col && q.content.quote === c.text)} disabled={!pick || !c.text} onClick={() => pick?.({ paragraph: 0, cell: c, quote: c.text, span: [0, length(c.text)] })}>{c.text || '空'}</button>
        {c.unsure && <small className="lack">位置不清楚</small>}</td>)}</tr>)}</tbody></table></div>)}
    {!list.length && !boxes.length && <p className="lack">这一页没有文字。</p>}
  </>
}

const spanOf = (text: string, part: string, near?: Span): Span | null => places(text, part).find(s => !near || s[0] >= near[0] && s[1] <= near[1]) ?? null

function Mark({ lib, write, source, paper, got, n, picked, pick }: { lib: Library; write: ReturnType<typeof useWrite<Passage>>; source: Ref; paper?: Paper; got: PageText; n: number; picked: Pick; pick: (next: (old: Pick) => Pick) => void }) {
  // What was copied from a picture serves for the next sentence too.
  const [text, setText] = useSaved(drafts.about(lib.study, 'copied', source.id + '.' + source.version + '.' + n), '')
  const [table, setTable] = useState(false)
  const [head, setHead] = useState({ row: '', col: '', number: '1', sure: false })
  const [kept, setKept] = useState<Quoted>()
  const none = got.page.text === 'none'
  const sent = write.waiting?.body as unknown as Excerpt | undefined
  const paragraph = none ? text : picked.cell?.text ?? got.page.paragraphs?.[picked.paragraph - 1]?.text ?? ''
  const { quote } = picked, found = places(paragraph, quote)
  const span = picked.span && found.some(s => s[0] === picked.span![0]) ? picked.span : found[0]
  const long = length(quote) > longestQuote
  const line = !none && span && got.page.paragraphs?.[picked.paragraph - 1] ? lineOf(got.page.paragraphs[picked.paragraph - 1], span[0]) : undefined
  const label = table && !picked.cell && head.row.trim() ? spanOf(paragraph, head.row.trim(), line) : null
  const place = none || picked.cell || picked.paragraph
  const save = async () => {
    const c = picked.cell
    await after(await write.send({ id: 'p-' + newID().slice(0, 12), base_version: unborn, source, quote, span: span ?? [0, length(quote)],
      loc: { page: n, paragraph: none ? 1 : picked.paragraph, figure: null, table: c ? { table: c.table, row: c.row, col: c.col, row_header: c.row_header, col_header: c.col_header }
        : table ? { table: Number(head.number) || 1, row: 0, col: 0, row_header: head.row.trim(), col_header: head.col.trim() } : null },
      corrected: none ? { text } : null, row_label_span: label, column_confirmed: !!table && !c && head.sure }))
  }
  const after = async (made?: { ref: Ref }) => {
    if (!made) return
    pick(old => old === picked ? blank : old)
    setTable(false)
    setKept(await version<Quoted>('library/passages', made.ref, shaped.passages).catch(() => undefined))
  }
  const [word, mark] = kept ? passageMark(kept) : []
  return <section data-testid="lib-mark"><h3>标一句</h3>
    {sent ? <blockquote data-testid="lib-sent">第 {sent.loc.page} 页{sent.loc.table ? '表 ' + sent.loc.table.table + ' · ' + sent.loc.table.row_header + ' × ' + sent.loc.table.col_header : '第 ' + sent.loc.paragraph + ' 段'} · “{sent.quote}”</blockquote> : <fieldset disabled={write.shut}>
      {none && <><p className="lack">这一页只有图，没有文字。对着原页抄下来，再标其中一句。核心会记明这是你抄录的。</p>
        <Field id="lib-corrected" label="照原页抄录" area value={text} set={setText} /></>}
      <Field id="lib-quote" label={picked.cell ? '表 ' + picked.cell.table + ' · ' + picked.cell.row_header + ' × ' + picked.cell.col_header : none ? '要标的一句' : picked.paragraph ? '第 ' + picked.paragraph + ' 段里的一句，可以改短' : '先在左边选一段，再在这里改短'}
        area value={quote} disabled={!place || !!picked.cell} set={quote => pick(old => ({ ...old, quote, span: undefined }))} />
      <p className="faint">{length(quote)} / {longestQuote} 字</p>
      {long && <p className="lack">一条摘录最多 {longestQuote} 字，请选短一点。</p>}
      {!!quote.trim() && !!place && !span && <p className="lack" data-testid="lib-no-place">这一处原文里没有这句话。仍可以保存，但会标成“引文与原文不符”，不能连到路径。</p>}
      {found.length > 1 && !picked.span && <p className="faint">这句话出现了 {found.length} 次，记的是第一次。要记别处，请直接在原文里拖选。</p>}
      {!picked.cell && paper?.content.file.kind !== 'html' && <label><input type="checkbox" checked={table} data-testid="lib-in-table" onChange={e => setTable(e.target.checked)} />这是表格里的数</label>}
      {table && !picked.cell && <div className="pair"><Field id="lib-table-number" label="第几张表" inputMode="numeric" value={head.number} set={number => setHead({ ...head, number })} />
        <Field id="lib-row" label="行名，照原文写" value={head.row} set={row => setHead({ ...head, row })} /><Field id="lib-col" label="列名，照原文写" value={head.col} set={col => setHead({ ...head, col })} />
        <label><input type="checkbox" data-testid="lib-col-sure" checked={head.sure} onChange={e => setHead({ ...head, sure: e.target.checked })} />我对着原页核过，这个数在这一列</label></div>}
      {table && !picked.cell && !!head.row.trim() && !label && !!paragraph && <p className="lack">这一行里没有找到这个行名，会标成“表格位置未核”。</p>}
      <button className="primary" data-testid="lib-quote-save" disabled={!place || !quote.trim() || long || none && !text.trim()} onClick={save}>保存这一句</button>
    </fieldset>}
    <Outcome write={write} again={async () => after(await write.again())} />
    {kept && <p role="status" data-testid="lib-kept" className={mark === 'done' ? undefined : 'lack'}>已保存 · {word}</p>}
  </section>
}
