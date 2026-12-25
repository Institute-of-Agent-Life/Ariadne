import type { ReactNode } from 'react'
import { asked, type Picked, type Question } from '../../research'
import { Field } from '../desk/parts'
import { Icon, type IconName } from '../icons'
import { size } from './words'

export function Act({ icon, main, id, disabled, title, children, onClick }: {
  icon: IconName; main?: boolean; id?: string; disabled?: boolean; title?: string; children: ReactNode; onClick: () => void
}) {
  return <button className={'act' + (main ? ' primary' : '')} data-testid={id} disabled={disabled} title={title} onClick={onClick}><Icon name={icon} />{children}</button>
}

// Where files come in. They are chosen in a dialog of the system.
export function Pick({ icon, id, name, takes, onClick }: { icon: IconName; id: string; name: string; takes: string; onClick: () => void }) {
  return <button className="zone" data-testid={id} onClick={onClick}><Icon name={icon} /><span><b>{name}</b><small>{takes}</small></span></button>
}

// A page that stands in the place of the tree.
export function Sheet({ title, crumb, close, children, acts }: { title: string; crumb: string; close: () => void; children: ReactNode; acts?: ReactNode }) {
  return <div className="sheet">
    <div className="head"><div><small>{crumb}</small><h2>{title}</h2></div>{acts}<Act icon="tree" id="start-back" onClick={close}>回科技树</Act></div>
    {children}
  </div>
}

export type Five = Record<keyof typeof asked, string>
export const blankFive = Object.fromEntries(Object.keys(asked).map(k => [k, ''])) as Five
export const fiveOf = (q: Question | null) => Object.fromEntries(Object.keys(asked).map(k => [k, q?.[k as keyof Five] ?? ''])) as Five
// What was left blank stays unknown. It is not an empty answer.
export const questionOf = (five: Five) => Object.fromEntries(Object.entries(five).map(([k, v]) => [k, v.trim() || null])) as unknown as Question

export function FiveFields({ value, set }: { value: Five; set: (v: Five) => void }) {
  return <div className="pair">{(Object.keys(asked) as (keyof Five)[]).map(k =>
    <Field key={k} id={'start-question-' + k} label={asked[k]} placeholder="待补" value={value[k]} set={v => set({ ...value, [k]: v })} />)}</div>
}

// seen is left out where the first words already say what was seen.
export function SceneFields({ seen, scene, falsifiers, set }: { seen?: string; scene: string; falsifiers: string; set: (v: { seen?: string; scene?: string; falsifiers?: string }) => void }) {
  return <>
    {seen !== undefined && <Field id="start-seen" label="你看到了什么" area placeholder="待补" value={seen} set={v => set({ seen: v })} />}
    <Field id="start-scene" label="在什么场景看到的" placeholder="待补" value={scene} set={v => set({ scene: v })} />
    <Field id="start-falsifiers" label="看到什么，就说明最初的解释不对（一行一条）" area placeholder="待补" value={falsifiers} set={v => set({ falsifiers: v })} />
    <p className="faint">{seen !== undefined && '看到的事、'}场景和至少一条否定条件都有了，才能列竞争解释。</p>
  </>
}

export const naming = (names: string[]) => names.slice(0, 6).join('、') + (names.length > 6 ? ' 等 ' + names.length + ' 个文件' : '')
export function FileList({ files, skipped = [] }: { files: Picked['files']; skipped?: string[] }) {
  if (!files.length && !skipped.length) return null
  return <>
    {!!files.length && <ul className="files" data-testid="start-files">{files.slice(0, 200).map(f =>
      <li key={f.name} title={f.sha256}><Icon name="table" /><b>{f.name}</b><small>{size(f.bytes)}</small></li>)}</ul>}
    {files.length > 200 && <p className="faint">另有 {files.length - 200} 个文件，都会登记。</p>}
    {!!skipped.length && <details className="faint"><summary>没有读 {skipped.length} 项</summary>{skipped.map(s => <p key={s}>{s}</p>)}</details>}
  </>
}
