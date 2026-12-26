<script setup lang="ts">
import { computed, ref } from 'vue'
import { KeyRound, Copy } from '@lucide/vue'
import Modal from './Modal.vue'
import { type Client, type Channel, date, Unauthorized } from './api'
import { useCopy } from './copy'
const props = defineProps<{ client: Client; channels: Channel[]; now: number }>()
const emit = defineEmits<{ error: [e: unknown] }>()
interface Status {
  fingerprint: string
  token?: string
  grant_id?: string
  channel?: string
  until?: string
}
const current = ref<Status>()
const open = ref(false)
const busy = ref(false)
const error = ref('')
const show = ref(false)
const channel = ref<Channel>()
const confirm = ref<'' | 'rotate' | 'disable'>('')
const { status, copy } = useCopy()
const eligible = computed(() =>
  props.channels.filter(
    (c) =>
      c.mcp_active &&
      Date.parse(c.mcp_expires_at) > props.now &&
      c.mcp_scopes.some((s) => s.startsWith('exec:')) &&
      c.access !== 'readonly',
  ),
)
function closeDialog() {
  open.value = false
  reset()
}
function saved() {
  if (current.value) current.value.token = undefined
  show.value = false
  status.value = ''
}
function reset() {
  current.value = undefined
  channel.value = undefined
  confirm.value = ''
  show.value = false
  status.value = ''
  error.value = ''
}
async function request(action?: 'issue' | 'rotate' | 'disable' | 'grant' | 'withdraw') {
  if (busy.value) return
  if (!action) {
    reset()
    open.value = true
  }
  busy.value = true
  error.value = ''
  try {
    const response = await props.client.request<Status>(
      '/admin/super-mcp',
      action ? 'POST' : 'GET',
      action
        ? {
            action,
            fingerprint: current.value?.fingerprint,
            channel: action === 'grant' ? channel.value?.channel : undefined,
            mcp_revision: action === 'grant' ? channel.value?.mcp_revision : undefined,
            grant_id: action === 'withdraw' ? current.value?.grant_id : undefined,
          }
        : undefined,
    )
    reset()
    current.value = response
  } catch (e) {
    if (e instanceof Unauthorized) emit('error', e)
    else error.value = e instanceof Error ? e.message : '请求失败'
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <button @click="request()">
    <KeyRound />
    超管 MCP 密钥
  </button>
  <Modal v-if="open" title="超管 MCP 密钥" :busy="busy" @close="closeDialog">
    <p class="sub">
      在聚合端点
      <code>/mcp</code>
      使用此密钥，可查看所有渠道、诊断在线主机并读取 Agent 允许的文件。密钥长期有效，请妥善保管。
    </p>
    <template v-if="current">
      <template v-if="!current.fingerprint">
        <p>当前未启用</p>
        <div class="dialog-actions">
          <button class="primary" :disabled="busy" @click="request('issue')">生成密钥</button>
        </div>
      </template>
      <template v-else>
        <div class="between">
          <b>已启用</b>
          <code>指纹 {{ current.fingerprint }}</code>
        </div>
        <template v-if="current.token">
          <p>密钥仅在本次显示。关闭后无法找回，请先复制并保存。</p>
          <input
            readonly
            aria-label="新密钥"
            :type="show ? 'text' : 'password'"
            :value="current.token"
            autocomplete="off"
            @focus="($event.target as HTMLInputElement).select()"
          />
          <div class="actions">
            <button @click="show = !show">{{ show ? '隐藏' : '显示' }}</button>
            <button class="primary" @click="copy(current.token, '密钥')">
              <Copy />
              复制密钥
            </button>
            <button @click="saved">已保存</button>
          </div>
          <p role="status" v-if="status">{{ status }}</p>
        </template>
        <template v-else-if="confirm">
          <p>
            确认{{ confirm === 'rotate' ? '轮换' : '停用' }}密钥？旧密钥将立即失效，临时执行授权也会撤销。
          </p>
          <div class="dialog-actions">
            <button :disabled="busy" @click="confirm = ''">取消</button>
            <button class="danger" :disabled="busy" @click="request(confirm)">
              {{ confirm === 'rotate' ? '确认轮换' : '确认停用' }}
            </button>
          </div>
        </template>
        <template v-else>
          <b>临时执行授权</b>
          <template v-if="current.channel && current.until && Date.parse(current.until) > now">
            <p>{{ current.channel }} · 截止 {{ date(current.until) }}</p>
            <button :disabled="busy" @click="request('withdraw')">撤销执行授权</button>
          </template>
          <template v-else-if="eligible.length">
            <p class="sub">
              所有持有此密钥的客户端都将获得所选渠道的执行权限，可能包含上传和 Shell。最长 10 分钟，仍受 Agent
              限制。
            </p>
            <label>
              授权渠道
              <select v-model="channel">
                <option :value="undefined">选择渠道</option>
                <option v-for="c in eligible" :key="c.mcp_revision" :value="c">
                  {{ c.channel }} · {{ c.mcp_scopes.join(' / ') }}
                </option>
              </select>
            </label>
            <button :disabled="busy || !channel" @click="request('grant')">授予临时执行权限</button>
          </template>
          <p v-else class="sub">暂无具备有效执行权限的渠道。</p>
          <div class="dialog-actions">
            <button class="danger" :disabled="busy" @click="confirm = 'disable'">停用密钥</button>
            <button :disabled="busy" @click="confirm = 'rotate'">轮换密钥</button>
          </div>
        </template>
      </template>
    </template>
    <p v-else-if="busy">读取中…</p>
    <p role="alert" class="error" v-if="error">{{ error }} 请刷新渠道列表后重新打开窗口核对状态。</p>
  </Modal>
</template>
