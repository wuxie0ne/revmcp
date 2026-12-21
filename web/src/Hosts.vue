<script setup lang="ts">
import { computed, ref } from 'vue'
import { ArrowRight, Monitor, Search, Server } from '@lucide/vue'
import { type Target, type AdminTarget, date, modes, uptime } from './api'
import PageSlice from './PageSlice.vue'

const props = defineProps<{
  targets: (Target | AdminTarget)[]
  accessible?: Set<string>
  expired?: Set<AdminTarget>
}>()
defineEmits<{
  open: [t: Target]
  enter: [channel: string, target: AdminTarget]
  shutdown: [t: AdminTarget]
}>()
const query = ref('')
const mode = ref('')
const expiredOnly = ref(false)
const matching = computed(() => {
  const term = query.value.trim().toLowerCase()
  return props.targets.filter((t) => {
    if (mode.value && mode.value !== t.mode) return false
    if (expiredOnly.value && !('channel' in t && props.expired?.has(t))) return false
    return [t.target_id, t.hostname, t.arch, t.version, 'channel' in t ? t.channel : ''].some((v) =>
      v.toLowerCase().includes(term),
    )
  })
})
function reset() {
  query.value = mode.value = ''
  expiredOnly.value = false
}
</script>
<template>
  <section class="panel">
    <div v-if="targets.length" class="toolbar">
      <div class="filters" role="group" aria-label="连接状态">
        <button v-if="expired" :aria-pressed="!expiredOnly" @click="expiredOnly = false">
          <Server />
          全部主机
          <span class="count">{{ targets.length }}</span>
        </button>
        <button v-if="expired" :aria-pressed="expiredOnly" @click="expiredOnly = true">
          注册已过期
          <span class="count" :class="{ attention: expired.size }">{{ expired.size }}</span>
        </button>
        <b class="row" v-else>
          <Server />
          已连接 {{ targets.length }} 台主机
        </b>
      </div>
      <label class="search input-icon">
        <Search />
        <input
          v-model="query"
          type="search"
          aria-label="搜索主机"
          :placeholder="accessible ? '搜索主机、渠道或版本' : '搜索主机、架构或版本'"
        />
      </label>
      <select v-model="mode" aria-label="筛选运行模式">
        <option value="">全部模式</option>
        <option v-for="(label, key) in modes" :key="key" :value="key">{{ label }}</option>
      </select>
    </div>
    <PageSlice
      v-if="matching.length"
      :key="[expiredOnly, mode, query].join(':')"
      :items="matching"
      v-slot="{ rows }"
    >
      <table aria-label="在线主机" class="inventory host-list">
        <thead>
          <tr>
            <th>目标 ID / 主机名</th>
            <th>{{ accessible ? '所属渠道' : '运行环境' }}</th>
            <th>运行模式</th>
            <th>Agent 版本 / 协议</th>
            <th>{{ accessible ? '上线时间 / 注册到期' : '在线时长' }}</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="t in rows" :key="('channel' in t ? t.channel : '') + '/' + t.target_id">
            <td>
              <div class="name">
                <span class="tile host-tile"><Monitor /></span>
                <div>
                  <b>{{ t.target_id }}</b>
                  <small>{{ t.hostname }}</small>
                </div>
              </div>
            </td>
            <td v-if="'channel' in t">{{ t.channel }}</td>
            <td v-else>{{ t.in_container ? '容器' : 'Linux 主机' }}</td>
            <td>
              <span class="tag" :class="t.mode">{{ modes[t.mode] }}</span>
              <small>文件传输{{ t.file_transfer ? '可用' : '不可用' }}</small>
            </td>
            <td>
              <span class="mono">{{ t.version }}</span>
              <small>{{ t.arch }} · RPC {{ t.protocol }}</small>
            </td>
            <template v-if="'channel' in t">
              <td>
                {{ date(t.connected_at) }}
                <small :class="{ warn: expired?.has(t) }">
                  {{ expired?.has(t) ? '已过期 · ' : '' }}{{ date(t.enrollment_expires_at) }}
                </small>
              </td>
              <td>
                <div class="actions">
                  <button
                    class="link"
                    :disabled="!accessible?.has(t.channel)"
                    :title="
                      accessible?.has(t.channel)
                        ? '切换到该渠道并查看系统信息'
                        : '需要有效的 MCP 凭证和 read 权限'
                    "
                    @click="$emit('enter', t.channel, t)"
                  >
                    打开主机
                    <ArrowRight />
                  </button>
                  <button class="danger" @click="$emit('shutdown', t)">下线</button>
                </div>
              </td>
            </template>
            <template v-else>
              <td>{{ uptime(t.online_seconds) }}</td>
              <td>
                <div class="actions">
                  <button class="link" @click="$emit('open', t)">
                    打开主机
                    <ArrowRight />
                  </button>
                </div>
              </td>
            </template>
          </tr>
        </tbody>
      </table>
    </PageSlice>
    <div v-else-if="targets.length" class="empty">
      <Search />
      <h3>没有匹配的主机</h3>
      <button class="link" @click="reset">清除筛选</button>
    </div>
    <div v-else class="empty">
      <Server />
      <h2>暂无在线主机</h2>
      <p>
        {{
          accessible
            ? '从渠道管理进入接入向导，启动 Agent 后刷新列表。'
            : '在授权的目标机上启动 Agent 后刷新列表。'
        }}
      </p>
    </div>
  </section>
</template>
