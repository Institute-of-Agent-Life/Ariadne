import { said, studyKey } from '../../api'
import type { StudyId } from '../../research'
import { LibraryPage } from '../library/LibraryPage'
import { Outline } from '../ResearchTree'
import type { Ran } from '../treeGraph'
import { Begin } from './Begin'
import { DirectionPage } from './DirectionPage'
import { Sheet } from './fields'
import type { Page } from './pages'
import { StartForm } from './StartForm'
import type { Research } from './useResearch'

export function ResearchPage({ page, research, runs, turn, begun }: {
  page: Page; research: Research; runs: Ran; turn: (page?: Page) => void; begun: (study: StudyId) => void
}) {
  const close = () => turn(undefined)
  if (page.kind === 'begin') return <Sheet crumb="一句话就能开始，其余都可以以后补" title={page.study ? '写下这个研究的起点' : '新研究'} close={close}>
    <Begin research={research} study={page.study} open={begun} headed /></Sheet>
  if (page.kind === 'library') return <LibraryPage key={studyKey(page.study)} study={page.study} name={research.list?.find(s => studyKey(s.study) === studyKey(page.study))?.text || page.study.id} research={research} close={close} />
  const notes = research.notes[studyKey(page.study)]
  const lost = research.unlisted.find(u => studyKey(u.study) === studyKey(page.study))
  if (!notes?.start) return notes?.state.start === 'failed' || notes?.state.start === 'withheld' || notes?.unread.length || lost ? <div className="blank" role="alert"><h2>这个研究的起点没有读到</h2><p>{notes?.why || lost && said(lost)}</p>
    <button onClick={() => void research.read(lost ? undefined : page.study)}>重新读取</button> <button onClick={close}>回科技树</button></div> : <Outline />
  return page.kind === 'start' ? <StartForm study={page.study} start={notes.start} latest={notes.now.start} research={research} close={close} />
    : <DirectionPage study={page.study} id={page.id} notes={{ ...notes, start: notes.start }} runs={runs} research={research} close={close}
      opened={id => turn({ ...page, id })} />
}
