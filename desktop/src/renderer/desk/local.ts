import type { Content } from '../../desk'

// What is not saved yet lives on this machine, so that a crash loses nothing.
// copy is the id of the second draft when the researcher keeps both sides.
export interface Local { base: number; task: string; content: Content; copy?: string }
const place = 'ariadne.draft.'

export function unsaved(id: string): Local | undefined {
  try { return JSON.parse(localStorage.getItem(place + id) ?? '') } catch { return undefined }
}
export const keep = (id: string, local: Local) => localStorage.setItem(place + id, JSON.stringify(local))
export const forget = (id: string) => localStorage.removeItem(place + id)
export const unsavedDrafts = () => Object.keys(localStorage).filter(k => k.startsWith(place)).map(k => k.slice(place.length))
