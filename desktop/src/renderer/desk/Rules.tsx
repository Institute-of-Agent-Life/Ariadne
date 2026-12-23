import { useEffect, useRef, useState } from 'react'
import { api } from '../../api'
import { about, actions, inexact, levels, reads, tooLow, whole, type Budget, type Channel, type Grant, type Limits, type Place, type Policy } from '../../desk'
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
const Inexact = ({ id, what, list }: { id: string; what: string; list: string[] }) => list.length ? <p className="warning" role="alert" data-testid={id}>
  这些数字超出本机能精确表示的范围，发布会改掉它们，所以不能发布整份{what} · {list.join('；')}</p> : null

function PolicyOf({ place, channels, after }: PolicyProps) {
  const [now, setNow] = useState<Policy>()
  const [edit, setEdit] = useState<Policy>()
  const { busy, error, run } = useAction()
  const change = (next: (old: Policy) => Partial<Policy>) => setEdit(old => old && { ...old, ...next(old) })
  const load = () => run(async () => {
    setNow(undefined) // nothing old can be published while it is read again
    const p = await api<Policy>('policy/' + encodeURIComponent(place.study) + '?synthetic=' + !!place.synthetic)
    if (p.study && !about(p, place)) throw Error('读到的策略属于另一个研究 · ' + p.study)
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
      {actions[g.action as keyof typeof actions] ?? g.action} · 至 {new Date(g.expires_at).toLocaleString('zh-CN')}
      {Date.parse(g.expires_at) < Date.now() && '（已到期）'}
      {tooLow(g.action, level) && <span className="warning"> 现在不生效，自主级别至少要“{tooLow(g.action, level)}”</span>}
      <small> · 基准 {g.object.base_run_sha256.slice(0, 8)}{g.object.selection && ' · 选区 ' + g.object.selection}
        {g.object.code_change_sha256 && ' · 改过的代码 ' + g.object.code_change_sha256.slice(0, 8)}
        {' · 范围 ' + ((g.object.scopes ?? []).map(s => scopeNames[s] ?? s).join('和') || '没有写明')}
        {(Object.keys(names) as (keyof Limits)[]).map(k => g.limits[k] ? ' · ' + names[k] + '上限 ' + g.limits[k] : '')}</small>
      <button onClick={() => change(({ grants }) => ({ grants: grants!.filter(x => x.id !== g.id) }))}>撤销</button></p>)
  const others = list(g => !known.some(c => c.access!.executor === g.executor_fingerprint), 'explore')
  return <section className="derive" data-testid="policy">
    <h2>策略 <small>版本 {now.version}</small></h2>
    <Study place={place} />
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
        <NewGrant key={place.run + c.access!.executor} place={place} add={list => change(({ grants }) => ({ grants: [...grants ?? [], ...list] }))}
          executor={c.access!.executor} />
      </article>
    })}
    {others.length > 0 && <article data-testid="policy-local"><h3>本机与旧身份</h3>
      <small>在本机试跑助手改过的代码，或给已经变更的执行身份。</small>{others}</article>}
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
    {changed && <div className="warning" data-testid="policy-changed">
      <p>有未发布的修改。发布后立即对新动作生效，已送出的工作不受影响。</p>
      <button className="primary" data-testid="policy-publish" disabled={busy || odd.length > 0} onClick={() => run(async () => {
        const next = await decide<Policy>('policy/' + place.study, { base_version: now.version,
          policy: { ...edit, study: place.study, synthetic: !!place.synthetic } }) // the first one has no study yet
        setNow(next)
        // What was changed while this was published is not published yet.
        setEdit(old => old === edit ? next : old && { ...old, schema: next.schema, study: next.study, synthetic: next.synthetic, version: next.version, always_ask: next.always_ask })
        await after?.()
      })}>确认并发布策略</button>
      <button onClick={() => setEdit(now)}>放弃修改</button>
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

const names: Record<keyof Limits, string> = { cost: '费用', seconds: '机器秒数', processes: '同时进程', count: '次数' }
function BudgetOf({ place, channels }: { place: Place; channels: Channel[] }) {
  const [now, setNow] = useState<Budget>()
  const [study, setStudy] = useState<Record<string, string>>({})
  const [prices, setPrices] = useState<Record<string, string>>({})
  const { busy, error, run } = useAction()
  const load = () => run(async () => {
    setNow(undefined)
    const b = await api<Budget>('budget?study=' + encodeURIComponent(place.study) + '&synthetic=' + !!place.synthetic)
    if (!b.name) throw Error('读到的额度没有写明属于哪个研究')
    setNow(b)
    setStudy(Object.fromEntries(Object.entries(b.config.studies?.[b.name] ?? {}).map(([k, v]) => [k, String(v)])))
    setPrices(Object.fromEntries(Object.entries(b.config.prices ?? {}).map(([k, v]) => [k, String(v)])))
  })
  useEffect(() => { if (place.study) void load() }, [])
  if (!now) return <section className="derive"><h2>额度</h2><Study place={place} /><Problem>{error}</Problem>
    <button disabled={busy || !place.study} onClick={load}>读取额度</button></section>
  const s = now.status
  const paid = channels.map(c => c.id + '/' + (c.provider === 'yuki' ? 'yuki_delegate' : c.provider === 'assist' ? 'assist_code' : 'model_call'))
  // The core reads a limit of zero as none, so the form does not take one.
  const numbers = (from: Record<string, string>) =>
    Object.fromEntries(Object.entries(from).filter(([, v]) => v.trim()).map(([k, v]) => [k, whole(v, 0)]))
  const wrong = (from: Record<string, string>, least: number) => Object.values(from).some(v => Number.isNaN(whole(v, least)))
  const bad = wrong(study, 1) || wrong(prices, 0)
  const odd = inexact(now.config)
  // An earlier limit names only the id. It holds until this study gets its own,
  // so a form that was left empty does not take it away.
  const own = Object.keys(numbers(study)).length || now.config.studies?.[now.name] ? { [now.name]: numbers(study) } : {}
  return <section className="derive" data-testid="budget">
    <h2>额度 <small>版本 {now.config.version}</small></h2>
    <Study place={place} />
    <p data-testid="budget-status">已用 {s.Consumed} · 预留 {s.Committed}{s.Unknown > 0 && `（其中费用未知 ${s.Unknown}）`} · 排队 {s.Queued}</p>
    <p>机器秒数 {s.Seconds} · 进程 {s.Processes} · 次数 {s.Count}</p>
    <h3>本研究上限</h3>
    {(Object.keys(names) as (keyof Limits)[]).map(k => <Amount key={k} id={'budget-' + k} label={names[k] + '，留空为不设'}
      disabled={busy} value={study[k] ?? ''} set={v => setStudy({ ...study, [k]: v })} />)}
    <h3>单次价格</h3>
    <small>没有价格的通道，每次都要先确认费用。</small>
    {[...new Set([...paid, ...Object.keys(prices)])].map(k => <Amount key={k} id={'price-' + k} label={k} disabled={busy}
      value={prices[k] ?? ''} set={v => setPrices({ ...prices, [k]: v })} />)}
    {bad && <p className="warning">上限要填正整数，不想花费就撤销授予。价格可以是 0。</p>}
    <Inexact id="budget-inexact" what="额度" list={odd} />
    <button className="primary" data-testid="budget-publish" disabled={busy || bad || odd.length > 0} onClick={() => run(async () => {
      await decide('budget', { base_version: now.config.version, config: { ...now.config,
        studies: { ...now.config.studies, ...own }, prices: numbers(prices) } })
      await load()
    })}>确认并发布额度</button>
    <button disabled={busy} onClick={load}>重新读取</button>
    <Problem>{error}</Problem>
  </section>
}
