import './app.css'
import * as monaco from 'monaco-editor'
import editorWorker from 'monaco-editor/esm/vs/editor/editor.worker?worker'
import jsonWorker from 'monaco-editor/esm/vs/language/json/json.worker?worker'
import cssWorker from 'monaco-editor/esm/vs/language/css/css.worker?worker'
import htmlWorker from 'monaco-editor/esm/vs/language/html/html.worker?worker'
import tsWorker from 'monaco-editor/esm/vs/language/typescript/ts.worker?worker'

// Setup Monaco workers (once)
self.MonacoEnvironment = {
  getWorker(_: string, label: string) {
    if (label === 'json') return new jsonWorker()
    if (label === 'css' || label === 'scss' || label === 'less') return new cssWorker()
    if (label === 'html' || label === 'handlebars' || label === 'razor') return new htmlWorker()
    if (label === 'typescript' || label === 'javascript') return new tsWorker()
    return new editorWorker()
  },
}

// Extension to Monaco language mapping
const EXT_LANG_MAP: Record<string, string> = {
  '.js': 'javascript', '.jsx': 'javascript', '.mjs': 'javascript', '.cjs': 'javascript',
  '.ts': 'typescript', '.tsx': 'typescript', '.mts': 'typescript', '.cts': 'typescript',
  '.json': 'json', '.jsonc': 'json',
  '.html': 'html', '.htm': 'html',
  '.css': 'css', '.scss': 'scss', '.less': 'less',
  '.xml': 'xml', '.svg': 'xml',
  '.yaml': 'yaml', '.yml': 'yaml',
  '.md': 'markdown', '.markdown': 'markdown',
  '.py': 'python',
  '.go': 'go',
  '.java': 'java',
  '.c': 'c', '.h': 'c',
  '.cpp': 'cpp', '.hpp': 'cpp', '.cc': 'cpp', '.cxx': 'cpp',
  '.rs': 'rust',
  '.rb': 'ruby',
  '.php': 'php',
  '.swift': 'swift',
  '.kt': 'kotlin',
  '.scala': 'scala',
  '.lua': 'lua',
  '.r': 'r',
  '.pl': 'perl',
  '.sh': 'shell', '.bash': 'shell', '.zsh': 'shell',
  '.sql': 'sql',
  '.graphql': 'graphql', '.gql': 'graphql',
  '.dockerfile': 'dockerfile',
  '.ini': 'ini', '.conf': 'ini', '.cfg': 'ini',
  '.toml': 'ini',
  '.vue': 'html',
  '.svelte': 'html',
}

function getLanguage(filePath: string): string {
  const ext = filePath.substring(filePath.lastIndexOf('.')).toLowerCase()
  return EXT_LANG_MAP[ext] || 'plaintext'
}

function getFileName(filePath: string): string {
  return filePath.split('/').pop() || filePath
}

const LARGE_FILE_THRESHOLD = 8 * 1024 * 1024
const LARGE_FILE_PAGE_SIZE = 512 * 1024

type TextCharset = 'utf-8' | 'gb18030' | 'utf-16le' | 'iso-8859-1'
const TEXT_CHARSET_OPTIONS: ReadonlyArray<{ value: TextCharset; label: string }> = [
  { value: 'utf-8', label: 'UTF-8' },
  { value: 'gb18030', label: 'GBK / GB18030' },
  { value: 'utf-16le', label: 'UTF-16LE' },
  { value: 'iso-8859-1', label: 'ISO-8859-1' },
]

interface RawChunkData {
  bytes: Uint8Array
  rawOffset: number
  totalSize: number
  eof: boolean
  trimHead: boolean
  trimTail: boolean
}

function rawChunkFromResult(
  data: { data: Uint8Array; offset?: number; nextOffset?: number; totalSize?: number; eof?: boolean },
  opts: { trimHead?: boolean; trimTail?: boolean; fallbackTotalSize?: number } = {},
): RawChunkData {
  const bytes = data.data
  const rawOffset = data.offset ?? 0
  const fallbackTotal = data.nextOffset ?? (rawOffset + bytes.length)
  return {
    bytes,
    rawOffset,
    totalSize: data.totalSize ?? opts.fallbackTotalSize ?? fallbackTotal,
    eof: Boolean(data.eof),
    trimHead: Boolean(opts.trimHead),
    trimTail: Boolean(opts.trimTail),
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

function detectCharset(bytes: Uint8Array, rawOffset = 0, eof = true): TextCharset {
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

function decodeRawChunk(raw: RawChunkData, preferredCharset?: TextCharset) {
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

  const content = new TextDecoder(charset).decode(bytes.subarray(start, end))
  const offset = rawOffset + start
  const nextOffset = rawOffset + end
  const alignedEof = eof && end === bytes.length ? true : (totalSize > 0 ? nextOffset >= totalSize : false)

  return { content, offset, nextOffset, totalSize, eof: alignedEof, charset }
}

function formatByteSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let idx = 0
  let val = bytes
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return `${val >= 100 || idx === 0 ? Math.round(val) : val.toFixed(1)} ${units[idx]}`
}

interface RangeState {
  offset: number
  limit: number
  nextOffset: number
  totalSize: number
  eof: boolean
  historyOffsets: number[]
  loading: boolean
}

// --- SVG Icons ---
const ICONS = {
  save: `<svg viewBox="0 0 16 16"><path d="M13.354 1.146l1.5 1.5A.5.5 0 0115 3v11a1 1 0 01-1 1H2a1 1 0 01-1-1V2a1 1 0 011-1h10.5a.5.5 0 01.354.146zM2 2v12h12V3.207L12.793 2H11v4H4V2H2zm5 0v3h3V2H7z"/></svg>`,
  undo: `<svg viewBox="0 0 16 16"><path d="M2 5h7a4 4 0 110 8H5v-1h4a3 3 0 000-6H3.41l2.3 2.3-.71.7L1.5 5.5 5 2l.71.7L3.41 5H2z"/></svg>`,
  redo: `<svg viewBox="0 0 16 16"><path d="M14 5H7a4 4 0 100 8h4v-1H7a3 3 0 010-6h7.59l-2.3 2.3.71.7L16.5 5.5 13 2l-.71.7L14.59 5H14z"/></svg>`,
  findReplace: `<svg viewBox="0 0 16 16"><path d="M11.9 1a3.1 3.1 0 11-2.2 5.3L6.3 9.6a.5.5 0 01-.7 0l-.7-.7a.5.5 0 010-.7l3.3-3.4A3.1 3.1 0 0111.9 1zm0 1a2.1 2.1 0 100 4.2 2.1 2.1 0 000-4.2zM3.5 12l-2 2h3l2-2h-3zm5-1l-1 1h3l1-1h-3z"/></svg>`,
  format: `<svg viewBox="0 0 16 16"><path d="M2 3h12v1H2V3zm2 3h8v1H4V6zm-1 3h10v1H3V9zm2 3h6v1H5v-1z"/></svg>`,
  wordWrap: `<svg viewBox="0 0 16 16"><path d="M2 3h12v1H2V3zm0 4h9a2 2 0 110 4H9l1.3-1.3-.7-.7L7.1 11.5l2.5 2.5.7-.7L9 12h2a3 3 0 000-6H2V7zm0 5h4v1H2v-1z"/></svg>`,
  fontDecrease: `<svg viewBox="0 0 16 16"><path d="M3 8h10v1H3V8z"/></svg>`,
  fontIncrease: `<svg viewBox="0 0 16 16"><path d="M8 3v10H7V3h1zM3 8h10v1H3V8z"/></svg>`,
  minimap: `<svg viewBox="0 0 16 16"><path d="M1 2h14v12H1V2zm1 1v10h5V3H2zm6 0v10h6V3H8z"/><rect x="9" y="4" width="4" height="1" opacity=".5"/><rect x="9" y="6" width="3" height="1" opacity=".5"/><rect x="9" y="8" width="4" height="1" opacity=".5"/></svg>`,
}

function createToolbarButton(doc: Document, icon: string, title: string, onClick: () => void): HTMLButtonElement {
  const btn = doc.createElement('button')
  btn.className = 'tb-btn'
  btn.innerHTML = icon
  btn.title = title
  btn.addEventListener('click', (e) => {
    e.preventDefault()
    onClick()
  })
  return btn
}

function createSeparator(doc: Document): HTMLDivElement {
  const sep = doc.createElement('div')
  sep.className = 'tb-sep'
  return sep
}

interface MountContext {
  container: HTMLDivElement
  sdk: any
  windowId: string
  appId?: string
  file: { name: string; path: string; nodeId?: string; size?: number; extension?: string } | null
}

// --- Per-window state management (fix multi-window issues) ---
interface EditorState {
  editor: monaco.editor.IStandaloneCodeEditor
  disposed: boolean
  filePath: string | null
  nodeId: string
  isModified: boolean
}

const editorStates = new Map<string, EditorState>()

export async function mount(ctx: MountContext) {
  const { container, sdk, file, windowId } = ctx
  const doc = document

  // Build DOM structure
  const root = doc.createElement('div')
  root.className = 'monaco-host'

  const loadingEl = doc.createElement('div')
  loadingEl.className = 'loading-overlay'
  loadingEl.textContent = '加载编辑器中...'
  root.appendChild(loadingEl)

  const toolbar = doc.createElement('div')
  toolbar.className = 'toolbar'
  const toolbarLeft = doc.createElement('div')
  toolbarLeft.className = 'toolbar-left'
  const toolbarRight = doc.createElement('div')
  toolbarRight.className = 'toolbar-right'
  toolbar.appendChild(toolbarLeft)
  toolbar.appendChild(toolbarRight)
  root.appendChild(toolbar)

  const readonlyBar = doc.createElement('div')
  readonlyBar.className = 'readonly-bar'
  readonlyBar.style.display = 'none'
  root.appendChild(readonlyBar)

  const editorEl = doc.createElement('div')
  editorEl.className = 'editor-container'
  root.appendChild(editorEl)

  const statusbar = doc.createElement('div')
  statusbar.className = 'statusbar'
  const statusbarLeft = doc.createElement('div')
  statusbarLeft.className = 'statusbar-left'
  const statusbarRight = doc.createElement('div')
  statusbarRight.className = 'statusbar-right'
  statusbar.appendChild(statusbarLeft)
  statusbar.appendChild(statusbarRight)
  root.appendChild(statusbar)

  container.appendChild(root)

  // Parse file info
  let filePath: string | null = null
  let nodeId = 'local_1'

  if (file) {
    filePath = file.path || null
    if (file.nodeId) nodeId = file.nodeId
  }

  if (!filePath) {
    loadingEl.textContent = '未指定文件路径'
    return
  }

  sdk.window.setTitle(getFileName(filePath))

  let content = ''
  let isReadOnly = false
  let rangeState: RangeState | null = null
  let currentRawChunk: RawChunkData | null = null
  let currentCharset: TextCharset = 'utf-8'
  let pageAbort: AbortController | null = null

  const knownSize = typeof file?.size === 'number' ? file.size : 0
  const openRanged = async (offset = 0, limit = LARGE_FILE_PAGE_SIZE) => {
    const res = await sdk.fs.read(nodeId, filePath, { offset, limit })
    const raw = rawChunkFromResult(res, { trimTail: true, fallbackTotalSize: knownSize })
    currentRawChunk = raw
    const decoded = decodeRawChunk(raw)
    currentCharset = decoded.charset
    isReadOnly = true
    rangeState = {
      offset: decoded.offset,
      limit,
      nextOffset: decoded.nextOffset,
      totalSize: decoded.totalSize,
      eof: decoded.eof,
      historyOffsets: [],
      loading: false,
    }
    return decoded.content
  }

  try {
    if (knownSize > LARGE_FILE_THRESHOLD) {
      content = await openRanged(0, LARGE_FILE_PAGE_SIZE)
    } else {
      const res = await sdk.fs.read(nodeId, filePath)
      if (res.data.byteLength > LARGE_FILE_THRESHOLD) {
        const sliced = res.data.subarray(0, LARGE_FILE_PAGE_SIZE)
        const raw = rawChunkFromResult(
          { ...res, data: sliced, nextOffset: LARGE_FILE_PAGE_SIZE, eof: false },
          { trimTail: true, fallbackTotalSize: res.totalSize },
        )
        currentRawChunk = raw
        const decoded = decodeRawChunk(raw)
        currentCharset = decoded.charset
        isReadOnly = true
        rangeState = {
          offset: decoded.offset,
          limit: LARGE_FILE_PAGE_SIZE,
          nextOffset: decoded.nextOffset,
          totalSize: decoded.totalSize,
          eof: decoded.eof,
          historyOffsets: [],
          loading: false,
        }
        content = decoded.content
      } else {
        const raw = rawChunkFromResult(res, { fallbackTotalSize: knownSize })
        currentRawChunk = raw
        const decoded = decodeRawChunk(raw)
        currentCharset = decoded.charset
        content = decoded.content
      }
    }
  } catch (err: any) {
    loadingEl.textContent = `读取文件失败: ${err.message}`
    return
  }

  if (isReadOnly) {
    sdk.window.setTitle(`[只读] ${getFileName(filePath)}`)
  }

  loadingEl.classList.add('hidden')

  const language = getLanguage(filePath)

  // Editor state
  let fontSize = 14
  let wordWrap: 'on' | 'off' = isReadOnly ? 'off' : 'on'
  let minimapEnabled = !isReadOnly

  const editor = monaco.editor.create(editorEl, {
    value: content,
    language,
    theme: 'vs-dark',
    readOnly: isReadOnly,
    domReadOnly: isReadOnly,
    renderValidationDecorations: isReadOnly ? 'off' : 'editable',
    minimap: { enabled: minimapEnabled, scale: 0.8, showSlider: 'mouseover' },
    fontSize,
    lineNumbers: 'on',
    automaticLayout: true,
    wordWrap,
    padding: { top: 16, bottom: 16 },
    scrollBeyondLastLine: false,
    smoothScrolling: true,
    cursorBlinking: 'smooth',
    cursorSmoothCaretAnimation: 'on',
    renderLineHighlight: 'all',
    bracketPairColorization: { enabled: true },
    guides: { bracketPairs: true, indentation: true },
    fontFamily: "'JetBrains Mono', 'Fira Code', Menlo, Monaco, 'Courier New', monospace",
    fontLigatures: true,
    tabSize: 2,
  })

  // Register per-window state
  const state: EditorState = {
    editor,
    disposed: false,
    filePath,
    nodeId,
    isModified: false,
  }
  editorStates.set(windowId, state)

  let suppressChangeEvent = false

  // --- Save ---
  async function save() {
    if (state.disposed || isReadOnly) return
    const value = editor.getValue()
    try {
      await sdk.fs.write(nodeId, filePath!, value)
      const savedBytes = new TextEncoder().encode(value)
      currentRawChunk = {
        bytes: savedBytes,
        rawOffset: 0,
        totalSize: savedBytes.length,
        eof: true,
        trimHead: false,
        trimTail: false,
      }
      currentCharset = 'utf-8'
      state.isModified = false
      sdk.window.setTitle(getFileName(filePath!))
      updateStatusbar()
    } catch (err: any) {
      console.error('Save failed:', err)
    }
  }

  // Use DOM keydown instead of Monaco addCommand (fixes multi-window shortcut issue)
  function handleKeydown(e: KeyboardEvent) {
    if (state.disposed) return
    // Ctrl+S on Windows/Linux, Cmd+S on Mac
    if ((e.ctrlKey || e.metaKey) && e.key === 's') {
      e.preventDefault()
      e.stopPropagation()
      if (!isReadOnly) save()
    }
  }
  root.addEventListener('keydown', handleKeydown)

  if (!isReadOnly) {
    // Track modifications
    editor.onDidChangeModelContent(() => {
      if (suppressChangeEvent) return
      if (!state.isModified) {
        state.isModified = true
        sdk.window.setTitle(`● ${getFileName(filePath!)}`)
      }
      updateStatusbar()
    })

    // Auto-save on blur
    editor.onDidBlurEditorWidget(() => {
      if (state.isModified) {
        setTimeout(save, 300)
      }
    })
  }

  // --- Toolbar: Left buttons ---
  const saveBtn = createToolbarButton(doc, ICONS.save, isReadOnly ? '只读模式不可保存' : '保存 (Ctrl+S)', save)
  const undoBtn = createToolbarButton(doc, ICONS.undo, '撤销 (Ctrl+Z)', () => {
    editor.trigger('toolbar', 'undo', null)
    editor.focus()
  })
  const redoBtn = createToolbarButton(doc, ICONS.redo, '重做 (Ctrl+Shift+Z)', () => {
    editor.trigger('toolbar', 'redo', null)
    editor.focus()
  })
  if (isReadOnly) {
    saveBtn.disabled = true
    undoBtn.disabled = true
    redoBtn.disabled = true
  }
  toolbarLeft.appendChild(saveBtn)
  toolbarLeft.appendChild(undoBtn)
  toolbarLeft.appendChild(redoBtn)

  toolbarLeft.appendChild(createSeparator(doc))

  toolbarLeft.appendChild(createToolbarButton(doc, ICONS.findReplace, isReadOnly ? '搜索当前页 (Ctrl+F)' : '搜索替换 (Ctrl+H)', () => {
    editor.trigger('toolbar', isReadOnly ? 'actions.find' : 'editor.action.startFindReplaceAction', null)
  }))
  const formatBtn = createToolbarButton(doc, ICONS.format, isReadOnly ? '只读模式不可格式化' : '格式化 (Shift+Alt+F)', () => {
    if (isReadOnly) return
    editor.trigger('toolbar', 'editor.action.formatDocument', null)
    editor.focus()
  })
  if (isReadOnly) formatBtn.disabled = true
  toolbarLeft.appendChild(formatBtn)

  toolbarLeft.appendChild(createSeparator(doc))

  const wrapBtn = createToolbarButton(doc, ICONS.wordWrap, '自动换行', () => {
    wordWrap = wordWrap === 'on' ? 'off' : 'on'
    editor.updateOptions({ wordWrap })
    wrapBtn.classList.toggle('active', wordWrap === 'on')
    editor.focus()
  })
  if (wordWrap === 'on') wrapBtn.classList.add('active')
  toolbarLeft.appendChild(wrapBtn)

  toolbarLeft.appendChild(createToolbarButton(doc, ICONS.fontDecrease, '缩小字号', () => {
    if (fontSize > 12) {
      fontSize--
      editor.updateOptions({ fontSize })
      editor.focus()
    }
  }))
  toolbarLeft.appendChild(createToolbarButton(doc, ICONS.fontIncrease, '放大字号', () => {
    if (fontSize < 24) {
      fontSize++
      editor.updateOptions({ fontSize })
      editor.focus()
    }
  }))

  const minimapBtn = createToolbarButton(doc, ICONS.minimap, '小地图', () => {
    minimapEnabled = !minimapEnabled
    editor.updateOptions({ minimap: { enabled: minimapEnabled } })
    minimapBtn.classList.toggle('active', minimapEnabled)
    editor.focus()
  })
  if (minimapEnabled) minimapBtn.classList.add('active')
  toolbarLeft.appendChild(minimapBtn)

  // --- Toolbar: Right info ---
  const cursorInfo = doc.createElement('span')
  cursorInfo.className = 'tb-info'
  toolbarRight.appendChild(cursorInfo)

  const langInfo = doc.createElement('span')
  langInfo.className = 'tb-info'
  langInfo.textContent = language
  toolbarRight.appendChild(langInfo)

  const encodingSelect = doc.createElement('select')
  encodingSelect.className = 'tb-select'
  encodingSelect.title = '切换文本解码编码'
  for (const opt of TEXT_CHARSET_OPTIONS) {
    const optEl = doc.createElement('option')
    optEl.value = opt.value
    optEl.textContent = opt.label
    encodingSelect.appendChild(optEl)
  }
  encodingSelect.value = currentCharset
  toolbarRight.appendChild(encodingSelect)

  const indentInfo = doc.createElement('span')
  indentInfo.className = 'tb-info'
  const model = editor.getModel()
  indentInfo.textContent = model?.getOptions().insertSpaces ? `Spaces: ${model.getOptions().tabSize}` : `Tab Size: ${model?.getOptions().tabSize}`
  toolbarRight.appendChild(indentInfo)

  // --- Statusbar ---
  const sbModified = doc.createElement('span')
  sbModified.className = 'sb-item'
  statusbarLeft.appendChild(sbModified)

  const sbCursor = doc.createElement('span')
  sbCursor.className = 'sb-item'
  statusbarRight.appendChild(sbCursor)

  const sbLang = doc.createElement('span')
  sbLang.className = 'sb-item'
  sbLang.textContent = language
  statusbarRight.appendChild(sbLang)

  const sbEncoding = doc.createElement('span')
  sbEncoding.className = 'sb-item'
  sbEncoding.textContent = currentCharset.toUpperCase()
  statusbarRight.appendChild(sbEncoding)

  const sbIndent = doc.createElement('span')
  sbIndent.className = 'sb-item'
  sbIndent.textContent = indentInfo.textContent
  statusbarRight.appendChild(sbIndent)

  let syncReadonlyView: (() => void) | null = null

  // --- Update statusbar ---
  function updateStatusbar() {
    const pos = editor.getPosition()
    const ln = pos?.lineNumber ?? 1
    const col = pos?.column ?? 1
    cursorInfo.textContent = `${ln}:${col}`
    sbCursor.textContent = `Ln ${ln}, Col ${col}`
    sbEncoding.textContent = currentCharset.toUpperCase()
    encodingSelect.value = currentCharset
    encodingSelect.disabled = !isReadOnly && state.isModified
    sbModified.textContent = isReadOnly
      ? '只读 (大文件禁止编辑)'
      : state.isModified ? '● 未保存' : '已保存'
  }

  encodingSelect.addEventListener('change', () => {
    const nextCharset = encodingSelect.value as TextCharset
    if (!currentRawChunk || (!isReadOnly && state.isModified)) {
      encodingSelect.value = currentCharset
      return
    }
    currentCharset = nextCharset
    const decoded = decodeRawChunk(currentRawChunk, currentCharset)
    if (rangeState) {
      rangeState = {
        ...rangeState,
        offset: decoded.offset,
        nextOffset: decoded.nextOffset,
        totalSize: decoded.totalSize,
        eof: decoded.eof,
      }
      syncReadonlyView?.()
    }
    if (isReadOnly) {
      editor.getModel()?.setValue(decoded.content)
    } else {
      suppressChangeEvent = true
      try {
        editor.getModel()?.setValue(decoded.content)
      } finally {
        suppressChangeEvent = false
      }
      state.isModified = false
      sdk.window.setTitle(getFileName(filePath!))
    }
    updateStatusbar()
  })

  // --- Read-only large file paging bar ---
  if (isReadOnly && rangeState) {
    readonlyBar.style.display = 'flex'
    const roLeft = doc.createElement('div')
    roLeft.className = 'ro-left'
    const roBadge = doc.createElement('span')
    roBadge.className = 'ro-badge'
    roBadge.textContent = '只读分页'
    const roInfo = doc.createElement('span')
    roInfo.className = 'ro-info'
    roLeft.appendChild(roBadge)
    roLeft.appendChild(roInfo)

    const roRight = doc.createElement('div')
    roRight.className = 'ro-right'

    const createRoBtn = (label: string, onClick: () => void) => {
      const btn = doc.createElement('button')
      btn.className = 'ro-btn'
      btn.textContent = label
      btn.addEventListener('click', (e) => {
        e.preventDefault()
        onClick()
      })
      return btn
    }

    const firstBtn = createRoBtn('首页', () => void loadPage('first'))
    const prevBtn = createRoBtn('上一页', () => void loadPage('prev'))
    const nextBtn = createRoBtn('下一页', () => void loadPage('next'))
    const tailBtn = createRoBtn('末尾', () => void loadPage('tail'))

    const jumpGroup = doc.createElement('div')
    jumpGroup.className = 'ro-input-group'
    const percentInput = doc.createElement('input')
    percentInput.type = 'number'
    percentInput.min = '0'
    percentInput.max = '100'
    percentInput.placeholder = '0-100'
    percentInput.className = 'ro-input'
    const percentUnit = doc.createElement('span')
    percentUnit.className = 'ro-unit'
    percentUnit.textContent = '%'
    const jumpBtn = createRoBtn('跳转', () => {
      const p = Number(percentInput.value)
      if (Number.isFinite(p)) void loadPage('percent', p)
    })
    percentInput.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') {
        const p = Number(percentInput.value)
        if (Number.isFinite(p)) void loadPage('percent', p)
      }
    })
    jumpGroup.appendChild(percentInput)
    jumpGroup.appendChild(percentUnit)
    jumpGroup.appendChild(jumpBtn)

    roRight.appendChild(firstBtn)
    roRight.appendChild(prevBtn)
    roRight.appendChild(nextBtn)
    roRight.appendChild(tailBtn)
    roRight.appendChild(jumpGroup)

    readonlyBar.appendChild(roLeft)
    readonlyBar.appendChild(roRight)

    const syncReadonlyBar = (errorMsg?: string) => {
      if (!rangeState) return
      if (rangeState.loading) {
        roInfo.textContent = '加载分片中...'
      } else if (errorMsg) {
        roInfo.textContent = `加载失败: ${errorMsg}`
      } else {
        const pct = Math.min(100, (rangeState.nextOffset / Math.max(1, rangeState.totalSize)) * 100).toFixed(1)
        roInfo.textContent = `${formatByteSize(rangeState.offset)} - ${formatByteSize(rangeState.nextOffset)} / ${formatByteSize(rangeState.totalSize)} (${pct}%)`
      }
      firstBtn.disabled = rangeState.loading || rangeState.offset === 0
      prevBtn.disabled = rangeState.loading || rangeState.offset === 0
      nextBtn.disabled = rangeState.loading || rangeState.eof
      tailBtn.disabled = rangeState.loading || rangeState.eof
      jumpBtn.disabled = rangeState.loading
      percentInput.disabled = rangeState.loading
    }

    const loadPage = async (action: 'first' | 'prev' | 'next' | 'tail' | 'percent', percent?: number) => {
      if (!rangeState || rangeState.loading || state.disposed) return
      let targetOffset = rangeState.offset
      let reqLimit = rangeState.limit
      let trimHead = false
      let trimTail = true
      let nextHistory = [...rangeState.historyOffsets]

      if (action === 'first') {
        targetOffset = 0
        nextHistory = []
      } else if (action === 'prev') {
        if (rangeState.offset <= 0) return
        if (nextHistory.length > 0) {
          targetOffset = nextHistory.pop()!
        } else {
          targetOffset = Math.max(0, rangeState.offset - rangeState.limit)
          reqLimit = rangeState.offset - targetOffset
          trimHead = targetOffset > 0
          trimTail = false
        }
      } else if (action === 'next') {
        if (rangeState.eof) return
        nextHistory.push(rangeState.offset)
        targetOffset = rangeState.nextOffset
      } else if (action === 'tail') {
        nextHistory = []
        targetOffset = -rangeState.limit
        trimHead = true
      } else if (action === 'percent') {
        const clamped = Math.max(0, Math.min(100, percent ?? 0))
        if (clamped >= 100) {
          nextHistory = []
          targetOffset = -rangeState.limit
          trimHead = true
        } else {
          nextHistory = []
          targetOffset = Math.floor((clamped / 100) * rangeState.totalSize)
          if (rangeState.totalSize > 0 && targetOffset >= rangeState.totalSize) {
            targetOffset = Math.max(0, rangeState.totalSize - rangeState.limit)
          }
          trimHead = targetOffset !== 0
        }
      }

      rangeState.loading = true
      syncReadonlyBar()
      pageAbort?.abort()
      pageAbort = new AbortController()
      try {
        const res = await sdk.fs.read(nodeId, filePath, {
          offset: targetOffset,
          limit: reqLimit,
          signal: pageAbort.signal,
        })
        if (state.disposed) return
        const raw = rawChunkFromResult(res, { trimHead, trimTail, fallbackTotalSize: rangeState.totalSize })
        currentRawChunk = raw
        const decoded = decodeRawChunk(raw, currentCharset)
        rangeState = {
          offset: decoded.offset,
          limit: rangeState.limit,
          nextOffset: decoded.nextOffset,
          totalSize: decoded.totalSize,
          eof: decoded.eof,
          historyOffsets: nextHistory,
          loading: false,
        }
        editor.getModel()?.setValue(decoded.content)
        editor.setPosition({ lineNumber: 1, column: 1 })
        editor.setScrollTop(0)
        syncReadonlyBar()
        updateStatusbar()
      } catch (err: any) {
        if (state.disposed || !rangeState) return
        rangeState.loading = false
        syncReadonlyBar(err?.message || '未知错误')
      }
    }

    syncReadonlyView = () => syncReadonlyBar()
    syncReadonlyBar()
  }

  editor.onDidChangeCursorPosition(() => updateStatusbar())
  updateStatusbar()
}

export function unmount(ctx: MountContext) {
  const state = editorStates.get(ctx.windowId)
  if (state) {
    state.disposed = true
    state.editor.dispose()
    editorStates.delete(ctx.windowId)
  }
  ctx.container.innerHTML = ''
}
