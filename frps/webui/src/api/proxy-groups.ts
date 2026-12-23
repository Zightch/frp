import { request } from './shared'

export interface ProxyGroup {
  id: number
  name: string
  client_id: string
  effective_ip: string
  enabled: boolean
  status: string
  status_reason?: string
  created_at: string
  updated_at: string
}

export interface LocalIP {
  addr: string
  family: string
  standard: string
}

export const proxyGroupsApi = {
  list: () => request<{ items: ProxyGroup[] }>('/proxy-groups'),

  create: (data: {
    name: string
    effective_ip: string
    enabled?: boolean
  }) =>
    request<{ item: ProxyGroup; key: string }>('/proxy-groups', {
      method: 'POST',
      body: JSON.stringify(data)
    }),

  update: (id: number, data: {
    name?: string
    effective_ip?: string
    enabled?: boolean
  }) =>
    request<{ item: ProxyGroup }>(`/proxy-groups/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(data)
    }),

  delete: (id: number) => request(`/proxy-groups/${id}`, { method: 'DELETE' }),

  rotateKey: (id: number) =>
    request<{ item: ProxyGroup; key: string }>(`/proxy-groups/${id}/key`, {
      method: 'POST'
    })
}

export const localIPsApi = {
  list: () => request<{ items: LocalIP[] }>('/local-ips')
}
