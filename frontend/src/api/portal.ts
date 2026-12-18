import { apiFetch } from "./client"
import type { ApiDevice } from "./types"

export const myDevices = () => apiFetch<{ items: ApiDevice[]; next_cursor?: string }>("/me/devices")

