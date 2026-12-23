import { request, type ApiResponse } from './shared'
import { tunnelsApi } from './tunnels'

export type RatePolicyMode = 'independent' | 'shared'
export type RatePolicyUnit = 'K' | 'M' | 'G'

interface RatePolicyWire {
  id: number
  name: string
  mode: RatePolicyMode
  downlink_bps: number
  uplink_bps: number
  binding_count: number
  created_at: string
  updated_at: string
}

interface RatePolicyBindingWire {
  id: number
  rate_policy_id: number
  tunnel_id: number
  group_id: number
  group_name: string
  tunnel_name: string
  protocol: 'tcp' | 'udp'
  remote_type: 'single' | 'range'
  remote_start: number
  remote_end: number
  created_at: string
  updated_at: string
}

export interface RatePolicy extends RatePolicyPayload {
  id: number
  tunnel_count: number
  created_at: string
  updated_at: string
}

export interface RatePolicyPayload {
  name: string
  mode: RatePolicyMode
  downlink_value: number
  downlink_unit: RatePolicyUnit
  uplink_value: number
  uplink_unit: RatePolicyUnit
}

export interface TunnelBinding {
  id: number
  group_id: number
  group_name: string
  name: string
  protocol: 'tcp' | 'udp'
  remote_start: number
  remote_end: number
  rate_policy_id?: number
  rate_policy_name?: string
}

const ratePolicyUnitFactors: Record<RatePolicyUnit, number> = {
  K: 1_000,
  M: 1_000_000,
  G: 1_000_000_000
}

function pickRatePolicyUnit(bps: number): RatePolicyUnit {
  if (bps >= ratePolicyUnitFactors.G && bps % ratePolicyUnitFactors.G === 0) {
    return 'G'
  }
  if (bps >= ratePolicyUnitFactors.M && bps % ratePolicyUnitFactors.M === 0) {
    return 'M'
  }
  return 'K'
}

function normalizeRatePolicyItem(item: RatePolicyWire): RatePolicy {
  const downlinkUnit = pickRatePolicyUnit(item.downlink_bps)
  const uplinkUnit = pickRatePolicyUnit(item.uplink_bps)

  return {
    id: item.id,
    name: item.name,
    mode: item.mode,
    downlink_value: item.downlink_bps / ratePolicyUnitFactors[downlinkUnit],
    downlink_unit: downlinkUnit,
    uplink_value: item.uplink_bps / ratePolicyUnitFactors[uplinkUnit],
    uplink_unit: uplinkUnit,
    tunnel_count: item.binding_count,
    created_at: item.created_at,
    updated_at: item.updated_at
  }
}

function normalizeTunnelBindingItem(item: RatePolicyBindingWire): TunnelBinding {
  return {
    id: item.tunnel_id,
    group_id: item.group_id,
    group_name: item.group_name,
    name: item.tunnel_name,
    protocol: item.protocol,
    remote_start: item.remote_start,
    remote_end: item.remote_end,
    rate_policy_id: item.rate_policy_id
  }
}

function serializeRatePolicyPayload(data: RatePolicyPayload) {
  return {
    name: data.name,
    mode: data.mode,
    downlink: {
      value: data.downlink_value,
      unit: data.downlink_unit
    },
    uplink: {
      value: data.uplink_value,
      unit: data.uplink_unit
    }
  }
}

async function listRatePolicyBindingMap(policies: RatePolicy[]): Promise<ApiResponse<Map<number, { policy_id: number; policy_name: string }>>> {
  if (policies.length === 0) {
    return { data: new Map() }
  }

  const results = await Promise.all(
    policies.map(async (policy) => {
      const response = await request<{ items: RatePolicyBindingWire[] }>(`/rate-policies/${policy.id}/bindings`)
      return { policy, response }
    })
  )

  const bindingMap = new Map<number, { policy_id: number; policy_name: string }>()
  for (const { policy, response } of results) {
    if (response.error) {
      return { error: response.error, errorCode: response.errorCode, details: response.details }
    }

    for (const item of response.data?.items ?? []) {
      bindingMap.set(item.tunnel_id, {
        policy_id: policy.id,
        policy_name: policy.name
      })
    }
  }

  return { data: bindingMap }
}

async function savePolicy(path: string, method: 'POST' | 'PATCH', data: RatePolicyPayload) {
  const result = await request<{ item: RatePolicyWire }>(path, {
    method,
    body: JSON.stringify(serializeRatePolicyPayload(data))
  })
  if (result.error) {
    return { error: result.error, errorCode: result.errorCode, details: result.details }
  }
  return {
    data: result.data?.item
      ? { item: normalizeRatePolicyItem(result.data.item) }
      : undefined
  } satisfies ApiResponse<{ item: RatePolicy }>
}

async function requestBindings(id: number, options?: RequestInit) {
  const result = await request<{ items: RatePolicyBindingWire[] }>(`/rate-policies/${id}/bindings`, options)
  if (result.error) {
    return { error: result.error, errorCode: result.errorCode, details: result.details }
  }
  return {
    data: {
      items: (result.data?.items ?? []).map(normalizeTunnelBindingItem)
    }
  } satisfies ApiResponse<{ items: TunnelBinding[] }>
}

export const ratePoliciesApi = {
  list: async () => {
    const result = await request<{ items: RatePolicyWire[] }>('/rate-policies')
    if (result.error) {
      return { error: result.error, errorCode: result.errorCode, details: result.details }
    }
    return {
      data: {
        items: (result.data?.items ?? []).map(normalizeRatePolicyItem)
      }
    } satisfies ApiResponse<{ items: RatePolicy[] }>
  },

  create: (data: RatePolicyPayload) => savePolicy('/rate-policies', 'POST', data),

  update: (id: number, data: RatePolicyPayload) => savePolicy(`/rate-policies/${id}`, 'PATCH', data),

  delete: (id: number) => request(`/rate-policies/${id}`, { method: 'DELETE' }),

  getTunnels: (id: number) => requestBindings(id),

  syncBindings: (policyId: number, tunnelIds: number[]) => requestBindings(policyId, {
    method: 'PUT',
    body: JSON.stringify({ tunnel_ids: tunnelIds })
  })
}

export const bindableTunnelsApi = {
  list: async (policies?: RatePolicy[]): Promise<ApiResponse<{ items: TunnelBinding[] }>> => {
    const tunnelsResult = await tunnelsApi.list()
    if (tunnelsResult.error) {
      return { error: tunnelsResult.error, errorCode: tunnelsResult.errorCode, details: tunnelsResult.details }
    }

    let policyItems = policies
    if (!policyItems) {
      const policiesResult = await ratePoliciesApi.list()
      if (policiesResult.error) {
        return { error: policiesResult.error, errorCode: policiesResult.errorCode, details: policiesResult.details }
      }
      policyItems = policiesResult.data?.items ?? []
    }

    const bindingMapResult = await listRatePolicyBindingMap(policyItems)
    if (bindingMapResult.error) {
      return {
        error: bindingMapResult.error,
        errorCode: bindingMapResult.errorCode,
        details: bindingMapResult.details
      }
    }

    const bindingMap = bindingMapResult.data ?? new Map()
    const items = (tunnelsResult.data?.items ?? [])
      .filter(tunnel => tunnel.remote_type === 'single' && (tunnel.protocol === 'tcp' || tunnel.protocol === 'udp'))
      .map((tunnel) => {
        const binding = bindingMap.get(tunnel.id)
        return {
          id: tunnel.id,
          group_id: tunnel.group_id,
          group_name: tunnel.group_name,
          name: tunnel.name,
          protocol: tunnel.protocol,
          remote_start: tunnel.remote_start,
          remote_end: tunnel.remote_end,
          rate_policy_id: binding?.policy_id,
          rate_policy_name: binding?.policy_name
        } satisfies TunnelBinding
      })
      .sort((left, right) => {
        const groupDiff = left.group_name.localeCompare(right.group_name)
        if (groupDiff !== 0) {
          return groupDiff
        }
        return left.name.localeCompare(right.name)
      })

    return { data: { items } }
  }
}
