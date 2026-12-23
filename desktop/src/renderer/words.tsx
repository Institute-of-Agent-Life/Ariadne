import type { Result } from '../branch'

// The core and the study files speak in codes. The researcher reads words, and
// the code stays in a title or in Raw.
const words: Record<string, string> = {
  succeeded: '成功', failed: '失败', interrupted: '中断', not_run: '未运行', gap: '缺依据', run_failed: '运行失败',
  refused: '没有启动', missing_program: '找不到程序', hash_mismatch: '文件与登记的不符', source_unreadable: '来源文件读不到',
  invalid_manifest: '清单不合规', path_conflict: '路径冲突', preview_mismatch: '与预览不一致', complete: '完整', partial: '未完成', pass: '通过', adopted: '已采纳',
  '不變': '不变', valid: '有效', reversed: '变号', imprecise: '精度不足', ineligible: '不能比较',
  same_value: '没有变化', changed: '有变化', blocked: '路径受阻', not_rerun: '没有重算', not_applicable: '不适用',
  entered: '进入', left: '退出', reweighted: '权重改变', relabeled: '标签改变',
  determined: '已定', undetermined: '未定', kept: '按规则计入', duplicate_text: '同文只计首条',
  repeated_text_excluded: '同文重复，整组不计', exception_restore: '例外恢复',
  missing_level: '该步没有来源映射', missing_column: '缺少列', unresolved_key: '找不到同键记录', conflict: '互相冲突',
  record: '原始记录', membership: '清洗成员', unit: '单位', sample: '入样', coefficient: '系数', label: '标签',
  archive: '封存', run: '运行', extract: '提取', lineage: '来源声明',
  dedupe: '去重', restore: '恢复组', restore_record: '恢复记录', exclude_product: '剔除产品', definition: '定义',
  numerator: '分子', denominator: '分母', value: '比例', weight: '权重', reason_code: '原因', label_state: '标签',
  in_numerator: '计入分子', in_sample: '入样'
}
export const word = (code: string) => words[code] ?? code
export const outcome = (r: Result) => [word(r.status), r.gap, r.refusal?.split(' ').map(word).join(' ')].filter(Boolean).join(' · ')
export const short = (id: string) => id.slice(-10)

export function Word({ of }: { of: string }) {
  return <span title={of}>{word(of)}</span>
}

export function Raw({ lines }: { lines: string[] }) {
  return <details className="raw"><summary>编号与代码</summary>{lines.map((line, i) => <p key={i}>{line}</p>)}</details>
}

const yes = (value: string) => value === '1' || value === 'true'
const flags = ['in_numerator', 'in_sample']
export function fields(row: Record<string, string>) {
  return Object.entries(row).map(([key, value]) => key === 'kept' ? yes(value) ? '保留' : '排除'
    : word(key) + ' ' + (flags.includes(key) ? yes(value) ? '是' : '否' : word(value))).join(' · ')
}

// A step of a trace packs several fields into one text.
export function traced(node: string, value: string) {
  const [first, second, third] = value.split(' ')
  if (!value) return '—'
  if (node === 'label') return word(first) + (yes(second) ? '，计入分子' : '，不计入分子')
  if (node === 'membership') return (yes(first) ? '保留' : '排除') + (second === 'kept' ? '' : '（' + word(second) + '）') + '，权重 ' + third
  return node === 'sample' ? yes(value) ? '入样' : '未入样' : value
}
