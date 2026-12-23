import { request, downloadFile } from './shared'

export interface CertificateAsset {
  id: number
  name: string
  remark: string
  source: 'upload' | 'generated'
  asset_type: 'certificate' | 'ca'
  format_type: 'pem'
  issuer_asset_id?: number
  issuer_name?: string
  common_name?: string
  subject?: string
  issuer?: string
  serial_number?: string
  not_before?: string
  not_after?: string
  dns_names?: string[]
  ip_addresses?: string[]
  key_present: boolean
  can_issue: boolean
  is_self_signed: boolean
  chain_length: number
  created_at: string
  updated_at: string
}

export interface CertificateAssetDeleteImpact {
  target: CertificateAsset
  affected_items: Array<{
    item: CertificateAsset
    depth: number
  }>
  requires_confirmation: boolean
  warning_message?: string
}

export type CertificateAssetDownloadMode = 'original' | 'single' | 'chain' | 'tree'

export interface CertificateAssetDownloadModeOption {
  mode: CertificateAssetDownloadMode
  default: boolean
}

export interface CertificateAssetDownloadChainItem {
  item: CertificateAsset
  depth: number
}

export interface CertificateAssetDownloadTreeItem {
  item: CertificateAsset
  parent_asset_id?: number
  depth: number
}

export interface CertificateAssetDownloadOptions {
  target: CertificateAsset
  modes: CertificateAssetDownloadModeOption[]
  chain_items?: CertificateAssetDownloadChainItem[]
  tree_items?: CertificateAssetDownloadTreeItem[]
}

export interface CertificateAssetPastePayload {
  name: string
  remark?: string
  crt: string
  key?: string
}

export type CertificateAssetGenerateKeyAlgorithm = 'ecdsa' | 'rsa' | 'ed25519'

export interface CertificateAssetGeneratePayload {
  name: string
  remark?: string
  asset_type: 'certificate' | 'ca'
  issuer_asset_id?: number
  common_name: string
  validity_days: number
  dns_names?: string[]
  ip_addresses?: string[]
  key_algorithm?: CertificateAssetGenerateKeyAlgorithm
  key_bits?: number
}

export const certificateAssetsApi = {
  list: () => request<{ items: CertificateAsset[] }>('/certificate-assets'),

  update: (id: number, data: { name: string; remark?: string }) =>
    request<{ item: CertificateAsset }>(`/certificate-assets/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(data)
    }),

  upload: (formData: FormData) => request<{ item: CertificateAsset }>('/certificate-assets/upload', {
    method: 'POST',
    body: formData,
    rawBody: true
  }),

  paste: (data: CertificateAssetPastePayload) => request<{ item: CertificateAsset }>('/certificate-assets/paste', {
    method: 'POST',
    body: JSON.stringify(data)
  }),

  generate: (data: CertificateAssetGeneratePayload) => request<{ item: CertificateAsset }>('/certificate-assets/generate', {
    method: 'POST',
    body: JSON.stringify(data)
  }),

  getDeleteImpact: (id: number) => request<CertificateAssetDeleteImpact>(`/certificate-assets/${id}/delete-impact`),

  delete: (id: number, cascade: boolean = false) => {
    const query = cascade ? '?cascade=true' : ''
    return request<{ deleted: boolean; deleted_ids: number[] }>(`/certificate-assets/${id}${query}`, {
      method: 'DELETE'
    })
  },

  getDownloadOptions: (id: number) => request<CertificateAssetDownloadOptions>(`/certificate-assets/${id}/download-options`),

  download: (id: number, params: {
    mode: CertificateAssetDownloadMode
    ancestor_id?: number
    asset_ids?: number[]
  }) => {
    const query = new URLSearchParams({ mode: params.mode })
    if (params.ancestor_id) {
      query.set('ancestor_id', String(params.ancestor_id))
    }
    if (params.asset_ids && params.asset_ids.length > 0) {
      params.asset_ids.forEach(assetId => query.append('asset_ids', String(assetId)))
    }

    return downloadFile(`/certificate-assets/${id}/download?${query.toString()}`, 'download')
  }
}
