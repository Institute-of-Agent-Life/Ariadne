import { createHash } from 'node:crypto'
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

export type Path = 'direct' | 'assist' | 'yuki' | 't11-real'
export interface Verdict { status: 'pending' | 'pass' | 'fail'; evidence?: string[]; missing?: string[] }
export interface Entry { schema: string; path: Path; synthetic: Verdict; real: Verdict }
export interface Plan { [title: string]: { paths: Path[]; steps: string[] } }

// Every scene that a path needs, by the title of its test, with the steps that
// the scene has to do. A path passes only when all of its scenes did them all.
const scenes: Plan = {
  'V337 让一个模型动手：看过外发内容才开始，授权后才运行，重开窗口接回原任务': { paths: ['direct'],
    steps: ['先看外发内容', '未授权不运行', '授权后真实运行', '原版、支线与全样本提案并排', '独立核对', '植入的错误都被指出', '重开后接回'] },
  'V338-1 接管后旧回合只留在旧任务，交还后另一个模型从交接内容接着做': { paths: ['t11-real'],
    steps: ['暂停后不开新回合', '接管', '旧回合迟到只留在旧任务', '改本组例外', '只采纳本组', '独立核对', '重启核心后由模型乙续接'] },
  'V338-2 一个留在后台，一个停止，另开一个：离开再回来，谁也没有多发一次': { paths: ['t11-real'],
    steps: ['甲获准后台运行', '停止乙', '关窗期间甲继续', '乙未回时丙已开始', '乙的回执迟到，只归乙', '丙没有被乙改动', '重发启动请求不重复', '甲的输出独立核对'] },
  'V338-3 派发后核心突然退出：有回执的接回，查不到结果的标明待核实': { paths: ['t11-real'],
    steps: ['派发后收据前中断', '能找回的接回且不重跑', '接回的输出独立核对', '无法确认的待核实且不重发'] },
  'V338-4 关窗时还有不能暂停的工作：暂停不可选，由研究者决定去留': { paths: ['t11-real'],
    steps: ['关窗出现选择框', '暂停不可选并说明原因', '按选择停止后离开'] },
  'V338-5 两个本机运行还没结束就关窗：暂停一个，停止另一个，重开后只有暂停的那个继续': { paths: ['t11-real'],
    steps: ['逐项列出', '停止只影响选中的那个', '重开后仍是暂停', '继续后完成且不重跑', '独立核对'] },
  'V339-1 编程助手只交代码：看过改动，研究者授权后才在本机重跑': { paths: ['assist'],
    steps: ['接入分项显示', '异常退出不算完成', '只交代码不算运行', '缺统计环境不算运行', '授权后重跑', '独立核对', '撤回试跑许可'] },
  'V339-2 只握手的编程助手：没有交出改动，不算接通，也没有结果': { paths: ['assist'],
    steps: ['握手和登录有证据', '正式任务被拒绝', '没交改动不通过样例', '没有新运行'] },
  'V340 Yuki 接下请求后断线：恢复后读回同一请求，不重发，也不改走别的通道': { paths: ['yuki'],
    steps: ['接下后断线', '不改走别的通道', '两个工作都读回', '只派发一次', '未知费用待核实'] },
  'V340-2 对不上的回执由研究者核实：对方仍有工作时不能放弃，实际费用只结算一次': { paths: ['yuki'],
    steps: ['回执对不上即待核实', '仍有工作时拒绝放弃', '确实查无才放弃', '原请求重送得到同一答复', '费用只结算一次', '没有重发'] },
  'V341 只准外发汇总：三种入口都看不到原句，撤权后不再派发，本机工作照常': { paths: ['direct', 'assist', 'yuki'],
    steps: ['三种入口都收到任务', '点名记录的目标被拦下', '撤权后不派发', '本机工作继续', '独立核对'] },
  'V342 从 Yuki 对话回到原分支；断开后，树、旧版和手动运行都还在': { paths: ['yuki'],
    steps: ['重复提交只有一份草稿', '待决查询只在本机显示', '回到原分支', '断开后查树和旧版', '断开后手动运行', '独立核对', '没有向 Yuki 发送消息'] }
}

// The last step of every scene. Only the end of a scene does it.
export const lastLook = '外发内容最后核对无原句'
export const plan: Plan = Object.fromEntries(Object.entries(scenes).map(([title, s]) => [title, { ...s, steps: [...s.steps, lastLook] }]))

// What a check with the real channel still needs.
const lacks: { [path in Path]: string[] } = {
  direct: ['真实服务商的凭据与额度', '真实研究的原始评论'], assist: ['真实编程助手的登录与额度'],
  yuki: ['真实 Yuki 入口与设备', 'Yuki 内显示待决事项的只读插件'], 't11-real': ['真实研究的原始评论', '两个真实模型的凭据']
}
export const paths = Object.keys(lacks) as Path[]

interface Scene { done: string[]; evidence: string[]; passed: boolean }
const short = (title: string) => title.split(' ')[0]

// Acceptance keeps what the scenes of one run of the suite proved, in a folder
// that outlives a worker. A scene counts as failed from its first moment.
export class Acceptance {
  private checks = 0
  constructor(readonly dir: string, readonly title: string, readonly scenes = plan) {
    if (!scenes[title]) throw Error('验收计划里没有这个场景 · ' + title)
    this.put({ done: [], evidence: [], passed: false })
  }
  get paths() { return this.scenes[this.title].paths }

  did(step: string) {
    if (!this.scenes[this.title].steps.includes(step)) throw Error('验收计划里没有这一步 · ' + step)
    this.change(s => { s.done = [...new Set([...s.done, step])] })
  }
  note(evidence: string) { this.change(s => { s.evidence.push(evidence) }) }
  // files reserves names for one more check, so that none overwrites another.
  files(...kinds: string[]) {
    mkdirSync(join(this.dir, 'checks'), { recursive: true })
    const n = ++this.checks
    return kinds.map(kind => 'checks/' + short(this.title) + '-' + n + '-' + kind)
  }
  keep(what: string, files: string[]) {
    this.note(what + ' · ' + files.map(f => f + ' sha256 ' +
      createHash('sha256').update(readFileSync(join(this.dir, f))).digest('hex')).join(' · '))
  }
  pass() {
    const open = this.open(this.title)
    if (open.length) throw Error('场景还有没做的步骤 · ' + open.join('、'))
    this.change(s => { s.passed = true })
  }
  fail() { this.change(s => { s.passed = false }) }

  synthetic(path: Path): Verdict {
    const all = this.read()
    const titles = Object.keys(this.scenes).filter(t => this.scenes[t].paths.includes(path))
    const missing = titles.filter(t => !all[t]?.passed)
      .map(t => t + ' · ' + (this.open(t).length ? '没有完成 ' + this.open(t).join('、') : '最后没有通过'))
    return { status: missing.length ? 'fail' : 'pass', missing,
      evidence: titles.flatMap(t => all[t] ? [(all[t].passed ? '场景通过 · ' : '场景未通过 · ') + t,
        ...all[t].done.map(s => short(t) + ' · 做过 ' + s), ...all[t].evidence.map(e => short(t) + ' · ' + e)] : []) }
  }
  // write leaves whatever is known about the real channel as it was.
  write(folder: string, path: Path) {
    const file = join(folder, path + '.json')
    const real: Verdict = existsSync(file) ? (JSON.parse(readFileSync(file, 'utf8')) as Entry).real : { status: 'pending', missing: lacks[path] }
    const record: Entry = { schema: 'ariadne.acceptance/v1', path, synthetic: this.synthetic(path), real }
    mkdirSync(folder, { recursive: true })
    writeFileSync(file, JSON.stringify(record, null, 2), { mode: 0o600 })
    return record
  }

  private open(title: string) {
    const done = this.read()[title]?.done ?? []
    return this.scenes[title].steps.filter(s => !done.includes(s))
  }
  private read(): { [title: string]: Scene } {
    const file = join(this.dir, 'scenes.json')
    return existsSync(file) ? JSON.parse(readFileSync(file, 'utf8')) as { [title: string]: Scene } : {}
  }
  private change(edit: (s: Scene) => void) {
    const mine = this.read()[this.title]
    edit(mine)
    this.put(mine)
  }
  private put(mine: Scene) {
    mkdirSync(this.dir, { recursive: true })
    writeFileSync(join(this.dir, 'scenes.json'), JSON.stringify({ ...this.read(), [this.title]: mine }, null, 2))
    for (const path of this.paths) this.write(this.dir, path)
  }
}
