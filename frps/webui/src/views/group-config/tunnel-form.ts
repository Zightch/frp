import type { Ref } from 'vue'
import { nextTick } from 'vue'
import type { FormInstance, FormRules } from 'element-plus'
import type { CertificateAsset, Tunnel, TunnelPayload, TunnelTLSMode } from '@/api'

export type TunnelFormModel = {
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

const PORT_MIN = 1
const PORT_MAX = 65535

export function createTunnelForm(): TunnelFormModel {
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

export function supportsTunnelTLS(tunnel: Pick<Tunnel, 'protocol' | 'remote_type'>): boolean {
  return tunnel.protocol === 'tcp' && tunnel.remote_type === 'single'
}

export function formatRemotePort(tunnel: Tunnel): string {
  if (tunnel.remote_type === 'range' && tunnel.remote_end > tunnel.remote_start) {
    return `${tunnel.remote_start}-${tunnel.remote_end}`
  }
  return String(tunnel.remote_start)
}

export function formatLocalAddr(tunnel: Tunnel): string {
  const port = tunnel.local_end > tunnel.local_start
    ? `${tunnel.local_start}-${tunnel.local_end}`
    : String(tunnel.local_start)
  return `${tunnel.local_host}:${port}`
}

// Certificate asset helpers
export function getServerCertificateOptions(assets: CertificateAsset[]): CertificateAsset[] {
  return assets.filter(
    asset => asset.asset_type === 'certificate' && asset.key_present
  )
}

export function getCAAssetOptions(assets: CertificateAsset[]): CertificateAsset[] {
  return assets.filter(
    asset => asset.asset_type === 'ca'
  )
}

export function getCertificateName(asset: CertificateAsset): string {
  const parts = [asset.name]
  if (asset.common_name) {
    parts.push(`(${asset.common_name})`)
  }
  return parts.join(' ')
}

export function resetTunnelTLSFields(form: Ref<TunnelFormModel>) {
  form.value.listen_tls_mode = 'off'
  form.value.listen_tls_load_system_ca = false
  form.value.listen_tls_server_cert_asset_id = null
  form.value.listen_tls_client_ca_asset_ids = []
  form.value.backend_tls_mode = 'off'
  form.value.backend_tls_server_name = ''
  form.value.backend_tls_load_system_ca = true
  form.value.backend_tls_insecure_skip_verify = false
  form.value.backend_tls_client_cert_asset_id = null
  form.value.backend_tls_ca_asset_ids = []
}

export function handleTunnelProtocolChange(form: Ref<TunnelFormModel>, formRef: Ref<FormInstance | undefined>) {
  if (!supportsTunnelTLS(form.value)) {
    resetTunnelTLSFields(form)
  }
  validateTLSFields(formRef)
}

export function handleTunnelRemoteTypeChange(form: Ref<TunnelFormModel>, formRef: Ref<FormInstance | undefined>) {
  if (!supportsTunnelTLS(form.value)) {
    resetTunnelTLSFields(form)
  }
  validateTunnelPortFields(form, formRef)
  validateTLSFields(formRef)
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

function getRangeCountError(form: Ref<TunnelFormModel>): Error | null {
  if (form.value.remote_type !== 'range') {
    return null
  }

  const { remote_start, remote_end, local_start, local_end } = form.value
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

function createPortStartValidator(form: Ref<TunnelFormModel>, field: 'remote_start' | 'local_start') {
  return (_rule: unknown, value: number | null) => {
    const labelPrefix = field === 'remote_start' ? '远端' : '本地'
    const label = `${labelPrefix}端口`
    const orderError = field === 'remote_start'
      ? getRangeOrderError(value, form.value.remote_end, labelPrefix)
      : getRangeOrderError(value, form.value.local_end, labelPrefix)

    return Promise.resolve()
      .then(() => {
        const portError = getPortError(value, label)
        if (portError) {
          throw portError
        }
      })
      .then(() => {
        if (form.value.remote_type !== 'range') {
          return
        }
        if (orderError) {
          throw orderError
        }
        const countError = getRangeCountError(form)
        if (countError) {
          throw countError
        }
      })
  }
}

function createPortEndValidator(form: Ref<TunnelFormModel>, field: 'remote_end' | 'local_end') {
  return (_rule: unknown, value: number | null) => {
    if (form.value.remote_type !== 'range') {
      return Promise.resolve()
    }

    const labelPrefix = field === 'remote_end' ? '远端' : '本地'
    const label = `${labelPrefix}结束端口`
    const start = field === 'remote_end' ? form.value.remote_start : form.value.local_start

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
        const countError = getRangeCountError(form)
        if (countError) {
          throw countError
        }
      })
  }
}

export function validateTunnelPortFields(form: Ref<TunnelFormModel>, formRef: Ref<FormInstance | undefined>) {
  const fields: Array<keyof TunnelFormModel> = ['remote_start', 'local_start']

  if (form.value.remote_type === 'range') {
    fields.push('remote_end', 'local_end')
  } else {
    formRef.value?.clearValidate(['remote_end', 'local_end'])
  }

  nextTick(() => {
    formRef.value?.validateField(fields).catch(() => undefined)
  })
}

// TLS validation functions
function validateListenTLSMode(form: Ref<TunnelFormModel>) {
  if (!supportsTunnelTLS(form.value)) {
    return Promise.resolve()
  }
  if (form.value.listen_tls_mode === 'mtls') {
    if (!form.value.listen_tls_load_system_ca && form.value.listen_tls_client_ca_asset_ids.length === 0) {
      return Promise.reject(new Error('监听 mTLS 模式需要启用系统 CA 或选择客户端 CA'))
    }
  }
  return Promise.resolve()
}

function validateListenTLSServerCert(form: Ref<TunnelFormModel>) {
  if (!supportsTunnelTLS(form.value)) {
    return Promise.resolve()
  }
  if (form.value.listen_tls_mode !== 'off' && !form.value.listen_tls_server_cert_asset_id) {
    return Promise.reject(new Error('启用监听 TLS 时必须选择服务端证书'))
  }
  return Promise.resolve()
}

function validateBackendTLSMode(form: Ref<TunnelFormModel>) {
  if (!supportsTunnelTLS(form.value)) {
    return Promise.resolve()
  }
  if (form.value.backend_tls_mode !== 'off' && !form.value.backend_tls_insecure_skip_verify) {
    if (!form.value.backend_tls_load_system_ca && form.value.backend_tls_ca_asset_ids.length === 0) {
      return Promise.reject(new Error('后端 TLS 需要启用系统 CA、选择自定义 CA 或启用跳过验证'))
    }
  }
  return Promise.resolve()
}

function validateBackendTLSClientCert(form: Ref<TunnelFormModel>) {
  if (!supportsTunnelTLS(form.value)) {
    return Promise.resolve()
  }
  if (form.value.backend_tls_mode === 'mtls' && !form.value.backend_tls_client_cert_asset_id) {
    return Promise.reject(new Error('后端 mTLS 模式需要选择客户端证书'))
  }
  return Promise.resolve()
}

export function validateTLSFields(formRef: Ref<FormInstance | undefined>) {
  const fields: Array<keyof TunnelFormModel> = [
    'listen_tls_mode',
    'listen_tls_server_cert_asset_id',
    'backend_tls_mode',
    'backend_tls_client_cert_asset_id'
  ]
  nextTick(() => {
    formRef.value?.validateField(fields).catch(() => undefined)
  })
}

export function createTunnelFormRules(form: Ref<TunnelFormModel>): FormRules<TunnelFormModel> {
  return {
    name: [{ asyncValidator: createRequiredTextValidator('隧道名称'), trigger: 'blur' }],
    protocol: [{ required: true, message: '请选择协议', trigger: 'change' }],
    remote_type: [{ required: true, message: '请选择远端类型', trigger: 'change' }],
    remote_start: [{ asyncValidator: createPortStartValidator(form, 'remote_start'), trigger: ['blur', 'change'] }],
    remote_end: [{ asyncValidator: createPortEndValidator(form, 'remote_end'), trigger: ['blur', 'change'] }],
    local_host: [{ asyncValidator: createRequiredTextValidator('本地地址'), trigger: 'blur' }],
    local_start: [{ asyncValidator: createPortStartValidator(form, 'local_start'), trigger: ['blur', 'change'] }],
    local_end: [{ asyncValidator: createPortEndValidator(form, 'local_end'), trigger: ['blur', 'change'] }],
    enabled: [{ asyncValidator: createEnabledValidator(), trigger: 'change' }],
    // TLS validations
    listen_tls_mode: [{ asyncValidator: () => validateListenTLSMode(form), trigger: 'change' }],
    listen_tls_server_cert_asset_id: [{ asyncValidator: () => validateListenTLSServerCert(form), trigger: 'change' }],
    backend_tls_mode: [{ asyncValidator: () => validateBackendTLSMode(form), trigger: 'change' }],
    backend_tls_client_cert_asset_id: [{ asyncValidator: () => validateBackendTLSClientCert(form), trigger: 'change' }]
  }
}

export function buildTunnelPayload(form: Ref<TunnelFormModel>, groupId: number): TunnelPayload {
  const isRange = form.value.remote_type === 'range'
  const remoteStart = form.value.remote_start as number
  const localStart = form.value.local_start as number
  const supportsTLS = supportsTunnelTLS(form.value)

  const payload: TunnelPayload = {
    group_id: groupId,
    name: form.value.name.trim(),
    protocol: form.value.protocol,
    remote_type: form.value.remote_type,
    remote_start: remoteStart,
    remote_end: isRange ? (form.value.remote_end as number) : remoteStart,
    local_host: form.value.local_host.trim(),
    local_start: localStart,
    local_end: isRange ? (form.value.local_end as number) : localStart,
    // Tunnel TLS is scoped to single-port TCP tunnels.
    listen_tls_mode: supportsTLS ? form.value.listen_tls_mode : 'off',
    backend_tls_mode: supportsTLS ? form.value.backend_tls_mode : 'off',
    // Common
    enabled: form.value.enabled
  }

  if (supportsTLS) {
    // Listen TLS
    if (payload.listen_tls_mode !== 'off') {
      payload.listen_tls_server_cert_asset_id = form.value.listen_tls_server_cert_asset_id ?? undefined
    }
    if (payload.listen_tls_mode === 'mtls') {
      payload.listen_tls_load_system_ca = form.value.listen_tls_load_system_ca
      if (form.value.listen_tls_client_ca_asset_ids.length > 0) {
        payload.listen_tls_client_ca_asset_ids = form.value.listen_tls_client_ca_asset_ids
      }
    }

    // Backend TLS
    if (payload.backend_tls_mode !== 'off') {
      payload.backend_tls_load_system_ca = form.value.backend_tls_load_system_ca
      payload.backend_tls_insecure_skip_verify = form.value.backend_tls_insecure_skip_verify
      if (form.value.backend_tls_server_name.trim()) {
        payload.backend_tls_server_name = form.value.backend_tls_server_name.trim()
      }
    }
    if (payload.backend_tls_mode === 'mtls') {
      payload.backend_tls_client_cert_asset_id = form.value.backend_tls_client_cert_asset_id ?? undefined
    }
    if (payload.backend_tls_mode !== 'off' && !payload.backend_tls_insecure_skip_verify) {
      if (form.value.backend_tls_ca_asset_ids.length > 0) {
        payload.backend_tls_ca_asset_ids = form.value.backend_tls_ca_asset_ids
      }
    }
  }

  return payload
}
