import { request, downloadFile } from './shared'

export interface DiagnosticsSample {
  at_ms: number
  cpu_percent: number
  memory_percent: number
  network_rx_bps: number
  network_tx_bps: number
  frps_to_backend_bps: number
  frps_to_client_bps: number
}

export interface DiagnosticsInterface {
  name: string
  rx_bps: number
  tx_bps: number
  rx_bytes: number
  tx_bytes: number
}

export interface DiagnosticsSystem {
  sampled_at_ms: number
  cpu_percent: number
  memory_used_bytes: number
  memory_total_bytes: number
  memory_percent: number
  network_rx_bps: number
  network_tx_bps: number
  frps_to_backend_bps: number
  frps_to_client_bps: number
  interfaces: DiagnosticsInterface[]
  history: DiagnosticsSample[]
}

export interface DiagnosticsGroup {
  group_id: number
  name: string
  enabled: boolean
  online: boolean
  session_id: number
  connected_at_ms: number
  remote_addr: string
  effective_ip: string
  tunnel_count: number
  connection_count: number
  to_backend_bps: number
  to_client_bps: number
}

export interface DiagnosticsTunnel {
  tunnel_id: number
  name: string
  protocol: string
  remote_start: number
  remote_end: number
  connection_count: number
  to_backend_bps: number
  to_client_bps: number
}

export interface DiagnosticsConnection {
  key: string
  kind: string
  connection_id: number
  tunnel_id: number
  tunnel_name: string
  target_addr: string
  client_addr: string
  opened_at_ms: number
  last_active_at_ms: number
  duration_ms: number
  to_backend_bps: number
  to_client_bps: number
  bytes_to_backend: number
  bytes_to_client: number
}

export interface DiagnosticsGroupConnections {
  group_id: number
  name: string
  online: boolean
  tunnels: DiagnosticsTunnel[]
  connections: DiagnosticsConnection[]
}

export type DiagnosticsCaptureStatus = 'active' | 'stopped' | 'interrupted' | 'failed'

export interface DiagnosticsCapture {
  id: number
  group_id: number
  group_name: string
  tunnel_id: number
  tunnel_name: string
  protocol: string
  connection_kind: string
  connection_id: number
  client_addr: string
  format: string
  status: DiagnosticsCaptureStatus
  file_name: string
  packet_count: number
  byte_count: number
  error: string
  started_at_ms: number
  stopped_at_ms: number
}

export const diagnosticsApi = {
  system: () => request<DiagnosticsSystem>('/diagnostics/system'),

  groups: () => request<{ items: DiagnosticsGroup[] }>('/diagnostics/groups'),

  groupConnections: (groupId: number) =>
    request<DiagnosticsGroupConnections>(`/diagnostics/groups/${groupId}/connections`),

  closeConnection: (key: string) =>
    request<{ closed: boolean }>(`/diagnostics/connections/${encodeURIComponent(key)}/close`, {
      method: 'POST'
    }),

  startCapture: (key: string) =>
    request<{ item: DiagnosticsCapture }>(`/diagnostics/connections/${encodeURIComponent(key)}/captures`, {
      method: 'POST'
    }),

  captures: () => request<{ items: DiagnosticsCapture[] }>('/diagnostics/captures'),

  stopCapture: (id: number) =>
    request<{ item: DiagnosticsCapture }>(`/diagnostics/captures/${id}/stop`, { method: 'POST' }),

  deleteCapture: (id: number) =>
    request<{ deleted: boolean }>(`/diagnostics/captures/${id}`, { method: 'DELETE' }),

  downloadCapture: (id: number) =>
    downloadFile(`/diagnostics/captures/${id}/download`, 'capture.pcap.gz')
}
