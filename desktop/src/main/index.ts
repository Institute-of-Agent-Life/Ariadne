import { app, BrowserWindow, dialog, ipcMain, nativeTheme } from 'electron'
import { join } from 'node:path'
import { connection, openCore, options, storage } from './core'
import { picking, readable } from './files'
import { leaving } from './leave'

app.whenReady().then(() => {
  nativeTheme.themeSource = 'dark'
  const win = new BrowserWindow({
    title: 'Ariadne', width: 1340, height: 860, minWidth: 960, minHeight: 640,
    backgroundColor: '#0a1423',
    webPreferences: {
      preload: join(import.meta.dirname, '../preload/index.cjs'),
      contextIsolation: true, sandbox: true, nodeIntegration: false,
      partition: storage(process.argv, process.env)
    }
  })
  win.webContents.setWindowOpenHandler(() => ({ action: 'deny' }))
  win.webContents.on('will-navigate', event => event.preventDefault())
  let quit = false
  const core = connection(() => openCore(options(process.argv, process.env)))
  const exit = leaving(core.last, () => win.destroy(), () => win.webContents.reload())
  const files = picking(async kind => {
    const { filePaths } = await dialog.showOpenDialog(win, kind === 'folder' ? { properties: ['openDirectory'] }
      : { properties: ['openFile', 'multiSelections'], filters: kind === 'papers' ? [{ name: '文献', extensions: readable }] : [] })
    return filePaths
  }, (path, body) => core.request('CHUNK', path, body))
  ipcMain.handle('ariadne:request', async (event, method, path, body) => {
    if (event.senderFrame !== win.webContents.mainFrame) throw Error('请求来源无效')
    try {
      if (method === 'CLOSING') return await exit.closing()
      if (method === 'LEAVE') return await exit.leave(path === 'anyway')
      if (method === 'PICK') return await files.pick(path)
      if (method === 'CHUNK') return await files.chunk(path, body)
      return await core.request(method, path, body)
    } catch (error) {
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
