import { useState, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { Settings2, X, Plus, Trash2, Loader2, Check } from 'lucide-react'
import { request } from '@/stores/webSocketStore'

interface AIProvider {
  id: string
  name: string
  baseUrl: string
  apiKey: string
  models: string[]
  apiFormat?: 'openai' | 'anthropic' | 'responses'
  proxy?: string
  maxTokens?: number
  maxInputTokens?: number
  maxToolRounds?: number
  rpm?: number
  recentMessages?: number
}

interface AIMultiConfig {
  providers: AIProvider[]
}

function newProvider(): AIProvider {
  return { id: `p-${Date.now()}`, name: '', baseUrl: '', apiKey: '', models: [''] }
}

function emptyMultiConfig(): AIMultiConfig {
  return { providers: [newProvider()] }
}

function Field({ label, value, onChange, placeholder, type = 'text' }: {
  label: string; value: string; onChange: (v: string) => void; placeholder: string; type?: string
}) {
  return (
    <div>
      <label className="block text-xs font-medium text-slate-500 mb-1">{label}</label>
      <input
        type={type}
        value={value}
        onChange={e => onChange(e.target.value)}
        placeholder={placeholder}
        className="w-full px-3 py-2 rounded-lg border border-slate-200 text-sm focus:outline-none focus:ring-2 focus:ring-violet-300 bg-white"
      />
    </div>
  )
}

export function ConfigPanel({ onClose }: { onClose: (saved?: boolean) => void }) {
  const { t } = useTranslation()
  const [cfg, setCfg] = useState<AIMultiConfig>(emptyMultiConfig)
  const [activeTab, setActiveTab] = useState(0)
  const [saving, setSaving] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [errorMsg, setErrorMsg] = useState('')

  useEffect(() => {
    request('config.get', { key: 'ai_config' }).then((data: any) => {
      const value = data?.value
      if (value) {
        const raw = typeof value === 'string' ? JSON.parse(value) : value
        if (raw.providers) {
          setCfg(raw as AIMultiConfig)
        }
      }
      setLoaded(true)
    }).catch(() => setLoaded(true))
  }, [])

  const provider = cfg.providers[activeTab]

  const updateProvider = (patch: Partial<AIProvider>) => {
    setCfg(prev => {
      const providers = [...prev.providers]
      providers[activeTab] = { ...providers[activeTab], ...patch }
      return { ...prev, providers }
    })
  }

  const addProvider = () => {
    setCfg(prev => ({ ...prev, providers: [...prev.providers, newProvider()] }))
    setActiveTab(cfg.providers.length)
  }

  const removeProvider = (idx: number) => {
    if (cfg.providers.length <= 1) return
    setCfg(prev => {
      const providers = prev.providers.filter((_, i) => i !== idx)
      return { ...prev, providers }
    })
    if (activeTab >= cfg.providers.length - 1) setActiveTab(Math.max(0, activeTab - 1))
  }

  const updateModel = (mIdx: number, val: string) => {
    const models = [...provider.models]
    models[mIdx] = val
    updateProvider({ models })
  }

  const addModel = () => updateProvider({ models: [...provider.models, ''] })

  const removeModel = (mIdx: number) => {
    if (provider.models.length <= 1) return
    updateProvider({ models: provider.models.filter((_, i) => i !== mIdx) })
  }

  const parseOptionalInt = (v: string): number | undefined => {
    const trimmed = v.trim()
    if (!trimmed) return undefined
    const n = parseInt(trimmed, 10)
    return Number.isFinite(n) && n > 0 ? n : undefined
  }

  const handleSave = async () => {
    setErrorMsg('')
    for (let i = 0; i < cfg.providers.length; i++) {
      const p = cfg.providers[i]
      if (!p.baseUrl.trim()) {
        setActiveTab(i)
        setErrorMsg(t('apps.aiChat.configPanel.validationMissingUrl'))
        return
      }
      if (!p.apiKey.trim()) {
        setActiveTab(i)
        setErrorMsg(t('apps.aiChat.configPanel.validationMissingKey'))
        return
      }
      if (p.models.filter(m => m.trim() !== '').length === 0) {
        setActiveTab(i)
        setErrorMsg(t('apps.aiChat.configPanel.validationMissingModel'))
        return
      }
    }

    setSaving(true)
    try {
      const cleaned: AIMultiConfig = {
        providers: cfg.providers.map(p => ({
          ...p,
          name: p.name.trim(),
          baseUrl: p.baseUrl.trim(),
          apiKey: p.apiKey.trim(),
          proxy: p.proxy?.trim() || undefined,
          models: p.models.map(m => m.trim()).filter(Boolean),
          maxTokens: p.maxTokens || 4096,
          maxInputTokens: p.maxInputTokens || 128000,
          maxToolRounds: p.maxToolRounds || 25,
          rpm: p.rpm || 10,
          recentMessages: p.recentMessages || 5,
        }))
      }
      await request('config.set', {
        key: 'ai_config',
        value: JSON.stringify(cleaned)
      })
      onClose(true)
    } catch {
      setErrorMsg(t('apps.aiChat.configPanel.saveFailed'))
    } finally {
      setSaving(false)
    }
  }

  if (!loaded) return <div className="p-4 text-center text-sm text-slate-400">{t('apps.aiChat.configPanel.loading')}</div>

  return (
    <div className="absolute inset-0 z-10 bg-white/95 backdrop-blur-sm flex flex-col">
      <div className="flex items-center justify-between px-4 py-3 border-b">
        <div className="flex items-center gap-2 text-sm font-medium text-slate-700">
          <Settings2 className="h-4 w-4" />
          {t('apps.aiChat.configPanel.title')}
        </div>
        <button onClick={() => onClose()} className="p-1 rounded hover:bg-slate-100">
          <X className="h-4 w-4 text-slate-400" />
        </button>
      </div>
      <div className="flex-1 flex overflow-hidden">
        {/* Left: provider tabs */}
        <div className="w-36 border-r border-slate-200 flex flex-col bg-slate-50/80">
          <div className="flex-1 overflow-auto">
            {cfg.providers.map((p, i) => (
              <div
                key={p.id}
                className={`group flex items-center px-3 py-2 text-xs cursor-pointer transition-colors ${
                  i === activeTab ? 'bg-violet-100 text-violet-700' : 'text-slate-600 hover:bg-slate-100'
                }`}
                onClick={() => setActiveTab(i)}
              >
                <span className="truncate flex-1">{p.name || t('apps.aiChat.configPanel.unnamed')}</span>
                {cfg.providers.length > 1 && (
                  <button
                    className="opacity-0 group-hover:opacity-100 p-0.5 rounded hover:bg-red-100 transition-opacity"
                    onClick={e => { e.stopPropagation(); removeProvider(i) }}
                  >
                    <X className="h-3 w-3 text-red-400" />
                  </button>
                )}
              </div>
            ))}
          </div>
          <div className="p-2 border-t border-slate-200">
            <button onClick={addProvider} className="w-full flex items-center justify-center gap-1 px-2 py-1.5 rounded-lg text-xs font-medium text-violet-600 hover:bg-violet-50 border border-violet-200">
              <Plus className="h-3 w-3" /> {t('apps.aiChat.configPanel.addProvider')}
            </button>
          </div>
        </div>

        {/* Right: provider detail */}
        <div className="flex-1 overflow-auto p-4 space-y-3">
          {provider && (
            <>
              <Field label={t('apps.aiChat.configPanel.providerName')} value={provider.name} onChange={v => updateProvider({ name: v })} placeholder="DeepSeek" />
              <Field label={t('apps.aiChat.configPanel.apiUrl')} value={provider.baseUrl} onChange={v => updateProvider({ baseUrl: v })} placeholder="https://api.deepseek.com" />
              <Field label={t('apps.aiChat.configPanel.apiKey')} value={provider.apiKey} onChange={v => updateProvider({ apiKey: v })} placeholder={t('apps.aiChat.configPanel.apiKeyPlaceholder')} type="password" />
              <div>
                <label className="block text-xs font-medium text-slate-500 mb-1">{t('apps.aiChat.configPanel.apiType')}</label>
                <div className="flex gap-2">
                  {(['openai', 'anthropic', 'responses'] as const).map(fmt => (
                    <button
                      key={fmt}
                      onClick={() => updateProvider({ apiFormat: fmt })}
                      className={`px-3 py-1.5 rounded-lg text-xs font-medium border transition-colors ${
                        (provider.apiFormat || 'openai') === fmt
                          ? 'bg-violet-100 border-violet-300 text-violet-700'
                          : 'bg-white border-slate-200 text-slate-500 hover:bg-slate-50'
                      }`}
                    >
                      {fmt === 'openai' ? t('apps.aiChat.configPanel.openaiCompatible') : fmt === 'anthropic' ? t('apps.aiChat.configPanel.anthropic') : t('apps.aiChat.configPanel.responsesApi')}
                    </button>
                  ))}
                </div>
              </div>
              <div>
                <label className="block text-xs font-medium text-slate-500 mb-1">{t('apps.aiChat.configPanel.modelList')}</label>
                <div className="space-y-1.5">
                  {provider.models.map((m, mi) => (
                    <div key={mi} className="flex items-center gap-1.5">
                      <input
                        value={m}
                        onChange={e => updateModel(mi, e.target.value)}
                        placeholder={t('apps.aiChat.configPanel.modelNamePlaceholder')}
                        className="flex-1 px-3 py-1.5 rounded-lg border border-slate-200 text-sm focus:outline-none focus:ring-2 focus:ring-violet-300 bg-white"
                      />
                      {provider.models.length > 1 && (
                        <button onClick={() => removeModel(mi)} className="p-1 rounded hover:bg-red-50">
                          <Trash2 className="h-3.5 w-3.5 text-red-400" />
                        </button>
                      )}
                    </div>
                  ))}
                  <button onClick={addModel} className="flex items-center gap-1 text-xs text-violet-500 hover:text-violet-700 mt-1">
                    <Plus className="h-3 w-3" /> {t('apps.aiChat.configPanel.addModel')}
                  </button>
                </div>
              </div>
              <hr className="border-slate-200" />
              <div className="text-xs font-medium text-slate-600 mb-2">{t('apps.aiChat.configPanel.providerConfig')}</div>
              <Field label={t('apps.aiChat.configPanel.proxyOptional')} value={provider.proxy || ''} onChange={v => updateProvider({ proxy: v })} placeholder="http://127.0.0.1:7890 or socks5://127.0.0.1:1080" />
              <Field label={t('apps.aiChat.configPanel.maxOutputTokens')} value={provider.maxTokens !== undefined ? String(provider.maxTokens) : ''} onChange={v => updateProvider({ maxTokens: parseOptionalInt(v) })} placeholder="4096" type="number" />
              <Field label={t('apps.aiChat.configPanel.maxInputTokens')} value={provider.maxInputTokens !== undefined ? String(provider.maxInputTokens) : ''} onChange={v => updateProvider({ maxInputTokens: parseOptionalInt(v) })} placeholder="128000" type="number" />
              <Field label={t('apps.aiChat.configPanel.maxToolRounds')} value={provider.maxToolRounds !== undefined ? String(provider.maxToolRounds) : ''} onChange={v => updateProvider({ maxToolRounds: parseOptionalInt(v) })} placeholder="25" type="number" />
              <Field label={t('apps.aiChat.configPanel.rpm')} value={provider.rpm !== undefined ? String(provider.rpm) : ''} onChange={v => updateProvider({ rpm: parseOptionalInt(v) })} placeholder="10" type="number" />
              <Field label={t('apps.aiChat.configPanel.recentMessages')} value={provider.recentMessages !== undefined ? String(provider.recentMessages) : ''} onChange={v => updateProvider({ recentMessages: parseOptionalInt(v) })} placeholder="5" type="number" />
            </>
          )}
        </div>
      </div>
      <div className="px-4 py-3 border-t space-y-2">
        {errorMsg && <div className="text-xs text-red-500">{errorMsg}</div>}
        <button
          onClick={handleSave}
          disabled={saving}
          className="w-full flex items-center justify-center gap-2 px-4 py-2 rounded-lg bg-violet-500 text-white text-sm font-medium hover:bg-violet-600 disabled:opacity-40 disabled:cursor-not-allowed transition-colors"
        >
          {saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Check className="h-4 w-4" />}
          {t('apps.aiChat.configPanel.save')}
        </button>
      </div>
    </div>
  )
}
