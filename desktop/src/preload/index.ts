import { contextBridge, ipcRenderer } from 'electron'

contextBridge.exposeInMainWorld('ariadne', {
  request: (method: string, path: string, body?: unknown) =>
    ipcRenderer.invoke('ariadne:request', method, path, body)
})
