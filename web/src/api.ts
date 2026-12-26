export type Mode = 'readonly' | 'restricted' | 'full'
export type Role = 'admin' | 'channel'
export interface Channel {
  mcp_revision: string
  channel: string
  access: Mode
  target_rule: string
  agent_active: boolean
  mcp_active: boolean
  agent_expires_at: string
  mcp_expires_at: string
  mcp_scopes: string[]
  connected_targets?: string[]
  enrollment_token?: string
  mcp_bearer?: string
}
interface Host {
  target_id: string
  connected_at: string
  hostname: string
  arch: string
  version: string
  mode: Mode
  protocol: number
  file_transfer: boolean
}
export interface Target extends Host {
  in_container: boolean
  online_seconds: number
  tags?: Record<string, string>
}
export interface AdminTarget extends Host {
  channel: string
  enrollment_expires_at: string
}
interface Hub {
  version: string
  protocol: { min: number; max: number }
}
export interface Overview extends Hub {
  channels: Channel[]
  profiles: Record<
    string,
    { target_rule: string; agent_mode: Mode; agent_ttl: number; mcp_ttl: number; mcp_scopes: string[] }
  >
  targets: AdminTarget[]
}
export interface Access extends Hub {
  channel: string
  scopes: string[]
  expires_at: string
}
export interface Result<T = unknown> {
  content: { text: string }[]
  structuredContent: T
  isError?: boolean
}

const localDate = new Intl.DateTimeFormat('zh-CN', {
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false,
})
export const date = (iso: string) => localDate.format(new Date(iso))
export function credentialState(active: boolean, until: string, now: number) {
  if (Date.parse(until) <= now) return '已过期'
  return active ? '有效' : '已吊销'
}
export const canEnter = (c: Channel, now: number) =>
  c.mcp_active && Date.parse(c.mcp_expires_at) > now && c.mcp_scopes.includes('read')
export function uptime(seconds: number) {
  const days = Math.floor(seconds / 86400),
    hours = Math.floor((seconds % 86400) / 3600)
  if (seconds < 60) return Math.floor(seconds) + ' 秒'
  return (
    (days ? days + ' 天 ' : '') +
    (hours || days ? hours + ' 小时 ' : '') +
    Math.floor((seconds % 3600) / 60) +
    ' 分'
  )
}
export const modes: Record<Mode, string> = { readonly: '只读', restricted: '受限执行', full: '完整执行' }
export const validID = (s: string) => /^[a-zA-Z0-9_.-]{1,128}$/.test(s) && !['.', '..'].includes(s)

// The SDK propagates HTTP cancellation for stateless MCP 2026-07-28 requests.
const mcpVersion = '2026-07-28'
export class Unauthorized extends Error {}
export class ConnectionChanged extends Error {}
function hubError(message: string) {
  return message === 'target connection changed'
    ? new ConnectionChanged('主机连接已更换，请刷新列表后重新选择。')
    : new Error(message)
}

export class Client {
  private lifetime = new AbortController()
  private id = 0
  constructor(private token: string) {}

  close() {
    this.lifetime.abort()
    this.token = ''
  }

  async request<T>(
    path: string,
    method = 'GET',
    body?: unknown,
    signal?: AbortSignal,
    toolName?: string,
  ): Promise<T> {
    const response = await fetch(path, {
      method,
      mode: 'same-origin',
      credentials: 'omit',
      cache: 'no-store',
      redirect: 'error',
      signal: AbortSignal.any([this.lifetime.signal, signal ?? AbortSignal.timeout(20000)]),
      headers: {
        Authorization: 'Bearer ' + this.token,
        ...(toolName
          ? { 'Mcp-Protocol-Version': mcpVersion, 'Mcp-Method': 'tools/call', 'Mcp-Name': toolName }
          : {}),
        Accept: 'application/json, text/event-stream',
        'Content-Type': 'application/json',
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    if (response.status === 401) throw new Unauthorized('凭证无效、已过期或与登录身份不符')
    if (!response.ok) {
      const data = await response.json().catch(() => null)
      throw hubError(data?.error || 'Hub 请求失败 · HTTP ' + response.status)
    }
    return response.json()
  }

  async tool<T = unknown>(target: Target | null, name: string, args: object, signal?: AbortSignal) {
    if (target ? !validID(target.target_id) || !target.connected_at : name !== 'list_targets')
      throw new Error('目标连接信息无效，请刷新列表')
    const id = ++this.id
    const result = await this.request<{ id: number; result?: Result<T>; error?: { message: string } }>(
      target ? '/mcp/' + target.target_id : '/mcp',
      'POST',
      {
        jsonrpc: '2.0',
        id,
        method: 'tools/call',
        params: {
          name,
          arguments: args,
          _meta: {
            'revmcp/connectedAt': target?.connected_at,
            'io.modelcontextprotocol/protocolVersion': mcpVersion,
            'io.modelcontextprotocol/clientInfo': { name: 'revmcp-console', version: '1' },
            'io.modelcontextprotocol/clientCapabilities': {},
          },
        },
      },
      signal,
      name,
    )
    if (result.error || result.id !== id || !result.result)
      throw new Error(result.error?.message || 'MCP 响应无效')
    if (result.result.isError) throw hubError(result.result.content[0]?.text || '工具调用失败')
    return result.result
  }
}
