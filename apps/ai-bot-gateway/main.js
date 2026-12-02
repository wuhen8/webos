const APP_ID = 'ai-bot-gateway'
const activeInstances = new WeakMap()

export async function mount(ctx) {
  const { container, sdk } = ctx
  sdk.window.setTitle('AI Bot 网关')

  const state = {
    webosConnected: false,
    webosError: '',
    serviceDown: false,
    serviceError: '',
    channels: [],
    selectedId: 'telegram',
    drafts: {}, // id -> { enabled, proxyMode, proxy, allowedIdsText, settings }
    logs: [],
    saving: false,
    busyAction: false,
    qrBusy: false,
    lastWxQRStatus: 'idle',
    mainScrollTop: 0,
    sidebarScrollTop: 0,
    toastText: '',
    destroyed: false,
    timer: null,
    toastTimer: null,
  }

  function renderToastOnly() {
    const root = container.querySelector('.abg-root')
    if (!root) {
      render()
      return
    }
    let toastEl = root.querySelector('.abg-toast')
    if (state.toastText) {
      if (!toastEl) {
        toastEl = document.createElement('div')
        toastEl.className = 'abg-toast'
        root.appendChild(toastEl)
      }
      toastEl.textContent = state.toastText
    } else if (toastEl) {
      toastEl.remove()
    }
  }

  function showToast(msg) {
    state.toastText = msg
    renderToastOnly()
    if (state.toastTimer) clearTimeout(state.toastTimer)
    state.toastTimer = setTimeout(() => {
      state.toastText = ''
      if (!state.destroyed) renderToastOnly()
    }, 2600)
  }

  function resolveProxyMode(cfg) {
    if (cfg?.proxyMode) return cfg.proxyMode
    return (cfg?.proxy || '').trim() ? 'custom' : 'direct'
  }

  function proxySummary(cfg) {
    const mode = resolveProxyMode(cfg)
    if (mode === 'custom') return { cls: 'proxy', text: '自定义代理' }
    if (mode === 'system') return { cls: 'proxy', text: '系统代理' }
    return { cls: '', text: '直连' }
  }

  function ensureDraft(ch) {
    if (!state.drafts[ch.id]) {
      state.drafts[ch.id] = {
        enabled: !!ch.config?.enabled,
        proxyMode: resolveProxyMode(ch.config),
        proxy: ch.config?.proxy || '',
        allowedIdsText: (ch.config?.allowedIds || []).join(', '),
        settings: { ...(ch.config?.settings || {}) },
      }
    }
  }

  async function apiJSON(path, init) {
    const resp = await sdk.appFetch(path, init)
    const text = await resp.text()
    let data = {}
    try { data = JSON.parse(text) } catch {}
    if (!resp.ok) {
      const err = new Error(data.error || `HTTP ${resp.status}`)
      err.status = resp.status
      throw err
    }
    return data
  }

  async function refreshState(syncDrafts = false) {
    const wasDown = state.serviceDown
    try {
      const data = await apiJSON('/api/state')
      state.serviceDown = false
      state.serviceError = ''
      state.webosConnected = !!data.webosConnected
      state.webosError = data.webosError || ''
      state.channels = data.channels || []
      for (const ch of state.channels) {
        const oldDraft = state.drafts[ch.id]
        let forceSync = syncDrafts || !oldDraft
        if (!forceSync && ch.id === 'weixin') {
          const backendTok = ch.config?.settings?.bot_token || ''
          const draftTok = oldDraft?.settings?.bot_token || ''
          const qrConfirmed = ch.extra?.qrStatus === 'confirmed' && state.lastWxQRStatus !== 'confirmed'
          if (qrConfirmed || (backendTok && !draftTok)) {
            forceSync = true
          }
        }
        if (forceSync) {
          state.drafts[ch.id] = null
          ensureDraft(ch)
        }
      }

      const wx = state.channels.find((c) => c.id === 'weixin')
      if (wx) {
        const newQRStatus = wx.extra?.qrStatus || 'idle'
        if (newQRStatus !== state.lastWxQRStatus) {
          if (newQRStatus === 'scaned') {
            showToast('已扫码，请在手机微信中确认登录')
          } else if (newQRStatus === 'confirmed') {
            showToast('微信扫码登录成功，通道已自动启动！')
          } else if (newQRStatus === 'expired' && state.lastWxQRStatus !== 'idle') {
            showToast('微信二维码已过期，请重新生成')
          }
          state.lastWxQRStatus = newQRStatus
        }
      }

      if (!state.channels.some((c) => c.id === state.selectedId) && state.channels.length > 0) {
        state.selectedId = state.channels[0].id
      }
      await refreshLogs()
    } catch (e) {
      if (e.status === 503 || e.status === 502) {
        state.serviceDown = true
        state.serviceError = e.message
      } else {
        state.serviceError = e.message
      }
    }
    if (!state.destroyed) {
      if (wasDown !== state.serviceDown || syncDrafts) {
        render()
      } else if (!patchLiveDOM()) {
        render()
      }
    }
  }

  async function refreshLogs() {
    if (state.serviceDown || !state.selectedId) return
    try {
      const data = await apiJSON(`/api/channels/${encodeURIComponent(state.selectedId)}/logs`)
      state.logs = data.logs || []
    } catch {}
  }

  async function startGatewayBinary() {
    try {
      await sdk.request('proc.start', { appId: APP_ID })
      showToast('网关服务已启动')
      setTimeout(() => refreshState(true), 600)
    } catch (e) {
      showToast('启动失败: ' + e.message)
    }
  }

  async function saveSelectedChannel() {
    const ch = state.channels.find((c) => c.id === state.selectedId)
    if (!ch) return
    const draft = state.drafts[ch.id]
    if (!draft) return

    const allowedIds = draft.allowedIdsText
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean)

    state.saving = true
    render()
    try {
      await apiJSON(`/api/channels/${encodeURIComponent(ch.id)}/config`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          id: ch.id,
          enabled: !!draft.enabled,
          proxyMode: draft.proxyMode || 'direct',
          proxy: draft.proxy.trim(),
          allowedIds,
          settings: draft.settings,
        }),
      })
      showToast(`${ch.displayName} 配置已保存并应用`)
      await refreshState(true)
    } catch (e) {
      showToast('保存失败: ' + e.message)
    } finally {
      state.saving = false
      if (!state.destroyed) render()
    }
  }

  async function channelAction(action) {
    const ch = state.channels.find((c) => c.id === state.selectedId)
    if (!ch) return
    state.busyAction = true
    render()
    try {
      await apiJSON(`/api/channels/${encodeURIComponent(ch.id)}/${action}`, { method: 'POST' })
      showToast(`${ch.displayName} ${action === 'start' ? '已启动' : action === 'stop' ? '已停止' : '已重启'}`)
      await refreshState(false)
    } catch (e) {
      showToast('操作失败: ' + e.message)
    } finally {
      state.busyAction = false
      if (!state.destroyed) render()
    }
  }

  async function startWeixinQR() {
    state.qrBusy = true
    const qrBtn = container.querySelector('[data-act="qr-start"]')
    if (qrBtn) {
      qrBtn.disabled = true
      qrBtn.textContent = '生成中...'
    }
    try {
      const res = await apiJSON('/api/channels/weixin/action', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ action: 'qr_start', payload: {} }),
      })
      const wx = state.channels.find((c) => c.id === 'weixin')
      if (wx && res?.data) {
        wx.extra = res.data
        state.lastWxQRStatus = res.data.qrStatus || 'wait'
      }
      showToast('二维码已生成，请使用微信扫码')
      await refreshState(false)
      scheduleNextPoll(1200)
    } catch (e) {
      showToast('获取二维码失败: ' + e.message)
    } finally {
      state.qrBusy = false
      const btn = container.querySelector('[data-act="qr-start"]')
      if (btn) {
        btn.disabled = false
        btn.textContent = '生成 / 刷新登录二维码'
      }
    }
  }

  async function clearSelectedLogs() {
    if (!state.selectedId) return
    try {
      await apiJSON(`/api/channels/${encodeURIComponent(state.selectedId)}/logs`, { method: 'DELETE' })
      state.logs = []
      render()
    } catch (e) {
      showToast('清空日志失败: ' + e.message)
    }
  }

  function statusBadgeInfo(st) {
    switch (st) {
      case 'running': return { cls: 'ok', text: '运行中' }
      case 'starting': return { cls: 'warn', text: '启动中' }
      case 'reconnecting': return { cls: 'warn', text: '重连中' }
      case 'error': return { cls: 'err', text: '异常' }
      default: return { cls: '', text: '已停止' }
    }
  }

  function formatTime(ts) {
    if (!ts) return ''
    const d = new Date(ts)
    const p = (n) => String(n).padStart(2, '0')
    return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
  }

  function esc(str) {
    return String(str ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
  }

  function qrStatusLabel(qrStatus) {
    return {
      idle: '未发起扫码',
      wait: '等待扫码中...',
      scaned: '已扫码，请在手机确认登录',
      confirmed: '登录成功，Token 已自动填入并启动',
      expired: '二维码已过期，请重新生成',
    }[qrStatus] || qrStatus
  }

  function renderLogsHTML() {
    if (state.logs.length === 0) return '<div style="color:#64748b;">暂无日志</div>'
    return state.logs.map((l) => `
      <div class="abg-log-line">
        <span class="abg-log-ts">${formatTime(l.timestamp)}</span>
        <span class="abg-log-lvl ${esc(l.level)}">[${esc(l.level)}]</span>
        <span>${esc(l.message)}</span>
      </div>
    `).join('')
  }

  function patchLiveDOM() {
    if (state.serviceDown) return false
    const selected = state.channels.find((c) => c.id === state.selectedId)
    const draft = selected ? state.drafts[selected.id] : null
    if (!selected || !draft) return false

    const card = container.querySelector(`[data-channel-card="${selected.id}"]`)
    if (!card) return false

    // If channel runtime state transitioned between stopped/error and active, re-render buttons cleanly (keeping scroll).
    const prevState = card.getAttribute('data-channel-state') || ''
    const wasActive = prevState === 'running' || prevState === 'starting' || prevState === 'reconnecting'
    const nowActive = selected.state === 'running' || selected.state === 'starting' || selected.state === 'reconnecting'
    if (wasActive !== nowActive) return false

    // If draft token/enabled changed (e.g. Weixin QR login confirmed), re-render form inputs cleanly (keeping scroll).
    const tokInput = card.querySelector('[data-setting="bot_token"]')
    if (tokInput && tokInput.value !== (draft.settings.bot_token ?? '')) return false
    const enabledInput = card.querySelector('[data-draft="enabled"]')
    if (enabledInput && enabledInput.checked !== !!draft.enabled) return false

    // Update header status pills
    const runningCount = state.channels.filter((c) => c.state === 'running').length
    const connPill = container.querySelector('#abg-conn-pill')
    if (connPill) {
      connPill.className = `abg-pill ${state.webosConnected ? 'ok' : 'warn'}`
      connPill.innerHTML = `<span class="abg-dot"></span>${state.webosConnected ? 'WebOS 已连接' : 'WebOS 重连中'}`
    }
    const runPill = container.querySelector('#abg-running-pill')
    if (runPill) {
      runPill.textContent = `${runningCount} / ${state.channels.length} 通道运行中`
    }

    // Update sidebar channel badges & counts
    for (const ch of state.channels) {
      const item = container.querySelector(`[data-select="${ch.id}"]`)
      if (!item) continue
      const b = statusBadgeInfo(ch.state)
      const pill = item.querySelector('.abg-pill')
      if (pill) {
        pill.className = `abg-pill ${b.cls}`
        pill.innerHTML = `<span class="abg-dot"></span>${b.text}`
      }
      const metaCnt = item.querySelector('.abg-ch-counts')
      if (metaCnt) metaCnt.textContent = `↓${ch.messagesIn || 0} ↑${ch.messagesOut || 0}`
    }

    // Update selected channel badge & error
    const badge = statusBadgeInfo(selected.state)
    card.setAttribute('data-channel-state', selected.state)
    const cardPill = card.querySelector('#abg-card-state-pill')
    if (cardPill) {
      cardPill.className = `abg-pill ${badge.cls}`
      cardPill.innerHTML = `<span class="abg-dot"></span>${badge.text}`
    }
    const errEl = card.querySelector('#abg-card-last-error')
    if (errEl) {
      if (selected.lastError) {
        errEl.style.display = ''
        errEl.textContent = '错误：' + selected.lastError
      } else {
        errEl.style.display = 'none'
      }
    }

    // Update Weixin QR box in-place WITHOUT recreating <img> if qrImgContent unchanged
    if (selected.id === 'weixin') {
      const extra = selected.extra || {}
      const qrImgContent = extra.qrImgContent || ''
      const qrSrc = extra.qrDataURL || (qrImgContent ? `https://api.qrserver.com/v1/create-qr-code/?size=200x200&data=${encodeURIComponent(qrImgContent)}` : '')
      const qrStatus = extra.qrStatus || 'idle'
      const imgWrap = card.querySelector('#abg-qr-img-wrap')
      if (imgWrap && imgWrap.getAttribute('data-qr-key') !== qrImgContent) {
        imgWrap.setAttribute('data-qr-key', qrImgContent)
        imgWrap.innerHTML = qrSrc
          ? `<img class="abg-qr-img" src="${esc(qrSrc)}" alt="QR" />`
          : `<div class="abg-qr-img" style="display:flex;align-items:center;justify-content:center;color:#94a3b8;font-size:11px;text-align:center;padding:8px;">点击右侧生成二维码</div>`
      }
      const statusEl = card.querySelector('#abg-qr-status-text')
      if (statusEl) {
        statusEl.textContent = `状态：${qrStatusLabel(qrStatus)}${extra.qrError ? ` (${extra.qrError})` : ''}`
      }
      const linkEl = card.querySelector('#abg-qr-link-text')
      if (linkEl) {
        if (qrImgContent) {
          linkEl.style.display = ''
          linkEl.textContent = '链接：' + qrImgContent
        } else {
          linkEl.style.display = 'none'
        }
      }
    }

    // Update logs in-place (auto-scroll only if user was already near bottom)
    const logsBox = container.querySelector('#abg-logs-box')
    if (logsBox) {
      const nearBottom = logsBox.scrollHeight - logsBox.scrollTop - logsBox.clientHeight < 28
      logsBox.innerHTML = renderLogsHTML()
      if (nearBottom) logsBox.scrollTop = logsBox.scrollHeight
    }

    return true
  }

  function render(opts = {}) {
    const prevMain = container.querySelector('.abg-main')
    const prevSidebar = container.querySelector('.abg-sidebar')
    const savedMainScroll = opts.resetMainScroll ? 0 : (prevMain ? prevMain.scrollTop : state.mainScrollTop)
    const savedSidebarScroll = prevSidebar ? prevSidebar.scrollTop : state.sidebarScrollTop
    state.mainScrollTop = savedMainScroll
    state.sidebarScrollTop = savedSidebarScroll

    const runningCount = state.channels.filter((c) => c.state === 'running').length
    const selected = state.channels.find((c) => c.id === state.selectedId)
    const draft = selected ? state.drafts[selected.id] : null

    const headerHTML = `
      <div class="abg-header">
        <div class="abg-header-left">
          <span class="abg-title">AI Bot 统一网关</span>
          <span id="abg-conn-pill" class="abg-pill ${state.serviceDown ? 'err' : state.webosConnected ? 'ok' : 'warn'}">
            <span class="abg-dot"></span>
            ${state.serviceDown ? '守护进程未运行' : state.webosConnected ? 'WebOS 已连接' : 'WebOS 重连中'}
          </span>
          <span id="abg-running-pill" class="abg-pill">${runningCount} / ${state.channels.length} 通道运行中</span>
        </div>
        <div class="abg-actions">
          <button class="abg-btn" data-act="refresh">刷新状态</button>
        </div>
      </div>
    `

    if (state.serviceDown) {
      container.innerHTML = `
        <div class="abg-root">
          ${headerHTML}
          <div class="abg-banner">
            <div>
              <strong>AI Bot 网关后台进程尚未运行</strong>
              <div style="font-size:12px;margin-top:4px;">${esc(state.serviceError || '请先启动守护进程')}</div>
            </div>
            <button class="abg-btn abg-btn-primary" data-act="boot-service">启动网关服务</button>
          </div>
        </div>
      `
      bindEvents()
      return
    }

    const sidebarHTML = state.channels.map((ch) => {
      const b = statusBadgeInfo(ch.state)
      const pTag = proxySummary(ch.config)
      const active = ch.id === state.selectedId ? 'active' : ''
      return `
        <button class="abg-channel-item ${active}" data-select="${esc(ch.id)}">
          <div class="abg-ch-top">
            <span class="abg-ch-name">${esc(ch.displayName)}</span>
            <span class="abg-pill ${b.cls}"><span class="abg-dot"></span>${b.text}</span>
          </div>
          <div class="abg-ch-meta">
            <span>${ch.config?.enabled ? '已启用' : '未启用'} · <span class="abg-net-tag ${pTag.cls}">${pTag.text}</span></span>
            <span class="abg-ch-counts">↓${ch.messagesIn || 0} ↑${ch.messagesOut || 0}</span>
          </div>
        </button>
      `
    }).join('')

    let mainHTML = ''
    if (selected && draft) {
      const badge = statusBadgeInfo(selected.state)
      const fieldsHTML = (selected.fields || []).map((f) => {
        const val = draft.settings[f.key] ?? ''
        const inputType = f.type === 'password' ? 'password' : 'text'
        return `
          <div class="abg-field">
            <label class="abg-label">${esc(f.label)}</label>
            <input class="abg-input" type="${inputType}" data-setting="${esc(f.key)}" value="${esc(val)}" placeholder="${esc(f.placeholder || '')}" />
          </div>
        `
      }).join('')

      let qrHTML = ''
      if (selected.id === 'weixin') {
        const extra = selected.extra || {}
        const qrImgContent = extra.qrImgContent || ''
        const qrSrc = extra.qrDataURL || (qrImgContent ? `https://api.qrserver.com/v1/create-qr-code/?size=200x200&data=${encodeURIComponent(qrImgContent)}` : '')
        const qrStatus = extra.qrStatus || 'idle'
        const qrStatusText = qrStatusLabel(qrStatus)

        qrHTML = `
          <div class="abg-qr-box" id="abg-qr-box">
            <div id="abg-qr-img-wrap" data-qr-key="${esc(qrImgContent)}">
              ${qrSrc
                ? `<img class="abg-qr-img" src="${esc(qrSrc)}" alt="QR" />`
                : `<div class="abg-qr-img" style="display:flex;align-items:center;justify-content:center;color:#94a3b8;font-size:11px;text-align:center;padding:8px;">点击右侧生成二维码</div>`
              }
            </div>
            <div style="flex:1;min-width:0;">
              <div style="font-weight:600;color:#0f172a;">微信 iLink 扫码登录</div>
              <div id="abg-qr-status-text" style="font-size:12px;color:#475569;margin-top:4px;">状态：${esc(qrStatusText)} ${extra.qrError ? `(${esc(extra.qrError)})` : ''}</div>
              <div id="abg-qr-link-text" style="font-size:11px;color:#64748b;margin-top:4px;word-break:break-all;${qrImgContent ? '' : 'display:none;'}">${qrImgContent ? `链接：${esc(qrImgContent)}` : ''}</div>
              <div style="margin-top:10px;">
                <button class="abg-btn" data-act="qr-start" ${state.qrBusy ? 'disabled' : ''}>
                  ${state.qrBusy ? '生成中...' : '生成 / 刷新登录二维码'}
                </button>
              </div>
            </div>
          </div>
        `
      }

      const logsHTML = renderLogsHTML()

      mainHTML = `
        <div class="abg-card" data-channel-card="${esc(selected.id)}" data-channel-state="${esc(selected.state)}">
          <div class="abg-card-head">
            <div>
              <div style="display:flex;align-items:center;gap:8px;">
                <span class="abg-card-title">${esc(selected.displayName)}</span>
                <span id="abg-card-state-pill" class="abg-pill ${badge.cls}"><span class="abg-dot"></span>${badge.text}</span>
              </div>
              <div class="abg-card-desc">${esc(selected.description)}</div>
              <div id="abg-card-last-error" style="font-size:12px;color:#dc2626;margin-top:6px;${selected.lastError ? '' : 'display:none;'}">${selected.lastError ? `错误：${esc(selected.lastError)}` : ''}</div>
            </div>
            <div class="abg-actions">
              <label class="abg-switch">
                <input type="checkbox" data-draft="enabled" ${draft.enabled ? 'checked' : ''} />
                启用通道
              </label>
              <button class="abg-btn abg-btn-primary" data-act="save" ${state.saving ? 'disabled' : ''}>
                ${state.saving ? '保存中...' : '保存并应用'}
              </button>
              ${selected.state === 'running' || selected.state === 'starting' || selected.state === 'reconnecting'
                ? `<button class="abg-btn" data-act="restart" ${state.busyAction ? 'disabled' : ''}>重启</button>
                   <button class="abg-btn abg-btn-danger" data-act="stop" ${state.busyAction ? 'disabled' : ''}>停止</button>`
                : `<button class="abg-btn" data-act="start" ${state.busyAction ? 'disabled' : ''}>启动</button>`
              }
            </div>
          </div>

          <div class="abg-form">
            ${fieldsHTML}
            <div class="abg-field">
              <label class="abg-label">代理模式 (仅当前 Bot)</label>
              <select class="abg-select" data-draft="proxyMode">
                <option value="direct" ${draft.proxyMode === 'direct' ? 'selected' : ''}>直连（不使用代理，忽略系统环境变量）</option>
                <option value="custom" ${draft.proxyMode === 'custom' ? 'selected' : ''}>自定义代理（HTTP / HTTPS / SOCKS5）</option>
                <option value="system" ${draft.proxyMode === 'system' ? 'selected' : ''}>跟随系统环境变量（HTTP_PROXY / HTTPS_PROXY）</option>
              </select>
            </div>
            ${draft.proxyMode === 'custom' ? `
              <div class="abg-field">
                <label class="abg-label">代理地址</label>
                <input class="abg-input" type="text" data-draft="proxy" value="${esc(draft.proxy)}" placeholder="例如 http://127.0.0.1:7890 或 socks5://127.0.0.1:1080" />
              </div>
            ` : ''}
            <div class="abg-field">
              <label class="abg-label">白名单 ID (逗号分隔)</label>
              <input class="abg-input" type="text" data-draft="allowedIdsText" value="${esc(draft.allowedIdsText)}" placeholder="留空表示自动授权首个发消息的用户" />
            </div>
            <div class="abg-hint">每个 Bot 的网络策略相互独立（例如 Telegram 使用自定义代理，微信保持直连）。点击「保存并应用」仅热重启当前通道。</div>
          </div>

          ${qrHTML}
        </div>

        <div class="abg-card">
          <div class="abg-card-head" style="margin-bottom:8px;">
            <div class="abg-card-title" style="font-size:13px;">通道实时日志 (${esc(selected.id)})</div>
            <div class="abg-actions">
              <button class="abg-btn" data-act="refresh-logs">刷新日志</button>
              <button class="abg-btn" data-act="clear-logs">清空</button>
            </div>
          </div>
          <div class="abg-logs" id="abg-logs-box">${logsHTML}</div>
        </div>
      `
    }

    container.innerHTML = `
      <div class="abg-root">
        ${headerHTML}
        <div class="abg-body">
          <div class="abg-sidebar">${sidebarHTML}</div>
          <div class="abg-main">${mainHTML}</div>
        </div>
        ${state.toastText ? `<div class="abg-toast">${esc(state.toastText)}</div>` : ''}
      </div>
    `
    bindEvents()
    const newMain = container.querySelector('.abg-main')
    if (newMain) newMain.scrollTop = savedMainScroll
    const newSidebar = container.querySelector('.abg-sidebar')
    if (newSidebar) newSidebar.scrollTop = savedSidebarScroll
    const logsBox = container.querySelector('#abg-logs-box')
    if (logsBox) logsBox.scrollTop = logsBox.scrollHeight
  }

  function bindEvents() {
    const mainEl = container.querySelector('.abg-main')
    if (mainEl) {
      mainEl.addEventListener('scroll', () => {
        state.mainScrollTop = mainEl.scrollTop
      })
    }
    const sidebarEl = container.querySelector('.abg-sidebar')
    if (sidebarEl) {
      sidebarEl.addEventListener('scroll', () => {
        state.sidebarScrollTop = sidebarEl.scrollTop
      })
    }

    container.querySelectorAll('[data-select]').forEach((el) => {
      el.addEventListener('click', async () => {
        state.selectedId = el.getAttribute('data-select')
        await refreshLogs()
        render({ resetMainScroll: true })
      })
    })

    const selected = state.channels.find((c) => c.id === state.selectedId)
    const draft = selected ? state.drafts[selected.id] : null

    if (draft) {
      container.querySelectorAll('[data-setting]').forEach((el) => {
        el.addEventListener('input', () => {
          draft.settings[el.getAttribute('data-setting')] = el.value
        })
      })
      container.querySelectorAll('[data-draft]').forEach((el) => {
        const key = el.getAttribute('data-draft')
        const isChange = el.type === 'checkbox' || el.tagName === 'SELECT'
        const evt = isChange ? 'change' : 'input'
        el.addEventListener(evt, () => {
          draft[key] = el.type === 'checkbox' ? el.checked : el.value
          if (el.tagName === 'SELECT') {
            render()
          }
        })
      })
    }

    const bindBtn = (act, fn) => {
      const btn = container.querySelector(`[data-act="${act}"]`)
      if (btn) btn.addEventListener('click', fn)
    }
    bindBtn('refresh', () => refreshState(false))
    bindBtn('boot-service', startGatewayBinary)
    bindBtn('save', saveSelectedChannel)
    bindBtn('start', () => channelAction('start'))
    bindBtn('stop', () => channelAction('stop'))
    bindBtn('restart', () => channelAction('restart'))
    bindBtn('qr-start', startWeixinQR)
    bindBtn('refresh-logs', async () => { await refreshLogs(); render() })
    bindBtn('clear-logs', clearSelectedLogs)
  }

  function isWaitingQRScan() {
    const wx = state.channels.find((c) => c.id === 'weixin')
    const st = wx?.extra?.qrStatus
    return state.selectedId === 'weixin' && (st === 'wait' || st === 'scaned')
  }

  function scheduleNextPoll(delayMs) {
    if (state.timer) clearTimeout(state.timer)
    if (state.destroyed) return
    const wait = delayMs ?? (isWaitingQRScan() ? 1200 : 4000)
    state.timer = setTimeout(async () => {
      if (state.destroyed) return
      const activeEl = document.activeElement
      const editing = activeEl && container.contains(activeEl) && (activeEl.tagName === 'INPUT' || activeEl.tagName === 'TEXTAREA' || activeEl.tagName === 'SELECT')
      if (!editing || isWaitingQRScan()) {
        await refreshState(false)
      }
      scheduleNextPoll()
    }, wait)
  }

  await refreshState(true)
  scheduleNextPoll()

  activeInstances.set(container, () => {
    state.destroyed = true
    if (state.timer) clearTimeout(state.timer)
    if (state.toastTimer) clearTimeout(state.toastTimer)
  })
}

export function unmount(ctx) {
  const cleanup = activeInstances.get(ctx.container)
  if (cleanup) {
    cleanup()
    activeInstances.delete(ctx.container)
  }
  ctx.container.innerHTML = ''
}
