import { useEffect, useRef, useState } from "react"
import { useTranslation } from 'react-i18next'
import { AnimatePresence } from "framer-motion"
import { useHotkeys } from "@/hooks/useHotkeys"
import { useKeyboardDispatcher } from "@/hooks/useKeyboardDispatcher"
import { AlertTriangle, Upload } from "lucide-react"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { renderAppContent } from "@/config/componentRegistry"
import { loadAppOverrides, syncInstalledApps } from "@/config/appRegistry"
import { dispatchMenuAction } from "@/config/actionRegistry"
import { desktopContextMenu } from "@/config/contextMenus"
import ContextMenuRenderer from "@/components/ContextMenuRenderer"
import { ProgressDialog } from "@/components/ProgressDialog"
import { fsApi } from "@/lib/storageApi"
import { useTaskStore } from "@/stores/taskStore"
import { scanDataTransfer, resolveTargetDir } from "@/utils/uploadScanner"
import { toast } from "@/hooks/use-toast"
import { useDesktopStore } from "@/stores/desktopStore"
import { useDesktopLayoutStore } from "@/stores/desktopLayoutStore"
import { useFileManagerStore } from "@/apps/file-manager/store"
import { fsService } from "@/lib/services"

import '@/lib/services'  // Register all service message handlers before WS connects
import { initGlobalSync, destroyGlobalSync } from '@/lib/dataSync'

import Window from "@/components/Window"
import TopMenuBar from "@/components/TopMenuBar"
import Dock from "@/components/Dock"
import LoginScreen from "@/components/LoginScreen"
import SpotlightSearch from "@/components/SpotlightSearch"
import Launchpad from "@/components/Launchpad"
import type { ContextMenuItemConfig } from "@/types"

import { useAuthStore, useSettingsStore, useUIStore, useWindowStore, useWebSocketStore } from "@/stores"
import { useProgressDialogStore } from "@/stores/progressDialogStore"
import i18n from '@/i18n'
import GlobalMusicPlayer from "@/apps/music-player/GlobalMusicPlayer"
import { UnifiedDesktop } from "@/components/desktop/UnifiedDesktop"

function App() {
  const authPhase = useAuthStore((s) => s.authPhase)
  const locale = useSettingsStore((s) => s.locale)
  const { t } = useTranslation()

  const wsConnect = useWebSocketStore((s) => s.connect)
  const wsDisconnect = useWebSocketStore((s) => s.disconnect)
  const wsConnected = useWebSocketStore((s) => s.connected)

  const wallpaperUrl = useSettingsStore((s) => s.wallpaperUrl)
  const loadSettings = useSettingsStore((s) => s.loadSettings)
  const refreshReadonlySettings = useSettingsStore((s) => s.refreshReadonlySettings)

  const globalMenu = useUIStore((s) => s.globalMenu)
  const openGlobalMenu = useUIStore((s) => s.openGlobalMenu)
  const closeGlobalMenu = useUIStore((s) => s.closeGlobalMenu)
  const incrementClearSelection = useUIStore((s) => s.incrementClearSelection)
  const confirmDialog = useUIStore((s) => s.confirmDialog)
  const closeConfirm = useUIStore((s) => s.closeConfirm)
  const spotlightOpen = useUIStore((s) => s.spotlightOpen)
  const setSpotlightOpen = useUIStore((s) => s.setSpotlightOpen)
  const launchpadOpen = useUIStore((s) => s.launchpadOpen)
  const setLaunchpadOpen = useUIStore((s) => s.setLaunchpadOpen)

  const progressDialogState = useProgressDialogStore((s) => s.state)

  const windows = useWindowStore((s) => s.windows)
  const openWebviewWindow = useWindowStore((s) => s.openWebviewWindow)

  const menuRef = useRef<HTMLDivElement>(null)

  // Central keyboard dispatcher — single document listener for all shortcuts
  useKeyboardDispatcher()

  // System-level hotkeys (Layer 1) — registered into the dispatcher
  useHotkeys()

  // Load settings once WebSocket is connected (or from localStorage immediately)
  useEffect(() => {
    loadSettings()
  }, [loadSettings, wsConnected])

  useEffect(() => {
    if (wsConnected) {
      void refreshReadonlySettings()
    }
  }, [refreshReadonlySettings, wsConnected])

  useEffect(() => {
    void i18n.changeLanguage(locale)
  }, [locale])

  // Load app overrides when authenticated and WebSocket is connected
  useEffect(() => {
    if (authPhase === 'authenticated' && wsConnected) {
      loadAppOverrides()
      syncInstalledApps()
    }
  }, [authPhase, wsConnected])

  // WebSocket lifecycle: connect when checking or authenticated, disconnect when unauthenticated
  useEffect(() => {
    if (authPhase === 'unauthenticated') {
      wsDisconnect()
    } else {
      wsConnect()
    }
  }, [authPhase, wsConnect, wsDisconnect])

  // Initialize global data synchronization when WebSocket is connected
  // 只订阅全局性的频道（存储节点、侧边栏配置）
  // 其他频道由各个组件按需订阅
  useEffect(() => {
    if (wsConnected) {
      initGlobalSync()
    } else {
      destroyGlobalSync()
    }
  }, [wsConnected])

  // Global menu position correction
  useEffect(() => {
    if (!globalMenu || !menuRef.current) return
    const rect = menuRef.current.getBoundingClientRect()
    const padding = 8
    const maxLeft = window.innerWidth - rect.width - padding
    const maxTop = window.innerHeight - rect.height - padding
    const newX = Math.max(padding, Math.min(globalMenu.x, Math.max(padding, maxLeft)))
    const newY = Math.max(padding, Math.min(globalMenu.y, Math.max(padding, maxTop)))
    if (newX !== globalMenu.x || newY !== globalMenu.y) {
      openGlobalMenu({ ...globalMenu, x: newX, y: newY })
    }
  }, [globalMenu, openGlobalMenu])

  const desktopFileInputRef = useRef<HTMLInputElement>(null)
  const desktopFolderInputRef = useRef<HTMLInputElement>(null)
  const [isDesktopDragging, setIsDesktopDragging] = useState(false)

  const handleDesktopUploadBatch = async (
    items: Array<{ file: File; relativePath?: string }>,
    emptyDirs?: string[]
  ) => {
    const activeNodeId = 'local_1'
    const basePath = '~/Desktop'
    if (!items.length && (!emptyDirs || !emptyDirs.length)) return

    if (emptyDirs && emptyDirs.length > 0) {
      for (const emptyDir of emptyDirs) {
        const { targetDir, fileName: dirName } = resolveTargetDir(basePath, emptyDir)
        if (dirName) {
          try {
            await fsApi.mkdir(activeNodeId, targetDir, dirName)
          } catch {}
        }
      }
    }

    if (!items.length) return

    const totalBytes = items.reduce((acc, it) => acc + (it.file.size || 0), 0)
    const taskId = `upload-desktop-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
    const upsertTask = useTaskStore.getState().upsertTask

    const firstSegments = new Set(
      items.map((it) => {
        const rel = it.relativePath || (it.file as any).webkitRelativePath || ''
        return rel.replace(/\\/g, '/').split('/')[0]
      }).filter(Boolean)
    )
    const isSingleFolder = firstSegments.size === 1 && items.some(it => (it.relativePath || (it.file as any).webkitRelativePath || '').includes('/'))
    const folderName = isSingleFolder ? Array.from(firstSegments)[0] : ''
    const title = isSingleFolder
      ? `上传文件夹 ${folderName}`
      : (items.length === 1 ? `上传 ${items[0].file.name}` : `上传 ${items.length} 个文件`)

    const makeTask = (overrides: Partial<import('@/stores/taskStore').BackgroundTask>) => ({
      id: taskId,
      type: 'upload',
      title,
      status: 'running' as const,
      message: '',
      createdAt: Date.now(),
      progress: 0,
      bytesCurrent: 0,
      bytesTotal: totalBytes,
      itemCurrent: 0,
      itemTotal: items.length,
      ...overrides,
    })
    upsertTask(makeTask({}))

    const loadedBytesPerFile = new Array(items.length).fill(0)
    let completedCount = 0
    let failedCount = 0

    const updateBatchProgress = () => {
      const currentTotalLoaded = loadedBytesPerFile.reduce((a, b) => a + b, 0)
      const progress = totalBytes > 0 ? currentTotalLoaded / totalBytes : completedCount / items.length
      upsertTask(
        makeTask({
          progress: Math.min(1, Math.max(0, progress)),
          bytesCurrent: currentTotalLoaded,
          itemCurrent: completedCount,
        })
      )
    }

    const CONCURRENCY = 3
    let nextIndex = 0
    const uploadWorker = async (): Promise<void> => {
      while (nextIndex < items.length) {
        const i = nextIndex++
        const item = items[i]
        const relPath = item.relativePath || (item.file as any).webkitRelativePath || item.file.name
        const { targetDir, fileName } = resolveTargetDir(basePath, relPath)
        const file = item.file

        const onFileProgress = (loaded: number) => {
          loadedBytesPerFile[i] = loaded
          updateBatchProgress()
        }

        try {
          if (fsApi.isChunkedUpload(file)) {
            await fsApi.uploadChunked(activeNodeId, targetDir, file, undefined, onFileProgress, fileName)
          } else {
            let directUploaded = false
            const uploadPath = targetDir.endsWith('/') ? targetDir + fileName : targetDir + '/' + fileName
            try {
              const presignUrl = await fsApi.presign(activeNodeId, uploadPath, 'PUT')
              if (presignUrl) {
                await new Promise<void>((resolve, reject) => {
                  const xhr = new XMLHttpRequest()
                  xhr.open('PUT', presignUrl)
                  xhr.upload.onprogress = (e) => {
                    if (e.lengthComputable) onFileProgress(e.loaded)
                  }
                  xhr.onload = () => xhr.status >= 200 && xhr.status < 300 ? resolve() : reject(new Error(`HTTP ${xhr.status}`))
                  xhr.onerror = () => reject(new Error('Network error'))
                  xhr.send(file)
                })
                directUploaded = true
              }
            } catch {}
            if (!directUploaded) {
              await fsApi.upload(activeNodeId, targetDir, file, onFileProgress, fileName)
            }
          }
          loadedBytesPerFile[i] = file.size
          completedCount++
          updateBatchProgress()
        } catch (err) {
          failedCount++
          console.error('Desktop upload failed:', relPath, err)
        }
      }
    }

    const runners = Array.from({ length: Math.min(CONCURRENCY, items.length) }, () => uploadWorker())
    await Promise.all(runners)

    if (failedCount === 0) {
      upsertTask(
        makeTask({
          status: 'success',
          progress: 1,
          bytesCurrent: totalBytes,
          itemCurrent: items.length,
          doneAt: Date.now(),
        })
      )
    } else {
      upsertTask(
        makeTask({
          status: 'failed',
          message: `${failedCount} 个文件上传失败`,
          itemCurrent: completedCount,
          doneAt: Date.now(),
        })
      )
    }
  }

  // Desktop context menu action handler
  const handleDesktopActionWithItem = (action: string, menuItem?: ContextMenuItemConfig) => {
    closeGlobalMenu()
    if (action === 'desktop.newFolder') {
      const desktopFiles = useDesktopStore.getState().desktopFiles
      const baseName = t('apps.fileManager.actions.untitledFolder', { defaultValue: '未命名文件夹' })
      let name = baseName
      let index = 2
      while (desktopFiles.some(f => f.name === name)) {
        name = `${baseName} ${index++}`
      }
      fsApi.mkdir('local_1', '~/Desktop', name)
        .then(() => toast({ title: t('apps.fileManager.actions.createFolderSuccess', { defaultValue: '新建文件夹成功' }) }))
        .catch(err => toast({ title: t('apps.fileManager.actions.error', { defaultValue: '创建失败' }), description: String(err), variant: 'destructive' }))
    } else if (action === 'desktop.newFile') {
      const desktopFiles = useDesktopStore.getState().desktopFiles
      const baseName = t('apps.fileManager.actions.untitledFile', { defaultValue: '未命名文件' })
      let name = `${baseName}.txt`
      let index = 2
      while (desktopFiles.some(f => f.name === name)) {
        name = `${baseName} ${index++}.txt`
      }
      fsApi.createFile('local_1', '~/Desktop', name)
        .then(() => toast({ title: t('apps.fileManager.actions.createFileSuccess', { defaultValue: '新建文件成功' }) }))
        .catch(err => toast({ title: t('apps.fileManager.actions.error', { defaultValue: '创建失败' }), description: String(err), variant: 'destructive' }))
    } else if (action === 'desktop.paste') {
      const clipboard = useFileManagerStore.getState().clipboard
      if (clipboard && clipboard.files.length > 0) {
        const paths = clipboard.files.map(f => f.path)
        const op = clipboard.action === 'move'
          ? fsService.move(clipboard.sourceNodeId, paths, '~/Desktop', 'local_1')
          : fsService.copy(clipboard.sourceNodeId, paths, '~/Desktop', 'local_1')
        op.then(() => {
          if (clipboard.action === 'move') {
            useFileManagerStore.getState().setClipboard(null)
          }
          toast({ title: t('apps.fileManager.actions.success', { defaultValue: '粘贴成功' }) })
        }).catch(err => {
          toast({ title: t('apps.fileManager.actions.error', { defaultValue: '粘贴失败' }), description: String(err), variant: 'destructive' })
        })
      }
    } else if (action === 'desktop.refresh') {
      window.dispatchEvent(new CustomEvent('desktop:refresh'))
      toast({ title: t('context.desktop.refreshed', { defaultValue: '已刷新桌面' }) })
    } else if (action === 'desktop.cleanUp') {
      useDesktopLayoutStore.getState().cleanUpDesktop()
      toast({ title: t('context.desktop.cleanUp', { defaultValue: '已整理桌面' }) })
    } else if (action.startsWith('desktop.sort.')) {
      const sortField = action.replace('desktop.sort.', '') as 'name' | 'kind' | 'date' | 'size'
      useDesktopLayoutStore.getState().cleanUpDesktop(sortField)
      toast({ title: t('context.desktop.sortBy', { defaultValue: '已重新排序' }) })
    } else if (action === 'desktop.upload' || action === 'desktop.uploadFile') {
      desktopFileInputRef.current?.click()
    } else if (action === 'desktop.uploadFolder') {
      desktopFolderInputRef.current?.click()
    } else if (action === 'desktop.openWebview' && menuItem?.url) {
      openWebviewWindow(menuItem.url, menuItem.label || 'Webview')
    } else if (action === 'desktop.openUrl' && menuItem?.url) {
      window.open(menuItem.url, '_blank')
    } else if (action === 'desktop.addWidget') {
      // 通过自定义事件通知 WidgetLayer 添加小组件
      const widgetType = menuItem?.id?.replace('widget.', '')
      if (widgetType) {
        window.dispatchEvent(new CustomEvent('widget:add', { detail: { type: widgetType } }))
      }
    } else {
      dispatchMenuAction(action)
    }
  }

  // 动态替换右键菜单标签
  const getDesktopContextMenu = () => {
    return desktopContextMenu
  }

  const isLocked = authPhase !== 'authenticated'

  return (
    <div className="fixed inset-0 overflow-hidden">
      {/* 锁屏层 — 独立于桌面内容，不受 pointer-events-none 影响 */}
      {isLocked && <LoginScreen />}

      {/* 桌面内容层 — 锁屏时整体禁用交互 */}
      <div
        className={`absolute inset-0 ${isLocked ? 'pointer-events-none' : ''}`}
        onDragEnter={(e) => {
          const target = e.target as HTMLElement
          if (target.closest('.window-container')) return
          const isInternal = e.dataTransfer.types.includes('application/x-webos-files')
          const isExternal = e.dataTransfer.types.includes('Files')
          if (isInternal || isExternal) {
            e.preventDefault()
            if (isExternal && !isInternal) {
              setIsDesktopDragging(true)
            }
          }
        }}
        onDragOver={(e) => {
          const target = e.target as HTMLElement
          if (target.closest('.window-container')) return
          const isInternal = e.dataTransfer.types.includes('application/x-webos-files')
          const isExternal = e.dataTransfer.types.includes('Files')
          if (isInternal || isExternal) {
            e.preventDefault()
            e.dataTransfer.dropEffect = isInternal ? 'move' : 'copy'
          }
        }}
        onDragLeave={(e) => {
          const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
          if (e.clientX < rect.left || e.clientX > rect.right || e.clientY < rect.top || e.clientY > rect.bottom) {
            setIsDesktopDragging(false)
          }
        }}
        onDrop={async (e) => {
          setIsDesktopDragging(false)
          const target = e.target as HTMLElement
          if (target.closest('.window-container')) return

          // 1. 处理从文件管理器拖拽内部文件到桌面
          const rawWebos = e.dataTransfer.getData('application/x-webos-files')
          if (rawWebos) {
            e.preventDefault()
            try {
              const payload = JSON.parse(rawWebos) as { nodeId?: string; paths?: string[] }
              if (payload.paths && payload.paths.length > 0) {
                const toMove = payload.paths.filter(p => !p.startsWith('~/Desktop') && !p.endsWith('/Desktop/' + p.split('/').filter(Boolean).pop()))
                if (toMove.length > 0) {
                  await fsService.move(payload.nodeId || 'local_1', toMove, '~/Desktop', 'local_1')
                  toast({ title: t('apps.fileManager.actions.moveSuccess', { defaultValue: '已移动到桌面' }) })
                  window.dispatchEvent(new CustomEvent('desktop:refresh'))
                }
              }
            } catch (err: any) {
              toast({
                title: t('apps.fileManager.actions.error', { defaultValue: '移动失败' }),
                description: err?.message || String(err),
                variant: 'destructive',
              })
            }
            return
          }

          // 2. 处理外部文件上传
          if (e.dataTransfer && (e.dataTransfer.types.includes('Files') || e.dataTransfer.files?.length)) {
            e.preventDefault()
            const scanResult = await scanDataTransfer(e.dataTransfer)
            if (scanResult.files.length > 0 || scanResult.emptyDirs.length > 0) {
              await handleDesktopUploadBatch(scanResult.files, scanResult.emptyDirs)
            }
          }
        }}
        onContextMenu={(e) => {
          const target = e.target as HTMLElement
          const inWindow = target.closest('.window-container')
          const inContextMenu = target.closest('.context-menu-overlay')
          if (!inWindow && !inContextMenu) {
            e.preventDefault()
            const clipboard = useFileManagerStore.getState().clipboard
            openGlobalMenu({
              x: e.clientX,
              y: e.clientY,
              config: getDesktopContextMenu(),
              context: {
                clipboard,
                clipboardCount: clipboard?.files?.length ?? 0,
              },
              onAction: handleDesktopActionWithItem,
            })
          }
        }}
        onClick={(e) => {
          if (globalMenu) closeGlobalMenu()
          const target = e.target as HTMLElement
          const inWindow = target.closest('.window-container')
          const inContextMenu = target.closest('.context-menu-overlay')
          if (!inWindow && !inContextMenu) {
            incrementClearSelection()
          }
        }}
      >
        {/* 背景层 */}
        {wallpaperUrl?.startsWith('gradient:') ? (
          <div className={`absolute inset-0 bg-gradient-to-br ${wallpaperUrl.replace('gradient:', '')}`} />
        ) : wallpaperUrl ? (
          <div
            className="absolute inset-0"
            style={{
              backgroundImage: `url(${wallpaperUrl})`,
              backgroundSize: 'cover',
              backgroundPosition: 'center',
            }}
          />
        ) : (
          <div className="absolute inset-0 bg-gradient-to-br from-indigo-200 via-purple-200 to-pink-200" />
        )}
        <div className="absolute inset-0 bg-[url('data:image/svg+xml;base64,PHN2ZyB3aWR0aD0iMjAiIGhlaWdodD0iMjAiIHhtbG5zPSJodHRwOi8vd3d3LnczLm9yZy8yMDAwL3N2ZyI+PGNpcmNsZSBjeD0iMSIgY3k9IjEiIHI9IjEiIGZpbGw9InJnYmEoMjU1LDI1NSwyNTUsMC4wNSkiLz48L3N2Zz4=')] opacity-20"></div>

        {/* 统一桌面层 — 包含文件图标和小组件，z-[5] */}
        <UnifiedDesktop />

        {/* 窗口容器 — z-[20] 在桌面之上，菜单栏/Dock 之下 */}
        <div className="absolute inset-0 z-[20] overflow-hidden pointer-events-none">
          <AnimatePresence>
            {windows.map((win) => (
              <Window key={win.id} window={win}>
                {renderAppContent({ win })}
              </Window>
            ))}
          </AnimatePresence>
        </div>

        {/* 全局音乐播放 — 不依赖窗口生命周期 */}
        <GlobalMusicPlayer />

        {/* Dock 栏 */}
        <Dock />

        {/* macOS 风格顶部菜单栏 */}
        <TopMenuBar />

        {globalMenu && (
          <>
            <div
              className="fixed inset-0 z-[9998] bg-transparent context-menu-overlay"
              onClick={() => closeGlobalMenu()}
              onContextMenu={(e) => {
                e.preventDefault()
                closeGlobalMenu()
              }}
            />
            <div
              ref={menuRef}
              className="fixed z-[9999] min-w-[13.75rem] animate-in fade-in-0 zoom-in-95 duration-150"
              style={{ left: globalMenu.x, top: globalMenu.y }}
              onClick={(e) => e.stopPropagation()}
            >
              <div className="absolute inset-0 bg-white/60 backdrop-blur-2xl backdrop-saturate-150 rounded-xl" />
              <div className="absolute inset-0 bg-gradient-to-b from-white/40 to-white/10 rounded-xl" />
              <div className="absolute inset-0 rounded-xl shadow-[0_10px_40px_-10px_rgba(0,0,0,0.2),0_0_0_0.5px_rgba(0,0,0,0.05),inset_0_0.5px_0_rgba(255,255,255,0.8)]" />
              <div className="relative py-1.5 px-1.5">
                <ContextMenuRenderer
                  config={globalMenu.config}
                  context={globalMenu.context}
                  onAction={globalMenu.onAction}
                />
              </div>
            </div>
          </>
        )}

        {/* Spotlight 搜索 */}
        <SpotlightSearch open={spotlightOpen} onClose={() => setSpotlightOpen(false)} />

        {/* 启动台 */}
        <Launchpad open={launchpadOpen} onClose={() => setLaunchpadOpen(false)} />

        {/* 全局进度对话框 */}
        {progressDialogState && (
          <ProgressDialog
            open={progressDialogState.open}
            title={progressDialogState.title}
            message={progressDialogState.message}
            progress={progressDialogState.progress}
            cancellable={progressDialogState.cancellable}
            onCancel={progressDialogState.onCancel}
          />
        )}

        {/* 全局确认弹窗 */}
        <Dialog open={!!confirmDialog} onOpenChange={(open) => !open && closeConfirm()}>
          <DialogContent
            showClose={false}
            showOverlay={false}
            draggable
            className="max-w-[17.5rem] p-0 border-0 gap-0"
          >
            <div className="relative px-5 pt-5 pb-4 select-none">
              <div className="flex justify-center mb-3 pointer-events-none">
                <div className="w-14 h-14 rounded-2xl bg-gradient-to-b from-slate-100 to-slate-200 shadow-[0_2px_8px_rgba(0,0,0,0.1),inset_0_1px_0_rgba(255,255,255,0.8)] flex items-center justify-center">
                  {confirmDialog?.icon || <AlertTriangle className="h-7 w-7 text-amber-500" />}
                </div>
              </div>
              <DialogHeader className="space-y-1.5 text-center pointer-events-none">
                <DialogTitle className="text-[0.8125rem] font-semibold text-slate-900 leading-tight">
                  {confirmDialog?.title}
                </DialogTitle>
                <DialogDescription className="text-[0.6875rem] text-slate-500 leading-relaxed">
                  {confirmDialog?.description}
                </DialogDescription>
              </DialogHeader>
            </div>
            <div className="relative px-4 pb-4 flex gap-2">
              <button
                onClick={() => closeConfirm()}
                className="flex-1 h-[1.625rem] rounded-md text-[0.8125rem] font-medium text-slate-700
                  bg-gradient-to-b from-white to-slate-100
                  shadow-[0_1px_2px_rgba(0,0,0,0.1),inset_0_1px_0_rgba(255,255,255,0.8),0_0_0_0.5px_rgba(0,0,0,0.1)]
                  hover:from-slate-50 hover:to-slate-150
                  active:from-slate-100 active:to-slate-200 active:scale-[0.98]
                  transition-all duration-150"
              >
                {confirmDialog?.cancelText || t('common.cancel')}
              </button>
              <button
                onClick={() => {
                  confirmDialog?.onConfirm()
                  closeConfirm()
                }}
                className={`flex-1 h-[1.625rem] rounded-md text-[0.8125rem] font-medium transition-all duration-150
                  ${confirmDialog?.variant === 'destructive'
                    ? 'bg-gradient-to-b from-red-500 to-red-600 text-white shadow-[0_1px_2px_rgba(0,0,0,0.2),inset_0_1px_0_rgba(255,255,255,0.2)] hover:from-red-400 hover:to-red-500 active:from-red-600 active:to-red-700'
                    : 'bg-gradient-to-b from-blue-500 to-blue-600 text-white shadow-[0_1px_2px_rgba(0,0,0,0.2),inset_0_1px_0_rgba(255,255,255,0.2)] hover:from-blue-400 hover:to-blue-500 active:from-blue-600 active:to-blue-700'
                  }
                  active:scale-[0.98]`}
              >
                {confirmDialog?.confirmText || t('common.confirm')}
              </button>
            </div>
          </DialogContent>
        </Dialog>

        {isDesktopDragging && (
          <div className="absolute inset-0 z-[25] flex items-center justify-center bg-black/20 backdrop-blur-sm border-2 border-dashed border-white/50 pointer-events-none">
            <div className="flex flex-col items-center gap-2 bg-white/80 backdrop-blur-md px-6 py-4 rounded-2xl shadow-xl">
              <Upload className="h-10 w-10 text-blue-600 animate-bounce" />
              <p className="text-sm font-semibold text-slate-800">释放文件或文件夹到桌面</p>
            </div>
          </div>
        )}

        <input
          ref={desktopFileInputRef}
          type="file"
          multiple
          className="hidden"
          onChange={async (e) => {
            const f = e.target.files
            if (f && f.length > 0) {
              const items = Array.from(f).map((file) => ({
                file,
                relativePath: (file as any).webkitRelativePath || file.name,
              }))
              await handleDesktopUploadBatch(items)
            }
            e.target.value = ''
          }}
        />

        <input
          ref={desktopFolderInputRef}
          type="file"
          multiple
          className="hidden"
          {...({ webkitdirectory: '', directory: '' } as any)}
          onChange={async (e) => {
            const f = e.target.files
            if (f && f.length > 0) {
              const items = Array.from(f).map((file) => ({
                file,
                relativePath: (file as any).webkitRelativePath || file.name,
              }))
              await handleDesktopUploadBatch(items)
            }
            e.target.value = ''
          }}
        />
      </div>
    </div>
  )
}

export default App
