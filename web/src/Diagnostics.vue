<script setup lang="ts">
import { computed, ref } from 'vue'
import { Cpu, MemoryStick, Timer, HardDrive, Search, FileCode2 } from '@lucide/vue'
import { uptime } from './api'
import type { Output } from './output'

const props = defineProps<{ tab: string; output: Output }>()
const query = ref('')

// The Hub encodes typed diagnostic results inside the remote output boundary.
// If the response changes shape, keep it available as untrusted plain text.
const data = computed(() => {
  if (!props.output.raw) return
  try {
    const value = JSON.parse(props.output.text)
    if (!value || typeof value !== 'object') return
    if (
      props.tab === '系统信息' &&
      typeof value.cpu_cores === 'number' &&
      Array.isArray(value.load_avg) &&
      validRows(value.mounts)
    )
      return value
    if (props.tab === '进程' && validRows(value.processes)) return value
    if (props.tab === '监听端口' && validRows(value.listening)) return value
  } catch {
    // The raw response below remains accessible.
  }
})
function validRows(rows: unknown) {
  return rows === null || (Array.isArray(rows) && rows.every((r) => r && typeof r === 'object'))
}
interface Socket {
  proto: string
  local_addr: string
  local_port: number
  state: string
}
const sockets = computed<Socket[]>(() => {
  const term = query.value.trim().toLowerCase()
  return (data.value?.listening ?? []).filter((s: Socket) =>
    [s.proto, s.local_addr, s.local_port, s.state].join(' ').toLowerCase().includes(term),
  )
})
function bytes(n: number) {
  if (!Number.isFinite(n) || n < 0) return '未知'
  const index = n === 0 ? 0 : Math.min(4, Math.floor(Math.log(n) / Math.log(1024)))
  return (n / 1024 ** index).toFixed(index ? 1 : 0) + ' ' + ['B', 'KiB', 'MiB', 'GiB', 'TiB'][index]
}
const percent = (free: number, total: number) => Math.round((100 * free) / total)
</script>
<template>
  <section v-if="data" class="stack diagnosis" aria-label="远程诊断数据">
    <template v-if="tab === '系统信息'">
      <div class="facts">
        <article class="panel">
          <div class="row">
            <Cpu />
            CPU 核心
          </div>
          <strong>{{ data.cpu_cores }}</strong>
          <small>平均负载（1 / 5 / 15 分钟） {{ data.load_avg.join(' / ') }}</small>
        </article>
        <article class="panel">
          <div class="row">
            <MemoryStick />
            可用内存
          </div>
          <strong>{{ data.mem_total_bytes ? bytes(data.mem_avail_bytes) : '未知' }}</strong>
          <small>总量 {{ bytes(data.mem_total_bytes) }}</small>
          <div class="ring" v-if="data.mem_total_bytes">
            <svg viewBox="0 0 80 80" aria-hidden="true">
              <circle cx="40" cy="40" r="34" />
              <circle
                cx="40"
                cy="40"
                r="34"
                pathLength="100"
                :stroke-dasharray="percent(data.mem_avail_bytes, data.mem_total_bytes) + ' 100'"
              />
            </svg>
            {{ percent(data.mem_avail_bytes, data.mem_total_bytes) }}%
          </div>
        </article>
        <article class="panel">
          <div class="row">
            <Timer />
            运行时间
          </div>
          <strong>{{ data.uptime_seconds > 0 ? uptime(data.uptime_seconds) : '未知' }}</strong>
          <small>{{ data.in_container ? '容器' : 'Linux' }} · {{ data.arch }} · {{ data.kernel }}</small>
        </article>
      </div>
      <small v-if="data.in_container">容器内的 /proc 可能反映宿主机资源，未计入容器配额。</small>
      <section class="panel">
        <h3 class="toolbar">
          <HardDrive />
          挂载点
          <span class="count">{{ data.mounts?.length || 0 }}</span>
        </h3>
        <div v-if="data.mounts?.length" class="table-wrap">
          <table aria-label="挂载点" class="storage">
            <thead>
              <tr>
                <th>路径</th>
                <th>文件系统</th>
                <th>可用空间</th>
                <th>总容量</th>
                <th>可用比例</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(m, i) in data.mounts.slice(0, 100)" :key="i">
                <td class="mono">{{ m.mount_point }}</td>
                <td>{{ m.fs_type }}</td>
                <td>{{ bytes(m.free_bytes) }}</td>
                <td>{{ bytes(m.total_bytes) }}</td>
                <td>
                  <div v-if="m.total_bytes" class="ratio">
                    <meter :value="m.free_bytes" :max="m.total_bytes" aria-label="可用空间" />
                    {{ percent(m.free_bytes, m.total_bytes) }}%
                  </div>
                  <span v-else>未知</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <p class="no-rows" v-else>未采集到挂载点</p>
        <p class="no-rows" v-if="data.mounts?.length > 100">显示前 100 个挂载点，完整列表见原始响应。</p>
      </section>
    </template>
    <section v-else-if="tab === '进程'" class="panel">
      <div class="toolbar between">
        <h3>匹配 {{ data.total }} 个进程</h3>
        <small>
          按常驻内存降序排列{{ data.truncated ? '，仅显示前 ' + data.processes.length + ' 项' : '' }}
        </small>
      </div>
      <div v-if="data.processes?.length" class="table-wrap">
        <table class="processes" aria-label="进程">
          <thead>
            <tr>
              <th>PID</th>
              <th>进程名</th>
              <th>父进程 PID</th>
              <th>UID</th>
              <th>状态</th>
              <th>常驻内存</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in data.processes" :key="p.pid">
              <td class="mono">{{ p.pid }}</td>
              <td class="mono">{{ p.name }}</td>
              <td>{{ p.ppid }}</td>
              <td>{{ p.uid }}</td>
              <td>{{ p.state }}</td>
              <td>{{ bytes(p.rss_bytes) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-else class="no-rows">没有匹配的进程</p>
    </section>
    <section class="panel" v-else>
      <div class="toolbar">
        <h3>监听端口与 UDP 套接字 · {{ sockets.length }}</h3>
        <label class="search input-icon">
          <Search />
          <input
            type="search"
            aria-label="筛选监听端口"
            placeholder="按协议、地址、端口或状态筛选"
            v-model="query"
          />
        </label>
      </div>
      <div v-if="sockets.length" class="table-wrap">
        <table aria-label="监听端口">
          <thead>
            <tr>
              <th>协议</th>
              <th>本地地址</th>
              <th>端口</th>
              <th>状态</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="(s, i) in sockets.slice(0, 100)" :key="i">
              <td>{{ s.proto }}</td>
              <td class="mono">{{ s.local_addr }}</td>
              <td class="mono">{{ s.local_port }}</td>
              <td>{{ s.state }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p class="no-rows" v-else>没有匹配的端口</p>
      <p class="no-rows" v-if="sockets.length > 100">显示前 100 项，可缩小筛选范围或查看原始响应。</p>
    </section>
    <details>
      <summary>
        <FileCode2 />
        查看原始响应 · 远程输出仅作为数据查看
      </summary>
      <pre class="terminal" dir="ltr">{{ output.raw ?? output.text }}</pre>
    </details>
  </section>
  <pre v-else class="terminal" dir="ltr">{{ output.raw ?? output.text }}</pre>
</template>
<style>
.facts {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 18px;
}
.facts article {
  padding: 19px 22px;
  position: relative;
}
.facts .row {
  font-size: 13px;
  color: var(--text);
  font-weight: 500;
  gap: 9px;
}
.facts .lucide {
  width: 18px;
  height: 18px;
  color: var(--brand);
}
.facts article:nth-child(2) .lucide {
  color: #0e9676;
}
.facts article:nth-child(3) .lucide {
  color: #8450d7;
}
.facts strong {
  display: block;
  margin: 10px 0 6px;
  font-size: 24px;
  letter-spacing: -0.4px;
}
.ring {
  position: absolute;
  right: 7%;
  top: 50%;
  transform: translateY(-50%);
  display: grid;
  place-items: center;
  color: var(--green);
  font-size: 15px;
  font-weight: 600;
  width: 74px;
  height: 74px;
}
.ring svg {
  position: absolute;
  inset: 0;
  transform: rotate(-90deg);
  fill: none;
  stroke: #e4f4ef;
  stroke-width: 6;
}
.ring circle + circle {
  stroke: #14ab83;
  stroke-linecap: round;
}
.table-wrap {
  overflow: auto;
  max-height: 52vh;
}
.table-wrap th {
  position: sticky;
  top: 0;
}
.diagnosis .toolbar {
  padding: 16px 22px;
  margin: 0;
}
.diagnosis .toolbar small {
  margin: 0;
}
.diagnosis h3 {
  font-size: 15px;
}
.diagnosis .toolbar svg {
  color: var(--muted);
}
.no-rows {
  padding: 16px 24px;
  color: var(--muted);
  border-top: 1px solid var(--line);
}
.storage th:first-child {
  width: 30%;
}
.storage th:last-child {
  width: 25%;
}
.processes th:nth-child(2) {
  width: 32%;
}
.ratio {
  display: grid;
  align-items: center;
  grid-template-columns: 1fr 44px;
  gap: 12px;
  text-align: right;
  font-size: 12px;
}
.ratio meter {
  width: 100%;
  height: 12px;
  appearance: none;
  background: none;
  border: 0;
}
.ratio meter::-webkit-meter-bar {
  background: #e9eef8;
  border: none;
}
.ratio meter::-webkit-meter-optimum-value {
  background: #5478f4;
  border-radius: 4px;
}
.ratio meter::-moz-meter-bar {
  background: #5478f4;
  border-radius: 4px;
}
.diagnosis summary {
  color: var(--muted);
}
.diagnosis summary:hover {
  color: var(--brand);
}
</style>
