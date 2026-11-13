import { onMounted, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  authApi,
  diagnosticsApi,
  type DiagnosticsCapture,
  type DiagnosticsConnection,
  type DiagnosticsGroup,
  type DiagnosticsGroupConnections,
  type DiagnosticsSystem
} from '@/api'

export type DiagnosticsTab = 'system' | 'groups' | 'connections' | 'captures'

export function useDiagnosticsView() {
  const router = useRouter()

  const checking = ref(true)
  const authenticated = ref(false)
  const error = ref('')

  const activeTab = ref<DiagnosticsTab>('system')

  const system = ref<DiagnosticsSystem | null>(null)
  const systemLoading = ref(false)

  const groups = ref<DiagnosticsGroup[]>([])
  const groupsLoading = ref(false)

  const selectedGroupId = ref<number | null>(null)
  const groupConnections = ref<DiagnosticsGroupConnections | null>(null)
  const connectionsLoading = ref(false)

  const captures = ref<DiagnosticsCapture[]>([])
  const capturesLoading = ref(false)

  const nowMs = ref(Date.now())
  const refreshing = ref(false)

  let systemTimer: number | undefined
  let groupsTimer: number | undefined
  let connectionsTimer: number | undefined
  let capturesTimer: number | undefined
  let clockTimer: number | undefined

  const onlineGroups = ref<DiagnosticsGroup[]>([])

  function syncOnlineGroups() {
    onlineGroups.value = groups.value.filter(group => group.online)
  }

  async function loadSystem(background = false) {
    if (!background) {
      systemLoading.value = true
    }
    const result = await diagnosticsApi.system()
    if (!background) {
      systemLoading.value = false
    }
    if (result.error) {
      if (!background) {
        ElMessage.error(result.error)
      }
      return
    }
    system.value = result.data ?? null
  }

  async function loadGroups(background = false) {
    if (!background) {
      groupsLoading.value = true
    }
    const result = await diagnosticsApi.groups()
    if (!background) {
      groupsLoading.value = false
    }
    if (result.error) {
      if (!background) {
        ElMessage.error(result.error)
      }
      return
    }
    groups.value = result.data?.items ?? []
    syncOnlineGroups()

    if (!selectedGroupId.value || !onlineGroups.value.some(group => group.group_id === selectedGroupId.value)) {
      selectedGroupId.value = onlineGroups.value[0]?.group_id ?? null
    }
  }

  async function loadConnections(background = false) {
    const groupId = selectedGroupId.value
    if (!groupId) {
      groupConnections.value = null
      return
    }
    if (!background) {
      connectionsLoading.value = true
    }
    const result = await diagnosticsApi.groupConnections(groupId)
    if (!background) {
      connectionsLoading.value = false
    }
    if (result.error) {
      if (!background) {
        ElMessage.error(result.error)
      }
      return
    }
    if (selectedGroupId.value !== groupId) {
      return
    }
    groupConnections.value = result.data ?? null
  }

  async function loadCaptures(background = false) {
    if (!background) {
      capturesLoading.value = true
    }
    const result = await diagnosticsApi.captures()
    if (!background) {
      capturesLoading.value = false
    }
    if (result.error) {
      if (!background) {
        ElMessage.error(result.error)
      }
      return
    }
    captures.value = result.data?.items ?? []
  }

  function clearTimers() {
    if (systemTimer !== undefined) {
      window.clearInterval(systemTimer)
      systemTimer = undefined
    }
    if (groupsTimer !== undefined) {
      window.clearInterval(groupsTimer)
      groupsTimer = undefined
    }
    if (connectionsTimer !== undefined) {
      window.clearInterval(connectionsTimer)
      connectionsTimer = undefined
    }
    if (capturesTimer !== undefined) {
      window.clearInterval(capturesTimer)
      capturesTimer = undefined
    }
  }

  function restartTimers() {
    clearTimers()
    if (!authenticated.value) {
      return
    }

    if (activeTab.value === 'system') {
      systemTimer = window.setInterval(() => void loadSystem(true), 1000)
      return
    }

    if (activeTab.value === 'groups') {
      groupsTimer = window.setInterval(() => void loadGroups(true), 2000)
      return
    }

    if (activeTab.value === 'connections') {
      if (selectedGroupId.value) {
        connectionsTimer = window.setInterval(() => void loadConnections(true), 2000)
      }
      return
    }

    capturesTimer = window.setInterval(() => void loadCaptures(true), 2000)
  }

  async function refreshActive() {
    refreshing.value = true
    try {
      if (activeTab.value === 'system') {
        await loadSystem()
      } else if (activeTab.value === 'groups') {
        await loadGroups()
      } else if (activeTab.value === 'connections') {
        await loadConnections()
      } else {
        await loadCaptures()
      }
    } finally {
      refreshing.value = false
    }
  }

  async function handleCloseConnection(connection: DiagnosticsConnection) {
    try {
      await ElMessageBox.confirm(
        `确定断开连接"${connection.client_addr}"吗？`,
        '断开连接',
        { type: 'warning' }
      )
    } catch {
      return
    }

    const result = await diagnosticsApi.closeConnection(connection.key)
    if (result.error) {
      ElMessage.error(result.error)
      return
    }

    ElMessage.success('连接已断开')
    await loadConnections(true)
  }

  async function handleStartCapture(connection: DiagnosticsConnection) {
    const result = await diagnosticsApi.startCapture(connection.key)
    if (result.error) {
      ElMessage.error(result.error)
      return
    }

    ElMessage.success('抓包已开始，可在“抓包”标签查看')
    await loadCaptures(true)
  }

  async function handleStopCapture(record: DiagnosticsCapture) {
    const result = await diagnosticsApi.stopCapture(record.id)
    if (result.error) {
      ElMessage.error(result.error)
      return
    }

    ElMessage.success('抓包已停止')
    await loadCaptures(true)
  }

  async function handleDeleteCapture(record: DiagnosticsCapture) {
    try {
      await ElMessageBox.confirm(
        `确定删除抓包记录"${record.file_name}"吗？`,
        '删除抓包',
        { type: 'warning' }
      )
    } catch {
      return
    }

    const result = await diagnosticsApi.deleteCapture(record.id)
    if (result.error) {
      ElMessage.error(result.error)
      return
    }

    ElMessage.success('抓包已删除')
    await loadCaptures(true)
  }

  async function handleDownloadCapture(record: DiagnosticsCapture) {
    const result = await diagnosticsApi.downloadCapture(record.id)
    if (result.error) {
      ElMessage.error(result.error)
    }
  }

  watch(activeTab, (tab) => {
    if (tab === 'groups' && groups.value.length === 0) {
      void loadGroups()
    }
    if (tab === 'connections') {
      if (groups.value.length === 0) {
        void loadGroups()
      }
      if (selectedGroupId.value) {
        void loadConnections()
      }
    }
    if (tab === 'captures') {
      if (groups.value.length === 0) {
        void loadGroups()
      }
      void loadCaptures()
    }
    restartTimers()
  })

  watch(selectedGroupId, () => {
    if (activeTab.value === 'connections') {
      void loadConnections()
    }
    restartTimers()
  })

  onMounted(async () => {
    const authResult = await authApi.state()
    checking.value = false

    if (!authResult.data) {
      error.value = '无法检查认证状态'
      return
    }
    if (!authResult.data.initialized) {
      router.replace({ name: 'Init' })
      return
    }
    if (!authResult.data.authenticated) {
      router.replace({ name: 'Login' })
      return
    }

    authenticated.value = true
    clockTimer = window.setInterval(() => {
      nowMs.value = Date.now()
    }, 1000)
    await loadSystem()
    restartTimers()
  })

  onUnmounted(() => {
    clearTimers()
    if (clockTimer !== undefined) {
      window.clearInterval(clockTimer)
      clockTimer = undefined
    }
  })

  return {
    checking,
    authenticated,
    error,
    activeTab,
    system,
    systemLoading,
    groups,
    groupsLoading,
    onlineGroups,
    selectedGroupId,
    groupConnections,
    connectionsLoading,
    captures,
    capturesLoading,
    nowMs,
    refreshing,
    refreshActive,
    handleCloseConnection,
    handleStartCapture,
    handleStopCapture,
    handleDeleteCapture,
    handleDownloadCapture
  }
}
