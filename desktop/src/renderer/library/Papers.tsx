import { useRef, useState } from 'react'
import { relationsOf, type Changes, type Paper, type Relation, type Standing, type StatusLine } from '../../library'
import { api } from '../../api'
import { largest, type Works } from '../../research'
import { Chip, Choice, Field, lines, Problem } from '../desk/parts'
import { useAction } from '../desk/useDesk'
import { Icon } from '../icons'
import { Act, Pick as Zone } from '../research/fields'
import { importPaper, pick, type Paper as Chosen } from '../research/importing'
import { editions, size } from '../research/words'
import { about, Outcome, useWrite } from '../research/writes'
import { claimName, day, Empty, Missing, type TabProps } from './bits'
import { place } from './text'
import type { Library } from './useLibrary'

const standings: Record<Standing, string> = { corrected: '更正', retracted: '撤稿', active: '恢复有效' }
type Item = Chosen & { state: 'chosen' | 'going' | 'done' | 'failed'; note: string }

export function Papers({ lib, go }: TabProps) {
  return <>
    <Missing lib={lib} of={['sources', 'passages']} />
    <div className="cards">
      <Import lib={lib} />
      <section><h3><small>02</small> 检索文献库</h3>
        <Zone icon="compass" id="lib-to-search" name="向文献库提问" takes="送出之前先看清费用" onClick={() => go({ tab: 'searches' })} />
        <p className="faint">检索会离开这台电脑。每一次都有记录，没有收到答复的不会自动重发。</p></section>
    </div>
    <section data-testid="lib-papers">
      <h3>当前文献</h3>
      {lib.works !== undefined && <Counted works={lib.works} lib={lib} />}
      <Empty lib={lib} name="sources">还没有文献。从上面选文件，可以一次选几篇。</Empty>
      {[...lib.sources].sort((a, b) => a.content.title.localeCompare(b.content.title, 'zh-CN', { numeric: true })).map(s => <Row key={s.ref.id} paper={s} lib={lib} go={go} />)}
    </section>
  </>
}

// The core counts. It counts nothing as long as one source cannot be read.
function Counted({ works, lib }: { works: Works | null; lib: Library }) {
  if (!works) return <p className="lack" data-testid="lib-works" data-known={false}><Icon name="alert" /> 有文献没有读到，独立来源数无法核实。在读到之前，不要按篇数当作独立证据。</p>
  if (!works.articles) return null
  const groups = Object.values(Object.entries(works.work ?? {}).reduce<Record<string, string[]>>((all, [id, work]) => ({ ...all, [work]: [...all[work] ?? [], id] }), {})).filter(g => g.length > 1)
  return <div data-testid="lib-works" data-known={true}><p><b>{works.articles}</b> 篇文章，<b>{works.independent}</b> 份独立来源{lib.study.synthetic && ' · 合成样例'}</p>
    {!!groups.length && <details><summary>哪些算作同一份</summary>{groups.map(g => <p key={g[0]}>{g.map(id => lib.sources.find(s => s.ref.id === id)?.content.title ?? id).join(' ＝ ')}</p>)}</details>}</div>
}

// One file that fails does not keep the next from coming in.
function Import({ lib }: { lib: Library }) {
  const [list, setList] = useState<Item[]>([])
  const [skipped, setSkipped] = useState<string[]>([])
  const { busy, error, run } = useAction()
  const now = useRef(list)
  const put = (next: Item[]) => { now.current = next; setList(next) }
  const change = (sha: string, next: Partial<Item>) => put(now.current.map(x => x.sha256 === sha ? { ...x, ...next } : x))
  const choose = () => run(async () => {
    const got = await pick('papers')
    const fit = got.files.filter(f => f.bytes && f.bytes <= largest)
    setSkipped([...got.skipped, ...got.files.filter(f => !fit.includes(f)).map(f => f.name + (f.bytes ? ' · 超过 ' + size(largest) : ' · 是空文件'))])
    put([...now.current.filter(x => x.state !== 'done' && !fit.some(f => f.sha256 === x.sha256)),
      ...fit.filter((f, i) => fit.findIndex(g => g.sha256 === f.sha256) === i).map((f): Item => ({ ...f, title: f.name.replace(/\.[^.]+$/, ''), edition: 'other', state: 'chosen', note: '' }))])
  })
  const start = (only?: Item, sure = false) => run(async () => {
    for (const { sha256 } of only ? [only] : now.current.filter(x => x.state !== 'done')) {
      const item = now.current.find(x => x.sha256 === sha256)!
      change(sha256, { state: 'going', note: '准备上传' })
      try {
        await importPaper(lib.study, item, part => change(sha256, { note: '已上传 ' + Math.floor(part * 100) + '%' + (part === 1 ? '，正在读取文字' : '') }), sure)
        change(sha256, { state: 'done', note: '已导入' })
      } catch (e) {
        change(sha256, { state: 'failed', note: (e as Error).message })
      }
    }
    await lib.reload('sources')
  })
  const open = list.filter(x => x.state !== 'done')
  return <section data-testid="lib-import"><h3><small>01</small> 导入文献</h3>
    <fieldset disabled={busy}>
      <Zone icon="book" id="lib-pick" name="选择文献" takes="PDF、网页或纯文本 · 可以多选" onClick={choose} />
      {list.map(x => <article key={x.sha256} className="paper-row" data-testid="lib-chosen" data-state={x.state}>
        <Field id="lib-chosen-title" label={'题名 · ' + x.name + ' · ' + size(x.bytes)} value={x.title} disabled={x.state === 'done'} set={title => change(x.sha256, { title })} />
        <Choice id="lib-chosen-edition" label="版本" value={x.edition} options={editions} set={edition => change(x.sha256, { edition })} />
        {x.state === 'chosen' ? <button aria-label={'不导入 ' + x.name} onClick={() => put(list.filter(y => y !== x))}>移除</button> : <span />}
        {x.note && <p className={x.state === 'failed' ? 'lack' : 'faint'} role="status" data-testid="lib-chosen-note">{x.state === 'failed' ? '没有导入 · ' : ''}{x.note}</p>}
        {x.state === 'failed' && <div><button onClick={() => start(x)}>从断点继续</button> {lib.lacks.sources && <button data-testid="lib-import-sure" onClick={() => start(x, true)}>我确认没有导入过，继续</button>}</div>}
      </article>)}
      {!!open.length && <Act main icon="add" id="lib-import-go" disabled={open.some(x => !x.title.trim())} onClick={() => start()}>导入这 {open.length} 篇</Act>}
    </fieldset>
    {skipped.map(s => <p key={s} className="lack">没有选入 · {s}</p>)}
    <p className="faint">导入中断时，重新选同一个文件，会从断点接着传。</p>
    <Problem>{error}</Problem>
  </section>
}

// Sources that replace this one, as the relations between them say.
export function newer(paper: Paper, all: Paper[]) {
  const mine = (paper.content.relations ?? []).filter(r => r.kind === 'published_as' || r.kind === 'preprint_of').map(r => r.source.id)
  return all.filter(s => s.ref.id !== paper.ref.id && (mine.includes(s.ref.id) || (s.content.relations ?? []).some(r => r.kind === 'corrects' && r.source.id === paper.ref.id)))
}

function Row({ paper, lib, go }: { paper: Paper; lib: Library } & Pick<TabProps, 'go'>) {
  const { content: c, ref } = paper
  const [form, setForm] = useState<'facts' | 'status' | 'changes'>()
  const quotes = lib.passages.filter(q => q.content.source.id === ref.id)
  const after = newer(paper, lib.sources), last = paper.status.at(-1)
  const flip = (next: typeof form) => setForm(form === next ? undefined : next)
  return <details className="entry" data-testid={'lib-paper-' + ref.id}>
    <summary>{[c.authors?.join('、'), c.title, c.venue, c.year].filter(Boolean).join(' · ')} <small>{editions[c.edition] ?? c.edition}</small>
      {last && <Chip id="lib-standing" mark={last.status === 'active' ? 'done' : last.status === 'retracted' ? 'blocked' : 'waiting'}>{last.status === 'active' ? '已恢复有效' : last.status === 'retracted' ? '有撤稿记录' : '有更正记录'}</Chip>}
      {!!after.length && <Chip id="lib-newer" mark="waiting">有新版本</Chip>}
      {!!quotes.length && <Chip mark="ended">{quotes.length} 条摘录</Chip>}</summary>
    <div className="body">
      {!!after.length && <p>更新的版本 · {after.map(s => s.content.title).join('、')}</p>}
      {(c.relations ?? []).map((r, i) => <p key={i}>{relationsOf[r.kind]} · {lib.sources.find(s => s.ref.id === r.source.id)?.content.title ?? '没有读到的文献 ' + r.source.id}</p>)}
      {(c.doi || c.data_id) && <p className="faint">{[c.doi && 'DOI ' + c.doi, c.data_id && '数据 ' + c.data_id].filter(Boolean).join(' · ')}</p>}
      {paper.status.map(line => <Line key={line.seq} line={line} lib={lib} go={go} />)}
      <div className="acts">
        <Act main icon="eye" id="lib-read" onClick={() => go({ tab: 'papers', source: ref })}>阅读与标段落</Act>
        <Act icon="pen" id="lib-facts" onClick={() => flip('facts')}>书目与版本关系</Act>
        <Act icon="flag" id="lib-status" onClick={() => flip('status')}>记更正或撤稿</Act>
        {lib.sources.length > 1 && <Act icon="fork" id="lib-changes" onClick={() => flip('changes')}>与另一版比较</Act>}
      </div>
      {form === 'facts' && <Facts paper={paper} lib={lib} close={() => setForm(undefined)} />}
      {form === 'status' && <StatusForm paper={paper} lib={lib} close={() => setForm(undefined)} />}
      {form === 'changes' && <Compare paper={paper} lib={lib} />}
    </div>
  </details>
}

function Line({ line, lib, go }: { line: StatusLine; lib: Library } & Pick<TabProps, 'go'>) {
  const { impact } = line, hit = (impact.claims ?? []).filter(c => c.state !== 'unchanged')
  const uses = (impact.direct?.length ?? 0) + (impact.indirect?.length ?? 0)
  return <div className="line" data-testid="lib-status-line"><p><b>{standings[line.status]}</b> · {line.reason} <small>{day(line.at)}</small></p>
    <p className="faint">影响到 {impact.passages?.length ?? 0} 条摘录、{hit.length} 条主张{uses > 0 && '，另有 ' + uses + ' 处引用它们'}</p>
    {hit.map(c => <p key={c.claim.id + c.claim.version}>{c.state === 'needs_review' ? '要复核' : '部分受影响'} · {claimName(lib, c.claim)}</p>)}
    {!!hit.length && <button onClick={() => go({ tab: 'reviews' })}>去复核</button>}</div>
}

function Facts({ paper, lib, close }: { paper: Paper; lib: Library; close: () => void }) {
  const { content: c, ref } = paper
  const [v, setV] = useState(() => ({ title: c.title, authors: (c.authors ?? []).join('\n'), year: c.year ? String(c.year) : '', venue: c.venue, doi: c.doi, edition: c.edition, data_id: c.data_id }))
  const [links, setLinks] = useState<Relation[]>(c.relations ?? [])
  const [kind, setKind] = useState(''), [other, setOther] = useState('')
  const write = useWrite('library/sources', lib.study, b => b.id === ref.id)
  const set = (next: Partial<typeof v>) => setV({ ...v, ...next })
  const year = v.year.trim(), odd = !!year && !/^\d{4}$/.test(year)
  const others = lib.sources.filter(s => s.ref.id !== ref.id)
  const save = async () => {
    const made = await write.send({ id: ref.id, base_version: ref.version, title: v.title, authors: lines(v.authors), year: year ? Number(year) : null, venue: v.venue, doi: v.doi.trim(),
      edition: v.edition, file: c.file, data_id: v.data_id.trim(), relations: links, allow_full_egress: c.allow_full_egress })
    if (made) await lib.reload().then(close)
  }
  return <article data-testid="lib-facts-form"><fieldset disabled={!!write.waiting}>
    <div className="pair"><Field id="lib-title" label="题名" value={v.title} set={title => set({ title })} /><Field id="lib-venue" label="刊物" value={v.venue} set={venue => set({ venue })} />
      <Field id="lib-year" label="年份" value={v.year} set={year => set({ year })} inputMode="numeric" /><Field id="lib-doi" label="DOI" value={v.doi} set={doi => set({ doi })} />
      <Choice id="lib-edition" label="版本" value={v.edition} options={editions} set={edition => set({ edition })} /><Field id="lib-data" label="数据编号，两篇写同一个，就算同一份数据" value={v.data_id} set={data_id => set({ data_id })} /></div>
    <Field id="lib-authors" label="作者，一行一位" area value={v.authors} set={authors => set({ authors })} />
    {links.map((r, i) => <p key={i}>{relationsOf[r.kind]} · {lib.sources.find(s => s.ref.id === r.source.id)?.content.title ?? r.source.id} <button onClick={() => setLinks(links.filter(x => x !== r))}>去掉</button></p>)}
    {!!others.length && <div className="pair">
      <Choice id="lib-relation" label="与另一篇的关系" empty="不添加" value={kind} set={setKind} options={{ published_as: '这篇后来正式发表为', preprint_of: '这篇是它的预印本', corrects: '这篇更正了', shares_data: '与它用同一份数据' }} />
      <Choice id="lib-related" label="哪一篇" empty="请选择" value={other} set={setOther} options={Object.fromEntries(others.map(s => [s.ref.id, s.content.title]))} />
      <button className="add" data-testid="lib-relate" disabled={!kind || !other || links.some(r => r.kind === kind && r.source.id === other)} onClick={() => {
        setLinks([...links, { kind: kind as Relation['kind'], source: others.find(s => s.ref.id === other)!.ref }]); setKind(''); setOther('') }}>加上</button></div>}
    {odd && <p className="lack">年份要写四位数字，不知道就留空。</p>}
    <button className="primary" data-testid="lib-facts-save" disabled={!v.title.trim() || odd} onClick={save}>保存成 v{ref.version + 1}</button> <button onClick={close}>不改了</button>
  </fieldset><Outcome write={write} again={save} /></article>
}

function StatusForm({ paper, lib, close }: { paper: Paper; lib: Library; close: () => void }) {
  const [status, setStatus] = useState(''), [why, setWhy] = useState(''), [reach, setReach] = useState('')
  const [picked, setPicked] = useState<string[]>([]), [other, setOther] = useState('')
  const quotes = lib.passages.filter(q => q.content.source.id === paper.ref.id), others = lib.sources.filter(s => s.ref.id !== paper.ref.id)
  const write = useWrite<unknown>('library/sources/' + paper.ref.id + '/status', lib.study)
  const by = others.find(s => s.ref.id === other)
  const ready = !!status && !!why.trim() && (reach === 'all' || reach === 'passages' && !!picked.length || reach === 'by_diff' && !!by)
  const save = async () => {
    const made = await write.send({ status, reason: why, affected: reach === 'all' ? 'all' : reach === 'by_diff' ? { by_diff: by?.ref } : { passages: quotes.filter(q => picked.includes(q.ref.id)).map(q => q.ref) } })
    if (made) await lib.reload().then(close)
  }
  return <article data-testid="lib-status-form"><fieldset disabled={!!write.waiting}>
    <div className="pair"><Choice id="lib-status-kind" label="发生了什么" empty="请选择" value={status} set={setStatus} options={{ corrected: '有更正', retracted: '已撤稿', active: '恢复有效' }} />
      <Choice id="lib-status-reach" label="影响到哪里" empty="请选择" value={reach} set={setReach} options={{ all: '整篇', ...quotes.length && { passages: '其中几条摘录' }, ...others.length && { by_diff: '与更正版不同的地方，由核心比较' } }} /></div>
    {reach === 'passages' && quotes.map(q => <label key={q.ref.id}><input type="checkbox" checked={picked.includes(q.ref.id)} data-testid={'lib-affected-' + q.ref.id}
      onChange={() => setPicked(picked.includes(q.ref.id) ? picked.filter(x => x !== q.ref.id) : [...picked, q.ref.id])} />{q.content.quote} <small>{place(q)}</small></label>)}
    {reach === 'by_diff' && <Choice id="lib-status-by" label="更正版是哪一篇" empty="请选择" value={other} set={setOther} options={Object.fromEntries(others.map(s => [s.ref.id, s.content.title]))} />}
    <Field id="lib-status-reason" label="依据，例如更正通告的说法" value={why} set={setWhy} />
    <p className="faint">保存后，引用受影响段落的主张会进入待复核，在你复核之前不能当证据用。</p>
    <button className="primary" data-testid="lib-status-save" disabled={!ready} onClick={save}>记下</button> <button onClick={close}>不记了</button>
  </fieldset><Outcome write={write} again={save} /></article>
}

function Compare({ paper, lib }: { paper: Paper; lib: Library }) {
  const [other, setOther] = useState(''), [got, setGot] = useState<Changes>()
  const { busy, error, run } = useAction()
  const latest = useRef(0)
  const look = (id: string) => {
    setOther(id)
    setGot(undefined)
    const mine = ++latest.current
    if (id) void run(async () => {
      const next = await api<Changes>('library/sources/' + encodeURIComponent(paper.ref.id) + '/changes?' + about(lib.study) + '&from=' + encodeURIComponent(id))
      if (mine === latest.current) setGot(next)
    })
  }
  const rows = got?.paragraphs ?? []
  return <article data-testid="lib-compare"><Choice id="lib-compare-with" label="与哪一篇比较" empty="请选择" value={other} set={look}
    options={Object.fromEntries(lib.sources.filter(s => s.ref.id !== paper.ref.id).map(s => [s.ref.id, s.content.title]))} />
    {busy && <p role="status">正在比较…</p>}<Problem>{error}</Problem>
    {got && !rows.length && !got.cells?.length && <p>两版的文字没有差异。</p>}
    {rows.map((x, i) => <div key={i} className="diff" data-testid="lib-change"><p><small>那一版{x.old && ' · 第 ' + x.old.page + ' 页第 ' + x.old.paragraph + ' 段'}</small>{x.old?.text ?? <span className="faint">没有这一段</span>}</p>
      <p><small>这一版{x.new && ' · 第 ' + x.new.page + ' 页第 ' + x.new.paragraph + ' 段'}</small>{x.new?.text ?? <span className="faint">没有这一段</span>}</p></div>)}
    {!!got?.cells?.length && <p>另有 {got.cells.length} 个表格格子不同 · {got.cells.map(([t, r, c]) => '表 ' + t + ' 第 ' + r + ' 行第 ' + c + ' 列').join('；')}</p>}
  </article>
}
