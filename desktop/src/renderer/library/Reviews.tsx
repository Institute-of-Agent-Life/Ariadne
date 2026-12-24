import { useState } from 'react'
import { pending, sameRef, statistics, type Claimed, type ReviewLine } from '../../library'
import { Chip, Choice, Field, Problem } from '../desk/parts'
import { useAction } from '../desk/useDesk'
import { noteKey } from '../treeGraph'
import type { Place } from '../research/asking'
import { drafts, Outcome, useDraft, useWrite } from '../research/writes'
import { Cited, claimName, day, Empty, latestOf, Missing, titled, type TabProps } from './bits'
import { claimAt, type Library } from './useLibrary'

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
    {!!done.length && <section><details><summary>已经办结的 {done.length} 条</summary>{done.map(l => <p key={l.seq}><b>{l.state === 'kept' ? '仍然成立' : '需要改写'}</b> · {claimName(lib, l.target)} v{l.target.version} · {l.reason} <small>{l.at && day(l.at)}</small></p>)}</details></section>}
  </>
}

// A review is about the version of the claim that was adopted, which may not be
// the latest any more. So that one is read, and nothing else is shown for it.
function Review({ lib, lines, shut, open }: { lib: Library; lines: ReviewLine[]; shut: boolean; open: Parameters<typeof Cited>[0]['open'] }) {
  const { target } = lines[0], now = latestOf<Claimed>(lib.claims, target)
  const [old, setOld] = useState<Claimed>()
  const read = useAction()
  const claim = now && sameRef(now.ref, target) ? now : old
  // about are the lines that the draft was written about. One that came later has
  // to be seen before it is settled with the others.
  const name = drafts.about(lib.study, 'review', target.id + '.' + target.version), seqs = lines.map(l => l.seq)
  const at: Place = { path: 'library/reviews', study: lib.study, use: 'new', target: noteKey(lib.study, 'review', target.id), form: name }
  const write = useWrite(at, () => lib.reload('reviews', 'claims'))
  const [v, change] = useDraft(at, { state: '', reason: '', passages: [] as number[], statistics: [] as number[], about: seqs })
  const { state, reason } = v, keep = { passages: v.passages, statistics: v.statistics }
  const more = !write.waiting && (!!state || !!reason) ? seqs.filter(x => !v.about.includes(x)) : []
  const edit = (next: Partial<typeof v>) => change({ about: state || reason ? v.about : seqs, ...next })
  const flip = (key: keyof typeof keep, i: number) => edit({ [key]: keep[key].includes(i) ? keep[key].filter(x => x !== i) : [...keep[key], i].sort((a, b) => a - b) })
  const hit = lines.flatMap(l => l.passages ?? [])
  const supported = keep.passages.some(i => claim?.content.passages[i]?.role === 'support')
  const ready = !!reason.trim() && (state === 'revised' || state === 'kept' && supported)
  const save = () => write.send({ target, base_seq: lib.now.reviews!.length, settles: lines.map(l => l.seq), state, keep: state === 'kept' ? keep : { passages: [], statistics: [] }, reason }, { draft: [name, v] })
  return <section data-testid={'lib-review-' + target.id}>
    <p><Chip mark="waiting">待复核</Chip> <small>v{target.version}{lib.study.synthetic && ' · 合成'}</small></p>
    <h3>{claim?.content.text ?? claimName(lib, target)}</h3>
    {lines.map(l => <p key={l.seq}>第 {l.seq} 条 · {l.correction ? '起因是“' + titled(lib, { ...l.correction, kind: 'source' }) + '”的更正或撤稿' : '没有写明起因'}{l.passages?.length ? '，碰到 ' + l.passages.length + ' 条依据' : ''}</p>)}
    {!claim ? <><p>复核的是 v{target.version}，现在列出的{now ? '是 v' + now.ref.version : '主张里没有它'}。</p>
      <button data-testid="lib-review-read" onClick={() => void read.run(async () => setOld(await claimAt(target)))}>读出 v{target.version}</button><Problem>{read.error}</Problem></> : <>
      {claim.content.passages.map((p, i) => <div key={p.ref.id} className="weighed">
        {state === 'kept' && <label><input type="checkbox" data-testid={'lib-keep-' + i} checked={keep.passages.includes(i)} disabled={write.shut || shut} onChange={() => flip('passages', i)} />仍可用</label>}
        <div>{hit.some(r => sameRef(r, p.ref)) && latestOf(lib.passages, p.ref)?.usable.ok !== false && <Chip mark="blocked">受更正影响</Chip>}<Cited lib={lib} at={p.ref} role={p.role} open={open} /></div></div>)}
      {claim.content.statistics.map((s, i) => <p key={i}>{state === 'kept' && <input type="checkbox" aria-label={'保留统计量 ' + s.value} data-testid={'lib-keep-number-' + i} checked={keep.statistics.includes(i)} disabled={write.shut || shut} onChange={() => flip('statistics', i)} />}{statistics[s.kind]} · <b>{s.value}</b></p>)}
      {!!more.length && <p className="lack" data-testid="lib-review-more">你开始填之后，又多了第 {more.join('、')} 条更正。 <button onClick={() => change({ about: seqs })}>看过了，连它一起办结</button></p>}
      <fieldset disabled={write.shut || shut}>
        <Choice id="lib-review-state" label="复核结果" empty="请选择" value={state} set={state => edit({ state })} options={{ kept: '仍然成立，只保留勾选的依据', revised: '要改写，这一版不能再当证据' }} />
        {state === 'kept' && !supported && <p className="faint">至少勾选一条支持它、现在仍可用的依据。没有勾选的，之后不能再用。</p>}
        <Field id="lib-review-reason" label="你的理由" value={reason} set={reason => edit({ reason })} />
        <button className="primary" data-testid="lib-review-save" disabled={!ready || !!more.length} onClick={save}>办结这次复核</button>
      </fieldset>
      <Outcome write={write} again={() => void write.again()} /></>}
  </section>
}
