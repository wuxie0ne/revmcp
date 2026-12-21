<script setup lang="ts">
import { computed, ref } from 'vue'
import { Copy, Eye, EyeOff, Server, CodeXml, KeyRound } from '@lucide/vue'
import { type Channel, type Mode, modes, validID } from './api'
const props = defineProps<{ channel: Channel }>()
const view = ref<'agent' | 'client'>(props.channel.enrollment_token ? 'agent' : 'client')
const origins = ref({ agent: location.origin, client: location.origin })
const credential = computed(() =>
  view.value === 'agent' ? props.channel.enrollment_token : props.channel.mcp_bearer,
)
const label = computed(() => (view.value === 'agent' ? '注册凭证' : 'MCP Bearer'))
const target = ref(validID(props.channel.target_rule) ? props.channel.target_rule : '')
const arch = ref('amd64')
const mode = ref<Mode>('readonly')
const ttl = ref('')
const allowPath = ref('')
const show = ref(false)
const status = ref('')
const endpoint = computed(() => {
  try {
    const u = new URL(origins.value[view.value])
    if (
      !['http:', 'https:'].includes(u.protocol) ||
      u.username ||
      u.password ||
      u.pathname !== '/' ||
      u.search ||
      u.hash ||
      !/^[A-Za-z0-9.:\[\]-]+$/.test(u.host)
    )
      return ''
    return u.origin
  } catch {
    return ''
  }
})
const quote = (arg: string) => "'" + arg.replaceAll("'", "'\\''") + "'"
const command = computed(() => {
  if (!endpoint.value || !validID(target.value)) return ''
  const args = [
    './revmcp-agent-linux-' + arch.value,
    '--hub ' + quote(endpoint.value.replace(/^http/, 'ws') + '/agent/ws'),
    '--target-id ' + target.value + ' --mode ' + mode.value,
  ]
  if (ttl.value) args.push('--ttl ' + ttl.value)
  if (allowPath.value) args.push('--allow-path ' + quote(allowPath.value))
  return [
    '(',
    '  read -rs -p "Enrollment token: " REVMCP_ENROLL_TOKEN || exit 1',
    '  export REVMCP_ENROLL_TOKEN',
    '  ' + args.join(' \\\n    '),
    ')',
  ].join('\n')
})
const config = computed(() =>
  JSON.stringify(
    {
      mcpServers: {
        revmcp: {
          url: endpoint.value + '/mcp' + (target.value ? '/' + target.value : ''),
          headers: { Authorization: 'Bearer <mcp_bearer>' },
        },
      },
    },
    null,
    2,
  ),
)
function switchView(next: typeof view.value) {
  view.value = next
  show.value = false
  status.value = ''
}
async function copy(value: string, what: string) {
  try {
    if (navigator.clipboard) {
      await navigator.clipboard.writeText(value)
    } else {
      // A modal dialog makes everything outside it inert, including inputs.
      const dialog = document.querySelector('dialog[open]')
      if (!dialog) throw new Error('接入向导已关闭')
      const focused = document.activeElement
      const field = document.createElement('textarea')
      field.readOnly = true
      field.value = value
      field.className = 'copy-buffer'
      dialog.append(field)
      try {
        field.select()
        if (!document.execCommand('copy')) throw new Error('无法复制')
      } finally {
        field.remove()
        if (focused instanceof HTMLElement) focused.focus({ preventScroll: true })
      }
    }
    status.value = what + '已复制'
  } catch {
    status.value = '浏览器不支持自动复制，请手动复制。复制凭证时请先点击「显示」。'
  }
}
</script>
<template>
  <div class="detail-meta">
    <b>{{ channel.channel }}</b>
    <span>
      目标规则
      <code>{{ channel.target_rule }}</code>
    </span>
    <span class="tag" :class="channel.access">最高模式 · {{ modes[channel.access] }}</span>
  </div>
  <div v-if="channel.enrollment_token || channel.mcp_bearer" class="tabs guide-tabs" aria-label="配置类型">
    <button v-if="channel.enrollment_token" :aria-pressed="view === 'agent'" @click="switchView('agent')">
      <Server />
      启动 Agent
    </button>
    <button v-if="channel.mcp_bearer" :aria-pressed="view === 'client'" @click="switchView('client')">
      <CodeXml />
      配置 MCP 客户端
    </button>
  </div>
  <p v-else class="warning">没有有效的凭证，请先轮换。</p>
  <template v-if="credential">
    <div class="secret">
      <div class="between">
        <b class="row">
          <KeyRound />
          {{ label }}
        </b>
        <div class="actions">
          <button class="quiet" @click="show = !show">
            <EyeOff v-if="show" />
            <Eye v-else />
            {{ show ? '隐藏' : '显示' }}
          </button>
          <button @click="copy(credential, label)">
            <Copy />
            复制{{ label }}
          </button>
        </div>
      </div>
      <pre v-if="show">{{ credential }}</pre>
    </div>
    <div class="fields">
      <label>
        {{ view === 'agent' ? 'Agent 可访问的 Hub 地址' : 'MCP 客户端可访问的 Hub 地址' }}
        <input v-model.trim="origins[view]" placeholder="https://mcp.example.com" />
      </label>
      <label>
        目标 ID
        <input
          v-model.trim="target"
          maxlength="128"
          :placeholder="view === 'agent' ? '须匹配 ' + channel.target_rule : '留空使用聚合端点'"
        />
      </label>
    </div>
    <div v-if="view === 'agent'" class="fields">
      <label>
        处理器架构
        <select v-model="arch">
          <option>amd64</option>
          <option>arm64</option>
        </select>
      </label>
      <label>
        Agent 模式
        <select v-model="mode">
          <option value="readonly">只读</option>
          <option v-if="channel.access !== 'readonly'" value="restricted">受限执行</option>
          <option v-if="channel.access === 'full'" value="full">完整执行</option>
        </select>
      </label>
    </div>
    <details v-if="view === 'agent'" class="limits">
      <summary>
        运行限制 · {{ ttl ? ttl + ' 后退出' : '不限时' }} ·
        {{ allowPath ? '已限定读取范围' : '默认路径策略' }}
      </summary>
      <div class="fields">
        <label>
          Agent 自动退出
          <select v-model="ttl">
            <option value="">不限时</option>
            <option value="30m">30 分钟后</option>
            <option value="1h">1 小时后</option>
            <option value="2h">2 小时后</option>
            <option value="8h">8 小时后</option>
          </select>
        </label>
        <label>
          允许读取的路径
          <input v-model.trim="allowPath" class="mono" placeholder="如 /var/log/*" />
        </label>
      </div>
      <small>只限制文件读取、检索和下载。留空沿用默认策略。上传和命令不受此规则限制。</small>
    </details>
    <p v-if="!endpoint" class="error" role="alert">请填写有效的 HTTP(S) 源地址，不含路径或凭证。</p>
    <p v-else-if="target && !validID(target)" class="error" role="alert">请填写合法的目标 ID。</p>
    <p v-else-if="view === 'agent' && allowPath && !allowPath.startsWith('/')" class="error" role="alert">
      读取路径需要使用绝对路径。
    </p>
    <p
      v-else-if="target && validID(channel.target_rule) && target !== channel.target_rule"
      class="error"
      role="alert"
    >
      此渠道仅允许目标 {{ channel.target_rule }}。
    </p>
    <template v-else-if="view === 'agent'">
      <div v-if="command" class="snippet">
        <div class="between">
          <b>目标机启动命令 · Bash</b>
          <button @click="copy(command, '启动命令')">
            <Copy />
            复制命令
          </button>
        </div>
        <pre>{{ command }}</pre>
      </div>
      <p v-else class="info">填写匹配规则的目标 ID 后生成启动命令。</p>
      <small>将 Agent 放入当前目录，运行命令后按提示输入注册凭证。跨主机请确认 Hub 地址可达。</small>
    </template>
    <template v-else>
      <div class="snippet">
        <div class="between">
          <b>MCP 配置 · {{ target ? '单机' : '聚合' }}</b>
          <button @click="copy(config, '客户端配置')">
            <Copy />
            复制配置
          </button>
        </div>
        <pre>{{ config }}</pre>
      </div>
      <small>在客户端替换 &lt;mcp_bearer&gt;。清空目标 ID 可生成聚合配置。</small>
    </template>
    <p role="status" v-if="status" class="copy-status">{{ status }}</p>
  </template>
</template>
<style>
.guide-tabs {
  margin-top: -6px;
}
.limits summary {
  cursor: pointer;
  color: var(--brand);
  font-size: 13px;
}
.limits .fields {
  margin: 12px 0 6px;
}
.secret {
  padding: 10px 14px;
  background: var(--surface);
  border: 1px solid var(--line);
  border-radius: 9px;
}
.secret b svg {
  color: var(--brand);
}
.secret pre {
  margin-top: 8px;
  background: white;
  max-height: 120px;
}
.secret button,
.snippet button {
  font-size: 12px;
  min-height: 30px;
  padding: 5px 10px;
}
.snippet {
  background: #121d35;
  border-radius: 9px;
  overflow: hidden;
}
.snippet .between {
  background: #202e49;
  color: #dce4f7;
  padding: 6px 10px 6px 16px;
  font-size: 12px;
}
.snippet button {
  background: transparent;
  border-color: #485873;
  color: white;
}
.snippet pre {
  background: transparent;
  color: #e0eaff;
  line-height: 1.55;
  padding: 13px 16px;
}
.snippet + small {
  margin-top: -6px;
}
.copy-status {
  position: sticky;
  bottom: 0;
  justify-self: center;
  background: #203150;
  color: white;
  border-radius: 8px;
  padding: 8px 14px;
  font-size: 13px;
}
.copy-buffer {
  position: fixed;
  opacity: 0;
  pointer-events: none;
  inset: 0 auto auto 0;
}
</style>
