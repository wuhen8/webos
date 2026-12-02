import { request, notify, registerMessageHandler, registerReconnectHook, registerDisconnectHook } from '@/stores/webSocketStore'
import { getApiBase } from '@/lib/env'
import type { FileInfo, ListPagedResult } from '@/types'

const fsWatchHandlers = new Map<string, Set<(files: any[]) => void>>()

registerMessageHandler((msg) => {
  if (msg.method === 'fs.watch' && msg.params) {
    const key = `${msg.params.nodeId}:${msg.params.path}`
    const handlers = fsWatchHandlers.get(key)
    if (handlers) {
      for (const handler of handlers) handler(msg.params.files)
    }
    return true
  }
  return false
})

registerReconnectHook(() => {
  for (const key of fsWatchHandlers.keys()) {
    const [nodeId, ...pathParts] = key.split(':')
    notify('fs.watch', { nodeId, path: pathParts.join(':') })
  }
})

registerDisconnectHook(() => {
  // Preserve fsWatchHandlers so that registerReconnectHook can re-subscribe all active watchers
})

function listFiles(nodeId: string, path: string): Promise<FileInfo[]>
function listFiles(nodeId: string, path: string, opts: { limit?: number; cursor?: string }): Promise<ListPagedResult>
function listFiles(nodeId: string, path: string, opts?: { limit?: number; cursor?: string }): Promise<any> {
  return request('fs.list', { nodeId, path, limit: opts?.limit, cursor: opts?.cursor })
}

export interface FsReadOptions {
  offset?: number
  limit?: number
  signal?: AbortSignal
}

export interface FsReadResult {
  path: string
  data: Uint8Array
  offset: number
  length: number
  nextOffset: number
  totalSize: number
  eof: boolean
}

export interface FsWriteOptions {
  signal?: AbortSignal
}

const utf8Decoder = new TextDecoder('utf-8')
const utf8Encoder = new TextEncoder()

function buildAuthHeaders(extra?: Record<string, string>): Record<string, string> {
  const headers: Record<string, string> = { ...(extra || {}) }
  const token = localStorage.getItem('fm_token')
  if (token) headers['Authorization'] = `Bearer ${token}`
  return headers
}

async function extractHttpError(resp: Response): Promise<string> {
  try {
    const json = await resp.json()
    if (json?.message || json?.error) return json.message || json.error
  } catch { /* ignore non-JSON body */ }
  return `HTTP ${resp.status}`
}

async function readRaw(nodeId: string, path: string, opts?: FsReadOptions): Promise<FsReadResult> {
  const url = `${getApiBase()}/fs/${encodeURIComponent(nodeId)}/download?path=${encodeURIComponent(path)}`
  const headers = buildAuthHeaders()

  const hasOffset = opts?.offset !== undefined
  const hasLimit = opts?.limit !== undefined && opts.limit > 0
  if (hasOffset || hasLimit) {
    if (hasOffset && opts!.offset! < 0) {
      const tailBytes = Math.max(1, Math.floor(Math.abs(opts!.offset!)))
      const cappedTail = hasLimit ? Math.min(tailBytes, Math.floor(opts!.limit!)) : tailBytes
      headers['Range'] = `bytes=-${cappedTail}`
    } else {
      const start = Math.max(0, Math.floor(opts?.offset ?? 0))
      if (hasLimit) {
        const end = start + Math.floor(opts!.limit!) - 1
        headers['Range'] = `bytes=${start}-${end}`
      } else {
        headers['Range'] = `bytes=${start}-`
      }
    }
  }

  const resp = await fetch(url, {
    method: 'GET',
    headers,
    cache: 'no-store',
    signal: opts?.signal,
  })

  if (resp.status === 416) {
    const cr = resp.headers.get('Content-Range') || ''
    const totalMatch = /bytes \*\/(\d+)/i.exec(cr)
    const totalSize = totalMatch ? Number(totalMatch[1]) : 0
    return {
      path,
      data: new Uint8Array(0),
      offset: totalSize,
      length: 0,
      nextOffset: totalSize,
      totalSize,
      eof: true,
    }
  }

  if (!resp.ok) {
    throw new Error(await extractHttpError(resp))
  }

  const data = new Uint8Array(await resp.arrayBuffer())
  if (resp.status === 206) {
    const cr = resp.headers.get('Content-Range') || ''
    const match = /bytes\s+(\d+)-(\d+)\/(\d+|\*)/i.exec(cr)
    if (match) {
      const offset = Number(match[1])
      const end = Number(match[2])
      const totalSize = match[3] === '*' ? (end + 1) : Number(match[3])
      const nextOffset = offset + data.byteLength
      return {
        path,
        data,
        offset,
        length: data.byteLength,
        nextOffset,
        totalSize,
        eof: totalSize > 0 ? nextOffset >= totalSize : false,
      }
    }
  }

  return {
    path,
    data,
    offset: 0,
    length: data.byteLength,
    nextOffset: data.byteLength,
    totalSize: data.byteLength,
    eof: true,
  }
}

async function toUploadBytes(content: Uint8Array | ArrayBuffer | Blob | string): Promise<Uint8Array<ArrayBuffer>> {
  if (typeof content === 'string') {
    return utf8Encoder.encode(content) as Uint8Array<ArrayBuffer>
  }
  // Use realm-agnostic checks so Blob / TypedArray / ArrayBuffer from iframes work reliably
  if (ArrayBuffer.isView(content)) {
    const view = new Uint8Array(content.buffer, content.byteOffset, content.byteLength)
    return view.slice()
  }
  if (Object.prototype.toString.call(content) === '[object ArrayBuffer]') {
    return new Uint8Array(content as ArrayBuffer).slice()
  }
  if (content && typeof (content as Blob).arrayBuffer === 'function') {
    return new Uint8Array(await (content as Blob).arrayBuffer())
  }
  throw new TypeError('Unsupported content type for fs.write')
}

async function writeRaw(
  nodeId: string,
  path: string,
  content: Uint8Array | ArrayBuffer | Blob | string,
  opts?: FsWriteOptions,
): Promise<{ path: string; size: number }> {
  const url = `${getApiBase()}/fs/${encodeURIComponent(nodeId)}/raw?path=${encodeURIComponent(path)}`
  const body = await toUploadBytes(content)

  const resp = await fetch(url, {
    method: 'PUT',
    headers: buildAuthHeaders({ 'Content-Type': 'application/octet-stream' }),
    body,
    signal: opts?.signal,
  })
  if (!resp.ok) {
    throw new Error(await extractHttpError(resp))
  }
  const json = await resp.json()
  return json?.data ?? { path, size: body.byteLength }
}

export const fsService = {
  list: listFiles,
  read: readRaw,
  async readText(nodeId: string, path: string, opts?: FsReadOptions): Promise<string> {
    const res = await readRaw(nodeId, path, opts)
    return utf8Decoder.decode(res.data)
  },
  write: writeRaw,
  mkdir(nodeId: string, path: string, name: string): Promise<{ path: string }> {
    return request('fs.mkdir', { nodeId, path, name })
  },
  create(nodeId: string, path: string, name: string): Promise<{ path: string }> {
    return request('fs.create', { nodeId, path, name })
  },
  delete(nodeId: string, paths: string[], reqId?: string): Promise<void> {
    const params: any = { nodeId, paths }
    if (reqId) params.reqId = reqId
    return request('fs.delete', params)
  },
  rename(nodeId: string, path: string, oldName: string, newName: string): Promise<{ path: string }> {
    return request('fs.rename', { nodeId, path, oldName, newName })
  },
  copy(srcNodeId: string, paths: string[], to: string, dstNodeId?: string, reqId?: string): Promise<void> {
    const params: any = { nodeId: srcNodeId, paths, to, dstNodeId }
    if (reqId) params.reqId = reqId
    return request('fs.copy', params)
  },
  move(srcNodeId: string, paths: string[], to: string, dstNodeId?: string, reqId?: string): Promise<void> {
    const params: any = { nodeId: srcNodeId, paths, to, dstNodeId }
    if (reqId) params.reqId = reqId
    return request('fs.move', params)
  },
  presign(nodeId: string, path: string, method: string = 'GET'): Promise<{ url: string; method: string }> {
    return request('fs.presign', { nodeId, path, method })
  },
  downloadSign(nodeId: string, path: string): Promise<{ nodeId: string; path: string; exp: number; sign: string }> {
    return request('fs.download_sign', { nodeId, path })
  },
  extract(nodeId: string, path: string, dest?: string, password?: string, reqId?: string): Promise<{ path: string }> {
    const params: any = { nodeId, path, dest, password }
    if (reqId) params.reqId = reqId
    return request('fs.extract', params)
  },
  compress(nodeId: string, paths: string[], output: string, reqId?: string): Promise<{ path: string }> {
    const params: any = { nodeId, paths, output }
    if (reqId) params.reqId = reqId
    return request('fs.compress', params)
  },
  checkPassword(nodeId: string, path: string): Promise<{ needsPassword: boolean }> {
    return request('fs.check_password', { nodeId, path })
  },
  stat(nodeId: string, path: string): Promise<FileInfo> {
    return request('fs.stat', { nodeId, path })
  },
  statCancel(nodeId: string, path: string): void {
    notify('fs.stat_cancel', { nodeId, path })
  },
  search(nodeId: string, path: string, keyword: string): Promise<FileInfo[]> {
    return request('fs.search', { nodeId, path, keyword })
  },
  offlineDownload(nodeId: string, path: string, urls: string[]): Promise<void> {
    return request('fs.offline_download', { nodeId, path, urls })
  },
  trashList(nodeId: string): Promise<any[]> {
    return request('fs.trash_list', { nodeId })
  },
  trashRestore(nodeId: string, trashIds: string[]): Promise<{ restored: string[] }> {
    return request('fs.trash_restore', { nodeId, trashIds })
  },
  trashDelete(nodeId: string, trashIds: string[]): Promise<void> {
    return request('fs.trash_delete', { nodeId, trashIds })
  },
  trashEmpty(nodeId: string): Promise<void> {
    return request('fs.trash_empty', { nodeId })
  },
  watch(nodeId: string, path: string, handler: (files: any[]) => void): () => void {
    const key = `${nodeId}:${path}`
    let handlers = fsWatchHandlers.get(key)
    if (!handlers) {
      handlers = new Set()
      fsWatchHandlers.set(key, handlers)
      notify('fs.watch', { nodeId, path })
    }
    handlers.add(handler)
    return () => {
      const h = fsWatchHandlers.get(key)
      if (!h) return
      h.delete(handler)
      if (h.size === 0) {
        fsWatchHandlers.delete(key)
        notify('fs.unwatch', { nodeId, path })
      }
    }
  },
}
