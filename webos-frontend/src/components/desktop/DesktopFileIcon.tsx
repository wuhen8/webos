import { useState, useEffect, useCallback, useMemo, useRef } from 'react'
import { motion } from 'framer-motion'
import { useTranslation } from 'react-i18next'
import type { FileInfo, ContextMenuConfig } from '@/types'
import type { DesktopItem } from '@/stores/desktopLayoutStore'
import { useDesktopLayoutStore } from '@/stores/desktopLayoutStore'
import { useWindowStore } from '@/stores/windowStore'
import { useUIStore } from '@/stores'
import { useEditorStore } from '@/apps/editor/store'
import { useFileManagerStore } from '@/apps/file-manager/store'
import { getFileIconConfig } from '@/utils'
import { getContextMenu } from '@/config/appRegistry'
import { buildOpenWithMenuItems } from '@/config/fileAssociationRegistry'
import { useDesktopStore } from '@/stores/desktopStore'
import { toast } from '@/hooks/use-toast'
import { fsApi } from '@/lib/storageApi'
import { fsService } from '@/lib/services'
import { scanDataTransfer } from '@/utils/uploadScanner'

import OpenWithDialogContent from '@/apps/file-manager/components/OpenWithDialog'
import FileInfoContent from '@/apps/file-manager/FileInfoContent'
import ShareDialogContent from '@/apps/file-manager/ShareDialogContent'

const TOP_BAR_HEIGHT = 30
const DOCK_HEIGHT = 70
const PADDING = 20

interface DesktopFileIconProps {
  item: DesktopItem
  file: FileInfo
  position: { x: number; y: number }
  isSelected: boolean
  selectedFiles?: Set<string>
  isRenaming?: boolean
  onSelect: (name: string, multi: boolean) => void
  onStartRename?: (name: string) => void
  onFinishRename?: (oldName: string, newName: string) => void
  onCancelRename?: () => void
  onOpen?: (file: FileInfo) => void
  onDelete?: (file: FileInfo) => void
}

export function DesktopFileIcon({
  item,
  file,
  position,
  isSelected,
  selectedFiles,
  isRenaming = false,
  onSelect,
  onStartRename,
  onFinishRename,
  onCancelRename,
  onOpen,
  onDelete,
}: DesktopFileIconProps) {
  const { t } = useTranslation()
  const moveItem = useDesktopLayoutStore((s) => s.moveItem)
  const layoutItems = useDesktopLayoutStore((s) => s.items)

  const openWindow = useWindowStore((s) => s.openWindow)
  const openChildWindow = useWindowStore((s) => s.openChildWindow)
  const openGlobalMenu = useUIStore((s) => s.openGlobalMenu)
  const closeGlobalMenu = useUIStore((s) => s.closeGlobalMenu)
  const showConfirm = useUIStore((s) => s.showConfirm)
  const findOrCreateEditorWindow = useEditorStore((s) => s.findOrCreateEditorWindow)

  // 文件夹作为拖拽放置目标状态
  const [isDragOver, setIsDragOver] = useState(false)

  // 重命名输入框状态
  const [editName, setEditName] = useState(file.name)
  const inputRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    if (isRenaming) {
      setEditName(file.name)
      setTimeout(() => {
        if (inputRef.current) {
          inputRef.current.focus()
          const dotIdx = file.isDir ? -1 : file.name.lastIndexOf('.')
          if (dotIdx > 0) {
            inputRef.current.setSelectionRange(0, dotIdx)
          } else {
            inputRef.current.select()
          }
        }
      }, 50)
    }
  }, [isRenaming, file.name, file.isDir])

  const handleCommitRename = useCallback(() => {
    const trimmed = editName.trim()
    if (trimmed && trimmed !== file.name) {
      onFinishRename?.(file.name, trimmed)
    } else {
      onCancelRename?.()
    }
  }, [editName, file.name, onFinishRename, onCancelRename])

  const desktopFiles = useDesktopStore((s) => s.desktopFiles)
  const [isSelfDragging, setIsSelfDragging] = useState(false)

  // 动态计算边界限制
  const bounds = useMemo(() => ({
    left: PADDING,
    top: 0,
    right: Math.max(PADDING, window.innerWidth - item.width - PADDING),
    bottom: Math.max(0, window.innerHeight - DOCK_HEIGHT - TOP_BAR_HEIGHT - item.height - PADDING),
  }), [item.width, item.height])

  const constrainedPosition = {
    x: Math.max(bounds.left, Math.min(position.x, bounds.right)),
    y: Math.max(bounds.top, Math.min(position.y, bounds.bottom)),
  }

  const handleDragStart = useCallback((e: React.DragEvent) => {
    if (isRenaming) {
      e.preventDefault()
      return
    }

    if (!isSelected) {
      onSelect(file.name, false)
    }

    setIsSelfDragging(true)

    // 构建拖拽数据：如果已多选，且当前项在多选中，打包所有选中文件
    const paths = isSelected && selectedFiles && selectedFiles.size > 1
      ? Array.from(selectedFiles).map(name => desktopFiles.find(f => f.name === name)?.path || file.path)
      : [file.path]

    const payload = {
      nodeId: 'local_1',
      paths,
    }

    const DRAG_MIME = 'application/x-webos-files'
    e.dataTransfer.setData(DRAG_MIME, JSON.stringify(payload))
    // 兼容跨应用通用 JSON 数据传递（文件管理器收藏夹、终端、AI聊天等）
    const dragFiles = paths.map(p => {
      const f = desktopFiles.find(df => df.path === p) || file
      return {
        path: p,
        nodeId: 'local_1',
        name: f.name || p.split('/').filter(Boolean).pop() || '',
        isDir: f.isDir || false,
      }
    })
    e.dataTransfer.setData('application/json', JSON.stringify(dragFiles))
    e.dataTransfer.effectAllowed = 'all'
  }, [isRenaming, isSelected, selectedFiles, desktopFiles, file, onSelect])

  const handleDragEndNative = useCallback(() => {
    setIsSelfDragging(false)
  }, [])
  const iconConfig = getFileIconConfig(file)
  const Icon = iconConfig.icon

  // 打开文件/文件夹
  const handleOpen = useCallback(() => {
    if (onOpen) {
      onOpen(file)
      return
    }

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
  }, [file, onOpen, openWindow, findOrCreateEditorWindow, t])

  // 单独下载文件
  const handleDownload = async () => {
    if (file.isDir) {
      toast({
        title: t('apps.fileManager.actions.notice', { defaultValue: '提示' }),
        description: t('apps.fileManager.actions.folderDownloadUnsupported', { defaultValue: '暂不支持文件夹直接下载' }),
        variant: 'destructive',
      })
      return
    }
    try {
      let url = await fsApi.presign('local_1', file.path, 'GET')
      if (!url) {
        url = await fsApi.downloadUrl('local_1', file.path)
      }
      const link = document.createElement('a')
      link.href = url
      link.download = file.name
      link.target = '_blank'
      link.rel = 'noopener noreferrer'
      document.body.appendChild(link)
      link.click()
      document.body.removeChild(link)
      toast({
        title: t('apps.fileManager.actions.downloadStarted', { defaultValue: '开始下载' }),
        description: file.name,
      })
    } catch {
      toast({
        title: t('apps.fileManager.actions.error', { defaultValue: '下载失败' }),
        variant: 'destructive',
      })
    }
  }

  // 解压缩
  const handleExtract = async () => {
    try {
      await fsApi.extract('local_1', file.path, '~/Desktop')
      toast({
        title: t('apps.fileManager.actions.extractTaskSubmitted', { defaultValue: '解压任务已提交' }),
        description: file.name,
      })
    } catch (e: any) {
      toast({
        title: t('apps.fileManager.actions.extractFailed', { defaultValue: '解压失败' }),
        description: e?.message || String(e),
        variant: 'destructive',
      })
    }
  }

  // 压缩文件
  const handleCompress = async () => {
    try {
      const archiveName = file.name.replace(/\.[^/.]+$/, '') + '.zip'
      await fsApi.compress('local_1', [file.path], `~/Desktop/${archiveName}`)
      toast({
        title: t('apps.fileManager.actions.compressTaskSubmitted', { defaultValue: '压缩任务已提交' }),
        description: archiveName,
      })
    } catch (e: any) {
      toast({
        title: t('apps.fileManager.actions.compressFailed', { defaultValue: '压缩失败' }),
        description: e?.message || String(e),
        variant: 'destructive',
      })
    }
  }

  // 共享
  const handleShare = () => {
    if (file.isDir) {
      toast({
        title: t('apps.fileManager.actions.notice', { defaultValue: '提示' }),
        description: t('apps.fileManager.actions.folderShareUnsupported', { defaultValue: '暂不支持文件夹共享' }),
        variant: 'destructive',
      })
      return
    }
    openChildWindow({
      type: 'shareDialog',
      title: t('apps.fileManager.content.windowTitles.share', { name: file.name, defaultValue: `共享 ${file.name}` }),
      component: (ctx: any) => <ShareDialogContent windowId={ctx.win.id} />,
      size: { width: 420, height: 330 },
      initialState: { nodeId: 'local_1', path: file.path, fileName: file.name },
      appId: 'fileManager',
    })
  }

  // 显示简介
  const handleInfo = () => {
    openChildWindow({
      type: 'fileInfoDialog',
      title: t('apps.fileManager.content.windowTitles.info', { name: file.name, defaultValue: `简介 - ${file.name}` }),
      component: (ctx: any) => <FileInfoContent windowId={ctx.win.id} />,
      size: { width: 380, height: 340 },
      initialState: {
        nodeId: 'local_1',
        path: file.path,
        fileName: file.name,
        isDir: file.isDir,
        extension: file.extension,
      },
      appId: 'fileManager',
    })
  }

  // 右键菜单动作调度
  const handleFileAction = (action: string) => {
    if (action === 'fm.open') {
      handleOpen()
    } else if (action === 'fm.openWith.editor') {
      findOrCreateEditorWindow({ ...file, nodeId: 'local_1' }, { forceEditor: true })
    } else if (action.startsWith('fm.openWith.')) {
      const appId = action.replace('fm.openWith.', '')
      findOrCreateEditorWindow({ ...file, nodeId: 'local_1' }, { forceApp: appId })
    } else if (action === 'fm.openWithDialog') {
      openChildWindow({
        type: 'openWithDialog',
        title: t('apps.fileManager.content.windowTitles.openWith', { name: file.name, defaultValue: `打开方式 - ${file.name}` }),
        component: (ctx: any) => <OpenWithDialogContent windowId={ctx.win.id} />,
        size: { width: 440, height: 380 },
        initialState: { nodeId: 'local_1', path: file.path, fileName: file.name, extension: file.extension },
        appId: 'fileManager',
      })
    } else if (action === 'fm.rename') {
      onStartRename?.(file.name)
    } else if (action === 'fm.delete') {
      if (onDelete) {
        onDelete(file)
      } else {
        showConfirm({
          title: t('apps.fileManager.actions.confirmDelete', { defaultValue: '移到废纸篓' }),
          description: t('apps.fileManager.actions.confirmDeleteDescription', {
            count: 1,
            defaultValue: `确定要将 "${file.name}" 移到废纸篓吗？`,
          }),
          confirmText: t('actions.delete', { defaultValue: '移到废纸篓' }),
          variant: 'destructive',
          onConfirm: async () => {
            try {
              await fsService.delete('local_1', [file.path])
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
      }
    } else if (action === 'fm.copy') {
      useFileManagerStore.getState().setClipboard({
        files: [file],
        action: 'copy',
        sourceNodeId: 'local_1',
      })
      toast({ title: t('apps.fileManager.actions.copySuccess', { defaultValue: '已复制到剪贴板' }) })
    } else if (action === 'fm.cut') {
      useFileManagerStore.getState().setClipboard({
        files: [file],
        action: 'move',
        sourceNodeId: 'local_1',
      })
      toast({ title: t('apps.fileManager.actions.cutSuccess', { defaultValue: '已剪切到剪贴板' }) })
    } else if (action === 'fm.download') {
      handleDownload()
    } else if (action === 'fm.info') {
      handleInfo()
    } else if (action === 'fm.share') {
      handleShare()
    } else if (action === 'fm.extract') {
      handleExtract()
    } else if (action === 'fm.compress') {
      handleCompress()
    }
  }

  const handleContextMenu = (e: React.MouseEvent) => {
    e.preventDefault()
    e.stopPropagation()
    onSelect(file.name, false)

    const baseConfig = getContextMenu('fileManager', 'file')
    const menuConfig: ContextMenuConfig = {
      ...baseConfig,
      items: baseConfig.items.map((entry) => {
        if ('id' in entry && entry.id === 'fm-file-open-with') {
          return {
            ...entry,
            children: buildOpenWithMenuItems(file.extension),
          }
        }
        return entry
      }),
    }

    openGlobalMenu({
      x: e.clientX,
      y: e.clientY,
      config: menuConfig,
      context: {
        targetFile: file,
        selectedFiles: [file],
        selectedCount: 1,
      },
      onAction: (action: string) => {
        closeGlobalMenu()
        handleFileAction(action)
      },
    })
  }

  // 文件夹 Drop 事件处理
  const handleFolderDragOver = (e: React.DragEvent) => {
    if (!file.isDir) return
    const isInternal = e.dataTransfer.types.includes('application/x-webos-files') || e.dataTransfer.types.includes('application/webos-file')
    const isExternal = e.dataTransfer.types.includes('Files')
    if (isInternal || isExternal) {
      e.preventDefault()
      e.stopPropagation()
      e.dataTransfer.dropEffect = isInternal ? 'move' : 'copy'
      setIsDragOver(true)
    }
  }

  const handleFolderDragLeave = (e: React.DragEvent) => {
    if (!file.isDir) return
    e.preventDefault()
    e.stopPropagation()
    setIsDragOver(false)
  }

  const handleFolderDrop = async (e: React.DragEvent) => {
    if (!file.isDir) return
    e.preventDefault()
    e.stopPropagation()
    setIsDragOver(false)

    // 内部拖放 (从文件管理器或桌面其他位置)
    const raw = e.dataTransfer.getData('application/x-webos-files') || e.dataTransfer.getData('application/webos-file')
    if (raw) {
      try {
        const data = JSON.parse(raw)
        const paths = data.paths || (data.path ? [data.path] : [])
        const srcNodeId = data.nodeId || 'local_1'
        const validPaths = paths.filter((p: string) => p !== file.path)
        if (validPaths.length > 0) {
          await fsService.move(srcNodeId, validPaths, file.path, 'local_1')
          toast({ title: t('apps.fileManager.actions.success', { defaultValue: '移动成功' }) })
          window.dispatchEvent(new CustomEvent('desktop:refresh'))
          return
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

    // 外部文件拖放
    if (e.dataTransfer.files?.length) {
      const scanResult = await scanDataTransfer(e.dataTransfer)
      if (scanResult.files.length > 0 || scanResult.emptyDirs.length > 0) {
        for (const item of scanResult.files) {
          await fsApi.upload('local_1', file.path, item.file)
        }
        toast({ title: t('apps.fileManager.actions.success', { defaultValue: '上传成功' }) })
        window.dispatchEvent(new CustomEvent('desktop:refresh'))
      }
    }
  }

  return (
    <motion.div
      initial={{ opacity: 0, scale: 0.8 }}
      animate={{ opacity: isSelfDragging ? 0.4 : 1, scale: 1 }}
      exit={{ opacity: 0, scale: 0.8 }}
      draggable={!isRenaming}
      onDragStartCapture={handleDragStart}
      onDragEndCapture={handleDragEndNative}
      {...({
        onDragStart: handleDragStart,
        onDragEnd: handleDragEndNative,
      } as any)}
      onDragOver={file.isDir ? handleFolderDragOver : undefined}
      onDragLeave={file.isDir ? handleFolderDragLeave : undefined}
      onDrop={file.isDir ? handleFolderDrop : undefined}
      className={`absolute flex flex-col items-center cursor-pointer select-none group pointer-events-auto desktop-item ${
        isSelfDragging ? 'z-50' : 'z-10'
      }`}
      style={{
        left: constrainedPosition.x,
        top: constrainedPosition.y,
        width: item.width,
      }}
      onMouseDown={(e) => {
        if (isRenaming) return
        if (e.button === 0) {
          e.stopPropagation()
          onSelect(file.name, e.metaKey || e.ctrlKey || e.shiftKey)
        }
      }}
      onDoubleClick={(e) => {
        if (isRenaming) return
        e.stopPropagation()
        handleOpen()
      }}
      onClick={(e) => {
        e.stopPropagation()
      }}
      onContextMenu={handleContextMenu}
    >
      <div className="relative mb-2">
        {isSelected && !isDragOver && (
          <div className="absolute inset-0 -m-2 rounded-xl border-2 border-blue-500 bg-blue-500/10 pointer-events-none" />
        )}
        {isDragOver && (
          <div className="absolute inset-0 -m-2 rounded-xl border-2 border-emerald-500 bg-emerald-500/20 animate-pulse pointer-events-none" />
        )}
        <div
          className={`w-12 h-12 flex items-center justify-center rounded-xl transition-all ${
            isDragOver
              ? 'bg-emerald-500/30 scale-105'
              : isSelected
              ? 'bg-white/30 shadow-sm'
              : 'bg-white/20 group-hover:bg-white/30'
          }`}
        >
          <Icon className={`w-7 h-7 ${iconConfig.className.replace(/h-\d+\s+w-\d+/, '').trim()}`} />
        </div>
      </div>

      {isRenaming ? (
        <input
          ref={inputRef}
          type="text"
          value={editName}
          onChange={(e) => setEditName(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.stopPropagation()
              handleCommitRename()
            } else if (e.key === 'Escape') {
              e.stopPropagation()
              onCancelRename?.()
            }
          }}
          onBlur={handleCommitRename}
          onClick={(e) => e.stopPropagation()}
          onMouseDown={(e) => e.stopPropagation()}
          className="text-xs text-center px-1.5 py-0.5 rounded max-w-full bg-white dark:bg-slate-800 text-slate-900 dark:text-slate-100 border border-blue-500 shadow-md outline-none font-medium z-30"
        />
      ) : (
        <div
          className={`text-xs text-center px-1.5 py-0.5 rounded max-w-full break-words line-clamp-2 transition-colors ${
            isSelected
              ? 'bg-blue-500 text-white shadow-sm'
              : 'bg-black/40 text-white group-hover:bg-black/50'
          }`}
          style={{ textShadow: '0 1px 2px rgba(0,0,0,0.4)' }}
        >
          {file.name}
        </div>
      )}
    </motion.div>
  )
}
