import { useState, useEffect, useCallback, useRef } from "react"
import { useTranslation } from "react-i18next"
import { request as wsRequest } from "@/stores/webSocketStore"
import { useToast } from "@/hooks/use-toast"
import { RefreshCw, Trash2, X, Terminal } from "lucide-react"

interface ProcLogLine {
  timestamp: number
  stream: string
  message: string
}

export function ProcLogsModal({
  appId,
  onClose,
}: {
  appId: string
  onClose: () => void
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const [lines, setLines] = useState<ProcLogLine[]>([])
  const [logPath, setLogPath] = useState("")
  const [loading, setLoading] = useState(true)
  const scrollRef = useRef<HTMLDivElement>(null)

  const fetchLogs = useCallback(async () => {
    setLoading(true)
    try {
      const res = await wsRequest("proc.logs", { appId, lines: 300 })
      setLines(res?.lines || [])
      setLogPath(res?.logPath || "")
    } catch (e: any) {
      toast({
        title: t("common.error"),
        description: e?.message || t("apps.taskManager.daemons.logsLoadFailed"),
        variant: "destructive",
      })
    } finally {
      setLoading(false)
    }
  }, [appId, t, toast])

  useEffect(() => {
    fetchLogs()
  }, [fetchLogs])

  useEffect(() => {
    if (scrollRef.current) {
      scrollRef.current.scrollTop = scrollRef.current.scrollHeight
    }
  }, [lines])

  const handleClear = async () => {
    try {
      await wsRequest("proc.clear_logs", { appId })
      setLines([])
      toast({
        title: t("common.success"),
        description: t("apps.taskManager.daemons.logsCleared", { appId }),
      })
    } catch (e: any) {
      toast({
        title: t("common.error"),
        description: e?.message || t("apps.taskManager.daemons.logsLoadFailed"),
        variant: "destructive",
      })
    }
  }

  const formatTime = (ts: number) => {
    if (!ts) return ""
    const d = new Date(ts)
    const pad = (n: number) => String(n).padStart(2, "0")
    return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
  }

  const streamColor = (stream: string) => {
    switch (stream) {
      case "stderr":
        return "text-rose-400"
      case "system":
        return "text-sky-400"
      default:
        return "text-slate-200"
    }
  }

  return (
    <div
      className="fixed inset-0 z-50 bg-black/40 backdrop-blur-[1px] flex items-center justify-center p-4"
      onClick={onClose}
    >
      <div
        className="w-full max-w-3xl h-[75vh] bg-slate-900 text-slate-100 rounded-xl shadow-2xl border border-slate-700/80 flex flex-col overflow-hidden"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between px-4 py-2.5 bg-slate-800/90 border-b border-slate-700/80">
          <div className="flex items-center gap-2 min-w-0">
            <Terminal className="w-4 h-4 text-emerald-400 shrink-0" />
            <span className="text-[0.8125rem] font-medium truncate">
              {t("apps.taskManager.daemons.logsTitle", { appId })}
            </span>
            {logPath && (
              <span className="text-[0.6875rem] text-slate-400 font-mono truncate hidden sm:inline" title={logPath}>
                ({logPath})
              </span>
            )}
          </div>
          <div className="flex items-center gap-1.5 shrink-0">
            <button
              onClick={fetchLogs}
              disabled={loading}
              className="h-7 px-2.5 rounded-md bg-slate-700/80 hover:bg-slate-700 text-[0.6875rem] text-slate-200 flex items-center gap-1 transition-colors disabled:opacity-50"
            >
              <RefreshCw className={`w-3 h-3 ${loading ? "animate-spin" : ""}`} />
              {t("apps.taskManager.daemons.logsRefresh")}
            </button>
            <button
              onClick={handleClear}
              className="h-7 px-2.5 rounded-md bg-slate-700/80 hover:bg-rose-600/80 text-[0.6875rem] text-slate-200 flex items-center gap-1 transition-colors"
            >
              <Trash2 className="w-3 h-3" />
              {t("apps.taskManager.daemons.logsClear")}
            </button>
            <button
              onClick={onClose}
              className="h-7 w-7 rounded-md hover:bg-slate-700 flex items-center justify-center text-slate-400 hover:text-white transition-colors"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        <div
          ref={scrollRef}
          className="flex-1 overflow-auto p-3 font-mono text-[0.72rem] leading-relaxed space-y-0.5 select-text"
        >
          {lines.length === 0 ? (
            <div className="h-full flex items-center justify-center text-slate-500">
              {loading ? t("apps.appStore.common.loading") : t("apps.taskManager.daemons.logsEmpty")}
            </div>
          ) : (
            lines.map((line, idx) => (
              <div key={idx} className="flex gap-2 hover:bg-slate-800/60 px-1.5 py-0.5 rounded">
                <span className="text-slate-500 shrink-0 select-none">{formatTime(line.timestamp)}</span>
                <span className="text-slate-400 shrink-0 w-14 uppercase text-[0.625rem] pt-[1px]">
                  [{line.stream || "stdout"}]
                </span>
                <span className={`whitespace-pre-wrap break-all ${streamColor(line.stream)}`}>
                  {line.message}
                </span>
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  )
}
