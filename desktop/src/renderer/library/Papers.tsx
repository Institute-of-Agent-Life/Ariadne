import { useRef, useState } from 'react'
import { relationsOf, sameRef, standings, wholeChanges, type Changes, type Paper, type Placed, type Quoted, type Relation, type StatusLine } from '../../library'
import { api, studyKey } from '../../api'
import type { Ref, Works } from '../../research'
import { Chip, Choice, Field, lines, Problem } from '../desk/parts'
import { Icon } from '../icons'
import { Act, Pick as Zone } from '../research/fields'
import { PaperRows, Stuck, useImport } from '../research/Import'
import { editions } from '../research/words'
import { noteKey } from '../treeGraph'
import type { Place } from '../research/asking'
import { about, Conflict, drafts, nextOf, Outcome, useDraft, useDraftOn, useWrite } from '../research/writes'
import { claimName, day, Empty, later, Missing, titled, type TabProps } from './bits'
import { place } from './text'
import type { Library } from './useLibrary'

type Form = 'facts' | 'status' | 'changes'
const forms = { facts: Facts, status: StatusForm, changes: Compare }

export function Papers({ lib, go }: TabProps) {
  // A form stays open when its paper is not read again, and says so.
  const [open, setOpen] = useState<Record<string, { paper: Paper; form?: Form }>>({})
  const flip = (paper: Paper) => (form?: Form) => setOpen(old => ({ ...old, [paper.ref.id]: { paper, form: old[paper.ref.id]?.form === form ? undefined : form } }))
  const left = Object.values(open).filter(o => o.form && !lib.sources.some(s => s.ref.id === o.paper.ref.id))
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
      {[...lib.sources].sort((a, b) => a.content.title.localeCompare(b.content.title, 'zh-CN', { numeric: true })).map(s => <Row key={s.ref.id} paper={s} lib={lib} go={go} form={open[s.ref.id]?.form} flip={flip(s)} />)}
      {left.map(({ paper, form }) => { const Part = forms[form!]; return <article key={paper.ref.id} data-testid={'lib-left-' + paper.ref.id}><h4>{paper.content.title}</h4><Part paper={paper} lib={lib} close={() => flip(paper)()} /></article> })}
    </section>
  </>
}

// The core counts. It counts nothing as long as one source cannot be read.
function Counted({ works, lib }: { works: Works | null; lib: Library }) {
  if (!works) return <p className="lack" data-testid="lib-works" data-known={false}><Icon name="alert" /> 有文献没有读到，独立来源数无法核实。在读到之前，不要按篇数当作独立证据。</p>
  if (!works.articles) return null
  const all = new Map<string, string[]>()
  for (const [id, work] of Object.entries(works.work ?? {})) all.set(work, [...all.get(work) ?? [], id])
  const groups = [...all.values()].filter(g => g.length > 1)
  return <div data-testid="lib-works" data-known={true}><p><b>{works.articles}</b> 篇文章，<b>{works.independent}</b> 份独立来源{lib.study.synthetic && ' · 合成样例'}</p>
    {!!groups.length && <details><summary>哪些算作同一份</summary>{groups.map(g => <p key={g[0]}>{g.map(id => lib.sources.find(s => s.ref.id === id)?.content.title ?? id).join(' ＝ ')}</p>)}</details>}</div>
}

// One file that fails does not keep the next from coming in.
function Import({ lib }: { lib: Library }) {
  const bring = useImport('library.' + studyKey(lib.study), lib.study)
  const [made, setMade] = useState(0)
  const settle = () => {
    setMade(n => n + bring.clear())
    return lib.reload('sources')
  }
  const start = () => {
    setMade(0)
    return bring.attempt('正在导入…', () => bring.each().finally(settle))
  }
  return <section data-testid="lib-import"><h3><small>01</small> 导入文献</h3>
    <fieldset disabled={bring.shut}>
      <PaperRows bring={bring} />
      {!!bring.papers.length && <Act main icon="add" id="lib-import-go" disabled={!bring.fit} onClick={start}>导入{bring.fit === bring.papers.length ? '这' : '填好的'} {bring.fit} 篇</Act>}
    </fieldset>
    {bring.skipped.map(s => <p key={s} className="lack">没有选入 · {s}</p>)}
    {bring.busy ? <p role="status">{bring.busy}</p> : !!made && <p className="faint" role="status" data-testid="lib-imported">{made} 篇已在资料库里</p>}
    <p className="faint">导入中断时，重新选同一个文件，会从断点接着传。</p>
    <Problem>{bring.error}</Problem>
    <Stuck bring={bring} after={settle} />
  </section>
}

// Sources that replace this one, as the relations between them say.
export function newer(paper: Paper, all: Paper[]) {
  const mine = (paper.content.relations ?? []).filter(r => r.kind === 'published_as' || r.kind === 'preprint_of').map(r => r.source.id)
  return all.filter(s => s.ref.id !== paper.ref.id && (mine.includes(s.ref.id) || (s.content.relations ?? []).some(r => r.kind === 'corrects' && r.source.id === paper.ref.id)))
}

// How this version stands now, as the core sums up all the lines.
function standingOf({ standing: { state, restored, places }, status }: Paper): [string, 'done' | 'blocked' | 'waiting'] | undefined {
  if (!status.length) return
  if (state === 'active') return [restored ? '已恢复有效' : '有更正或撤稿记录，不涉及这一版', 'done']
  const part = !places.some(p => !p.page && p.state !== 'active')
  return [(state === 'retracted' ? '有撤稿记录' : '有更正记录') + (restored ? '，只恢复了一部分' : part ? '，只涉及一部分' : ''), state === 'retracted' ? 'blocked' : 'waiting']
}
const spot = ({ page, paragraph, cell: [t, r, c] }: Placed) => !page ? '整篇' : t ? '表 ' + t + ' 第 ' + r + ' 行第 ' + c + ' 列' : '第 ' + page + ' 页' + (paragraph ? '第 ' + paragraph + ' 段' : '')

// The same page and paragraph of another file is another place.
function whereIs(p: Placed, { ref, standing: { places } }: Paper) {
  const apart = places.some(x => !x.versions.includes(ref.version))
  return (apart ? p.versions.map(v => 'v' + v).join('、') + ' 的原文 ' : '') + spot(p)
}

function Row({ paper, lib, go, form, flip }: { paper: Paper; lib: Library; form?: Form; flip: (form?: Form) => void } & Pick<TabProps, 'go'>) {
  const { content: c, ref } = paper
  const quotes = lib.passages.filter(q => q.content.source.id === ref.id)
  const after = newer(paper, lib.sources), stands = standingOf(paper), { places } = paper.standing
  const Part = form && forms[form]
  return <details className="entry" data-testid={'lib-paper-' + ref.id}>
    <summary>{[c.authors?.join('、'), c.title, c.venue, c.year].filter(Boolean).join(' · ')} <small>{editions[c.edition] ?? c.edition}</small>
      {stands && <Chip id="lib-standing" mark={stands[1]}>{stands[0]}</Chip>}
      {!!after.length && <Chip id="lib-newer" mark="waiting">有新版本</Chip>}
      {!!quotes.length && <Chip mark="ended">{quotes.length} 条摘录</Chip>}</summary>
    <div className="body">
      {!!after.length && <p>更新的版本 · {after.map(s => s.content.title).join('、')}</p>}
      {(c.relations ?? []).map((r, i) => <p key={i}>{relationsOf[r.kind]} · {titled(lib, r.source)} v{r.source.version}</p>)}
      {(c.doi || c.data_id) && <p className="faint">{[c.doi && 'DOI ' + c.doi, c.data_id && '数据 ' + c.data_id].filter(Boolean).join(' · ')}</p>}
      {!!places.length && <p data-testid="lib-places"><small>各处现在的状态</small> {places.map(p => whereIs(p, paper) + ' ' + (p.state === 'active' ? '已恢复' : p.state === 'retracted' ? '已撤稿' : '有更正')).join('；')}</p>}
      {paper.status.map(line => <Line key={line.seq} line={line} lib={lib} go={go} />)}
      <div className="acts">
        <Act main icon="eye" id="lib-read" onClick={() => go({ tab: 'papers', source: ref })}>阅读与标段落</Act>
        <Act icon="pen" id="lib-facts" onClick={() => flip('facts')}>书目与版本关系</Act>
        <Act icon="flag" id="lib-status" onClick={() => flip('status')}>记更正或撤稿</Act>
        {lib.sources.length > 1 && <Act icon="fork" id="lib-changes" onClick={() => flip('changes')}>与另一版比较</Act>}
      </div>
      {Part && <Part paper={paper} lib={lib} close={() => flip()} />}
    </div>
  </details>
}

function Line({ line, lib, go }: { line: StatusLine; lib: Library } & Pick<TabProps, 'go'>) {
  // A claim that only leans on it as background, or against it, gets no more than a hint.
  // One whose support is hit too is told both.
  const { impact } = line, hit = (impact.claims ?? []).filter(c => c.state !== 'unchanged'), leaning = (impact.claims ?? []).filter(c => c.hint), hints = leaning.filter(c => c.state === 'unchanged')
  const uses = (impact.direct?.length ?? 0) + (impact.indirect?.length ?? 0)
  return <div className="line" data-testid="lib-status-line"><p><b>{standings[line.status]}</b> · {line.reason} <small>{day(line.at)}</small></p>
    <p className="faint">影响到 {impact.passages?.length ?? 0} 条摘录、{hit.length} 条主张的支持依据{hints.length > 0 && '，另有 ' + hints.length + ' 条主张只在背景或反对依据里用到它'}{uses > 0 && '，另有 ' + uses + ' 处引用它们'}</p>
    {hit.map(c => <p key={JSON.stringify(c.claim)}>{c.state === 'needs_review' ? '要复核' : '部分受影响'} · {claimName(lib, c.claim)} v{c.claim.version}</p>)}
    {leaning.map(c => <p key={JSON.stringify(c.claim)} data-testid="lib-hint">提醒 · {claimName(lib, c.claim)} v{c.claim.version} 的背景或反对依据{c.state === 'unchanged' ? '受影响，不用复核' : '也受影响，复核时请一并再看'}</p>)}
    {!!hit.length && <button onClick={() => go({ tab: 'reviews' })}>去复核</button>}</div>
}

function Facts({ paper, lib, close }: { paper: Paper; lib: Library; close: () => void }) {
  const { content: c, ref } = paper
  const [kind, setKind] = useState(''), [other, setOther] = useState('')
  const at: Place = { path: 'library/sources', study: lib.study, use: 'revise', target: noteKey(lib.study, 'source', ref.id), form: drafts.about(lib.study, 'source', ref.id) }
  const now = lib.now.sources?.find(s => s.ref.id === ref.id)
  const write = useWrite(at, () => lib.reload())
  const draft = useDraftOn(at, paper, now, () => ({ title: c.title, authors: (c.authors ?? []).join('\n'), year: c.year ? String(c.year) : '',
    venue: c.venue, doi: c.doi, edition: c.edition, data_id: c.data_id, links: c.relations ?? [] }))
  const { value: v, edit: set } = draft, { links } = v
  const year = v.year.trim(), odd = !!year && !/^\d{4}$/.test(year)
  const others = lib.sources.filter(s => s.ref.id !== ref.id), related = lib.now.sources?.find(s => s.ref.id === other)?.ref
  const again = async () => { if (await write.again()) close() }
  const save = async () => {
    const made = await write.send({ id: ref.id, base_version: draft.ready, title: v.title, authors: lines(v.authors), year: year ? Number(year) : null, venue: v.venue, doi: v.doi.trim(),
      edition: v.edition, file: c.file, data_id: v.data_id.trim(), relations: links, allow_full_egress: c.allow_full_egress }, { draft: draft.source })
    if (made) close()
  }
  return <article data-testid="lib-facts-form"><Conflict draft={draft} now={now} reread={() => void lib.reload('sources')}>
    <p data-testid="lib-facts-now">v{ref.version} · {[c.title, c.authors?.join('、'), c.venue, c.year, editions[c.edition] ?? c.edition, c.doi && 'DOI ' + c.doi, c.data_id && '数据 ' + c.data_id,
      ...(c.relations ?? []).map(r => relationsOf[r.kind] + ' ' + titled(lib, r.source) + ' v' + r.source.version)].filter(Boolean).join(' · ')}</p></Conflict>
    <fieldset disabled={write.shut}>
    <div className="pair"><Field id="lib-title" label="题名" value={v.title} set={title => set({ title })} /><Field id="lib-venue" label="刊物" value={v.venue} set={venue => set({ venue })} />
      <Field id="lib-year" label="年份" value={v.year} set={year => set({ year })} inputMode="numeric" /><Field id="lib-doi" label="DOI" value={v.doi} set={doi => set({ doi })} />
      <Choice id="lib-edition" label="版本" value={v.edition} options={editions} set={edition => set({ edition })} /><Field id="lib-data" label="数据编号，两篇写同一个，就算同一份数据" value={v.data_id} set={data_id => set({ data_id })} /></div>
    <Field id="lib-authors" label="作者，一行一位" area value={v.authors} set={authors => set({ authors })} />
    {links.map((r, i) => <p key={i}>{relationsOf[r.kind]} · {titled(lib, r.source)} v{r.source.version} <button onClick={() => set({ links: links.filter(x => x !== r) })}>去掉</button></p>)}
    {!!others.length && <div className="pair">
      <Choice id="lib-relation" label="与另一篇的关系" empty="不添加" value={kind} set={setKind} options={{ published_as: '这篇后来正式发表为', preprint_of: '这篇是它的预印本', corrects: '这篇更正了', shares_data: '与它用同一份数据' }} />
      <Choice id="lib-related" label="哪一篇" empty="请选择" value={other} set={setOther} options={Object.fromEntries(others.map(s => [s.ref.id, s.content.title]))} />
      <button className="add" data-testid="lib-relate" disabled={!kind || !related || links.some(r => r.kind === kind && r.source.id === other)} onClick={() => {
        set({ links: [...links, { kind: kind as Relation['kind'], source: related! }] }); setKind(''); setOther('') }}>加上</button></div>}
    {odd && <p className="lack">年份要写四位数字，不知道就留空。</p>}
    <button className="primary" data-testid="lib-facts-save" disabled={!v.title.trim() || odd || draft.ready === undefined} onClick={save}>保存成{nextOf(draft)}</button> <button onClick={close}>收起，草稿留着</button>
  </fieldset><Outcome write={write} again={again} /></article>
}

// What is marked is a sentence of one version, and stays that one until the researcher
// takes another. The same goes for the paper itself and for the edition that corrects it.
function StatusForm({ paper, lib, close }: { paper: Paper; lib: Library; close: () => void }) {
  const { now } = lib
  const quotes = lib.passages.filter(q => q.content.source.id === paper.ref.id), others = lib.sources.filter(s => s.ref.id !== paper.ref.id)
  const name = drafts.about(lib.study, 'status', paper.ref.id)
  const at: Place = { path: 'library/sources/' + paper.ref.id + '/status', study: lib.study, use: 'new', target: noteKey(lib.study, 'source', paper.ref.id), form: name }
  const write = useWrite<unknown>(at, () => lib.reload())
  const [v, edit] = useDraft(at, { target: paper.ref, status: '', why: '', reach: '', picked: [] as Ref[], by: null as Ref | null }), { target, status, why, reach, picked, by } = v
  // What goes to the core is what the latest reading got.
  const fresh = (list: { ref: Ref }[] | undefined, ref: Ref) => !!list?.some(x => sameRef(x.ref, ref))
  const moved = paper.ref.version > target.version, known = fresh(now.sources, target), left = picked.filter(r => !fresh(now.passages, r))
  const ready = known && !!status && !!why.trim() && (reach === 'all' || reach === 'passages' && !!picked.length && !left.length || reach === 'by_diff' && !!by && fresh(now.sources, by))
  const save = async () => {
    const made = await write.send({ target, status, reason: why, affected: reach === 'all' ? 'all' : reach === 'by_diff' ? { by_diff: by } : { passages: picked } }, { draft: [name, v] })
    if (made) close()
  }
  const again = async () => { if (await write.again()) close() }
  const swap = (old: Ref, next?: Ref) => edit({ picked: picked.flatMap(r => r !== old ? [r] : next ? [next] : []) })
  const newest = by && later(lib.sources, by)
  return <article data-testid="lib-status-form"><fieldset disabled={write.shut}>
    {!write.waiting && moved && <p className="lack" data-testid="lib-status-moved">你是对着《{titled(lib, target)}》v{target.version} 填的，现在已有 v{paper.ref.version}《{paper.content.title}》。 <button onClick={() => edit({ target: paper.ref })}>看过 v{paper.ref.version} 了，照样记</button></p>}
    {!write.waiting && !moved && !known && <p className="lack" data-testid="lib-status-unread">这次没有读到 {target.id} v{target.version}，现在不能记下。 <button onClick={() => void lib.reload('sources')}>重读</button></p>}
    <div className="pair"><Choice id="lib-status-kind" label="发生了什么" empty="请选择" value={status} set={status => edit({ status })} options={{ corrected: '有更正', retracted: '已撤稿', active: '恢复有效' }} />
      <Choice id="lib-status-reach" label="影响到哪里" empty="请选择" value={reach} set={reach => edit({ reach })} options={{ all: '整篇', ...(quotes.length || picked.length) && { passages: '其中几条摘录' }, ...(others.length || by) && { by_diff: '与更正版不同的地方，由核心比较' } }} /></div>
    {reach === 'passages' && quotes.filter(q => !picked.some(r => r.id === q.ref.id && !sameRef(r, q.ref))).map(q => <label key={q.ref.id}><input type="checkbox" checked={picked.some(r => sameRef(r, q.ref))} data-testid={'lib-affected-' + q.ref.id}
      onChange={() => edit({ picked: picked.some(r => sameRef(r, q.ref)) ? picked.filter(r => !sameRef(r, q.ref)) : [...picked, q.ref] })} />{q.content.quote} <small>{q.content.source.version !== target.version && '引自 v' + q.content.source.version + ' · '}{place(q)}</small></label>)}
    {reach === 'passages' && !write.waiting && left.map(r => <Moved key={JSON.stringify(r)} lib={lib} old={r} next={later<Quoted>(lib.passages, r)} swap={next => swap(r, next)} />)}
    {reach === 'by_diff' && <Choice id="lib-status-by" label="更正版是哪一篇" empty="请选择" value={by?.id ?? ''} set={id => edit({ by: others.find(s => s.ref.id === id)?.ref ?? null })} options={Object.fromEntries([...by && !others.some(s => s.ref.id === by.id) ? [[by.id, titled(lib, by)]] : [], ...others.map(s => [s.ref.id, s.content.title])])} />}
    {reach === 'by_diff' && by && !write.waiting && (newest ? <p className="lack" data-testid="lib-by-moved">你选的更正版是《{titled(lib, by)}》v{by.version}，现在已有 v{newest.ref.version}《{newest.content.title}》。 <button onClick={() => edit({ by: newest.ref })}>看过了，改选 v{newest.ref.version}</button></p>
      : !fresh(now.sources, by) && <p className="lack">这次没有读到更正版 {by.id} v{by.version}，现在不能记下。</p>)}
    <Field id="lib-status-reason" label="依据，例如更正通告的说法" value={why} set={why => edit({ why })} />
    <p className="faint">保存后，引用受影响段落的主张会进入待复核，在你复核之前不能当证据用。</p>
    <button className="primary" data-testid="lib-status-save" disabled={!ready} onClick={save}>记下</button> <button onClick={close}>收起，草稿留着</button>
  </fieldset><Outcome write={write} again={again} /></article>
}

// A marked sentence that has a newer version, or was not read again.
function Moved({ lib, old, next, swap }: { lib: Library; old: Ref; next?: Quoted; swap: (next?: Ref) => void }) {
  const { got } = lib.passage(old)
  return <div className="lack" data-testid={'lib-affected-moved-' + old.id}><p>勾选过的是 {old.id} v{old.version}{got && '“' + got.content.quote + '”'}{next ? '，现在已有 v' + next.ref.version + '“' + next.content.quote + '”。' : '，这次没有读到，现在不能记下。'}</p>
    {next && lib.now.passages && <button onClick={() => swap(next.ref)}>改勾 v{next.ref.version}</button>} <button onClick={() => swap()}>不再勾选</button></div>
}

function Compare({ paper, lib }: { paper: Paper; lib: Library }) {
  // Both sides as they were when the researcher asked. The differences are theirs only.
  const [sides, setSides] = useState<{ from: Ref; to: Ref }>(), [got, setGot] = useState<Changes>()
  const [error, setError] = useState('')
  const latest = useRef(0)
  const look = async (from?: Ref) => {
    const to = paper.ref
    setSides(from && { from, to })
    setGot(undefined)
    setError('')
    const mine = ++latest.current
    if (!from) return
    try {
      const next = await api<Changes>('library/sources/' + encodeURIComponent(to.id) + '/changes?' + about(lib.study) + '&from=' + encodeURIComponent(from.id) + '&from_version=' + from.version + '&version=' + to.version)
      if (!wholeChanges(next)) throw Error('比较的结果缺了必要的部分')
      if (mine === latest.current) setGot(next)
    } catch (e) {
      if (mine === latest.current) setError((e as Error).message)
    }
  }
  const others = lib.sources.filter(s => s.ref.id !== paper.ref.id), rows = got?.paragraphs ?? []
  const moved = sides && (later(lib.sources, sides.from) || later([paper], sides.to))
  return <article data-testid="lib-compare"><Choice id="lib-compare-with" label="与哪一篇比较" empty="请选择" value={sides?.from.id ?? ''} set={id => void look(others.find(s => s.ref.id === id)?.ref)}
    options={Object.fromEntries([...sides && !others.some(s => s.ref.id === sides.from.id) ? [[sides.from.id, titled(lib, sides.from)]] : [], ...others.map(s => [s.ref.id, s.content.title])])} />
    {sides && <p data-testid="lib-compare-sides"><small>那一版</small> {titled(lib, sides.from)} v{sides.from.version} <small>这一版</small> {titled(lib, sides.to)} v{sides.to.version}</p>}
    {moved && <p className="lack" data-testid="lib-compare-old">其中一篇已经有新的一版，下面比较的还是上面写明的两版。 <button onClick={() => void look(later(lib.sources, sides.from)?.ref ?? sides.from)}>按现在的版本再比较</button></p>}
    {!!sides && !got && !error && <p role="status">正在比较…</p>}<Problem>{error}</Problem>
    {got && !rows.length && !got.cells?.length && <p>两版的文字没有差异。</p>}
    {rows.map((x, i) => <div key={i} className="diff" data-testid="lib-change"><p><small>那一版{x.old && ' · 第 ' + x.old.page + ' 页第 ' + x.old.paragraph + ' 段'}</small>{x.old?.text ?? <span className="faint">没有这一段</span>}</p>
      <p><small>这一版{x.new && ' · 第 ' + x.new.page + ' 页第 ' + x.new.paragraph + ' 段'}</small>{x.new?.text ?? <span className="faint">没有这一段</span>}</p></div>)}
    {!!got?.cells?.length && <p>另有 {got.cells.length} 个表格格子不同 · {got.cells.map(([t, r, c]) => '表 ' + t + ' 第 ' + r + ' 行第 ' + c + ' 列').join('；')}</p>}
  </article>
}
