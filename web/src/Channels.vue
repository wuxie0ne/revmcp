<script setup lang="ts">
import { computed, ref } from 'vue'
import { ArrowRight, KeyRound, Layers, Search, Server, Settings2, ShieldAlert } from '@lucide/vue'
import { type Channel, canEnter, credentialState, date, modes } from './api'
import PageSlice from './PageSlice.vue'

const props = defineProps<{ channels: Channel[]; now: number }>()
defineEmits<{ manage: [channel: Channel]; enter: [name: string] }>()
const query = ref('')
const filter = ref<'all' | 'online' | 'invalid'>('all')
const mode = ref('')
const rows = computed(() =>
  props.channels.map((c) => ({
    c,
    online: c.connected_targets?.length ?? 0,
    registration: credentialState(c.agent_active, c.agent_expires_at, props.now),
    mcp: credentialState(c.mcp_active, c.mcp_expires_at, props.now),
  })),
)
const groups = computed(() => ({
  all: rows.value,
  online: rows.value.filter((r) => r.online),
  invalid: rows.value.filter((r) => r.registration !== '有效' || r.mcp !== '有效'),
}))
const filters = [
  { key: 'all', title: '全部渠道', icon: Layers },
  { key: 'online', title: '有主机在线', icon: Server },
  { key: 'invalid', title: '凭证失效', icon: ShieldAlert },
] as const
const matching = computed(() => {
  const term = query.value.trim().toLowerCase()
  return groups.value[filter.value].filter(
    ({ c }) =>
      (!mode.value || mode.value === c.access) &&
      [c.channel, c.target_rule, ...(c.connected_targets ?? [])].some((v) => v.toLowerCase().includes(term)),
  )
})
function reset() {
  query.value = mode.value = ''
  filter.value = 'all'
}
</script>
<template>
  <section v-if="!channels.length" class="panel empty">
    <KeyRound />
    <h2>创建第一个渠道</h2>
    <p>在「新建渠道」中设置目标规则和权限，签发 Agent 注册凭证和 MCP Bearer。</p>
  </section>
  <section v-else class="panel">
    <div class="toolbar">
      <div class="filters" role="group" aria-label="渠道状态">
        <button v-for="f in filters" :key="f.key" :aria-pressed="filter === f.key" @click="filter = f.key">
          <component :is="f.icon" />
          {{ f.title }}
          <span class="count" :class="{ attention: f.key === 'invalid' && groups.invalid.length }">
            {{ groups[f.key].length }}
          </span>
        </button>
      </div>
      <label class="search input-icon">
        <Search />
        <input
          aria-label="搜索渠道"
          type="search"
          v-model="query"
          placeholder="搜索渠道、目标规则或主机 ID"
        />
      </label>
      <select aria-label="筛选最高模式" v-model="mode">
        <option value="">全部模式</option>
        <option v-for="(label, key) in modes" :key="key" :value="key">{{ label }}</option>
      </select>
    </div>
    <PageSlice
      v-if="matching.length"
      :key="[filter, mode, query].join(':')"
      :items="matching"
      v-slot="{ rows }"
    >
      <table aria-label="渠道与凭证" class="inventory channel-list">
        <thead>
          <tr>
            <th>渠道 / 目标规则</th>
            <th>在线主机</th>
            <th>最高模式 / MCP 权限</th>
            <th>Agent 注册凭证</th>
            <th>MCP 凭证</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="{ c, online, registration, mcp } in rows" :key="c.channel">
            <td>
              <div class="name">
                <span class="tile"><KeyRound /></span>
                <div>
                  <b>{{ c.channel }}</b>
                  <small class="mono">{{ c.target_rule }}</small>
                </div>
              </div>
            </td>
            <td>
              <span class="state" :class="{ live: online }">{{ online }} 台</span>
            </td>
            <td>
              <span class="tag" :class="c.access">{{ modes[c.access] }}</span>
              <small class="scopes">{{ c.mcp_scopes.join(' · ') }}</small>
            </td>
            <td
              v-for="[kind, label, until] in [
                ['agent', registration, c.agent_expires_at],
                ['mcp', mcp, c.mcp_expires_at],
              ] as const"
              :key="kind"
            >
              <span class="state" :class="{ live: label === '有效', invalid: label !== '有效' }">
                {{ label }}
              </span>
              <small v-if="label !== '已吊销'">{{ date(until) }}</small>
              <small v-else>需要轮换</small>
            </td>
            <td>
              <div class="actions">
                <button v-if="canEnter(c, now)" class="link" @click="$emit('enter', c.channel)">
                  进入渠道
                  <ArrowRight />
                </button>
                <button @click="$emit('manage', c)">
                  <Settings2 />
                  管理
                </button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </PageSlice>
    <div v-else class="empty">
      <Search />
      <h3>没有匹配的渠道</h3>
      <button class="link" @click="reset">清除筛选</button>
    </div>
  </section>
</template>
