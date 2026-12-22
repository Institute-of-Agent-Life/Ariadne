import { app, BrowserWindow, ipcMain, nativeTheme } from 'electron'
import { join } from 'node:path'
import { openCore, options } from './core'
import { leaving } from './leave'

app.whenReady().then(() => {
  nativeTheme.themeSource = 'dark'
  const win = new BrowserWindow({
    title: 'Ariadne', width: 1340, height: 860, minWidth: 960, minHeight: 640,
    backgroundColor: '#0a1423',
    webPreferences: {
      preload: join(import.meta.dirname, '../preload/index.cjs'),
      contextIsolation: true, sandbox: true, nodeIntegration: false
    }
  })
  win.webContents.setWindowOpenHandler(() => ({ action: 'deny' }))
  win.webContents.on('will-navigate', event => event.preventDefault())
  let core: ReturnType<typeof openCore> | undefined
  let lost = false
  let quit = false
  const exit = leaving(() => core, () => win.destroy(), () => win.webContents.reload())
  ipcMain.handle('ariadne:request', async (event, method, path, body) => {
    if (event.senderFrame !== win.webContents.mainFrame) throw Error('请求来源无效')
    try {
      if (method === 'CLOSING') return await exit.closing()
      if (method === 'LEAVE') return await exit.leave(path === 'anyway')
      // Without an answer the core may still be at work, so it is kept to be asked
      // before the window goes. The next read of the tree looks for it again.
      if (!core || lost && path === '/v1/tree') {
        core = openCore(options(process.argv, process.env))
        lost = false
      }
      return await core.request(method, path, body)
    } catch (error) {
      if (path === '/v1/tree') lost = true
      return { error: { code: 'internal', run: null, message: (error as Error).message } }
    }
  })
  app.on('before-quit', () => { quit = true })
  win.on('close', event => {
    event.preventDefault()
    void exit.start(quit)
    quit = false
  })
  win.loadFile(join(import.meta.dirname, '../renderer/index.html'))
})
app.on('window-all-closed', () => app.quit())
