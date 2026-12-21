import type { Client, Result, Target } from './api'

interface Metadata {
  size: number
  wire_size: number
  encoding: 'gzip' | 'identity'
  sha256: string
}
const limit = 10_000_000
async function digest(bytes: Uint8Array<ArrayBuffer>) {
  // Ordinary HTTP contexts lack Web Crypto. Load the bundled fallback
  // only when necessary and verify the same digest on both paths.
  const hash = crypto.subtle
    ? new Uint8Array(await crypto.subtle.digest('SHA-256', bytes))
    : (await import('@noble/hashes/sha2.js')).sha256(bytes)
  return Array.from(hash, (b) => b.toString(16).padStart(2, '0')).join('')
}
function encode(bytes: Uint8Array) {
  let raw = ''
  for (let i = 0; i < bytes.length; i += 16384) raw += String.fromCharCode(...bytes.subarray(i, i + 16384))
  return btoa(raw)
}
export async function upload(
  client: Client,
  target: Target,
  path: string,
  file: File,
  overwrite: boolean,
  signal: AbortSignal,
) {
  if (file.size > limit) throw new Error('文件超过 10 MB')
  const bytes = new Uint8Array(await file.arrayBuffer())
  const sha256 = await digest(bytes)
  const meta: Metadata = { size: bytes.length, wire_size: bytes.length, sha256, encoding: 'identity' }
  signal.throwIfAborted()
  const reply = await client.tool<Metadata>(
    target,
    'file',
    { action: 'upload', path, upload: { ...meta, overwrite, content_base64: encode(bytes) } },
    signal,
  )
  const receipt = reply.structuredContent
  if (
    !receipt ||
    receipt.size !== meta.size ||
    receipt.wire_size !== meta.wire_size ||
    receipt.encoding !== meta.encoding ||
    receipt.sha256 !== sha256
  )
    throw new Error('上传回执与所选文件不一致')
  return '上传成功 · ' + meta.size + ' 字节 · SHA-256 ' + sha256
}

async function decode(result: Result<Metadata>, id: string) {
  const meta = result.structuredContent
  const text = result.content[0].text
  const start = '<remote_output target="' + id + '" exit_code="0" truncated="false">\n'
  const end = '\n</remote_output>'
  if (
    !meta ||
    ![meta.size, meta.wire_size].every((n) => Number.isInteger(n) && n >= 0 && n <= limit) ||
    !text.startsWith(start) ||
    !text.endsWith(end) ||
    !['identity', 'gzip'].includes(meta.encoding)
  )
    throw new Error('无效的下载响应')
  const b64 = text.slice(start.length, -end.length)
  if (b64.length !== Math.ceil(meta.wire_size / 3) * 4) throw new Error('传输长度不匹配')
  const binary = atob(b64)
  if (binary.length !== meta.wire_size) throw new Error('传输长度不匹配')
  const wire = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i++) wire[i] = binary.charCodeAt(i)
  if (meta.encoding === 'identity') return wire
  const stream = new Blob([wire]).stream().pipeThrough(new DecompressionStream('gzip'))
  const reader = stream.getReader()
  const bytes = new Uint8Array(meta.size)
  let offset = 0
  for (;;) {
    const { value, done } = await reader.read()
    if (done) break
    if (offset + value.length > bytes.length) {
      await reader.cancel()
      throw new Error('解压超过声明大小')
    }
    bytes.set(value, offset)
    offset += value.length
  }
  if (offset !== meta.size) throw new Error('文件不完整')
  return bytes
}

export async function download(client: Client, target: Target, path: string, signal: AbortSignal) {
  const result = await client.tool<Metadata>(target, 'file', { action: 'download', path }, signal)
  const bytes = await decode(result, target.target_id)
  const sha256 = await digest(bytes)
  if (bytes.length !== result.structuredContent.size || sha256 !== result.structuredContent.sha256)
    throw new Error('文件校验失败')
  signal.throwIfAborted()
  const a = document.createElement('a')
  a.href = URL.createObjectURL(new Blob([bytes], { type: 'application/octet-stream' }))
  a.download = path.split('/').pop() || 'download'
  a.click()
  setTimeout(() => URL.revokeObjectURL(a.href), 30000)
  return '下载校验通过 · ' + bytes.length + ' 字节 · SHA-256 ' + sha256
}
