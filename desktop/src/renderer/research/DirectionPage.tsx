import { useEffect, useState, type ReactNode } from 'react'
import type { Directed, Direction, Explanation, Obj, Ref, Sign, Start, StudyId, Watch } from '../../research'
import { Choice, Field, lines, Problem } from '../desk/parts'
import { newID } from '../desk/requests'
import { Icon } from '../icons'
import { Act, Sheet } from './fields'
import { undecided } from './Parts'
import type { Notes, Research } from './useResearch'
import { measurable, reason, signs, theory } from './words'
import { drafts, Outcome, Outdated, useDraftOn, useWrite, version } from './writes'

const expected = (e: Explanation, observation: string): Sign => e.predictions?.find(p => p.observation === observation)?.expected ?? '?'
const isRef = (x: Ref | string): x is Ref => typeof x !== 'string'

function Scene({ start, children }: { start: Start; children?: ReactNode }) {
  const p = start.phenomenon!
  return <section className="scene"><small>现象</small><h3>{p.observation}</h3>
    <p><small>场景</small> {p.scene}</p><p><small>看到就说明不对</small> {p.falsifiers.join('；')}</p>{children}</section>
}

// Predictions of all explanations side by side. Whether an observation can tell
// them apart is the word of the core.
function Compared({ direction: { content: d, outlook } }: { direction: Directed }) {
  return <section data-testid="start-compared"><h3>各自预期会看到什么 <span className="chip">只是预期，不是结果</span></h3>
    <div className="scroll"><table>
      <thead><tr><th scope="col">观测</th>{d.explanations.map(e => <th key={e.id} scope="col">{e.text}</th>)}<th scope="col">能否区分</th><th scope="col">能否观测</th><th scope="col">已有证据</th></tr></thead>
      <tbody>{d.observations.map(o => <tr key={o.id} data-testid="start-observation" data-theory={outlook.theory[o.id]}>
        <th scope="row">{o.text}</th>
        {d.explanations.map(e => <td key={e.id} data-sign={expected(e, o.id)}><b aria-hidden="true">{expected(e, o.id)}</b> {signs[expected(e, o.id)]}</td>)}
        <td><span className="chip" data-mark={outlook.theory[o.id] === 'distinguishes' ? 'done' : 'waiting'}>{theory[outlook.theory[o.id]]}</span></td>
        <td>{measurable[o.measurable]}</td>
        <td>{o.evidence.length ? o.evidence.map(e => <p key={e.ref.id}>{e.ref.id}<small> · {e.favors === 'neither' ? '两边都不支持' : '支持「' + (d.explanations.find(x => x.id === e.favors)?.text ?? e.favors) + '」'}</small></p>) : <span className="lack">没有</span>}</td>
      </tr>)}</tbody>
    </table></div>
  </section>
}

export function DirectionView({ direction, runs }: { direction: Directed; runs: boolean }) {
  const { content: d, outlook } = direction
  const apart = d.observations.filter(o => outlook.theory[o.id] === 'distinguishes')
  const text = (id: string) => d.explanations.find(e => e.id === id)?.text ?? id
  return <>
    {!runs && <p className="faint" data-testid="start-no-runs">这个研究还没有运行，下面写的都是预期。</p>}
    {outlook.undecided && <div className="verdict" data-testid="start-undecided"><Icon name="compass" /><div>
      <b>{undecided(d.explanations.length)}</b>
      <p>还缺能区分它们的证据。{apart.length ? '可以去看：' + apart.map(o => o.text).join('、') + '。' : '现在列出的观测里，没有一项能区分它们。'}</p></div></div>}
    {!!outlook.supported.length && <div className="verdict" data-testid="start-supported"><Icon name="flag" /><div>
      <b>现有证据分别支持：{outlook.supported.map(text).join('、')}</b><p>怎么取舍由你决定。</p></div></div>}
    <div className="rivals">{d.explanations.map((e, i) => <section key={e.id} data-testid="start-explanation">
      <small>{outlook.competing ? '竞争解释' : '解释'} {i + 1}</small><h3>{e.text}</h3>
      <p>{e.mechanism || <span className="lack">机制还没有写</span>}</p>
      <p><span className="chip" data-mark="waiting">机制未证明</span></p>
      <p><small>依据</small> {e.support?.length ? e.support.length + ' 条支持' : '没有支持的依据'} · {e.against?.length ? e.against.length + ' 条反对' : '没有反对的依据'}</p>
      {outlook.unusable.filter(u => u.explanation === e.id).map(u => <p key={u.ref.kind + u.ref.id} className="warning">{u.ref.id} 现在不能作依据 · {(u.reasons ?? []).map(reason).join('；')}</p>)}
    </section>)}</div>
    {d.observations.length ? <Compared direction={direction} /> : <section><h3>观测</h3><p className="lack">还没有列出任何观测，也就没有办法区分。</p></section>}
    <div className="rivals">
      <section data-testid="start-next-test"><h3>下一项最省的检验</h3>
        <p>{d.next_test.what || <span className="lack">还没有写</span>}</p>
        <p><small>代价</small> {d.next_test.cost || <span className="lack">还没有估</span>}</p>
        <p><small>会看</small> {d.next_test.observations?.length ? d.observations.filter(o => d.next_test.observations!.includes(o.id)).map(o => o.text).join('、') : <span className="lack">没有指明观测</span>}</p>
        {outlook.next_test.includes('cannot_distinguish') && <p className="warning">此检验不能区分</p>}
        {outlook.next_test.includes('measure_first') && <p className="warning">先补测量</p>}
      </section>
      <section><h3>什么时候停下</h3><p data-testid="start-stop">{d.stop_when}</p>
        <h3>还缺什么</h3>{d.gaps?.length ? d.gaps.map(g => <p key={g}>{g}</p>) : <p className="lack">没有写</p>}</section>
      <section data-testid="start-searched"><h3>找过的范围</h3>
        {d.searched?.length ? <>{!d.explanations.some(e => e.support?.length || e.against?.length) && <p>在此范围内未找到</p>}
          {d.searched.map((x, i) => <p key={i}>{isRef(x) ? '检索 ' + x.id : x}</p>)}</> : <p className="lack">没有写</p>}</section>
    </div>
  </>
}

interface Form {
  phenomenon: Ref; explanations: Omit<Explanation, 'predictions'>[]; observations: Watch[]; expected: Record<string, Sign>
  gaps: string; what: string; cost: string; next: string[]; stop: string; ranges: string; searches: Ref[]
}
const rival = (): Form['explanations'][number] => ({ id: 'e-' + newID().slice(0, 10), text: '', mechanism: '', support: [], against: [] })
const watch = (): Watch => ({ id: 'o-' + newID().slice(0, 10), text: '', measurable: 'pending' })
const cell = (explanation: string, observation: string) => explanation + ' ' + observation

function formOf(d: Direction | undefined, start: Ref): Form {
  if (!d) return { phenomenon: start, explanations: [rival(), rival()], observations: [watch()], expected: {}, gaps: '', what: '', cost: '', next: [], stop: '', ranges: '', searches: [] }
  return { phenomenon: d.phenomenon, explanations: d.explanations.map(({ predictions: _, ...e }) => e),
    observations: d.observations.map(({ evidence: _, ...o }) => o),
    expected: Object.fromEntries(d.explanations.flatMap(e => (e.predictions ?? []).map(p => [cell(e.id, p.observation), p.expected]))),
    gaps: (d.gaps ?? []).join('\n'), what: d.next_test.what, cost: d.next_test.cost, next: d.next_test.observations ?? [], stop: d.stop_when,
    ranges: (d.searched ?? []).filter(x => !isRef(x)).join('\n'), searches: (d.searched ?? []).filter(isRef) }
}

// What the core would refuse, in the words of the form.
function lacking(f: Form) {
  const cited = f.explanations.some(e => e.support?.length || e.against?.length)
  return [
    ...f.explanations.flatMap((e, i) => e.text.trim() ? [] : ['第 ' + (i + 1) + ' 个解释']),
    ...f.observations.flatMap((o, i) => o.text.trim() ? [] : ['第 ' + (i + 1) + ' 项观测']),
    ...f.stop.trim() ? [] : ['什么时候停下'],
    ...cited || lines(f.ranges).length || f.searches.length ? [] : ['找过的范围']
  ]
}

function DirectionForm({ study, start, old, research, done, cancel }: {
  study: StudyId; start: Obj<Start>; old?: Directed; research: Research; done: (made: Ref) => void; cancel?: () => void
}) {
  const [first] = useState(() => formOf(old?.content, start.ref))
  const latest = old?.ref.version ?? 0
  const draft = useDraftOn<Form>(drafts.direction(study, old?.ref.id), latest, () => old ? formOf(old.content, start.ref) : first)
  const write = useWrite<Direction>('directions', study, b => b.id === (old?.ref.id ?? ''))
  const f = draft.value, set = draft.edit
  const lack = lacking(f)
  async function save() {
    const made = await write.send({ id: old?.ref.id ?? '', base_version: draft.base, phenomenon: f.phenomenon,
      explanations: f.explanations.map(e => ({ ...e, support: e.support ?? [], against: e.against ?? [],
        predictions: f.observations.map(o => ({ observation: o.id, expected: f.expected[cell(e.id, o.id)] ?? '?' })) })),
      observations: f.observations, gaps: lines(f.gaps), stop_when: f.stop, searched: [...f.searches, ...lines(f.ranges)],
      next_test: { what: f.what, cost: f.cost, observations: f.next.filter(id => f.observations.some(o => o.id === id)) } })
    if (!made) return
    await research.read(study)
    done(made.ref)
  }
  const explain = (id: string, next: object) => set({ explanations: f.explanations.map(e => e.id === id ? { ...e, ...next } : e) })
  const observe = (id: string, next: object) => set({ observations: f.observations.map(o => o.id === id ? { ...o, ...next } : o) })
  return <div data-testid="start-direction-form">
    <Outdated draft={draft} latest={latest} />
    {f.phenomenon.version !== start.ref.version && <div className="warning" role="status" data-testid="start-phenomenon-newer">现象后来有了 v{start.ref.version}，这里仍按 v{f.phenomenon.version}。
      换过去之后，之前对证据的判断要重新看过。<button onClick={() => set({ phenomenon: start.ref })}>改按 v{start.ref.version}</button></div>}
    <fieldset disabled={!!write.waiting}>
      <div className="rivals">{f.explanations.map((e, i) => <section key={e.id}>
        <Field id={'start-explanation-' + i} label={'解释 ' + (i + 1)} area value={e.text} set={text => explain(e.id, { text })} />
        <Field id={'start-mechanism-' + i} label="它靠什么起作用（未证明）" area value={e.mechanism} set={mechanism => explain(e.id, { mechanism })} />
        {f.explanations.length > 1 && <button onClick={() => set({ explanations: f.explanations.filter(x => x !== e) })}>去掉这个解释</button>}
      </section>)}</div>
      <Act icon="add" id="start-more-explanations" onClick={() => set({ explanations: [...f.explanations, rival()] })}>再加一个解释</Act>
      {f.explanations.length < 2 && <p className="faint">至少两个解释，才算竞争解释。</p>}
      <section><h3>什么观测能把它们分开</h3>
        {f.observations.map((o, i) => <article key={o.id}>
          <Field id={'start-observation-' + i} label={'观测 ' + (i + 1)} value={o.text} set={text => observe(o.id, { text })} />
          <div className="pair">
            {f.explanations.map((e, j) => <Choice key={e.id} id={'start-expected-' + i + '-' + j} label={(e.text.trim() || '解释 ' + (j + 1)) + ' 预期'}
              value={f.expected[cell(e.id, o.id)] ?? '?'} set={v => set({ expected: { ...f.expected, [cell(e.id, o.id)]: v as Sign } })}
              options={Object.fromEntries(Object.entries(signs).map(([k, v]) => [k, k + ' ' + v]))} />)}
            <Choice id={'start-measurable-' + i} label="现在能不能测" value={o.measurable} set={v => observe(o.id, { measurable: v })} options={measurable} />
          </div>
          <div className="ends"><label><input type="checkbox" data-testid={'start-next-' + i} checked={f.next.includes(o.id)}
            onChange={v => set({ next: v.target.checked ? [...f.next, o.id] : f.next.filter(x => x !== o.id) })} />下一项检验就看它</label>
            <button onClick={() => set({ observations: f.observations.filter(x => x !== o) })}>去掉这项观测</button></div>
        </article>)}
        <Act icon="add" id="start-more-observations" onClick={() => set({ observations: [...f.observations, watch()] })}>再加一项观测</Act>
      </section>
      <div className="rivals">
        <section><Field id="start-what" label="下一项最省的检验" area value={f.what} set={what => set({ what })} />
          <Field id="start-cost" label="要花多少时间或费用" value={f.cost} set={cost => set({ cost })} /></section>
        <section><Field id="start-stop-when" label="什么时候停下" area value={f.stop} set={stop => set({ stop })} />
          <Field id="start-gaps" label="还缺什么（一行一条）" area value={f.gaps} set={gaps => set({ gaps })} /></section>
        <section><Field id="start-ranges" label="找过哪些范围，都没有找到（一行一条）" area value={f.ranges} set={ranges => set({ ranges })} />
          {f.searches.map(s => <p key={s.id}>检索 {s.id}</p>)}</section>
      </div>
      <div className="save">
      <button className="primary" data-testid="start-direction-save" disabled={!!lack.length || draft.stale} onClick={save}>{old ? '保存成 v' + (latest + 1) : '保存方向'}</button>
      {cancel && <button onClick={cancel}>先不改，回去看</button>}
      {!!lack.length && <span className="faint" data-testid="start-lacking">还差：{lack.join('、')}</span>}</div>
    </fieldset>
    <Outcome write={write} again={save} />
  </div>
}

export function DirectionPage({ study, id, notes, runs, research, close, opened }: {
  study: StudyId; id?: string; notes: Notes; runs: boolean; research: Research; close: () => void; opened: (id: string) => void
}) {
  const direction = notes.directions.find(d => d.ref.id === id)
  const start = notes.start
  const [editing, setEditing] = useState(false)
  // The direction keeps the phenomenon that it was written for.
  const about = direction?.content.phenomenon
  const newer = !!about && !!start && about.version !== start.ref.version
  const [older, setOlder] = useState<{ version: number; start?: Obj<Start>; error?: string }>()
  useEffect(() => {
    if (!newer) return
    let live = true
    version<Obj<Start>>('starts', about).then(start => { if (live) setOlder({ version: about.version, start }) },
      e => { if (live) setOlder({ version: about.version, error: (e as Error).message }) })
    return () => { live = false }
  }, [newer, about?.version])
  const was = newer ? older?.version === about.version ? older.start : undefined : start
  const form = !id || editing
  return <Sheet crumb="研究方向" title={direction ? direction.content.explanations.map(e => e.text).join(' / ') : id ? '找不到这个方向' : '列竞争解释'} close={close}
    acts={direction && !editing && <Act icon="pen" id="start-direction-edit" onClick={() => setEditing(true)}>修改</Act>}>
    {!!notes.unread.length && <p className="warning" role="alert">{notes.unread.join('、')}没有读到，下面可能不是最新的 · {notes.why} <button onClick={() => void research.read(study)}>重读</button></p>}
    {(direction || !id) && (was ? <Scene start={was.content}>{newer && <p className="faint">这是写这个方向时的 v{about.version}，现在已经有 v{start!.ref.version}。</p>}</Scene>
      : <Problem>{older?.error && '当时的现象没有读到 · ' + older.error}</Problem>)}
    {form && start && <DirectionForm key={id ?? ''} study={study} start={start} old={direction} research={research}
      done={made => { setEditing(false); opened(made.id) }} cancel={editing ? () => setEditing(false) : undefined} />}
    {direction && !editing && <DirectionView direction={direction} runs={runs} />}
  </Sheet>
}
