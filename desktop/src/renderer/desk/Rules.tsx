import { useEffect, useRef, useState, type ReactNode } from 'react'
import { api } from '../../api'
import { about, actions, besides, eachStated, inexact, levels, limitNames as names, reads, stated, tooLow, whole, type Budget, type Channel, type Grant, type Limits, type Loss, type Place, type Policy, type Status } from '../../desk'
import { Amount, Choice, lost, Picked, placeKey, Problem, Study } from './parts'
import { decide, newID } from './requests'
import { useAction } from './useDesk'

type GrantObject = Grant['object']
const hour = 3600 * 1000
const scopeNames: Record<string, string> = { group: '本组', batch: '整批' }
const risky = ['model_call', 'propose', 'preview', 'run_derived', 'assist_code', 'yuki_delegate'] as const

// What is read and edited here belongs to one study. Another study starts anew,
// and an answer that comes too late finds nobody.
type PolicyProps = { place: Place; channels: Channel[]; after?: () => Promise<unknown> }
export const PolicyPanel = (props: PolicyProps) => <PolicyOf key={placeKey(props.place)} {...props} />
export const BudgetPanel = (props: { place: Place; channels: Channel[] }) => <BudgetOf key={placeKey(props.place)} {...props} />

// Publishing hands back the whole of what was read.
export const Inexact = ({ id, what, list }: { id: string; what: string; list: string[] }) => list.length ? <p className="warning" role="alert" data-testid={id}>
  这些数字超出本机能精确表示的范围，发布会改掉它们，所以不能发布整份{what} · {list.join('；')}</p> : null

// What the core says when versions are gone. Everything on screen starts empty then,
// unless the last version is still there.
const lossOf = (e: unknown) => (e as { reply?: { loss?: Loss; name?: string } }).reply
const Lost = ({ id, loss, holds, children }: { id: string; loss: Loss; holds: boolean; children: ReactNode }) =>
  <div className="warning" role="alert" data-testid={id}>
    <p>{[...loss.missing?.length ? [`第 ${loss.missing.join('、')} 版遗失或读不懂`] : [],
      ...loss.list ? [`版本清单遗失、读不懂或已过时，${loss.last ? `第 ${loss.last} 版之后可能还有` : '不知道发布过哪些版本'}`] : [],
      ...loss.unread_jobs?.length ? [`有 ${loss.unread_jobs.length} 项工作读不出用过哪一版（${loss.unread_jobs.join('、')}）`] : [],
      ...loss.exempt ? ['计量前旧工作的名单遗失或读不懂'] : []].join('；')}。{holds
      ? '现在这一版照常有效，但你确认以后才能再发布。' : '重新发布之前，要用到它的新工作都会被拒绝。'}</p>
    {children}
    <p>重新发布会成为第 {loss.last + 1} 版，并记下缺了什么。</p>
  </div>

function PolicyOf({ place, channels, after }: PolicyProps) {
  const [now, setNow] = useState<Policy>()
  const [edit, setEdit] = useState<Policy>()
  const [loss, setLoss] = useState<Loss>()
  const { busy, error, run } = useAction()
  const change = (next: (old: Policy) => Partial<Policy>) => setEdit(old => old && { ...old, ...next(old) })
  const load = () => run(async () => {
    setNow(undefined) // nothing old can be published while it is read again
    setLoss(undefined)
    const { loss: still, ...p } = await api<Policy>('policy/' + encodeURIComponent(place.study) + '?synthetic=' + !!place.synthetic).catch(e => {
      const gone = lossOf(e)?.loss
      if (!gone) throw e
      setLoss(gone)
      return { schema: '', study: place.study, synthetic: !!place.synthetic, version: 0, grants: null, channels: null, always_ask: null } as Policy
    })
    if (p.study && !about(p, place)) throw Error('读到的策略属于另一个研究 · ' + p.study)
    if (still) setLoss(still)
    setNow(p)
    setEdit(p)
  })
  useEffect(() => { if (place.study) void load() }, [])
  if (!now || !edit) return <section className="derive"><h2>策略</h2><Study place={place} /><Problem>{error}</Problem>
    <button disabled={busy || !place.study} onClick={load}>读取策略</button></section>
  const known = channels.filter(c => c.access?.executor)
  const odd = inexact(edit)
  const changed = JSON.stringify(edit) !== JSON.stringify(now)
  const setChannel = (id: string, next: { autonomy?: string; egress?: string }) => {
    const fp = channels.find(c => c.id === id)!.access!.executor
    change(({ channels }) => ({ channels: { ...channels,
      [id]: { autonomy: 'suggest', egress: 'none', ...channels?.[id], ...next, executor_fingerprint: fp } } }))
  }
  // The level counts for a channel. This machine has none.
  const list = (which: (g: Grant) => boolean, level?: string) => (edit.grants ?? []).filter(which).map(g =>
    <p key={g.id} data-testid={'policy-grant-' + g.id}>
      {actions[g.action as keyof typeof actions] ?? besides[g.action] ?? g.action} · 至 {new Date(g.expires_at).toLocaleString('zh-CN')}
      {Date.parse(g.expires_at) < Date.now() && '（已到期）'}
      {tooLow(g.action, level) && <span className="warning"> 现在不生效，自主级别至少要“{tooLow(g.action, level)}”</span>}
      {g.object.runless ? <small>{(g.object.runless.libraries ?? []).map(l => ' · ' + l.id + '（' + l.disciplines.join('、') + '）')}</small> : <small> · 基准 {g.object.base_run_sha256.slice(0, 8)}{g.object.selection && ' · 选区 ' + g.object.selection}
        {g.object.code_change_sha256 && ' · 改过的代码 ' + g.object.code_change_sha256.slice(0, 8)}
        {' · 范围 ' + ((g.object.scopes ?? []).map(s => scopeNames[s] ?? s).join('和') || '没有写明')}
        {(Object.keys(names) as (keyof Limits)[]).map(k => g.limits[k] ? ' · ' + names[k] + '上限 ' + g.limits[k] : '')}</small>}
      <button onClick={() => change(({ grants }) => ({ grants: grants!.filter(x => x.id !== g.id) }))}>撤销</button></p>)
  const others = list(g => !known.some(c => c.access!.executor === g.executor_fingerprint), 'explore')
  return <section className="derive" data-testid="policy">
    <h2>策略 <small>{loss && !now.version ? '有版本遗失' : '版本 ' + now.version}</small></h2>
    <Study place={place} />
    {loss && <Lost id="policy-lost" loss={loss} holds={now.version > 0}>
      <p>{now.version ? '下面是现在有效的授予，留下的会写进新的一版。' : '以前的授予一律不会恢复，需要的请在下面重新写。'}发布时，本研究还没有结束的工作会全部停下。</p>
    </Lost>}
    <p>没有写明的一律不允许。新增授予要写明对象、动作和到期时间。</p>
    {!known.length && <p>通道要先探测，才有可以授予的执行身份。</p>}
    {known.map(c => {
      const mine = edit.channels?.[c.id]
      return <article key={c.id} data-testid={'policy-channel-' + c.id}>
        <h3>{c.id}</h3>
        {mine && mine.executor_fingerprint !== c.access!.executor &&
          <p className="warning">执行身份已经变了，旧授予不再有效。重新选择级别才会写入新身份。</p>}
        <Choice id={'policy-autonomy-' + c.id} label="自主级别" empty="未授予" options={levels}
          value={mine?.autonomy ?? ''} set={v => v && setChannel(c.id, { autonomy: v })} />
        <Choice id={'policy-egress-' + c.id} label="可以外发" empty="未授予" options={reads}
          value={mine?.egress ?? ''} set={v => v && setChannel(c.id, { egress: v })} />
        {list(g => g.executor_fingerprint === c.access!.executor, mine?.autonomy)}
        <NewGrant key={JSON.stringify([place.run, c.access!.executor])} place={place} add={list => change(({ grants }) => ({ grants: [...grants ?? [], ...list] }))}
          executor={c.access!.executor} />
      </article>
    })}
    {others.length > 0 && <article data-testid="policy-local"><h3>本机与旧身份</h3>
      <small>在本机检索文献、试跑助手改过的代码，或给已经变更的执行身份。</small>{others}</article>}
    <fieldset data-testid="policy-risks"><legend>先停下，等我复核</legend>
      <small>选中的动作有授予也会先暂停。看过理由和独立复核后，由你批准继续。</small>
      {risky.map(a => <label key={a}><input type="checkbox" data-testid={'policy-risk-' + a} checked={!!edit.risks?.includes(a)}
        onChange={e => {
          const on = e.target.checked
          change(({ risks }) => ({ risks: [...(risks ?? []).filter(x => x !== a), ...on ? [a] : []] }))
        }} />
        {actions[a]}</label>)}
    </fieldset>
    <Inexact id="policy-inexact" what="策略" list={odd} />
    {!!now.always_ask?.length && <p>始终要问我 · {now.always_ask.join('、')}</p>}
    {(changed || loss) && <div className="warning" data-testid="policy-changed">
      <p>{loss ? '不改内容也可以发布。之后再改，等于发布新的一版。' : '有未发布的修改。发布后立即对新动作生效，已送出的工作不受影响。'}</p>
      <button className="primary" data-testid="policy-publish" disabled={busy || odd.length > 0} onClick={() => run(async () => {
        const next = await decide<Policy>('policy/' + place.study, { base_version: loss ? loss.last : now.version, ...loss && { after_loss: true },
          policy: { ...edit, study: place.study, synthetic: !!place.synthetic } }) // the first one has no study yet
        setNow(next)
        setLoss(undefined)
        // What was changed while this was published is not published yet.
        setEdit(old => old === edit ? next : old && { ...old, schema: next.schema, study: next.study, synthetic: next.synthetic, version: next.version, always_ask: next.always_ask })
        await after?.()
      })}>{loss ? '确认并重新发布策略' : '确认并发布策略'}</button>
      {changed && <button onClick={() => setEdit(now)}>放弃修改</button>}
    </div>}
    <button data-testid="policy-reload" disabled={busy} onClick={load}>重新读取</button>
    <Problem>{error}</Problem>
  </section>
}

function NewGrant({ place, executor, add }: { place: Place; executor: string; add: (g: Grant[]) => void }) {
  const { busy, error, run } = useAction()
  const [picked, setPicked] = useState<string[]>([])
  const [selection, setSelection] = useState('')
  const [scopes, setScopes] = useState('group')
  const [form, setForm] = useState({ hours: '24', cost: '', count: '', seconds: '' })
  const here = useRef(true)
  useEffect(() => { here.current = true; return () => { here.current = false } }, [])
  const flip = (a: string) => setPicked(picked.includes(a) ? picked.filter(x => x !== a) : [...picked, a])
  const hours = whole(form.hours)
  const limits: Limits = { cost: whole(form.cost), count: whole(form.count), seconds: whole(form.seconds) }
  const bad = Object.values(limits).some(Number.isNaN)
  const wide = picked.includes('read_excerpt') && !selection
  const make = () => run(async () => {
    const o = await api<GrantObject>('grant-objects/' + encodeURIComponent(place.run) + '?study=' +
      encodeURIComponent(place.study) + (selection && '&selection=' + encodeURIComponent(selection)))
    if (!here.current) return // the run or the executor on screen is another one
    if (!about(o, place)) throw Error('读到的对象属于另一个研究 · ' + o.study)
    const expires_at = new Date(Date.now() + hours! * hour).toISOString()
    add(picked.map(action => ({
      id: 'grant-' + newID(), executor_fingerprint: executor, action, limits, expires_at,
      object: { ...o, scopes: scopes === 'both' ? ['group', 'batch'] : [scopes] }
    })))
    setPicked([])
  })
  return <details data-testid="grant-new"><summary>新增授予</summary>
    <small>只对当前基准运行有效 · {place.run || '先在科技树选一个运行'}</small>
    {/* The answer is for the grant as it was asked, so that one stays as it is. */}
    <fieldset disabled={busy}>
    {Object.entries(actions).map(([id, text]) => <label key={id}><input type="checkbox" data-testid={'grant-' + id}
      checked={picked.includes(id)} onChange={() => flip(id)} />{text}</label>)}
    <Picked id="grant-selection" empty="只用于不带选区的工作" place={place} value={selection} set={setSelection} />
    <small>授予只对选区完全相同的工作有效。整批方案不带选区，本组方案带任务的选区，两种都要做时各加一次。</small>
    {bad && <p className="warning">上限要填正整数，或者留空。</p>}
    {wide && <p className="warning">读取原句必须指定选区。</p>}
    <Choice id="grant-scope" label="方案范围" value={scopes} set={setScopes}
      options={{ ...scopeNames, both: '本组和整批' }} />
    <Amount id="grant-hours" label="有效小时数" value={form.hours} set={v => setForm({ ...form, hours: v })} />
    <Amount id="grant-cost" label="费用上限，可留空" value={form.cost} set={v => setForm({ ...form, cost: v })} />
    <Amount id="grant-count" label="次数上限，可留空" value={form.count} set={v => setForm({ ...form, count: v })} />
    <Amount id="grant-seconds" label="机器秒数上限，可留空" value={form.seconds}
      set={v => setForm({ ...form, seconds: v })} />
    <button data-testid="grant-add" onClick={make}
      disabled={busy || !picked.length || wide || bad || lost(place, selection) || !place.run || !hours}>加入草稿</button>
    </fieldset>
    <Problem>{error}</Problem>
  </details>
}

function BudgetOf({ place, channels }: { place: Place; channels: Channel[] }) {
  const [now, setNow] = useState<Budget>()
  const [loss, setLoss] = useState<Loss>()
  const [study, setStudy] = useState<Record<string, string>>({})
  const [prices, setPrices] = useState<Record<string, string>>({})
  const [free, setFree] = useState(false)
  const [gone, setGone] = useState<string[]>([])
  const { busy, error, run } = useAction()
  const load = () => run(async () => {
    setNow(undefined)
    setLoss(undefined)
    setFree(false)
    setGone([])
    const b = await api<Budget>('budget?study=' + encodeURIComponent(place.study) + '&synthetic=' + !!place.synthetic).catch(e => {
      const lack = lossOf(e)
      if (!lack?.loss || !lack.name) throw e
      setLoss(lack.loss)
      return { name: lack.name, config: { schema: '', version: 0, studies: null, channels: null, prices: null } } as Budget
    })
    if (!b.name) throw Error('读到的额度没有写明属于哪个研究')
    if (b.loss) setLoss(b.loss)
    setNow(b)
    setStudy(Object.fromEntries(Object.entries(b.config.studies?.[b.name] ?? {}).map(([k, v]) => [k, String(v)])))
    setPrices(Object.fromEntries(Object.entries(b.config.prices ?? {}).map(([k, v]) => [k, String(v)])))
  })
  useEffect(() => { if (place.study) void load() }, [])
  if (!now) return <section className="derive"><h2>额度</h2><Study place={place} /><Problem>{error}</Problem>
    <button disabled={busy || !place.study} onClick={load}>读取额度</button></section>
  const s = now.status // not known after a loss, or if the use cannot be told
  const paid = channels.map(c => c.id + '/' + (c.provider === 'yuki' ? 'yuki_delegate' : c.provider === 'assist' ? 'assist_code' : 'model_call'))
  // The core reads a limit of zero as none, so the form does not take one.
  const numbers = (from: Record<string, string>) =>
    Object.fromEntries(Object.entries(from).filter(([, v]) => v.trim()).map(([k, v]) => [k, whole(v, 0)]))
  const wrong = (from: Record<string, string>, least: number) => Object.values(from).some(v => Number.isNaN(whole(v, least)))
  const bad = wrong(study, 1) || wrong(prices, 0)
  const odd = inexact(now.config)
  // An earlier limit names only the id. It holds until this study gets its own, so a
  // form that was left empty takes it away only if the researcher says so. After a loss
  // an empty form says that there is none.
  const typed = Object.keys(numbers(study)).length > 0
  const { studies, channels: each } = now.config
  const older = stated(s?.older)
  const olderEach = eachStated(s?.older_channels)
  const own = typed || studies?.[now.name] || loss || s?.unsaid || older && free ? { [now.name]: numbers(study) } : {}
  // Limits that no study and no channel has go only when the researcher says so.
  // The same name can be among the limits of the other sort, and there it may hold.
  const wild = [...(now.misplaced?.studies ?? []).map(k => ({ id: 'studies-' + k, what: '研究', name: k, limits: studies?.[k] })),
    ...(now.misplaced?.channels ?? []).map(k => ({ id: 'channels-' + k, what: '通道', name: k, limits: each?.[k] }))]
  const kept = (sort: string, from: Record<string, Limits> | null) => from && Object.fromEntries(Object.entries(from).filter(([k]) => !gone.includes(sort + k)))
  return <section className="derive" data-testid="budget">
    <h2>额度 <small>{loss && !now.config.version ? '有版本遗失' : '版本 ' + now.config.version}</small></h2>
    <Study place={place} />
    {loss && <Lost id="budget-lost" loss={loss} holds={now.config.version > 0}>
      <p>{now.config.version ? '现在的上限和价格会原样写进新的一版。没有自己上限的研究，发布后要各自重新写明，写明之前不会派出新工作。本研究的上限以下面填写的为准，留空表示不设上限。'
        : '以前的上限和价格一律不会恢复，请重新写。这里只写本研究的上限，其他研究要各自重新写明，写明之前不会派出新工作。'}已经开始的工作不会停下，用量照常计入。</p>
    </Lost>}
    {s?.unsaid && <p className="warning" data-testid="budget-unsaid">额度遗失过，本研究的上限还没有重新写明，新工作会被拒绝。留空并发布，表示不设上限。</p>}
    {now.unverified && <p className="warning" data-testid="budget-unverified">本研究已用多少核实不了，核实以前不会派出新工作 · {now.unverified}</p>}
    {s && <><p data-testid="budget-status">已用 {s.Consumed} · 预留 {s.Committed}{s.Unknown > 0 && `（其中费用未知 ${s.Unknown}）`} · 排队 {s.Queued}</p>
    <p>机器秒数 {s.Seconds} · 进程 {s.Processes} · 次数 {s.Count}</p>
    {!!s.unclear?.length && <p className="warning" data-testid="budget-unclear">另有 {s.unclear.length} 项工作的用量归属不明，可能也算在本研究 · {s.unclear.join('、')}</p>}</>}
    {wild.length > 0 && <div className="warning" data-testid="budget-misplaced">
      <p>这些上限没有对应的研究或通道，从来没有生效。删掉以后才能发布。</p>
      {wild.map(w => <label key={w.id}><input type="checkbox" data-testid={'budget-drop-' + w.id} disabled={busy} checked={gone.includes(w.id)}
        onChange={e => { const on = e.target.checked; setGone(old => on ? [...old, w.id] : old.filter(x => x !== w.id)) }} />删掉{w.what}上限“{w.name}” · {stated(w.limits) || '没有写数值'}</label>)}
    </div>}
    <h3>本研究上限</h3>
    {older && <div className="warning" data-testid="budget-older">
      <p>本研究还没有自己的上限，正在沿用以前只写编号「{place.study}」的上限：{older}。{loss ? '发布以后不再沿用，要保留请写在下面。' : '填写下面任何一项，就改用本研究自己的上限，没填的项不设上限。'}</p>
      {!loss && <label><input type="checkbox" data-testid="budget-free" disabled={busy || typed} checked={free && !typed}
        onChange={e => setFree(e.target.checked)} />本研究不设上限，不再沿用</label>}
    </div>}
    {olderEach && <p className="warning" data-testid="budget-older-channels">这些通道正在沿用以前只写编号「{place.study}」的上限 · {olderEach}</p>}
    {(Object.keys(names) as (keyof Limits)[]).map(k => <Amount key={k} id={'budget-' + k} label={names[k] + '，留空为不设'}
      disabled={busy} value={study[k] ?? ''} set={v => setStudy({ ...study, [k]: v })} />)}
    <h3>单次价格</h3>
    <small>没有价格的通道，每次都要先确认费用。</small>
    {[...new Set([...paid, ...Object.keys(prices)])].map(k => <Amount key={k} id={'price-' + k} label={k} disabled={busy}
      value={prices[k] ?? ''} set={v => setPrices({ ...prices, [k]: v })} />)}
    {bad && <p className="warning">上限要填正整数，不想花费就撤销授予。价格可以是 0。</p>}
    <Inexact id="budget-inexact" what="额度" list={odd} />
    <button className="primary" data-testid="budget-publish" disabled={busy || bad || odd.length > 0 || wild.some(w => !gone.includes(w.id))} onClick={() => run(async () => {
      await decide('budget', { base_version: loss ? loss.last : now.config.version, ...loss && { after_loss: true }, config: { ...now.config,
        studies: { ...kept('studies-', studies), ...own }, channels: kept('channels-', each), prices: numbers(prices) } })
      await load()
    })}>{loss ? '确认并重新发布额度' : '确认并发布额度'}</button>
    <button disabled={busy} onClick={load}>重新读取</button>
    <Problem>{error}</Problem>
  </section>
}
