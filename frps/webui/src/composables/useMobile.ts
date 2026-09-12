import { ref, onMounted, onUnmounted } from 'vue'

const MOBILE_BREAKPOINT = 992

/**
 * Composable for detecting mobile viewport.
 * Uses 992px as the breakpoint so the desktop two-pane layout only renders
 * when the Element Plus `md` grid breakpoint is available.
 */
export function useMobile() {
  const isMobile = ref(false)

  const checkMobile = () => {
    const viewportWidth = window.visualViewport?.width ?? window.innerWidth
    isMobile.value = viewportWidth < MOBILE_BREAKPOINT
  }

  onMounted(() => {
    checkMobile()
    window.addEventListener('resize', checkMobile)
    window.visualViewport?.addEventListener('resize', checkMobile)
  })

  onUnmounted(() => {
    window.removeEventListener('resize', checkMobile)
    window.visualViewport?.removeEventListener('resize', checkMobile)
  })

  return { isMobile }
}
