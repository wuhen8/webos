const APP_ID = 'vibeoffice'
const BASE_PATH = `/webapps/${APP_ID}/`
const activeInstances = new WeakMap()

const SUB_APPS = {
  quire: ['docx', 'docm', 'dotx', 'dotm', 'doc', 'dot', 'rtf', 'htm', 'html', 'txt', 'md', 'markdown', 'zip'],
  ledger: ['xlsx', 'xlsm', 'xltx', 'xltm', 'xls', 'xlt', 'csv', 'tsv', 'prn', 'xml'],
  lectern: ['pptx', 'pptm', 'ppsx', 'ppsm', 'potx', 'potm', 'ppt', 'pps', 'pot'],
}

function getExt(name) {
  const m = /\.([^./\\]+)$/.exec(name || '')
  return m ? m[1].toLowerCase() : ''
}

function getStem(name) {
  return String(name || '').replace(/\.[^./\\]+$/, '')
}

function appForFile(name) {
  const ext = getExt(name)
  return Object.keys(SUB_APPS).find((app) => SUB_APPS[app].includes(ext)) || null
}

function parentDirOf(filePath) {
  const idx = String(filePath || '').lastIndexOf('/')
  return idx > 0 ? filePath.slice(0, idx) : '/'
}

function openVibeOfficeDB() {
  return new Promise((resolve, reject) => {
    const req = indexedDB.open('vibeoffice', 1)
    req.onupgradeneeded = () => {
      const db = req.result
      if (!db.objectStoreNames.contains('recent')) {
        db.createObjectStore('recent', { keyPath: 'key' })
      }
      if (!db.objectStoreNames.contains('handoff')) {
        db.createObjectStore('handoff', { keyPath: 'id' })
      }
    }
    req.onsuccess = () => resolve(req.result)
    req.onerror = () => reject(req.error)
  })
}

async function putHandoffFile(fileObj) {
  const db = await openVibeOfficeDB()
  const id = 'webos_' + Date.now().toString(36) + Math.random().toString(36).slice(2, 8)
  await new Promise((resolve, reject) => {
    const tx = db.transaction('handoff', 'readwrite')
    tx.objectStore('handoff').put({
      id,
      name: fileObj.name,
      file: fileObj,
      time: Date.now(),
    })
    tx.oncomplete = () => resolve()
    tx.onerror = tx.onabort = () => reject(tx.error)
  })
  db.close()
  return id
}

async function fetchWebOSFile(sdk, nodeId, filePath, fileName) {
  const res = await sdk.fs.read(nodeId, filePath)
  return new File([res.data], fileName)
}

async function saveWebOSFile(sdk, nodeId, targetPath, blob) {
  await sdk.fs.write(nodeId, targetPath, blob)
}

export async function mount(ctx) {
  const { container, sdk, file } = ctx
  sdk.window.setTitle(file?.name ? `VibeOffice - ${file.name}` : 'VibeOffice 办公套件')

  const root = document.createElement('div')
  root.style.cssText = 'position:relative;width:100%;height:100%;overflow:hidden;background:#ffffff;'

  const iframe = document.createElement('iframe')
  iframe.style.cssText = 'width:100%;height:100%;border:0;display:block;background:#ffffff;'
  root.appendChild(iframe)

  const overlay = document.createElement('div')
  overlay.style.cssText = 'position:absolute;inset:0;display:none;align-items:center;justify-content:center;flex-direction:column;gap:8px;background:rgba(255,255,255,0.92);color:#334155;font:13px/1.5 sans-serif;z-index:20;'
  root.appendChild(overlay)

  const toastEl = document.createElement('div')
  toastEl.style.cssText = 'position:absolute;right:14px;bottom:32px;display:none;padding:7px 12px;border-radius:7px;background:rgba(15,23,42,0.88);color:#fff;font:12px/1.4 sans-serif;z-index:30;pointer-events:none;box-shadow:0 4px 12px rgba(0,0,0,0.18);'
  root.appendChild(toastEl)

  container.innerHTML = ''
  container.appendChild(root)

  let destroyed = false
  let toastTimer = null
  let lastSaveDir = '/'
  let lastSaveNodeId = file?.nodeId || sdk.fs.nodes?.()[0]?.id || 'local_1'
  let activeWebOSFile = file?.path ? {
    nodeId: file.nodeId || lastSaveNodeId,
    path: file.path,
    dir: parentDirOf(file.path),
    name: file.name || file.path.split('/').pop() || 'document',
    vibeName: file.name || file.path.split('/').pop() || 'document',
    stem: getStem(file.name || file.path.split('/').pop() || 'document'),
    app: appForFile(file.name || file.path),
  } : null

  if (activeWebOSFile) {
    lastSaveDir = activeWebOSFile.dir
    lastSaveNodeId = activeWebOSFile.nodeId
  }

  function joinPath(dir, name) {
    const cleanDir = dir === '/' ? '' : String(dir || '').replace(/\/+$/, '')
    return `${cleanDir}/${name}`
  }

  function openSaveDialog(defaultName) {
    return new Promise((resolve) => {
      if (destroyed) {
        resolve({ action: 'cancel' })
        return
      }
      const nodes = (typeof sdk.fs.nodes === 'function' ? sdk.fs.nodes() : [])
      const availableNodes = nodes.length > 0 ? nodes : [{ id: lastSaveNodeId || 'local_1', name: '本地存储', type: 'local' }]

      let curNodeId = availableNodes.some((n) => n.id === lastSaveNodeId) ? lastSaveNodeId : availableNodes[0].id
      let curDir = lastSaveDir || '/'
      let curEntries = []
      let loading = false

      const backdrop = document.createElement('div')
      backdrop.style.cssText = 'position:absolute;inset:0;z-index:50;background:rgba(15,23,42,0.45);backdrop-filter:blur(3px);display:flex;align-items:center;justify-content:center;padding:16px;font:13px/1.4 -apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif;'

      const modal = document.createElement('div')
      modal.style.cssText = 'width:min(460px,100%);max-height:min(520px,100%);background:#ffffff;border-radius:12px;box-shadow:0 20px 50px rgba(15,23,42,0.28);display:flex;flex-direction:column;overflow:hidden;border:1px solid #e2e8f0;color:#0f172a;'

      const header = document.createElement('div')
      header.style.cssText = 'padding:12px 16px;border-bottom:1px solid #e2e8f0;display:flex;align-items:center;justify-content:space-between;background:#f8fafc;'
      const titleEl = document.createElement('div')
      titleEl.style.cssText = 'font-weight:600;font-size:14px;'
      titleEl.textContent = '保存到 WebOS'
      const closeBtn = document.createElement('button')
      closeBtn.type = 'button'
      closeBtn.textContent = '✕'
      closeBtn.style.cssText = 'border:0;background:transparent;cursor:pointer;color:#64748b;font-size:15px;padding:2px 6px;border-radius:6px;'
      header.appendChild(titleEl)
      header.appendChild(closeBtn)

      const navBar = document.createElement('div')
      navBar.style.cssText = 'padding:8px 12px;border-bottom:1px solid #e2e8f0;display:flex;align-items:center;gap:6px;background:#ffffff;'

      const nodeSelect = document.createElement('select')
      nodeSelect.style.cssText = 'height:28px;padding:0 6px;border:1px solid #cbd5e1;border-radius:6px;background:#fff;font-size:12px;color:#334155;max-width:130px;'
      for (const n of availableNodes) {
        const opt = document.createElement('option')
        opt.value = n.id
        opt.textContent = n.name || n.id
        nodeSelect.appendChild(opt)
      }
      nodeSelect.value = curNodeId

      const upBtn = document.createElement('button')
      upBtn.type = 'button'
      upBtn.textContent = '上级'
      upBtn.style.cssText = 'height:28px;padding:0 8px;border:1px solid #cbd5e1;border-radius:6px;background:#f8fafc;cursor:pointer;font-size:12px;color:#334155;flex-shrink:0;'

      const pathLabel = document.createElement('div')
      pathLabel.style.cssText = 'flex:1;min-width:0;font-family:ui-monospace,Menlo,monospace;font-size:12px;color:#475569;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;padding:0 4px;'

      const newFolderBtn = document.createElement('button')
      newFolderBtn.type = 'button'
      newFolderBtn.textContent = '+ 文件夹'
      newFolderBtn.style.cssText = 'height:28px;padding:0 8px;border:1px solid #cbd5e1;border-radius:6px;background:#f8fafc;cursor:pointer;font-size:12px;color:#334155;flex-shrink:0;'

      navBar.appendChild(nodeSelect)
      navBar.appendChild(upBtn)
      navBar.appendChild(pathLabel)
      navBar.appendChild(newFolderBtn)

      const listEl = document.createElement('div')
      listEl.style.cssText = 'flex:1;min-height:170px;max-height:240px;overflow-y:auto;padding:6px;background:#fff;'

      const footer = document.createElement('div')
      footer.style.cssText = 'padding:12px 14px;border-top:1px solid #e2e8f0;background:#f8fafc;display:flex;flex-direction:column;gap:10px;'

      const nameRow = document.createElement('div')
      nameRow.style.cssText = 'display:flex;align-items:center;gap:8px;'
      const nameLbl = document.createElement('span')
      nameLbl.textContent = '文件名'
      nameLbl.style.cssText = 'font-size:12px;color:#475569;flex-shrink:0;'
      const nameInput = document.createElement('input')
      nameInput.type = 'text'
      nameInput.value = defaultName || '未命名'
      nameInput.style.cssText = 'flex:1;height:32px;padding:0 10px;border:1px solid #cbd5e1;border-radius:7px;font-size:13px;outline:none;'
      nameRow.appendChild(nameLbl)
      nameRow.appendChild(nameInput)

      const errEl = document.createElement('div')
      errEl.style.cssText = 'font-size:12px;color:#dc2626;display:none;'

      const btnRow = document.createElement('div')
      btnRow.style.cssText = 'display:flex;align-items:center;justify-content:space-between;gap:8px;'

      const downloadBtn = document.createElement('button')
      downloadBtn.type = 'button'
      downloadBtn.textContent = '下载到本机'
      downloadBtn.style.cssText = 'height:32px;padding:0 12px;border:1px solid #cbd5e1;border-radius:7px;background:#fff;cursor:pointer;font-size:12px;color:#475569;'

      const rightBtns = document.createElement('div')
      rightBtns.style.cssText = 'display:flex;align-items:center;gap:8px;'
      const cancelBtn = document.createElement('button')
      cancelBtn.type = 'button'
      cancelBtn.textContent = '取消'
      cancelBtn.style.cssText = 'height:32px;padding:0 12px;border:1px solid #cbd5e1;border-radius:7px;background:#fff;cursor:pointer;font-size:12px;color:#334155;'
      const saveBtn = document.createElement('button')
      saveBtn.type = 'button'
      saveBtn.textContent = '保存到 WebOS'
      saveBtn.style.cssText = 'height:32px;padding:0 14px;border:0;border-radius:7px;background:#2563eb;cursor:pointer;font-size:12px;font-weight:600;color:#fff;'
      rightBtns.appendChild(cancelBtn)
      rightBtns.appendChild(saveBtn)
      btnRow.appendChild(downloadBtn)
      btnRow.appendChild(rightBtns)

      footer.appendChild(nameRow)
      footer.appendChild(errEl)
      footer.appendChild(btnRow)

      modal.appendChild(header)
      modal.appendChild(navBar)
      modal.appendChild(listEl)
      modal.appendChild(footer)
      backdrop.appendChild(modal)
      root.appendChild(backdrop)

      function cleanup(res) {
        backdrop.remove()
        resolve(res)
      }

      async function loadDir(targetDir) {
        loading = true
        errEl.style.display = 'none'
        pathLabel.textContent = targetDir || '/'
        pathLabel.title = targetDir || '/'
        upBtn.disabled = !targetDir || targetDir === '/'
        listEl.innerHTML = '<div style="padding:24px;text-align:center;color:#94a3b8;font-size:12px;">加载目录中...</div>'
        try {
          const res = await sdk.fs.list(curNodeId, targetDir)
          const files = Array.isArray(res) ? res : (res?.files || [])
          curDir = targetDir
          curEntries = files
          const dirs = files.filter((f) => f.isDir).sort((a, b) => a.name.localeCompare(b.name))
          const regularFiles = files.filter((f) => !f.isDir).sort((a, b) => a.name.localeCompare(b.name))
          listEl.innerHTML = ''
          if (dirs.length === 0 && regularFiles.length === 0) {
            listEl.innerHTML = '<div style="padding:24px;text-align:center;color:#94a3b8;font-size:12px;">当前目录为空</div>'
            return
          }
          for (const d of dirs) {
            const row = document.createElement('div')
            row.style.cssText = 'display:flex;align-items:center;gap:8px;padding:6px 8px;border-radius:6px;cursor:pointer;font-size:13px;color:#1e293b;'
            row.innerHTML = '<span style="font-size:14px;">📁</span>'
            const span = document.createElement('span')
            span.textContent = d.name
            span.style.cssText = 'flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;'
            row.appendChild(span)
            row.onmouseenter = () => { row.style.background = '#f1f5f9' }
            row.onmouseleave = () => { row.style.background = 'transparent' }
            row.onclick = () => { void loadDir(d.path || joinPath(curDir, d.name)) }
            listEl.appendChild(row)
          }
          for (const f of regularFiles) {
            const row = document.createElement('div')
            row.style.cssText = 'display:flex;align-items:center;gap:8px;padding:5px 8px;border-radius:6px;cursor:pointer;font-size:12px;color:#64748b;'
            row.innerHTML = '<span style="font-size:13px;">📄</span>'
            const span = document.createElement('span')
            span.textContent = f.name
            span.style.cssText = 'flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;'
            row.appendChild(span)
            row.onmouseenter = () => { row.style.background = '#f8fafc' }
            row.onmouseleave = () => { row.style.background = 'transparent' }
            row.onclick = () => { nameInput.value = f.name }
            listEl.appendChild(row)
          }
        } catch (e) {
          listEl.innerHTML = ''
          errEl.textContent = `读取目录失败: ${e.message || e}`
          errEl.style.display = 'block'
        } finally {
          loading = false
        }
      }

      nodeSelect.onchange = () => {
        curNodeId = nodeSelect.value
        void loadDir('/')
      }
      upBtn.onclick = () => {
        if (curDir && curDir !== '/') {
          void loadDir(parentDirOf(curDir))
        }
      }
      newFolderBtn.onclick = async () => {
        const folderName = window.prompt('请输入新建文件夹名称')
        const trimmed = (folderName || '').trim()
        if (!trimmed) return
        try {
          await sdk.fs.mkdir(curNodeId, curDir, trimmed)
          await loadDir(joinPath(curDir, trimmed))
        } catch (e) {
          errEl.textContent = `创建文件夹失败: ${e.message || e}`
          errEl.style.display = 'block'
        }
      }

      const submitSave = () => {
        if (loading) return
        const finalName = nameInput.value.trim().replace(/^\/+/, '')
        if (!finalName || finalName.includes('/')) {
          errEl.textContent = '请输入有效的文件名（不能包含 /）'
          errEl.style.display = 'block'
          nameInput.focus()
          return
        }
        const exists = curEntries.some((f) => !f.isDir && f.name === finalName)
        if (exists && !window.confirm(`文件 "${finalName}" 已存在，确定覆盖吗？`)) {
          return
        }
        lastSaveNodeId = curNodeId
        lastSaveDir = curDir
        cleanup({
          action: 'save',
          nodeId: curNodeId,
          dir: curDir,
          name: finalName,
          path: joinPath(curDir, finalName),
        })
      }

      saveBtn.onclick = submitSave
      nameInput.onkeydown = (e) => {
        if (e.key === 'Enter') submitSave()
        if (e.key === 'Escape') cleanup({ action: 'cancel' })
      }
      cancelBtn.onclick = () => cleanup({ action: 'cancel' })
      closeBtn.onclick = () => cleanup({ action: 'cancel' })
      downloadBtn.onclick = () => cleanup({ action: 'download' })

      void loadDir(curDir)
      setTimeout(() => { nameInput.focus(); nameInput.select() }, 30)
    })
  }

  function showToast(msg, ms = 2600) {
    if (destroyed) return
    toastEl.textContent = msg
    toastEl.style.display = 'block'
    if (toastTimer) clearTimeout(toastTimer)
    toastTimer = setTimeout(() => {
      if (!destroyed) toastEl.style.display = 'none'
    }, ms)
  }

  function showOverlay(text, isError = false) {
    overlay.style.display = 'flex'
    overlay.style.color = isError ? '#dc2626' : '#334155'
    overlay.textContent = text
  }

  function hideOverlay() {
    overlay.style.display = 'none'
  }

  function shouldSaveToWebOS(saveName) {
    if (!activeWebOSFile || !saveName) return false
    const lower = saveName.toLowerCase()
    if (lower === activeWebOSFile.name.toLowerCase()) return true
    if (activeWebOSFile.vibeName && lower === activeWebOSFile.vibeName.toLowerCase()) return true
    // Legacy formats (.doc / .xls / .ppt) get converted when saved (e.g. .docx / .xlsx / .pptx)
    const ext = getExt(saveName)
    if (ext === 'pdf' || ext === 'png' || ext === 'htm' || ext === 'html') return false
    return getStem(saveName).toLowerCase() === activeWebOSFile.stem.toLowerCase() && appForFile(saveName) === activeWebOSFile.app
  }

  function hookIframe() {
    let win
    try {
      win = iframe.contentWindow
      if (!win) return
    } catch {
      return
    }

    // Update WebOS window title when user navigates inside VibeOffice
    try {
      const path = win.location.pathname || ''
      if (activeWebOSFile && path.includes(`/${activeWebOSFile.app}/`)) {
        sdk.window.setTitle(`VibeOffice - ${activeWebOSFile.name}`)
      } else if (path.endsWith('/quire/') || path.includes('/quire/index.html')) {
        sdk.window.setTitle('VibeOffice - Quire 文字')
      } else if (path.endsWith('/ledger/') || path.includes('/ledger/index.html')) {
        sdk.window.setTitle('VibeOffice - Ledger 表格')
      } else if (path.endsWith('/lectern/') || path.includes('/lectern/index.html')) {
        sdk.window.setTitle('VibeOffice - Lectern 演示')
      } else {
        sdk.window.setTitle('VibeOffice 办公套件')
        // Returned to Start Center; stop auto-overwriting the initial WebOS file
        activeWebOSFile = null
      }
    } catch {}

    // Bridge L.saveFile to WebOS storage for opened files, new documents, Save As and exports
    if (win.L && typeof win.L.saveFile === 'function' && !win.L.__webosHooked) {
      const origSaveFile = win.L.saveFile
      win.L.__webosHooked = true
      win.L.saveFile = async function (name, blob) {
        if (shouldSaveToWebOS(name)) {
          try {
            showToast(`正在保存到 WebOS: ${activeWebOSFile.name}...`, 10000)
            let nextPath = activeWebOSFile.path
            let nextName = activeWebOSFile.name
            if (getExt(name) !== getExt(activeWebOSFile.name)) {
              nextName = name
              nextPath = joinPath(activeWebOSFile.dir, name)
            }
            await saveWebOSFile(sdk, activeWebOSFile.nodeId, nextPath, blob)
            if (nextName !== activeWebOSFile.name) {
              activeWebOSFile.name = nextName
              activeWebOSFile.stem = getStem(nextName)
              activeWebOSFile.path = nextPath
              sdk.window.setTitle(`VibeOffice - ${nextName}`)
            }
            win.dispatchEvent(new win.CustomEvent('vo-saved', { detail: { name: activeWebOSFile.name } }))
            showToast(`已保存到 WebOS: ${activeWebOSFile.path}`)
            return 'saved'
          } catch (e) {
            showToast(`保存到 WebOS 失败: ${e.message}，请另选位置或下载`, 3800)
          }
        }

        const choice = await openSaveDialog(name)
        if (!choice || choice.action === 'cancel') {
          return 'cancelled'
        }
        if (choice.action === 'download') {
          return origSaveFile.call(this, name, blob)
        }

        try {
          showToast(`正在保存到 WebOS: ${choice.path}...`, 10000)
          await saveWebOSFile(sdk, choice.nodeId, choice.path, blob)
          const savedApp = appForFile(choice.name)
          if (savedApp) {
            activeWebOSFile = {
              nodeId: choice.nodeId,
              path: choice.path,
              dir: choice.dir,
              name: choice.name,
              vibeName: name,
              stem: getStem(choice.name),
              app: savedApp,
            }
            sdk.window.setTitle(`VibeOffice - ${choice.name}`)
          }
          win.dispatchEvent(new win.CustomEvent('vo-saved', { detail: { name: choice.name } }))
          showToast(`已保存到 WebOS: ${choice.path}`)
          return 'saved'
        } catch (e) {
          showToast(`保存到 WebOS 失败: ${e.message}，改为浏览器下载`, 3800)
          return origSaveFile.call(this, choice.name || name, blob)
        }
      }
    }
  }

  iframe.addEventListener('load', hookIframe)

  activeInstances.set(container, () => {
    destroyed = true
    if (toastTimer) clearTimeout(toastTimer)
    iframe.removeEventListener('load', hookIframe)
  })

  if (!activeWebOSFile) {
    iframe.src = `${BASE_PATH}index.html`
    return
  }

  const subApp = activeWebOSFile.app
  if (!subApp) {
    showOverlay(`VibeOffice 暂不支持打开该文件格式: ${activeWebOSFile.name}`, true)
    return
  }

  try {
    showOverlay(`正在加载 ${activeWebOSFile.name}...`)
    const fileObj = await fetchWebOSFile(sdk, activeWebOSFile.nodeId, activeWebOSFile.path, activeWebOSFile.name)
    if (destroyed) return
    const handoffId = await putHandoffFile(fileObj)
    if (destroyed) return
    hideOverlay()
    iframe.src = `${BASE_PATH}${subApp}/?open=${encodeURIComponent(handoffId)}`
  } catch (e) {
    if (!destroyed) {
      showOverlay(`打开文件失败: ${e.message}`, true)
    }
  }
}

export function unmount(ctx) {
  const cleanup = activeInstances.get(ctx.container)
  if (cleanup) {
    cleanup()
    activeInstances.delete(ctx.container)
  }
  ctx.container.innerHTML = ''
}
