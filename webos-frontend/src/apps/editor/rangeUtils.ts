import type { FsReadResult } from '@/lib/services/fsService'

export type TextCharset = 'utf-8' | 'gb18030' | 'utf-16le' | 'iso-8859-1'

export const TEXT_CHARSET_OPTIONS: ReadonlyArray<{ value: TextCharset; label: string }> = [
  { value: 'utf-8', label: 'UTF-8' },
  { value: 'gb18030', label: 'GBK / GB18030' },
  { value: 'utf-16le', label: 'UTF-16LE' },
  { value: 'iso-8859-1', label: 'ISO-8859-1' },
]

export interface RawChunkData {
  bytes: Uint8Array
  rawOffset: number
  rawNextOffset: number
  totalSize: number
  eof: boolean
  trimHead: boolean
  trimTail: boolean
}

export interface DecodedChunkResult {
  content: string
  offset: number
  nextOffset: number
  totalSize: number
  eof: boolean
  charset: TextCharset
}

const rawChunkCache = new Map<string, RawChunkData>()

export function getRawChunkCacheKey(nodeId: string, path: string): string {
  return `${nodeId}:${path}`
}

export function setRawChunkCache(nodeId: string, path: string, chunk: RawChunkData): void {
  rawChunkCache.set(getRawChunkCacheKey(nodeId, path), chunk)
}

export function getRawChunkCache(nodeId: string, path: string): RawChunkData | undefined {
  return rawChunkCache.get(getRawChunkCacheKey(nodeId, path))
}

export function rawChunkFromReadResult(
  res: FsReadResult,
  opts: { trimHead?: boolean; trimTail?: boolean; fallbackTotalSize?: number } = {},
): RawChunkData {
  const bytes = res.data
  const rawOffset = res.offset ?? 0
  const rawNextOffset = res.nextOffset ?? (rawOffset + bytes.length)
  const totalSize = res.totalSize ?? opts.fallbackTotalSize ?? rawNextOffset
  return {
    bytes,
    rawOffset,
    rawNextOffset,
    totalSize,
    eof: !!res.eof,
    trimHead: !!opts.trimHead,
    trimTail: !!opts.trimTail,
  }
}

function utf8LeadSeqLen(b: number): number {
  if (b < 0x80) return 1
  if ((b & 0xe0) === 0xc0) return 2
  if ((b & 0xf0) === 0xe0) return 3
  if ((b & 0xf8) === 0xf0) return 4
  return 1
}

function alignUtf8Bounds(
  bytes: Uint8Array,
  start: number,
  end: number,
  trimHeadRune: boolean,
  trimTailRune: boolean,
): [number, number] {
  let s = start
  let e = end
  if (trimHeadRune) {
    let skipped = 0
    while (s < e && skipped < 3 && (bytes[s] & 0xc0) === 0x80) {
      s++
      skipped++
    }
  }
  if (trimTailRune && e > s) {
    let cont = 0
    let idx = e - 1
    while (idx >= s && cont < 3 && (bytes[idx] & 0xc0) === 0x80) {
      cont++
      idx--
    }
    if (idx >= s) {
      const seqLen = utf8LeadSeqLen(bytes[idx])
      if (e - idx < seqLen) {
        e = idx
      }
    }
  }
  return [s, e]
}

function alignRuneBounds(
  bytes: Uint8Array,
  rawOffset: number,
  start: number,
  end: number,
  trimHeadRune: boolean,
  trimTailRune: boolean,
  charset: TextCharset,
): [number, number] {
  if (charset === 'utf-8') {
    return alignUtf8Bounds(bytes, start, end, trimHeadRune, trimTailRune)
  }
  if (charset === 'utf-16le') {
    let s = start
    let e = end
    if (trimHeadRune && (rawOffset + s) % 2 !== 0 && s < e) s++
    if (trimTailRune && (e - s) % 2 !== 0 && e > s) e--
    if (trimTailRune && e - s >= 2 && bytes[e - 1] >= 0xd8 && bytes[e - 1] <= 0xdb) {
      e -= 2
    }
    return [s, e]
  }
  return [start, end]
}

function findFirstNewline(bytes: Uint8Array, start: number, end: number, charset: TextCharset): { idx: number; width: number } {
  if (charset === 'utf-16le') {
    for (let i = start; i + 1 < end; i += 2) {
      if (bytes[i] === 0x0a && bytes[i + 1] === 0x00) return { idx: i, width: 2 }
    }
    return { idx: -1, width: 2 }
  }
  const idx = bytes.indexOf(0x0a, start)
  return { idx: idx >= 0 && idx < end ? idx : -1, width: 1 }
}

function findLastNewline(bytes: Uint8Array, start: number, end: number, charset: TextCharset): { idx: number; width: number } {
  if (charset === 'utf-16le') {
    for (let i = end - 2; i >= start; i -= 2) {
      if (bytes[i] === 0x0a && bytes[i + 1] === 0x00) return { idx: i, width: 2 }
    }
    return { idx: -1, width: 2 }
  }
  if (end <= start) return { idx: -1, width: 1 }
  const idx = bytes.lastIndexOf(0x0a, end - 1)
  return { idx: idx >= start ? idx : -1, width: 1 }
}

export function detectCharset(bytes: Uint8Array, rawOffset = 0, eof = true): TextCharset {
  if (rawOffset === 0) {
    if (bytes.length >= 2 && bytes[0] === 0xff && bytes[1] === 0xfe) return 'utf-16le'
    if (bytes.length >= 3 && bytes[0] === 0xef && bytes[1] === 0xbb && bytes[2] === 0xbf) return 'utf-8'
  }
  const [s, e] = alignUtf8Bounds(bytes, 0, bytes.length, rawOffset > 0, !eof)
  try {
    new TextDecoder('utf-8', { fatal: true }).decode(bytes.subarray(s, e))
    return 'utf-8'
  } catch {
    return 'gb18030'
  }
}

export function decodeRawChunk(raw: RawChunkData, preferredCharset?: TextCharset): DecodedChunkResult {
  const { bytes, rawOffset, totalSize, eof, trimHead, trimTail } = raw
  const charset = preferredCharset || detectCharset(bytes, rawOffset, eof)

  let start = 0
  let end = bytes.length
  if (charset === 'utf-16le' && rawOffset > 0 && rawOffset % 2 !== 0 && start < end) {
    start++
  }

  let headLineAligned = false
  if (trimHead && rawOffset > 0) {
    const first = findFirstNewline(bytes, start, end, charset)
    if (first.idx >= 0 && first.idx + first.width < end) {
      start = first.idx + first.width
      headLineAligned = true
    }
  }
  if (!headLineAligned && rawOffset > 0) {
    ;[start, end] = alignRuneBounds(bytes, rawOffset, start, end, true, false, charset)
  }

  let tailLineAligned = false
  if (trimTail && !eof) {
    const last = findLastNewline(bytes, start, end, charset)
    if (last.idx >= start) {
      end = last.idx + last.width
      tailLineAligned = true
    }
  }
  if (!tailLineAligned && !eof) {
    ;[start, end] = alignRuneBounds(bytes, rawOffset, start, end, false, true, charset)
  }

  const slice = bytes.subarray(start, end)
  const content = new TextDecoder(charset).decode(slice)
  const offset = rawOffset + start
  const nextOffset = rawOffset + end
  const alignedEof = eof && end === bytes.length ? true : (totalSize > 0 ? nextOffset >= totalSize : false)

  return {
    content,
    offset,
    nextOffset,
    totalSize,
    eof: alignedEof,
    charset,
  }
}
