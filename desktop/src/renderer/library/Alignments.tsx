import { useState } from 'react'
import { cellStates, dimensions, sameRef, type Aligned, type Claimed, type Dimension } from '../../library'
import type { Obj, Ref } from '../../research'
import { Choice, Field } from '../desk/parts'
import { newID } from '../desk/requests'
import { Act } from '../research/fields'
import { drafts, Outcome, Outdated, useDraftOn, useWrite } from '../research/writes'
import { claimName, Empty, latestOf, Missing, type TabProps } from './bits'
import type { Library } from './useLibrary'

const rows = Object.keys(dimensions) as Dimension[]

export function Alignments({ lib }: TabProps) {
  const [form, setForm] = useState<string>()
  return <>
    <Missing lib={lib} of={['alignments', 'claims', 'passages']} />
    <p className="faint">说法不一致时，先逐项对齐。这里不数赞成和反对各有几篇：篇数不是证据。</p>
    {form === undefined ? <Act main icon="add" id="lib-align-new" disabled={lib.claims.length < 2} title={lib.claims.length < 2 ? '至少要有两条主张' : undefined} onClick={() => setForm('')}>对齐两条或更多主张</Act>
      : form === '' && <AlignForm lib={lib} close={() => setForm(undefined)} />}
    <Empty lib={lib} name="alignments">还没有对齐表。{lib.claims.length < 2 && '至少要有两条主张。'}</Empty>
    {lib.alignments.map(a => form === a.ref.id ? <AlignForm key={a.ref.id} lib={lib} now={a} close={() => setForm(undefined)} /> : <Table key={a.ref.id} lib={lib} of={a} edit={() => setForm(a.ref.id)} />)}
  </>
}

// A cell keeps the version of the claim that it was written about.
const outdated = (lib: Library, ref: Ref) => { const now = latestOf<Claimed>(lib.claims, ref); return now && now.ref.version > ref.version ? now.ref.version : 0 }

function Table({ lib, of, edit }: { lib: Library; of: Obj<Aligned>; edit?: () => void }) {
  const { claims, rows, conflicts } = of.content
  return <section data-testid={'lib-alignment-' + of.ref.id}><p><small>对齐表 v{of.ref.version}{lib.study.synthetic && ' · 合成'}</small></p>
    <div className="scroll"><table><thead><tr><th>对照项</th>{claims.map(c => <th key={c.id}>{claimName(lib, c)} <small>v{c.version}{!!outdated(lib, c) && '，现在已有 v' + outdated(lib, c)}</small></th>)}</tr></thead>
      <tbody>{rows.map(r => <tr key={r.dimension}><th>{dimensions[r.dimension]}</th>{r.cells.map(c => <td key={c.claim.id} data-state={c.state}><span className="state">{cellStates[c.state]}</span> {c.text}
        {(c.passages ?? []).map(p => { const q = latestOf(lib.passages, p); return <small key={p.id} className={q ? undefined : 'lack'}>{q ? '“' + q.content.quote + '”' : '依据没有读到（' + p.id + '）'}</small> })}</td>)}</tr>)}</tbody></table></div>
    <h4>剩下的矛盾</h4>{conflicts?.length ? conflicts.map((c, i) => <p key={i}>{c.text} <small>{c.claims.map(r => claimName(lib, r)).join(' ↔ ')}</small></p>) : <p className="faint">没有写下矛盾。</p>}
    {edit && <Act icon="pen" id="lib-align-edit" onClick={edit}>改写成 v{of.ref.version + 1}</Act>}</section>
}

type Cell = { text: string; state: string; passages: string[] }
interface Draft { claims: Ref[]; cells: Record<string, Cell>; conflicts: { text: string; claims: string[] }[] }
const blank: Cell = { text: '', state: '', passages: [] }
const at = (d: Dimension, claim: Ref) => d + '.' + claim.id

function AlignForm({ lib, now, close }: { lib: Library; now?: Obj<Aligned>; close: () => void }) {
  const write = useWrite('library/alignments', lib.study, () => lib.reload('alignments'), b => now ? b.id === now.ref.id : b.base_version === 0)
  const draft = useDraftOn<Draft>(drafts.about(lib.study, 'alignment', now?.ref.id), now?.ref.version ?? 0, () => ({ claims: now?.content.claims ?? [],
    cells: Object.fromEntries((now?.content.rows ?? []).flatMap(r => r.cells.map(c => [at(r.dimension, c.claim), { text: c.text, state: c.state, passages: (c.passages ?? []).map(p => p.id) }]))),
    conflicts: (now?.content.conflicts ?? []).map(c => ({ text: c.text, claims: c.claims.map(r => r.id) })) }), write.waiting)
  const { value: v, edit } = draft
  const claims = v.claims.flatMap(r => { const c = latestOf<Claimed>(lib.claims, r); return c ? [c] : [] })
  const cell = (d: Dimension, c: Claimed) => v.cells[at(d, c.ref)] ?? blank
  const set = (d: Dimension, c: Claimed, next: Partial<Cell>) => edit({ cells: { ...v.cells, [at(d, c.ref)]: { ...cell(d, c), ...next } } })
  const flip = (c: Claimed) => edit({ claims: v.claims.some(r => r.id === c.ref.id) ? v.claims.filter(r => r.id !== c.ref.id) : [...v.claims, c.ref],
    conflicts: v.conflicts.map(x => ({ ...x, claims: x.claims.filter(id => id !== c.ref.id || !v.claims.some(r => r.id === id)) })) })
  // What is compared is the version that the draft names. Another one is taken only
  // after the researcher saw it, and one that was not read is never left out.
  const gone = v.claims.filter(r => !latestOf(lib.claims, r)), moved = claims.filter(c => !v.claims.some(r => sameRef(r, c.ref)))
  const lost = claims.flatMap(c => c.content.passages.filter(p => !lib.passages.some(q => sameRef(q.ref, p.ref)) && rows.some(d => cell(d, c).passages.includes(p.ref.id))).map(p => p.ref.id))
  const unsure = !!gone.length || !!moved.length || !!lost.length
  const used = (d: Dimension, c: Claimed) => cites(c).filter(q => cell(d, c).passages.includes(q.ref.id)).map(q => q.ref)
  const cites = (c: Claimed) => c.content.passages.flatMap(p => { const q = lib.passages.find(q => sameRef(q.ref, p.ref)); return q?.content.check === 'ok' ? [q] : [] })
  const open = claims.length < 2 ? 0 : rows.flatMap(d => claims.filter(c => { const { state } = cell(d, c); return !state || state !== 'unknown' && !used(d, c).length })).length
  const loose = v.conflicts.some(c => !c.text.trim() || c.claims.length < 2)
  const save = async () => {
    const refs = claims.map(c => c.ref)
    const made = await write.send({ id: now?.ref.id ?? 'a-' + newID().slice(0, 12), base_version: draft.base, claims: refs,
      rows: rows.map(d => ({ dimension: d, cells: claims.map(c => ({ claim: c.ref, text: cell(d, c).text, state: cell(d, c).state, passages: cell(d, c).state === 'unknown' ? [] : used(d, c) })) })),
      conflicts: v.conflicts.map(c => ({ text: c.text, claims: refs.filter(r => c.claims.includes(r.id)) })) }, { draft: draft.source })
    if (made) close()
  }
  return <section data-testid="lib-align-form"><h3>{now ? '改写对齐表' : '新的对齐表'}</h3>
    <Outdated draft={draft} latest={now?.ref.version ?? 0} />
    {draft.stale && now && <Table lib={lib} of={now} />}
    <fieldset disabled={write.shut}>
      {gone.map(r => <p key={r.id} className="lack" data-testid="lib-align-gone">这张表里的主张 {r.id} v{r.version} 没有读到，现在不能保存。 <button onClick={() => edit({ claims: v.claims.filter(x => x !== r) })}>不再对齐它</button></p>)}
      {moved.map(c => <p key={c.ref.id} className="lack" data-testid="lib-align-moved">你填的是按“{c.content.text}”的旧版写的，下面是现在的 v{c.ref.version}。 <button onClick={() => edit({ claims: v.claims.map(r => r.id === c.ref.id ? c.ref : r) })}>看过 v{c.ref.version} 了，按它对齐</button></p>)}
      {!!lost.length && <p className="lack" data-testid="lib-align-lost">勾选过的摘录没有读到（{[...new Set(lost)].join('、')}），现在不能保存。</p>}
      <div className="picks" role="group" aria-label="对齐哪几条主张">{lib.claims.map(c => <button key={c.ref.id} data-testid={'lib-align-' + c.ref.id} aria-pressed={v.claims.some(r => r.id === c.ref.id)} onClick={() => flip(c)}>{c.content.text}</button>)}</div>
      {claims.length < 2 ? <p className="faint">至少选两条。</p> : <div className="scroll"><table><thead><tr><th>对照项</th>{claims.map(c => <th key={c.ref.id}>{c.content.text}</th>)}</tr></thead>
        <tbody>{rows.map(d => <tr key={d}><th>{dimensions[d]}</th>{claims.map(c => { const x = cell(d, c), key = d + '-' + c.ref.id; return <td key={c.ref.id}>
          <Field id={'lib-cell-text-' + key} label="这一条怎么写" value={x.text} set={text => set(d, c, { text })} />
          <Choice id={'lib-cell-state-' + key} label="与其他几条相比" empty="请选择" value={x.state} set={state => set(d, c, { state })} options={cellStates} />
          {!!x.state && x.state !== 'unknown' && (cites(c).length ? cites(c).map(q => <label key={q.ref.id}><input type="checkbox" checked={x.passages.includes(q.ref.id)} data-testid={'lib-cell-cite-' + key}
            onChange={() => set(d, c, { passages: x.passages.includes(q.ref.id) ? x.passages.filter(p => p !== q.ref.id) : [...x.passages, q.ref.id] })} />“{q.content.quote}”</label>)
            : <p className="lack">这条主张没有与原文相符的依据，只能选“不知道”。</p>)}</td> })}</tr>)}</tbody></table></div>}
      {v.conflicts.map((x, i) => <article key={i}><Field id="lib-conflict" label="对齐之后仍然矛盾的是" value={x.text} set={text => edit({ conflicts: v.conflicts.map((y, j) => j === i ? { ...y, text } : y) })} />
        {claims.map(c => <label key={c.ref.id}><input type="checkbox" data-testid={'lib-conflict-' + c.ref.id} checked={x.claims.includes(c.ref.id)} onChange={() => edit({ conflicts: v.conflicts.map((y, j) => j === i ? { ...y, claims: y.claims.includes(c.ref.id) ? y.claims.filter(id => id !== c.ref.id) : [...y.claims, c.ref.id] } : y) })} />{c.content.text}</label>)}
        <button onClick={() => edit({ conflicts: v.conflicts.filter((_, j) => j !== i) })}>去掉</button></article>)}
      {claims.length > 1 && <Act icon="add" id="lib-conflict-add" onClick={() => edit({ conflicts: [...v.conflicts, { text: '', claims: [] }] })}>写下一处矛盾</Act>}
      {open > 0 && <p className="faint" data-testid="lib-align-open">还有 {open} 格没有选完：选“一致”或“不同”时，要勾选依据。</p>}
      {loose && <p className="faint">每处矛盾要写明是什么，并选至少两条主张。</p>}
      <p><button className="primary" data-testid="lib-align-save" disabled={claims.length < 2 || open > 0 || loose || unsure || draft.stale} onClick={save}>保存对齐表</button> <button onClick={close}>收起，草稿留着</button></p>
    </fieldset><Outcome write={write} again={save} />
  </section>
}
