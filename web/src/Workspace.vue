<script setup lang="ts">
import { ref, computed, watch, onBeforeUnmount } from 'vue'
import {
  Activity,
  ArrowLeft,
  Upload,
  Download,
  Play,
  Square,
  Search,
  FileText,
  Network,
  Monitor,
  RefreshCw,
  Cpu,
  ArrowLeftRight,
  SquareTerminal,
  LoaderCircle,
  Clock3,
  ShieldCheck,
  Folder,
} from '@lucide/vue'
import Hosts from './Hosts.vue'
import {
  type Access,
  type Target,
  type AdminTarget,
  type Client,
  ConnectionChanged,
  Unauthorized,
  date,
  modes,
} from './api'
import { upload, download, canStreamDownload } from './files'
import { readOutput, type Output } from './output'
import Modal from './Modal.vue'
import Diagnostics from './Diagnostics.vue'

const props = defineProps<{
  client: Client
  targets: Target[]
  access: Access
  initialTarget?: AdminTarget
}>()
const emit = defineEmits<{ error: [e: unknown]; refresh: [] }>()
const selected = ref<Target>()
const notice = ref('')
const tabs = [
  { name: '系统信息', icon: Cpu },
  { name: '进程', icon: Activity },
  { name: '监听端口', icon: Network },
  { name: '日志', icon: FileText },
  { name: '文件传输', icon: ArrowLeftRight },
  { name: '运行命令', icon: SquareTerminal },
] as const
type Tab = (typeof tabs)[number]['name']
const tab = ref<Tab>('系统信息')
const has = (s: string) => props.access.scopes.includes(s)
const canRun = computed(() =>
  selected.value?.mode === 'full'
    ? has('exec:full')
    : selected.value?.mode === 'restricted' && (has('exec:restricted') || has('exec:full')),
)
const canUpload = computed(() => selected.value?.mode === 'full' && (has('exec:full') || has('exec:session')))
const diagnostics = computed(
  () => tab.value === '系统信息' || tab.value === '进程' || tab.value === '监听端口',
)
const path = ref(''),
  logPath = ref(''),
  pattern = ref(''),
  filter = ref(''),
  command = ref(''),
  workdir = ref('')
const file = ref<File>()
const overwrite = ref(false)
const seconds = ref(30)
const confirm = ref<'' | '运行命令' | '上传文件'>('')
const output = ref<Output>()
const showRaw = ref(false)
const error = ref('')
const collected = ref('')
const busy = ref(false)
let current: AbortController | undefined
function cancel() {
  current?.abort()
  current = undefined
  busy.value = false
  overwrite.value = false
  error.value = tab.value === '文件传输' ? '已取消等待。写入可能已完成，请核对远端状态。' : '已取消请求。'
}
onBeforeUnmount(() => current?.abort())
function clearResult() {
  if (busy.value) cancel()
  output.value = undefined
  showRaw.value = false
  error.value = collected.value = ''
  confirm.value = ''
  overwrite.value = false
  file.value = undefined
}
function openTab(next: Tab) {
  if (tab.value === next) return
  clearResult()
  tab.value = next
  if (diagnostics.value) void run()
}
function select(t?: Target) {
  clearResult()
  for (const field of [notice, path, logPath, pattern, filter, command, workdir]) field.value = ''
  seconds.value = 30
  tab.value = '系统信息'
  selected.value = t
  if (t) void run()
}

function sameConnection(t: Target, other: Target | AdminTarget) {
  return t.target_id === other.target_id && t.connected_at === other.connected_at
}
const initial = props.initialTarget
if (initial) {
  const target = props.targets.find((t) => sameConnection(t, initial))
  if (target) select(target)
  else notice.value = '目标 ' + initial.target_id + ' 已下线、重连或不可见，请重新选择。'
}
watch(
  () => props.targets,
  (targets) => {
    const old = selected.value
    if (!old) return
    const t = targets.find((t) => sameConnection(t, old))
    if (!t) {
      select()
      notice.value = '主机 ' + old.target_id + ' 已下线或连接信息有变，请重新选择。'
      return
    }
    selected.value = t
    if (diagnostics.value && !busy.value) void run()
  },
)
function pick(e: Event) {
  file.value = (e.target as HTMLInputElement).files?.[0]
  overwrite.value = false
}
async function run(action?: 'upload' | 'download') {
  if (!selected.value || busy.value) return
  confirm.value = ''
  const target = selected.value
  const ctl = new AbortController()
  current = ctl
  const signal = AbortSignal.any([
    ctl.signal,
    AbortSignal.timeout(tab.value === '文件传输' ? 3600000 : 140000),
  ])
  output.value = undefined
  showRaw.value = false
  error.value = collected.value = ''
  busy.value = true
  try {
    let result: Output
    if (tab.value === '文件传输') {
      let text: string
      if (!path.value.startsWith('/')) throw new Error('请填写绝对路径')
      if (action === 'upload' && file.value && canUpload.value)
        text = await upload(props.client, target, path.value, file.value, overwrite.value, signal)
      else if (action === 'download') text = await download(props.client, target, path.value, signal)
      else throw new Error('请先选择文件并确认上传权限')
      result = { text }
    } else {
      let name: string,
        args: object = {}
      switch (tab.value) {
        case '进程':
          name = 'diagnose'
          args = { view: 'processes', limit: 20, filter: filter.value }
          break
        case '监听端口':
          name = 'diagnose'
          args = { view: 'ports' }
          break
        case '日志':
          if (!logPath.value.startsWith('/')) throw new Error('请填写日志绝对路径')
          name = pattern.value ? 'grep_file' : 'read_file'
          args = pattern.value
            ? { path: logPath.value, pattern: pattern.value, max_bytes: 16384, max_matches: 100 }
            : { path: logPath.value, tail_lines: 100, max_bytes: 16384 }
          break
        case '运行命令':
          if (!canRun.value || !command.value.trim()) throw new Error('命令为空或权限不足')
          name = 'exec_command'
          args = {
            command: command.value,
            workdir: workdir.value,
            timeout_sec: seconds.value,
            max_bytes: 32768,
          }
          break
        default:
          name = 'diagnose'
          args = { view: 'system' }
      }
      result = readOutput(target.target_id, name, await props.client.tool(target, name, args, signal))
    }
    if (current === ctl) {
      output.value = result
      collected.value = new Date().toLocaleTimeString('zh-CN', { hour12: false })
    }
  } catch (e) {
    if (current !== ctl) return
    if (e instanceof Unauthorized) emit('error', e)
    else if (e instanceof ConnectionChanged) {
      select()
      notice.value = '主机 ' + target.target_id + ' 已重新连接，操作已拒绝。请重新选择。'
      emit('refresh')
    } else error.value = e instanceof Error ? e.message : '操作失败'
  } finally {
    if (current === ctl) {
      current = undefined
      busy.value = false
      overwrite.value = false
    }
  }
}
</script>
<template>
  <template v-if="!selected">
    <div class="heading between">
      <div>
        <h1>在线主机</h1>
        <p class="sub">选择主机查看实时采集的系统信息、进程和端口。</p>
      </div>
      <div class="access-meta">
        <span class="row">
          <ShieldCheck />
          {{ access.scopes.join(' · ') }}
        </span>
        <small>
          <Clock3 />
          {{ date(access.expires_at) }} 到期
        </small>
      </div>
    </div>
    <p v-if="notice" class="warning" role="status">{{ notice }}</p>
  </template>
  <KeepAlive>
    <Hosts v-if="!selected" :targets="targets" @open="select" />
  </KeepAlive>
  <template v-if="selected">
    <div class="between host-heading">
      <div class="name">
        <button class="quiet" @click="select()">
          <ArrowLeft />
          全部主机
        </button>
        <span class="tile host-tile"><Monitor /></span>
        <div>
          <div class="row">
            <h1>{{ selected.target_id }}</h1>
            <span class="tag" :class="selected.mode">{{ modes[selected.mode] }}</span>
          </div>
          <small>
            {{ selected.hostname }} · {{ selected.arch }} · Agent {{ selected.version }} · RPC
            {{ selected.protocol }}
          </small>
        </div>
      </div>
      <div v-if="busy" class="actions">
        <span role="status" class="row">
          <LoaderCircle class="spin" />
          正在请求
        </span>
        <button class="danger" @click="cancel">
          <Square />
          取消操作
        </button>
      </div>
      <div v-else-if="diagnostics" class="actions">
        <small v-if="collected">采集于 {{ collected }}</small>
        <button @click="run()">
          <RefreshCw />
          重新采集
        </button>
      </div>
    </div>
    <div class="tabs tools" role="group" aria-label="主机工具">
      <template v-for="t in tabs" :key="t.name">
        <button
          v-if="(t.name !== '运行命令' || canRun) && (t.name !== '文件传输' || selected.file_transfer)"
          :aria-pressed="tab === t.name"
          @click="openTab(t.name)"
        >
          <component :is="t.icon" />
          {{ t.name }}
        </button>
      </template>
    </div>
    <form class="actions proc-filter" v-if="tab === '进程'" @submit.prevent="run()">
      <label class="input-icon search">
        <Search />
        <input type="search" v-model="filter" aria-label="进程筛选" placeholder="按进程名或命令行筛选" />
      </label>
      <button :disabled="busy">查询前 20 项</button>
    </form>
    <form v-if="tab === '日志'" class="panel pad log-query" @submit.prevent="run()">
      <label>
        日志绝对路径
        <input class="mono" v-model="logPath" required placeholder="/var/log/app.log" />
      </label>
      <label>
        正则表达式
        <input class="mono" v-model="pattern" placeholder="留空查看最后 100 行" />
      </label>
      <button class="primary" :disabled="busy || !logPath">
        <Search />
        {{ pattern ? '检索日志' : '读取尾部' }}
      </button>
    </form>
    <div v-if="tab === '文件传输'" class="panel pad stack transfer">
      <div class="row">
        <Folder />
        <h3>远端文件</h3>
      </div>
      <div class="remote-path">
        <label>
          远端文件绝对路径
          <input
            v-model="path"
            class="mono"
            placeholder="/tmp/test.sh"
            @input="overwrite = false"
            :disabled="busy"
          />
        </label>
        <button :disabled="busy || !path.startsWith('/')" @click="run('download')">
          <Download />
          下载文件
        </button>
      </div>
      <small>
        上传上限 100 MB，下载上限
        {{ canStreamDownload ? '100 MB' : '10 MB（内存暂存，更大文件请用 CLI）' }}。传输后核对大小及 SHA-256。
      </small>
      <template v-if="canUpload">
        <div class="row upload-title">
          <Upload />
          <h3>上传到此路径</h3>
        </div>
        <label>
          本地文件
          <input type="file" :disabled="busy" @change="pick" />
        </label>
        <div class="between">
          <label class="check">
            <input type="checkbox" v-model="overwrite" :disabled="busy" />
            允许覆盖已有文件（权限将变为 0600）
          </label>
          <button
            class="primary"
            :disabled="busy || !file || !path.startsWith('/')"
            @click="confirm = '上传文件'"
          >
            <Upload />
            上传文件
          </button>
        </div>
      </template>
    </div>
    <form v-if="tab === '运行命令'" class="panel pad stack command" @submit.prevent="confirm = '运行命令'">
      <div class="command-options">
        <label>
          工作目录
          <input v-model="workdir" class="mono" placeholder="默认目录" :disabled="busy" />
        </label>
        <label>
          超时（秒）
          <input type="number" min="1" max="120" v-model.number="seconds" required :disabled="busy" />
        </label>
      </div>
      <label>
        非交互命令
        <textarea
          v-model="command"
          :disabled="busy"
          rows="4"
          required
          placeholder="输入要运行的命令"
          spellcheck="false"
        ></textarea>
      </label>
      <div class="between">
        <small>
          {{
            selected.mode === 'restricted'
              ? '当前主机仅允许受限命令。'
              : '每次独立运行，不保留工作目录和环境。'
          }}请勿输入密钥。
        </small>
        <button class="primary" :disabled="busy || !command.trim()">
          <Play />
          检查并运行
        </button>
      </div>
    </form>
    <p v-if="error" role="alert" class="error tool-error">{{ error }}</p>
    <Diagnostics v-if="output && diagnostics" :tab="tab" :output="output" />
    <section v-else-if="!diagnostics && (output || tab !== '文件传输')" class="output">
      <header class="between">
        <span class="row">
          <SquareTerminal />
          {{ tab === '文件传输' ? '传输回执' : '远程输出 · 仅作为数据查看' }}
        </span>
        <div class="row">
          <span v-if="output?.status" :class="output.warning ? 'result-warn' : 'result-ok'">
            {{ output.status }}
          </span>
          <span>{{ collected }}</span>
          <button v-if="output?.raw" :aria-pressed="showRaw" @click="showRaw = !showRaw">
            {{ showRaw ? '返回正文' : '原始响应' }}
          </button>
        </div>
      </header>
      <pre v-if="output" class="terminal" dir="ltr">{{
        showRaw ? output.raw : output.text || '（无输出）'
      }}</pre>
      <p v-else>
        {{
          busy
            ? '正在等待远端返回…'
            : tab === '日志'
              ? '填写日志路径后读取或检索。'
              : '运行后将在此显示输出和退出码。'
        }}
      </p>
    </section>
    <Modal v-if="confirm" :title="confirm" @close="confirm = ''">
      <div class="row">
        <Monitor />
        {{ access.channel }} /
        <b>{{ selected.target_id }}</b>
        <span class="tag" :class="selected.mode">{{ modes[selected.mode] }}</span>
      </div>
      <template v-if="confirm === '运行命令'">
        <small>目录 {{ workdir || '默认' }} · 超时 {{ seconds }} 秒</small>
        <pre class="terminal">{{ command }}</pre>
      </template>
      <template v-else>
        <pre>{{ file?.name }} → {{ path }}</pre>
        <p class="warning">{{ overwrite ? '允许覆盖，已有文件将被替换。' : '已有同名文件时拒绝上传。' }}</p>
      </template>
      <div class="dialog-actions">
        <button @click="confirm = ''">取消</button>
        <button class="primary" @click="run(confirm === '上传文件' ? 'upload' : undefined)">
          确认{{ confirm }}
        </button>
      </div>
    </Modal>
  </template>
</template>
<style>
.access-meta .row {
  justify-content: flex-end;
  font-weight: 500;
}
.access-meta svg {
  color: var(--brand);
}
.access-meta small svg {
  width: 14px;
  height: 14px;
  color: var(--muted);
}
.content > .warning {
  margin-bottom: 18px;
}
.host-heading .name {
  min-width: 0;
}
.host-heading .actions {
  flex: none;
  color: var(--muted);
  font-size: 13px;
  gap: 14px;
}
.host-heading .actions small {
  margin: 0;
}
.host-heading .quiet {
  padding-inline: 0 14px;
  margin-right: 5px;
  border-radius: 0;
  border-right: 1px solid var(--line-dark);
}
.host-heading .tile {
  width: 45px;
  height: 45px;
  background: #e9effc;
  color: #3d5ea2;
}
.host-heading .tile svg {
  width: 24px;
  height: 24px;
}
.host-heading h1 {
  font-size: 23px;
}
.host-heading .row {
  gap: 12px;
}
.tabs {
  border-bottom: 1px solid var(--line-dark);
  gap: 16px;
}
.tools {
  margin: 21px 0 22px;
}
.tabs button {
  padding: 12px 11px;
  border-radius: 0;
  border: 0;
  border-bottom: 2px solid transparent;
  margin-bottom: -1px;
  font-size: 14px;
}
.tabs button[aria-pressed='true'],
.tabs button[aria-pressed='true']:hover:not(:disabled) {
  border-bottom-color: var(--brand);
  color: var(--brand);
  font-weight: 600;
}
.tabs button:hover:not(:disabled) {
  background: #eaf0fe;
  color: var(--brand);
}
.tabs button:not([aria-pressed='true']):hover:not(:disabled) {
  border-bottom-color: transparent;
}
.proc-filter {
  margin-bottom: 16px;
}
.log-query,
.remote-path,
.command-options {
  display: grid;
  grid-template-columns: 1.3fr 1fr auto;
  align-items: end;
  gap: 16px;
}
.log-query button,
.remote-path button {
  min-height: 39px;
}
.command-options {
  grid-template-columns: 1fr 156px;
}
.command textarea {
  line-height: 1.55;
  min-height: 116px;
  padding: 12px 14px;
  color: #162952;
  background: #f9fbff;
}
.command button,
.transfer button {
  flex: none;
}
.command small,
.transfer small {
  margin-top: 0;
}
.remote-path {
  grid-template-columns: 1fr auto;
}
.transfer .row svg {
  color: var(--brand);
}
.upload-title {
  border-top: 1px solid var(--line);
  padding-top: 22px;
  margin-top: 6px;
}
input[type='file']:not([type='checkbox']) {
  border-style: dashed;
  height: auto;
  cursor: pointer;
  background: #f9fbff;
}
input[type='file']::file-selector-button {
  padding: 6px 14px;
  border: 1px solid var(--line-dark);
  border-radius: 6px;
  color: var(--brand);
  background: white;
  margin-right: 12px;
  cursor: pointer;
}
.tool-error {
  margin-top: 16px;
}
.output {
  margin-top: 20px;
  background: #111b30;
  color: #e2ecff;
  border-radius: 11px;
  overflow: hidden;
}
.output header {
  padding: 12px 18px;
  background: #202e49;
  font-size: 13px;
  color: #dfe9ff;
}
.output header .row {
  gap: 14px;
}
.output header button {
  min-height: 26px;
  background: #303e59;
  color: white;
  font-size: 12px;
  padding: 3px 9px;
  border-color: #4d5b73;
}
.result-ok {
  color: #7aebc4;
}
.result-warn {
  color: #ffcb82;
}
.output .terminal {
  padding: 17px 20px;
  min-height: 120px;
}
.output p {
  padding: 24px;
  color: #a7b5d3;
  min-height: 120px;
  font-size: 13px;
}
</style>
