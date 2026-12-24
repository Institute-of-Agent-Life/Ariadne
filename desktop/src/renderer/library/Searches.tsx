import { useState } from 'react'
import { api } from '../../api'
import type { Grant, Job, Policy } from '../../desk'
import type { Database, Query, Search, SearchState } from '../../library'
import { noteKey } from '../treeGraph'
import type { Place } from '../research/asking'
import { Amount, Chip, Choice, Field, Problem } from '../desk/parts'
import { ask, decide, newID, type Kept } from '../desk/requests'
import { Settle, SettleCost } from '../desk/Settle'
import { useAction } from '../desk/useDesk'
import { priced, whole, type Mark } from '../../desk'
import { Act } from '../research/fields'
import { Conflict, drafts, nextOf, Outcome, useDraft, useDraftOn, useWrite } from '../research/writes'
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

const requestOf = (lib: Library, id: string, q: Query): Kept => ({ id, method: 'POST', path: 'library/searches', flat: true,
  body: { library: q.library, discipline: q.discipline, query: q.query, filters: q.filters ?? {}, study: lib.study } })

function Ask({ lib }: { lib: Library }) {
  const name = drafts.about(lib.study, 'search')
  const at: Place = { path: 'library/searches', study: lib.study, use: 'new', target: noteKey(lib.study, 'search'), form: name }
  const write = useWrite(at, () => lib.reload('searches'))
  const [draft, change] = useDraft(at, { library: '', discipline: '', query: '' })
  const [shown, setShown] = useState(false)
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
    if (made) change({ library: chosen?.id ?? draft.library, discipline, query: '' }) // the next one most likely goes there too
    setShown(false)
    await lib.reload('searches') // one that waits for its price is there too
  }
  if (lib.read.databases && !lib.databases.length) return <section data-testid="lib-ask"><h3>检索文献库</h3>
    <p>现在没有接通的文献库，所以还不能从这里检索。</p><p className="faint">可以在别处检索，再把文件导入到“文献”。</p></section>
  if (!lib.databases.length) return null
  const due = !!write.error && lib.searches.some(s => s.asks !== null && s.query.library === chosen?.id && s.query.query === draft.query)
  return <section data-testid="lib-ask"><h3>新的检索</h3>
    <fieldset disabled={write.shut}>
      <div className="pair"><Choice id="lib-database" label="数据库" empty={only ? undefined : '请选择'} value={chosen?.id ?? draft.library} set={library => edit({ library, discipline: '' })} options={Object.fromEntries(lib.databases.map(d => [d.id, d.id]))} />
        {chosen && <Choice id="lib-discipline" label="学科" empty={chosen.disciplines.length === 1 ? undefined : '请选择'} value={discipline} set={discipline => edit({ discipline })} options={Object.fromEntries(chosen.disciplines.map(d => [d, d]))} />}</div>
      <Field id="lib-query" label="检索式" value={draft.query} set={query => edit({ query })} />
      {chosen && <p className="faint" data-testid="lib-price">每次请求{price(chosen.price)}。{chosen.lookup ? '答复丢失时，可以向它查下落。' : '它不能查下落：答复丢失时，要你自己到账单里核对。'}</p>}
      {chosen && discipline && !allowed && <Allow key={JSON.stringify([chosen.id, discipline])} lib={lib} database={chosen} discipline={discipline} />}
      {allowed && !known && <p className="warning" data-testid="lib-price-unread">没有读到这个数据库现在的费用，所以还不能送出。 <button onClick={() => void lib.reload('databases')}>重新读取</button></p>}
      {allowed && known && !shown && <button data-testid="lib-preview" disabled={!draft.query.trim()} onClick={() => setShown(true)}>先看会送出什么</button>}
      {allowed && known && shown && <div className="sending" data-testid="lib-leaving"><p>会离开这台电脑的只有这些：</p><blockquote>{draft.query}</blockquote><p>送到 <b>{chosen.id}</b>（{discipline}），<b>{price(chosen.price)}</b>。核心会先查一遍：检索式里带了文献原文或研究数据，就不送出。</p>
        <Act main icon="compass" id="lib-send" onClick={send}>送出检索</Act> <button onClick={() => setShown(false)}>再改改</button></div>}
    </fieldset>
    {due && <p role="status">已经登记，还没有送出。费用在下面确认。</p>}
    <Outcome write={due ? { ...write, error: '' } : write} again={async () => after(!!await write.again())} />
  </section>
}

// Only the researcher can allow a database. The grant names it, the discipline
// and when it ends, and leaves the rest of the policy as it is.
function Allow({ lib, database, discipline }: { lib: Library; database: Database; discipline: string }) {
  const [hours, setHours] = useState(''), { busy, error, run } = useAction()
  const n = whole(hours)
  const allow = () => run(async () => {
    const now = await api<Policy>('policy/' + encodeURIComponent(lib.study.id))
    if (now.study && now.study !== lib.study.id) throw Error('读到的策略属于另一个研究 · ' + now.study)
    const grant: Grant = { id: 'grant-' + newID(), executor_fingerprint: lib.executor, action: 'search_library', limits: {}, expires_at: new Date(Date.now() + n! * 3600_000).toISOString(),
      object: { study: lib.study.id, base_run_sha256: '', selection: '', selection_version: 0, scopes: null, scripts: null, runless: { study: lib.study, run: null, libraries: [{ id: database.id, disciplines: [discipline] }] } as Grant['object']['runless'] } }
    await decide('policy/' + lib.study.id, { base_version: now.version, policy: { ...now, study: lib.study.id, grants: [...now.grants ?? [], grant] } })
    await lib.reload('databases')
  })
  return <div className="warning" data-testid="lib-allow"><p>你还没有允许这个研究检索 {database.id} 的 {discipline}。</p>
    <Amount id="lib-allow-hours" label="允许多少小时" value={hours} set={setHours} />
    <button className="primary" data-testid="lib-allow-save" disabled={busy || !(n! > 0) || !lib.executor || !lib.now.databases} onClick={allow}>允许检索</button> <small>随时可以在“工作”页的策略里撤销。</small><Problem>{error}</Problem></div>
}

function Found({ search: s, lib }: { search: Search; lib: Library }) {
  const [text, mark] = s.state === 'prepared' && s.asks !== null ? ['等你确认费用', 'waiting'] as const : states[s.state]
  const { busy, error, run } = useAction(() => lib.reload('searches', 'databases'))
  // A price counts as the latest reading has it, and after a refusal it takes another one.
  const [refused, setRefused] = useState(0), fresh = !!lib.now.searches?.includes(s as typeof lib.now.searches[number]) && lib.read.searches! > refused
  const asks = fresh && priced(s.asks) ? s.asks : undefined
  const results = s.record?.results ?? [], database = lib.databases.find(d => d.id === s.query.library)
  const again = () => ask(requestOf(lib, s.request_id, s.query))
  // Agreeing and sending are two steps of the core. The second goes on with the
  // very request that waits, so that it stays one search.
  const accept = () => run(async () => {
    try {
      await decide('budget/confirm', { job_id: s.job, amount: asks })
      await again()
    } catch (e) {
      setRefused(lib.read.searches!)
      void lib.reload('searches', 'databases')
      throw e
    }
  })
  return <section className="found" data-testid={'lib-search-' + s.job} data-state={s.state}>
    <p><Chip id="lib-search-state" mark={mark}>{text}</Chip> <small>{[s.query.library, s.query.discipline, s.record && day(s.record.at)].filter(Boolean).join(' · ')}{lib.study.synthetic && ' · 合成'}</small></p>
    {s.problem ? <p className="lack">{s.problem}。所以这里显示不出检索式。</p> : <h3>{s.query.query}</h3>}
    {s.asks !== null && (asks === undefined ? <div data-testid="lib-asks-unread"><p className="warning">没有读到这次检索现在的费用，所以还不能确认。它还没有送出。</p>
      <button disabled={busy} onClick={() => run(async () => undefined)}>重新读取费用</button></div> : <div><p>这次检索<b>{price(asks)}</b>，还没有送出。</p>
      {s.request_id ? <Act key={asks} main icon="shield" id="lib-accept" disabled={busy} onClick={accept}>{asks ? '接受这次费用并送出' : '确认免费检索并送出'}</Act> : <p>它是助手要求的，请到“工作”页办理。</p>}</div>)}
    {s.state === 'prepared' && s.asks === null && <p>它在等你批准，请到“工作”页办理。</p>}
    {(s.state === 'unverified' || s.state === 'sent' || s.state === 'awaiting_adapter') && <div data-testid="lib-lost">
      <p>{s.state === 'sent' ? '答复还在路上，也可能已经丢失。' : '检索已经送出，但没有收到答复。它可能已经执行，也可能已经收费。'}核心不会自动重发，预留的费用也还没有退回。</p>
      {!!s.request_id && !s.problem && s.state !== 'awaiting_adapter' && (database?.lookup ? <button data-testid="lib-lookup" disabled={busy} onClick={() => run(again)}>向数据库查下落，不会重发</button>
        : s.state === 'sent' ? <button data-testid="lib-lookup" disabled={busy} onClick={() => run(again)}>再看一次</button> : <p className="faint">这个数据库不能查下落，要到它的账单里核对。</p>)}
      {s.state === 'unverified' && <Closing lib={lib} id={s.job} />}</div>}
    {(s.state === 'unsettled' || s.state === 'closed') && <div><p>{s.state === 'unsettled' ? '结果可以照常使用。供应方没有说清费用，要你按账单核实。' : '这一笔的费用还没有查清，仍按预留额度计。'}</p><Closing lib={lib} id={s.job} /></div>}
    <Problem>{error}</Problem>
    {s.record && <Results search={s} lib={lib} />}
    {s.state === 'unsettled' && !s.record && <p className="lack">结果已经收到，但保存的记录读不到。</p>}
    {!!results.length && <Screening search={s} lib={lib} />}
  </section>
}

// What closes a search depends on its job, which only the core knows.
function Closing({ lib, id }: { lib: Library; id: string }) {
  const [job, setJob] = useState<Job>(), { busy, error, run } = useAction()
  const after = () => lib.reload('searches')
  if (!job) return <><button data-testid="lib-settle" disabled={busy} onClick={() => run(async () => setJob(await api<Job>('jobs/' + encodeURIComponent(id))))}>了结这一笔</button><Problem>{error}</Problem></>
  return job.exec === 'exited' ? <SettleCost job={job} after={after} /> : <Settle job={job} after={after} open />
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
      <button className="primary" data-testid="lib-screen-save" disabled={same || !read || draft.ready === undefined || !made.length || made.some(([, x]) => !x.reason.trim())} onClick={save}>保存成{nextOf(draft)}</button></fieldset>
    <Outcome write={write} again={() => void write.again()} /></details>
}
