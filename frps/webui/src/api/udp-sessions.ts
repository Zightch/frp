import { request } from './shared'

export interface UdpSessionSettings {
  max_udp_sessions: number
  default_global: number
  default_tunnel: number
}

export const maxSessionCount = 4294967295

const path = '/settings/udp-sessions'

export const udpSessionsApi = {
  get: () => request<UdpSessionSettings>(path),
  update: (limit: number) => request<UdpSessionSettings>(path, {
    method: 'PUT',
    body: JSON.stringify({ max_udp_sessions: limit })
  })
}
