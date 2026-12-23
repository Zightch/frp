import type { Ref } from 'vue'
import { nextTick } from 'vue'
import type { FormInstance, FormRules } from 'element-plus'
import { maxSessionCount, type Tunnel, type TunnelPayload } from '@/api'

export type TunnelFormModel = {
  name: string
  protocol: 'tcp' | 'udp'
  max_udp_sessions?: number
  remote_type: 'single' | 'range'
  remote_start: number | null
  remote_end: number | null
  local_host: string
  local_start: number | null
  local_end: number | null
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
    enabled: true
  }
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

export function handleTunnelRemoteTypeChange(form: Ref<TunnelFormModel>, formRef: Ref<FormInstance | undefined>) {
  validateTunnelPortFields(form, formRef)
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

export function createTunnelFormRules(form: Ref<TunnelFormModel>): FormRules<TunnelFormModel> {
  return {
    name: [{ asyncValidator: createRequiredTextValidator('隧道名称'), trigger: 'blur' }],
    protocol: [{ required: true, message: '请选择协议', trigger: 'change' }],
    max_udp_sessions: [{
      type: 'integer', required: true, min: 1, max: maxSessionCount,
      message: '会话上限必须是正整数', trigger: ['blur', 'change']
    }],
    remote_type: [{ required: true, message: '请选择远端类型', trigger: 'change' }],
    remote_start: [{ asyncValidator: createPortStartValidator(form, 'remote_start'), trigger: ['blur', 'change'] }],
    remote_end: [{ asyncValidator: createPortEndValidator(form, 'remote_end'), trigger: ['blur', 'change'] }],
    local_host: [{ asyncValidator: createRequiredTextValidator('本地地址'), trigger: 'blur' }],
    local_start: [{ asyncValidator: createPortStartValidator(form, 'local_start'), trigger: ['blur', 'change'] }],
    local_end: [{ asyncValidator: createPortEndValidator(form, 'local_end'), trigger: ['blur', 'change'] }],
    enabled: [{ asyncValidator: createEnabledValidator(), trigger: 'change' }]
  }
}

export function buildTunnelPayload(form: Ref<TunnelFormModel>, groupId: number): TunnelPayload {
  const isRange = form.value.remote_type === 'range'
  const remoteStart = form.value.remote_start as number
  const localStart = form.value.local_start as number

  return {
    group_id: groupId,
    name: form.value.name.trim(),
    protocol: form.value.protocol,
    max_udp_sessions: form.value.protocol === 'udp' ? form.value.max_udp_sessions : undefined,
    remote_type: form.value.remote_type,
    remote_start: remoteStart,
    remote_end: isRange ? (form.value.remote_end as number) : remoteStart,
    local_host: form.value.local_host.trim(),
    local_start: localStart,
    local_end: isRange ? (form.value.local_end as number) : localStart,
    enabled: form.value.enabled
  }
}
