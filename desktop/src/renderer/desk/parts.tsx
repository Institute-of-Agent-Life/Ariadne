import type { ReactNode } from 'react'
import { studyKey } from '../../api'
import type { Mark, Place } from '../../desk'

export function Chip({ id, mark, children }: { id?: string; mark: Mark; children: ReactNode }) {
  return <span className="chip" data-mark={mark} data-testid={id}>{children}</span>
}
export function Problem({ children }: { children?: ReactNode }) {
  return children ? <p role="alert" className="warning">{children}</p> : null
}
export function Field({ id, label, value, set, area, ...rest }: {
  id: string; label: string; value: string; set: (v: string) => void; area?: boolean; inputMode?: 'numeric'
  placeholder?: string; disabled?: boolean; autoFocus?: boolean
}) {
  const props = { ...rest, 'data-testid': id, value, onChange: (e: { target: { value: string } }) => set(e.target.value) }
  return <label>{label}{area ? <textarea {...props} /> : <input {...props} />}</label>
}
// A number field would hand over nothing for what it cannot read, and nothing
// means no limit. So this one keeps what was typed.
export const Amount = (props: Parameters<typeof Field>[0]) => <Field {...props} inputMode="numeric" />
export function Choice({ id, label, value, set, options, empty, disabled }: {
  id: string; label: string; value: string; set: (v: string) => void; options: Record<string, string>; empty?: string; disabled?: boolean
}) {
  return <label>{label}<select data-testid={id} value={value} disabled={disabled} onChange={e => set(e.target.value)}>
    {empty !== undefined && <option value="">{empty}</option>}
    {Object.entries(options).map(([key, text]) => <option key={key} value={key}>{text}</option>)}
  </select></label>
}
export const kindOf = (synthetic?: boolean) => synthetic === undefined ? '没有写明真实还是合成' : synthetic ? '合成样例' : '真实研究'
export const placeKey = (place: Place) => studyKey({ id: place.study, synthetic: !!place.synthetic })
// A policy, a budget and a probe belong to one study. This says to which.
export function Study({ place }: { place: Place }) {
  return place.study ? <p>研究 · <b>{place.question && place.question + ' · '}{place.study}</b>{place.synthetic !== undefined && ' · ' + kindOf(place.synthetic)}</p>
    : <p className="warning">先在科技树选一个研究。</p>
}
// A selection belongs to one run. One that is gone stays named until the
// researcher picks again, because no selection would mean something wider.
export const lost = (place: Place, id: string) => !!id && !place.selections.some(s => s.id === id)
export function Picked({ id, empty, place, value, set }: {
  id: string; empty: string; place: Place; value: string; set: (v: string) => void
}) {
  const gone = lost(place, value)
  return <>
    <Choice id={id} label="选区" empty={empty} value={value} set={set} options={{
      ...Object.fromEntries(place.selections.map(s => [s.id, s.note + ' · ' + s.id])), ...gone && { [value]: '不在当前运行里 · ' + value } }} />
    {gone && <p className="warning">原来选的选区不属于当前运行，请重新选。</p>}
  </>
}
export const lines = (text: string) => text.split('\n').map(s => s.trim()).filter(Boolean)
