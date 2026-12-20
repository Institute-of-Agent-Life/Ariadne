import { useState } from 'react'
import { api, type Context, type Fragment, type Selection, type Submission } from '../api'
import { StopPanel, Trail } from './Evidence'

const statuses = {
  ok: '路径已核实', text_changed: '原文已变化', source_missing: '来源缺失',
  path_blocked: '路径受阻', run_unverifiable: '运行无法核验', run_missing: '运行不存在'
}
export function canReturn(entry: Selection) {
  return entry.status === 'ok' && entry.items.length > 0 && entry.items.every(item =>
    item.state === 'ok' && !item.stop && item.verified !== false && item.path_up?.at(-1)?.level === 'coefficient')
}

function selectedRange(node: HTMLElement) {
  const selection = window.getSelection()
  if (!selection || selection.isCollapsed || selection.rangeCount !== 1) return
  const range = selection.getRangeAt(0)
  if (!node.contains(range.commonAncestorContainer)) return
  const prefix = range.cloneRange()
  prefix.selectNodeContents(node)
  prefix.setEnd(range.startContainer, range.startOffset)
  const start = Array.from(prefix.toString()).length
  const text = range.toString()
  const end = start + Array.from(text).length
  if (Array.from(node.textContent ?? '').slice(start, end).join('') === text) return { start, end, text }
}

type Piece = Fragment & { text: string }

export function useDraft(context: Context | undefined, saved: (entry: Selection) => void) {
  const [pieces, setPieces] = useState<Piece[]>([])
  const [note, setNote] = useState('')
  const [pending, setPending] = useState<Submission>()
  const [saving, setSaving] = useState(false)
  const [message, setMessage] = useState('')
  const mixed = pieces.some(item => item.run !== context?.run)
  const locked = saving || !!pending
  const disabled = locked || mixed || pieces.length >= 20

  function add(node: HTMLElement, key: string) {
    if (!context || disabled) return
    const range = selectedRange(node)
    if (!range) {
      setMessage('请先在本条评论原文中选择文字')
      return
    }
    setMessage('')
    setPieces([...pieces, { ...range, run: context.run, record: key }])
  }

  async function submit() {
    if (!context || mixed || !pieces.length || saving || !note.trim()) return
    const request = pending ?? {
      context, note, request_id: crypto.randomUUID().replaceAll('-', ''),
      items: pieces.map(({ run, record, start, end }) => ({ run, record, start, end }))
    }
    setSaving(true)
    setMessage('')
    try {
      const entry = await api<Selection>('selections', request)
      saved(entry)
      setPieces([])
      setNote('')
      setPending(undefined)
    } catch (error) {
      const problem = error as Error & { code?: string }
      if (!problem.code || problem.code === 'internal') setPending(request)
      else setPending(undefined)
      setMessage(problem.message)
    } finally { setSaving(false) }
  }

  const editor = <section>
    <h2>选区 <small>{pieces.length} / 20</small></h2>
    {pieces.map((piece, i) => <div key={i}>
      <small>{piece.run} · {piece.record} [{piece.start}, {piece.end})</small>
      <blockquote>{piece.text}</blockquote>
      <button disabled={locked} onClick={() => setPieces(pieces.filter((_, j) => j !== i))}>移除</button>
    </div>)}
    {mixed && <p className="warning">选区属于运行 {pieces[0].run}，请切回该运行或移除片段。</p>}
    {message && <p role="alert" className="warning">{message}</p>}
    <label>研究者原话
      <textarea data-testid="selection-note" value={note} disabled={locked}
        onChange={event => setNote(event.target.value)} placeholder="写下你注意到的问题" />
    </label>
    <button className="primary" data-testid="selection-save" onClick={submit}
      disabled={!pieces.length || mixed || !note.trim() || saving}>
      {saving ? '正在保存…' : pending ? '未确认，重试保存' : '保存选区'}
    </button>
  </section>
  return { add, disabled, editor }
}

export function Card({ entry, returned, open }: {
  entry: Selection; returned: boolean; open: () => void
}) {
  return <section data-testid={'selection-card-' + entry.id}>
    <small>{entry.synthetic ? '合成样例' : '真实研究'} · {entry.context.run}</small>
    <h3>{entry.question}</h3>
    <p className="note">{entry.note}</p>
    <p data-testid={'selection-status-' + entry.id}>{statuses[entry.status]} ({entry.status})</p>
    {entry.items.map((item, index) => <div key={index}>
      <blockquote>{item.text}</blockquote>
      <small>{item.record} · {item.source ?? '来源未知'} · {item.rule_version} · {item.label_version}</small>
      {item.state && <p>{statuses[item.state]}</p>}
      {item.verified === false || item.saved_path_up
        ? <><p>保存时路径 · 未核验</p><Trail path={item.saved_path_up} /></>
        : <Trail path={item.path_up} highlight={returned} />}
      <StopPanel stop={item.stop} />
    </div>)}
    <button data-testid="selection-back" disabled={!canReturn(entry)} onClick={open}>回到系数</button>
  </section>
}
