import { useState, useRef, useCallback, useEffect } from "react"
import { useTranslation } from 'react-i18next'
import FmEdit from "@/components/FmEdit"
import type { FmEditApi } from "@/components/FmEdit"
import {
  Save,
  X,
  FileCode,
  Edit3,
  FilePlus,
  Type,
} from "lucide-react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { useToast } from "@/hooks/use-toast"
import { WindowState, EditorTab, FileInfo } from "@/types"
import { useProcessStore, useSettingsStore, wrapStateRef, dragTabRef } from "@/stores"
import { useWindowStore } from "@/stores/windowStore"
import { useCurrentProcess } from "@/hooks/useCurrentProcess"
import { useEditorStore } from "./store"
import { TEXT_CHARSET_OPTIONS, type TextCharset } from "./rangeUtils"
import { getFileType } from "@/lib/utils"

interface EditorContentProps {
  win: WindowState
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

function EditorContent({ win }: EditorContentProps) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const fontSize = useSettingsStore((s) => s.fontSize)
  const editorTheme = useSettingsStore((s) => s.editorTheme)
  const setEditorTheme = useSettingsStore((s) => s.setEditorTheme)

  // Read editor state from process state
  const { procState: d } = useCurrentProcess(win.id)
  const tabs = (d.tabs || []) as EditorTab[]
  const activeTabIndex = (d.activeTabIndex as number) || 0
  const file = d.file as FileInfo | undefined
  const content = (d.content as string) || ""
  const isModified = (d.isModified as boolean) || false

  const [isEditingPath, setIsEditingPath] = useState(false)
  const [editFullPath, setEditFullPath] = useState("")
  const [jumpPercent, setJumpPercent] = useState("")
  const pathInputRef = useRef<HTMLInputElement>(null)
  const saveTimeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  const fmEditApiRef = useRef<FmEditApi | null>(null)

  // Get current tab state
  const currentTab = tabs[activeTabIndex]
  const isNewFile = currentTab?.isNew === true
  const isReadOnly = currentTab?.readOnly === true
  const rangeState = currentTab?.rangeState

  useEffect(() => {
    if (isReadOnly && isEditingPath) {
      setIsEditingPath(false)
    }
  }, [isReadOnly, isEditingPath])

  // Start editing path
  const startEditPath = useCallback(() => {
    const currentWin = useWindowStore.getState().windows.find(w => w.id === win.id)
    if (!currentWin) return
    const proc = useProcessStore.getState().getProcess(currentWin.pid)
    const wd = proc?.state as Record<string, any> | undefined
    const tab = (wd?.tabs as EditorTab[] | undefined)?.[wd?.activeTabIndex || 0]
    if (tab?.readOnly) return
    setEditFullPath((proc?.state as any)?.file?.path || "/Users/untitled.txt")
    setIsEditingPath(true)
    setTimeout(() => {
      pathInputRef.current?.focus()
      pathInputRef.current?.select()
    }, 50)
  }, [win.id])

  const cancelPathEdit = () => {
    setIsEditingPath(false)
  }

  // Handle save
  const handleSave = useCallback(async () => {
    const currentWin = useWindowStore.getState().windows.find(w => w.id === win.id)
    if (!currentWin) return
    const proc = useProcessStore.getState().getProcess(currentWin.pid)
    if (!proc) return
    const wd = proc.state as Record<string, any>
    const tab = (wd.tabs as EditorTab[])?.[wd.activeTabIndex || 0]
    if (tab?.readOnly) return
    const isNew = tab?.isNew === true

    if (isNew) {
      startEditPath()
    } else {
      const ok = await useEditorStore.getState().saveEditorContent(currentWin.id)
      if (ok) toast({ title: t('apps.editor.content.success'), description: t('apps.editor.content.saveSuccess') })
      else toast({ title: t('apps.editor.content.error'), description: t('apps.editor.content.saveFailed'), variant: "destructive" })
    }
  }, [win.id, startEditPath, toast])

  // Save with path
  const handleSaveWithPath = async () => {
    if (isReadOnly) return
    if (editFullPath.trim()) {
      useEditorStore.getState().updateFilePath(win.id, activeTabIndex, editFullPath.trim())
      const success = await useEditorStore.getState().saveEditorContent(win.id, editFullPath.trim())
      if (success) {
        setIsEditingPath(false)
        toast({ title: t('apps.editor.content.success'), description: t('apps.editor.content.saveSuccess') })
      } else {
        toast({ title: t('apps.editor.content.error'), description: t('apps.editor.content.saveFailed'), variant: "destructive" })
      }
    }
  }

  // Path blur auto-save
  const handlePathBlur = async () => {
    if (isReadOnly) {
      setIsEditingPath(false)
      return
    }
    if (editFullPath.trim() && editFullPath.trim() !== file?.path) {
      useEditorStore.getState().updateFilePath(win.id, activeTabIndex, editFullPath.trim())
      const success = await useEditorStore.getState().saveEditorContent(win.id, editFullPath.trim())
      if (success) {
        setIsEditingPath(false)
        toast({ title: t('apps.editor.content.success'), description: t('apps.editor.content.saveSuccess') })
      } else {
        toast({ title: t('apps.editor.content.error'), description: t('apps.editor.content.saveFailed'), variant: "destructive" })
      }
    } else if (editFullPath.trim() === file?.path) {
      setIsEditingPath(false)
    }
  }

  const handleToggleWrap = () => {
    const result = useEditorStore.getState().toggleWordWrap(win.id)
    if (result.ok) toast({ title: t('apps.editor.content.toggleWrap'), description: result.message })
    else toast({ title: t('apps.editor.content.notice'), description: result.message, variant: "destructive" })
  }

  // Handle application-level keyboard shortcuts
  useEffect(() => {
    const handleKeyDown = async (e: KeyboardEvent) => {
      const isMac = navigator.platform.toUpperCase().includes('MAC')
      const cmdOrCtrl = isMac ? e.metaKey : e.ctrlKey

      // Shift+Alt+F - Format
      if (e.shiftKey && e.altKey && e.key === 'f') {
        e.preventDefault()
        const currentWin = useWindowStore.getState().windows.find(w => w.id === win.id)
        const proc = currentWin ? useProcessStore.getState().getProcess(currentWin.pid) : undefined
        const wd = proc?.state as Record<string, any> | undefined
        const tab = (wd?.tabs as EditorTab[] | undefined)?.[wd?.activeTabIndex || 0]
        if (tab?.readOnly) {
          toast({ title: t('apps.editor.content.readOnlyBadge'), description: t('apps.editor.content.readOnlyHint'), variant: "destructive" })
          return
        }
        const result = await useEditorStore.getState().formatEditor(win.id)
        if (result.ok) {
          toast({ title: t('apps.editor.content.format'), description: result.message })
        } else {
          toast({ title: t('apps.editor.content.formatFailed'), description: result.message, variant: "destructive" })
        }
        return
      }

      // Cmd/Ctrl+N - New tab
      if (cmdOrCtrl && e.key === 'n') {
        e.preventDefault()
        useEditorStore.getState().addNewEditorTab(win.id)
        return
      }
    }

    document.addEventListener('keydown', handleKeyDown)
    return () => document.removeEventListener('keydown', handleKeyDown)
  }, [win.id, toast])

  return (
    <div className="flex flex-col h-full bg-gradient-to-b from-slate-50/50 to-white/30">
      {/* 标签页栏 */}
      {tabs.length > 0 && (
        <div className="flex items-center h-11 px-2 bg-white/40 backdrop-blur-2xl border-b border-slate-200/60 overflow-x-auto gap-1">
          {tabs.map((tab, index) => (
            <div
              key={tab.file.path + index}
              draggable
              onDragStart={(e) => {
                dragTabRef.current = { windowId: win.id, fromIndex: index }
                e.dataTransfer.effectAllowed = "move"
                e.dataTransfer.setData("text/plain", String(index))
              }}
              onDragOver={(e) => {
                e.preventDefault()
                e.dataTransfer.dropEffect = "move"
              }}
              onDrop={(e) => {
                e.preventDefault()
                const dragging = dragTabRef.current
                dragTabRef.current = null
                if (!dragging) return
                if (dragging.windowId !== win.id) return
                if (dragging.fromIndex === index) return
                useEditorStore.getState().reorderEditorTabs(win.id, dragging.fromIndex, index)
              }}
              onDragEnd={() => {
                dragTabRef.current = null
              }}
              onClick={() => useEditorStore.getState().switchEditorTab(win.id, index)}
              className={`group flex items-center gap-2 px-3 py-1.5 min-w-[6.25rem] max-w-[11.25rem] cursor-pointer rounded-lg transition-all duration-200 ${
                index === activeTabIndex
                  ? "bg-white shadow-sm text-slate-800 border border-slate-200/80"
                  : "bg-transparent text-slate-600 hover:bg-white/60 border border-transparent"
              }`}
            >
              <FileCode className={`h-3.5 w-3.5 flex-shrink-0 ${index === activeTabIndex ? "text-purple-500" : "text-slate-400"}`} />
              <span className="text-xs font-medium truncate flex-1">{tab.file.name}</span>
              {tab.isNew && (
                <span className="px-1.5 py-0.5 text-[0.625rem] bg-blue-100 text-blue-600 rounded font-medium">{t('apps.editor.content.newBadge')}</span>
              )}
              {tab.readOnly && (
                <span className="px-1.5 py-0.5 text-[0.625rem] bg-amber-100 text-amber-700 rounded font-medium flex-shrink-0">{t('apps.editor.content.readOnlyBadge')}</span>
              )}
              {tab.isModified && !tab.isNew && !tab.readOnly && (
                <span className="w-2 h-2 rounded-full bg-amber-400 flex-shrink-0 shadow-sm" />
              )}
              <button
                onClick={(e) => { e.stopPropagation(); useEditorStore.getState().closeEditorTab(win.id, index) }}
                className="opacity-0 group-hover:opacity-100 hover:bg-slate-200/80 rounded p-0.5 transition-all"
              >
                <X className="h-3 w-3" />
              </button>
            </div>
          ))}
          <button
            onClick={() => useEditorStore.getState().addNewEditorTab(win.id)}
            className="flex items-center justify-center w-7 h-7 rounded-lg hover:bg-white/60 text-slate-400 hover:text-slate-600 transition-all"
            title={t('apps.editor.content.newFile')}
          >
            <FilePlus className="h-4 w-4" />
          </button>
        </div>
      )}

      {/* 路径栏 */}
      <div className="flex items-center h-12 px-4 bg-white/60 backdrop-blur-xl border-b border-slate-200/60 gap-3">
        <div className="flex items-center justify-center w-8 h-8 rounded-lg bg-purple-100 flex-shrink-0">
          <FileCode className="h-4 w-4 text-purple-600" />
        </div>

        {isEditingPath ? (
          <div className="flex items-center gap-2 flex-1 min-w-0">
            <Input
              ref={pathInputRef}
              value={editFullPath}
              onChange={(e) => setEditFullPath(e.target.value)}
              className="h-8 text-sm bg-white border-slate-200 flex-1 font-mono"
              placeholder={t('apps.editor.content.enterFullPath')}
              onKeyDown={(e) => {
                if (e.key === "Enter") handleSaveWithPath()
                if (e.key === "Escape") cancelPathEdit()
              }}
              onBlur={handlePathBlur}
            />
            <Button
              size="sm"
              onClick={handleSaveWithPath}
              className="h-8 px-3 bg-purple-500 hover:bg-purple-600 text-white"
            >
              <Save className="h-3.5 w-3.5 mr-1.5" />
              {t('apps.editor.content.save')}
            </Button>
            <Button
              size="sm"
              variant="ghost"
              className="h-8 w-8 p-0 hover:bg-red-100 hover:text-red-600"
              onClick={cancelPathEdit}
            >
              <X className="h-4 w-4" />
            </Button>
          </div>
        ) : (
          <>
            <div
              className={`flex-1 min-w-0 group ${isReadOnly ? "cursor-default" : "cursor-pointer"}`}
              onClick={isReadOnly ? undefined : startEditPath}
              title={isReadOnly ? t('apps.editor.content.readOnlyHint') : t('apps.editor.content.clickToEditPath')}
            >
              <div className="flex items-center gap-2">
                <span className="text-sm font-medium text-slate-800 truncate">
                  {file?.path || t('apps.editor.content.unsaved')}
                </span>
                {isReadOnly ? (
                  <span className="px-1.5 py-0.5 text-[0.6875rem] bg-amber-100 text-amber-700 border border-amber-200 rounded font-medium flex-shrink-0">
                    {t('apps.editor.content.readOnlyBadge')}
                  </span>
                ) : (
                  <Edit3 className="h-3.5 w-3.5 text-slate-400 opacity-0 group-hover:opacity-100 transition-opacity" />
                )}
              </div>
            </div>

            <div className="flex items-center gap-1.5 flex-shrink-0">
              <Button
                size="sm"
                onClick={handleSave}
                disabled={isReadOnly}
                title={isReadOnly ? t('apps.editor.content.readOnlyHint') : undefined}
                className={`h-8 px-3 rounded-lg transition-all ${
                  isReadOnly
                    ? "bg-slate-100 text-slate-400 cursor-not-allowed opacity-60"
                    : isModified || isNewFile
                      ? "bg-purple-500 hover:bg-purple-600 text-white shadow-sm"
                      : "bg-slate-100 hover:bg-slate-200 text-slate-600"
                }`}
              >
                <Save className="h-3.5 w-3.5 mr-1.5" />
                {t('apps.editor.content.save')}
              </Button>
              <Button
                size="sm"
                variant="ghost"
                className="h-8 w-8 p-0 hover:bg-slate-100"
                onClick={handleToggleWrap}
                title={t('apps.editor.content.toggleWordWrap')}
              >
                <Type className="h-4 w-4" />
              </Button>
              <Button
                size="sm"
                variant="ghost"
                className="h-8 w-8 p-0 hover:bg-slate-100"
                onClick={() => setEditorTheme(editorTheme === "vs" ? "vs-dark" : "vs")}
                title={t(editorTheme === "vs" ? 'apps.editor.content.switchToDarkTheme' : 'apps.editor.content.switchToLightTheme')}
              >
                {editorTheme === "vs" ? (
                  <div className="h-4 w-4 bg-black rounded-sm" />
                ) : (
                  <div className="h-4 w-4 bg-white border border-gray-300 rounded-sm" />
                )}
              </Button>
            </div>
          </>
        )}
      </div>

      {isReadOnly && rangeState && (
        <div className="px-4 py-1.5 bg-amber-50/95 border-b border-amber-200/80 flex flex-wrap items-center justify-between gap-2 text-xs text-amber-900">
          <div className="flex items-center gap-2 min-w-0">
            <span className="font-medium text-amber-800">{t('apps.editor.content.readOnlyHint')}</span>
            <span className="text-amber-400">|</span>
            <span className="font-mono text-amber-700 truncate">
              {rangeState.loading
                ? t('apps.editor.content.loadingPage')
                : `${formatByteSize(rangeState.offset)} - ${formatByteSize(rangeState.nextOffset)} / ${formatByteSize(rangeState.totalSize)} (${Math.min(100, (rangeState.nextOffset / Math.max(1, rangeState.totalSize)) * 100).toFixed(1)}%)`}
            </span>
          </div>
          <div className="flex items-center gap-1.5 flex-shrink-0">
            <Button
              size="sm"
              variant="outline"
              className="h-6 px-2 text-xs border-amber-300 bg-white/80 hover:bg-amber-100 text-amber-900"
              disabled={rangeState.loading || rangeState.offset === 0}
              onClick={() => useEditorStore.getState().loadEditorRange(win.id, 'first')}
            >
              {t('apps.editor.content.firstPage')}
            </Button>
            <Button
              size="sm"
              variant="outline"
              className="h-6 px-2 text-xs border-amber-300 bg-white/80 hover:bg-amber-100 text-amber-900"
              disabled={rangeState.loading || rangeState.offset === 0}
              onClick={() => useEditorStore.getState().loadEditorRange(win.id, 'prev')}
            >
              {t('apps.editor.content.prevPage')}
            </Button>
            <Button
              size="sm"
              variant="outline"
              className="h-6 px-2 text-xs border-amber-300 bg-white/80 hover:bg-amber-100 text-amber-900"
              disabled={rangeState.loading || rangeState.eof}
              onClick={() => useEditorStore.getState().loadEditorRange(win.id, 'next')}
            >
              {t('apps.editor.content.nextPage')}
            </Button>
            <Button
              size="sm"
              variant="outline"
              className="h-6 px-2 text-xs border-amber-300 bg-white/80 hover:bg-amber-100 text-amber-900"
              disabled={rangeState.loading || rangeState.eof}
              onClick={() => useEditorStore.getState().loadEditorRange(win.id, 'tail')}
            >
              {t('apps.editor.content.tailPage')}
            </Button>
            <div className="flex items-center gap-1 ml-1">
              <Input
                type="number"
                min={0}
                max={100}
                value={jumpPercent}
                onChange={(e) => setJumpPercent(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    const p = Number(jumpPercent)
                    if (Number.isFinite(p)) {
                      useEditorStore.getState().loadEditorRange(win.id, 'percent', p)
                    }
                  }
                }}
                placeholder={t('apps.editor.content.percentPlaceholder')}
                className="h-6 w-14 px-1.5 text-xs bg-white border-amber-300 font-mono"
              />
              <span className="text-amber-700">%</span>
              <Button
                size="sm"
                variant="outline"
                className="h-6 px-2 text-xs border-amber-300 bg-white/80 hover:bg-amber-100 text-amber-900"
                disabled={rangeState.loading || jumpPercent.trim() === ''}
                onClick={() => {
                  const p = Number(jumpPercent)
                  if (Number.isFinite(p)) {
                    useEditorStore.getState().loadEditorRange(win.id, 'percent', p)
                  }
                }}
              >
                {t('apps.editor.content.jumpTo')}
              </Button>
            </div>
          </div>
        </div>
      )}

      {/* 编辑器主体 */}
      <div className="flex-1 relative overflow-hidden">
        <FmEdit
          value={content}
          onChange={(value) => useEditorStore.getState().updateEditorContent(win.id, value)}
          language={file ? getFileType(file.name) : "plaintext"}
          theme={editorTheme as 'vs' | 'vs-dark'}
          fontSize={fontSize}
          wordWrap={wrapStateRef[win.id] ?? true}
          readOnly={isReadOnly}
          onSave={() => handleSave()}
          onBlur={() => {
            if (saveTimeoutRef.current) clearTimeout(saveTimeoutRef.current)
            saveTimeoutRef.current = setTimeout(() => {
              const currentWin = useWindowStore.getState().windows.find(w => w.id === win.id)
              if (!currentWin) return
              const proc = useProcessStore.getState().getProcess(currentWin.pid)
              if (!proc) return
              const wd = proc.state as Record<string, any>
              const tab = (wd.tabs as EditorTab[])?.[wd.activeTabIndex || 0]
              if (tab && !tab.isNew && !tab.readOnly && wd.isModified) {
                useEditorStore.getState().saveEditorContent(currentWin.id)
              }
            }, 500)
          }}
          onMount={(api) => {
            fmEditApiRef.current = api
            wrapStateRef[win.id] = true
          }}
        />
      </div>

      {/* 状态栏 */}
      <div className="h-7 px-4 bg-slate-100/80 backdrop-blur-xl border-t border-slate-200/60 flex items-center justify-between text-xs">
        <div className="flex items-center gap-4">
          <div className="flex items-center gap-1.5">
            {isReadOnly ? (
              <>
                <span className="w-2 h-2 rounded-full bg-amber-400" />
                <span className="text-amber-600 font-medium">{t('apps.editor.content.readOnlyStatus')}</span>
              </>
            ) : isNewFile ? (
              <>
                <span className="w-2 h-2 rounded-full bg-blue-400 animate-pulse" />
                <span className="text-blue-600 font-medium">{t('apps.editor.content.newFileStatus')}</span>
              </>
            ) : isModified ? (
              <>
                <span className="w-2 h-2 rounded-full bg-amber-400" />
                <span className="text-amber-600">{t('apps.editor.content.unsavedStatus')}</span>
              </>
            ) : (
              <>
                <span className="w-2 h-2 rounded-full bg-emerald-400" />
                <span className="text-emerald-600">{t('apps.editor.content.savedStatus')}</span>
              </>
            )}
          </div>
          <span className="text-slate-400">|</span>
          <span className="text-slate-500">
            {t('apps.editor.content.fileCount', { count: tabs.length })}
          </span>
        </div>
        <div className="flex items-center gap-4 text-slate-500">
          <span className="px-2 py-0.5 bg-slate-200/60 rounded text-[0.6875rem] font-medium">
            {file ? getFileType(file.name).toUpperCase() : "TXT"}
          </span>
          <select
            value={(currentTab?.charset as TextCharset) || 'utf-8'}
            disabled={isNewFile || (isModified && !isReadOnly)}
            onChange={(e) => { void useEditorStore.getState().setEditorCharset(win.id, e.target.value as TextCharset) }}
            className="bg-transparent border border-slate-200/80 rounded px-1.5 py-0.5 text-xs text-slate-600 focus:outline-none focus:border-purple-400 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer"
          >
            {TEXT_CHARSET_OPTIONS.map((opt) => (
              <option key={opt.value} value={opt.value}>{opt.label}</option>
            ))}
          </select>
          <span>{t('apps.editor.content.fontSize', { size: fontSize })}</span>
        </div>
      </div>
    </div>
  )
}

export default EditorContent
