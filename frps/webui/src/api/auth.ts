import { request } from './shared'

export const authApi = {
  state: () => request<{ initialized: boolean; authenticated: boolean; expires_at?: string }>('/auth/state'),

  init: (keyHash: string) => request<{ initialized: boolean }>('/auth/init', {
    method: 'POST',
    body: JSON.stringify({ key_hash: keyHash })
  }),

  challenge: () => request<{ challenge_id: string; salt: string; expires_at: string }>('/auth/challenge', {
    method: 'POST'
  }),

  login: (challengeId: string, proof: string) => request<{ initialized: boolean; authenticated: boolean; expires_at: string }>('/auth/login', {
    method: 'POST',
    body: JSON.stringify({ challenge_id: challengeId, proof })
  }),

  takeover: (pendingLoginTicket: string, observedGeneration: number) => request<{ initialized: boolean; authenticated: boolean; expires_at: string }>('/auth/takeover', {
    method: 'POST',
    body: JSON.stringify({ pending_login_ticket: pendingLoginTicket, observed_generation: observedGeneration })
  }),

  logout: () => request<{ initialized: boolean; authenticated: boolean; logged_out: boolean }>('/auth/logout', {
    method: 'POST'
  }),

  session: () => request<{ initialized: boolean; authenticated: boolean; expires_at: string }>('/auth/session')
}
