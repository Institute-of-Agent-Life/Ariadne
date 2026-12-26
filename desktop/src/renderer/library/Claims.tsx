import { useEffect, useState } from 'react'
import { designs, relations, sameRef, roles, statistics, strengths, type Claim, type Claimed, type Quoted, type Role, type Statement, type Statistic } from '../../library'
import type { Ref } from '../../research'
import { Chip, Choice, Field, lines, Problem } from '../desk/parts'
import { newID } from '../desk/requests'
import { Act } from '../research/fields'
import { measurable } from '../research/words'
import { noteKey } from '../treeGraph'
import { Conflict, drafts, nextOf, Outcome, useDraftOn, useWrite } from '../research/writes'
import { unborn, type Place } from '../research/asking'
import { Cited, Empty, judged, later, Missing, numbered, Stages, titled, Unseen, unseen, why, type TabProps } from './bits'
import { place } from './text'
import type { Library } from './useLibrary'

export function Claims({ lib, go }: TabProps) {
  // The claim as it was when its form was opened, which stays when it is not read again.
  const [form, setForm] = useState<Claimed | 'new'>()
  const own = form && form !== 'new' ? form : undefined
  const open = (q: Quoted) => go({ tab: 'papers', source: q.content.source, page: q.content.loc.page })
  return <>
    <Missing lib={lib} of={['claims', 'passages', 'sources']} />
    {form === undefined ? <Act main icon="add" id="claim-new" disabled={!lib.read.claims} onClick={() => setForm('new')}>写一条主张</Act> : form === 'new' && <ClaimForm key="new" lib={lib} open={open} close={() => setForm(undefined)} />}
    {own && !lib.claims.some(c => c.ref.id === own.ref.id) && <ClaimForm key={own.ref.id} lib={lib} seen={own} open={open} close={() => setForm(undefined)} />}
    <Empty lib={lib} name="claims">还没有主张。先在文献里标出原句，再写它说了什么。</Empty>
    {lib.claims.map(c => own?.ref.id === c.ref.id ? <ClaimForm key={c.ref.id} lib={lib} seen={c} open={open} close={() => setForm(undefined)} />
      : <ClaimCard key={c.ref.id} claim={c} lib={lib} open={open} edit={() => setForm(c)} review={() => go({ tab: 'reviews' })} />)}
  </>
}

const scopeOf = ({ scope: s }: Statement) => [s.population, s.setting, s.time, designs[s.design], s.n === null ? '' : 'n = ' + s.n].filter(Boolean).join(' · ')

// Without the ways on, it shows the whole of a version beside what is being written.
function ClaimCard({ claim, lib, open, edit, review, beside }: { claim: Claimed; lib: Library; open: (q: Quoted) => void; edit?: () => void; review?: () => void; beside?: Statistic[] }) {
  const { content: c, ref, missing } = claim
  const adopted = c.status === 'adopted', [adopting, adopt] = useState(false), numbers = numbered(c.statistics, beside)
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
    {c.statistics.map((s, i) => <p key={i} data-testid="claim-statistic">{numbers[i]} <Chip mark={s.check === 'ok' ? 'done' : 'blocked'}>{s.check === 'ok' ? '与原文相符' : '统计量与原文不符'}</Chip></p>)}
    {!edit && <p><small>怎么测量</small> {c.measure || '没有写'} · {measurable[c.measurable]}</p>}
    {!edit && !!c.constructs?.length && <p><small>概念</small> {c.constructs.map(x => typeof x === 'string' ? x : x.id).join('、')}</p>}
    <details open={!edit || adopting || undefined}><summary>{c.passages.length ? c.passages.length + ' 条依据' : '还没有依据'}</summary>{c.passages.map(p => <Cited key={JSON.stringify(p.ref)} lib={lib} at={p.ref} role={p.role} open={open} />)}</details>
    {edit && <div className="acts"><Act icon="pen" id="claim-edit" onClick={edit}>改写成 v{ref.version + 1}</Act>
      {review && claim.usable.reasons?.includes('review_open') && <Act icon="alert" id="claim-to-review" onClick={review}>去复核</Act>}
      {!adopted && <Adopt claim={claim} lib={lib} open={adopting} setOpen={adopt} />}</div>}
  </section>
}

// Nobody takes over what they could not look at: every sentence that the claim cites is
// on the card by then, in the version that it names.
function Adopt({ claim, lib, open, setOpen }: { claim: Claimed; lib: Library; open: boolean; setOpen: (open: boolean) => void }) {
  const at: Place = { path: 'library/claims/' + claim.ref.id + '/adopt', study: lib.study, use: 'revise', target: noteKey(lib.study, 'claim', claim.ref.id), form: drafts.about(lib.study, 'adopt', claim.ref.id) }
  const now = lib.now.claims?.find(c => c.ref.id === claim.ref.id)
  const draft = useDraftOn(at, claim, now, () => ({ reason: '' }))
  const write = useWrite<Claim>(at, () => lib.reload('claims'))
  const stops = claim.missing ?? [], { reason } = draft.value
  const cited = (now ?? claim).content.passages.map(p => p.ref), { waits, lost } = unseen(lib, cited), shown = !waits.length && !lost.length
  const save = () => write.send({ base_version: draft.ready, reason }, { draft: draft.source })
  if (stops.length && !write.waiting) return <span className="why" data-testid="claim-stops">还不能采纳 · {why(stops)}</span>
  if (!open && !write.waiting) return <Act main icon="shield" id="claim-adopt" onClick={() => setOpen(true)}>采纳</Act>
  return <div className="jotted"><Conflict draft={draft} now={now} whole={shown} reread={() => void lib.reload('claims')}><p>{now?.content.text}</p></Conflict>
    {!write.waiting && <Unseen lib={lib} id="claim-adopt" list={cited}>不能采纳</Unseen>}
    <fieldset disabled={write.shut}><Field id="claim-reason" label="为什么采纳，用你自己的话写" value={reason} set={reason => draft.edit({ reason })} />
      <button className="primary" data-testid="claim-adopt-save" disabled={!reason.trim() || draft.ready === undefined || !shown} onClick={save}>采纳 v{draft.base.version}</button> <button onClick={() => setOpen(false)}>先不采纳</button></fieldset>
    <Outcome write={write} again={() => void write.again()} /></div>
}

type Draft = Omit<Statement, 'constructs' | 'scope' | 'relation' | 'strength' | 'refutes'> & {
  relation: string; strength: string; constructs: string; population: string; setting: string; time: string; design: string; n: string; refuted: string; statistics: Statistic[]
}
const draftOf = (c?: Claim): Draft => ({ text: c?.text ?? '', relation: c?.relation ?? '', strength: c?.strength ?? '', measure: c?.measure ?? null, measurable: c?.measurable ?? 'pending',
  constructs: (c?.constructs ?? []).filter(x => typeof x === 'string').join('\n'), population: c?.scope.population ?? '', setting: c?.scope.setting ?? '', time: c?.scope.time ?? '',
  design: c?.scope.design ?? '', n: c?.scope.n == null ? '' : String(c.scope.n), passages: c?.passages ?? [], boundary: c?.boundary ?? '', refuted: c?.refutes?.proposition ?? '',
  inference_scope: c?.inference_scope ?? '', statistics: (c?.statistics ?? []).map(({ kind, value, unit, interval, passage, value_span, interval_span }) => ({ kind, value, unit, interval, passage, value_span, interval_span })) })

// Nothing is filled in for the researcher: what is not known stays blank.
function ClaimForm({ lib, seen, open, close }: { lib: Library; seen?: Claimed; open: (q: Quoted) => void; close: () => void }) {
  const at: Place = { path: 'library/claims', study: lib.study, use: seen ? 'revise' : 'new', target: noteKey(lib.study, 'claim', seen?.ref.id), form: drafts.about(lib.study, 'claim', seen?.ref.id) }
  const now = seen && lib.now.claims?.find(c => c.ref.id === seen.ref.id)
  const write = useWrite<Claim>(at, () => lib.reload('claims'))
  const draft = useDraftOn<Draft>(at, seen, now, () => draftOf(seen?.content),
    () => now ? { measure: now.content.measure, measurable: now.content.measurable } : {})
  const { value: v, edit } = draft
  const n = v.n.trim(), odd = !!n && !/^[1-9]\d{0,8}$/.test(n)
  const lacks = [!v.text.trim() && '主张', !v.relation && '是哪种关系', !v.design && '研究设计', !v.strength && '力度', v.refuted.trim() && !v.inference_scope.trim() && '反例能推到哪里'].filter(Boolean)
  const save = async () => {
    const made = await write.send({ id: seen?.ref.id ?? 'c-' + newID().slice(0, 12), base_version: draft.ready, text: v.text, relation: v.relation, constructs: [...(seen?.content.constructs ?? []).filter(x => typeof x !== 'string'), ...lines(v.constructs)],
      measure: v.measure, measurable: v.measurable, scope: { population: v.population, setting: v.setting, time: v.time, design: v.design, n: n ? Number(n) : null },
      passages: v.passages, boundary: v.boundary, strength: v.strength, refutes: v.refuted.trim() ? { proposition: v.refuted, form: 'universal' } : null, inference_scope: v.inference_scope, statistics: v.statistics }, { draft: draft.source })
    if (made) close()
  }
  const again = async () => { if (await write.again()) close() }
  // Only what the latest reading has is cited anew. What the draft cites already stays.
  const listed = (ref: Ref) => !!lib.now.passages?.some(q => sameRef(q.ref, ref))
  // Two versions of a passage are two things to cite, each with a role of its own.
  const cites = (ref: Ref) => v.passages.some(p => sameRef(p.ref, ref))
  const cite = (ref: Ref, role: string) => edit({ passages: !role ? v.passages.filter(p => !sameRef(p.ref, ref))
    : cites(ref) ? v.passages.map(p => sameRef(p.ref, ref) ? { ref, role: role as Role } : p) : [...v.passages, { ref, role: role as Role }] })
  const swap = (old: Ref, next: Ref) => edit({ passages: v.passages.map(p => sameRef(p.ref, old) ? { ref: next, role: p.role } : p) })
  // A number stands with the very version that prints it. Without that it stays here
  // until the researcher picks again or takes it out.
  const loose = v.statistics.filter(s => !supports(v, s.passage))
  return <section data-testid="claim-form"><h3>{seen ? '改写主张 · 保存成' + nextOf(draft) : '写一条主张'}</h3>
    {seen?.content.status === 'adopted' && <p className="lack">改写后的新版本是草稿，要重新采纳。</p>}
    <Conflict draft={draft} now={now} whole={now?.content.passages.every(p => lib.passage(p.ref).got)} reread={() => void lib.reload('claims', 'passages')}>{now && <ClaimCard claim={now} lib={lib} open={open} beside={v.statistics} />}</Conflict>
    <fieldset disabled={write.shut}>
      <Field id="claim-text" label="文献说了什么" area value={v.text} set={text => edit({ text })} />
      <div className="pair"><Choice id="claim-relation" label="是哪种关系" empty="请选择" value={v.relation} options={relations} set={relation => edit({ relation })} />
        <Choice id="claim-design" label="研究设计" empty="请选择" value={v.design} options={designs} set={design => edit({ design })} />
        <Choice id="claim-strength" label="力度" empty="请选择" value={v.strength} options={strengths} set={strength => edit({ strength })} /></div>
      {v.relation === 'association' && <p className="faint">只报告相关，方向会一直标成“因果方向待检验”。</p>}
      <h4>依据</h4>
      {!lib.passages.length && <p className="faint">还没有摘录。可以先存草稿，标出原句后再补。</p>}
      {!lib.now.passages && !!lib.passages.length && <p className="lack" data-testid="claim-cite-old">这次没有读到摘录，下面是上次读到的，现在不能新引用。 <button onClick={() => void lib.reload('passages')}>重读</button></p>}
      {lib.passages.map(q => <div key={q.ref.id} className="choosing"><div><b>{q.content.quote}</b><small>{titled(lib, q.content.source)} · {place(q)}</small>{q.content.check === 'ok' && judged(q).filter(([, , mark]) => mark !== 'done').map(([id, text, mark]) => <Chip key={id} mark={mark}>{text}</Chip>)}</div>
        {q.content.check === 'ok' ? <Choice id={'claim-role-' + q.ref.id} label="作用" empty="不引用" value={v.passages.find(p => sameRef(p.ref, q.ref))?.role ?? ''} options={roles} disabled={!listed(q.ref) && !cites(q.ref)} set={role => cite(q.ref, role)} />
          : <div><Chip mark="blocked">引文与原文不符，不能引用</Chip>{v.passages.filter(p => sameRef(p.ref, q.ref)).map(p => <p key="cited" className="lack" data-testid="claim-cite-bad">你引用了它的 v{p.ref.version}（{roles[p.role]}）。带着它不能采纳。 <button onClick={() => cite(p.ref, '')}>不再引用 v{p.ref.version}</button></p>)}</div>}</div>)}
      {v.passages.filter(p => !lib.passages.some(q => sameRef(q.ref, p.ref))).map(p => { const { got, why } = lib.passage(p.ref), next = later(lib.passages, p.ref); return <div key={JSON.stringify(p.ref)} className="choosing" data-testid="claim-cite-gone">
        <div><b>{got?.content.quote}</b><small className="lack">你引用的 {p.ref.id} v{p.ref.version}（{roles[p.role]}）{!got && (why ? '没有读到。保存时仍会照原样引用它。' : '正在读取…')}{next && ' 现在已有 v' + next.ref.version + '，列在上面。引用新版是另外加一条，这一条不变。'}</small>
          {next && listed(next.ref) && next.content.check === 'ok' && !cites(next.ref) && <button onClick={() => swap(p.ref, next.ref)}>把 v{p.ref.version} 换成 v{next.ref.version}</button>} <button onClick={() => cite(p.ref, '')}>不再引用 v{p.ref.version}</button></div>
        <Choice id={'claim-old-role-' + p.ref.id + '-' + p.ref.version} label={'v' + p.ref.version + ' 的作用'} value={p.role} options={roles} set={role => cite(p.ref, role)} /></div> })}
      <Numbers lib={lib} draft={v} edit={edit} beside={now?.content.statistics} />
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
      <button className="primary" data-testid="claim-save" disabled={!!lacks.length || !!loose.length || odd || draft.ready === undefined} onClick={save}>保存草稿</button>{' '}
      <button onClick={close}>收起，草稿留着</button>
    </fieldset>
    <Outcome write={write} again={again} />
  </section>
}

const supports = (draft: Draft, ref: Ref) => draft.passages.some(p => p.role === 'support' && sameRef(p.ref, ref))

// A number is picked from the quote and never typed. The core finds the ones that it
// would take, and compares the choice again.
function Numbers({ lib, draft, edit, beside }: { lib: Library; draft: Draft; edit: (next: Partial<Draft>) => void; beside?: Statistic[] }) {
  const [at, setAt] = useState(''), [kind, setKind] = useState(''), [range, setRange] = useState('')
  const interview = draft.design === 'interview'
  const clear = () => { setAt(''); setKind(''); setRange('') }
  // Only what the latest reading has serves for a new one.
  const cited = draft.passages.filter(p => p.role === 'support').map(p => ({ ref: p.ref, listed: lib.now.passages?.find(q => sameRef(q.ref, p.ref)) }))
    .filter(c => c.listed?.content.check !== 'quote_mismatch')
  const found = cited.flatMap(({ ref, listed }) => listed ? [{ ref, quote: listed.content.quote, ...lib.figures(ref) }] : [])
  const all = found.flatMap(({ ref, quote, got }) => (got?.numbers ?? []).map(x => ({ ...x, passage: ref, key: JSON.stringify([ref, x.span]), quote, spans: got!.intervals })))
  const chosen = numbered(draft.statistics, beside), names = numbered(all.map(x => ({ value: x.value, unit: x.percent ? 'percent' : 'raw', interval: null, passage: x.passage, value_span: x.span, interval_span: null })))
  const one = all.find(x => x.key === at)
  const spans = one?.spans.filter(s => s.percent === one.percent) ?? [], within = spans.find(s => JSON.stringify(s.span) === range)
  // What was chosen is a number of one version. Without that nothing else takes its place.
  const gone = !!at && !one || !!range && !within
  useEffect(() => { if (gone) clear() }, [gone])
  const kinds = Object.fromEntries(Object.entries(statistics).filter(([k]) => k !== 'share' || !interview))
  const bad = interview && draft.statistics.some(s => s.kind === 'share')
  const failed = found.filter(f => f.why), away = cited.filter(c => !c.listed)
  if (!all.length && !draft.statistics.length && !failed.length && !away.length) return null
  return <div data-testid="claim-numbers"><h4>统计量</h4>
    {draft.statistics.map((s, i) => <p key={i}>{chosen[i]} <button onClick={() => edit({ statistics: draft.statistics.filter(x => x !== s) })}>去掉</button>
      {!supports(draft, s.passage) && <span className="lack" data-testid="claim-number-loose"> 它取自 {s.passage.id} v{s.passage.version}，{draft.passages.some(p => p.role === 'support' && p.ref.id === s.passage.id) ? '你现在引用的是另一版。请从现在这版重新选，再去掉这一条' : '你现在没有把那条摘录当作支持依据。请重新引用它，或去掉这一条'}。</span>}</p>)}
    {!!away.length && <p className="lack" data-testid="claim-number-away">{away.map(a => a.ref.id + ' v' + a.ref.version).join('、')} 不是这次读到的版本，现在不能从里面选数。</p>}
    {failed.map(f => <p key={f.ref.id} className="lack" data-testid="claim-number-unread">{f.ref.id} v{f.ref.version} 里有哪些数，核心没有给出 · {f.why} <button onClick={() => void lib.reload('passages')}>重读</button></p>)}
    {bad && <Problem>访谈里的比例不能当作统计量，请去掉。</Problem>}
    {!!all.length && <div className="pair"><Choice id="claim-number" label="原句里的哪个数" empty="不加" value={at} set={v => { setAt(v); setRange('') }} options={Object.fromEntries(all.map((x, i) => [x.key, names[i] + ' · ' + x.quote.slice(0, 24)]))} />
      <Choice id="claim-number-kind" label="它是什么" empty="请选择" value={kind} set={setKind} options={kinds} />
      {!!spans.length && <Choice id="claim-number-range" label="区间" empty="没有区间" value={range} set={setRange} options={Object.fromEntries(spans.map(s => [JSON.stringify(s.span), s.values.join(' 至 ') + (spans.some(y => y !== s && String(y.values) === String(s.values)) ? ' · 第 ' + (s.span[0] + 1) + ' 至 ' + s.span[1] + ' 字' : '')]))} />}
      <button className="add" data-testid="claim-number-add" disabled={!one || !(kind in kinds) || gone} onClick={() => {
        edit({ statistics: [...draft.statistics, { kind: kind as Statistic['kind'], value: one!.value, unit: one!.percent ? 'percent' : 'raw', interval: within?.values ?? null, passage: one!.passage, value_span: one!.span, interval_span: within?.span ?? null }] })
        clear() }}>加上</button></div>}
  </div>
}
