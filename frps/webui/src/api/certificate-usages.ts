import { request, type ApiResponse } from './shared'

export type CertificateUsageType = 'webui_https' | 'frpc_tls'

export type CertificateBindingStatus = 'enabled' | 'warning' | 'broken'

export interface CertificateUsageBinding {
  asset_id: number
  asset_name: string
  status: CertificateBindingStatus
  status_reason?: string
  is_default: boolean
  effective_names: string[]
  dns_names: string[]
  ip_addresses: string[]
  not_after?: string
  resolved_chain_length: number
  created_at?: string
}

export interface CertificateUsage {
  usage_type: CertificateUsageType
  status: 'enabled' | 'unbound' | 'warning' | 'broken'
  bindings: CertificateUsageBinding[]
}

type UsageResponse = Omit<CertificateUsage, 'usage_type'> & { usage_type: string }

export const certificateUsagesApi = {
  list: async (): Promise<ApiResponse<{ items: CertificateUsage[] }>> => {
    const { data, ...result } = await request<{ items: UsageResponse[] }>('/settings/entry-certificates')
    if (!data) {
      return result
    }

    const usages = new Map<CertificateUsageType, CertificateUsage>()
    for (const item of data.items ?? []) {
      const type = item.usage_type
      if (type === 'webui_https' || type === 'frpc_tls') {
        usages.set(type, { ...item, usage_type: type })
      }
    }
    return { ...result, data: { items: Array.from(usages.values()) } }
  },

  add: (usageType: CertificateUsageType, assetID: number) =>
    request<{ item: CertificateUsage }>(`/settings/entry-certificates/${usageType}`, {
      method: 'POST',
      body: JSON.stringify({ asset_id: assetID })
    }),

  remove: (usageType: CertificateUsageType, assetID: number) =>
    request<{ item: CertificateUsage }>(`/settings/entry-certificates/${usageType}/${assetID}`, {
      method: 'DELETE'
    }),

  clear: (usageType: CertificateUsageType) =>
    request<{ item: CertificateUsage }>(`/settings/entry-certificates/${usageType}`, {
      method: 'DELETE'
    })
}
