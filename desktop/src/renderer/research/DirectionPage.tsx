import { useEffect, useState, type ReactNode } from 'react'
import { sound, wanting, type Cite, type Directed, type Direction, type Explanation, type Obj, type Outlook, type Ref, type Sign, type Start, type StudyId, type Verified, type Watch } from '../../research'
import { Choice, Field, lines } from '../desk/parts'
import { newID } from '../desk/requests'
import { Icon } from '../icons'
import { noteKey, studyNode, type Ran } from '../treeGraph'
import { fresh, type Place } from './asking'
import { Act, Sheet } from './fields'
import { undecided } from './Parts'
import type { Notes, Research } from './useResearch'
import { measurable, noRuns, reason, signs, theory } from './words'
import { Conflict, drafts, nextOf, Outcome, useDraftOn, useWrite, version } from './writes'

const expected = (e: Explanation, observation: string): Sign => e.predictions?.find(p => p.observation === observation)?.expected ?? '?'
const refers = (x: Ref | string): x is Ref => typeof x !== 'string'

function Scene({ start, children }: { start: Start; children?: ReactNode }) {
  const p = start.phenomenon, lacks = wanting(p)
  return <section className="scene"><small>现象</small><h3>{p?.observation || <span className="lack">没有写看到了什么</span>}</h3>
    <p><small>场景</small> {p?.scene || <span className="lack">待补</span>}</p><p><small>看到就说明不对</small> {p?.falsifiers.join('；') || <span className="lack">待补</span>}</p>
    {!!lacks.length && <p className="warning" data-testid="start-phenomenon-lacks">这一版的现象还不齐，不能拿来列竞争解释。还差：{lacks.join('、')}。</p>}{children}</section>
}

// Reads the version of the start that something was written for. Nothing else may
// stand in for it.
function usePhenomenon(ref: Ref | undefined, now: Obj<Start>) {
  const [older, setOlder] = useState<{ key: string; start?: Obj<Start>; error?: string }>()
  const [tick, setTick] = useState(0)
  const same = !ref || ref.version === now.ref.version && ref.sha256 === now.ref.sha256
  const key = ref ? ref.version + ref.sha256 : ''
  useEffect(() => {
    if (same) return
    let live = true
    setOlder(undefined)
    version<Obj<Start>>('starts', ref, sound.start).then(start => { if (live) setOlder({ key, start }) }, e => { if (live) setOlder({ key, error: (e as Error).message }) })
    return () => { live = false }
  }, [same, key, tick])
  const read = same ? { start: now } : older?.key === key ? older : undefined
  return { start: read?.start, older: !same, again: () => setTick(n => n + 1), error: older?.key === key ? older.error : undefined }
}
function At({ at, now }: { at: ReturnType<typeof usePhenomenon>; now: number }) {
  if (at.start) return <Scene start={at.start.content}>{at.older && <p className="faint" data-testid="start-phenomenon">这是写这个方向时的 v{at.start.ref.version}，现在已经有 v{now}。</p>}</Scene>
  return at.error ? <p className="warning" role="alert">当时的现象没有读到 · {at.error} <button onClick={at.again}>重读</button></p> : <p role="status">正在读取当时的现象…</p>
}

const favored = (d: Direction, id: string) => id === 'neither' ? '两边都不支持' : '支持「' + (d.explanations.find(x => x.id === id)?.text ?? id) + '」'
// The core counts the parts of a claim from zero.
const places = (list: number[] | null, unit: string) => list?.length ? ['第 ' + list.map(i => i + 1).join('、') + ' ' + unit] : []
const cited = ({ ref, parts: p }: Cite) => [ref.id + ' v' + ref.version, ...places(p?.passages, '段引文'), ...places(p?.statistics, '个统计量')].join(' ')
const cites = (list: Cite[] | null, name: string) => list?.length ? list.length + ' 条' + name + '（' + list.map(cited).join('、') + '）' : '没有' + name + '的依据'
const unknown = <span className="lack">没有读到</span>

// Predictions of all explanations side by side. Whether an observation can tell
// them apart, and what still counts of the evidence, is the word of the core.
function Compared({ d, outlook }: { d: Direction; outlook?: Outlook }) {
  return <section data-testid="start-compared"><h3>各自预期会看到什么 <span className="chip">只是预期，不是结果</span></h3>
    <div className="scroll"><table>
      <thead><tr><th scope="col">观测</th>{d.explanations.map(e => <th key={e.id} scope="col">{e.text}</th>)}<th scope="col">能否区分</th><th scope="col">能否观测</th><th scope="col">你当时的判断</th><th scope="col">现在还算数的</th></tr></thead>
      <tbody>{d.observations.map(o => {
        const now = outlook?.evidence.filter(e => e.observation === o.id), of = (i: number) => now?.[i]?.ref.id === o.evidence[i].ref.id ? now[i] : undefined
        const good = o.evidence.filter((_, i) => of(i)?.ok)
        return <tr key={o.id} data-testid="start-observation" data-theory={outlook?.theory[o.id]}>
          <th scope="row">{o.text}</th>
          {d.explanations.map(e => <td key={e.id} data-sign={expected(e, o.id)}><b aria-hidden="true">{expected(e, o.id)}</b> {signs[expected(e, o.id)]}</td>)}
          <td>{outlook ? <span className="chip" data-mark={outlook.theory[o.id] === 'distinguishes' ? 'done' : 'waiting'}>{theory[outlook.theory[o.id]]}</span> : unknown}</td>
          <td>{measurable[o.measurable]}</td>
          <td data-testid="start-judged">{o.evidence.length ? o.evidence.map((e, i) => <p key={i}>{e.ref.id}<small> · {favored(d, e.favors)}</small></p>) : <span className="lack">没有</span>}</td>
          <td data-testid="start-counts">{!o.evidence.length ? <span className="lack">没有</span> : !outlook ? unknown : <>
            {good.map((e, i) => <p key={i}>{e.ref.id}<small> · {favored(d, e.favors)}</small></p>)}
            {!good.length && <p className="lack">没有</p>}
            {o.evidence.map((e, i) => !of(i)?.ok && <p key={'x' + i} className="lack">{e.ref.id}<small> · {of(i) ? '现在不算 · ' + (of(i)!.reasons ?? []).map(reason).join('；') : '没有核实'}</small></p>)}</>}</td>
        </tr>
      })}</tbody>
    </table></div>
  </section>
}

export function DirectionView({ direction, runs }: { direction: Directed; runs: Ran }) {
  const { content: d, outlook } = direction
  const apart = d.observations.filter(o => outlook?.theory[o.id] === 'distinguishes')
  const text = (id: string) => d.explanations.find(e => e.id === id)?.text ?? id
  return <>
    {runs !== 'yes' && <p className="faint" data-testid="start-no-runs">{runs === 'no' ? '这个研究还没有运行，下面写的都是预期。' : noRuns[runs]}</p>}
    {!outlook && <p className="warning" role="status" data-testid="start-unjudged">这次没有读到核心现在的判断。下面只是你写过的内容，不说明哪个解释成立。</p>}
    {outlook?.undecided && <div className="verdict" data-testid="start-undecided"><Icon name="compass" /><div>
      <b>{undecided(d.explanations.length)}</b>
      <p>还缺能区分它们的证据。{apart.length ? '可以去看：' + apart.map(o => o.text).join('、') + '。' : '现在列出的观测里，没有一项能区分它们。'}</p></div></div>}
    {!!outlook?.supported.length && <div className="verdict" data-testid="start-supported"><Icon name="flag" /><div>
      <b>现在还算数的证据分别支持：{outlook.supported.map(text).join('、')}</b><p>怎么取舍由你决定。</p></div></div>}
    <div className="rivals">{d.explanations.map((e, i) => <section key={e.id} data-testid="start-explanation">
      <small>{d.explanations.length > 1 ? '竞争解释' : '解释'} {i + 1}</small><h3>{e.text}</h3>
      <p>{e.mechanism || <span className="lack">机制还没有写</span>}</p>
      <p><span className="chip" data-mark="waiting">机制未证明</span></p>
      <p><small>你列的依据</small> {cites(e.support, '支持')} · {cites(e.against, '反对')}</p>
      {outlook?.unusable.filter(u => u.explanation === e.id).map((u, i) => <p key={JSON.stringify([i, u.ref])} className="warning">{u.ref.id} 现在不能作依据 · {(u.reasons ?? []).map(reason).join('；')}</p>)}
    </section>)}</div>
    {d.observations.length ? <Compared d={d} outlook={outlook} /> : <section><h3>观测</h3><p className="lack">还没有列出任何观测，也就没有办法区分。</p></section>}
    <div className="rivals">
      <section data-testid="start-next-test"><h3>下一项最省的检验</h3>
        <p>{d.next_test.what || <span className="lack">还没有写</span>}</p>
        <p><small>代价</small> {d.next_test.cost || <span className="lack">还没有估</span>}</p>
        <p><small>会看</small> {d.next_test.observations?.length ? d.observations.filter(o => d.next_test.observations!.includes(o.id)).map(o => o.text).join('、') : <span className="lack">没有指明观测</span>}</p>
        {outlook?.next_test.includes('cannot_distinguish') && <p className="warning">此检验不能区分</p>}
        {outlook?.next_test.includes('measure_first') && <p className="warning">先补测量</p>}
      </section>
      <section><h3>什么时候停下</h3><p data-testid="start-stop">{d.stop_when}</p>
        <h3>还缺什么</h3>{d.gaps?.length ? d.gaps.map(g => <p key={g}>{g}</p>) : <p className="lack">没有写</p>}</section>
      <section data-testid="start-searched"><h3>找过的范围</h3>
        {d.searched?.length ? <>{!d.explanations.some(e => e.support?.length || e.against?.length) && <p>在此范围内未找到</p>}
          {d.searched.map((x, i) => <p key={i}>{refers(x) ? '检索 ' + x.id : x}</p>)}</> : <p className="lack">没有写</p>}</section>
    </div>
  </>
}

interface Form {
  phenomenon: Ref; explanations: Omit<Explanation, 'predictions'>[]; observations: Watch[]; expected: Record<string, Sign>
  gaps: string; what: string; cost: string; next: string[]; stop: string; ranges: string; searches: Ref[]
}
const rival = (): Form['explanations'][number] => ({ id: 'e-' + newID().slice(0, 10), text: '', mechanism: '', support: [], against: [] })
const watch = (): Watch => ({ id: 'o-' + newID().slice(0, 10), text: '', measurable: 'pending' })
// The core takes any words as an id, so no sign can part two of them.
const cell = (explanation: string, observation: string) => JSON.stringify([explanation, observation])

function formOf(d: Direction | undefined, start: Ref): Form {
  if (!d) return { phenomenon: start, explanations: [rival(), rival()], observations: [watch()], expected: {}, gaps: '', what: '', cost: '', next: [], stop: '', ranges: '', searches: [] }
  return { phenomenon: d.phenomenon, explanations: d.explanations.map(({ predictions: _, ...e }) => e),
    observations: d.observations.map(({ evidence: _, ...o }) => o),
    expected: Object.fromEntries(d.explanations.flatMap(e => (e.predictions ?? []).map(p => [cell(e.id, p.observation), p.expected]))),
    gaps: (d.gaps ?? []).join('\n'), what: d.next_test.what, cost: d.next_test.cost, next: d.next_test.observations ?? [], stop: d.stop_when,
    ranges: (d.searched ?? []).filter(x => !refers(x)).join('\n'), searches: (d.searched ?? []).filter(refers) }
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

// What somebody saved meanwhile, all of it: also the phenomenon that it is about, which
// need not be the one of the draft.
function Newer({ direction, at, draft, now, runs }: { direction: Directed; at: ReturnType<typeof usePhenomenon>; draft: Ref; now: number; runs: Ran }) {
  const { phenomenon: ref } = direction.content
  return <div data-testid="start-direction-newer"><h3>v{direction.ref.version} 的内容</h3>
    <p>{ref.version === draft.version && ref.sha256 === draft.sha256 ? '它和你填的都按现象 v' + ref.version + '。'
      : '它按现象 v' + ref.version + '，你填的按现象 v' + draft.version + '。按你填的保存，就会改回 v' + draft.version + '。'}</p>
    <At at={at} now={now} /><DirectionView direction={direction} runs={runs} /></div>
}

// id is that of the direction that is being changed. While it cannot be read, what
// was typed stays, and it never turns into a new direction. old is what was read last,
// and latest the same if the latest reading got it.
function DirectionForm({ study, start, id = '', old, latest, runs, notes, research, done, cancel }: {
  study: StudyId; start: Obj<Start>; id?: string; old?: Directed; latest?: Verified<Directed>; runs: Ran; notes: Notes; research: Research; done: (made: Ref) => void; cancel?: () => void
}) {
  // Another version of the phenomenon is taken only as the latest reading has it, and so
  // is the one that something new is about.
  const newer = fresh(notes.now.start, studyNode(study)), unfit = newer ? wanting(newer.content.phenomenon) : []
  const [first] = useState(() => formOf(undefined, start.ref))
  const place: Place = { path: 'directions', study, use: id ? 'revise' : 'new', target: noteKey(study, 'direction', id), form: drafts.direction(study, id) }
  const draft = useDraftOn<Form>(place, old, latest, () => old ? formOf(old.content, start.ref) : { ...first, phenomenon: (newer ?? start).ref },
    // What a form does not show is never put back to what it was.
    v => latest ? { searches: (latest.content.searched ?? []).filter(refers), explanations: v.explanations.map(e => {
      const now = latest.content.explanations.find(x => x.id === e.id)
      return now ? { ...e, support: now.support, against: now.against } : e
    }) } : {})
  const unread = !id && !newer && !draft.waiting
  const write = useWrite<Direction>(place, research.read)
  const at = usePhenomenon(draft.value.phenomenon, start)
  const theirs = usePhenomenon(draft.stale ? latest?.content.phenomenon : undefined, start)
  const f = draft.value, set = draft.edit
  const lack = [...lacking(f), ...at.start ? wanting(at.start.content.phenomenon).map(x => '现象里' + x) : []]
  const reread = () => void research.read(study)
  async function save() {
    if (draft.ready === undefined || unread) return
    const made = await write.send({ id, base_version: draft.ready, phenomenon: f.phenomenon,
      explanations: f.explanations.map(e => ({ ...e, support: e.support ?? [], against: e.against ?? [],
        predictions: f.observations.map(o => ({ observation: o.id, expected: f.expected[cell(e.id, o.id)] ?? '?' })) })),
      observations: f.observations, gaps: lines(f.gaps), stop_when: f.stop, searched: [...f.searches, ...lines(f.ranges)],
      next_test: { what: f.what, cost: f.cost, observations: f.next.filter(id => f.observations.some(o => o.id === id)) } }, { draft: draft.source })
    if (made) done(made.ref)
  }
  const explain = (id: string, next: object) => set({ explanations: f.explanations.map(e => e.id === id ? { ...e, ...next } : e) })
  const observe = (id: string, next: object) => set({ observations: f.observations.map(o => o.id === id ? { ...o, ...next } : o) })
  return <div data-testid="start-direction-form">
    <Conflict draft={draft} now={latest} whole={!!theirs.start} reread={reread}>
      {latest && <Newer direction={latest} at={theirs} draft={f.phenomenon} now={start.ref.version} runs={runs} />}</Conflict>
    <At at={at} now={start.ref.version} />
    {unread && <p className="warning" role="alert" data-testid="start-phenomenon-unread">现在读不到最新的现象。{draft.begun ? '你填的还留着，读到之前不能保存。' : '读到之前不能开始写新的方向。'} <button onClick={reread}>重读</button></p>}
    <fieldset disabled={write.shut || unread && !draft.begun}>
      {at.older && <div className="warning" role="status" data-testid="start-phenomenon-newer">现象后来有了 v{start.ref.version}，这里仍按 v{f.phenomenon.version}。
        {newer ? <>换过去之后，之前对证据的判断要重新看过。<details open={!!unfit.length}><summary>先看 v{newer.ref.version}</summary><Scene start={newer.content} /></details>
          <button disabled={!!unfit.length} onClick={() => set({ phenomenon: newer.ref })}>改按 v{newer.ref.version}</button></>
          : <>它这次没有读到，读到之前不能换过去。 <button onClick={reread}>重读</button></>}</div>}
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
      <button className="primary" data-testid="start-direction-save" disabled={!!lack.length || draft.ready === undefined || unread || !at.start} onClick={save}>{id ? '保存成' + nextOf(draft) : '保存方向'}</button>
      {cancel && <button onClick={cancel}>先不改，回去看</button>}
      {!!lack.length && <span className="faint" data-testid="start-lacking">还差：{lack.join('、')}</span>}</div>
    </fieldset>
    <Outcome write={write} again={async () => {
      const made = await write.again()
      if (made) done(made.ref)
    }} />
  </div>
}

export function DirectionPage({ study, id, notes, runs, research, close, opened }: {
  study: StudyId; id?: string; notes: Notes & { start: Obj<Start> }; runs: Ran; research: Research; close: () => void; opened: (id: string) => void
}) {
  const direction = notes.directions.find(d => d.ref.id === id), { start } = notes
  const [editing, setEditing] = useState(false)
  const form = !id || editing
  // The direction keeps the phenomenon that it was written for.
  const at = usePhenomenon(form ? undefined : direction?.content.phenomenon, start)
  return <Sheet crumb="研究方向" title={direction ? direction.content.explanations.map(e => e.text).join(' / ') : id ? editing ? '修改这个方向' : '找不到这个方向' : '列竞争解释'} close={close}
    acts={direction && !editing && <Act icon="pen" id="start-direction-edit" onClick={() => setEditing(true)}>修改</Act>}>
    {!!notes.unread.length && <p className="warning" role="alert">{notes.unread.join('、')}没有读到，下面可能不是最新的 · {notes.why} <button onClick={() => void research.read(study)}>重读</button></p>}
    {form ? <DirectionForm key={id ?? ''} study={study} start={start} id={id} old={direction} latest={notes.now.directions.find(d => d.ref.id === id)} runs={runs} notes={notes} research={research}
      done={made => { setEditing(false); opened(made.id) }} cancel={editing ? () => setEditing(false) : undefined} />
      : direction && <><At at={at} now={start.ref.version} /><DirectionView direction={direction} runs={runs} /></>}
  </Sheet>
}
