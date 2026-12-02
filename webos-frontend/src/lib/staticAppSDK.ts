import { request as wsRequest } from '@/stores/webSocketStore'
import { fsService, type FsReadOptions, type FsReadResult, type FsWriteOptions } from '@/lib/services/fsService'
import { useDataStore } from '@/stores/dataStore'
import { useWindowStore } from '@/stores/windowStore'

export interface StaticAppSDK {
  /** Call any backend method: sdk.request('fs.list', { nodeId, path }) */
  request: (method: string, params?: Record<string, any>) => Promise<any>
  /** Call the app's own managed external binary HTTP server via WebOS proxy */
  appFetch: (path: string, init?: RequestInit) => Promise<Response>
  /** Unified file system byte-stream and metadata API */
  fs: {
    read: (nodeId: string, path: string, opts?: FsReadOptions) => Promise<FsReadResult>
    readText: (nodeId: string, path: string, opts?: FsReadOptions) => Promise<string>
    write: (nodeId: string, path: string, content: Uint8Array | ArrayBuffer | Blob | string, opts?: FsWriteOptions) => Promise<{ path: string; size: number }>
    nodes: () => Array<{ id: string; name: string; type: string }>
    list: typeof fsService.list
    stat: typeof fsService.stat
    mkdir: typeof fsService.mkdir
    rename: typeof fsService.rename
    copy: typeof fsService.copy
    move: typeof fsService.move
    delete: typeof fsService.delete
  }
  /** Window operations (handled locally, not via backend) */
  window: {
    setTitle: (title: string) => void
    close: () => void
    getInfo: () => { id: string; title: string; size: { width: number; height: number }; position: { x: number; y: number } } | null
  }
}

export function createSDK(windowId: string, appId?: string): StaticAppSDK {
  return {
    request: (method, params) => wsRequest(method, params || {}),
    appFetch: (path, init = {}) => {
      if (!appId) {
        return Promise.reject(new Error('appId is required for appFetch'))
      }
      const normPath = path.startsWith('/') ? path : '/' + path
      const token = localStorage.getItem('fm_token') || ''
      const headers = new Headers(init.headers || {})
      if (token && !headers.has('Authorization')) {
        headers.set('Authorization', `Bearer ${token}`)
      }
      return fetch(`/api/apps/${encodeURIComponent(appId)}/proxy${normPath}`, {
        ...init,
        headers,
      })
    },
    fs: {
      read: fsService.read,
      readText: fsService.readText,
      write: fsService.write,
      nodes: () => useDataStore.getState().storageNodes.map(n => ({ id: n.id, name: n.name, type: n.type })),
      list: fsService.list,
      stat: fsService.stat,
      mkdir: fsService.mkdir,
      rename: fsService.rename,
      copy: fsService.copy,
      move: fsService.move,
      delete: fsService.delete,
    },
    window: {
      setTitle: (title) => useWindowStore.getState().updateWindowTitle(windowId, title),
      close: () => useWindowStore.getState().closeWindow(windowId),
      getInfo: () => {
        const win = useWindowStore.getState().windows.find(w => w.id === windowId)
        if (!win) return null
        return { id: win.id, title: win.title, size: win.size, position: win.position }
      },
    },
  }
}
