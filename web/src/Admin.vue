<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  Plus,
  Power,
  Trash2,
  ArrowRight,
  RotateCw,
  ShieldOff,
  BookOpen,
  KeyRound,
  Server,
  CircleCheck,
} from '@lucide/vue'
import {
  type Overview,
  type Channel,
  type Client,
  type Mode,
  Unauthorized,
  date,
  modes,
  validID,
  type AdminTarget,
  canEnter,
  credentialState,
} from './api'
import Modal from './Modal.vue'
import Channels from './Channels.vue'
import Hosts from './Hosts.vue'
import Guide from './Guide.vue'
import SuperKey from './SuperKey.vue'

const props = defineProps<{ data: Overview; page: 'channels' | 'hosts'; client: Client; now: number }>()
const emit = defineEmits<{
  error: [e: unknown]
  refresh: []
  enter: [bearer: string, target?: AdminTarget]
}>()
const notice = ref('')
const pending = ref(false)
const error = ref('')
const popup = ref<'' | 'new' | 'detail' | 'guide' | 'confirm' | 'batch'>('')
const selected = ref<Channel>()
const secrets = ref<Channel>()
const accessible = computed(
  () => new Set(props.data.channels.filter((c) => canEnter(c, props.now)).map((c) => c.channel)),
)
const expired = computed(
  () => new Set(props.data.targets.filter((t) => Date.parse(t.enrollment_expires_at) <= props.now)),
)
const credentials = computed(() => {
  const c = selected.value
  if (!c) return []
  return [
    {
      kind: 'agent',
      label: 'Agent 注册凭证',
      until: c.agent_expires_at,
      active: c.agent_active,
      icon: Server,
    },
    { kind: 'mcp', label: 'MCP 凭证', until: c.mcp_expires_at, active: c.mcp_active, icon: KeyRound },
  ].map((item) => ({ ...item, state: credentialState(item.active, item.until, props.now) }))
})
const initial = () => ({
  name: '',
  profile: '',
  target: '',
  mode: 'readonly' as Mode,
  scopes: ['read'],
  agentHours: 2,
  mcpHours: 24,
})
const form = ref(initial())
const preset = computed(() => props.data.profiles[form.value.profile])
type Action = {
  title: string
  description: string
  path: string
  name: string
} & (
  | { type: 'enter'; target?: AdminTarget }
  | { type: 'shutdown'; target: AdminTarget }
  | { type: 'delete' | 'credential' | 'batch' }
)
const action = ref<Action>()
const typed = ref('')
const batch = ref<{
  targets: { channel_id: string; target_id: string; accepted: boolean; error?: string }[]
  failed: number
}>()
const base = (name: string) => '/admin/channels/' + encodeURIComponent(name)
function open(view: typeof popup.value, c?: Channel) {
  error.value = ''
  notice.value = ''
  selected.value = c
  popup.value = view
  secrets.value = undefined
  typed.value = ''
  if (view === 'new') form.value = initial()
}
function confirm(next: Action) {
  action.value = next
  open('confirm')
}
function enter(name: string, target?: AdminTarget) {
  confirm({
    type: 'enter',
    title: '切换到渠道',
    name,
    target,
    description:
      '将退出管理员身份，使用渠道 ' +
      name +
      ' 的 MCP 凭证' +
      (target ? '打开主机 ' + target.target_id + ' 并采集系统信息。' : '查看已授权的主机。') +
      '返回管理台需要重新登录。',
    path: base(name) + '/reveal/mcp',
  })
}
function shutdown(t: AdminTarget) {
  confirm({
    type: 'shutdown',
    target: t,
    title: '下线主机',
    name: t.target_id,
    description: '渠道 ' + t.channel + ' 的目标进程将退出，当前任务会中断。不会删除二进制。',
    path: base(t.channel) + '/targets/' + encodeURIComponent(t.target_id) + '/shutdown',
  })
}
async function invoke(task: () => Promise<void>) {
  if (pending.value) return
  pending.value = true
  error.value = ''
  try {
    await task()
  } catch (e) {
    if (e instanceof Unauthorized) emit('error', e)
    else error.value = e instanceof Error ? e.message : '请求失败'
  } finally {
    pending.value = false
  }
}
function guide(detail: Channel) {
  open('guide')
  secrets.value = detail
}
function issue() {
  void invoke(async () => {
    const f = form.value
    if (!validID(f.name)) throw new Error('渠道名限 1–128 位字母、数字、点、短横线或下划线')
    if (!f.profile && !f.scopes.length) throw new Error('至少选择一项权限')
    const policy = f.profile
      ? {}
      : {
          target: f.target,
          agent_mode: f.mode,
          mcp_scopes: f.scopes,
          agent_ttl: Math.round(f.agentHours * 3600) * 1e9,
          mcp_ttl: Math.round(f.mcpHours * 3600) * 1e9,
        }
    guide(
      await props.client.request<Channel>('/admin/channels', 'POST', {
        name: f.name,
        profile: f.profile,
        policy,
      }),
    )
    emit('refresh')
  })
}
function change(c: Channel, kind: string, rotate: boolean) {
  const label = kind === 'agent' ? 'Agent 注册凭证' : 'MCP 凭证'
  confirm({
    type: 'credential',
    title: (rotate ? '轮换' : '吊销') + label,
    description:
      kind === 'agent'
        ? '原凭证无法再建立连接，已有连接继续在线。'
        : '使用旧凭证的客户端将无法继续调用工具。',
    path: base(c.channel) + (rotate ? '/rotate/' : '/revoke/') + kind,
    name: c.channel,
  })
}
function perform() {
  const a = action.value
  if (!a || typed.value !== a.name) return
  void invoke(async () => {
    if (a.type === 'batch') {
      batch.value = await props.client.request(a.path, 'POST', {})
      open('batch')
    } else if (a.type === 'enter') {
      const detail = await props.client.request<Channel>(a.path, 'POST')
      if (!detail.mcp_bearer) throw new Error('渠道 MCP 凭证已失效，请轮换后再试')
      emit('enter', detail.mcp_bearer, a.target)
      return
    } else if (a.type === 'credential') {
      const detail = await props.client.request<Channel>(a.path, 'POST')
      if (detail.enrollment_token || detail.mcp_bearer) guide(detail)
      else {
        open('')
        notice.value = a.title + ' · 已完成'
      }
    } else if (a.type === 'delete') {
      await props.client.request(a.path, 'DELETE')
      open('')
      notice.value = '已删除渠道 ' + a.name
    } else if (a.type === 'shutdown') {
      const result = await props.client.request<{ accepted: boolean }>(a.path, 'POST', {
        connected_at: a.target.connected_at,
      })
      if (!result.accepted) throw new Error('目标未接受退出请求')
      open('')
      notice.value = '主机 ' + a.name + ' 已接受退出请求，请刷新确认连接状态'
    }
    emit('refresh')
  })
}
</script>
<template>
  <div class="between heading">
    <div>
      <h1>{{ page === 'channels' ? '渠道与凭证' : '在线主机' }}</h1>
      <p class="sub" v-if="page === 'channels'">管理 Agent 注册与 MCP 访问权限，按渠道隔离目标主机。</p>
      <p class="sub" v-else>共 {{ data.targets.length }} 台主机在线。打开主机前需切换到所属渠道。</p>
    </div>
    <div v-if="page === 'channels'" class="actions">
      <SuperKey :client="client" :channels="data.channels" :now="now" @error="emit('error', $event)" />
      <button class="primary" @click="open('new')">
        <Plus />
        新建渠道
      </button>
    </div>
    <button
      v-else-if="expired.size"
      class="danger"
      @click="
        confirm({
          type: 'batch',
          title: '批量下线',
          name: '全部渠道',
          path: '/admin/targets/expired/shutdown',
          description: '将重新扫描所有渠道，下线执行时注册凭证已过期的连接，可能包含当前筛选之外的主机。',
        })
      "
    >
      <Power />
      下线过期连接
    </button>
  </div>
  <div v-if="notice" class="success" role="status">
    <CircleCheck />
    {{ notice }}
  </div>
  <Channels
    v-if="page === 'channels'"
    :channels="data.channels"
    :now="now"
    @manage="(c) => open('detail', c)"
    @enter="enter"
  />
  <Hosts
    v-else
    :targets="data.targets"
    :accessible="accessible"
    :expired="expired"
    @enter="enter"
    @shutdown="shutdown"
  />
  <Modal
    v-if="popup"
    :key="popup"
    :title="
      {
        new: '新建渠道',
        detail: selected?.channel || '',
        guide: '接入向导',
        confirm: action?.title || '',
        batch: '下线结果',
      }[popup]
    "
    :busy="pending"
    :compact="popup === 'confirm'"
    @close="open('')"
  >
    <form v-if="popup === 'new'" @submit.prevent="issue" class="stack">
      <div class="fields">
        <label>
          渠道名称
          <input v-model.trim="form.name" maxlength="128" required placeholder="test-lab" />
        </label>
        <label>
          签发策略
          <select v-model="form.profile">
            <option value="">自定义</option>
            <option v-for="(_, p) in data.profiles" :key="p" :value="p">{{ p }}</option>
          </select>
        </label>
      </div>
      <p v-if="preset" class="sub">
        {{ preset.target_rule }} · {{ modes[preset.agent_mode] }} · {{ preset.mcp_scopes.join(' / ') }}
        <br />
        注册有效期 {{ preset.agent_ttl / 3.6e12 }} 小时 · MCP 有效期 {{ preset.mcp_ttl / 3.6e12 }} 小时
      </p>
      <template v-else>
        <div class="fields">
          <label>
            目标规则
            <input v-model.trim="form.target" required maxlength="128" placeholder="app-01 或 app-*" />
          </label>
          <label>
            Agent 最高模式
            <select v-model="form.mode">
              <option v-for="(label, key) in modes" :key="key" :value="key">{{ label }}</option>
            </select>
          </label>
        </div>
        <div class="fields">
          <label>
            注册有效期（小时）
            <input
              type="number"
              min="0.01"
              max="2500"
              step="0.01"
              required
              v-model.number="form.agentHours"
            />
          </label>
          <label>
            MCP 有效期（小时）
            <input type="number" min="0.01" max="2500" step="0.01" required v-model.number="form.mcpHours" />
          </label>
        </div>
        <fieldset>
          <legend>MCP 权限</legend>
          <div class="actions">
            <label
              class="check"
              v-for="s in ['read', 'exec:restricted', 'exec:full', 'exec:session']"
              :key="s"
            >
              <input type="checkbox" :value="s" v-model="form.scopes" />
              {{ s }}
            </label>
          </div>
        </fieldset>
        <small>
          浏览主机需要 read。完整执行模式下，exec:full 可执行任意命令，exec:session
          可打开持久会话，二者均允许上传。
        </small>
      </template>
      <p v-if="(preset?.agent_mode || form.mode) === 'full'" class="warning">
        完整执行可使用 Agent 进程的系统权限。请核对目标，并仅对可信用户授权。
      </p>
      <div class="dialog-actions">
        <button type="button" :disabled="pending" @click="open('')">取消</button>
        <button class="primary" :disabled="pending">
          <KeyRound />
          签发凭证
        </button>
      </div>
    </form>
    <template v-if="popup === 'detail' && selected">
      <div class="detail-meta">
        <span>
          目标规则
          <code>{{ selected.target_rule }}</code>
        </span>
        <span class="tag" :class="selected.access">{{ modes[selected.access] }}</span>
        <span class="mono">{{ selected.mcp_scopes.join(' · ') }}</span>
      </div>
      <div class="credential between" v-for="item in credentials" :key="item.kind">
        <div class="name">
          <span class="tile"><component :is="item.icon" /></span>
          <div>
            <b>{{ item.label }}</b>
            <small>
              <span :class="item.state === '有效' ? 'ok' : 'warn'">{{ item.state }}</span>
              <template v-if="item.state !== '已吊销'">· {{ date(item.until) }} 到期</template>
            </small>
          </div>
        </div>
        <div class="actions">
          <button :disabled="pending" @click="change(selected, item.kind, true)">
            <RotateCw />
            轮换
          </button>
          <button
            class="danger"
            :disabled="pending || item.state !== '有效'"
            @click="change(selected, item.kind, false)"
          >
            <ShieldOff />
            吊销
          </button>
        </div>
      </div>
      <div class="dialog-actions">
        <button
          class="danger quiet"
          :disabled="pending"
          @click="
            confirm({
              type: 'delete',
              title: '删除渠道',
              description: '两类凭证都将失效，并断开该渠道所有在线主机。',
              path: base(selected.channel),
              name: selected.channel,
            })
          "
        >
          <Trash2 />
          删除渠道
        </button>
        <button v-if="canEnter(selected, now)" :disabled="pending" @click="enter(selected.channel)">
          进入渠道
          <ArrowRight />
        </button>
        <button
          class="primary"
          :disabled="pending"
          @click="
            invoke(async () =>
              guide(await client.request<Channel>(base(selected!.channel) + '/reveal', 'POST')),
            )
          "
        >
          <BookOpen />
          查看凭证与接入向导
        </button>
      </div>
    </template>
    <Guide v-if="popup === 'guide' && secrets" :channel="secrets" />
    <form class="stack" v-if="popup === 'confirm' && action" @submit.prevent="perform">
      <p :class="action.type === 'enter' ? 'info' : 'warning'">{{ action.description }}</p>
      <label>
        输入「{{ action.name }}」确认
        <input v-model="typed" autocomplete="off" required autofocus />
      </label>
      <div class="dialog-actions">
        <button type="button" :disabled="pending" @click="open('')">取消</button>
        <button
          :class="action.type === 'enter' ? 'primary' : 'destructive'"
          :disabled="pending || typed !== action.name"
        >
          确认{{ action.title }}
        </button>
      </div>
    </form>
    <template v-if="popup === 'batch' && batch">
      <p>已匹配 {{ batch.targets.length }} 台，失败 {{ batch.failed }} 台</p>
      <p v-for="t in batch.targets" :key="t.channel_id + '/' + t.target_id">
        {{ t.channel_id }} / {{ t.target_id }} · {{ t.accepted ? '已接受' : t.error }}
      </p>
    </template>
    <p class="error" role="alert" v-if="error">{{ error }}</p>
  </Modal>
</template>
