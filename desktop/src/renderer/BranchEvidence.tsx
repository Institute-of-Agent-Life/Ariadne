import type { Adoption, Preview, Summary } from '../branch'
import { changeText, scopeName } from './ProposalForm'
import { fields, Raw, short, Word, word } from './words'

const codes = (row: Record<string, string>) => Object.entries(row).map(([k,v]) => k + ' ' + v).join(' · ')

export function PreviewPanel({ preview: v }: { preview: Preview }) {
  return <article data-testid="preview-panel">
    <h3>预览 v{v.version} · <Word of={v.status} /></h3>
    {v.gap && <p className="warning">缺依据 · {v.gap}（退出码 {v.exit_code}）</p>}
    {v.status === 'failed' && <p className="warning">无法授权 · {v.error || '预览失败'}（退出码 {v.exit_code}）</p>}
    {!v.in_scope && v.status !== 'failed' && <p className="warning">范围外变动，无法授权 · {v.outside?.join('、')}</p>}
    {v.status === 'succeeded' && <>
      <div data-testid="preview-records">
        <h3>记录变化</h3>
        <p>进入 {v.counts.entered} · 退出 {v.counts.left} · 权重 {v.counts.reweighted} · 标签 {v.counts.relabeled}</p>
        {v.records.map(r => <details key={r.key}>
          <summary>{r.key} · <Word of={r.change} /></summary>
          <p>原 · {fields(r.old)}</p><p>新 · {fields(r.new)}</p>
          <small>原 {codes(r.old)}，新 {codes(r.new)}</small>
        </details>)}
      </div>
      <div data-testid="preview-units">
        <h3>单位变化 · 未改变 {v.unchanged_count}</h3>
        {v.units.map(u => <div key={u.unit}><b>{u.unit}</b><p>原 · {fields(u.old)}</p><p>新 · {fields(u.new)}</p></div>)}
        <p>入样新增 · {v.sample.added?.join('、') || '无'}</p>
        <p>入样移除 · {v.sample.removed?.join('、') || '无'}</p>
      </div>
      <div data-testid="preview-downstream">
        <h3>下游节点与目标项</h3>
        {v.downstream.map(d => <p key={d.id}>{d.id} · {d.status}</p>)}
      </div>
      <h3>近例</h3>
      {v.near_misses.map(m => <p key={m.key}>{m.key} · {m.reason}</p>)}
    </>}
    <Raw lines={['v' + v.version + ' · ' + v.status, v.proposal + ' · ' + v.content_sha256]} />
  </article>
}

export function SweepSummary({ data: s }: { data: Summary }) {
  return <article data-testid="sweep-summary">
    <h3>完成 {s.rows.length} / {s.expected.length} · <Word of={s.status} /></h3>
    <small>摘要 v{s.version}</small>
    <p>产品月表改变 {s.rows.filter(r => r.changed).length} 支 · 变号 {s.rows.filter(r => r.reversed).length} 支</p>
    {([['成功',s.rows], ['失败或中断',s.failed], ['未运行',s.unrun]] as const).map(([label, rows]) =>
      <details key={label}><summary>{label} · {rows.length}</summary>
        {rows.map(r => <div className="group" key={r.key}>
          <b>{r.key} · <Word of={r.status} /></b>
          {r.estimate && <p>系数 {r.estimate} · 标准误 {r.se} · {r.changed ? '表改变' : '表未变'} · {r.reversed ? '变号' : '未变号'}</p>}
          {r.gap && <p>{r.gap}</p>}
          <small>{r.proposal} · {r.content_sha256} · {r.status}</small>
          {r.run && <><small>{r.run} · {r.run_sha256}</small>
            {Object.entries(r.eligibility).map(([key, check]) => <small key={key}>
              {word(key)} · {check.ok ? '通过' : check.reason || '未通过'} </small>)}</>}
        </div>)}
      </details>)}
    <Raw lines={['完成 ' + s.rows.length + ' / ' + s.expected.length + ' · ' + s.status, s.summary_sha256]} />
  </article>
}

export function AdoptionChecks({ value: a }: { value: Adoption }) {
  return <article>
    <h3><Word of={a.status} /> · 范围 {scopeName(a.scope)}</h3>
    <p>{a.by} · {a.at}</p>
    <small title={a.run}>运行 {short(a.run)}</small>
    <blockquote>{a.reason}</blockquote>
    {a.changes.map(c => <p key={c.lever}>{changeText(c)}</p>)}
    <p>优先顺序 · <Word of={a.priority} /></p><p>重新核对 · <Word of={a.recheck} /></p>
    <p>全局规则未变 · <Word of={a.global} /></p><p>范围外未放开 · <Word of={a.outside} /></p><p>新批次未放开 · {a.batch === 'not_applicable' ? '不适用（未声明新批次）' : <Word of={a.batch} />}</p>
    {a.status === 'undetermined' && <p className="warning">未定，等待裁决 · {a.conflicts.join('、')}</p>}
    <Raw lines={[a.status + ' · ' + a.scope, a.proposal + ' · ' + a.run + ' · ' + a.run_sha256, ...a.changes.map(c => changeText(c, c.lever)),
      '全局规则未变 · ' + a.global, '范围外未放开 · ' + a.outside, '新批次未放开 · ' + a.batch, '基准清单 · ' + a.manifest_sha256]} />
  </article>
}
