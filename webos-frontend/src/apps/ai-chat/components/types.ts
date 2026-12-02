import i18n from '@/i18n'
import { Terminal, FileText, FolderOpen, Download, Upload, Pencil, Trash2, AppWindow, Paperclip, PlayCircle, ListChecks, Clock, Wrench, Search, Sparkles } from 'lucide-react'
import type { ToolCall, ToolResult, TokenUsage, MediaAttachment } from '../chatService'

// ── Types ──

export interface MessageBlock {
  id: string
  type: 'user' | 'assistant' | 'thinking' | 'tool_call' | 'tool_result' | 'error' | 'command' | 'media'
  content: string
  toolCall?: ToolCall
  toolResult?: ToolResult
  shellOutput?: { stdout: string; stderr: string }
  media?: MediaAttachment
  timestamp: number
  usage?: TokenUsage
}

export interface Conversation {
  id: string
  title: string
  providerId?: string
  model?: string
}

export interface CommandDef {
  Name: string
  Aliases: string[]
  Description: string
  Category: string
  CategoryLabel: string
  CategoryOrder: number
  Args: string
}

// ── Tool display helpers ──

export const toolMeta: Record<string, { icon: typeof Terminal; label: string; color: string }> = {
  shell:                  { icon: Terminal,   label: 'Shell',                                       color: 'text-gray-700 bg-gray-50 border-gray-300' },
  execute_code:           { icon: Terminal,   label: i18n.t('apps.aiChat.tools.executeCode'),       color: 'text-amber-600 bg-amber-50 border-amber-200' },
  read_file:              { icon: FileText,   label: i18n.t('apps.aiChat.tools.readFile'),          color: 'text-blue-600 bg-blue-50 border-blue-200' },
  write_file:             { icon: FileText,   label: i18n.t('apps.aiChat.tools.writeFile'),         color: 'text-green-600 bg-green-50 border-green-200' },
  edit_file:              { icon: Pencil,     label: i18n.t('apps.aiChat.tools.editFile'),          color: 'text-orange-600 bg-orange-50 border-orange-200' },
  undo_file:              { icon: Trash2,     label: i18n.t('apps.aiChat.tools.undoFile'),          color: 'text-red-600 bg-red-50 border-red-200' },
  list_files:             { icon: FolderOpen, label: i18n.t('apps.aiChat.tools.listFiles'),         color: 'text-purple-600 bg-purple-50 border-purple-200' },
  download_to_sandbox:    { icon: Download,   label: i18n.t('apps.aiChat.tools.downloadToSandbox'), color: 'text-cyan-600 bg-cyan-50 border-cyan-200' },
  upload_from_sandbox:    { icon: Upload,     label: i18n.t('apps.aiChat.tools.uploadFromSandbox'), color: 'text-teal-600 bg-teal-50 border-teal-200' },
  open_ui:                { icon: AppWindow,  label: i18n.t('apps.aiChat.tools.openUi'),            color: 'text-indigo-600 bg-indigo-50 border-indigo-200' },
  send_file:              { icon: Paperclip,  label: i18n.t('apps.aiChat.tools.sendFile'),          color: 'text-sky-600 bg-sky-50 border-sky-200' },
  submit_background_task: { icon: PlayCircle, label: i18n.t('apps.aiChat.tools.submitBackgroundTask'), color: 'text-emerald-600 bg-emerald-50 border-emerald-200' },
  query_tasks:            { icon: ListChecks, label: i18n.t('apps.aiChat.tools.queryTasks'),        color: 'text-slate-600 bg-slate-50 border-slate-200' },
  manage_scheduled_jobs:  { icon: Clock,      label: i18n.t('apps.aiChat.tools.manageScheduledJobs'), color: 'text-amber-600 bg-amber-50 border-amber-200' },
  system_manage:          { icon: Wrench,     label: i18n.t('apps.aiChat.tools.systemManage'),      color: 'text-violet-600 bg-violet-50 border-violet-200' },
  string_search:          { icon: Search,     label: i18n.t('apps.aiChat.tools.stringSearch'),      color: 'text-blue-600 bg-blue-50 border-blue-200' },
  activate_skill:         { icon: Sparkles,   label: i18n.t('apps.aiChat.tools.activateSkill'),     color: 'text-fuchsia-600 bg-fuchsia-50 border-fuchsia-200' },
  search_skills:          { icon: Search,     label: i18n.t('apps.aiChat.tools.searchSkills'),      color: 'text-fuchsia-600 bg-fuchsia-50 border-fuchsia-200' },
}

export function formatJSON(s: string): string {
  try {
    return JSON.stringify(JSON.parse(s), null, 2)
  } catch {
    return s
  }
}
