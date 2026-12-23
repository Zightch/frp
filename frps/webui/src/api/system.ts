import { request } from './shared'

export interface SystemInfo {
  pid: number
  version: string
  started_at: string
  uptime_seconds: number
}

export const systemApi = {
  info: () => request<SystemInfo>('/system/info')
}
