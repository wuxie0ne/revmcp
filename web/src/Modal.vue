<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref } from 'vue'
import { X } from '@lucide/vue'
defineProps<{ title: string; busy?: boolean; compact?: boolean }>()
const emit = defineEmits<{ close: [] }>()
const dialog = ref<HTMLDialogElement>()
onMounted(() => dialog.value?.showModal())
onBeforeUnmount(() => dialog.value?.close())
</script>
<template>
  <dialog ref="dialog" :aria-label="title" :class="{ compact }" @cancel.prevent="!busy && emit('close')">
    <header class="between">
      <h2>{{ title }}</h2>
      <button class="quiet icon" aria-label="关闭" :disabled="busy" @click="emit('close')"><X /></button>
    </header>
    <div class="modal-body stack">
      <slot />
    </div>
  </dialog>
</template>
<style>
body:has(dialog[open]) {
  overflow: hidden;
}
dialog {
  width: 640px;
  max-height: 90vh;
  padding: 0;
  border: none;
  border-radius: 16px;
  background: white;
  color: var(--ink);
  box-shadow:
    0 28px 88px #0c194641,
    0 3px 12px #0c194615;
  overflow-wrap: anywhere;
}
dialog.compact {
  width: 480px;
}
dialog::backdrop {
  background: #0c183275;
  backdrop-filter: blur(3px);
}
dialog header {
  background: white;
  position: sticky;
  top: 0;
  z-index: 2;
  border-bottom: 1px solid var(--line);
  padding: 16px 20px 16px 26px;
}
dialog header .lucide {
  height: 20px;
  width: 20px;
}
.modal-body {
  padding: 22px 26px 24px;
}
.modal-body > .error {
  position: sticky;
  bottom: 12px;
  box-shadow: 0 3px 10px #b2222312;
}
.modal-body .sub {
  margin-top: 0;
}
.dialog-actions {
  display: flex;
  gap: 10px;
  justify-content: flex-end;
  border-top: 1px solid var(--line);
  margin: 4px -26px -24px;
  padding: 17px 26px;
}
.dialog-actions .danger {
  margin-right: auto;
  padding-inline: 4px;
}
fieldset {
  border: 1px solid var(--line-dark);
  border-radius: 8px;
  padding: 12px 16px 15px;
}
fieldset .actions {
  justify-content: space-between;
}
.check {
  cursor: pointer;
  color: var(--text);
  font-weight: 400;
  gap: 7px;
}
.detail-meta {
  display: flex;
  align-items: center;
  gap: 13px;
  color: var(--muted);
  font-size: 13px;
}
.detail-meta code {
  color: var(--ink);
  margin-left: 5px;
}
.credential {
  padding: 17px 18px;
  border: 1px solid var(--line);
  border-radius: 10px;
}
.credential button {
  min-height: 33px;
  padding: 5px 11px;
}
</style>
