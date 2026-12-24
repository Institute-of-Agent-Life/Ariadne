import type { Span } from '../../library'
import { length } from './text'

const numeral = String.raw`[-−－+＋]?(?:\d{1,3}(?:,\d{3})+(?:\.\d+)?|\d+(?:\.\d+)?|\.\d+)[%％]?`
const spanAt = (text: string, at: number, size: number): Span => [length(text.slice(0, at)), length(text.slice(0, at + size))]

// The numbers in a quote, as they are printed. The core decides whether each is one.
export const numbers = (quote: string) => [...quote.matchAll(RegExp('(?<![\\w.,])' + numeral + '(?![\\w])', 'g'))]
  .map(m => ({ value: m[0], span: spanAt(quote, m.index, m[0].length) }))
export const intervals = (quote: string) => [...quote.matchAll(RegExp('[\\[(（]\\s*(' + numeral + ')\\s*[,，]\\s*(' + numeral + ')\\s*[\\])）]', 'g'))]
  .map(m => ({ pair: [m[1], m[2]] as [string, string], span: spanAt(quote, m.index, m[0].length) }))
