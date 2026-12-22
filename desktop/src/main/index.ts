import { app, BrowserWindow, ipcMain } from 'electron'
import { join } from 'node:path'
import { options, startCore } from './core'

app.whenReady().then(() => {
  const win = new BrowserWindow({
    title: 'Ariadne', width: 1340, height: 860, minWidth: 960, minHeight: 640,
    backgroundColor: '#f3f6f6',
    webPreferences: {
      preload: join(import.meta.dirname, '../preload/index.cjs'),
      contextIsolation: true, sandbox: true, nodeIntegration: false
    }
  })
  win.webContents.setWindowOpenHandler(() => ({ action: 'deny' }))
  win.webContents.on('will-navigate', event => event.preventDefault())
  let core: ReturnType<typeof startCore> | undefined
  ipcMain.handle('ariadne:request', async (event, method, path, body) => {
    if (event.senderFrame !== win.webContents.mainFrame) throw Error('请求来源无效')
    try {
      core ??= startCore(options(process.argv, process.env))
      return await core.request(method, path, body)
    } catch (error) {
      if (path === '/v1/tree') {
        core?.stop()
        core = undefined
      }
      return { error: { code: 'internal', run: null, message: (error as Error).message } }
    }
  })
  app.on('before-quit', () => core?.stop())
  win.loadFile(join(import.meta.dirname, '../renderer/index.html'))
})
app.on('window-all-closed', () => app.quit())
