import { pending, sameRef, statistics, type ReviewLine, type Verdict } from '../../library'
import { Chip, Choice, Field } from '../desk/parts'
import { noteKey } from '../treeGraph'
import type { Place } from '../research/asking'
import { drafts, Outcome, useDraft, useWrite } from '../research/writes'
import { Cited, claimName, day, Empty, later, Missing, titled, unseen, Unseen, why, type TabProps } from './bits'
import type { Library } from './useLibrary'

export function Reviews({ lib, go }: TabProps) {
  const open = pending(lib.reviews), hurt = !!lib.lacks.reviews
  const targets = open.filter((l, i) => open.findIndex(x => sameRef(x.target, l.target)) === i).map(l => l.target)
  const done = lib.reviews.filter(l => l.kind === 'settled')
  return <>
    <Missing lib={lib} of={['reviews', 'claims', 'passages', 'sources']} />
    {hurt && lib.reviews.length > 0 && <p className="lack" data-testid="lib-reviews-hurt">复核记录不完整，下面的“待复核”可能其实已经办结，也可能还缺几条。记录修好之前不能办理。</p>}
    <Empty lib={lib} name="reviews">没有待复核的主张。文献有更正或撤稿时，受影响的主张会出现在这里。</Empty>
    {!!lib.reviews.length && !open.length && !hurt && <p className="faint" data-testid="lib-reviews-done">都复核完了。</p>}
    {targets.map(t => <Review key={JSON.stringify(t)} lib={lib} lines={open.filter(l => sameRef(l.target, t))} shut={hurt} open={q => go({ tab: 'papers', source: q.content.source, page: q.content.loc.page })} />)}
    {!!done.length && <section><details><summary>已经办结的 {done.length} 条</summary>{done.map(l => <Settled key={l.seq} lib={lib} line={l} />)}</details></section>}
  </>
}

// What a review kept, and what it let go.
function Settled({ lib, line: l }: { lib: Library; line: ReviewLine }) {
  const { got: claim, why: lost } = lib.claim(l.target), kept = l.state === 'kept'
  const quote = (i: number) => { const { ref } = claim!.content.passages[i], { got } = lib.passage(ref); return got ? '“' + got.content.quote + '”' : ref.id + ' v' + ref.version }
  const number = (i: number) => { const s = claim!.content.statistics[i]; return statistics[s.kind] + ' ' + s.value }
  const words = (keep: boolean) => claim && [...claim.content.passages.flatMap((_, i) => !!l.keep?.passages?.includes(i) === keep ? [quote(i)] : []),
    ...claim.content.statistics.flatMap((_, i) => !!l.keep?.statistics?.includes(i) === keep ? [number(i)] : [])].join('、')
  return <div className="line" data-testid={'lib-settled-' + l.seq}><p><b>{kept ? '仍然成立' : '需要改写'}</b> · {claimName(lib, l.target)} v{l.target.version} · {l.reason} <small>{l.at && day(l.at)}</small></p>
    {claim ? <><p><small>保留了</small> {words(true) || '没有保留任何依据'}</p>{!!words(false) && <p><small>没有保留</small> {words(false)}</p>}</>
      : <p className="lack">{lost ? '主张 ' + l.target.id + ' v' + l.target.version + ' 没有读到，说不出保留了哪些 · ' + lost : '正在读取…'}</p>}</div>
}

// A review is about the version of the claim that was adopted, which may not be
// the latest any more. So that one is read, and nothing else is shown for it.
function Review({ lib, lines, shut, open }: { lib: Library; lines: ReviewLine[]; shut: boolean; open: Parameters<typeof Cited>[0]['open'] }) {
  const { target } = lines[0], next = later(lib.claims, target), { got: claim, why: lost } = lib.claim(target)
  // Only the core knows what may still be kept, after all that happened to it.
  const due = lib.due?.find(d => sameRef(d.target, target)), told = !!claim && due?.passages?.length === claim.content.passages.length && due.statistics?.length === claim.content.statistics.length
  // about are the lines that the draft was written about. One that came later has
  // to be seen before it is settled with the others.
  const name = drafts.about(lib.study, 'review', target.id + '.' + target.version), seqs = lines.map(l => l.seq)
  const at: Place = { path: 'library/reviews', study: lib.study, use: 'new', target: noteKey(lib.study, 'review', target.id), form: name }
  const write = useWrite(at, () => lib.reload('reviews', 'claims'))
  const [v, change] = useDraft(at, { state: '', reason: '', passages: [] as number[], statistics: [] as number[], about: seqs })
  const { state, reason } = v, keep = { passages: v.passages, statistics: v.statistics }
  const more = !write.waiting && (!!state || !!reason) ? seqs.filter(x => !v.about.includes(x)) : []
  const edit = (next: Partial<typeof v>) => change({ about: state || reason ? v.about : seqs, ...next })
  // Nobody can keep a sentence that is not on the screen, nor what rests on it.
  const cited = claim?.content.passages.map(p => p.ref) ?? [], { waits, lost: dark } = unseen(lib, cited), shown = !waits.length && !dark.length
  const seen = (i: number) => !!lib.passage(cited[i]).got
  const may = (i: number) => told && due!.passages![i].ok && seen(i), counts = (i: number) => told && due!.statistics![i].ok && v.passages.includes(due!.with![i])
  // A part that was ticked and may not be kept any more is shown, and not sent.
  const lapsed = state === 'kept' && !write.waiting && shown && (keep.passages.some(i => !may(i)) || keep.statistics.some(i => !counts(i)))
  const flip = (key: keyof typeof keep, i: number) => edit({ [key]: keep[key].includes(i) ? keep[key].filter(x => x !== i) : [...keep[key], i].sort((a, b) => a - b) })
  const hit = lines.flatMap(l => l.passages ?? [])
  const supported = keep.passages.some(i => may(i) && claim?.content.passages[i]?.role === 'support')
  const ready = !!reason.trim() && (state === 'revised' || state === 'kept' && supported && !lapsed)
  const stop = (x?: Verdict) => x && !x.ok && <p className="lack">现在不能保留 · {why(x.reasons) || '核心没有说明原因'}</p>
  const save = () => write.send({ target, base_seq: lib.now.reviews!.length, settles: lines.map(l => l.seq), state, keep: state === 'kept' ? keep : { passages: [], statistics: [] }, reason }, { draft: [name, v] })
  return <section data-testid={'lib-review-' + target.id}>
    <p><Chip mark="waiting">待复核</Chip> <small>v{target.version}{next && '，现在已有 v' + next.ref.version}{lib.study.synthetic && ' · 合成'}</small></p>
    <h3>{claimName(lib, target)}</h3>
    {lines.map(l => <p key={l.seq}>第 {l.seq} 条 · {l.correction ? '起因是“' + titled(lib, l.correction) + '”的更正或撤稿' : '没有写明起因'}{l.passages?.length ? '，碰到 ' + l.passages.length + ' 条依据' : ''}</p>)}
    {!claim ? lost ? <p className="lack" data-testid="lib-review-unread">要复核的是 {target.id} v{target.version}，这一版没有读到，现在不能复核 · {lost} <button onClick={() => void lib.reload('claims')}>重读</button></p> : <p role="status">正在读取 v{target.version}…</p> : <>
      {!shut && !told && <p className="lack" data-testid="lib-review-untold">核心没有说清哪些依据现在还能保留，所以不能办理{due?.problem && ' · ' + due.problem}。 <button onClick={() => void lib.reload('reviews')}>重读</button></p>}
      {claim.content.passages.map((p, i) => <div key={JSON.stringify(p.ref)} className="weighed">
        {state === 'kept' && <label><input type="checkbox" data-testid={'lib-keep-' + i} checked={keep.passages.includes(i)} disabled={write.shut || shut || !may(i) && !keep.passages.includes(i)} onChange={() => flip('passages', i)} />仍可用</label>}
        <div>{hit.some(r => sameRef(r, p.ref)) && <Chip mark="blocked">受更正影响</Chip>}<Cited lib={lib} at={p.ref} role={p.role} open={open} />{told && stop(due!.passages![i])}</div></div>)}
      {claim.content.statistics.map((s, i) => <div key={i}><p>{state === 'kept' && <input type="checkbox" aria-label={'保留统计量 ' + s.value} data-testid={'lib-keep-number-' + i} checked={keep.statistics.includes(i)} disabled={write.shut || shut || !counts(i) && !keep.statistics.includes(i)} onChange={() => flip('statistics', i)} />}{statistics[s.kind]} · <b>{s.value}</b>
        {state === 'kept' && told && due!.statistics![i].ok && seen(due!.with![i]) && !v.passages.includes(due!.with![i]) && <small className="faint"> 先勾选印着它的那条依据</small>}</p>{told && stop(due!.statistics![i])}</div>)}
      <Unseen lib={lib} id="lib-review" list={cited}>不能办结。勾选过的都留着</Unseen>
      {lapsed && <p className="lack" data-testid="lib-review-lapsed">勾选过的依据里，有的现在不能保留了，请先取消勾选。</p>}
      {!!more.length && <p className="lack" data-testid="lib-review-more">你开始填之后，又多了第 {more.join('、')} 条更正。 <button onClick={() => change({ about: seqs })}>看过了，连它一起办结</button></p>}
      <fieldset disabled={write.shut || shut}>
        <Choice id="lib-review-state" label="复核结果" empty="请选择" value={state} set={state => edit({ state })} options={{ kept: '仍然成立，只保留勾选的依据', revised: '要改写，这一版不能再当证据' }} />
        {state === 'kept' && !supported && <p className="faint">至少勾选一条支持它、现在仍可用的依据。没有勾选的，之后不能再用。</p>}
        <Field id="lib-review-reason" label="你的理由" value={reason} set={reason => edit({ reason })} />
        <button className="primary" data-testid="lib-review-save" disabled={!ready || !told || !shown || !!more.length} onClick={save}>办结这次复核</button>
      </fieldset>
      <Outcome write={write} again={() => void write.again()} /></>}
  </section>
}
