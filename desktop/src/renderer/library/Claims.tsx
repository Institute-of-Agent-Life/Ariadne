import { useState } from 'react'
import { designs, relations, sameRef, roles, statistics, strengths, type Claim, type Claimed, type Quoted, type Role, type Statement, type Statistic } from '../../library'
import type { Ref } from '../../research'
import { Chip, Choice, Field, lines, Problem } from '../desk/parts'
import { newID, useUnanswered } from '../desk/requests'
import { Act } from '../research/fields'
import { drafts, Outcome, Outdated, useDraftOn, useWrite } from '../research/writes'
import { Cited, Empty, latestOf, Missing, passageMark, Stages, titled, why, type TabProps } from './bits'
import { intervals, numbers } from './numbers'
import { place } from './text'
import type { Library } from './useLibrary'

export function Claims({ lib, go }: TabProps) {
  const [form, setForm] = useState<string>()
  const open = (q: Quoted) => go({ tab: 'papers', source: q.content.source, page: q.content.loc.page })
  return <>
    <Missing lib={lib} of={['claims', 'passages', 'sources']} />
    {form === undefined ? <Act main icon="add" id="claim-new" disabled={!lib.read.claims} onClick={() => setForm('')}>写一条主张</Act> : form === '' && <ClaimForm key="new" lib={lib} open={open} close={() => setForm(undefined)} />}
    <Empty lib={lib} name="claims">还没有主张。先在文献里标出原句，再写它说了什么。</Empty>
    {lib.claims.map(c => form === c.ref.id ? <ClaimForm key={c.ref.id} lib={lib} now={c} open={open} close={() => setForm(undefined)} />
      : <ClaimCard key={c.ref.id} claim={c} lib={lib} open={open} edit={() => setForm(c.ref.id)} review={() => go({ tab: 'reviews' })} />)}
  </>
}

const scopeOf = ({ scope: s }: Statement) => [s.population, s.setting, s.time, designs[s.design], s.n === null ? '' : 'n = ' + s.n].filter(Boolean).join(' · ')

// Without the ways on, it shows the whole of a version beside what is being written.
function ClaimCard({ claim, lib, open, edit, review }: { claim: Claimed; lib: Library; open: (q: Quoted) => void; edit?: () => void; review?: () => void }) {
  const { content: c, ref, missing } = claim
  const adopted = c.status === 'adopted'
  // That nobody adopted it yet says nothing about its evidence.
  const stops = [...new Set([...missing ?? [], ...claim.usable.reasons ?? []])].filter(code => code !== 'not_adopted')
  const only = !!c.passages.length && c.passages.every(p => p.role === 'background')
  return <section className="claim" data-testid={'claim-' + ref.id}>
    <p className="chips"><Stages list={[['提出', c.origin ? '模型提议' : '你写的', c.origin ? 'waiting' : 'ended'],
      ['证据核验', claim.usable.ok ? '相符，可用' : why(stops) || '相符', stops.length ? 'blocked' : 'done'],
      ['研究者', adopted ? '已采纳' : '还没有采纳', adopted ? 'done' : 'waiting']]} /></p>
    <h3>{c.text} <small>v{ref.version}{lib.study.synthetic && ' · 合成'}</small></h3>
    <p><Chip mark="ended">{relations[c.relation]}</Chip> {claim.direction === 'unverified' && <Chip id="claim-direction" mark="waiting">因果方向待检验</Chip>} {only && <Chip mark="waiting">只作背景</Chip>} <small>力度 {strengths[c.strength]} · {scopeOf(c)}</small></p>
    {c.boundary && <p><small>边界</small> {c.boundary}</p>}
    {c.refutes && <p data-testid="claim-refutes"><small>反例</small> 不符合“{c.refutes.proposition}”。只能推到：{c.inference_scope}。这不说明反例有多常见。</p>}
    {c.statistics.map((s, i) => <p key={i} data-testid="claim-statistic"><small>{statistics[s.kind]}</small> <b>{s.value}</b>{s.unit === 'percent' && !/[%％]/.test(s.value) && '%'}{s.interval && ' [' + s.interval.join(', ') + ']'} <Chip mark={s.check === 'ok' ? 'done' : 'blocked'}>{s.check === 'ok' ? '与原文相符' : '统计量与原文不符'}</Chip></p>)}
    {!edit && !!c.constructs?.length && <p><small>概念</small> {c.constructs.map(x => typeof x === 'string' ? x : x.id).join('、')}</p>}
    <details open={!edit || undefined}><summary>{c.passages.length ? c.passages.length + ' 条依据' : '还没有依据'}</summary>{c.passages.map(p => <Cited key={p.ref.id + p.ref.version} lib={lib} at={p.ref} role={p.role} open={open} />)}</details>
    {edit && <div className="acts"><Act icon="pen" id="claim-edit" onClick={edit}>改写成 v{ref.version + 1}</Act>
      {review && claim.usable.reasons?.includes('review_open') && <Act icon="alert" id="claim-to-review" onClick={review}>去复核</Act>}
      {!adopted && <Adopt claim={claim} lib={lib} />}</div>}
  </section>
}

function Adopt({ claim, lib }: { claim: Claimed; lib: Library }) {
  const [open, setOpen] = useState(false)
  const name = drafts.about(lib.study, 'adopt', claim.ref.id), latest = claim.ref.version
  const draft = useDraftOn(name, latest, () => ({ reason: '' }), useUnanswered().find(k => k.draft?.name === name))
  const write = useWrite<Claim>('library/claims/' + claim.ref.id + '/adopt', lib.study, () => lib.reload('claims'))
  const stops = claim.missing ?? [], { reason } = draft.value
  const save = () => write.send({ base_version: draft.base, reason }, { draft: draft.source })
  if (stops.length && !write.waiting) return <span className="why" data-testid="claim-stops">还不能采纳 · {why(stops)}</span>
  if (!open && !write.waiting) return <Act main icon="shield" id="claim-adopt" onClick={() => setOpen(true)}>采纳</Act>
  return <div className="jotted"><Outdated draft={draft} latest={latest} />
    <fieldset disabled={write.shut}><Field id="claim-reason" label="为什么采纳，用你自己的话写" value={reason} set={reason => draft.edit({ reason })} />
      <button className="primary" data-testid="claim-adopt-save" disabled={!reason.trim() || draft.stale} onClick={save}>采纳 v{draft.base}</button> <button onClick={() => setOpen(false)}>先不采纳</button></fieldset>
    <Outcome write={write} again={save} /></div>
}

type Draft = Omit<Statement, 'constructs' | 'scope' | 'relation' | 'strength' | 'refutes'> & {
  relation: string; strength: string; constructs: string; population: string; setting: string; time: string; design: string; n: string; refuted: string; statistics: Statistic[]
}
const draftOf = (c?: Claim): Draft => ({ text: c?.text ?? '', relation: c?.relation ?? '', strength: c?.strength ?? '', measure: c?.measure ?? null, measurable: c?.measurable ?? 'pending',
  constructs: (c?.constructs ?? []).filter(x => typeof x === 'string').join('\n'), population: c?.scope.population ?? '', setting: c?.scope.setting ?? '', time: c?.scope.time ?? '',
  design: c?.scope.design ?? '', n: c?.scope.n == null ? '' : String(c.scope.n), passages: c?.passages ?? [], boundary: c?.boundary ?? '', refuted: c?.refutes?.proposition ?? '',
  inference_scope: c?.inference_scope ?? '', statistics: (c?.statistics ?? []).map(({ kind, value, unit, interval, passage, value_span, interval_span }) => ({ kind, value, unit, interval, passage, value_span, interval_span })) })

// Nothing is filled in for the researcher: what is not known stays blank.
function ClaimForm({ lib, now, open, close }: { lib: Library; now?: Claimed; open: (q: Quoted) => void; close: () => void }) {
  const mine = (b: Record<string, unknown>) => now ? b.id === now.ref.id : b.base_version === 0
  const write = useWrite<Claim>('library/claims', lib.study, () => lib.reload('claims'), mine)
  const draft = useDraftOn<Draft>(drafts.about(lib.study, 'claim', now?.ref.id), now?.ref.version ?? 0, () => draftOf(now?.content), write.waiting)
  const { value: v, edit } = draft
  const n = v.n.trim(), odd = !!n && !/^[1-9]\d{0,8}$/.test(n)
  const lacks = [!v.text.trim() && '主张', !v.relation && '是哪种关系', !v.design && '研究设计', !v.strength && '力度', v.refuted.trim() && !v.inference_scope.trim() && '反例能推到哪里'].filter(Boolean)
  const save = async () => {
    const made = await write.send({ id: now?.ref.id ?? 'c-' + newID().slice(0, 12), base_version: draft.base, text: v.text, relation: v.relation, constructs: [...(now?.content.constructs ?? []).filter(x => typeof x !== 'string'), ...lines(v.constructs)],
      measure: v.measure, measurable: v.measurable, scope: { population: v.population, setting: v.setting, time: v.time, design: v.design, n: n ? Number(n) : null },
      passages: v.passages, boundary: v.boundary, strength: v.strength, refutes: v.refuted.trim() ? { proposition: v.refuted, form: 'universal' } : null, inference_scope: v.inference_scope, statistics: v.statistics }, { draft: draft.source })
    if (made) close()
  }
  const cite = (ref: Ref, role: string) => {
    const rest = v.passages.filter(p => p.ref.id !== ref.id)
    edit({ passages: role ? [...rest, { ref, role: role as Role }] : rest, statistics: v.statistics.filter(s => s.passage.id !== ref.id || role === 'support') })
  }
  return <section data-testid="claim-form"><h3>{now ? '改写主张 · 保存成 v' + (draft.base + 1) : '写一条主张'}</h3>
    {now?.content.status === 'adopted' && <p className="lack">改写后的新版本是草稿，要重新采纳。</p>}
    <Outdated draft={draft} latest={now?.ref.version ?? 0} />
    {draft.stale && now && <ClaimCard claim={now} lib={lib} open={open} />}
    <fieldset disabled={write.shut}>
      <Field id="claim-text" label="文献说了什么" area value={v.text} set={text => edit({ text })} />
      <div className="pair"><Choice id="claim-relation" label="是哪种关系" empty="请选择" value={v.relation} options={relations} set={relation => edit({ relation })} />
        <Choice id="claim-design" label="研究设计" empty="请选择" value={v.design} options={designs} set={design => edit({ design })} />
        <Choice id="claim-strength" label="力度" empty="请选择" value={v.strength} options={strengths} set={strength => edit({ strength })} /></div>
      {v.relation === 'association' && <p className="faint">只报告相关，方向会一直标成“因果方向待检验”。</p>}
      <h4>依据</h4>
      {!lib.passages.length && <p className="faint">还没有摘录。可以先存草稿，标出原句后再补。</p>}
      {lib.passages.map(q => <div key={q.ref.id} className="choosing"><div><b>{q.content.quote}</b><small>{titled(lib, q.content.source)} · {place(q)}</small>{q.content.check === 'ok' && passageMark(q)[1] !== 'done' && <Chip mark="waiting">{passageMark(q)[0]}</Chip>}</div>
        {q.content.check === 'ok' ? <Choice id={'claim-role-' + q.ref.id} label="作用" empty="不引用" value={v.passages.find(p => sameRef(p.ref, q.ref))?.role ?? ''} options={roles} set={role => cite(q.ref, role)} />
          : <Chip mark="blocked">{passageMark(q)[0]}，不能引用</Chip>}</div>)}
      {v.passages.filter(p => !lib.passages.some(q => sameRef(q.ref, p.ref))).map(p => <p key={p.ref.id} className="lack" data-testid="claim-cite-gone">
        你引用的 {p.ref.id} v{p.ref.version}（{roles[p.role]}）{latestOf(lib.passages, p.ref) ? '已经有新的一版，上面列的是新版。重新选一次作用，才会改引新版。' : '没有读到。保存时仍会照原样引用它。'} <button onClick={() => cite(p.ref, '')}>不再引用</button></p>)}
      <Numbers lib={lib} draft={v} edit={edit} />
      <details><summary>范围、边界与反例</summary>
        <div className="pair"><Field id="claim-population" label="对象" placeholder="不知道就留空" value={v.population} set={population => edit({ population })} /><Field id="claim-setting" label="情境" placeholder="不知道就留空" value={v.setting} set={setting => edit({ setting })} />
          <Field id="claim-time" label="时间" placeholder="不知道就留空" value={v.time} set={time => edit({ time })} /><Field id="claim-n" label="样本数" inputMode="numeric" placeholder="不知道就留空" value={v.n} set={n => edit({ n })} /></div>
        {odd && <p className="lack">样本数要写正整数，不知道就留空。</p>}
        <Field id="claim-constructs" label="涉及的概念，一行一个" area value={v.constructs} set={constructs => edit({ constructs })} />
        <Field id="claim-boundary" label="在什么条件下成立" value={v.boundary} set={boundary => edit({ boundary })} />
        <Field id="claim-refuted" label="它是哪一句“所有……都……”的反例" value={v.refuted} set={refuted => edit({ refuted })} />
        <Field id="claim-inference" label="反例能推到哪里" value={v.inference_scope} set={inference_scope => edit({ inference_scope })} />
      </details>
      {!!lacks.length && <p className="faint" data-testid="claim-lacks">还要填 · {lacks.join('、')}</p>}
      <button className="primary" data-testid="claim-save" disabled={!!lacks.length || odd || draft.stale} onClick={save}>保存草稿</button>{' '}
      <button onClick={close}>收起，草稿留着</button>
    </fieldset>
    <Outcome write={write} again={save} />
  </section>
}

// A number is picked from the quote and never typed. The core compares it again.
function Numbers({ lib, draft, edit }: { lib: Library; draft: Draft; edit: (next: Partial<Draft>) => void }) {
  const [at, setAt] = useState(''), [kind, setKind] = useState(''), [range, setRange] = useState('')
  const interview = draft.design === 'interview'
  const all = draft.passages.filter(p => p.role === 'support').flatMap(p => {
    const q = lib.passages.find(q => sameRef(q.ref, p.ref))
    return q ? numbers(q.content.quote).map(x => ({ ...x, passage: p.ref, key: p.ref.id + ':' + x.span.join('-'), quote: q.content.quote })) : []
  })
  const one = all.find(x => x.key === at)
  const spans = one ? intervals(one.quote) : []
  const names = Object.fromEntries(Object.entries(statistics).filter(([k]) => k !== 'share' || !interview))
  const bad = interview && draft.statistics.some(s => s.kind === 'share')
  if (!all.length && !draft.statistics.length) return null
  return <div data-testid="claim-numbers"><h4>统计量</h4>
    {draft.statistics.map((s, i) => <p key={i}>{statistics[s.kind]} · <b>{s.value}</b>{s.interval && ' [' + s.interval.join(', ') + ']'} <button onClick={() => edit({ statistics: draft.statistics.filter(x => x !== s) })}>去掉</button></p>)}
    {bad && <Problem>访谈里的比例不能当作统计量，请去掉。</Problem>}
    {!!all.length && <div className="pair"><Choice id="claim-number" label="原句里的哪个数" empty="不加" value={at} set={v => { setAt(v); setRange('') }} options={Object.fromEntries(all.map(x => [x.key, x.value + ' · ' + x.quote.slice(0, 24)]))} />
      <Choice id="claim-number-kind" label="它是什么" empty="请选择" value={kind} set={setKind} options={names} />
      {!!spans.length && <Choice id="claim-number-range" label="区间" empty="没有区间" value={range} set={setRange} options={Object.fromEntries(spans.map((s, i) => [String(i), s.pair.join(' 至 ')]))} />}
      <button className="add" data-testid="claim-number-add" disabled={!one || !kind} onClick={() => {
        const r = spans[Number(range || NaN)]
        edit({ statistics: [...draft.statistics, { kind: kind as Statistic['kind'], value: one!.value, unit: /[%％]$/.test(one!.value) ? 'percent' : 'raw', interval: r?.pair ?? null, passage: one!.passage, value_span: one!.span, interval_span: r?.span ?? null }] })
        setAt('')
        setKind('')
        setRange('') }}>加上</button></div>}
  </div>
}
