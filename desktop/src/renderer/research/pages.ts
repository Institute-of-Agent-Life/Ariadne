import type { StudyId } from '../../research'
export type { Research } from './useResearch'

// What stands in the place of the tree for a while.
export type Page = { kind: 'begin'; study?: StudyId } | { kind: 'start'; study: StudyId } | { kind: 'direction'; study: StudyId; id?: string } | { kind: 'library'; study: StudyId }
