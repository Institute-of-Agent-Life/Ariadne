import type { Beginning, Sign } from '../../research'
import type { IconName } from '../icons'

export const signs: Record<Sign, string> = { '+': '会增加', '-': '会减少', '0': '没有变化', '?': '说不准' }
export const measurable = { yes: '能测', no: '不能测', pending: '待定' }
export const theory = { distinguishes: '能区分', shared: '预测相同，不能区分', unknown: '还说不准能否区分' }
export const editions: Record<string, string> = { preprint: '预印本', published: '正式发表', correction: '更正', other: '版本未注明' }
export const began: Record<Beginning, string> = { question: '问题', data: '资料', literature: '文献', phenomenon: '现象' }
export const beginIcons: Record<Beginning, IconName> = { question: 'idea', data: 'table', literature: 'book', phenomenon: 'eye' }

export const noRuns = { no: '还没有运行，图上只有起点和你记下的内容。', untold: '核心记着这个研究有运行，运行树里却没有列出来。先不要当作没有运行。',
  unread: '这次没有读到运行树，不知道有没有运行。' }

// Why something may not serve as evidence now.
const reasons: Record<string, string> = {
  not_adopted: '主张还没有采纳', review_open: '还有未完成的复核', revised: '复核认定需要改写', not_kept: '复核时没有保留这一部分',
  quote_mismatch: '引文与原文不符', value_mismatch: '统计量与原文不符', table_unverified: '表格位置还没有核对', passage_affected: '段落受更正或撤稿影响',
  source_retracted: '文献已撤稿', source_corrected: '文献已有更正', no_passage: '没有指明段落', no_support: '没有支持性的段落', run_unavailable: '找不到可用的运行', not_read_again: '这次没有读到，能不能用还没有重新核对'
}
export const reason = (code: string) => reasons[code.split(':')[0]] ?? code

export function size(bytes: number) {
  const units = ['字节', 'KB', 'MB', 'GB']
  let i = 0
  for (; bytes >= 1024 && i < 3; i++) bytes /= 1024
  return (i ? bytes.toFixed(1) : bytes) + ' ' + units[i]
}
