import { ref, watch } from 'vue'
import type { Ref } from 'vue'

/**
 * Auto-scrolls a container to bottom when content changes.
 * Stops auto-scrolling when user manually scrolls up.
 */
export function useAutoScroll(triggerRef: Ref<unknown>) {
  const containerRef = ref<HTMLElement | null>(null)
  const isAutoScrollEnabled = ref(true)

  function resumeAutoScroll() {
    isAutoScrollEnabled.value = true
  }

  function followLatest() {
    const el = containerRef.value
    if (el) el.scrollTop = el.scrollHeight
  }

  function scrollToBottom() {
    resumeAutoScroll()
    followLatest()
  }

  function onScroll() {
    const el = containerRef.value
    if (!el) return
    const threshold = 80
    const distFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight
    isAutoScrollEnabled.value = distFromBottom <= threshold
  }

  watch(
    triggerRef,
    () => {
      if (isAutoScrollEnabled.value) followLatest()
    },
    { deep: true, flush: 'post' }
  )

  return { containerRef, onScroll, scrollToBottom, resumeAutoScroll, isAutoScrollEnabled }
}
