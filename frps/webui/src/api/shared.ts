import { API_BASE } from '@/runtime/basePath'

export interface ApiResponse<T = unknown> {
  data?: T
  error?: string
  errorCode?: string
  details?: unknown
}

export async function request<T>(
  path: string,
  options?: RequestInit & { rawBody?: boolean }
): Promise<ApiResponse<T>> {
  try {
    const { rawBody, headers: requestHeaders, ...fetchOptions } = options || {}
    const headers = new Headers(requestHeaders)
    if (!rawBody && !headers.has('Content-Type')) {
      headers.set('Content-Type', 'application/json')
    }

    const response = await fetch(`${API_BASE}${path}`, {
      credentials: 'include',
      headers,
      ...fetchOptions
    })

    if (!response.ok) {
      const contentType = response.headers.get('content-type') || ''
      if (contentType.includes('application/json')) {
        const payload = await response.json().catch(() => null) as {
          error?: string
          error_code?: string
          details?: unknown
        } | null
        if (payload) {
          return {
            error: payload.error || response.statusText || '请求失败',
            errorCode: payload.error_code,
            details: payload.details
          }
        }

        return { error: response.statusText || '请求失败' }
      }

      const error = await response.text()
      return { error: error || response.statusText || '请求失败' }
    }

    if (response.status === 204) {
      return {}
    }

    const contentType = response.headers.get('content-type') || ''
    if (!contentType.includes('application/json')) {
      return {}
    }

    const data = await response.json()
    return { data }
  } catch (err) {
    return { error: String(err) }
  }
}

function parseContentDispositionFileName(contentDisposition: string | null): string | null {
  if (!contentDisposition) {
    return null
  }

  const encodedMatch = contentDisposition.match(/filename\*\s*=\s*UTF-8''([^;]+)/i)
  if (encodedMatch?.[1]) {
    try {
      return decodeURIComponent(encodedMatch[1])
    } catch {
      return encodedMatch[1]
    }
  }

  const plainMatch = contentDisposition.match(/filename\s*=\s*"([^"]+)"|filename\s*=\s*([^;]+)/i)
  if (!plainMatch) {
    return null
  }

  return plainMatch[1] || plainMatch[2]?.trim() || null
}

export async function downloadFile(path: string, fallbackName: string): Promise<ApiResponse<true>> {
  try {
    const response = await fetch(API_BASE + path, { credentials: 'include' })
    if (!response.ok) {
      const payload = response.headers.get('content-type')?.includes('application/json')
        ? await response.json().catch(() => null)
        : null
      return { error: payload?.error || response.statusText || '下载失败' }
    }

    const link = document.createElement('a')
    link.download = parseContentDispositionFileName(response.headers.get('content-disposition')) || fallbackName
    const url = URL.createObjectURL(await response.blob())
    try {
      link.href = url
      document.body.appendChild(link)
      link.click()
      return { data: true }
    } finally {
      link.remove()
      URL.revokeObjectURL(url)
    }
  } catch (err) {
    return { error: String(err) }
  }
}
