import { ref } from 'vue'
export function useCopy() {
  const status = ref('')
  async function copy(value: string, what: string) {
    try {
      if (navigator.clipboard) {
        await navigator.clipboard.writeText(value)
      } else {
        // A modal dialog makes everything outside it inert, including inputs.
        const dialog = document.querySelector('dialog[open]')
        if (!dialog) throw new Error('窗口已关闭')
        const focused = document.activeElement
        const field = document.createElement('textarea')
        field.readOnly = true
        field.value = value
        field.className = 'copy-buffer'
        dialog.append(field)
        try {
          field.select()
          if (!document.execCommand('copy')) throw new Error('无法复制')
        } finally {
          field.remove()
          if (focused instanceof HTMLElement) focused.focus({ preventScroll: true })
        }
      }
      status.value = what + '已复制'
    } catch {
      status.value = '浏览器不支持自动复制，请手动复制。复制凭证时请先点击「显示」。'
    }
  }
  return { copy, status }
}
