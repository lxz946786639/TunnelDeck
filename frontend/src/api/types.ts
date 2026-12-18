export type ApiUser = {
  id: string
  username: string
  display_name: string
  role: "admin" | "user"
  account_type: "long" | "temp"
  state: string
  valid_from?: string
  valid_until?: string
  temporary: boolean
  note: string
  must_change_password: boolean
  created_at: string
  updated_at: string
}

export type ApiDevice = {
  id: string
  user_id?: string
  name: string
  platform: string
  current_cn?: string
  state: string
  note: string
  config_ready: boolean
  last_seen_at?: string
  created_at: string
  policy_revision_id?: string
}

export type ApiAuditEvent = {
  id: string
  actor_id?: string
  actor: string
  action: string
  target_type: string
  target_id?: string
  request_id: string
  source: string
  result: string
  diff?: Record<string, unknown>
  created_at: string
}

export type ApiOperationStep = {
  index: number
  name: string
  state: string
  started_at?: string
  finished_at?: string
  detail?: string
  result?: unknown
}

export type ApiOperation = {
  id: string
  type: string
  target_type: string
  target_id?: string
  state: string
  request_id: string
  current_step: number
  attempts: number
  error_code?: string
  error_message?: string
  result?: unknown
  created_at: string
  updated_at: string
  steps?: ApiOperationStep[]
}

export type ApiError = {
  error: {
    code: string
    message: string
    request_id: string
    details?: Record<string, unknown>
  }
}

