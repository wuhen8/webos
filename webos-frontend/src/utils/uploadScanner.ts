export interface ScannedFile {
  file: File
  relativePath: string
}

export interface ScanResult {
  files: ScannedFile[]
  emptyDirs: string[]
}

/**
 * Normalizes relative path to target directory path and filename.
 * E.g.:
 *   basePath = "/home/mc", relativePath = "folder/sub/test.txt"
 *   => targetDir: "/home/mc/folder/sub", fileName: "test.txt"
 */
export function resolveTargetDir(
  basePath: string,
  relativePath: string
): { targetDir: string; fileName: string } {
  const cleanRel = relativePath.replace(/\\/g, '/').replace(/^\/+/, '')
  const parts = cleanRel.split('/')
  const fileName = parts.pop() || ''
  const subDirs = parts.join('/')

  if (!subDirs) {
    return { targetDir: basePath || '/', fileName }
  }

  const base = basePath.endsWith('/') ? basePath.slice(0, -1) : basePath
  const targetDir = base === '' ? `/${subDirs}` : `${base}/${subDirs}`
  return { targetDir, fileName }
}

function readAllEntries(dirReader: any): Promise<any[]> {
  const entries: any[] = []
  return new Promise((resolve) => {
    const readBatch = () => {
      dirReader.readEntries(
        (batch: any[]) => {
          if (!batch || batch.length === 0) {
            resolve(entries)
          } else {
            entries.push(...batch)
            readBatch()
          }
        },
        (err: any) => {
          console.warn('readEntries error:', err)
          resolve(entries)
        }
      )
    }
    readBatch()
  })
}

async function scanFileSystemEntry(
  entry: any,
  currentPath = ''
): Promise<ScanResult> {
  const entryPath = currentPath ? `${currentPath}/${entry.name}` : entry.name

  if (entry.isFile) {
    const file = await new Promise<File | null>((resolve) => {
      entry.file(
        (f: File) => resolve(f),
        (err: any) => {
          console.warn('Error reading file from entry:', entry.fullPath || entry.name, err)
          resolve(null)
        }
      )
    })
    if (file) {
      return {
        files: [{ file, relativePath: entryPath }],
        emptyDirs: [],
      }
    }
    return { files: [], emptyDirs: [] }
  }

  if (entry.isDirectory) {
    const dirReader = entry.createReader()
    const entries = await readAllEntries(dirReader)

    if (entries.length === 0) {
      return {
        files: [],
        emptyDirs: [entryPath],
      }
    }

    const results = await Promise.all(
      entries.map((child) => scanFileSystemEntry(child, entryPath))
    )

    const allFiles: ScannedFile[] = []
    const allEmptyDirs: string[] = []
    for (const r of results) {
      allFiles.push(...r.files)
      allEmptyDirs.push(...r.emptyDirs)
    }
    return { files: allFiles, emptyDirs: allEmptyDirs }
  }

  return { files: [], emptyDirs: [] }
}

/**
 * Recursively scans files and directories from a DataTransfer instance (drag and drop).
 * Preserves full directory structure and detects empty folders.
 */
export async function scanDataTransfer(dataTransfer: DataTransfer): Promise<ScanResult> {
  const items = dataTransfer.items
  if (items && items.length > 0 && typeof (items[0] as any).webkitGetAsEntry === 'function') {
    const entries: any[] = []
    for (let i = 0; i < items.length; i++) {
      const item = items[i]
      if (item.kind === 'file') {
        const entry = (item as any).webkitGetAsEntry?.()
        if (entry) {
          entries.push(entry)
        }
      }
    }
    if (entries.length > 0) {
      const results = await Promise.all(entries.map((e) => scanFileSystemEntry(e)))
      const allFiles: ScannedFile[] = []
      const allEmptyDirs: string[] = []
      for (const r of results) {
        allFiles.push(...r.files)
        allEmptyDirs.push(...r.emptyDirs)
      }
      return { files: allFiles, emptyDirs: allEmptyDirs }
    }
  }

  // Fallback if webkitGetAsEntry not available
  const files = Array.from(dataTransfer.files || [])
  return {
    files: files.map((file) => ({
      file,
      relativePath: (file as any).webkitRelativePath || file.name,
    })),
    emptyDirs: [],
  }
}

/**
 * Scans files from HTML file input (either normal multiple file input or directory input).
 */
export function scanFileInput(files: FileList | File[]): ScanResult {
  const list = Array.from(files)
  return {
    files: list.map((file) => ({
      file,
      relativePath: (file as any).webkitRelativePath || file.name,
    })),
    emptyDirs: [],
  }
}
