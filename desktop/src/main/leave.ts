import { undecided, type Work } from '../desk'

interface Core { work(): Promise<Work[]>; stop(): Promise<void> }

// Leaving decides whether the window may go. Work with a background grant goes
// on in the core. For the rest, and if the core cannot say what it does, the
// page asks the researcher first.
export function leaving(core: () => Core | undefined, close: () => void, reload: () => void) {
  let asked: { quit: boolean } | undefined
  let waiting: ((v: { quit: boolean }) => void) | undefined
  let busy = false

  function ask(quit: boolean) {
    asked = { quit }
    if (waiting) {
      waiting(asked)
      waiting = asked = undefined
    } else reload() // the page is gone, and the next one asks for this
  }
  // Nothing is returned only if there is certainly no core. A core that cannot
  // be asked may still be at work.
  async function read() {
    try {
      const left = await core()?.work()
      // Work can begin after the first reading, and the core ends only without any.
      return left?.length ? left : await core()?.work()
    } catch (error) {
      if (!(error as { gone?: boolean }).gone) throw error
    }
  }
  async function finish(left?: Work[]) {
    // A core that cannot be stopped has nothing to do and may stay.
    if (left && !left.length) await core()?.stop().catch(() => undefined)
    close()
  }
  return {
    // closing answers the page once the researcher wants to go.
    closing() {
      return new Promise<{ quit: boolean }>(resolve => {
        waiting = resolve
        if (asked) ask(asked.quit)
      })
    },
    // A quit names what goes on, also if all of it may.
    async start(quit: boolean) {
      if (busy) return
      busy = true
      try {
        const left = await read()
        if (left && (undecided(left).length || quit && left.length)) ask(quit)
        else await finish(left)
      } catch {
        ask(quit)
      } finally {
        busy = false
      }
    },
    // The page decided. What it did is read again from the core. The researcher
    // may also go without an answer, and then the core stays as it is.
    async leave(anyway = false) {
      if (anyway) {
        close()
        return {}
      }
      const left = await read()
      const open = undecided(left ?? [])
      if (open.length) throw Error('还有工作没有决定：' + open.map(w => w.label).join('、'))
      await finish(left)
      return {}
    }
  }
}
