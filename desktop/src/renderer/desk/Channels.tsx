import { useEffect, useState } from 'react'
import records from '../../../../examples/p04-agents/capability/records.csv?raw'
import { api } from '../../api'
import type { ProposalState } from '../../branch'
import { about, steps, type Channel, type Place } from '../../desk'
import { outer, useFields } from './NewTask'
import { Chip, Choice, Field, Problem, Study } from './parts'
import { write } from './requests'
import { useAction, useSaved } from './useDesk'

export function Channels({ place, list, after }: { place: Place; list: Channel[]; after: () => Promise<unknown> }) {
  return <section className="derive" data-testid="channels">
    <h2>通道</h2>
    <Study place={place} />
    {!list.length && <p>工作区里还没有通道设置</p>}
    {list.map(c => <One key={c.id} channel={c} place={place} after={after} />)}
  </section>
}

function One({ channel: c, place, after }: { channel: Channel; place: Place; after: () => Promise<unknown> }) {
  const { busy, error, run } = useAction(after)
  const at = 'channels/' + c.id
  return <article data-testid={'channel-' + c.id}>
    <h3>{c.id}</h3>
    <small>{c.provider}{c.endpoint && ' · ' + c.endpoint}{c.model.name && ' · ' + [c.model.vendor, c.model.name, c.model.version].filter(Boolean).join(' ')}</small>
    <Problem>{c.problem}</Problem>
    {(Object.keys(steps) as (keyof typeof steps)[]).map(k => {
      // A permission is given in one study, and says nothing about another.
      const item = k === 'authorized' && !about(c.access, place) ? undefined : c.access?.[k]
      return <p key={k} data-testid={'channel-' + c.id + '-' + k} data-passed={!!item?.passed} title={item?.command}>
        <Chip mark={item?.passed ? 'done' : 'waiting'}>{item?.passed ? '有证据' : '缺'}</Chip> {steps[k]}
        {item && <small> {item.passed ? [item.detail, item.at].filter(Boolean).join(' · ') : item.without}</small>}</p>
    })}
    <button data-testid={'channel-probe-' + c.id} disabled={busy || !place.study}
      onClick={() => run(() => write(at + '/probe', { study: place.study, synthetic: !!place.synthetic }))}>探测</button>
    {!outer(c) && <Sample channel={c} place={place} after={after} />}
    {c.provider === 'yuki' && <Pull channel={c} place={place} after={after} />}
    <Problem>{error}</Problem>
  </article>
}

// The sample checks a channel with one answer that is known beforehand.
function Sample({ channel, place, after }: { channel: Channel; place: Place; after: () => Promise<unknown> }) {
  const { busy, error, run } = useAction(after)
  const [by, setBy] = useSaved('by', '')
  const [form, setForm] = useState({ sample: records, proposal: '' })
  const [all, setProposals] = useState<ProposalState['proposal'][]>()
  const proposals = all?.filter(p => p.base.run === place.run)
  const { fields, form: columnsForm, missing } = useFields(place)
  const load = () => all ?? run(async () => {
    setProposals((await api<{ proposals: ProposalState[] }>('proposals')).proposals.map(p => p.proposal))
  })
  // A proposal belongs to one run. The next run needs one of its own.
  useEffect(() => setForm(old => ({ ...old, proposal: '' })), [place.run])
  // A permission counts for one selection. The sample has that of its proposal.
  const selection = proposals?.find(p => p.id === form.proposal)?.selection?.id ?? ''
  return <details data-testid={'channel-sample-' + channel.id} onToggle={e => e.currentTarget.open && load()}>
    <summary>跑接入样例</summary>
    <p>会真实调用一次通道，按策略和额度计费。</p>
    {channel.access?.steps?.map((s, i) => <p key={s.name} data-testid={'channel-step-' + (i + 1)} data-passed={s.passed}>
      <Chip mark={s.passed ? 'done' : 'ended'}>{s.passed ? '通过' : '未通过'}</Chip> 第 {i + 1} 步 · {s.detail}</p>)}
    <Choice id="channel-sample-proposal" label="供预览的提案" empty="请选择" value={form.proposal}
      set={v => setForm({ ...form, proposal: v })} options={Object.fromEntries((proposals ?? []).map(p => [p.id, p.label + ' · ' + p.id]))} />
    {form.proposal && <small data-testid="channel-sample-selection">授予的选区要和提案一致 · {selection || '不带选区'}</small>}
    <Field id="channel-sample-text" label="样例数据，可换成自己的合成数据" area value={form.sample}
      set={v => setForm({ ...form, sample: v })} />
    {columnsForm}
    <Field id="channel-sample-by" label="研究者" value={by} set={setBy} />
    <button data-testid="channel-sample-run" disabled={busy || missing || !place.run || !form.proposal || !form.sample.trim() || !by.trim()}
      onClick={() => run(() => write('channels/' + channel.id + '/capability', { study: place.study, base_run: place.run, fields,
        selection, by: by.trim(), proposal: form.proposal, sample: form.sample.trim() }, channel.access?.executor))}>
      {busy ? '正在等通道回答…' : '运行样例'}</button>
    <Problem>{error}</Problem>
  </details>
}

function Pull({ channel, place, after }: { channel: Channel; place: Place; after: () => Promise<unknown> }) {
  const { busy, error, run } = useAction(after)
  const { fields, form, missing } = useFields(place)
  return <details><summary>收取对话里的想法</summary>
    <p>只收成草稿，不会执行其中的指令。</p>
    {form}
    <button data-testid={'channel-ideas-' + channel.id} disabled={busy || missing || !place.run}
      onClick={() => run(() => write('channels/' + channel.id + '/ideas', { study: place.study, base_run: place.run, fields,
        selection: '' }))}>收取</button>
    <Problem>{error}</Problem>
  </details>
}
