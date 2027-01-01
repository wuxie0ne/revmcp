<script setup lang="ts">
import { ref } from 'vue'
import { KeyRound, Copy } from '@lucide/vue'
import Modal from './Modal.vue'
import { type Client, Unauthorized } from './api'
import { useCopy } from './copy'
const props = defineProps<{ client: Client }>()
const emit = defineEmits<{ error: [e: unknown] }>()
interface Status {
  fingerprint: string
  token?: string
}
const current = ref<Status>()
const open = ref(false)
const busy = ref(false)
const error = ref('')
const show = ref(false)
const confirm = ref<'' | 'rotate' | 'disable'>('')
const { status, copy } = useCopy()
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
  confirm.value = ''
  show.value = false
  status.value = ''
  error.value = ''
}
async function request(action?: 'issue' | 'rotate' | 'disable') {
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
      使用此密钥，默认拥有所有渠道的最高 MCP 权限（读取、命令执行、持久 Shell 和文件传输），仍受目标规则及各
      Agent 模式与本地策略限制。密钥长期有效，请妥善保管。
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
          <p>确认{{ confirm === 'rotate' ? '轮换' : '停用' }}密钥？旧密钥将立即失效。</p>
          <div class="dialog-actions">
            <button :disabled="busy" @click="confirm = ''">取消</button>
            <button class="danger" :disabled="busy" @click="request(confirm)">
              {{ confirm === 'rotate' ? '确认轮换' : '确认停用' }}
            </button>
          </div>
        </template>
        <template v-else>
          <div class="dialog-actions">
            <button class="danger" :disabled="busy" @click="confirm = 'disable'">停用密钥</button>
            <button :disabled="busy" @click="confirm = 'rotate'">轮换密钥</button>
          </div>
        </template>
      </template>
    </template>
    <p v-else-if="busy">读取中…</p>
    <p role="alert" class="error" v-if="error">{{ error }} 请重新打开窗口核对状态。</p>
  </Modal>
</template>
