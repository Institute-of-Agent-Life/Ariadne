import { useRef } from 'react'
import type { CommentRecord, Context, Counts, Distribution, Path, Stop, Unit } from '../api'
import { Raw, Word, word } from './words'

type Focus = { object?: Context['object']; highlight: string[] }

const state = { verified: '已核实', conflict: '冲突', partial: '部分核实', stopped: '追溯停止' }
const show = (value: string | number | null | undefined) => value ?? '未知'
const participation = (value: boolean | null) =>
  value == null ? '参与情况未知' : value ? '参与估计' : '未参与估计'

export function StopPanel({ stop }: { stop?: Stop | null }) {
  if (!stop) return null
  const { rule_version, label_version, source } = stop.versions
  return <div className="warning" data-testid="panel-stop">
    <strong>停在{word(stop.at.level)} · {stop.at.id}</strong>
    <p>{word(stop.level)} · {word(stop.reason)} · {stop.detail}</p>
    <p>涉及键 {stop.keys?.join('、')}</p>
    <small>规则 {show(rule_version)} · 标签 {show(label_version)} · 来源 {show(source)}</small>
    <Raw lines={['止于 ' + stop.at.level + ' · ' + stop.at.id, stop.level + ' / ' + stop.reason]} />
  </div>
}

export function Trail({ path, highlight, note }: { path?: Path | null; highlight?: boolean; note?: string }) {
  return <ol className="trail">{path?.map((step, index) =>
    <li key={index} data-highlighted={highlight} style={{ animationDelay: index * 110 + 'ms' }}>
      {step.label} · {step.id} {note}
    </li>)}</ol>
}

export function DistributionPanel({ data, open }: { data: Distribution; open: (unit: string) => void }) {
  return <section data-testid="panel-coefficient">
    <h2>{data.label}</h2>
    <p className="metric">{data.term}　{show(data.estimate)}</p>
    <p>标准误 {show(data.se)}　样本量 {show(data.n)}</p>
    <h3>产品 × 时间 · 保留数 / 成员数</h3>
    <div className="distribution">{data.units.map(row =>
      <button key={row.unit} data-testid={'unit-cell-' + row.unit} onClick={() => open(row.unit)}>
        <b>{row.product} {row.time}</b> {row.unit}
        <small>{state[row.status]}　{show(row.kept)} / {show(row.members)}</small>
      </button>)}</div>
  </section>
}

function Scope({ data, conflict }: { data: Counts; conflict?: boolean }) {
  return <>
    <p>来源已核实 {data.sources_verified} / {data.members} 条 · {data.complete ? '完整' : '不完整'}</p>
    <p>账号 {show(data.accounts)} · 文本 {conflict ? '冲突' : show(data.texts)}</p>
    {!data.complete && <small>已解析部分有 {data.accounts_verified} 个账号、{data.texts_verified} 种文本</small>}
  </>
}

export function UnitPanel({ data, open, object, highlight }: Focus & { data: Unit; open: (key: string) => void }) {
  const { numerator, denominator, rule, counts } = data
  const conflict = data.status === 'conflict'
  const selected = object?.kind === 'unit' && object.id === data.unit
  return <section data-testid="panel-unit" data-selected={selected} data-highlighted={selected && highlight.includes(data.unit)}>
    <h2>{data.product} {data.time} <small>{data.unit}</small></h2>
    <p>{state[data.status]} · {data.in_sample == null ? '入样情况未知' : data.in_sample ? '入样' : '未入样'}</p>
    {data.conflicts?.map((item, i) => <p className="warning" key={i}>
      <Word of={item.check} /> · {item.detail} · {item.keys?.join('、')}</p>)}
    <StopPanel stop={data.stop} />
    {!conflict && <>
      <p className="metric">{data.value == null ? data.computable === false ? '不可计算' : '比例未知'
        : data.value + '%'} {data.status !== 'verified' && <small>比例未核实</small>}</p>
      <p data-testid="unit-numerator-members">分子 {show(numerator?.value)} · {numerator?.members?.join('、')}</p>
      <p data-testid="unit-denominator-members">分母 {show(denominator?.value)} · {denominator?.members?.join('、')}</p>
      {counts && <div data-testid="unit-counts"><Scope data={counts} /><p>独立事件数未知</p></div>}
      {data.groups?.length > 0 && <h3>同文组</h3>}
      {data.groups?.map(group => <div className="group" key={group.group} data-testid={'unit-group-' + group.group}>
        <b>{group.group}</b> · 代表 {group.representative} · {state[group.status]}
        <Scope data={group} conflict={group.status === 'conflict'} />
      </div>)}
      {rule && <div>
        <h3>{rule.label} · {rule.code}</h3>
        <p>去重　{rule.dedupe}</p><p>权重　{rule.weights}</p>
        <p>缺失　{rule.missing}</p><p>门槛　{rule.threshold}</p><p>恢复　{rule.restore}</p>
        <small>规则 {show(data.rule_version)} · 标签 {show(data.label_version)}</small>
      </div>}
      <div data-testid="unit-excluded">
        {data.excluded?.length > 0 && <h3>排除原因</h3>}
        {data.excluded?.map(item => <p key={item.key} title={item.reason_code}>{item.key} · {item.reason}</p>)}
      </div>
      {!!data.missing_total && <p className="warning">缺失 {data.missing_total} 项 · {data.missing_keys?.join('、')}</p>}
      {data.members?.length > 0 && <h3>成员与原文</h3>}
      <div className="members">{data.members?.map(member =>
        <button key={member.key} data-testid={'unit-member-' + member.key} onClick={() => open(member.key)}>
          <b>{member.key}</b> · {member.kept ? '保留' : '排除'} · 权重 {show(data.weights?.[member.key])}
          <small>{participation(member.participates)} {member.stop?.reason}</small>
        </button>)}</div>
    </>}
  </section>
}

export function RecordPanel({ data, add, disabled, object, highlight }: Focus & {
  data: CommentRecord; add: (text: HTMLElement) => void; disabled: boolean
}) {
  const m = data.membership
  const text = useRef<HTMLQuoteElement>(null)
  const note = participation(data.participates)
  const selected = object?.kind === 'record' && object.id === data.key
  return <section data-testid="panel-record" data-selected={selected} data-highlighted={selected && highlight.includes(data.key)}>
    <h2>原始评论 · {data.key}</h2>
    <p>{note} · {data.unit}</p>
    {data.text != null && <>
      <blockquote ref={text} data-testid={'record-text-' + data.key}>{data.text}</blockquote>
      <button className="primary" data-testid="selection-add" disabled={disabled}
        onMouseDown={event => event.preventDefault()}
        onClick={() => add(text.current!)}>加入选区</button>
      <p>账号 {show(data.account)} · 来源 {show(data.source)}</p>
    </>}
    {m && <>
      <p>{m.kept ? '保留' : '排除'} · {m.reason}</p>
      <p>权重 {m.weight} · 分子标注 {m.in_numerator ? '是' : '否'}</p>
      <p>同文组 {m.group} · 代表 {m.representative}</p>
      <Raw lines={[m.reason_code, m.rule + ' · 规则 ' + m.rule_version + ' · 标签 ' + m.label_version]} />
    </>}
    <Trail path={data.path_up} note={data.participates === true ? undefined : note} />
    <StopPanel stop={data.stop} />
  </section>
}
