import { undecided, type Work } from '../desk'

interface Core { work(): Promise<Work[]>; stop(): Promise<void> }

// Leaving decides whether the window may go. Work with a background grant goes
// on in the core. For the rest the page asks the researcher first.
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
  async function finish(left: Work[]) {
    // A core that cannot be stopped has nothing to do and may stay.
    if (!left.length) await core()?.stop().catch(() => undefined)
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
        let left
        try {
          left = await core()?.work()
        } catch (error) {
          // A core that answers, but not with its work, may still be at work.
          if ((error as { reply?: unknown }).reply) return ask(quit)
        }
        if (!left) return close() // there is no core, or none that answers
        if (undecided(left).length || quit && left.length) ask(quit)
        else await finish(left)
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
      const left = await core()?.work() ?? []
      const open = undecided(left)
      if (open.length) throw Error('还有工作没有决定：' + open.map(w => w.label).join('、'))
      await finish(left)
      return {}
    }
  }
}
