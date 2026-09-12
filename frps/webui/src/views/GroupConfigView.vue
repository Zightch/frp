<script setup lang="ts">
import { ref, computed, onMounted, nextTick } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import type { FormInstance, FormRules } from 'element-plus'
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
  type TunnelTLSMode,
  type LocalIP
} from '@/api'
import { useMobile } from '@/composables/useMobile'
import GroupConfigMobile from './group-config/GroupConfigMobile.vue'

defineOptions({
  name: 'GroupConfigView'
})

type TunnelFormModel = {
  name: string
  protocol: 'tcp' | 'udp'
  remote_type: 'single' | 'range'
  remote_start: number | null
  remote_end: number | null
  local_host: string
  local_start: number | null
  local_end: number | null
  // Listen TLS
  listen_tls_mode: TunnelTLSMode
  listen_tls_load_system_ca: boolean
  listen_tls_server_cert_asset_id: number | null
  listen_tls_client_ca_asset_ids: number[]
  // Backend TLS
  backend_tls_mode: TunnelTLSMode
  backend_tls_server_name: string
  backend_tls_load_system_ca: boolean
  backend_tls_insecure_skip_verify: boolean
  backend_tls_client_cert_asset_id: number | null
  backend_tls_ca_asset_ids: number[]
  // Common
  enabled: boolean
}

type ControlTransportSecurity = 'plain' | 'tls_required'

const PORT_MIN = 1
const PORT_MAX = 65535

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
  control_transport_security: ControlTransportSecurity
}>({
  name: '',
  effective_ip: '',
  enabled: true,
  control_transport_security: 'plain'
})
const groupFormRules = {
  name: [{ required: true, message: '请输入分组名称', trigger: 'blur' }],
  effective_ip: [{ required: true, message: '请选择生效 IP', trigger: 'change' }],
  control_transport_security: [{ required: true, message: '请选择 frpc TLS 状态', trigger: 'change' }]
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
const tunnelFormRules: FormRules<TunnelFormModel> = {
  name: [{ asyncValidator: createRequiredTextValidator('隧道名称'), trigger: 'blur' }],
  protocol: [{ required: true, message: '请选择协议', trigger: 'change' }],
  remote_type: [{ required: true, message: '请选择远端类型', trigger: 'change' }],
  remote_start: [{ asyncValidator: createPortStartValidator('remote_start'), trigger: ['blur', 'change'] }],
  remote_end: [{ asyncValidator: createPortEndValidator('remote_end'), trigger: ['blur', 'change'] }],
  local_host: [{ asyncValidator: createRequiredTextValidator('本地地址'), trigger: 'blur' }],
  local_start: [{ asyncValidator: createPortStartValidator('local_start'), trigger: ['blur', 'change'] }],
  local_end: [{ asyncValidator: createPortEndValidator('local_end'), trigger: ['blur', 'change'] }],
  enabled: [{ asyncValidator: createEnabledValidator(), trigger: 'change' }],
  // TLS validations
  listen_tls_mode: [{ asyncValidator: validateListenTLSMode, trigger: 'change' }],
  listen_tls_server_cert_asset_id: [{ asyncValidator: validateListenTLSServerCert, trigger: 'change' }],
  backend_tls_mode: [{ asyncValidator: validateBackendTLSMode, trigger: 'change' }],
  backend_tls_client_cert_asset_id: [{ asyncValidator: validateBackendTLSClientCert, trigger: 'change' }]
}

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

const backendTLSWarning = computed(() => {
  if (!selectedGroup.value) return null
  if (!tunnelFormSupportsTLS.value) return null
  if (selectedGroup.value.control_transport_security !== 'plain') return null
  if (tunnelForm.value.backend_tls_mode === 'off') return null
  if (!tunnelForm.value.backend_tls_client_cert_asset_id && tunnelForm.value.backend_tls_ca_asset_ids.length === 0) return null
  return '当前分组 control_transport_security=plain，backend TLS 证书或 CA 会通过明文控制连接下发给 frpc，建议改为 tls_required。'
})

const tunnelFormSupportsTLS = computed(() => supportsTunnelTLS(tunnelForm.value))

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

// Format helpers
function formatRemotePort(tunnel: Tunnel): string {
  if (tunnel.remote_type === 'range' && tunnel.remote_end > tunnel.remote_start) {
    return `${tunnel.remote_start}-${tunnel.remote_end}`
  }
  return String(tunnel.remote_start)
}

function formatControlTransportSecurity(value: ControlTransportSecurity): string {
  return value === 'tls_required' ? '启用' : '禁用'
}

function controlTransportSecurityTagType(value: ControlTransportSecurity): 'success' | 'info' {
  return value === 'tls_required' ? 'success' : 'info'
}

function formatLocalAddr(tunnel: Tunnel): string {
  const port = tunnel.local_end > tunnel.local_start
    ? `${tunnel.local_start}-${tunnel.local_end}`
    : String(tunnel.local_start)
  return `${tunnel.local_host}:${port}`
}

function supportsTunnelTLS(tunnel: Pick<Tunnel, 'protocol' | 'remote_type'>): boolean {
  return tunnel.protocol === 'tcp' && tunnel.remote_type === 'single'
}

// Certificate asset helpers
function getServerCertificateOptions(): CertificateAsset[] {
  return certificateAssets.value.filter(
    asset => asset.asset_type === 'certificate' && asset.key_present
  )
}

function getCAAssetOptions(): CertificateAsset[] {
  return certificateAssets.value.filter(
    asset => asset.asset_type === 'ca'
  )
}

function getCertificateName(asset: CertificateAsset): string {
  const parts = [asset.name]
  if (asset.common_name) {
    parts.push(`(${asset.common_name})`)
  }
  return parts.join(' ')
}

function createTunnelForm(): TunnelFormModel {
  return {
    name: '',
    protocol: 'tcp',
    remote_type: 'single',
    remote_start: null,
    remote_end: null,
    local_host: '127.0.0.1',
    local_start: null,
    local_end: null,
    // Listen TLS
    listen_tls_mode: 'off',
    listen_tls_load_system_ca: false,
    listen_tls_server_cert_asset_id: null,
    listen_tls_client_ca_asset_ids: [],
    // Backend TLS
    backend_tls_mode: 'off',
    backend_tls_server_name: '',
    backend_tls_load_system_ca: true,
    backend_tls_insecure_skip_verify: false,
    backend_tls_client_cert_asset_id: null,
    backend_tls_ca_asset_ids: [],
    // Common
    enabled: true
  }
}

function resetTunnelTLSFields() {
  tunnelForm.value.listen_tls_mode = 'off'
  tunnelForm.value.listen_tls_load_system_ca = false
  tunnelForm.value.listen_tls_server_cert_asset_id = null
  tunnelForm.value.listen_tls_client_ca_asset_ids = []
  tunnelForm.value.backend_tls_mode = 'off'
  tunnelForm.value.backend_tls_server_name = ''
  tunnelForm.value.backend_tls_load_system_ca = true
  tunnelForm.value.backend_tls_insecure_skip_verify = false
  tunnelForm.value.backend_tls_client_cert_asset_id = null
  tunnelForm.value.backend_tls_ca_asset_ids = []
}

function handleTunnelProtocolChange() {
  if (!tunnelFormSupportsTLS.value) {
    resetTunnelTLSFields()
  }
  validateTLSFields()
}

function handleTunnelRemoteTypeChange() {
  if (!tunnelFormSupportsTLS.value) {
    resetTunnelTLSFields()
  }
  validateTunnelPortFields()
  validateTLSFields()
}

function createRequiredTextValidator(label: string) {
  return (_rule: unknown, value: string) => {
    if (!value?.trim()) {
      return Promise.reject(new Error(`请输入${label}`))
    }
    return Promise.resolve()
  }
}

function createEnabledValidator() {
  return (_rule: unknown, value: boolean) => {
    if (typeof value !== 'boolean') {
      return Promise.reject(new Error('请选择启用状态'))
    }
    return Promise.resolve()
  }
}

function getPortError(value: number | null, label: string): Error | null {
  if (value == null) {
    return new Error(`请输入${label}`)
  }

  if (!Number.isInteger(value) || value < PORT_MIN || value > PORT_MAX) {
    return new Error(`${label}必须为 ${PORT_MIN}-${PORT_MAX} 的整数`)
  }

  return null
}

function getRangeOrderError(start: number | null, end: number | null, labelPrefix: string): Error | null {
  if (start == null || end == null) {
    return null
  }

  if (start >= end) {
    return new Error(`${labelPrefix}开始端口必须小于结束端口`)
  }

  return null
}

function getRangeCountError(): Error | null {
  if (tunnelForm.value.remote_type !== 'range') {
    return null
  }

  const { remote_start, remote_end, local_start, local_end } = tunnelForm.value
  if (remote_start == null || remote_end == null || local_start == null || local_end == null) {
    return null
  }

  const remoteRangeCount = remote_end - remote_start
  const localRangeCount = local_end - local_start
  if (remoteRangeCount !== localRangeCount) {
    return new Error('远端与本地端口范围数量必须一致')
  }

  return null
}

function createPortStartValidator(field: 'remote_start' | 'local_start') {
  return (_rule: unknown, value: number | null) => {
    const labelPrefix = field === 'remote_start' ? '远端' : '本地'
    const label = `${labelPrefix}端口`
    const orderError = field === 'remote_start'
      ? getRangeOrderError(value, tunnelForm.value.remote_end, labelPrefix)
      : getRangeOrderError(value, tunnelForm.value.local_end, labelPrefix)

    return Promise.resolve()
      .then(() => {
        const portError = getPortError(value, label)
        if (portError) {
          throw portError
        }
      })
      .then(() => {
        if (tunnelForm.value.remote_type !== 'range') {
          return
        }
        if (orderError) {
          throw orderError
        }
        const countError = getRangeCountError()
        if (countError) {
          throw countError
        }
      })
  }
}

function createPortEndValidator(field: 'remote_end' | 'local_end') {
  return (_rule: unknown, value: number | null) => {
    if (tunnelForm.value.remote_type !== 'range') {
      return Promise.resolve()
    }

    const labelPrefix = field === 'remote_end' ? '远端' : '本地'
    const label = `${labelPrefix}结束端口`
    const start = field === 'remote_end' ? tunnelForm.value.remote_start : tunnelForm.value.local_start

    return Promise.resolve()
      .then(() => {
        const portError = getPortError(value, label)
        if (portError) {
          throw portError
        }
      })
      .then(() => {
        const orderError = getRangeOrderError(start, value, labelPrefix)
        if (orderError) {
          throw orderError
        }
        const countError = getRangeCountError()
        if (countError) {
          throw countError
        }
      })
  }
}

function validateTunnelPortFields() {
  const fields: Array<keyof TunnelFormModel> = ['remote_start', 'local_start']

  if (tunnelForm.value.remote_type === 'range') {
    fields.push('remote_end', 'local_end')
  } else {
    tunnelFormRef.value?.clearValidate(['remote_end', 'local_end'])
  }

  nextTick(() => {
    tunnelFormRef.value?.validateField(fields).catch(() => undefined)
  })
}

// TLS validation functions
function validateListenTLSMode() {
  if (!tunnelFormSupportsTLS.value) {
    return Promise.resolve()
  }
  if (tunnelForm.value.listen_tls_mode === 'mtls') {
    if (!tunnelForm.value.listen_tls_load_system_ca && tunnelForm.value.listen_tls_client_ca_asset_ids.length === 0) {
      return Promise.reject(new Error('监听 mTLS 模式需要启用系统 CA 或选择客户端 CA'))
    }
  }
  return Promise.resolve()
}

function validateListenTLSServerCert() {
  if (!tunnelFormSupportsTLS.value) {
    return Promise.resolve()
  }
  if (tunnelForm.value.listen_tls_mode !== 'off' && !tunnelForm.value.listen_tls_server_cert_asset_id) {
    return Promise.reject(new Error('启用监听 TLS 时必须选择服务端证书'))
  }
  return Promise.resolve()
}

function validateBackendTLSMode() {
  if (!tunnelFormSupportsTLS.value) {
    return Promise.resolve()
  }
  if (tunnelForm.value.backend_tls_mode !== 'off' && !tunnelForm.value.backend_tls_insecure_skip_verify) {
    if (!tunnelForm.value.backend_tls_load_system_ca && tunnelForm.value.backend_tls_ca_asset_ids.length === 0) {
      return Promise.reject(new Error('后端 TLS 需要启用系统 CA、选择自定义 CA 或启用跳过验证'))
    }
  }
  return Promise.resolve()
}

function validateBackendTLSClientCert() {
  if (!tunnelFormSupportsTLS.value) {
    return Promise.resolve()
  }
  if (tunnelForm.value.backend_tls_mode === 'mtls' && !tunnelForm.value.backend_tls_client_cert_asset_id) {
    return Promise.reject(new Error('后端 mTLS 模式需要选择客户端证书'))
  }
  return Promise.resolve()
}

function validateTLSFields() {
  const fields: Array<keyof TunnelFormModel> = [
    'listen_tls_mode',
    'listen_tls_server_cert_asset_id',
    'backend_tls_mode',
    'backend_tls_client_cert_asset_id'
  ]
  nextTick(() => {
    tunnelFormRef.value?.validateField(fields).catch(() => undefined)
  })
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
    enabled: true,
    control_transport_security: 'plain'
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
    enabled: group.enabled,
    control_transport_security: group.control_transport_security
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
        enabled: groupForm.value.enabled,
        control_transport_security: groupForm.value.control_transport_security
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
        enabled: groupForm.value.enabled,
        control_transport_security: groupForm.value.control_transport_security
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

function buildTunnelPayload(groupId: number): TunnelPayload {
  const isRange = tunnelForm.value.remote_type === 'range'
  const remoteStart = tunnelForm.value.remote_start as number
  const localStart = tunnelForm.value.local_start as number
  const supportsTLS = tunnelFormSupportsTLS.value

  const payload: TunnelPayload = {
    group_id: groupId,
    name: tunnelForm.value.name.trim(),
    protocol: tunnelForm.value.protocol,
    remote_type: tunnelForm.value.remote_type,
    remote_start: remoteStart,
    remote_end: isRange ? (tunnelForm.value.remote_end as number) : remoteStart,
    local_host: tunnelForm.value.local_host.trim(),
    local_start: localStart,
    local_end: isRange ? (tunnelForm.value.local_end as number) : localStart,
    // Tunnel TLS is scoped to single-port TCP tunnels.
    listen_tls_mode: supportsTLS ? tunnelForm.value.listen_tls_mode : 'off',
    backend_tls_mode: supportsTLS ? tunnelForm.value.backend_tls_mode : 'off',
    // Common
    enabled: tunnelForm.value.enabled
  }

  if (supportsTLS) {
    // Listen TLS
    if (payload.listen_tls_mode !== 'off') {
      payload.listen_tls_server_cert_asset_id = tunnelForm.value.listen_tls_server_cert_asset_id ?? undefined
    }
    if (payload.listen_tls_mode === 'mtls') {
      payload.listen_tls_load_system_ca = tunnelForm.value.listen_tls_load_system_ca
      if (tunnelForm.value.listen_tls_client_ca_asset_ids.length > 0) {
        payload.listen_tls_client_ca_asset_ids = tunnelForm.value.listen_tls_client_ca_asset_ids
      }
    }

    // Backend TLS
    if (payload.backend_tls_mode !== 'off') {
      payload.backend_tls_load_system_ca = tunnelForm.value.backend_tls_load_system_ca
      payload.backend_tls_insecure_skip_verify = tunnelForm.value.backend_tls_insecure_skip_verify
      if (tunnelForm.value.backend_tls_server_name.trim()) {
        payload.backend_tls_server_name = tunnelForm.value.backend_tls_server_name.trim()
      }
    }
    if (payload.backend_tls_mode === 'mtls') {
      payload.backend_tls_client_cert_asset_id = tunnelForm.value.backend_tls_client_cert_asset_id ?? undefined
    }
    if (payload.backend_tls_mode !== 'off' && !payload.backend_tls_insecure_skip_verify) {
      if (tunnelForm.value.backend_tls_ca_asset_ids.length > 0) {
        payload.backend_tls_ca_asset_ids = tunnelForm.value.backend_tls_ca_asset_ids
      }
    }
  }

  return payload
}

async function submitTunnelForm() {
  const valid = await tunnelFormRef.value?.validate().catch(() => false)
  if (!valid) return

  tunnelSubmitting.value = true

  try {
    if (tunnelDrawerMode.value === 'create') {
      if (!selectedGroupId.value) return
      const result = await tunnelsApi.create(buildTunnelPayload(selectedGroupId.value))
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
        buildTunnelPayload(editingTunnelGroupId.value)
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
</script>

<template>
  <el-container
    v-loading="checking"
    element-loading-text="检查认证状态..."
    direction="vertical"
    class="group-config-view"
  >
    <el-result v-if="error" icon="error" :title="error">
      <template #extra>
        <el-button type="primary" @click="loadData">重试</el-button>
      </template>
    </el-result>

    <template v-else-if="authenticated && !isMobile">
      <div class="page-header">
        <el-row justify="space-between" align="middle">
          <h1>分组配置</h1>
          <el-button @click="loadData" :loading="loading">刷新</el-button>
        </el-row>
      </div>

      <el-card
        v-if="selectedGroup"
        class="selected-group-card"
      >
        <el-row justify="space-between" align="middle" :gutter="12">
          <el-col :xs="24" :lg="16">
            <el-space
              wrap
              alignment="center"
              size="small"
              class="group-info-bar"
            >
              <span class="group-info-item">
                <span class="group-info-label">分组</span>
                <span class="group-info-value">{{ selectedGroup.name }}</span>
              </span>
              <span class="group-info-item">
                <span class="group-info-label">状态</span>
                <span class="group-info-value">
                  <el-tooltip
                    v-if="selectedGroup.status === '异常' && selectedGroup.status_reason"
                    :content="selectedGroup.status_reason"
                    placement="top"
                  >
                    <el-tag type="danger" size="small">{{ selectedGroup.status }}</el-tag>
                  </el-tooltip>
                  <el-tag
                    v-else
                    :type="selectedGroup.status === '启用' ? 'success' : selectedGroup.status === '禁用' ? 'info' : 'danger'"
                    size="small"
                  >
                    {{ selectedGroup.status }}
                  </el-tag>
                </span>
              </span>
              <span class="group-info-item">
                <span class="group-info-label">Client ID</span>
                <code class="group-info-code">{{ selectedGroup.client_id }}</code>
              </span>
              <span class="group-info-item">
                <span class="group-info-label">生效 IP</span>
                <span class="group-info-value">{{ selectedGroup.effective_ip }}</span>
              </span>
              <span class="group-info-item">
                <span class="group-info-label">frpc TLS</span>
                <span class="group-info-value">
                  <el-tag
                    size="small"
                    :type="controlTransportSecurityTagType(selectedGroup.control_transport_security)"
                  >
                    {{ formatControlTransportSecurity(selectedGroup.control_transport_security) }}
                  </el-tag>
                </span>
              </span>
            </el-space>
          </el-col>
          <el-col :xs="24" :lg="8">
            <el-space
              wrap
              alignment="center"
              class="group-actions"
            >
              <el-button size="small" @click="handleRotateKey(selectedGroup)">重置密钥</el-button>
              <el-button size="small" @click="openEditGroupDialog(selectedGroup)">编辑</el-button>
              <el-button size="small" type="danger" @click="handleDeleteGroup(selectedGroup)">删除</el-button>
            </el-space>
          </el-col>
        </el-row>
      </el-card>

      <el-main class="content-main">
        <el-row :gutter="16" class="content-row">
          <el-col :xs="24" :md="7" :lg="6" class="list-col">
            <el-card class="list-card">
              <template #header>
                <el-row justify="space-between" align="middle">
                  <span class="list-title">分组列表</span>
                  <el-button type="primary" size="small" @click="openCreateGroupDialog">新建分组</el-button>
                </el-row>
              </template>
              <el-empty v-if="groups.length === 0" description="暂无分组，请新建" />
              <el-table
                v-else
                :data="groups"
                height="100%"
                stripe
                @row-click="handleGroupRowClick"
                :row-class-name="getGroupRowClass"
                highlight-current-row
                v-loading="loading"
              >
                <el-table-column prop="name" label="名称" />
                <el-table-column label="状态" width="100" align="center">
                  <template #default="{ row }">
                    <el-tooltip
                      v-if="row.status === '异常' && row.status_reason"
                      :content="row.status_reason"
                      placement="top"
                    >
                      <el-tag type="danger" size="small">{{ row.status }}</el-tag>
                    </el-tooltip>
                    <el-tag
                      v-else
                      :type="row.status === '启用' ? 'success' : row.status === '禁用' ? 'info' : 'danger'"
                      size="small"
                    >
                      {{ row.status }}
                    </el-tag>
                  </template>
                </el-table-column>
              </el-table>
            </el-card>
          </el-col>

          <el-col
            :xs="24"
            :md="17"
            :lg="18"
            class="list-col tunnel-list-col"
          >
            <el-card class="list-card">
              <template #header>
                <el-row justify="space-between" align="middle">
                  <span class="list-title">
                    隧道列表
                    <span v-if="selectedGroup" class="tunnel-list-subtitle">（{{ selectedGroup.name }}）</span>
                  </span>
                  <el-button v-if="selectedGroupId" type="primary" size="small" @click="openCreateTunnelDrawer">新建隧道</el-button>
                </el-row>
              </template>
              <el-empty v-if="!selectedGroupId" description="请选择分组查看隧道" />
              <el-empty v-else-if="filteredTunnels.length === 0" description="该分组暂无隧道" />
              <el-table v-else :data="filteredTunnels" height="100%" stripe>
                <el-table-column prop="name" label="名称" width="120" fixed="left" />
                <el-table-column prop="protocol" label="协议" width="70" align="center">
                  <template #default="{ row }">
                    <el-tag size="small">{{ row.protocol.toUpperCase() }}</el-tag>
                  </template>
                </el-table-column>
                <el-table-column label="远端" width="120">
                  <template #default="{ row }">
                    {{ formatRemotePort(row) }}
                  </template>
                </el-table-column>
                <el-table-column label="本地">
                  <template #default="{ row }">
                    {{ formatLocalAddr(row) }}
                  </template>
                </el-table-column>
                <el-table-column label="TLS" width="80" align="center">
                  <template #default="{ row }">
                    <template v-if="supportsTunnelTLS(row) && (row.listen_tls_mode !== 'off' || row.backend_tls_mode !== 'off')">
                      <el-tooltip placement="top">
                        <template #content>
                          <div v-if="row.listen_tls_mode !== 'off'">
                            监听: {{ row.listen_tls_mode === 'mtls' ? 'mTLS' : 'TLS' }}
                          </div>
                          <div v-if="row.backend_tls_mode !== 'off'">
                            后端: {{ row.backend_tls_mode === 'mtls' ? 'mTLS' : 'TLS' }}
                          </div>
                        </template>
                        <el-tag type="success" size="small">启用</el-tag>
                      </el-tooltip>
                    </template>
                    <el-tag v-else type="info" size="small">禁用</el-tag>
                  </template>
                </el-table-column>
                <el-table-column label="状态" width="80" align="center">
                  <template #default="{ row }">
                    <el-tooltip
                      v-if="(row.status === '冲突' || row.status === '异常') && row.status_reason"
                      :content="row.status_reason"
                      placement="top"
                    >
                      <el-tag type="danger" size="small">{{ row.status }}</el-tag>
                    </el-tooltip>
                    <el-tag
                      v-else
                      :type="row.status === '启用' ? 'success' : row.status === '禁用' ? 'info' : 'danger'"
                      size="small"
                    >
                      {{ row.status }}
                    </el-tag>
                  </template>
                </el-table-column>
                <el-table-column label="操作" width="120" align="center" fixed="right">
                  <template #default="{ row }">
                    <el-button link type="primary" size="small" @click="openEditTunnelDrawer(row)">编辑</el-button>
                    <el-button link type="danger" size="small" @click="handleDeleteTunnel(row)">删除</el-button>
                  </template>
                </el-table-column>
              </el-table>
            </el-card>
          </el-col>
        </el-row>
      </el-main>
    </template>

    <GroupConfigMobile
      v-else-if="authenticated"
      :groups="groups"
      :selected-group-id="selectedGroupId"
      :selected-group="selectedGroup"
      :filtered-tunnels="filteredTunnels"
      :loading="loading"
      :format-remote-port="formatRemotePort"
      :format-local-addr="formatLocalAddr"
      :supports-t-l-s-for-tunnel="supportsTunnelTLS"
      @refresh="loadData"
      @select-group="selectedGroupId = $event"
      @create-group="openCreateGroupDialog"
      @rotate-key="handleMobileRotateKey"
      @edit-group="handleMobileEditGroup"
      @delete-group="handleMobileDeleteGroup"
      @create-tunnel="openCreateTunnelDrawer"
      @edit-tunnel="handleMobileEditTunnel"
      @delete-tunnel="handleMobileDeleteTunnel"
    />
    <!-- Group create/edit dialog -->
    <component
      :is="isMobile ? 'el-drawer' : 'el-dialog'"
      v-model="groupDialogVisible"
      :title="groupDialogMode === 'create' ? '新建分组' : '编辑分组'"
      v-bind="isMobile ? { direction: 'btt', size: '88%' } : { width: '400px' }"
      :close-on-click-modal="false"
      :class="{ 'mobile-modal-drawer': isMobile }"
    >
      <el-alert
        v-if="groupDialogMode === 'edit' && editingGroupStatus === '异常' && editingGroupStatusReason"
        type="error"
        :closable="false"
        show-icon
        class="dialog-alert"
      >
        <template #title>当前状态：异常</template>
        {{ editingGroupStatusReason }}
      </el-alert>
      <el-form
        ref="groupFormRef"
        :model="groupForm"
        :rules="groupFormRules"
        :label-width="isMobile ? 'auto' : '108px'"
        :label-position="isMobile ? 'top' : 'right'"
        :class="['group-form', { 'mobile-form': isMobile }]"
      >
        <el-form-item label="名称" prop="name">
          <el-input v-model="groupForm.name" placeholder="请输入分组名称" />
        </el-form-item>
        <el-form-item label="生效 IP" prop="effective_ip">
          <el-select
            v-model="groupForm.effective_ip"
            placeholder="请选择生效 IP"
            class="full-width"
            :loading="localIPsLoading"
          >
            <el-option
              v-for="opt in effectiveIPOptions()"
              :key="opt.value"
              :label="opt.label"
              :value="opt.value"
              :disabled="opt.disabled"
            />
          </el-select>
        </el-form-item>
        <el-form-item label="frpc TLS" prop="control_transport_security">
          <el-select
            v-model="groupForm.control_transport_security"
            placeholder="请选择 frpc TLS 状态"
            class="full-width"
          >
            <el-option label="禁用" value="plain" />
            <el-option label="启用" value="tls_required" />
          </el-select>
        </el-form-item>
        <el-form-item label="启用">
          <el-switch v-model="groupForm.enabled" />
        </el-form-item>
      </el-form>
      <el-alert
        v-if="groupForm.control_transport_security === 'tls_required' && !frpcTLSUsage?.enabled"
        type="warning"
        :closable="false"
        show-icon
        class="dialog-alert"
      >
        <template #title>当前还没有绑定 frpc TLS 服务端证书</template>
        请先到“系统设置”中的“入口证书”绑定 `frpc_tls`，否则无法启用 frpc TLS。
      </el-alert>
      <template #footer>
        <el-button @click="groupDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="groupSubmitting" @click="submitGroupForm">
          {{ groupDialogMode === 'create' ? '创建' : '保存' }}
        </el-button>
      </template>
    </component>

    <!-- New login key display dialog -->
    <component
      :is="isMobile ? 'el-drawer' : 'el-dialog'"
      v-model="newKeyVisible"
      title="客户端登录 Key 已生成"
      v-bind="isMobile ? { direction: 'btt', size: '62%' } : { width: '500px' }"
      :close-on-click-modal="false"
      :class="{ 'mobile-modal-drawer': isMobile }"
    >
      <p class="key-dialog-text">
        请保存以下登录 Key，并通过 <code>-key</code> 提供给客户端：
      </p>
      <el-input :model-value="newKeyValue" readonly>
        <template #append>
          <el-button @click="copyKey(newKeyValue)">复制</el-button>
        </template>
      </el-input>
      <el-alert type="warning" :closable="false" show-icon class="key-warning">
        <template #title>此 Key 仅显示一次，关闭后将无法再次查看。</template>
      </el-alert>
      <template #footer>
        <el-button type="primary" @click="newKeyVisible = false">我已保存</el-button>
      </template>
    </component>

    <!-- Tunnel create/edit drawer -->
    <el-drawer
      v-model="tunnelDrawerVisible"
      :title="tunnelDrawerMode === 'create' ? '新建隧道' : '编辑隧道'"
      :direction="isMobile ? 'btt' : 'rtl'"
      :size="isMobile ? '94%' : '400px'"
      :close-on-click-modal="false"
      :class="{ 'mobile-modal-drawer': isMobile }"
    >
      <el-form
        ref="tunnelFormRef"
        :model="tunnelForm"
        :rules="tunnelFormRules"
        :label-width="isMobile ? 'auto' : '100px'"
        :label-position="isMobile ? 'top' : 'right'"
        :class="['tunnel-form', { 'mobile-form': isMobile }]"
      >
        <el-form-item label="名称" prop="name">
          <el-input v-model="tunnelForm.name" placeholder="请输入隧道名称" />
        </el-form-item>
        <el-form-item label="协议" prop="protocol">
          <el-select v-model="tunnelForm.protocol" class="full-width" @change="handleTunnelProtocolChange">
            <el-option label="TCP" value="tcp" />
            <el-option label="UDP" value="udp" />
          </el-select>
        </el-form-item>
        <el-form-item label="远端类型" prop="remote_type">
          <el-select
            v-model="tunnelForm.remote_type"
            class="full-width"
            @change="handleTunnelRemoteTypeChange"
          >
            <el-option label="单端口" value="single" />
            <el-option label="端口范围" value="range" />
          </el-select>
        </el-form-item>
        <el-form-item label="远端端口" prop="remote_start">
          <el-input-number
            v-model="tunnelForm.remote_start"
            :min="1"
            :max="65535"
            :controls="false"
            class="full-width"
            placeholder="端口号"
            @change="validateTunnelPortFields"
          />
        </el-form-item>
        <el-form-item v-if="tunnelForm.remote_type === 'range'" label="远端结束" prop="remote_end">
          <el-input-number
            v-model="tunnelForm.remote_end"
            :min="1"
            :max="65535"
            :controls="false"
            class="full-width"
            placeholder="结束端口"
            @change="validateTunnelPortFields"
          />
        </el-form-item>
        <el-form-item label="本地地址" prop="local_host">
          <el-input v-model="tunnelForm.local_host" placeholder="IP 或域名" />
        </el-form-item>
        <el-form-item label="本地端口" prop="local_start">
          <el-input-number
            v-model="tunnelForm.local_start"
            :min="1"
            :max="65535"
            :controls="false"
            class="full-width"
            placeholder="端口号"
            @change="validateTunnelPortFields"
          />
        </el-form-item>
        <el-form-item v-if="tunnelForm.remote_type === 'range'" label="本地结束" prop="local_end">
          <el-input-number
            v-model="tunnelForm.local_end"
            :min="1"
            :max="65535"
            :controls="false"
            class="full-width"
            placeholder="结束端口"
            @change="validateTunnelPortFields"
          />
        </el-form-item>
        <el-form-item label="启用" prop="enabled">
          <el-switch v-model="tunnelForm.enabled" />
        </el-form-item>

        <!-- TLS Configuration (single-port TCP only) -->
        <template v-if="tunnelFormSupportsTLS">
          <el-divider content-position="left">监听 TLS</el-divider>
          <el-form-item label="模式" prop="listen_tls_mode">
            <el-select v-model="tunnelForm.listen_tls_mode" class="full-width" @change="validateTLSFields">
              <el-option label="禁用" value="off" />
              <el-option label="TLS（服务端认证）" value="tls" />
              <el-option label="mTLS（双向认证）" value="mtls" />
            </el-select>
          </el-form-item>
          <template v-if="tunnelForm.listen_tls_mode !== 'off'">
            <el-form-item label="服务端证书" prop="listen_tls_server_cert_asset_id">
              <el-select
                v-model="tunnelForm.listen_tls_server_cert_asset_id"
                class="full-width"
                placeholder="选择服务端证书"
                :loading="certificateAssetsLoading"
                clearable
                @change="validateTLSFields"
              >
                <el-option
                  v-for="cert in getServerCertificateOptions()"
                  :key="cert.id"
                  :label="getCertificateName(cert)"
                  :value="cert.id"
                />
              </el-select>
            </el-form-item>
          </template>
          <template v-if="tunnelForm.listen_tls_mode === 'mtls'">
            <el-form-item label="加载系统 CA">
              <el-switch v-model="tunnelForm.listen_tls_load_system_ca" @change="validateTLSFields" />
            </el-form-item>
            <el-form-item label="客户端 CA 池">
              <el-select
                v-model="tunnelForm.listen_tls_client_ca_asset_ids"
                class="full-width"
                placeholder="选择客户端 CA（可多选）"
                :loading="certificateAssetsLoading"
                multiple
                clearable
                @change="validateTLSFields"
              >
                <el-option
                  v-for="ca in getCAAssetOptions()"
                  :key="ca.id"
                  :label="getCertificateName(ca)"
                  :value="ca.id"
                />
              </el-select>
            </el-form-item>
          </template>

          <el-divider content-position="left">后端 TLS</el-divider>
          <el-form-item label="模式" prop="backend_tls_mode">
            <el-select v-model="tunnelForm.backend_tls_mode" class="full-width" @change="validateTLSFields">
              <el-option label="禁用" value="off" />
              <el-option label="TLS（后端认证）" value="tls" />
              <el-option label="mTLS（双向认证）" value="mtls" />
            </el-select>
          </el-form-item>
          <template v-if="tunnelForm.backend_tls_mode !== 'off'">
            <el-form-item label="服务器名称">
              <el-input
                v-model="tunnelForm.backend_tls_server_name"
                placeholder="用于验证后端证书（可选）"
              />
            </el-form-item>
            <el-form-item label="跳过验证">
              <el-switch v-model="tunnelForm.backend_tls_insecure_skip_verify" @change="validateTLSFields" />
            </el-form-item>
            <template v-if="!tunnelForm.backend_tls_insecure_skip_verify">
              <el-form-item label="加载系统 CA">
                <el-switch v-model="tunnelForm.backend_tls_load_system_ca" @change="validateTLSFields" />
              </el-form-item>
              <el-form-item label="自定义 CA 池">
                <el-select
                  v-model="tunnelForm.backend_tls_ca_asset_ids"
                  class="full-width"
                  placeholder="选择后端 CA（可多选）"
                  :loading="certificateAssetsLoading"
                  multiple
                  clearable
                  @change="validateTLSFields"
                >
                  <el-option
                    v-for="ca in getCAAssetOptions()"
                    :key="ca.id"
                    :label="getCertificateName(ca)"
                    :value="ca.id"
                  />
                </el-select>
              </el-form-item>
            </template>
          </template>
          <template v-if="tunnelForm.backend_tls_mode === 'mtls'">
            <el-form-item label="客户端证书" prop="backend_tls_client_cert_asset_id">
              <el-select
                v-model="tunnelForm.backend_tls_client_cert_asset_id"
                class="full-width"
                placeholder="选择客户端证书"
                :loading="certificateAssetsLoading"
                clearable
                @change="validateTLSFields"
              >
                <el-option
                  v-for="cert in getServerCertificateOptions()"
                  :key="cert.id"
                  :label="getCertificateName(cert)"
                  :value="cert.id"
                />
              </el-select>
            </el-form-item>
          </template>

          <el-alert
            v-if="backendTLSWarning"
            type="warning"
            :closable="false"
            show-icon
            class="tls-warning-alert"
          >
            {{ backendTLSWarning }}
          </el-alert>
        </template>
      </el-form>
      <template #footer>
        <el-button @click="tunnelDrawerVisible = false">取消</el-button>
        <el-button type="primary" :loading="tunnelSubmitting" @click="submitTunnelForm">
          {{ tunnelDrawerMode === 'create' ? '创建' : '保存' }}
        </el-button>
      </template>
    </el-drawer>
  </el-container>
</template>

<style scoped>
.group-config-view {
  height: 100%;
}
.page-header {
  padding: 0;
}
.selected-group-card {
  margin-top: var(--spacing-base);
}
.selected-group-card :deep(.el-card__body) {
  padding: var(--spacing-md) var(--spacing-lg);
}
.group-info-bar {
  width: 100%;
  row-gap: var(--spacing-sm);
}
.group-info-item {
  display: inline-flex;
  align-items: center;
  gap: var(--spacing-sm);
  min-height: 32px;
  padding-right: var(--spacing-lg);
}
.group-info-item + .group-info-item {
  border-left: 1px solid var(--el-border-color-light);
  padding-left: var(--spacing-lg);
}
.group-info-label {
  color: var(--el-text-color-secondary);
}
.group-info-value,
.group-info-code {
  display: inline-flex;
  align-items: center;
}
.group-info-code {
  line-height: 1;
}
.group-actions {
  width: 100%;
  justify-content: flex-end;
}
.content-main {
  padding: var(--spacing-base) 0 0 0;
  flex: 1;
  overflow: hidden;
}
.content-row {
  height: 100%;
}
.list-col {
  height: 100%;
  display: flex;
}
.tunnel-list-col {
  margin-top: 0;
}
.list-card {
  width: 100%;
  display: flex;
  flex-direction: column;
}
.list-title {
  font-weight: 600;
  color: var(--el-text-color-primary);
}
.tunnel-list-subtitle {
  font-weight: 400;
  color: var(--el-text-color-secondary);
}
:deep(.selectable-row) {
  cursor: pointer;
}
:deep(.selected-row) {
  background-color: var(--el-color-primary-light-9);
}
.dialog-alert {
  margin-bottom: var(--spacing-md);
}
.group-form :deep(.el-form-item__label) {
  white-space: nowrap;
}
.key-dialog-text {
  color: var(--el-text-color-primary);
  margin: 0 0 var(--spacing-md) 0;
}
.key-warning {
  margin-top: var(--spacing-md);
}
.tls-warning-alert {
  margin-top: var(--spacing-md);
}
.tunnel-form {
  padding-bottom: var(--spacing-md);
}
</style>
