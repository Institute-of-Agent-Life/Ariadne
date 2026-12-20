import { useRef } from 'react'
import { api, unwrap } from '../api'
import type { Authorization, Intent } from '../branch'

// Retry only on another explicit action. An uncertain write keeps its ID for
// exactly that body; changing the scope or note is a different request.
export function useBranchWrites() {
  const pending = useRef(new Map<string, string>())
  async function send<T>(path: string, fields: object, execute: (id: string) => Promise<T>) {
    const key = JSON.stringify([path, fields])
    const id = pending.current.get(key) ?? crypto.randomUUID().replaceAll('-', '')
    pending.current.set(key, id)
    try {
      const result = await execute(id)
      pending.current.delete(key)
      return result
    } catch (error) {
      const code = (error as { code?: string }).code
      if (code && code !== 'internal') pending.current.delete(key)
      throw error
    }
  }
  function post<T>(path: string, fields: object = {}) {
    return send(path, fields, id => api<T>(path, { ...fields, request_id: id }))
  }
  function confirmIntent(intent: Intent) {
    return send('AUTHORIZE', intent, async id =>
      unwrap<Authorization>(await window.ariadne.request('AUTHORIZE', id, intent)))
  }
  return { post, confirmIntent }
}
