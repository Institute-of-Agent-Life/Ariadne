// Loaded into Electron before the app, for tests only. Somebody may be working at
// this computer, so the window of a test is never seen, never takes the keyboard or
// the mouse and leaves no icon in the Dock. Nothing is painted in a hidden window, so
// it is on screen but fully transparent. It is created hidden, because Electron
// brings a window that it shows by itself to the front.
const { registerHooks } = require('node:module')
const electron = require('electron')

// Electron would report an error in a dialog, in front of everything. This code
// tells the test about it, see launch in desktop.ts.
const fail = error => {
  console.error(error)
  process.exit(70)
}
process.on('uncaughtException', fail)
// Nobody is there to answer a dialog of the system, so a test replaces what it needs.
for (const name of Object.keys(electron.dialog)) electron.dialog[name] = (...args) => fail(Error('dialog.' + name + ' ' + JSON.stringify(args)))
electron.app.focus = () => {}
electron.app.setActivationPolicy('accessory')

const BrowserWindow = new Proxy(electron.BrowserWindow, {
  construct(target, [options], self) {
    const win = Reflect.construct(target, [{ ...options, show: false }], self)
    win.setOpacity(0)
    win.setIgnoreMouseEvents(true)
    win.showInactive()
    return win
  }
})
globalThis.quietElectron = Object.create(electron, { BrowserWindow: { value: BrowserWindow } })

// The exports of Electron cannot be replaced, so the app imports these instead.
const source = `export const { ${Object.keys(electron)} } = globalThis.quietElectron`
registerHooks({
  resolve: (name, context, next) => name === 'electron' && context.parentURL?.startsWith('file:')
    ? { url: 'data:text/javascript,' + encodeURIComponent(source), shortCircuit: true } : next(name, context)
})
