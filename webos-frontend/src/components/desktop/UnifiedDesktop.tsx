import { useEffect, useState, useCallback, useRef } from 'react'
import { AnimatePresence } from 'framer-motion'
import { useTranslation } from 'react-i18next'
import { useDesktopLayoutStore } from '@/stores/desktopLayoutStore'
import { useDesktopStore } from '@/stores/desktopStore'
import { useWidgetStore } from '@/stores/widgetStore'
import { useWindowStore } from '@/stores/windowStore'
import { useUIStore, useWebSocketStore } from '@/stores'
import { useEditorStore } from '@/apps/editor/store'
import { useFileManagerStore } from '@/apps/file-manager/store'
import { fsService } from '@/lib/services'
import { toast } from '@/hooks/use-toast'
import { useTaskStore } from '@/stores/taskStore'
import { DesktopFileIcon } from './DesktopFileIcon'
import { DesktopWidget } from './DesktopWidget'
import { QuickLookModal } from './QuickLookModal'
import type { FileInfo } from '@/types'

// 自动注册所有小组件
import { clockWidgetDefinition } from '@/widgets/clock/manifest'
import { weatherWidgetDefinition } from '@/widgets/weather/manifest'
import { systemMonitorWidgetDefinition } from '@/widgets/system-monitor/manifest'

const TOP_BAR_HEIGHT = 30
const DOCK_HEIGHT = 70
const PADDING = 20

interface MarqueeBox {
  x: number
  y: number
  width: number
  height: number
}

export function UnifiedDesktop() {
  const { t } = useTranslation()
  const containerRef = useRef<HTMLDivElement>(null)

  const layoutItems = useDesktopLayoutStore((s) => s.items)
  const addLayoutItem = useDesktopLayoutStore((s) => s.addItem)
  const removeLayoutItem = useDesktopLayoutStore((s) => s.removeItem)
  const moveItem = useDesktopLayoutStore((s) => s.moveItem)

  const desktopFiles = useDesktopStore((s) => s.desktopFiles)
  const setDesktopFiles = useDesktopStore((s) => s.setDesktopFiles)
  const iconPositions = useDesktopStore((s) => s.iconPositions)
  const updateIconPosition = useDesktopStore((s) => s.updateIconPosition)
  const gridSize = useDesktopStore((s) => s.gridSize)

  const widgets = useWidgetStore((s) => s.widgets)
  const availableWidgets = useWidgetStore((s) => s.availableWidgets)
  const registerWidget = useWidgetStore((s) => s.registerWidget)
  const addWidget = useWidgetStore((s) => s.addWidget)

  const wsConnected = useWebSocketStore((s) => s.connected)
  const clearSelectionSignal = useUIStore((s) => s.clearSelectionSignal)
  const showConfirm = useUIStore((s) => s.showConfirm)
  const openWindow = useWindowStore((s) => s.openWindow)
  const findOrCreateEditorWindow = useEditorStore((s) => s.findOrCreateEditorWindow)

  // 状态管理
  const [selectedFiles, setSelectedFiles] = useState<Set<string>>(new Set())
  const [renamingFileName, setRenamingFileName] = useState<string | null>(null)
  const [quickLookFile, setQuickLookFile] = useState<FileInfo | null>(null)

  // 框选 (Marquee Selection) 状态
  const [marqueeBox, setMarqueeBox] = useState<MarqueeBox | null>(null)
  const isSelectingRef = useRef(false)
  const dragStartRef = useRef<{ clientX: number; clientY: number } | null>(null)

  // 注册内置小组件
  useEffect(() => {
    registerWidget(clockWidgetDefinition)
    registerWidget(weatherWidgetDefinition)
    registerWidget(systemMonitorWidgetDefinition)
  }, [registerWidget])

  // 监听添加小组件事件
  useEffect(() => {
    const handleAddWidget = (e: CustomEvent) => {
      const { type } = e.detail
      if (type) {
        addWidget(type)
      }
    }

    window.addEventListener('widget:add', handleAddWidget as EventListener)
    return () => {
      window.removeEventListener('widget:add', handleAddWidget as EventListener)
    }
  }, [addWidget])

  // 监听清除选中信号
  useEffect(() => {
    if (clearSelectionSignal > 0) {
      setSelectedFiles(new Set())
      setRenamingFileName(null)
    }
  }, [clearSelectionSignal])

  // 加载 Desktop 文件夹
  const loadDesktopFiles = useCallback(async () => {
    try {
      const files = await fsService.list('local_1', '~/Desktop')
      setDesktopFiles(Array.isArray(files) ? files : [])
    } catch (err) {
      console.error('[Desktop] Failed to load files:', err)
    }
  }, [setDesktopFiles])

  // 监听 WebSocket 连接与文件系统变动
  useEffect(() => {
    if (!wsConnected) {
      return
    }

    loadDesktopFiles()

    const unwatchFn = fsService.watch('local_1', '~/Desktop', (files) => {
      setDesktopFiles(Array.isArray(files) ? files : [])
    })

    const handleRefresh = () => {
      loadDesktopFiles()
    }
    window.addEventListener('desktop:refresh', handleRefresh)

    return () => {
      if (unwatchFn) {
        unwatchFn()
      }
      window.removeEventListener('desktop:refresh', handleRefresh)
    }
  }, [wsConnected, loadDesktopFiles, setDesktopFiles])

  // 监听后台任务完成（如移动、复制、剪切、删除、上传完成）自动静默刷新桌面
  useEffect(() => {
    const unsub = useTaskStore.subscribe((state, prevState) => {
      const fsTypes = new Set(['fs.copy', 'fs.move', 'fs.delete', 'upload', 'offline_download', 'fs_move', 'fs_copy', 'fs_delete'])
      const justCompleted = state.tasks.some((t) => {
        const prev = prevState.tasks.find(p => p.id === t.id)
        return fsTypes.has(t.type) && (t.status === 'success' || t.status === 'failed') && prev?.status === 'running'
      })
      if (justCompleted) {
        loadDesktopFiles()
      }
    })
    return unsub
  }, [loadDesktopFiles])

  // 同步文件到布局系统
  useEffect(() => {
    const fileIds = new Set(desktopFiles.map(f => `file-${f.name}`))

    // 移除已删除的文件
    layoutItems.forEach(item => {
      if (item.type === 'file' && !fileIds.has(item.id)) {
        removeLayoutItem(item.id)
      }
    })

    // 添加新文件或更新已有文件（优先保留/恢复记忆位置）
    desktopFiles.forEach(file => {
      const id = `file-${file.name}`
      const savedPos = iconPositions[file.name]
      addLayoutItem({
        id,
        type: 'file',
        x: savedPos ? savedPos.x : PADDING,
        y: savedPos ? savedPos.y : PADDING,
        width: 90,
        height: 90,
        file,
      })
    })
  }, [desktopFiles, iconPositions, layoutItems, addLayoutItem, removeLayoutItem])

  // 同步小组件到布局系统
  useEffect(() => {
    const currentLayoutIds = new Set(layoutItems.map(item => item.id))
    const widgetIds = new Set(widgets.map(w => `widget-${w.id}`))

    // 移除已删除的小组件
    layoutItems.forEach(item => {
      if (item.type === 'widget' && !widgetIds.has(item.id)) {
        removeLayoutItem(item.id)
      }
    })

    // 添加新小组件（检查是否已存在）
    widgets.forEach(widget => {
      const id = `widget-${widget.id}`
      if (!currentLayoutIds.has(id)) {
        addLayoutItem({
          id,
          type: 'widget',
          x: widget.position.x,
          y: widget.position.y,
          width: widget.size.width,
          height: widget.size.height,
          widget,
        })
      }
    })
  }, [widgets, addLayoutItem, removeLayoutItem])

  // 打开文件
  const handleOpenFile = useCallback((file: FileInfo) => {
    if (file.isDir) {
      openWindow('fileManager', {
        appDataOptions: {
          initialPath: file.path,
          nodeId: 'local_1',
        },
      })
    } else {
      findOrCreateEditorWindow({ ...file, nodeId: 'local_1' }).then((res) => {
        if (!res.ok && res.message) {
          toast({
            title: t('apps.fileManager.actions.openFailed', { defaultValue: '打开失败' }),
            description: res.message,
            variant: 'destructive',
          })
        }
      })
    }
  }, [openWindow, findOrCreateEditorWindow, t])

  // 删除文件
  const handleDeleteFiles = useCallback((filesToDelete: FileInfo[]) => {
    if (filesToDelete.length === 0) return
    showConfirm({
      title: t('apps.fileManager.actions.confirmDelete', { defaultValue: '移到废纸篓' }),
      description: t('apps.fileManager.actions.confirmDeleteDescription', {
        count: filesToDelete.length,
        defaultValue: filesToDelete.length === 1
          ? `确定要将 "${filesToDelete[0].name}" 移到废纸篓吗？`
          : `确定要将这 ${filesToDelete.length} 个项目移到废纸篓吗？`,
      }),
      confirmText: t('actions.delete', { defaultValue: '移到废纸篓' }),
      variant: 'destructive',
      onConfirm: async () => {
        try {
          await fsService.delete('local_1', filesToDelete.map(f => f.path))
          setSelectedFiles(new Set())
          toast({ title: t('apps.fileManager.actions.deleteSuccess', { defaultValue: '已移到废纸篓' }) })
        } catch (err: any) {
          toast({
            title: t('apps.fileManager.actions.deleteFailed', { defaultValue: '删除失败' }),
            description: err?.message || String(err),
            variant: 'destructive',
          })
        }
      },
    })
  }, [showConfirm, t])

  // 完成重命名
  const handleFinishRename = useCallback(async (oldName: string, newName: string) => {
    setRenamingFileName(null)
    if (!newName || oldName === newName) return
    try {
      await fsService.rename('local_1', '~/Desktop', oldName, newName)
      toast({ title: t('apps.fileManager.actions.renameSuccess', { defaultValue: '重命名成功' }) })
    } catch (err: any) {
      toast({
        title: t('apps.fileManager.actions.renameFailed', { defaultValue: '重命名失败' }),
        description: err?.message || String(err),
        variant: 'destructive',
      })
    }
  }, [t])

  // 键盘快捷键监听
  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      const target = e.target as HTMLElement
      if (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable) {
        return
      }

      // 空格键快速查看 (Quick Look)
      if (e.key === ' ' && selectedFiles.size > 0 && !renamingFileName) {
        e.preventDefault()
        e.stopPropagation()
        if (quickLookFile) {
          setQuickLookFile(null)
        } else {
          const firstSelected = desktopFiles.find(f => selectedFiles.has(f.name))
          if (firstSelected) {
            setQuickLookFile(firstSelected)
          }
        }
        return
      }

      // Enter 键就地重命名
      if (e.key === 'Enter' && selectedFiles.size === 1 && !renamingFileName) {
        e.preventDefault()
        e.stopPropagation()
        const selectedName = Array.from(selectedFiles)[0]
        setRenamingFileName(selectedName)
        return
      }

      // Escape 键退出
      if (e.key === 'Escape') {
        if (quickLookFile) {
          setQuickLookFile(null)
        } else if (renamingFileName) {
          setRenamingFileName(null)
        } else if (selectedFiles.size > 0) {
          setSelectedFiles(new Set())
        }
        return
      }

      // Cmd+Delete 删除文件
      if ((e.key === 'Delete' || e.key === 'Backspace') && (e.metaKey || e.ctrlKey) && selectedFiles.size > 0) {
        e.preventDefault()
        e.stopPropagation()
        const toDelete = desktopFiles.filter(f => selectedFiles.has(f.name))
        handleDeleteFiles(toDelete)
        return
      }

      // Cmd+A 全选桌面文件
      if ((e.key === 'a' || e.key === 'A') && (e.metaKey || e.ctrlKey)) {
        const hasActiveWindow = useWindowStore.getState().windows.some(w => w.isActive && !w.isMinimized)
        if (!hasActiveWindow || selectedFiles.size > 0) {
          e.preventDefault()
          e.stopPropagation()
          setSelectedFiles(new Set(desktopFiles.map(f => f.name)))
        }
        return
      }

      // Cmd+C 复制
      if ((e.key === 'c' || e.key === 'C') && (e.metaKey || e.ctrlKey) && selectedFiles.size > 0) {
        e.preventDefault()
        e.stopPropagation()
        const toCopy = desktopFiles.filter(f => selectedFiles.has(f.name))
        useFileManagerStore.getState().setClipboard({
          files: toCopy,
          action: 'copy',
          sourceNodeId: 'local_1',
        })
        toast({ title: t('apps.fileManager.actions.copySuccess', { defaultValue: '已复制到剪贴板' }) })
        return
      }

      // Cmd+X 剪切
      if ((e.key === 'x' || e.key === 'X') && (e.metaKey || e.ctrlKey) && selectedFiles.size > 0) {
        e.preventDefault()
        e.stopPropagation()
        const toCut = desktopFiles.filter(f => selectedFiles.has(f.name))
        useFileManagerStore.getState().setClipboard({
          files: toCut,
          action: 'move',
          sourceNodeId: 'local_1',
        })
        toast({ title: t('apps.fileManager.actions.cutSuccess', { defaultValue: '已剪切到剪贴板' }) })
        return
      }

      // F5 刷新桌面
      if (e.key === 'F5') {
        e.preventDefault()
        e.stopPropagation()
        loadDesktopFiles()
        toast({ title: t('context.desktop.refreshed', { defaultValue: '已刷新桌面' }) })
        return
      }
    }

    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [desktopFiles, selectedFiles, renamingFileName, quickLookFile, handleDeleteFiles, t])

  // 框选鼠标事件
  const handleMouseDown = (e: React.MouseEvent) => {
    const target = e.target as HTMLElement
    if (target.closest('.desktop-item') || target.closest('.window-container') || target.closest('.context-menu-overlay')) {
      return
    }

    if (e.button === 0) {
      isSelectingRef.current = true
      dragStartRef.current = { clientX: e.clientX, clientY: e.clientY }

      if (!e.metaKey && !e.ctrlKey && !e.shiftKey) {
        setSelectedFiles(new Set())
      }
      setRenamingFileName(null)
    }
  }

  useEffect(() => {
    const handleMouseMove = (e: MouseEvent) => {
      if (!isSelectingRef.current || !dragStartRef.current || !containerRef.current) return

      const containerRect = containerRef.current.getBoundingClientRect()
      const startX = dragStartRef.current.clientX - containerRect.left
      const startY = dragStartRef.current.clientY - containerRect.top
      const currentX = e.clientX - containerRect.left
      const currentY = e.clientY - containerRect.top

      const box: MarqueeBox = {
        x: Math.min(startX, currentX),
        y: Math.min(startY, currentY),
        width: Math.abs(currentX - startX),
        height: Math.abs(currentY - startY),
      }

      setMarqueeBox(box)

      // 仅当移动距离大于 5px 时计算相交
      if (box.width > 5 || box.height > 5) {
        const newlySelected = new Set<string>()
        layoutItems.forEach(item => {
          if (item.type === 'file' && item.file) {
            const itemRect = {
              x: item.x,
              y: item.y,
              width: item.width,
              height: item.height,
            }
            const isIntersect = !(
              itemRect.x + itemRect.width < box.x ||
              box.x + box.width < itemRect.x ||
              itemRect.y + itemRect.height < box.y ||
              box.y + box.height < itemRect.y
            )
            if (isIntersect) {
              newlySelected.add(item.file.name)
            }
          }
        })
        setSelectedFiles(newlySelected)
      }
    }

    const handleMouseUp = () => {
      isSelectingRef.current = false
      dragStartRef.current = null
      setMarqueeBox(null)
    }

    window.addEventListener('mousemove', handleMouseMove)
    window.addEventListener('mouseup', handleMouseUp)

    return () => {
      window.removeEventListener('mousemove', handleMouseMove)
      window.removeEventListener('mouseup', handleMouseUp)
    }
  }, [layoutItems])

  // Quick Look 上一个 / 下一个文件计算
  const quickLookIndex = quickLookFile
    ? desktopFiles.findIndex(f => f.path === quickLookFile.path)
    : -1

  const handleQuickLookNext = useCallback(() => {
    if (desktopFiles.length === 0) return
    const nextIdx = (quickLookIndex + 1) % desktopFiles.length
    setQuickLookFile(desktopFiles[nextIdx] || null)
  }, [desktopFiles, quickLookIndex])

  const handleQuickLookPrev = useCallback(() => {
    if (desktopFiles.length === 0) return
    const prevIdx = (quickLookIndex - 1 + desktopFiles.length) % desktopFiles.length
    setQuickLookFile(desktopFiles[prevIdx] || null)
  }, [desktopFiles, quickLookIndex])

  // 拖放处理（支持从文件管理器拖拽文件或文件夹到桌面）
  const handleDesktopDragOver = useCallback((e: React.DragEvent) => {
    const target = e.target as HTMLElement
    if (target.closest('.window-container')) return
    const isInternal = e.dataTransfer.types.includes('application/x-webos-files') || e.dataTransfer.types.includes('application/json')
    const isExternal = e.dataTransfer.types.includes('Files')
    if (isInternal || isExternal) {
      e.preventDefault()
      e.dataTransfer.dropEffect = isInternal ? 'move' : 'copy'
    }
  }, [])

  const handleDesktopDrop = useCallback(async (e: React.DragEvent) => {
    const target = e.target as HTMLElement
    if (target.closest('.window-container')) return

    const rawWebos = e.dataTransfer.getData('application/x-webos-files')
    if (rawWebos) {
      e.preventDefault()
      e.stopPropagation()
      try {
        const payload = JSON.parse(rawWebos) as { nodeId?: string; paths?: string[] }
        if (payload.paths && payload.paths.length > 0) {
          const containerRect = containerRef.current?.getBoundingClientRect()
          const dropX = containerRect
            ? Math.max(PADDING, Math.min(e.clientX - containerRect.left - 45, containerRect.width - 90 - PADDING))
            : PADDING
          const dropY = containerRect
            ? Math.max(PADDING, Math.min(e.clientY - containerRect.top - 45, containerRect.height - 90 - PADDING))
            : PADDING

          const toMove = payload.paths.filter(p => !p.startsWith('~/Desktop') && !p.endsWith('/Desktop/' + p.split('/').filter(Boolean).pop()))

          if (toMove.length > 0) {
            payload.paths.forEach((p, idx) => {
              const fileName = p.split('/').filter(Boolean).pop() || ''
              if (fileName) {
                updateIconPosition(fileName, {
                  x: dropX + idx * 20,
                  y: dropY + idx * 20,
                  gridX: Math.round((dropX + idx * 20) / gridSize),
                  gridY: Math.round((dropY + idx * 20) / gridSize),
                })
              }
            })

            await fsService.move(payload.nodeId || 'local_1', toMove, '~/Desktop', 'local_1')
            toast({ title: t('apps.fileManager.actions.moveSuccess', { defaultValue: '已移动到桌面' }) })
            loadDesktopFiles()
          } else {
            // 已经在桌面，仅移动位置
            payload.paths.forEach((p, idx) => {
              const fileName = p.split('/').filter(Boolean).pop() || ''
              if (fileName) {
                const targetX = dropX + idx * 20
                const targetY = dropY + idx * 20
                moveItem(`file-${fileName}`, targetX, targetY)
                updateIconPosition(fileName, {
                  x: targetX,
                  y: targetY,
                  gridX: Math.round(targetX / gridSize),
                  gridY: Math.round(targetY / gridSize),
                })
              }
            })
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
  }, [loadDesktopFiles, moveItem, updateIconPosition, gridSize, t])

  return (
    <div
      ref={containerRef}
      className="absolute inset-0 z-[5] select-none pointer-events-auto"
      style={{
        top: TOP_BAR_HEIGHT,
        bottom: DOCK_HEIGHT,
      }}
      onMouseDown={handleMouseDown}
      onDragOver={handleDesktopDragOver}
      onDrop={handleDesktopDrop}
    >
      <AnimatePresence>
        {layoutItems.map((item) => {
          if (item.type === 'file' && item.file) {
            return (
              <DesktopFileIcon
                key={item.id}
                item={item}
                file={item.file}
                position={{ x: item.x, y: item.y }}
                isSelected={selectedFiles.has(item.file.name)}
                selectedFiles={selectedFiles}
                isRenaming={renamingFileName === item.file.name}
                onSelect={(name, multi) => {
                  setSelectedFiles(prev => {
                    const next = new Set(prev)
                    if (multi) {
                      if (next.has(name)) {
                        next.delete(name)
                      } else {
                        next.add(name)
                      }
                    } else {
                      next.clear()
                      next.add(name)
                    }
                    return next
                  })
                }}
                onStartRename={(name) => setRenamingFileName(name)}
                onFinishRename={handleFinishRename}
                onCancelRename={() => setRenamingFileName(null)}
                onOpen={handleOpenFile}
                onDelete={(f) => handleDeleteFiles([f])}
              />
            )
          }

          if (item.type === 'widget' && item.widget) {
            const definition = availableWidgets.find(w => w.type === item.widget!.type)
            if (!definition) return null

            return (
              <DesktopWidget
                key={item.id}
                item={item}
                widget={item.widget}
                definition={definition}
                position={{ x: item.x, y: item.y }}
              />
            )
          }

          return null
        })}
      </AnimatePresence>

      {/* 框选半透明蓝色高亮框 */}
      {marqueeBox && (marqueeBox.width > 2 || marqueeBox.height > 2) && (
        <div
          className="absolute border border-blue-500 bg-blue-500/20 rounded pointer-events-none z-40 transition-none"
          style={{
            left: marqueeBox.x,
            top: marqueeBox.y,
            width: marqueeBox.width,
            height: marqueeBox.height,
          }}
        />
      )}

      {/* 空格键 macOS Quick Look 快速预览浮层 */}
      {quickLookFile && (
        <QuickLookModal
          file={quickLookFile}
          onClose={() => setQuickLookFile(null)}
          onNext={handleQuickLookNext}
          onPrev={handleQuickLookPrev}
          onOpenWithDefault={handleOpenFile}
        />
      )}
    </div>
  )
}
