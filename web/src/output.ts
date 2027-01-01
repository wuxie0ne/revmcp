import type { Result } from './api'

export interface Output {
  text: string
  raw?: string
  status?: string
  warning?: boolean
}

// Extract only the first bounded content block. Command status is supplied
// separately by the Hub, never read from the remote command's output.
export function readOutput(target: string, tool: string, { content }: Result): Output {
  const raw = content.map((c) => c.text).join('\n')
  const block = content[0].text
  const header = /^<remote_output target="([^"]+)" exit_code="(-?\d+)" truncated="(true|false)">\n/.exec(
    block,
  )
  const end = '\n</remote_output>'
  if (!header || header[1] !== target || !block.endsWith(end)) return { text: raw }
  const body = block.slice(header[0].length, -end.length)
  const truncated = header[3] === 'true'
  const notes: string[] = []
  let warning = truncated
  let text = body

  if (tool === 'exec_command') {
    notes.push('退出码 ' + header[2])
    warning ||= header[2] !== '0'
    const timing = /^duration_ms=(\d+) timed_out=(true|false) dropped_bytes=(\d+)/.exec(
      content[1]?.text ?? '',
    )
    if (timing) {
      notes.push(timing[1] + ' ms')
      if (timing[2] === 'true') {
        warning = true
        notes.push('已超时')
      }
    }
  } else if (tool === 'read_file') {
    const meta = /^path=[^\n]* offset=\d+ next_offset=\d+ bytes_read=(\d+) file_size=\d+\n/.exec(body)
    if (meta) {
      notes.push(meta[1] + ' 字节')
      text = body.slice(meta[0].length)
    }
  } else if (tool === 'grep_file') {
    const {
      matches,
      scan_limited,
    }: { matches: { line_number: number; line: string }[] | null; scan_limited?: boolean } = JSON.parse(body)
    notes.push('返回 ' + (matches?.length ?? 0) + ' 行')
    if (scan_limited) notes.push('达到扫描范围或行长度上限')
    text =
      matches?.map((m) => String(m.line_number).padStart(5) + '  ' + m.line).join('\n') ||
      (truncated ? '搜索结果不完整，未返回匹配行' : '没有匹配的行')
  }
  if (truncated) notes.push('输出已截断')
  return { text, raw, status: notes.join(' · '), warning }
}
