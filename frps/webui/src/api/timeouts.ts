import { request } from './shared'

export interface TimeoutSettingsValues {
  control_read_ms: number
  control_write_ms: number
  control_challenge_ttl_ms: number
  heartbeat_interval_ms: number
  tcp_work_acquire_wait_ms: number
  udp_idle_ms: number
  udp_idle_sweep_ms: number
  runtime_scan_poll_ms: number
  network_snapshot_poll_ms: number
  cert_validate_interval_ms: number
  management_reload_ms: number
  shutdown_ms: number
  http_read_header_ms: number
  auth_fail_delay_min_ms: number
  auth_fail_delay_max_ms: number
}

export type TimeoutSettingsKey = keyof TimeoutSettingsValues

export interface TimeoutSettingsBound {
  min: number
  max: number
}

export interface TimeoutSettingsState {
  values: TimeoutSettingsValues
  defaults: TimeoutSettingsValues
  bounds: Record<TimeoutSettingsKey, TimeoutSettingsBound>
  fixed: Record<string, number>
  updated_at?: string
  persisted: boolean
}

export interface TimeoutSettingsHistoryItem {
  version: number
  created_at: string
  before: TimeoutSettingsValues
}

export const timeoutSettingsApi = {
  get: () => request<TimeoutSettingsState>('/settings/timeouts'),

  update: (values: TimeoutSettingsValues) =>
    request<TimeoutSettingsState>('/settings/timeouts', {
      method: 'PUT',
      body: JSON.stringify({ values })
    }),

  reset: () =>
    request<TimeoutSettingsState>('/settings/timeouts/reset', {
      method: 'POST'
    }),

  history: () => request<{ items: TimeoutSettingsHistoryItem[] }>('/settings/timeouts/history'),

  restore: (version: number) =>
    request<TimeoutSettingsState>(`/settings/timeouts/history/${version}/restore`, {
      method: 'POST'
    })
}
