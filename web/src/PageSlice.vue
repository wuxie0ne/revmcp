<script setup lang="ts" generic="T">
import { computed, ref, watch } from 'vue'
import { ChevronLeft, ChevronRight } from '@lucide/vue'

const props = defineProps<{ items: T[] }>()
const size = 25
const root = ref<HTMLElement>()
const page = ref(1)
const pages = computed(() => Math.ceil(props.items.length / size))
const start = computed(() => (page.value - 1) * size)
const rows = computed(() => props.items.slice(start.value, start.value + size))
watch(pages, (total) => {
  if (page.value > total) page.value = total
})
function move(to: number) {
  page.value = to
  root.value?.scrollIntoView({ block: 'start' })
}
</script>
<template>
  <div ref="root" class="page-slice">
    <slot :rows="rows" />
    <div v-if="pages > 1" class="between pager">
      <span aria-live="polite">{{ start + 1 }}–{{ start + rows.length }} 条，共 {{ items.length }} 条</span>
      <div class="actions">
        <button :disabled="page === 1" @click="move(page - 1)">
          <ChevronLeft />
          上一页
        </button>
        {{ page }} / {{ pages }}
        <button :disabled="page === pages" @click="move(page + 1)">
          下一页
          <ChevronRight />
        </button>
      </div>
    </div>
  </div>
</template>
<style scoped>
.page-slice {
  scroll-margin-top: 72px;
}
.pager {
  padding: 14px 20px;
  border-top: 1px solid var(--line);
  font-size: 13px;
  color: var(--muted);
  font-variant-numeric: tabular-nums;
}
.actions {
  gap: 16px;
}
</style>
