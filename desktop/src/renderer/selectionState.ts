import { useReducer, useRef } from 'react'
import { api, problems, type Archive, type Selection, type Submission, type Tree } from '../api'

export type Write = { phase: 'submitting' | 'unconfirmed'; request: Submission }
type ReadCard =
  | { phase: 'verified' | 'unverified'; entry: Selection }
  | { phase: 'damaged'; name: string; reason: string }
export type CardState = ReadCard | (Write & { entry: Selection })

// The server supplies the selection ID only on publication. Until then the
// single draft is identified by the same (run, request_id) on every retry.
function matches(entry: Selection, request: Submission) {
  return entry.context.run === request.context.run && entry.request_id === request.request_id
}

export function runUnavailable(entry: Selection) {
  return entry.status === 'run_missing' || entry.status === 'run_unverifiable'
}

export function runFailure(error: Error & { code?: string }) {
  return error.code === 'ineligible' || error.code === 'not_found' ||
    (error.code === 'bad_request' && error.message === '选区的运行不合格或研究、分支不匹配')
}

export function verified(entry: Selection) {
  return entry.status === 'ok' && entry.items.length > 0 && entry.items.every(item =>
    item.state === 'ok' && !item.stop && item.verified !== false && !item.saved_path_up &&
    item.path_up?.at(-1)?.level === 'coefficient')
}

interface State {
  tree?: Tree
  cards: Map<string, ReadCard>
  write?: Write
}
type Action =
  | { type: 'tree'; tree: Tree }
  | { type: 'list'; archive: Archive; keep: Set<string> }
  | { type: 'read'; entry: Selection }
  | { type: 'invalidate'; run: string }
  | { type: 'submit' | 'unconfirmed'; request: Submission }
  | { type: 'finish'; request: Submission }

function reduce(state: State, action: Action): State {
  const write = state.write
  switch (action.type) {
    case 'tree':
      return { ...state, tree: action.tree }
    case 'submit':
    case 'unconfirmed':
      return { ...state, write: { phase: action.type === 'submit' ? 'submitting' : 'unconfirmed', request: action.request } }
    case 'finish': {
      // A POST acknowledges the write only. Even an earlier successful list
      // read must not enable this card before a post-confirmation read.
      const cards = new Map(state.cards)
      for (const [id, card] of cards) {
        if (card.phase === 'verified' && matches(card.entry, action.request)) {
          cards.set(id, { phase: 'unverified', entry: card.entry })
        }
      }
      return { ...state, cards, write: undefined }
    }
    case 'invalidate': {
      const cards = new Map(state.cards)
      for (const [id, card] of cards) {
        if (card.phase === 'verified' && card.entry.context.run === action.run) {
          cards.set(id, { phase: 'unverified', entry: card.entry })
        }
      }
      return { ...state, cards }
    }
    case 'list': {
      const cards = new Map<string, ReadCard>()
      for (const entry of action.archive.selections ?? []) {
        cards.set(entry.id, { phase: verified(entry) ? 'verified' : 'unverified', entry })
      }
      for (const item of action.archive.damaged ?? []) cards.set(item.name, { phase: 'damaged', ...item })
      for (const id of action.keep) {
        const newer = state.cards.get(id)
        if (newer) cards.set(id, newer)
        else cards.delete(id)
      }
      return { ...state, cards }
    }
    case 'read': {
      const cards = new Map(state.cards)
      const entry = action.entry
      cards.set(entry.id, { phase: verified(entry) ? 'verified' : 'unverified', entry })
      return { ...state, cards }
    }
  }
}

export function useSelectionState() {
  const [state, dispatch] = useReducer(reduce, { cards: new Map() })
  const { tree, write } = state
  const eligible = new Set(tree?.studies?.flatMap(s => s.branches).flatMap(b => b.runs)
    .filter(run => !problems(run.eligibility).length).map(run => run.run_id))

  // Order individual reads and whole lists by request start, independently
  // of navigation. A delayed list must not overwrite a newer single read.
  const clock = useRef(0)
  const listVersion = useRef(0)
  const reads = useRef(new Map<string, number>())

  async function refresh(run?: string) {
    if (run) dispatch({ type: 'invalidate', run })
    const version = listVersion.current = ++clock.current
    const data = await api<Tree>('tree')
    if (version !== listVersion.current) return
    dispatch({ type: 'tree', tree: data })
    const archive = await api<Archive>('selections')
    if (version !== listVersion.current) return
    const keep = new Set<string>()
    for (const [id, stamp] of reads.current) {
      if (stamp > version) keep.add(id)
      else reads.current.delete(id)
    }
    dispatch({ type: 'list', archive, keep })
  }

  async function read(id: string) {
    const version = ++clock.current
    reads.current.set(id, version)
    const entry = await api<Selection>('selections/' + encodeURIComponent(id))
    if (version < listVersion.current || reads.current.get(id) !== version) return
    dispatch({ type: 'read', entry })
    return entry
  }

  const cards = new Map<string, CardState>()
  for (const [id, card] of state.cards) {
    if (card.phase === 'damaged') cards.set(id, card)
    else if (write && matches(card.entry, write.request)) cards.set(id, { ...write, entry: card.entry })
    else if (!eligible.has(card.entry.context.run)) cards.set(id, { phase: 'unverified', entry: card.entry })
    else cards.set(id, card)
  }
  return { tree, eligible, cards, write, dispatch, refresh, read }
}
