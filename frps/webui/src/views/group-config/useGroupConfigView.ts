import { computed, nextTick, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import type { FormInstance } from 'element-plus'
import {
  authApi,
  certificateUsagesApi,
  certificateAssetsApi,
  proxyGroupsApi as groupConfigApi,
  tunnelsApi,
  localIPsApi,
  type CertificateUsage,
  type CertificateAsset,
  type ProxyGroup,
  type Tunnel,
  type TunnelPayload,
  type LocalIP
} from '@/api'
import { useMobile } from '@/composables/useMobile'
import {
  buildTunnelPayload,
  createTunnelForm,
  createTunnelFormRules,
  formatLocalAddr,
  formatRemotePort,
  getCAAssetOptions,
  getCertificateName,
  getServerCertificateOptions,
  handleTunnelProtocolChange,
  handleTunnelRemoteTypeChange,
  supportsTunnelTLS,
  validateTLSFields,
  validateTunnelPortFields,
  type TunnelFormModel
} from './tunnel-form'

export function useGroupConfigView() {
  const router = useRouter()
  const { isMobile } = useMobile()

  // Auth state
  const checking = ref(true)
  const initialized = ref(false)
  const authenticated = ref(false)

  // Data
  const groups = ref<ProxyGroup[]>([])
  const tunnels = ref<Tunnel[]>([])
  const localIPs = ref<LocalIP[]>([])
  const certificateUsages = ref<CertificateUsage[]>([])
  const certificateAssets = ref<CertificateAsset[]>([])
  const localIPsLoading = ref(false)
  const certificateAssetsLoading = ref(false)
  const selectedGroupId = ref<number | null>(null)
  const loading = ref(false)
  const error = ref('')

  // Group dialog
  const groupDialogVisible = ref(false)
  const groupDialogMode = ref<'create' | 'edit'>('create')
  const groupFormRef = ref()
  const groupSubmitting = ref(false)
  const editingGroupId = ref<number | null>(null)
  const editingGroupStatus = ref<string>('')
  const editingGroupStatusReason = ref<string>('')
  const editingGroupEffectiveIP = ref<string>('')
  const groupForm = ref<{
    name: string
    effective_ip: string
    enabled: boolean
  }>({
    name: '',
    effective_ip: '',
    enabled: true
  })
  const groupFormRules = {
    name: [{ required: true, message: '请输入分组名称', trigger: 'blur' }],
    effective_ip: [{ required: true, message: '请选择生效 IP', trigger: 'change' }]
  }

  // New login key display
  const newKeyVisible = ref(false)
  const newKeyValue = ref('')

  // Tunnel drawer
  const tunnelDrawerVisible = ref(false)
  const tunnelDrawerMode = ref<'create' | 'edit'>('create')
  const tunnelFormRef = ref<FormInstance>()
  const tunnelSubmitting = ref(false)
  const tunnelForm = ref<TunnelFormModel>(createTunnelForm())
  const tunnelFormRules = createTunnelFormRules(tunnelForm)

  // Editing tunnel ID (for edit mode)
  const editingTunnelId = ref<number | null>(null)
  const editingTunnelGroupId = ref<number | null>(null)

  // Computed
  const selectedGroup = computed(() =>
    groups.value.find(g => g.id === selectedGroupId.value)
  )

  const filteredTunnels = computed(() =>
    selectedGroupId.value
      ? tunnels.value.filter(t => t.group_id === selectedGroupId.value)
      : []
  )

  const frpcTLSUsage = computed(() =>
    certificateUsages.value.find(item => item.usage_type === 'frpc_tls') || null
  )

  const tunnelFormSupportsTLS = computed(() => supportsTunnelTLS(tunnelForm.value))

  const backendTLSWarning = computed(() => {
    if (!selectedGroup.value) return null
    if (!tunnelFormSupportsTLS.value) return null
    if (frpcTLSUsage.value?.status === 'enabled' || frpcTLSUsage.value?.status === 'warning') return null
    if (tunnelForm.value.backend_tls_mode === 'off') return null
    if (!tunnelForm.value.backend_tls_client_cert_asset_id && tunnelForm.value.backend_tls_ca_asset_ids.length === 0) return null
    return '当前控制端口未启用 TLS，backend TLS 证书或 CA 会通过明文控制连接下发给 frpc，建议在证书资产中启用 frpc_tls。'
  })

  // Lifecycle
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

    initialized.value = true

    if (!authResult.data.authenticated) {
      router.replace({ name: 'Login' })
      return
    }

    authenticated.value = true
    await loadData()
  })

  async function loadData() {
    loading.value = true
    localIPsLoading.value = true
    certificateAssetsLoading.value = true
    error.value = ''

    try {
      const [groupsResult, tunnelsResult, ipsResult, certificateUsagesResult, certificateAssetsResult] = await Promise.all([
        groupConfigApi.list(),
        tunnelsApi.list(),
        localIPsApi.list(),
        certificateUsagesApi.list(),
        certificateAssetsApi.list()
      ])

      if (groupsResult.error) {
        error.value = groupsResult.error
        return
      }

      if (tunnelsResult.error) {
        error.value = tunnelsResult.error
        return
      }

      if (ipsResult.error) {
        error.value = ipsResult.error
        return
      }

      groups.value = groupsResult.data?.items || []
      tunnels.value = tunnelsResult.data?.items || []
      localIPs.value = ipsResult.data?.items || []

      const warnings: string[] = []
      if (certificateUsagesResult.error) {
        certificateUsages.value = []
        warnings.push('入口证书状态加载失败，frpc TLS 提示暂不可用')
      } else {
        certificateUsages.value = certificateUsagesResult.data?.items || []
      }

      if (certificateAssetsResult.error) {
        certificateAssets.value = []
        warnings.push('证书资产加载失败，隧道 TLS 证书选择暂不可用')
      } else {
        certificateAssets.value = certificateAssetsResult.data?.items || []
      }

      if (!groups.value.some(group => group.id === selectedGroupId.value)) {
        selectedGroupId.value = groups.value[0]?.id ?? null
      }

      if (warnings.length > 0) {
        ElMessage.warning(warnings.join('；'))
      }
    } catch {
      error.value = '加载数据失败'
    } finally {
      loading.value = false
      localIPsLoading.value = false
      certificateAssetsLoading.value = false
    }
  }

  function effectiveIPOptions(): { value: string; label: string; disabled: boolean }[] {
    const availableSet = new Set(localIPs.value.map(ip => ip.addr))
    const currentIP = editingGroupEffectiveIP.value
    const options: { value: string; label: string; disabled: boolean }[] = []

    // If editing and current effective_ip is not in available list, show it as invalid option
    if (groupDialogMode.value === 'edit' && currentIP && !availableSet.has(currentIP)) {
      options.push({ value: currentIP, label: `${currentIP}（已失效）`, disabled: false })
    }

    for (const ip of localIPs.value) {
      const familyTag = ip.family === 'any'
        ? 'IPv4 + IPv6'
        : ip.family === 'ipv6' ? 'IPv6' : 'IPv4'
      options.push({ value: ip.addr, label: `${ip.addr} (${familyTag})`, disabled: false })
    }

    return options
  }

  function serverCertificateOptions(): CertificateAsset[] {
    return getServerCertificateOptions(certificateAssets.value)
  }

  function caAssetOptions(): CertificateAsset[] {
    return getCAAssetOptions(certificateAssets.value)
  }

  function certificateName(asset: CertificateAsset): string {
    return getCertificateName(asset)
  }

  function handleProtocolChange() {
    handleTunnelProtocolChange(tunnelForm, tunnelFormRef)
  }

  function handleRemoteTypeChange() {
    handleTunnelRemoteTypeChange(tunnelForm, tunnelFormRef)
  }

  function validatePortFields() {
    validateTunnelPortFields(tunnelForm, tunnelFormRef)
  }

  function validateTLS() {
    validateTLSFields(tunnelFormRef)
  }

  // Group selection
  function handleGroupRowClick(row: ProxyGroup) {
    selectedGroupId.value = row.id
  }

  function getGroupRowClass({ row }: { row: ProxyGroup }): string {
    return row.id === selectedGroupId.value
      ? 'selectable-row selected-row'
      : 'selectable-row'
  }

  // --- Group CRUD ---

  function openCreateGroupDialog() {
    groupDialogMode.value = 'create'
    editingGroupId.value = null
    editingGroupStatus.value = ''
    editingGroupStatusReason.value = ''
    editingGroupEffectiveIP.value = ''
    const defaultIP = localIPs.value.find(ip => ip.addr === '0.0.0.0')?.addr || localIPs.value[0]?.addr || ''
    groupForm.value = {
      name: '',
      effective_ip: defaultIP,
      enabled: true
    }
    groupDialogVisible.value = true
    nextTick(() => groupFormRef.value?.clearValidate())
  }

  function openEditGroupDialog(group: ProxyGroup) {
    groupDialogMode.value = 'edit'
    editingGroupId.value = group.id
    editingGroupStatus.value = group.status
    editingGroupStatusReason.value = group.status_reason || ''
    editingGroupEffectiveIP.value = group.effective_ip
    groupForm.value = {
      name: group.name,
      effective_ip: group.effective_ip,
      enabled: group.enabled
    }
    groupDialogVisible.value = true
    nextTick(() => groupFormRef.value?.clearValidate())
  }

  async function submitGroupForm() {
    const valid = await groupFormRef.value?.validate().catch(() => false)
    if (!valid) return

    groupSubmitting.value = true

    try {
      if (groupDialogMode.value === 'create') {
        const result = await groupConfigApi.create({
          name: groupForm.value.name,
          effective_ip: groupForm.value.effective_ip,
          enabled: groupForm.value.enabled
        })
        if (result.error) {
          ElMessage.error(result.error)
          return
        }
        ElMessage.success('分组创建成功')
        if (result.data?.key) {
          newKeyValue.value = result.data.key
          newKeyVisible.value = true
        }
      } else {
        if (!editingGroupId.value) return
        const result = await groupConfigApi.update(editingGroupId.value, {
          name: groupForm.value.name,
          effective_ip: groupForm.value.effective_ip,
          enabled: groupForm.value.enabled
        })
        if (result.error) {
          ElMessage.error(result.error)
          return
        }
        ElMessage.success('分组更新成功')
      }

      groupDialogVisible.value = false
      await loadData()
    } finally {
      groupSubmitting.value = false
    }
  }

  async function handleDeleteGroup(group: ProxyGroup) {
    const tunnelCount = tunnels.value.filter(t => t.group_id === group.id).length
    const message = tunnelCount > 0
      ? `确定删除分组"${group.name}"吗？该分组下有 ${tunnelCount} 条隧道将一并删除，此操作不可恢复。`
      : `确定删除分组"${group.name}"吗？此操作不可恢复。`

    try {
      await ElMessageBox.confirm(message, '删除分组', {
        confirmButtonText: '删除',
        cancelButtonText: '取消',
        type: 'warning',
        confirmButtonClass: 'el-button--danger'
      })
    } catch {
      return
    }

    const result = await groupConfigApi.delete(group.id)
    if (result.error) {
      ElMessage.error(result.error)
      return
    }

    if (selectedGroupId.value === group.id) {
      selectedGroupId.value = null
    }
    ElMessage.success('分组已删除')
    await loadData()
  }

  // --- Tunnel CRUD ---

  function openCreateTunnelDrawer() {
    if (!selectedGroupId.value) return
    tunnelDrawerMode.value = 'create'
    editingTunnelId.value = null
    editingTunnelGroupId.value = selectedGroupId.value
    tunnelForm.value = createTunnelForm()
    tunnelDrawerVisible.value = true
    nextTick(() => tunnelFormRef.value?.clearValidate())
  }

  function openEditTunnelDrawer(tunnel: Tunnel) {
    tunnelDrawerMode.value = 'edit'
    editingTunnelId.value = tunnel.id
    editingTunnelGroupId.value = tunnel.group_id
    tunnelForm.value = {
      name: tunnel.name,
      protocol: tunnel.protocol,
      remote_type: tunnel.remote_type,
      remote_start: tunnel.remote_start,
      remote_end: tunnel.remote_end,
      local_host: tunnel.local_host,
      local_start: tunnel.local_start,
      local_end: tunnel.local_end,
      // Listen TLS
      listen_tls_mode: tunnel.listen_tls_mode,
      listen_tls_load_system_ca: tunnel.listen_tls_load_system_ca,
      listen_tls_server_cert_asset_id: tunnel.listen_tls_server_cert_asset_id ?? null,
      listen_tls_client_ca_asset_ids: tunnel.listen_tls_client_ca_asset_ids ?? [],
      // Backend TLS
      backend_tls_mode: tunnel.backend_tls_mode,
      backend_tls_server_name: tunnel.backend_tls_server_name ?? '',
      backend_tls_load_system_ca: tunnel.backend_tls_load_system_ca,
      backend_tls_insecure_skip_verify: tunnel.backend_tls_insecure_skip_verify,
      backend_tls_client_cert_asset_id: tunnel.backend_tls_client_cert_asset_id ?? null,
      backend_tls_ca_asset_ids: tunnel.backend_tls_ca_asset_ids ?? [],
      // Common
      enabled: tunnel.enabled
    }
    tunnelDrawerVisible.value = true
    nextTick(() => tunnelFormRef.value?.clearValidate())
  }

  function buildPayload(groupId: number): TunnelPayload {
    return buildTunnelPayload(tunnelForm, groupId)
  }

  async function submitTunnelForm() {
    const valid = await tunnelFormRef.value?.validate().catch(() => false)
    if (!valid) return

    tunnelSubmitting.value = true

    try {
      if (tunnelDrawerMode.value === 'create') {
        if (!selectedGroupId.value) return
        const result = await tunnelsApi.create(buildPayload(selectedGroupId.value))
        if (result.error) {
          ElMessage.error(result.error)
          return
        }
        if (result.data?.warnings && result.data.warnings.length > 0) {
          ElMessage.warning(result.data.warnings.join('；'))
        } else {
          ElMessage.success('隧道创建成功')
        }
      } else {
        if (!editingTunnelId.value || !editingTunnelGroupId.value) return
        const result = await tunnelsApi.update(
          editingTunnelId.value,
          buildPayload(editingTunnelGroupId.value)
        )
        if (result.error) {
          ElMessage.error(result.error)
          return
        }
        if (result.data?.warnings && result.data.warnings.length > 0) {
          ElMessage.warning(result.data.warnings.join('；'))
        } else {
          ElMessage.success('隧道更新成功')
        }
      }

      tunnelDrawerVisible.value = false
      await loadData()
    } finally {
      tunnelSubmitting.value = false
    }
  }

  async function handleDeleteTunnel(tunnel: Tunnel) {
    try {
      await ElMessageBox.confirm(
        `确定删除隧道"${tunnel.name}"吗？此操作不可恢复。`,
        '删除隧道',
        {
          confirmButtonText: '删除',
          cancelButtonText: '取消',
          type: 'warning',
          confirmButtonClass: 'el-button--danger'
        }
      )
    } catch {
      return
    }

    const result = await tunnelsApi.delete(tunnel.id)
    if (result.error) {
      ElMessage.error(result.error)
      return
    }

    ElMessage.success('隧道已删除')
    await loadData()
  }

  async function handleRotateKey(group: ProxyGroup) {
    try {
      await ElMessageBox.confirm(
        `确定重置分组"${group.name}"的登录 Key 吗？重置后旧 -key 将立即失效。`,
        '重置登录 Key',
        {
          confirmButtonText: '重置',
          cancelButtonText: '取消',
          type: 'warning'
        }
      )
    } catch {
      return
    }

    const result = await groupConfigApi.rotateKey(group.id)
    if (result.error) {
      ElMessage.error(result.error)
      return
    }

    ElMessage.success('登录 Key 已重置')
    if (result.data?.key) {
      newKeyValue.value = result.data.key
      newKeyVisible.value = true
    }
    await loadData()
  }

  function copyKey(value: string) {
    if (!value) {
      ElMessage.error('Key 为空')
      return
    }
    navigator.clipboard.writeText(value).then(() => {
      ElMessage.success('Key 已复制')
    }).catch(() => {
      ElMessage.error('Key 复制失败')
    })
  }

  function handleMobileRotateKey(...args: unknown[]) {
    const group = args[0] as ProxyGroup | undefined
    if (group) {
      return handleRotateKey(group)
    }
  }

  function handleMobileEditGroup(...args: unknown[]) {
    const group = args[0] as ProxyGroup | undefined
    if (group) {
      openEditGroupDialog(group)
    }
  }

  function handleMobileDeleteGroup(...args: unknown[]) {
    const group = args[0] as ProxyGroup | undefined
    if (group) {
      return handleDeleteGroup(group)
    }
  }

  function handleMobileEditTunnel(...args: unknown[]) {
    const tunnel = args[0] as Tunnel | undefined
    if (tunnel) {
      openEditTunnelDrawer(tunnel)
    }
  }

  function handleMobileDeleteTunnel(...args: unknown[]) {
    const tunnel = args[0] as Tunnel | undefined
    if (tunnel) {
      return handleDeleteTunnel(tunnel)
    }
  }

  return {
    // state
    checking,
    initialized,
    authenticated,
    groups,
    selectedGroupId,
    selectedGroup,
    filteredTunnels,
    loading,
    error,
    isMobile,
    localIPsLoading,
    certificateAssetsLoading,
    // group dialog
    groupDialogVisible,
    groupDialogMode,
    groupFormRef,
    groupSubmitting,
    groupForm,
    groupFormRules,
    editingGroupStatus,
    editingGroupStatusReason,
    // key dialog
    newKeyVisible,
    newKeyValue,
    // tunnel drawer
    tunnelDrawerVisible,
    tunnelDrawerMode,
    tunnelFormRef,
    tunnelSubmitting,
    tunnelForm,
    tunnelFormRules,
    tunnelFormSupportsTLS,
    backendTLSWarning,
    // helpers used by template / mobile view
    loadData,
    effectiveIPOptions,
    getGroupRowClass,
    handleGroupRowClick,
    formatRemotePort,
    formatLocalAddr,
    supportsTunnelTLS,
    getServerCertificateOptions: serverCertificateOptions,
    getCAAssetOptions: caAssetOptions,
    getCertificateName: certificateName,
    handleTunnelProtocolChange: handleProtocolChange,
    handleTunnelRemoteTypeChange: handleRemoteTypeChange,
    validateTunnelPortFields: validatePortFields,
    validateTLSFields: validateTLS,
    // CRUD
    openCreateGroupDialog,
    openEditGroupDialog,
    submitGroupForm,
    handleDeleteGroup,
    handleRotateKey,
    openCreateTunnelDrawer,
    openEditTunnelDrawer,
    submitTunnelForm,
    handleDeleteTunnel,
    copyKey,
    // mobile adapters
    handleMobileRotateKey,
    handleMobileEditGroup,
    handleMobileDeleteGroup,
    handleMobileEditTunnel,
    handleMobileDeleteTunnel
  }
}
