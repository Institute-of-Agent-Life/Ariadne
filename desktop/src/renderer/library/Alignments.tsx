import { useState } from 'react'
import { cellStates, dimensions, sameRef, type Aligned, type Claimed, type Dimension } from '../../library'
import type { Obj, Ref } from '../../research'
import { Choice, Field } from '../desk/parts'
import { newID } from '../desk/requests'
import { Act } from '../research/fields'
import { noteKey } from '../treeGraph'
import type { Place } from '../research/asking'
import { Conflict, drafts, Outcome, useDraftOn, useWrite } from '../research/writes'
import { claimName, Empty, later, Missing, unseen, Unseen, versions, type TabProps } from './bits'
import type { Library } from './useLibrary'

const rows = Object.keys(dimensions) as Dimension[]

export function Alignments({ lib }: TabProps) {
  // The table as it was when its form was opened, which stays when it is not read again.
  const [form, setForm] = useState<Obj<Aligned> | 'new'>()
  const own = form && form !== 'new' ? form : undefined
  return <>
    <Missing lib={lib} of={['alignments', 'claims', 'passages']} />
    <p className="faint">说法不一致时，先逐项对齐。这里不数赞成和反对各有几篇：篇数不是证据。</p>
    {form === undefined ? <Act main icon="add" id="lib-align-new" disabled={lib.claims.length < 2} title={lib.claims.length < 2 ? '至少要有两条主张' : undefined} onClick={() => setForm('new')}>对齐两条或更多主张</Act>
      : form === 'new' && <AlignForm lib={lib} close={() => setForm(undefined)} />}
    {own && !lib.alignments.some(a => a.ref.id === own.ref.id) && <AlignForm key={own.ref.id} lib={lib} seen={own} close={() => setForm(undefined)} />}
    <Empty lib={lib} name="alignments">还没有对齐表。{lib.claims.length < 2 && '至少要有两条主张。'}</Empty>
    {lib.alignments.map(a => own?.ref.id === a.ref.id ? <AlignForm key={a.ref.id} lib={lib} seen={a} close={() => setForm(undefined)} /> : <Table key={a.ref.id} lib={lib} of={a} edit={() => setForm(a)} />)}
  </>
}

// A table shows each claim and each sentence in the version that it was written about.
function Table({ lib, of, edit }: { lib: Library; of: Obj<Aligned>; edit?: () => void }) {
  const { claims, rows, conflicts } = of.content
  const next = (ref: Ref) => later(lib.claims, ref)?.ref.version
  return <section data-testid={'lib-alignment-' + of.ref.id}><p><small>对齐表 v{of.ref.version}{lib.study.synthetic && ' · 合成'}</small></p>
    <div className="scroll"><table><thead><tr><th>对照项</th>{claims.map(c => <th key={JSON.stringify(c)}>{claimName(lib, c)} <small>v{c.version}{!!next(c) && '，现在已有 v' + next(c)}</small></th>)}</tr></thead>
      <tbody>{rows.map(r => <tr key={r.dimension}><th>{dimensions[r.dimension]}</th>{r.cells.map(c => <td key={JSON.stringify(c.claim)} data-state={c.state}><span className="state">{cellStates[c.state]}</span> {c.text}
        {(c.passages ?? []).map(p => <Quote key={JSON.stringify(p)} lib={lib} at={p} />)}</td>)}</tr>)}</tbody></table></div>
    <h4>剩下的矛盾</h4>{conflicts?.length ? conflicts.map((c, i) => <p key={i}>{c.text} <small>{c.claims.map(r => claimName(lib, r) + ' v' + r.version).join(' ↔ ')}</small></p>) : <p className="faint">没有写下矛盾。</p>}
    {edit && <Act icon="pen" id="lib-align-edit" onClick={edit}>改写成 v{of.ref.version + 1}</Act>}</section>
}
function Quote({ lib, at }: { lib: Library; at: Ref }) {
  const { got, why } = lib.passage(at), next = later(lib.passages, at)
  return <small className={got ? undefined : 'lack'}>{got ? '“' + got.content.quote + '”' + (next ? '（v' + at.version + '，现在已有 v' + next.ref.version + '）' : '') : why ? '依据没有读到（' + at.id + ' v' + at.version + '）' : '正在读取 ' + at.id + '…'}</small>
}

interface Cell { dimension: Dimension; claim: Ref; text: string; state: string; passages: Ref[] }
interface Draft { claims: Ref[]; cells: Cell[]; conflicts: { text: string; claims: Ref[] }[] }
const has = (list: Ref[], ref: Ref) => list.some(r => sameRef(r, ref))
const flipped = (list: Ref[], ref: Ref) => has(list, ref) ? list.filter(r => !sameRef(r, ref)) : [...list, ref]

function AlignForm({ lib, seen, close }: { lib: Library; seen?: Obj<Aligned>; close: () => void }) {
  const at: Place = { path: 'library/alignments', study: lib.study, use: seen ? 'revise' : 'new', target: noteKey(lib.study, 'alignment', seen?.ref.id), form: drafts.about(lib.study, 'alignment', seen?.ref.id) }
  const now = seen && lib.now.alignments?.find(a => a.ref.id === seen.ref.id)
  const write = useWrite(at, () => lib.reload('alignments'))
  const draft = useDraftOn<Draft>(at, seen, now, () => ({ claims: seen?.content.claims ?? [],
    cells: (seen?.content.rows ?? []).flatMap(r => r.cells.map(c => ({ dimension: r.dimension, claim: c.claim, text: c.text, state: c.state, passages: c.passages ?? [] }))),
    conflicts: seen?.content.conflicts ?? [] }))
  const { value: v, edit } = draft
  const read = (of: Obj<Aligned>) => of.content.claims.every(r => lib.claim(r).got) && of.content.rows.every(r => r.cells.every(c => (c.passages ?? []).every(p => lib.passage(p).got)))
  const cell = (d: Dimension, claim: Ref): Cell => v.cells.find(c => c.dimension === d && sameRef(c.claim, claim)) ?? { dimension: d, claim, text: '', state: '', passages: [] }
  const set = (d: Dimension, claim: Ref, next: Partial<Cell>) => edit({ cells: [...v.cells.filter(c => c.dimension !== d || !sameRef(c.claim, claim)), { ...cell(d, claim), ...next }] })
  const leave = (gone: Ref) => edit({ claims: v.claims.filter(r => !sameRef(r, gone)), conflicts: v.conflicts.map(x => ({ ...x, claims: x.claims.filter(r => !sameRef(r, gone)) })) })
  const flip = (c: Claimed) => has(v.claims, c.ref) ? leave(c.ref) : edit({ claims: [...v.claims, c.ref] })
  // A table that has another version of a claim asks about that one first.
  const older = (c: Claimed) => has(v.claims, c.ref) ? undefined : v.claims.find(r => r.id === c.ref.id)
  // What a cell cites is not touched: each sentence that the next version does not cite
  // is listed in its cell, and the researcher decides about it there.
  const move = (old: Ref, next: Ref) => { const to = (r: Ref) => sameRef(r, old) ? next : r
    edit({ claims: v.claims.map(to), cells: v.cells.map(c => ({ ...c, claim: to(c.claim) })), conflicts: v.conflicts.map(x => ({ ...x, claims: x.claims.map(to) })) }) }
  const claims = v.claims.map(ref => ({ ref, next: later(lib.claims, ref), ...lib.claim(ref) }))
  const moved = claims.filter(c => c.next), gone = claims.filter(c => !c.next && (c.why || lib.now.claims && !lib.now.claims.some(x => sameRef(x.ref, c.ref))))
  // Whether a claim has moved on is only known after the latest of both lists.
  const old = !lib.now.claims || !lib.now.passages
  const cells = claims.flatMap(c => rows.map(d => cell(d, c.ref)))
  const mineOf = (claim: Ref) => (lib.claim(claim).got?.content.passages ?? []).map(p => p.ref)
  const sound = (r: Ref) => lib.passage(r).got?.content.check === 'ok'
  const strays = (c: Cell) => { const mine = lib.claim(c.claim).got?.content.passages; return mine ? c.passages.filter(r => !mine.some(p => sameRef(p.ref, r))) : [] }
  // Each sentence that a cell rests on has to be on the screen, in the version it names.
  const rests = cells.flatMap(c => c.passages), dark = unseen(lib, rests), wrong = rests.filter(r => lib.passage(r).got && !sound(r))
  const astray = cells.some(c => strays(c).length), open = claims.length < 2 ? 0 : cells.filter(c => !c.state || c.state !== 'unknown' && !c.passages.length).length
  const loose = v.conflicts.some(c => !c.text.trim() || c.claims.length < 2), apart = v.conflicts.some(c => c.claims.some(r => !has(v.claims, r)))
  const unsure = old || claims.some(c => !c.got) || !!gone.length || !!moved.length || !!dark.waits.length || !!dark.lost.length || !!wrong.length || astray || apart
  const save = async () => {
    const made = await write.send({ id: seen?.ref.id ?? 'a-' + newID().slice(0, 12), base_version: draft.ready, claims: v.claims,
      rows: rows.map(d => ({ dimension: d, cells: v.claims.map(r => { const { claim, text, state, passages } = cell(d, r); return { claim, text, state, passages } }) })), conflicts: v.conflicts }, { draft: draft.source })
    if (made) close()
  }
  const again = async () => { if (await write.again()) close() }
  const change = (i: number, next: Partial<Draft['conflicts'][number]>) => edit({ conflicts: v.conflicts.map((y, j) => j === i ? { ...y, ...next } : y) })
  return <section data-testid="lib-align-form"><h3>{seen ? '改写对齐表' : '新的对齐表'}</h3>
    <Conflict draft={draft} now={now} whole={now && read(now)} reread={() => void lib.reload('alignments', 'claims', 'passages')}>{now && <Table lib={lib} of={now} />}</Conflict>
    <fieldset disabled={write.shut}>
      {old && <p className="lack" data-testid="lib-align-old">这次没有读到主张或摘录，不知道有没有新的一版，现在不能保存。</p>}
      {gone.map(c => <p key={JSON.stringify(c.ref)} className="lack" data-testid="lib-align-gone">这张表里的主张 {c.ref.id} v{c.ref.version} 没有读到，现在不能保存。 <button onClick={() => leave(c.ref)}>不再对齐它</button></p>)}
      {moved.map(c => <div key={JSON.stringify(c.ref)} className="lack" data-testid="lib-align-moved"><p>你填的是按“{claimName(lib, c.ref)}”v{c.ref.version} 写的，现在已有 v{c.next!.ref.version}“{c.next!.content.text}”。</p>
        <Differs lib={lib} old={c.got} next={c.next!} />
        {v.conflicts.some(x => has(x.claims, c.ref)) && <p>下面写的矛盾也提到它，请一并再看。</p>}
        {!has(v.claims, c.next!.ref) && <button onClick={() => move(c.ref, c.next!.ref)}>看过 v{c.next!.ref.version} 了，按它对齐</button>} <button onClick={() => leave(c.ref)}>不再对齐它</button></div>)}
      <Unseen lib={lib} id="lib-align" list={rests}>不能保存。勾选过的都留着，也可以在格子里去掉</Unseen>
      {!!wrong.length && <p className="lack" data-testid="lib-align-wrong">勾选过的 {versions(wrong)} 与原文不符，不能当依据。请在格子里去掉。</p>}
      <div className="picks" role="group" aria-label="对齐哪几条主张">{lib.claims.map(c => <button key={c.ref.id} data-testid={'lib-align-' + c.ref.id} aria-pressed={has(v.claims, c.ref)} disabled={!!older(c)} title={older(c) && '表里已经有它的 v' + older(c)!.version + '，请先在上面决定那一版'} onClick={() => flip(c)}>{c.content.text}</button>)}</div>
      {claims.length < 2 ? <p className="faint">至少选两条。</p> : <div className="scroll"><table><thead><tr><th>对照项</th>{claims.map(c => <th key={JSON.stringify(c.ref)}>{claimName(lib, c.ref)} <small>v{c.ref.version}</small></th>)}</tr></thead>
        <tbody>{rows.map(d => <tr key={d}><th>{dimensions[d]}</th>{claims.map(({ ref }) => { const x = cell(d, ref), key = d + '-' + ref.id, away = strays(x), mine = mineOf(ref), wanted = !!x.state && x.state !== 'unknown', state = unseen(lib, mine); return <td key={JSON.stringify(ref)}>
          <Field id={'lib-cell-text-' + key} label="这一条怎么写" value={x.text} set={text => set(d, ref, { text })} />
          <Choice id={'lib-cell-state-' + key} label="与其他几条相比" empty="请选择" value={x.state} set={state => set(d, ref, { state })} options={cellStates} />
          {mine.filter(r => has(x.passages, r) || wanted && sound(r)).map(r => <label key={JSON.stringify(r)}><input type="checkbox" checked={has(x.passages, r)} data-testid={'lib-cell-cite-' + key}
            onChange={() => set(d, ref, { passages: flipped(x.passages, r) })} /><Quote lib={lib} at={r} /></label>)}
          {wanted && !!state.waits.length && <p role="status" data-testid={'lib-cell-waits-' + key}>还在读取这条主张的依据 {versions(state.waits)}…</p>}
          {wanted && !!state.lost.length && <p className="lack" data-testid={'lib-cell-lost-' + key}>这条主张的依据 {versions(state.lost)} 没有读到，现在不能勾选。</p>}
          {wanted && !state.waits.length && !state.lost.length && !mine.some(sound) && <p className="lack">这条主张没有与原文相符的依据，只能选“不知道”。</p>}
          {away.map(r => { const next = mine.find(q => q.id === r.id && sound(q)); return <p key={JSON.stringify(r)} className="lack" data-testid={'lib-cell-stray-' + key}><Quote lib={lib} at={r} /> 这条主张现在不引用它的 v{r.version}。
            {next && <button onClick={() => set(d, ref, { passages: [...x.passages.filter(p => !sameRef(p, r) && !sameRef(p, next)), next] })}>改用 v{next.version}</button>} <button onClick={() => set(d, ref, { passages: x.passages.filter(p => !sameRef(p, r)) })}>去掉</button></p> })}</td> })}</tr>)}</tbody></table></div>}
      {v.conflicts.map((x, i) => <article key={i}><Field id="lib-conflict" label="对齐之后仍然矛盾的是" value={x.text} set={text => change(i, { text })} />
        {claims.map(({ ref }) => <label key={JSON.stringify(ref)}><input type="checkbox" data-testid={'lib-conflict-' + ref.id} checked={has(x.claims, ref)} onChange={() => change(i, { claims: flipped(x.claims, ref) })} />{claimName(lib, ref)}</label>)}
        {x.claims.filter(r => !has(v.claims, r)).map(r => <p key={JSON.stringify(r)} className="lack" data-testid="lib-conflict-stray">它还提到不在表里的 {claimName(lib, r)} v{r.version}。 <button onClick={() => change(i, { claims: flipped(x.claims, r) })}>去掉</button></p>)}
        <button onClick={() => edit({ conflicts: v.conflicts.filter((_, j) => j !== i) })}>去掉</button></article>)}
      {claims.length > 1 && <Act icon="add" id="lib-conflict-add" onClick={() => edit({ conflicts: [...v.conflicts, { text: '', claims: [] }] })}>写下一处矛盾</Act>}
      {open > 0 && <p className="faint" data-testid="lib-align-open">还有 {open} 格没有选完：选“一致”或“不同”时，要勾选依据。</p>}
      {astray && <p className="lack" data-testid="lib-align-astray">有的格子勾选的依据，主张现在不再引用。请在那一格里逐条决定。</p>}
      {loose && <p className="faint">每处矛盾要写明是什么，并选至少两条主张。</p>}
      <p><button className="primary" data-testid="lib-align-save" disabled={claims.length < 2 || open > 0 || loose || unsure || draft.ready === undefined} onClick={save}>保存对齐表</button> <button onClick={close}>收起，草稿留着</button></p>
    </fieldset><Outcome write={write} again={again} />
  </section>
}

// What the next version of a claim rests on, one sentence after another.
function Differs({ lib, old, next }: { lib: Library; old?: Claimed; next: Claimed }) {
  if (!old) return null
  const was = old.content.passages.map(p => p.ref), is = next.content.passages.map(p => p.ref), here = (list: Ref[], r: Ref) => list.some(x => x.id === r.id)
  // A claim can cite two versions of one passage.
  const gone = was.filter(r => !has(is, r)), come = is.filter(r => !has(was, r))
  const lines: [string, Ref[]][] = [['新增的依据', come.filter(r => !here(gone, r))], ['不再引用', gone.filter(r => !here(come, r))], ['换了版本', come.filter(r => here(gone, r))]]
  return <>{lines.filter(([, list]) => list.length).map(([name, list]) => <p key={name}>{name} {list.map(r => <Quote key={JSON.stringify(r)} lib={lib} at={r} />)}</p>)}</>
}
