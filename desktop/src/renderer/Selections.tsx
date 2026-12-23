import { Judgments } from './Judgments'
import type { Judgment } from '../branch'
import { useState } from 'react'
import type { Context, Fragment, Selection, Submission } from '../api'
import { runUnavailable, type CardState, type Write } from './selectionState'
import { StopPanel, Trail } from './Evidence'
import { Raw, short } from './words'

const statuses = {
  ok: '路径已核实', text_changed: '原文已变化', source_missing: '来源缺失',
  path_blocked: '路径受阻', run_unverifiable: '运行无法核验', run_missing: '运行不存在'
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

export function useDraft(context: Context | undefined, write: Write | undefined,
  save: (request: Submission) => Promise<void>) {
  const [pieces, setPieces] = useState<Piece[]>([])
  const [note, setNote] = useState('')
  const pending = write?.request
  const saving = write?.phase === 'submitting'
  const [message, setMessage] = useState('')
  const target = context ?? pending?.context
  const mixed = pieces.some(item => item.run !== target?.run)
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
    if (!target || mixed || !pieces.length || saving || !note.trim()) return
    const request = pending ?? {
      context: target, note, request_id: crypto.randomUUID().replaceAll('-', ''),
      items: pieces.map(({ run, record, start, end }) => ({ run, record, start, end }))
    }
    setMessage('')
    try {
      await save(request)
      setPieces([])
      setNote('')
    } catch (error) {
      setMessage((error as Error).message)
    }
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
  return { add, disabled, editor, idle: !pieces.length && !note && !write }
}

export function Card({ card, returned, open, onJudgments }: {
  onJudgments?: (versions: Judgment[]) => void
  card: CardState; returned: boolean; open: (entry: Selection) => void
}) {
  if (card.phase === 'damaged') return <p className="warning">{card.name} · {card.reason}</p>
  const { entry, phase } = card
  const checked = phase === 'verified'
  const unchecked = runUnavailable(entry) || entry.items.some(item => item.verified === false || item.saved_path_up)
  const status = entry.status === 'ok' && !checked ? '路径未核验' : statuses[entry.status]
  return <section data-testid={'selection-card-' + entry.id}>
    <small title={entry.context.run}>{entry.synthetic ? '合成样例' : '真实研究'} · 运行 {short(entry.context.run)}</small>
    <h3>{entry.question}</h3>
    <p className="note">{entry.note}</p>
    <div data-testid={'selection-status-' + entry.id}>
      {phase === 'submitting' && '正在保存… '}
      {phase === 'unconfirmed' && '保存未确认，请重试 '}
      {status}
      {entry.status !== 'ok' && <Raw lines={[entry.status]} />}
    </div>
    {entry.items.map((item, index) => <div key={index}>
      <blockquote>{item.text}</blockquote>
      <small>{item.record} · {item.source ?? '来源未知'} · {item.rule_version} · {item.label_version}</small>
      {unchecked
        ? <><p>保存时路径 · 未核验</p><Trail path={item.saved_path_up ?? item.path_up} /></>
        : (checked || item.state !== 'ok') && <>
          <p>{statuses[item.state]}</p>
          <Trail path={item.path_up} highlight={checked && returned} />
          <StopPanel stop={item.stop} />
        </>}
    </div>)}
    <button data-testid="selection-back" disabled={!checked} onClick={() => checked && open(entry)}>回到系数</button>
    {checked && <Judgments entry={entry} update={onJudgments} />}
  </section>
}
