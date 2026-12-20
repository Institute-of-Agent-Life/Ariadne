import { useState } from 'react'
import { api, type Selection } from '../api'
import { questions, type Judgment, type Question } from '../branch'
import { useBranchWrites } from './branchRequests'

const keys = Object.keys(questions) as Question[]
const answers = { yes: '是', no: '否', undetermined: '未定' }

function Version({ value: v }: { value: Judgment }) {
  return <details open data-testid={'judgment-v' + v.version}>
    <summary>判断 v{v.version} {v.supersedes && '· 接续 v' + v.supersedes} · {v.at}</summary>
    {keys.map(k => <p key={k}>{questions[k]} · {answers[v.answers[k].value]} · {v.answers[k].basis}</p>)}
    <p>待补独立证据 · {v.missing_evidence?.join('、') || '未列出'}</p>
    {([['一致字段', v.matching_fields], ['冲突字段', v.conflicting_fields]] as const).map(([title, fields]) =>
      <details key={title}><summary>{title}</summary>
        {Object.entries(fields).map(([field, values]) => <p key={field}>{field} · {Object.entries(values)
          .map(([record, value]) => record + ' ' + value).join('、')}</p>)}
      </details>)}
  </details>
}

export function Judgments({ entry, update }: { entry: Selection; update?: (versions: Judgment[]) => void }) {
  const { post } = useBranchWrites()
  const [versions, setVersions] = useState<Judgment[]>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [draft, setDraft] = useState<Record<string, { value?: string; basis?: string }>>({})
  const [missing, setMissing] = useState('')
  const possible = new Set(entry.items.map(i => i.record)).size >= 2 && entry.items.every(i => i.run === entry.context.run)
  const latest = versions?.at(-1)
  async function submit() {
    setBusy(true)
    setError('')
    try {
      const list = versions ? [...versions, await post<Judgment>('judgments', {
        selection: entry.id, answers: draft, fields: latest?.fields ?? [],
        missing_evidence: missing.split('\n').filter(s => s.trim()), supersedes: latest?.version ?? 0
      })] : (await api<{ judgments: Judgment[] }>('judgments?selection=' + encodeURIComponent(entry.id))).judgments
      if (list.some(v => v.selection !== entry.id)) throw Error('判断与选区不符')
      setVersions(list)
      update?.(list)
      setDraft(list.at(-1)?.answers ?? {})
      setMissing(list.at(-1)?.missing_evidence?.join('\n') ?? '')
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return <div className="derive">
    {!versions && <button data-testid={'judge-' + entry.id} disabled={busy || !possible} onClick={submit}>判断身份</button>}
    {!possible && <small>需要同一运行中的至少两条不同记录</small>}
    {error && <p role="alert" className="warning">{error}</p>}
    {versions?.map(v => <Version key={v.version} value={v} />)}
    {versions && <fieldset data-testid="judgment-form" disabled={busy}>
      <legend>{latest ? '补证重开' : '判断身份'}</legend>
      {keys.map(k => <div key={k}>
        <label>{questions[k]}
          <select data-testid={'judgment-' + k} value={draft[k]?.value ?? ''} onChange={e =>
            setDraft({ ...draft, [k]: { ...draft[k], value: e.target.value } })}>
            <option value="">请选择</option>
            {Object.entries(answers).map(([key, text]) => <option key={key} value={key}>{text}</option>)}
          </select>
        </label>
        <input data-testid={'basis-' + k} aria-label={questions[k] + '的依据'} placeholder="判断依据"
          value={draft[k]?.basis ?? ''} onChange={e => setDraft({ ...draft, [k]: { ...draft[k], basis: e.target.value } })} />
      </div>)}
      <label>待补独立证据（每行一项）<textarea data-testid="missing-evidence" value={missing}
        onChange={e => setMissing(e.target.value)} /></label>
      <button data-testid="judgment-save" disabled={!possible || keys.some(k => !draft[k]?.value || !draft[k].basis?.trim())}
        onClick={submit}>保存判断版本</button>
    </fieldset>}
  </div>
}
