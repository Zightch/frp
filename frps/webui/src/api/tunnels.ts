import { request } from './shared'

export interface Tunnel extends TunnelPayload {
  id: number
  group_name: string
  status: string
  status_reason?: string
  created_at: string
  updated_at: string
}

export interface TunnelPayload {
  group_id: number
  name: string
  protocol: 'tcp' | 'udp'
  max_udp_sessions?: number
  remote_type: 'single' | 'range'
  remote_start: number
  remote_end: number
  local_host: string
  local_start: number
  local_end: number
  enabled: boolean
}

export interface TunnelCreateResult {
  item: Tunnel
}

export interface TunnelUpdateResult {
  item: Tunnel
}

export const tunnelsApi = {
  list: (groupId?: number) => {
    const query = groupId ? `?group_id=${groupId}` : ''
    return request<{ items: Tunnel[] }>(`/tunnels${query}`)
  },

  create: (data: TunnelPayload) => request<TunnelCreateResult>('/tunnels', {
    method: 'POST',
    body: JSON.stringify(data)
  }),

  update: (id: number, data: TunnelPayload) => request<TunnelUpdateResult>(`/tunnels/${id}`, {
    method: 'PATCH',
    body: JSON.stringify(data)
  }),

  delete: (id: number) => request(`/tunnels/${id}`, { method: 'DELETE' })
}
