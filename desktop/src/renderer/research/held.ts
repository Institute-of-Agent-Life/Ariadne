import { useSyncExternalStore } from 'react'

// What outlives the page that shows it and ends with the window, such as the
// handles of chosen files.
export const held = new Map<string, unknown>()
const watchers = new Set<() => void>()
const watch = (changed: () => void) => { watchers.add(changed); return () => { watchers.delete(changed) } }
export const heldAs = <T,>(name: string) => held.get(name) as T | undefined
export function hold(name: string, value: unknown) {
  held.set(name, value)
  for (const changed of watchers) changed()
}
export function useHeld<T>(name: string, nothing: T) {
  const value = useSyncExternalStore(watch, () => held.has(name) ? held.get(name) as T : nothing)
  return [value, (next: T) => hold(name, next)] as const
}
