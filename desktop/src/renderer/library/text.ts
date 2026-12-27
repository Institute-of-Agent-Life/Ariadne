import type { Cell, Paragraph, Quoted, Span } from '../../library'

// The core counts code points, and a string here counts something shorter.
export const length = (text: string) => [...text].length
export const slice = (text: string, [from, to]: Span) => [...text].slice(from, to).join('')

// Every place where a quote stands in a text.
export function places(text: string, quote: string): Span[] {
  const out: Span[] = []
  if (!quote) return out
  for (let at = text.indexOf(quote); at >= 0; at = text.indexOf(quote, at + 1)) {
    const from = length(text.slice(0, at))
    out.push([from, from + length(quote)])
  }
  return out
}

// What is selected inside one element, without blanks at its ends.
export function selected(element: Element): { quote: string; span: Span } | undefined {
  const s = getSelection()
  if (!s?.rangeCount || s.isCollapsed) return
  const range = s.getRangeAt(0)
  if (!element.contains(range.startContainer) || !element.contains(range.endContainer)) return
  const before = document.createRange()
  before.selectNodeContents(element)
  before.setEnd(range.startContainer, range.startOffset)
  const text = range.toString(), quote = text.trim()
  if (!quote) return
  const from = length(before.toString()) + length(text.slice(0, text.indexOf(quote)))
  return { quote, span: [from, from + length(quote)] }
}

// pieces cuts a text where the marked parts begin and end.
export function pieces(text: string, marks: { span: Span; id: string }[]) {
  const all = length(text)
  const cuts = [...new Set([0, all, ...marks.flatMap(m => m.span)])].filter(n => n >= 0 && n <= all).sort((a, b) => a - b)
  return cuts.slice(1).map((to, i) => ({ text: slice(text, [cuts[i], to]), ids: marks.filter(m => m.span[0] <= cuts[i] && to <= m.span[1]).map(m => m.id) }))
}

// The tables of a page, row by row.
export function tables(cells: Cell[]) {
  const out = new Map<number, Map<number, Cell[]>>()
  for (const c of cells) {
    const rows = out.get(c.table) ?? new Map<number, Cell[]>()
    out.set(c.table, rows.set(c.row, [...rows.get(c.row) ?? [], c]))
  }
  return [...out].map(([table, rows]) => ({ table, rows: [...rows.values()] }))
}

// Where a passage stands, in words.
export function place({ content: { loc, corrected } }: Quoted) {
  if (corrected) return '第 ' + loc.page + ' 页 · 照原页图抄录'
  if (loc.table) return '第 ' + loc.page + ' 页 · 表 ' + loc.table.table + '「' + loc.table.row_header + ' × ' + loc.table.col_header + '」'
  return '第 ' + loc.page + ' 页' + (loc.paragraph ? ' · 第 ' + loc.paragraph + ' 段' : '')
}
export const lineOf = (p: Paragraph, at: number) => (p.lines ?? []).find(([a, b]) => a <= at && at < b)
