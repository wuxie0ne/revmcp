import type { Client, Target } from './api'

interface Ticket {
  url: string
  transfer_id: string
  transfer_token: string
}
interface Receipt {
  size: number
  sha256: string
  published?: boolean
  durability?: string
}
const limit = 100_000_000
const blobLimit = 10_000_000
type Picker = (options: { suggestedName: string }) => Promise<FileSystemFileHandle>
const picker = (window as Window & { showSaveFilePicker?: Picker }).showSaveFilePicker
export const canStreamDownload = !!picker
const hex = (bytes: Uint8Array) => Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')

async function transfer(ticket: Ticket, signal: AbortSignal, method: string, suffix = '', body?: File) {
  if (
    !/^[a-f0-9]{48}$/.test(ticket.transfer_id) ||
    ticket.url !== '/transfer/' + ticket.transfer_id ||
    !ticket.transfer_token
  )
    throw new Error('文件传输凭证无效')
  return fetch(ticket.url + suffix, {
    signal,
    method,
    body,
    redirect: 'error',
    mode: 'same-origin',
    credentials: 'omit',
    cache: 'no-store',
    headers: { Authorization: 'Bearer ' + ticket.transfer_token },
  })
}
function check(response: Response) {
  if (response.status === 409) throw new Error('文件已存在或传输状态已更改，请先核对目标')
  if (!response.ok) throw new Error('文件传输失败 · HTTP ' + response.status)
}

export async function upload(
  client: Client,
  target: Target,
  path: string,
  file: File,
  overwrite: boolean,
  signal: AbortSignal,
) {
  if (file.size > limit) throw new Error('文件超过 100 MB')
  const hash = (await import('@noble/hashes/sha2.js')).sha256.create()
  const reader = file.stream().getReader()
  for (;;) {
    signal.throwIfAborted()
    const { done, value } = await reader.read()
    if (done) break
    hash.update(value)
  }
  const sha256 = hex(hash.digest())
  const ticket = (
    await client.tool<Ticket>(target, 'prepare_upload', { path, size: file.size, sha256, overwrite }, signal)
  ).structuredContent
  const response = await transfer(ticket, signal, 'PUT', '', file)
  check(response)
  const receipt: Receipt = await response.json()
  if (!receipt.published || receipt.size !== file.size || receipt.sha256 !== sha256)
    throw new Error('上传回执与所选文件不一致')
  if (receipt.durability === 'unknown') throw new Error('文件已发布，目录同步未确认，请勿重复上传')
  return '上传成功 · ' + file.size + ' 字节 · SHA-256 ' + sha256
}

export async function download(client: Client, target: Target, path: string, signal: AbortSignal) {
  const name = path.split('/').pop() || 'download'
  const handle = picker ? await picker.call(window, { suggestedName: name }) : undefined
  const hash = (await import('@noble/hashes/sha2.js')).sha256.create()
  let ticket = (await client.tool<Ticket>(target, 'prepare_download', { path }, signal)).structuredContent
  const response = await transfer(ticket, signal, 'GET')
  check(response)
  const size = Number(response.headers.get('Content-Length'))
  if (
    !response.body ||
    !response.headers.has('Content-Length') ||
    !Number.isSafeInteger(size) ||
    size < 0 ||
    size > limit ||
    (!handle && size > blobLimit)
  ) {
    await response.body?.cancel()
    throw new Error(
      !handle && size > blobLimit ? '本浏览器仅支持下载 10 MB 以内的文件，请使用 CLI' : '下载长度无效',
    )
  }
  const reader = response.body.getReader()
  const sink = await handle?.createWritable()
  const bytes = sink ? undefined : new Uint8Array(size)
  let offset = 0
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      if (offset + value.length > size) throw new Error('下载超过声明长度')
      hash.update(value)
      if (sink) await sink.write(value)
      else bytes?.set(value, offset)
      offset += value.length
    }
    let status = await transfer(ticket, signal, 'GET', '/status')
    if (status.status === 401) {
      ticket = (
        await client.tool<Ticket>(target, 'prepare_download', { transfer_id: ticket.transfer_id }, signal)
      ).structuredContent
      status = await transfer(ticket, signal, 'GET', '/status')
    }
    check(status)
    const receipt: Receipt = await status.json()
    const sha256 = hex(hash.digest())
    if (offset !== size || receipt.size !== size || receipt.sha256 !== sha256) throw new Error('文件校验失败')
    signal.throwIfAborted()
    if (sink) await sink.close()
    else if (bytes) {
      const a = document.createElement('a')
      a.href = URL.createObjectURL(new Blob([bytes], { type: 'application/octet-stream' }))
      a.download = name
      a.click()
      setTimeout(() => URL.revokeObjectURL(a.href), 30000)
    }
    return '下载校验通过 · ' + size + ' 字节 · SHA-256 ' + sha256
  } catch (error) {
    await reader.cancel().catch(() => {})
    await sink?.abort().catch(() => {})
    throw error
  }
}
