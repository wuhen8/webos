import i18n from '@/i18n'
import type { AppConfig } from '@/types'

export const manifest: AppConfig = {
  id: 'taskManager',
  name: 'i18n:apps.taskManager.name',
  icon: 'Activity',
  gradient: 'from-orange-400 to-orange-600',
  shadow: 'shadow-orange-500/30',
  defaultSize: { width: 960, height: 640 },
  defaultPosition: { xOffset: 80, yOffset: 60 },
  singleton: true,
  showInDock: false,
  dockOrder: 50,
  menus: [],
  contextMenus: {
    process: {
      id: 'process',
      items: [
        { id: 'process-sigterm', label: i18n.t('apps.taskManager.processMenu.sigterm'), icon: 'XCircle', action: 'process.sigterm' },
        { id: 'process-sigkill', label: i18n.t('apps.taskManager.processMenu.sigkill'), icon: 'Skull', action: 'process.sigkill', variant: 'danger', dividerAfter: true },
        { id: 'process-sighup', label: i18n.t('apps.taskManager.processMenu.sighup'), icon: 'RefreshCw', action: 'process.sighup' },
        { id: 'process-sigusr1', label: i18n.t('apps.taskManager.processMenu.sigusr1'), icon: 'Send', action: 'process.sigusr1' },
        { id: 'process-sigusr2', label: i18n.t('apps.taskManager.processMenu.sigusr2'), icon: 'Send', action: 'process.sigusr2' },
      ],
    },
    service: {
      id: 'service',
      items: [
        { id: 'service-start', label: i18n.t('apps.taskManager.serviceMenu.start'), icon: 'Play', action: 'service.start' },
        { id: 'service-stop', label: i18n.t('apps.taskManager.serviceMenu.stop'), icon: 'Square', action: 'service.stop' },
        { id: 'service-restart', label: i18n.t('apps.taskManager.serviceMenu.restart'), icon: 'RotateCcw', action: 'service.restart' },
        { id: 'service-reload', label: i18n.t('apps.taskManager.serviceMenu.reload'), icon: 'RefreshCw', action: 'service.reload', dividerAfter: true },
        { id: 'service-enable', label: i18n.t('apps.taskManager.serviceMenu.enable'), icon: 'CheckCircle', action: 'service.enable' },
        { id: 'service-disable', label: i18n.t('apps.taskManager.serviceMenu.disable'), icon: 'XCircle', action: 'service.disable', variant: 'danger' },
      ],
    },
    daemon: {
      id: 'daemon',
      items: [
        { id: 'daemon-start', label: i18n.t('apps.taskManager.daemonMenu.start'), icon: 'Play', action: 'proc.start' },
        { id: 'daemon-stop', label: i18n.t('apps.taskManager.daemonMenu.stop'), icon: 'Square', action: 'proc.stop' },
        { id: 'daemon-restart', label: i18n.t('apps.taskManager.daemonMenu.restart'), icon: 'RotateCcw', action: 'proc.restart' },
        { id: 'daemon-logs', label: i18n.t('apps.taskManager.daemonMenu.logs'), icon: 'FileText', action: 'proc.logs', dividerAfter: true },
        { id: 'daemon-enable', label: i18n.t('apps.taskManager.daemonMenu.enableAutostart'), icon: 'CheckCircle', action: 'proc.enable' },
        { id: 'daemon-disable', label: i18n.t('apps.taskManager.daemonMenu.disableAutostart'), icon: 'XCircle', action: 'proc.disable', variant: 'danger' },
      ],
    },
  },
}
