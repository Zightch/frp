import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { authApi } from '@/api'

export function useAuthGuard() {
  const router = useRouter()

  const checking = ref(true)
  const authenticated = ref(false)
  const error = ref('')

  async function ensureAuthenticated(): Promise<boolean> {
    const authResult = await authApi.state()
    checking.value = false

    if (!authResult.data) {
      error.value = '无法检查认证状态'
      return false
    }

    if (!authResult.data.initialized) {
      router.replace({ name: 'Init' })
      return false
    }

    if (!authResult.data.authenticated) {
      router.replace({ name: 'Login' })
      return false
    }

    authenticated.value = true
    return true
  }

  return {
    checking,
    authenticated,
    error,
    ensureAuthenticated
  }
}
