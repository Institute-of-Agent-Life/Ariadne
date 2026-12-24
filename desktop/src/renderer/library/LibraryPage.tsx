import { useEffect, useState } from 'react'
import { pending } from '../../library'
import type { Ref, StudyId } from '../../research'
import { Sheet } from '../research/fields'
import type { Research } from '../research/useResearch'
import { Alignments } from './Alignments'
import { tabs, type Tab } from './bits'
import { Claims } from './Claims'
import { Papers } from './Papers'
import { Reader } from './Reader'
import { Reviews } from './Reviews'
import { Searches } from './Searches'
import { useLibrary } from './useLibrary'

const titles: Record<Tab, string> = { papers: '导入和阅读文献', claims: '文献说了什么', reviews: '更正之后要复核的', searches: '检索文献库', alignments: '说法矛盾时，逐项对齐' }
const parts = { papers: Papers, claims: Claims, reviews: Reviews, searches: Searches, alignments: Alignments }

export function LibraryPage({ study, name, research, close }: { study: StudyId; name: string; research: Research; close: () => void }) {
  const { read } = research
  const lib = useLibrary(study, read)
  const [view, setView] = useState<{ tab: Tab; source?: Ref; page?: number }>({ tab: 'papers' })
  // The tree shows the papers too, and hears of the changes on the way back.
  useEffect(() => () => { void read(study) }, [])
  const due = pending(lib.reviews).length
  const Part = parts[view.tab]
  return <Sheet crumb={'文献 / ' + name} title={titles[view.tab]} close={close}
    acts={<nav className="tabs" aria-label="文献的几个部分">{(Object.keys(tabs) as Tab[]).map(tab => <button key={tab} data-testid={'lib-tab-' + tab} aria-current={view.tab === tab ? 'page' : undefined}
      onClick={() => setView({ tab })}>{tabs[tab]}{tab === 'reviews' && !!due && <b className="count">{due}</b>}{tab === 'reviews' && lib.lacks.reviews && <span className="lack"> ?</span>}</button>)}</nav>}>
    <div className="library">{view.source ? <Reader key={view.source.id + view.source.version} lib={lib} at={view.source} page={view.page} go={setView} /> : <Part lib={lib} go={setView} study={study} />}</div>
  </Sheet>
}
