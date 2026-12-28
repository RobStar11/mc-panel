export class ApiError extends Error {
  readonly status: number
  readonly code: string

  constructor(status: number, code: string) {
    super(code)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

interface ApiGetOptions {
  allowStatus?: number[]
}

interface ApiPostOptions {
  csrfToken?: string | null
}

export async function apiGet<T>(path: string, options: ApiGetOptions = {}): Promise<T> {
  let response: Response
  try {
    response = await fetch(path, { headers: { Accept: 'application/json' } })
  } catch {
    throw new ApiError(0, 'network_error')
  }

  const allowed = options.allowStatus?.includes(response.status) ?? false
  if (!response.ok && !allowed) {
    throw await toApiError(response)
  }

  try {
    return (await response.json()) as T
  } catch {
    throw new ApiError(response.status, 'invalid_response')
  }
}

export async function apiPost<T>(
  path: string,
  body: unknown,
  options: ApiPostOptions = {},
): Promise<T> {
  const headers: Record<string, string> = {
    Accept: 'application/json',
    'Content-Type': 'application/json',
  }
  if (options.csrfToken) {
    headers['X-CSRF-Token'] = options.csrfToken
  }

  let response: Response
  try {
    response = await fetch(path, {
      method: 'POST',
      headers,
      body: JSON.stringify(body),
    })
  } catch {
    throw new ApiError(0, 'network_error')
  }

  if (!response.ok) {
    throw await toApiError(response)
  }
  if (response.status === 204) {
    return undefined as T
  }

  try {
    return (await response.json()) as T
  } catch {
    throw new ApiError(response.status, 'invalid_response')
  }
}

async function toApiError(response: Response): Promise<ApiError> {
  let code = 'http_error'
  try {
    const body = (await response.json()) as { error?: unknown }
    if (typeof body.error === 'string' && body.error !== '') {
      code = body.error
    }
  } catch {
    // Keep the generic code when the body is not JSON.
  }
  return new ApiError(response.status, code)
}
