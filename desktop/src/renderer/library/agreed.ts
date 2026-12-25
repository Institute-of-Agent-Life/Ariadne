import { api } from '../../api'
import { priced } from '../../desk'
import { alike, shaped, type Database, type Query, type Search } from '../../library'
import type { StudyId, Unread } from '../../research'
import type { Kept } from '../desk/requests'

// What the core has now of the searches of a study, which the page may have read long
// ago. Entries that lack something are left out, and lost says that there are any.
async function reading(study: StudyId) {
  const about = '?study=' + encodeURIComponent(study.id) + '&synthetic=' + study.synthetic
  const [s, d] = await Promise.all([api<{ searches: unknown[]; unread?: Unread[] }>('library/searches' + about), api<{ databases: unknown[] }>('library/databases' + about)])
  if (!Array.isArray(s.searches) || !Array.isArray(d.databases)) throw Error('核心的回复里没有检索或数据库')
  const searches = s.searches.filter(shaped.searches) as Search[]
  return { searches, lost: !!s.unread?.length || searches.length < s.searches.length, price: (id: string) => (d.databases.filter(shaped.databases) as Database[]).find(x => x.id === id)?.price }
}
const readable = (s?: Search): s is Search => !!s && !s.problem && !!s.query.library && !!s.query.discipline && !!s.query.query.trim()
const unread = '这次检索的登记内容现在读不完整，不能核对会送出什么，所以没有送出'

// The search that a researcher goes on with. Nothing of it leaves the machine unless
// all that it asks for can be read.
export async function whole(study: StudyId, job: string): Promise<Search> {
  const s = (await reading(study)).searches.find(x => x.job === job)
  if (!readable(s)) throw Error(unread)
  return s
}

// Whether a request without an answer may be sent again. The same request takes effect
// once, but it may never have arrived, and then it would do now what the researcher
// agreed to earlier. done says that it did arrive, and over that it is void.
export async function stands(k: Kept): Promise<{ done?: boolean; over?: boolean; why: string } | undefined> {
  const study = k.place?.study ?? k.body.study as StudyId | undefined
  if (!study) return
  if (k.path === 'budget/confirm') {
    const { searches, price } = await reading(study), amount = k.body.amount, s = searches.find(x => x.job === k.body.job_id)
    if (!readable(s)) return { why: unread }
    if (s.asks === null) return { done: true, why: '' }
    const now = price(s.query.library), seen = agreedOn(k)
    if (seen && !alike(seen, s.query)) return { over: true, why: '登记的检索和你当时确认的不同，没有送出。请重新看过再确认' }
    if (!priced(now)) return { why: '没有读到这个数据库现在的费用，所以没有送出' }
    if (s.asks !== amount || now !== amount) return { over: true, why: '费用变了：你当时确认的是 ' + amount + '，登记的是 ' + s.asks + '，现在是 ' + now + '。没有送出，请在检索里按现在的费用重新确认' }
  } else if (k.path === 'library/searches') {
    // One that goes on with a search that was registered before needs its record.
    const on = !!k.place?.form.startsWith('again.')
    const now = await reading(study).catch(e => { if (on) throw e })
    const s = now?.searches.find(x => x.request_id === k.id)
    if (s ? !readable(s) || !alike(s.query, k.body as unknown as Query) : on && now?.lost) return { why: unread }
  }
}
// The words of the search that the researcher had in front of them when they agreed.
export function agreedOn(k: Kept): Query | undefined {
  try { return k.draft && JSON.parse(k.draft.text).v.query } catch { return undefined }
}
