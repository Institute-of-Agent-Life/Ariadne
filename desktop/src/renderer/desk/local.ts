import { differing, type Content } from '../../desk'
import { persist } from '../persist'

// The request that makes a second draft. It is sent again just as it was.
export interface Copy {
  request: string
  body: { draft_id: string; task_id: string; base_version: number; by: string; content: Content }
}
// What is not saved yet lives on this machine, so that a crash loses nothing.
// copy is there while the researcher keeps both sides.
export interface Local { base: number; task: string; content: Content; copy?: Copy }
const place = 'ariadne.draft.'

export function unsaved(id: string): Local | undefined {
  try { return JSON.parse(localStorage.getItem(place + id) ?? '') } catch { return undefined }
}
export const keep = (id: string, local: Local) => persist(place + id, local)
export const forget = (id: string) => localStorage.removeItem(place + id)
// An answer settles the text that was sent, and nothing that was typed since.
export function forgetSent(id: string, sent: Content) {
  const now = unsaved(id)
  if (now && !differing(now.content, sent).length) forget(id)
}
export const unsavedDrafts = () => Object.keys(localStorage).filter(k => k.startsWith(place)).map(k => k.slice(place.length))
