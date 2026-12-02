import { useEffect, useState, useCallback } from 'react'
import { motion, AnimatePresence } from 'framer-motion'
import { X, ExternalLink, Music, ChevronLeft, ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { FileInfo } from '@/types'
import { fsApi } from '@/lib/storageApi'
import { fsService } from '@/lib/services'
import { formatFileSize, formatModifiedTime, getFileIconConfig } from '@/utils'

const IMAGE_EXTS = ['.jpg', '.jpeg', '.png', '.gif', '.webp', '.svg', '.bmp', '.ico']
const VIDEO_EXTS = ['.mp4', '.webm', '.ogg', '.mov', '.mkv', '.m4v']
const AUDIO_EXTS = ['.mp3', '.wav', '.ogg', '.flac', '.aac', '.m4a', '.wma', '.opus']
const TEXT_EXTS = [
  '.txt', '.md', '.markdown', '.json', '.js', '.ts', '.tsx', '.jsx', '.html', '.css',
  '.scss', '.py', '.go', '.rs', '.java', '.c', '.cpp', '.h', '.sh', '.yaml', '.yml',
  '.xml', '.sql', '.log', '.env', '.conf', '.ini', '.toml', '.dockerfile', '.gitignore'
]

interface QuickLookModalProps {
  file: FileInfo | null
  onClose: () => void
  onNext?: () => void
  onPrev?: () => void
  onOpenWithDefault?: (file: FileInfo) => void
}

export function QuickLookModal({ file, onClose, onNext, onPrev, onOpenWithDefault }: QuickLookModalProps) {
  const { t } = useTranslation()
  const [mediaUrl, setMediaUrl] = useState<string | null>(null)
  const [textContent, setTextContent] = useState<string | null>(null)
  const [loading, setLoading] = useState(false)

  const ext = file?.extension?.toLowerCase() || ''
  const isImage = IMAGE_EXTS.includes(ext)
  const isVideo = VIDEO_EXTS.includes(ext)
  const isAudio = AUDIO_EXTS.includes(ext)
  const isText = !file?.isDir && (TEXT_EXTS.includes(ext) || (file?.size && file.size < 512 * 1024))

  // 加载预览内容
  useEffect(() => {
    if (!file || file.isDir) {
      setMediaUrl(null)
      setTextContent(null)
      return
    }

    let isMounted = true
    const ac = new AbortController()
    setLoading(true)
    setMediaUrl(null)
    setTextContent(null)

    if (isImage || isVideo || isAudio) {
      fsApi.presign('local_1', file.path, 'GET')
        .then((url) => {
          if (isMounted) {
            setMediaUrl(url || `/api/fs/local_1/download?path=${encodeURIComponent(file.path)}`)
            setLoading(false)
          }
        })
        .catch(() => {
          if (isMounted) {
            setMediaUrl(`/api/fs/local_1/download?path=${encodeURIComponent(file.path)}`)
            setLoading(false)
          }
        })
    } else if (isText) {
      fsService.readText('local_1', file.path, { limit: 1024 * 1024, signal: ac.signal })
        .then((content) => {
          if (isMounted) {
            setTextContent(content)
            setLoading(false)
          }
        })
        .catch(() => {
          if (isMounted) {
            setTextContent(null)
            setLoading(false)
          }
        })
    } else {
      setLoading(false)
    }

    return () => {
      isMounted = false
      ac.abort()
    }
  }, [file, isImage, isVideo, isAudio, isText])

  // 键盘快捷键监听
  useEffect(() => {
    if (!file) return

    const handleKeyDown = (e: KeyboardEvent) => {
      // 避免输入框冲突
      const target = e.target as HTMLElement
      if (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable) {
        return
      }

      if (e.key === ' ' || e.key === 'Escape') {
        e.preventDefault()
        e.stopPropagation()
        onClose()
      } else if (e.key === 'ArrowRight' || e.key === 'ArrowDown') {
        e.preventDefault()
        e.stopPropagation()
        onNext?.()
      } else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') {
        e.preventDefault()
        e.stopPropagation()
        onPrev?.()
      }
    }

    window.addEventListener('keydown', handleKeyDown, { capture: true })
    return () => {
      window.removeEventListener('keydown', handleKeyDown, { capture: true })
    }
  }, [file, onClose, onNext, onPrev])

  if (!file) return null

  const iconConfig = getFileIconConfig(file)
  const Icon = iconConfig.icon

  return (
    <AnimatePresence>
      <div
        className="fixed inset-0 z-[9990] flex items-center justify-center bg-black/40 backdrop-blur-md p-4 select-none"
        onClick={onClose}
      >
        <motion.div
          initial={{ opacity: 0, scale: 0.95, y: 10 }}
          animate={{ opacity: 1, scale: 1, y: 0 }}
          exit={{ opacity: 0, scale: 0.95, y: 10 }}
          transition={{ duration: 0.15 }}
          className="relative max-w-[90vw] max-h-[88vh] bg-white/70 dark:bg-slate-900/80 backdrop-blur-2xl rounded-2xl shadow-2xl border border-white/40 dark:border-white/10 flex flex-col overflow-hidden"
          onClick={(e) => e.stopPropagation()}
        >
          {/* 顶栏控制条 */}
          <div className="flex items-center justify-between px-4 py-3 border-b border-black/5 dark:border-white/10 bg-white/40 dark:bg-slate-800/40">
            <div className="flex items-center gap-2.5 min-w-0 mr-4">
              <Icon className="w-5 h-5 flex-shrink-0 text-slate-700 dark:text-slate-200" />
              <span className="font-semibold text-sm text-slate-800 dark:text-slate-100 truncate">
                {file.name}
              </span>
              <span className="text-xs text-slate-500 dark:text-slate-400 flex-shrink-0">
                {file.isDir ? t('apps.fileManager.content.folder', { defaultValue: '文件夹' }) : formatFileSize(file.size)}
              </span>
            </div>

            <div className="flex items-center gap-2 flex-shrink-0">
              {onPrev && (
                <button
                  type="button"
                  title="Previous (←)"
                  className="p-1 rounded-md hover:bg-black/5 dark:hover:bg-white/10 text-slate-600 dark:text-slate-300 transition-colors"
                  onClick={onPrev}
                >
                  <ChevronLeft className="w-4 h-4" />
                </button>
              )}
              {onNext && (
                <button
                  type="button"
                  title="Next (→)"
                  className="p-1 rounded-md hover:bg-black/5 dark:hover:bg-white/10 text-slate-600 dark:text-slate-300 transition-colors"
                  onClick={onNext}
                >
                  <ChevronRight className="w-4 h-4" />
                </button>
              )}

              {onOpenWithDefault && (
                <button
                  type="button"
                  className="flex items-center gap-1.5 px-2.5 py-1 text-xs font-medium rounded-lg bg-blue-500 hover:bg-blue-600 text-white shadow-sm transition-colors"
                  onClick={() => {
                    onOpenWithDefault(file)
                    onClose()
                  }}
                >
                  <ExternalLink className="w-3.5 h-3.5" />
                  <span>{t('apps.fileManager.actions.open', { defaultValue: '打开' })}</span>
                </button>
              )}

              <button
                type="button"
                className="p-1 rounded-md hover:bg-black/5 dark:hover:bg-white/10 text-slate-500 dark:text-slate-400 hover:text-slate-800 dark:hover:text-white transition-colors"
                onClick={onClose}
              >
                <X className="w-4 h-4" />
              </button>
            </div>
          </div>

          {/* 内容预览区域 */}
          <div className="flex-1 flex items-center justify-center p-4 min-w-[340px] min-h-[220px] overflow-auto">
            {loading ? (
              <div className="flex flex-col items-center gap-3 text-slate-400 text-sm">
                <div className="w-6 h-6 border-2 border-blue-500 border-t-transparent rounded-full animate-spin" />
                <span>{t('apps.fileManager.actions.loading', { defaultValue: '正在加载预览...' })}</span>
              </div>
            ) : isImage && mediaUrl ? (
              <img
                src={mediaUrl}
                alt={file.name}
                className="max-h-[72vh] max-w-[82vw] object-contain rounded-lg shadow-md"
              />
            ) : isVideo && mediaUrl ? (
              <video
                src={mediaUrl}
                controls
                autoPlay
                className="max-h-[72vh] max-w-[82vw] rounded-lg shadow-md"
              />
            ) : isAudio && mediaUrl ? (
              <div className="flex flex-col items-center gap-5 py-8 px-12">
                <div className="w-20 h-20 rounded-2xl bg-gradient-to-tr from-blue-500 to-indigo-500 flex items-center justify-center shadow-lg">
                  <Music className="w-10 h-10 text-white animate-pulse" />
                </div>
                <div className="text-base font-semibold text-slate-800 dark:text-slate-100 text-center">
                  {file.name}
                </div>
                <audio src={mediaUrl} controls autoPlay className="w-72 mt-2" />
              </div>
            ) : textContent !== null ? (
              <div className="w-full max-h-[70vh] min-w-[520px] max-w-[82vw] overflow-auto bg-slate-950/80 rounded-xl p-4 border border-white/10 text-slate-200 font-mono text-xs leading-relaxed whitespace-pre-wrap select-text">
                {textContent}
              </div>
            ) : (
              <div className="flex flex-col items-center gap-4 py-8 px-12 text-center">
                <div className="w-20 h-20 rounded-2xl bg-slate-200/60 dark:bg-slate-800/60 flex items-center justify-center">
                  <Icon className="w-10 h-10 text-slate-600 dark:text-slate-300" />
                </div>
                <div className="flex flex-col gap-1">
                  <div className="text-base font-medium text-slate-800 dark:text-slate-100">
                    {file.name}
                  </div>
                  <div className="text-xs text-slate-500 dark:text-slate-400">
                    {file.isDir
                      ? t('apps.fileManager.content.folder', { defaultValue: '文件夹' })
                      : `${formatFileSize(file.size)} · ${file.extension || t('apps.fileManager.content.unknownType', { defaultValue: '文件' })}`}
                  </div>
                  {file.modifiedTime && (
                    <div className="text-xs text-slate-400 mt-1">
                      {t('apps.fileManager.content.modified', { defaultValue: '修改于' })}: {formatModifiedTime(file.modifiedTime)}
                    </div>
                  )}
                </div>
              </div>
            )}
          </div>
        </motion.div>
      </div>
    </AnimatePresence>
  )
}
