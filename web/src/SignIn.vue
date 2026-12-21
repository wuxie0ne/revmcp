<script setup lang="ts">
import { ref } from 'vue'
import {
  ArrowRight,
  CircleAlert,
  KeyRound,
  LoaderCircle,
  LockKeyhole,
  Server,
  ShieldCheck,
  UserRound,
} from '@lucide/vue'
import type { Role } from './api'

const props = defineProps<{ role: Role; error: string; busy: boolean }>()
const emit = defineEmits<{ login: [token: string, mode: Role]; clear: [] }>()
const mode = ref(props.role)
const token = ref('')
const host = location.host
const insecure = !window.isSecureContext
const loginAllowed = ref(!insecure)
const checking = ref(insecure)

async function checkHTTP() {
  try {
    const response = await fetch('/console/api/settings', {
      mode: 'same-origin',
      credentials: 'omit',
      redirect: 'error',
      cache: 'no-store',
      signal: AbortSignal.timeout(5000),
    })
    if (response.ok && location.protocol === 'http:') {
      loginAllowed.value = (await response.json()).allow_insecure_http === true
    }
  } catch {
    // Missing or invalid configuration must never authorize plaintext login.
    loginAllowed.value = false
  } finally {
    checking.value = false
  }
}
if (insecure) void checkHTTP()

function chooseRole(role: Role) {
  if (role === mode.value) return
  mode.value = role
  token.value = ''
  emit('clear')
}
function login() {
  if (!loginAllowed.value || props.busy || !token.value.trim()) return
  emit('login', token.value.trim(), mode.value)
  token.value = ''
}
</script>
<template>
  <main class="entry">
    <section class="welcome">
      <div class="brand">
        <img src="./mark.svg" alt="" />
        revmcp
      </div>
      <div class="intro">
        <h1>远程操作台</h1>
        <p>管理渠道与凭证，连接并诊断授权的 Linux 主机。</p>
      </div>
      <img class="network" src="./network.svg" alt="" />
    </section>
    <form class="login" @submit.prevent="login">
      <h2>登录 Hub</h2>
      <div class="endpoint">
        <Server />
        {{ host }}
      </div>
      <div class="roles" role="group" aria-label="登录身份">
        <button type="button" :disabled="busy" :aria-pressed="mode === 'admin'" @click="chooseRole('admin')">
          <ShieldCheck />
          管理员
        </button>
        <button
          type="button"
          :disabled="busy"
          :aria-pressed="mode === 'channel'"
          @click="chooseRole('channel')"
        >
          <UserRound />
          渠道用户
        </button>
      </div>
      <label for="token">{{ mode === 'admin' ? '管理员令牌' : 'MCP Bearer' }}</label>
      <div class="input-icon">
        <KeyRound />
        <input
          id="token"
          type="password"
          autocomplete="off"
          v-model="token"
          required
          :placeholder="mode === 'admin' ? '粘贴管理员令牌原值' : '粘贴渠道的 MCP Bearer'"
          :disabled="busy || !loginAllowed"
        />
      </div>
      <p class="description">
        {{
          mode === 'admin' ? '管理渠道、签发凭证或查看在线主机。' : '使用含 read 权限的凭证访问渠道内的主机。'
        }}
      </p>
      <p v-if="checking" role="status">正在检查管理台访问设置…</p>
      <p v-else-if="!loginAllowed" role="alert" class="error">请通过 HTTPS 或本机回环地址访问管理台</p>
      <p v-else-if="insecure" class="warning">
        <CircleAlert />
        当前使用 HTTP，凭证明文传输。仅在可信网络中登录。
      </p>
      <p v-if="error" role="alert" class="error">{{ error }}</p>
      <button class="primary" :disabled="busy || !loginAllowed || !token.trim()">
        <template v-if="busy">
          <LoaderCircle class="spin" />
          正在验证…
        </template>
        <template v-else>
          登录
          <ArrowRight />
        </template>
      </button>
      <small>
        <LockKeyhole />
        凭证仅保存在本页内存中，刷新后需重新登录。
      </small>
    </form>
  </main>
</template>
<style>
.entry {
  min-height: 100vh;
  display: grid;
  grid-template-columns: 48% 52%;
  background: white;
}
.welcome {
  position: relative;
  min-height: 660px;
  overflow: hidden;
  isolation: isolate;
  background:
    radial-gradient(ellipse 92% 67% at 56% 68%, #193785 0%, transparent 86%),
    linear-gradient(138deg, #08132c, #0c1e47 56%, #0b1941);
  color: white;
}
.welcome::before {
  content: '';
  position: absolute;
  inset: 0;
  background: radial-gradient(#92b6ff30 0.8px, transparent 1px) center/22px 22px;
  mask-image: linear-gradient(155deg, transparent 4%, #0009, transparent 80%);
  z-index: -1;
}
.welcome .brand {
  position: absolute;
  top: 6%;
  left: 10%;
  font-size: 27px;
  gap: 11px;
}
.welcome .brand img {
  width: 36px;
  height: 36px;
  filter: brightness(1.65);
}
.intro {
  position: absolute;
  top: 23%;
  left: 10%;
  right: 7%;
}
.intro h1 {
  font-size: clamp(36px, 3.1vw, 52px);
  letter-spacing: 0.02em;
  font-weight: 600;
}
.intro p {
  margin-top: 13px;
  color: #b0c4eb;
  font-size: clamp(15px, 1.16vw, 19px);
}
.network {
  position: absolute;
  top: 65%;
  left: 50%;
  width: min(107%, 89vh);
  transform: translate(-50%, -50%);
  z-index: -1;
}
.login {
  width: min(74%, 400px);
  align-self: center;
  justify-self: center;
  display: flex;
  flex-direction: column;
  min-width: 0;
  padding: 52px 0;
}
.login h2 {
  font-size: 30px;
  letter-spacing: -0.7px;
}
.endpoint {
  display: flex;
  align-items: center;
  gap: 7px;
  color: var(--muted);
  margin-top: 10px;
  font: 14px/1.6 var(--mono);
  overflow-wrap: anywhere;
}
.roles {
  margin: 32px 0 26px;
  display: flex;
  padding: 4px;
  gap: 4px;
  background: #f0f3f9;
  border-radius: 10px;
}
.roles button {
  flex: 1;
  min-height: 40px;
  border: 1px solid transparent;
  background: transparent;
  color: #56637b;
  box-shadow: none;
  font-size: 14px;
}
.roles button:hover:not(:disabled) {
  border-color: transparent;
}
.roles button[aria-pressed='true'] {
  font-weight: 600;
  color: var(--brand);
  background: white;
  border-color: #e6eaf2;
  box-shadow: 0 1px 4px #23357015;
}
.roles svg,
.login .input-icon svg {
  width: 18px;
  height: 18px;
}
.login label {
  font-size: 14px;
  color: var(--ink);
  font-weight: 600;
}
.login .input-icon {
  margin: 9px 0;
}
.login input[type='password'] {
  height: 46px;
  padding-left: 42px;
}
.login .warning,
.login .error,
.login [role='status'] {
  margin-top: 18px;
  font-size: 13px;
}
.login .warning {
  align-items: flex-start;
}
.login .warning svg {
  margin-top: 2px;
}
.login .primary {
  height: 46px;
  margin-top: 26px;
  font-size: 15px;
  font-weight: 600;
  gap: 10px;
}
.login .primary:disabled {
  opacity: 0.7;
}
.login small {
  margin-top: 21px;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  font-size: 12px;
}
.login small svg {
  width: 14px;
  height: 14px;
}
</style>
