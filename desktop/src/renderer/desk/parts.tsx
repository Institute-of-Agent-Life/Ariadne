import type { ReactNode } from 'react'
import type { Mark } from '../../desk'

export function Chip({ id, mark, children }: { id?: string; mark: Mark; children: ReactNode }) {
  return <span className="chip" data-mark={mark} data-testid={id}>{children}</span>
}
export function Problem({ children }: { children?: ReactNode }) {
  return children ? <p role="alert" className="warning">{children}</p> : null
}
export function Field({ id, label, value, set, area, ...rest }: {
  id: string; label: string; value: string; set: (v: string) => void; area?: boolean; type?: string; min?: number
  placeholder?: string
}) {
  const props = { ...rest, 'data-testid': id, value, onChange: (e: { target: { value: string } }) => set(e.target.value) }
  return <label>{label}{area ? <textarea {...props} /> : <input {...props} />}</label>
}
export function Choice({ id, label, value, set, options, empty }: {
  id: string; label: string; value: string; set: (v: string) => void; options: Record<string, string>; empty?: string
}) {
  return <label>{label}<select data-testid={id} value={value} onChange={e => set(e.target.value)}>
    {empty !== undefined && <option value="">{empty}</option>}
    {Object.entries(options).map(([key, text]) => <option key={key} value={key}>{text}</option>)}
  </select></label>
}
export const lines = (text: string) => text.split('\n').map(s => s.trim()).filter(Boolean)
