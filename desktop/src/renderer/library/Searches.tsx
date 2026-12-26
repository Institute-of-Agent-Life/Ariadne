import { useEffect, useState } from 'react'
import { api, studyKey } from '../../api'
import { about, inexact, priced, whole, type Grant, type Job, type Mark, type Policy } from '../../desk'
import { alike, type Database, type Query, type Search, type SearchState } from '../../library'
import { noteKey } from '../treeGraph'
import { belongs, studyOf, type Place } from '../research/asking'
import { Amount, Chip, Choice, Field, Problem } from '../desk/parts'
import { newID, useUnanswered } from '../desk/requests'
import { Inexact } from '../desk/Rules'
import { Settle, SettleCost, settling } from '../desk/Settle'
import { save, savedAs, useAction, wordsOf } from '../desk/useDesk'
import { Act } from '../research/fields'
import { Conflict, drafts, nextOf, Outcome, useDraft, useDraftOn, useWrite } from '../research/writes'
import type { Base } from '../../research'
import { whole as registered } from './agreed'
import { day, Empty, Missing, titled, type TabProps } from './bits'
import type { Library } from './useLibrary'

const states: Record<SearchState, [string, Mark]> = {
  prepared: ['还没有送出', 'waiting'], sent: ['已经送出，还没有答复', 'running'], finished: ['已完成', 'done'], unverified: ['下落不明', 'unverified'], not_run: ['没有执行，也没有花费', 'ended'],
  awaiting_adapter: ['数据库没有接通，查不了下落', 'unverified'], unsettled: ['结果已收到，费用没有查清', 'waiting'], closed: ['你已了结，没有结果', 'ended']
}
const price = (n: unknown) => !priced(n) ? '费用没有读到' : n ? '收费 ' + n : '不收费'

export function Searches({ lib }: TabProps) {
  // The newest first. What still needs the researcher comes before that.
  const rank = (s: Search) => ['unverified', 'awaiting_adapter', 'prepared', 'unsettled', 'sent'].includes(s.state) ? 1 : 0
  const list = [...lib.searches].sort((a, b) => rank(b) - rank(a) || (b.record?.at ?? '').localeCompare(a.record?.at ?? ''))
  return <>
    <Missing lib={lib} of={['databases', 'searches']} />
    <Ask lib={lib} />
    <Empty lib={lib} name="searches">还没有检索过。</Empty>
    {list.map(s => <Found key={s.job} search={s} lib={lib} />)}
  </>
}

// What a search asks for.
const contentOf = ({ library, discipline, query, filters }: Query) => ({ library, discipline, query, filters: filters ?? {} })

// All that leaves the machine, as it was registered.
function Leaving({ q }: { q: Query }) {
  return <dl data-testid="lib-content">{[['检索式', q.query], ['学科', q.discipline], ...Object.entries(q.filters ?? {})].map(([name, x]) => <div key={name}><dt>{name}</dt><dd>{x}</dd></div>)}</dl>
}

// The next search most likely goes to the same place. An answer clears the words that
// it is about, so whatever is there now was written since and stays.
function next(form: string, words: Omit<Query, 'filters'>) {
  if (savedAs(form) === undefined) save(form, words)
}

function Ask({ lib }: { lib: Library }) {
  const name = drafts.about(lib.study, 'search')
  const at: Place = { path: 'library/searches', study: lib.study, use: 'new', target: noteKey(lib.study, 'search'), form: name }
  const write = useWrite(at, () => lib.reload('searches'))
  const [draft, change] = useDraft(at, { library: '', discipline: '', query: '' })
  const [shown, setShown] = useState(false), unanswered = useUnanswered()
  const db = lib.databases.find(d => d.id === draft.library)
  const only = lib.databases.length === 1 ? lib.databases[0] : undefined
  const chosen = db ?? only, discipline = chosen?.disciplines.includes(draft.discipline) ? draft.discipline : chosen?.disciplines.length === 1 ? chosen.disciplines[0] : ''
  const allowed = !!chosen && chosen.allowed.includes(discipline)
  // What is about to leave is only shown with what the latest reading says of its price.
  const known = !!lib.now.databases && priced(chosen?.price)
  const edit = (next: Partial<typeof draft>) => { setShown(false); change(next) }
  const send = async () => {
    const made = await write.send({ library: chosen?.id, discipline, query: draft.query, filters: {} }, { draft: [name, { ...draft, library: chosen?.id, discipline }] })
    await after(!!made)
  }
  const after = async (made: boolean) => {
    if (made) next(name, { library: chosen?.id ?? draft.library, discipline, query: '' })
    setShown(false)
    await lib.reload('searches', 'databases') // one that waits for its price is there too, and may have been told a new one
  }
  if (lib.read.databases && !lib.databases.length) return <section data-testid="lib-ask"><h3>检索文献库</h3>
    <p>现在没有接通的文献库，所以还不能从这里检索。</p><p className="faint">可以在别处检索，再把文件导入到“文献”。</p></section>
  if (!lib.databases.length) return null
  // The same may be registered already, and go on below. Another request would be another search.
  const mine: Query = { library: chosen?.id ?? '', discipline, query: draft.query, filters: {} }
  const twin = !write.waiting && !!draft.query.trim() && (lib.searches.some(s => s.state === 'prepared' && !!s.request_id && !s.problem && alike(s.query, mine)) ||
    unanswered.some(k => k.path === 'library/searches' && studyKey(studyOf(k)) === studyKey(lib.study) && alike(k.body as unknown as Query, mine)))
  const due = !!write.error && lib.searches.some(s => s.asks !== null && s.query.library === chosen?.id && s.query.query === draft.query)
  return <section data-testid="lib-ask"><h3>新的检索</h3>
    <fieldset disabled={write.shut}>
      <div className="pair"><Choice id="lib-database" label="数据库" empty={only ? undefined : '请选择'} value={chosen?.id ?? draft.library} set={library => edit({ library, discipline: '' })} options={Object.fromEntries(lib.databases.map(d => [d.id, d.id]))} />
        {chosen && <Choice id="lib-discipline" label="学科" empty={chosen.disciplines.length === 1 ? undefined : '请选择'} value={discipline} set={discipline => edit({ discipline })} options={Object.fromEntries(chosen.disciplines.map(d => [d, d]))} />}</div>
      <Field id="lib-query" label="检索式" value={draft.query} set={query => edit({ query })} />
      {chosen && <p className="faint" data-testid="lib-price">每次请求{price(chosen.price)}。{chosen.lookup ? '答复丢失时，可以向它查下落。' : '它不能查下落：答复丢失时，要你自己到账单里核对。'}</p>}
      {chosen && discipline && !allowed && <Allow key={JSON.stringify([chosen.id, discipline])} lib={lib} database={chosen} discipline={discipline} />}
      {allowed && !known && <p className="warning" data-testid="lib-price-unread">没有读到这个数据库现在的费用，所以还不能送出。 <button onClick={() => void lib.reload('databases')}>重新读取</button></p>}
      {twin && !due && <p className="lack" data-testid="lib-twin">同样的检索已经登记过，还没有了结。请在下面那一笔接着办，不要另发一笔。</p>}
      {allowed && known && !shown && <button data-testid="lib-preview" disabled={!draft.query.trim() || twin} onClick={() => setShown(true)}>先看会送出什么</button>}
      {allowed && known && shown && !twin && <div className="sending" data-testid="lib-leaving"><p>会离开这台电脑的只有这些：</p><Leaving q={mine} /><p>送到 <b>{chosen.id}</b>，<b>{price(chosen.price)}</b>。核心会先查一遍：检索式里带了文献原文或研究数据，就不送出。</p>
        <Act main icon="compass" id="lib-send" onClick={send}>送出检索</Act> <button onClick={() => setShown(false)}>再改改</button></div>}
    </fieldset>
    {due && <p role="status">已经登记，还没有送出。费用在下面确认。</p>}
    {/* That it waits for its price is told by the search itself. */}
    <Outcome write={write.code === 'budget' && lib.now.searches ? { ...write, error: '' } : write} again={async () => after(!!await write.again())} />
  </section>
}

// Only the researcher can allow a database. The grant names it, the discipline
// and when it ends, and leaves the rest of the policy as it is.
function Allow({ lib, database, discipline }: { lib: Library; database: Database; discipline: string }) {
  const { study } = lib, at: Place = { path: 'policy/' + study.id, study, use: 'new', target: noteKey(study, 'search'), form: drafts.about(study, 'allow', JSON.stringify([database.id, discipline])) }
  const write = useWrite(at, () => lib.reload('databases')), { busy, error, run } = useAction()
  const [draft, edit] = useDraft(at, { hours: '' }), [odd, setOdd] = useState<string[]>([])
  const n = whole(draft.hours)
  const allow = () => run(async () => {
    const was = wordsOf(at.form)
    const { loss, ...now } = await api<Policy>('policy/' + encodeURIComponent(study.id) + '?synthetic=' + study.synthetic)
    if (now.study && !about(now, { study: study.id, synthetic: study.synthetic })) throw Error('读到的策略属于另一个研究 · ' + now.study)
    if (loss) throw Error('策略有版本遗失，没有发布。请先到“工作”页看过缺了什么，再重新发布策略')
    const large = inexact(now)
    setOdd(large)
    if (large.length) return
    const grant: Grant = { id: 'grant-' + newID(), executor_fingerprint: lib.executor, action: 'search_library', limits: {}, expires_at: new Date(Date.now() + n! * 3600_000).toISOString(),
      object: { study: study.id, synthetic: study.synthetic, base_run_sha256: '', selection: '', selection_version: 0, scopes: null, scripts: null, runless: { study, run: null, libraries: [{ id: database.id, disciplines: [discipline] }] } } }
    await write.send({ base_version: now.version as Base, policy: { ...now, study: study.id, synthetic: study.synthetic, grants: [...now.grants ?? [], grant] } }, { method: 'CONFIRM', wrapped: true, draft: [at.form, draft], was })
  })
  return <div className="warning" data-testid="lib-allow"><p>你还没有允许这个研究检索 {database.id} 的 {discipline}。</p>
    <fieldset disabled={write.shut}><Amount id="lib-allow-hours" label="允许多少小时" value={draft.hours} set={hours => edit({ hours })} />
      <button className="primary" data-testid="lib-allow-save" disabled={busy || !(n! > 0) || !lib.executor || !lib.now.databases} onClick={() => void allow()}>允许检索</button> <small>随时可以在“工作”页的策略里撤销。</small></fieldset>
    <Inexact id="lib-allow-inexact" what="策略" list={odd} /><Problem>{error}</Problem><Outcome write={write} again={() => void write.again()} /></div>
}

function Found({ search: s, lib }: { search: Search; lib: Library }) {
  const { study } = lib, database = lib.databases.find(d => d.id === s.query.library), results = s.record?.results ?? []
  const [text, mark] = s.state !== 'prepared' ? states[s.state] : s.asks !== null ? ['等你确认费用', 'waiting'] as const : s.agreed !== null ? ['已确认，还没送出', 'waiting'] as const : states.prepared
  const read = () => lib.reload('searches', 'databases'), { busy, run, error, setError } = useAction(read)
  // Agreeing to the price and sending are two steps of the core, and the answer to
  // either can be lost. The second goes on with the very request that waits, so that it
  // stays one search.
  const place = (path: string, what: string): Place => ({ path, study, use: 'new', target: noteKey(study, 'search', s.job), form: drafts.about(study, what, s.job) })
  const agree = useWrite(place('budget/confirm', 'accept'), read), again = useWrite(place('library/searches', 'again'), read)
  const shut = busy || agree.shut || again.shut, asking = busy || agree.shut || again.busy
  // A price counts as the latest reading has it, and after a refusal it takes another one.
  const [refused, setRefused] = useState(0), fresh = !!lib.now.searches?.includes(s as typeof lib.now.searches[number]) && lib.read.searches! > refused
  const asks = fresh && priced(s.asks) ? s.asks : undefined
  const now = lib.now.databases?.find(d => d.id === s.query.library)?.price, current = fresh && priced(now) ? now : undefined
  const resend = async (first?: boolean) => {
    // The form above may still hold the same words, and is done with once they are sent.
    const name = drafts.about(study, 'search'), { filters, ...words } = contentOf(s.query)
    const own = !Object.keys(filters).length && JSON.stringify(savedAs(name)) === JSON.stringify(words), was = wordsOf(name)
    let made: unknown
    setError('')
    try {
      // What was on screen may be older than the record that this goes on with.
      made = await (first ? again.again() : again.send(contentOf((await registered(study, s.job)).query), { id: s.request_id, ...own && { draft: [name, words] as [string, unknown], was } }))
    } catch (e) { setError((e as Error).message) }
    if (made && own) next(name, { ...words, query: '' })
    if (!made) await read()
  }
  const then = async (made: unknown) => {
    if (made) return resend()
    setRefused(lib.read.searches!)
    await read()
  }
  const accept = async () => {
    // The words that are agreed to are kept with the price until there is an answer.
    const { form } = place('budget/confirm', 'accept')
    await then(await agree.send({ job_id: s.job, amount: current }, { method: 'CONFIRM', wrapped: true, draft: [form, { query: contentOf(s.query) }] }))
  }
  const reread = <button disabled={shut} onClick={() => void run(async () => undefined)}>重新读取费用</button>
  const open = s.state === 'prepared'
  return <section className="found" data-testid={'lib-search-' + s.job} data-state={s.state}>
    <p><Chip id="lib-search-state" mark={mark}>{text}</Chip> <small>{[s.query.library, s.query.discipline, s.record && day(s.record.at)].filter(Boolean).join(' · ')}{study.synthetic && ' · 合成'}</small></p>
    {s.problem ? <p className="lack">{s.problem}。所以这里显示不出检索式{open && '，也不能确认费用或接着送出'}。</p> : <h3>{s.query.query}</h3>}
    {open && !s.problem && <Leaving q={s.query} />}
    {open && !s.request_id && <p>{s.asks !== null ? '它是助手要求的，请到“工作”页办理。' : '它在等你批准，请到“工作”页办理。'}</p>}
    {open && !!s.request_id && !s.problem && (current === undefined || s.asks !== null && asks === undefined ? <div data-testid="lib-asks-unread"><p className="warning">没有读到这次检索现在的费用，所以还不能确认。它还没有送出。</p>{reread}</div>
      : s.agreed !== null && s.agreed === current ? <div data-testid="lib-agreed"><p>你已经确认过这次费用<b>{price(current)}</b>，检索还没有送出。接着送出不用再确认。</p>
        <Act main icon="compass" id="lib-resend" disabled={shut} onClick={() => void resend()}>接着送出</Act></div>
      : s.asks === null && s.agreed === null ? <div data-testid="lib-go-on"><p>已经登记，还没有送出。数据库现在的费用是<b>{price(current)}</b>。费用和你确认过的不同时，核心不会送出，会请你再确认。</p>
        <Act main icon="compass" id="lib-resend" disabled={shut} onClick={() => void resend()}>接着送出</Act></div>
      : (s.agreed ?? asks) !== current ? <div data-testid="lib-price-moved"><p className="warning">数据库改过费用：{s.agreed === null ? '登记时' : '你确认时'}<b>{price(s.agreed ?? asks)}</b>，现在<b>{price(current)}</b>。先前的费用不算数。</p>
        <p>按现在的费用重新登记后，还要你确认才会送出。只有额度里早已写明同样的价格时，会直接送出。</p>
        <button data-testid="lib-requote" disabled={shut} onClick={() => void resend()}>按现在的费用重新登记</button></div>
      : <div><p>这次检索<b>{price(current)}</b>，还没有送出。</p>
        <Act key={current} main icon="shield" id="lib-accept" disabled={shut} onClick={() => void accept()}>{current ? '接受这次费用并送出' : '确认免费检索并送出'}</Act></div>)}
    {(s.state === 'unverified' || s.state === 'sent' || s.state === 'awaiting_adapter') && <div data-testid="lib-lost">
      <p>{s.state === 'sent' ? '答复还在路上，也可能已经丢失。' : '检索已经送出，但没有收到答复。它可能已经执行，也可能已经收费。'}核心不会自动重发，预留的费用也还没有退回。</p>
      {!!s.request_id && !s.problem && s.state !== 'awaiting_adapter' && (database?.lookup ? <button data-testid="lib-lookup" disabled={asking} onClick={() => void resend(!!again.waiting)}>向数据库查下落，不会重发</button>
        : s.state === 'sent' ? <button data-testid="lib-lookup" disabled={asking} onClick={() => void resend(!!again.waiting)}>再看一次</button> : <p className="faint">这个数据库不能查下落，要到它的账单里核对。</p>)}
      {s.state === 'unverified' && <Closing lib={lib} id={s.job} />}</div>}
    {(s.state === 'unsettled' || s.state === 'closed') && <div><p>{s.state === 'unsettled' ? '结果可以照常使用。供应方没有说清费用，要你按账单核实。' : '这一笔的费用还没有查清，仍按预留额度计。'}</p><Closing lib={lib} id={s.job} /></div>}
    <Problem>{error}</Problem>
    <Outcome write={agree} again={async () => then(await agree.again())} />
    {again.code === 'budget' ? open && <p role="status" data-testid="lib-requoted">还没有送出。请看过现在的费用再确认。</p> : <Outcome write={again} again={() => void resend(true)} />}
    {s.record && <Results search={s} lib={lib} />}
    {s.state === 'unsettled' && !s.record && <p className="lack">结果已经收到，但保存的记录读不到。</p>}
    {!!results.length && <Screening search={s} lib={lib} />}
  </section>
}

// What closes a search depends on its job, which only the core knows. A settlement that
// got no answer opens by itself.
function Closing({ lib, id }: { lib: Library; id: string }) {
  const [job, setJob] = useState<Job>(), { busy, error, run } = useAction()
  const at = settling(lib.study, id), waits = useUnanswered().some(k => belongs(k, at))
  const after = () => lib.reload('searches')
  const look = () => run(async () => setJob(await api<Job>('jobs/' + encodeURIComponent(id))))
  useEffect(() => { if (waits && !job) void look() }, [waits])
  if (!job) return <><button data-testid="lib-settle" disabled={busy} onClick={() => void look()}>了结这一笔</button><Problem>{error}</Problem></>
  return job.exec === 'exited' ? <SettleCost job={job} after={after} study={lib.study} /> : <Settle job={job} after={after} study={lib.study} open />
}

function Results({ search: s, lib }: { search: Search; lib: Library }) {
  const list = s.record!.results ?? []
  if (!list.length) return <p data-testid="lib-nothing">{s.empty}。这只说明这一次没有找到。</p>
  return <ol className="hits">{list.map((r, i) => <li key={i} data-testid="lib-hit"><b>{r.title}</b> <Chip mark={r.access === 'full' ? 'done' : r.access === 'abstract' ? 'waiting' : 'blocked'}>{s.labels[i]}</Chip>
    <small>{r.doi && 'DOI ' + r.doi}{r.source && ' · 已在资料库：' + titled(lib, r.source)}</small></li>)}
    {!!s.record!.not_obtained?.length && <p className="faint">没有取得全文的 {s.record!.not_obtained.length} 篇，要另外找到文件再导入。</p>}</ol>
}

function Screening({ search: s, lib }: { search: Search; lib: Library }) {
  const base = s.screening?.ref.version ?? 0, results = s.record!.results!
  const was = Object.fromEntries((s.screening?.content ?? []).map(x => [x.result, { decision: x.decision as string, reason: x.reason }]))
  type Made = Record<number, { decision: string; reason: string }>
  const at: Place = { path: 'library/searches/' + s.job + '/screening', study: lib.study, use: s.screening ? 'revise' : 'new', target: noteKey(lib.study, 'search', s.job), form: drafts.about(lib.study, 'screening', s.job) }
  const read = lib.now.searches?.find(x => x.job === s.job), now = read?.screening ?? undefined
  const write = useWrite(at, () => lib.reload('searches'))
  const draft = useDraftOn<{ made: Made }>(at, s.screening ?? undefined, now, () => ({ made: was }))
  const v = draft.value.made, setV = (made: Made) => draft.edit({ made })
  const made = Object.entries(v).filter(([, x]) => x.decision)
  const same = JSON.stringify(made) === JSON.stringify(Object.entries(was))
  const save = () => write.send({ base_version: draft.ready, results: made.map(([i, x]) => ({ result: Number(i), ...x })) }, { draft: draft.source })
  return <details data-testid="lib-screening"><summary>{base ? '筛选记录 v' + base + ' · 已决定 ' + Object.keys(was).length + ' / ' + results.length : '记下筛选'}</summary>
    <Conflict draft={draft} now={now} reread={() => void lib.reload('searches')}><p data-testid="lib-screening-now">v{base} · {Object.entries(was).map(([i, x]) => (results[Number(i)]?.title ?? '第 ' + i + ' 条') + '：' + (x.decision === 'include' ? '纳入' : '不纳入') + '，' + x.reason).join('；')}</p></Conflict>
    {!read && !write.waiting && !s.screening && <p className="lack" data-testid="lib-screen-unread">这次没有读到这笔检索，现在不能保存筛选。</p>}
    <fieldset disabled={write.shut}>{results.map((r, i) => <div className="choosing" key={i}><div><b>{r.title}</b></div>
      <Choice id={'lib-screen-' + i} label="决定" empty="还没有决定" value={v[i]?.decision ?? ''} options={{ include: '纳入', exclude: '不纳入' }} set={decision => setV({ ...v, [i]: { reason: v[i]?.reason ?? '', decision } })} />
      {!!v[i]?.decision && <Field id={'lib-screen-why-' + i} label="理由" value={v[i].reason} set={reason => setV({ ...v, [i]: { ...v[i], reason } })} />}</div>)}
      <button className="primary" data-testid="lib-screen-save" disabled={same || !read || draft.ready === undefined || !made.length && !s.screening || made.some(([, x]) => !x.reason.trim())} onClick={save}>保存成{nextOf(draft)}</button></fieldset>
    <Outcome write={write} again={() => void write.again()} /></details>
}
