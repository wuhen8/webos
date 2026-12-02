import { fsService } from '@/lib/services'
import i18n from '@/i18n'
import type { AppConfig, EditorTab } from '@/types'
import { decodeRawChunk, rawChunkFromReadResult, setRawChunkCache } from './rangeUtils'

const LARGE_FILE_THRESHOLD = 8 * 1024 * 1024 // 8MB threshold for editable vs paged read-only mode
const LARGE_FILE_PAGE_SIZE = 256 * 1024     // 256KB per page for smooth DOM line rendering

function buildReadOnlyRangeTab(
  nodeId: string,
  file: any,
  res: Awaited<ReturnType<typeof fsService.read>>,
): EditorTab {
  const raw = rawChunkFromReadResult(res, { trimTail: true, fallbackTotalSize: file.size ?? res.totalSize ?? 0 })
  setRawChunkCache(nodeId, file.path, raw)
  const decoded = decodeRawChunk(raw)
  return {
    file,
    content: decoded.content,
    isModified: false,
    readOnly: true,
    charset: decoded.charset,
    rangeState: {
      offset: decoded.offset,
      limit: LARGE_FILE_PAGE_SIZE,
      nextOffset: decoded.nextOffset,
      totalSize: decoded.totalSize,
      eof: decoded.eof,
      historyOffsets: [],
    },
  }
}

async function readEditorTabData(nodeId: string, file: any): Promise<EditorTab> {
  if ((file.size || 0) > LARGE_FILE_THRESHOLD) {
    const res = await fsService.read(nodeId, file.path, {
      offset: 0,
      limit: LARGE_FILE_PAGE_SIZE,
    })
    return buildReadOnlyRangeTab(nodeId, file, res)
  }

  const res = await fsService.read(nodeId, file.path)
  if (res.data.byteLength > LARGE_FILE_THRESHOLD) {
    return buildReadOnlyRangeTab(nodeId, file, {
      ...res,
      data: res.data.subarray(0, LARGE_FILE_PAGE_SIZE),
      nextOffset: LARGE_FILE_PAGE_SIZE,
      eof: false,
    })
  }

  const raw = rawChunkFromReadResult(res, { fallbackTotalSize: file.size ?? res.totalSize ?? 0 })
  setRawChunkCache(nodeId, file.path, raw)
  const decoded = decodeRawChunk(raw)
  return {
    file,
    content: decoded.content,
    isModified: false,
    readOnly: false,
    charset: decoded.charset,
  }
}

export const manifest: AppConfig = {
  id: 'editor',
  name: 'i18n:apps.editor.name',
  icon: 'FileCode',
  gradient: 'from-purple-400 to-purple-600',
  shadow: 'shadow-purple-500/30',
  defaultSize: { width: 900, height: 650 },
  defaultPosition: { xOffset: 100, yOffset: 80 },
  singleton: false,
  showInDock: false,
  dockOrder: 2,
  menus: [
    {
      label: 'i18n:apps.editor.menu.file',
      items: [
        { label: 'i18n:apps.editor.menu.save', shortcut: '⌘S', action: 'save' },
      ],
    },
    {
      label: 'i18n:apps.editor.menu.edit',
      items: [
        { label: 'i18n:apps.editor.menu.undo', shortcut: '⌘Z', action: 'undo' },
        { label: 'i18n:apps.editor.menu.redo', shortcut: '⇧⌘Z', action: 'redo', dividerAfter: true },
        { label: 'i18n:apps.editor.menu.cut', shortcut: '⌘X', action: 'cut' },
        { label: 'i18n:apps.editor.menu.copy', shortcut: '⌘C', action: 'copy' },
        { label: 'i18n:apps.editor.menu.paste', shortcut: '⌘V', action: 'paste' },
        { label: 'i18n:apps.editor.menu.selectAll', shortcut: '⌘A', action: 'selectAll' },
      ],
    },
  ],
  fileAssociations: [
    {
      extensions: [
        '.txt', '.js', '.jsx', '.ts', '.tsx', '.json', '.py', '.go', '.java',
        '.cpp', '.c', '.h', '.css', '.html', '.xml', '.sql', '.sh', '.yaml',
        '.yml', '.toml', '.ini', '.conf', '.cfg', '.env', '.log', '.csv',
        '.rs', '.rb', '.php', '.swift', '.kt', '.scala', '.lua', '.r',
        '.pl', '.dockerfile', '.makefile','.md', '.gitignore',
        '.vlist', '.alist', '.m3u',
      ],
      label: 'i18n:apps.editor.fileAssociationLabel',
      icon: 'FileCode',
    },
  ],
  openFile: async (file, ctx) => {
    const nodeId = file.nodeId || 'local_1'

    // Check for existing editor window
    const existing = ctx.findWindow(w => w.type === 'editor')

    if (existing) {
      const appData = ctx.getAppData(existing.id)
      const tabs = (appData.tabs || []) as EditorTab[]
      const existingTabIndex = tabs.findIndex((t: EditorTab) => t.file.path === file.path)

      if (existingTabIndex >= 0) {
        // File already open — switch to that tab
        ctx.updateAppData(existing.id, {
          activeTabIndex: existingTabIndex,
          file: tabs[existingTabIndex]?.file,
          content: tabs[existingTabIndex]?.content,
        })
        ctx.activateWindow(existing.id)
        return { ok: true }
      }

      // Add new tab to existing window
      try {
        const newTab = await readEditorTabData(nodeId, file)
        const newTabs = [...tabs, newTab]
        ctx.updateAppData(existing.id, {
          tabs: newTabs,
          activeTabIndex: newTabs.length - 1,
          file,
          content: newTab.content,
        })
        ctx.updateWindowTitle(existing.id, i18n.t('apps.editor.store.titleMultiple', { count: newTabs.length }))
        ctx.activateWindow(existing.id)
        return { ok: true }
      } catch {
        return { ok: false, message: i18n.t('apps.editor.manifest.loadFailed') }
      }
    }

    // No existing editor — create new window
    try {
      const firstTab = await readEditorTabData(nodeId, file)
      ctx.createWindow({
        type: 'editor',
        title: file.name,
        appData: {
          file, content: firstTab.content, isModified: false,
          tabs: [firstTab],
          activeTabIndex: 0,
        },
      })
      return { ok: true }
    } catch {
      return { ok: false, message: i18n.t('apps.editor.manifest.loadFailed') }
    }
  },
}
