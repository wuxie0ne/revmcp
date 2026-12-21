<script setup lang="ts">
import { onUnmounted, ref, shallowRef } from 'vue'
import { KeyRound, LogOut, Network, RefreshCw, Server, ShieldCheck, UserRound, X } from '@lucide/vue'
import {
  Client,
  Unauthorized,
  type Role,
  type Overview,
  type Access,
  type Target,
  type AdminTarget,
} from './api'
import SignIn from './SignIn.vue'
import Admin from './Admin.vue'
import Workspace from './Workspace.vue'

type Session = { role: 'admin'; hub: Overview } | { role: 'channel'; hub: Access; targets: Target[] }

const session = shallowRef<Session>()
const client = shallowRef<Client>()
const role = ref<Role>('admin')
const busy = ref(false)
const error = ref('')
const page = ref<'channels' | 'hosts'>('channels')
const initialTarget = shallowRef<AdminTarget>()
const updated = ref('')
const now = ref(Date.now())
const host = location.host
const insecure = !window.isSecureContext
let lastActivity = Date.now()
const idleMs = 30 * 60 * 1000

function navigate(destination: typeof page.value) {
  page.value = destination
  error.value = ''
}
function activity() {
  lastActivity = Date.now()
}
function logout(message = '') {
  client.value?.close()
  client.value = undefined
  session.value = undefined
  initialTarget.value = undefined
  busy.value = false
  error.value = message
}
function checkExpiry() {
  if (!session.value) return
  now.value = Date.now()
  if (now.value - lastActivity >= idleMs) logout('已空闲 30 分钟，请重新登录')
  else if (session.value.role === 'channel' && Date.parse(session.value.hub.expires_at) <= now.value)
    logout('渠道凭证已到期')
}
const interval = setInterval(checkExpiry, 5000)
const leave = () => logout()
window.addEventListener('pagehide', leave)
document.addEventListener('visibilitychange', checkExpiry)
onUnmounted(() => {
  clearInterval(interval)
  window.removeEventListener('pagehide', leave)
  document.removeEventListener('visibilitychange', checkExpiry)
  logout()
})

function fail(e: unknown) {
  const message = e instanceof Error ? e.message : '操作失败'
  if (e instanceof Unauthorized || !session.value) logout(message)
  else error.value = message
}
async function refresh() {
  const c = client.value
  if (!c || busy.value) return
  busy.value = true
  error.value = ''
  try {
    let next: Session
    if (role.value === 'admin') {
      next = { role: 'admin', hub: await c.request<Overview>('/console/api/overview') }
    } else {
      const hub = await c.request<Access>('/console/api/access')
      if (!hub.scopes.includes('read')) throw new Error('浏览主机需要 read 权限，请使用含 read 的渠道凭证')
      const list = await c.tool<{ targets: Target[] }>(null, 'list_targets', {})
      next = { role: 'channel', hub, targets: list.structuredContent.targets }
    }
    if (client.value !== c) return
    session.value = next
    now.value = Date.now()
    updated.value = new Date(now.value).toLocaleTimeString('zh-CN', { hour12: false })
    activity()
  } catch (e) {
    if (client.value === c) fail(e)
  } finally {
    if (client.value === c) busy.value = false
  }
}

function login(token: string, mode: Role, target?: AdminTarget) {
  logout()
  role.value = mode
  initialTarget.value = target
  page.value = mode === 'admin' ? 'channels' : 'hosts'
  client.value = new Client(token)
  void refresh()
}
</script>
<template>
  <SignIn v-if="!session" :busy="busy" :error="error" :role="role" @clear="error = ''" @login="login" />
  <div v-else-if="client" class="shell" @pointerdown="activity" @keydown="activity">
    <header class="topbar">
      <div class="frame">
        <div class="brand">
          <img src="./mark.svg" alt="" />
          revmcp
        </div>
        <nav v-if="session.role === 'admin'" aria-label="管理导航">
          <button :aria-current="page === 'channels' ? 'page' : undefined" @click="navigate('channels')">
            <KeyRound />
            渠道与凭证
          </button>
          <button :aria-current="page === 'hosts' ? 'page' : undefined" @click="navigate('hosts')">
            <Server />
            在线主机
            <span class="count">{{ session.hub.targets.length }}</span>
          </button>
        </nav>
        <div v-else class="channel-name">
          <Network />
          渠道
          <b>{{ session.hub.channel }}</b>
        </div>
        <div class="top-actions">
          <button
            class="quiet"
            aria-label="刷新"
            :title="'上次刷新 ' + updated"
            :disabled="busy"
            @click="refresh"
          >
            <RefreshCw :class="{ spin: busy }" />
            {{ busy ? '刷新中' : '刷新' }}
          </button>
          <div class="identity">
            <template v-if="session.role === 'admin'">
              <ShieldCheck />
              管理员
            </template>
            <template v-else>
              <UserRound />
              渠道用户
            </template>
          </div>
          <button class="quiet" @click="logout()">
            <LogOut />
            退出
          </button>
        </div>
      </div>
    </header>
    <main class="frame content">
      <div v-if="error" role="alert" class="error between">
        {{ error }}
        <button class="quiet icon" aria-label="关闭错误" @click="error = ''"><X /></button>
      </div>
      <Admin
        v-if="session.role === 'admin'"
        :key="page"
        :page="page"
        :data="session.hub"
        :client="client"
        :now="now"
        @error="fail"
        @refresh="refresh"
        @enter="(token, target) => login(token, 'channel', target)"
      />
      <Workspace
        v-else
        :targets="session.targets"
        :access="session.hub"
        :client="client"
        :initial-target="initialTarget"
        @error="fail"
        @refresh="refresh"
      />
    </main>
    <footer class="frame hub-info">
      <span>
        <Network />
        {{ host }}
        <b v-if="insecure" class="warn">HTTP 明文</b>
      </span>
      <span>Hub {{ session.hub.version }}</span>
      <span>
        RPC {{ session.hub.protocol.min }}
        <template v-if="session.hub.protocol.min !== session.hub.protocol.max">
          –{{ session.hub.protocol.max }}
        </template>
      </span>
      <span>列表更新于 {{ updated }}</span>
    </footer>
  </div>
</template>
