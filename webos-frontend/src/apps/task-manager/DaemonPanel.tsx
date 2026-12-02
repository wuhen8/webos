import { useState } from "react"
import { useTranslation } from "react-i18next"
import { useToast } from "@/hooks/use-toast"
import { request as wsRequest } from "@/stores/webSocketStore"
import { appStoreService } from "@/lib/services/appStoreService"
import { Square, Play, RotateCw, Power, FileText } from "lucide-react"
import { ProcLogsModal } from "@/components/ProcLogsModal"
import type { DaemonProcInfo, SortField } from "./types"

export function DaemonPanel({
  procs,
  onRefresh,
  sortField,
  handleSort,
  SortIcon,
  onContextMenu,
}: {
  procs: DaemonProcInfo[]
  onRefresh: () => void
  sortField: SortField
  handleSort: (f: SortField) => void
  SortIcon: React.FC<{ field: SortField }>
  onContextMenu?: (e: React.MouseEvent, appId: string) => void
}) {
  const { t } = useTranslation()
  const { toast } = useToast()
  const [loading, setLoading] = useState<string | null>(null)
  const [logsAppId, setLogsAppId] = useState<string | null>(null)

  const doAction = async (action: "proc.start" | "proc.stop" | "proc.restart", appId: string, label: string) => {
    setLoading(appId)
    try {
      await wsRequest(action, { appId })
      toast({
        title: t("common.success"),
        description: t("apps.taskManager.daemons.actionSuccess", { action: label, appId }),
      })
      setTimeout(onRefresh, 300)
    } catch (e: any) {
      toast({
        title: t("common.error"),
        description: e?.message || t("apps.taskManager.daemons.actionFailed", { action: label }),
        variant: "destructive",
      })
    } finally {
      setLoading(null)
    }
  }

  const toggleAutostart = async (appId: string, current: boolean) => {
    try {
      await appStoreService.setAutostart(appId, !current)
      toast({
        title: t("common.success"),
        description: !current
          ? t("apps.taskManager.daemons.autostartEnabled", { appId })
          : t("apps.taskManager.daemons.autostartDisabled", { appId }),
      })
      setTimeout(onRefresh, 300)
    } catch (e: any) {
      toast({
        title: t("common.error"),
        description: e?.message || t("apps.taskManager.daemons.autostartFailed"),
        variant: "destructive",
      })
    }
  }

  const stateColor = (state: string) => {
    switch (state) {
      case "running":
        return "text-green-600 bg-green-50"
      case "starting":
        return "text-blue-600 bg-blue-50"
      case "restarting":
        return "text-amber-600 bg-amber-50"
      case "stopping":
        return "text-orange-600 bg-orange-50"
      case "failed":
        return "text-red-600 bg-red-50"
      default:
        return "text-slate-500 bg-slate-50"
    }
  }

  const stateLabel = (state: string) => {
    switch (state) {
      case "running":
        return t("apps.taskManager.daemons.stateLabel.running")
      case "starting":
        return t("apps.taskManager.daemons.stateLabel.starting")
      case "restarting":
        return t("apps.taskManager.daemons.stateLabel.restarting")
      case "stopping":
        return t("apps.taskManager.daemons.stateLabel.stopping")
      case "failed":
        return t("apps.taskManager.daemons.stateLabel.failed")
      case "stopped":
        return t("apps.taskManager.daemons.stateLabel.stopped")
      default:
        return state
    }
  }

  const thClass =
    "px-2 py-1.5 text-left text-[0.625rem] font-semibold text-slate-500 uppercase tracking-wider cursor-pointer hover:text-slate-700 transition-colors select-none whitespace-nowrap"

  const formatBytes = (bytes: number) => {
    if (!bytes || bytes === 0) return "—"
    const k = 1024
    const sizes = ["B", "KB", "MB", "GB"]
    const i = Math.floor(Math.log(bytes) / Math.log(k))
    return (bytes / Math.pow(k, i)).toFixed(1) + " " + sizes[i]
  }

  const formatUptime = (sec?: number) => {
    if (!sec || sec <= 0) return "—"
    if (sec < 60) return `${sec}s`
    if (sec < 3600) return `${Math.floor(sec / 60)}m ${sec % 60}s`
    const h = Math.floor(sec / 3600)
    const m = Math.floor((sec % 3600) / 60)
    return `${h}h ${m}m`
  }

  return (
    <div className="h-full flex flex-col gap-2">
      <div className="flex items-center justify-between">
        <div className="text-[0.6875rem] text-slate-400">
          {t("apps.taskManager.daemons.count", { count: procs.length })}
          {procs.filter((p) => p.state === "running").length > 0 && (
            <span className="ml-2 text-green-600">
              {t("apps.taskManager.daemons.runningCount", {
                count: procs.filter((p) => p.state === "running").length,
              })}
            </span>
          )}
        </div>
      </div>

      <div className="flex-1 overflow-auto rounded-lg border border-slate-100 bg-white/50">
        <table className="w-full text-[0.6875rem]">
          <thead className="sticky top-0 bg-slate-50/95 backdrop-blur-sm z-10 border-b border-slate-100">
            <tr>
              <th className={thClass} onClick={() => handleSort("appId")}>
                <span className="flex items-center gap-1">
                  {t("apps.taskManager.daemons.appId")} <SortIcon field="appId" />
                </span>
              </th>
              <th className={thClass} onClick={() => handleSort("name")}>
                <span className="flex items-center gap-1">
                  {t("apps.taskManager.daemons.name")} <SortIcon field="name" />
                </span>
              </th>
              <th className={thClass} onClick={() => handleSort("state")} style={{ width: 92 }}>
                <span className="flex items-center gap-1">
                  {t("apps.taskManager.daemons.status")} <SortIcon field="state" />
                </span>
              </th>
              <th className={thClass} style={{ width: 60 }}>
                {t("apps.taskManager.daemons.autostart")}
              </th>
              <th className={thClass} onClick={() => handleSort("pid")} style={{ width: 64 }}>
                <span className="flex items-center gap-1">
                  {t("apps.taskManager.daemons.pid")} <SortIcon field="pid" />
                </span>
              </th>
              <th className={thClass} onClick={() => handleSort("memory")} style={{ width: 70 }}>
                <span className="flex items-center gap-1">
                  {t("apps.taskManager.daemons.memory")} <SortIcon field="memory" />
                </span>
              </th>
              <th className={thClass} onClick={() => handleSort("uptimeSec")} style={{ width: 76 }}>
                <span className="flex items-center gap-1">
                  {t("apps.taskManager.daemons.uptime")} <SortIcon field="uptimeSec" />
                </span>
              </th>
              <th className={thClass} onClick={() => handleSort("restartCount")} style={{ width: 92 }}>
                <span className="flex items-center gap-1">
                  {t("apps.taskManager.daemons.policy")} <SortIcon field="restartCount" />
                </span>
              </th>
              <th className={thClass}>{t("apps.taskManager.daemons.errorInfo")}</th>
              <th className={thClass} style={{ width: 170 }}>
                {t("apps.taskManager.daemons.actions")}
              </th>
            </tr>
          </thead>
          <tbody>
            {procs.map((p) => {
              const isActive = p.state === "running" || p.state === "starting" || p.state === "restarting"
              return (
                <tr
                  key={p.appId}
                  className="border-b border-slate-50 hover:bg-slate-50/80"
                  onContextMenu={(e) => onContextMenu?.(e, p.appId)}
                >
                  <td className="px-2 py-1.5 text-slate-700 font-mono text-[0.625rem]" title={p.execPath || p.appId}>
                    {p.appId}
                  </td>
                  <td className="px-2 py-1.5 text-slate-600">{p.name || p.appId}</td>
                  <td className="px-2 py-1.5">
                    <span
                      className={`inline-block px-1.5 py-0.5 rounded text-[0.625rem] font-medium ${stateColor(p.state)}`}
                      title={p.activeState ? `${p.activeState} (${p.subState || ""})` : p.state}
                    >
                      {stateLabel(p.state)}
                    </span>
                  </td>
                  <td className="px-2 py-1.5">
                    <button
                      onClick={() => toggleAutostart(p.appId, !!p.autostart)}
                      className={`inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded text-[0.5625rem] font-medium transition-colors ${
                        p.autostart
                          ? "text-green-600 bg-green-50 hover:bg-green-100"
                          : "text-slate-400 bg-slate-50 hover:bg-slate-100"
                      }`}
                      title={
                        p.autostart
                          ? t("apps.taskManager.daemons.autostartTitleOn")
                          : t("apps.taskManager.daemons.autostartTitleOff")
                      }
                    >
                      <Power className="w-3 h-3" />
                      {p.autostart ? t("apps.taskManager.daemons.autostartOn") : t("apps.taskManager.daemons.autostartOff")}
                    </button>
                  </td>
                  <td className="px-2 py-1.5 text-slate-600 font-mono text-[0.625rem]">
                    {p.pid && p.pid > 0 ? p.pid : "—"}
                  </td>
                  <td className="px-2 py-1.5 text-slate-600">{formatBytes(p.memory || 0)}</td>
                  <td className="px-2 py-1.5 text-slate-600 font-mono text-[0.625rem]">
                    {formatUptime(p.uptimeSec)}
                  </td>
                  <td className="px-2 py-1.5 text-slate-500 text-[0.625rem]">
                    <span>{p.restartPolicy || "on-failure"}</span>
                    {(p.restartCount || 0) > 0 && (
                      <span className="ml-1 text-amber-600 font-mono">↻{p.restartCount}</span>
                    )}
                  </td>
                  <td className="px-2 py-1.5 text-red-500 truncate max-w-[12.5rem] text-[0.625rem]" title={p.error || ""}>
                    {p.error || "—"}
                  </td>
                  <td className="px-2 py-1.5">
                    <div className="flex items-center gap-1">
                      {isActive ? (
                        <>
                          <button
                            onClick={() => doAction("proc.stop", p.appId, t("apps.taskManager.daemons.stopSuccess"))}
                            disabled={loading === p.appId}
                            className="flex items-center gap-0.5 px-1.5 py-0.5 text-[0.5625rem] text-red-600 hover:bg-red-50 rounded transition-colors disabled:opacity-50"
                            title={t("apps.taskManager.daemonMenu.stop")}
                          >
                            <Square className="w-3 h-3" />
                            {t("apps.taskManager.daemonMenu.stop")}
                          </button>
                          <button
                            onClick={() => doAction("proc.restart", p.appId, t("apps.taskManager.daemons.restartSuccess"))}
                            disabled={loading === p.appId}
                            className="flex items-center gap-0.5 px-1.5 py-0.5 text-[0.5625rem] text-blue-600 hover:bg-blue-50 rounded transition-colors disabled:opacity-50"
                            title={t("apps.taskManager.daemonMenu.restart")}
                          >
                            <RotateCw className="w-3 h-3" />
                            {t("apps.taskManager.daemonMenu.restart")}
                          </button>
                        </>
                      ) : (
                        <button
                          onClick={() => doAction("proc.start", p.appId, t("apps.taskManager.daemons.startSuccess"))}
                          disabled={loading === p.appId}
                          className="flex items-center gap-0.5 px-1.5 py-0.5 text-[0.5625rem] text-green-600 hover:bg-green-50 rounded transition-colors disabled:opacity-50"
                          title={t("apps.taskManager.daemonMenu.start")}
                        >
                          <Play className="w-3 h-3" />
                          {t("apps.taskManager.daemonMenu.start")}
                        </button>
                      )}
                      <button
                        onClick={() => setLogsAppId(p.appId)}
                        className="flex items-center gap-0.5 px-1.5 py-0.5 text-[0.5625rem] text-slate-600 hover:bg-slate-100 rounded transition-colors"
                        title={t("apps.taskManager.daemonMenu.logs")}
                      >
                        <FileText className="w-3 h-3" />
                      </button>
                    </div>
                  </td>
                </tr>
              )
            })}
            {procs.length === 0 && (
              <tr>
                <td colSpan={10} className="text-center py-8 text-slate-400 text-[0.75rem]">
                  {t("apps.taskManager.daemons.empty")}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {logsAppId && <ProcLogsModal appId={logsAppId} onClose={() => setLogsAppId(null)} />}
    </div>
  )
}
