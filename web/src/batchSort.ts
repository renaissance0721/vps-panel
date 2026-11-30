import { countryOptions } from './country'

export type SortCriterion = 'country' | 'name' | 'expiration' | 'traffic'
export type SortDirection = 'asc' | 'desc'
export type SortTarget = 'servers' | 'proxies' | 'relays' | 'published_nodes'

export const COUNTRY_ORDER_STORAGE_KEY = 'vps-panel:country-sort-order'
export const DEFAULT_COUNTRY_ORDER = ['HK', 'TW', 'JP', 'SG', 'KR', 'US', 'GB', 'DE', 'NL', 'FR', 'CA', 'AU']

const validCountryCodes = new Set(countryOptions.map((option) => option.value))
const countryZhNameMap = new Map(countryOptions.map((option) => [option.value, option.zhName]))

export function normalizeCountryOrder(codes: readonly string[]): string[] {
  const seen = new Set<string>()
  const result: string[] = []
  for (const raw of codes) {
    const code = raw.trim().toUpperCase()
    if (!code || seen.has(code) || !validCountryCodes.has(code)) continue
    seen.add(code)
    result.push(code)
  }
  return result
}

export function loadCountryOrder(): string[] {
  try {
    if (typeof localStorage === 'undefined') return [...DEFAULT_COUNTRY_ORDER]
    const raw = localStorage.getItem(COUNTRY_ORDER_STORAGE_KEY)
    if (!raw) return [...DEFAULT_COUNTRY_ORDER]
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed)) return [...DEFAULT_COUNTRY_ORDER]
    return normalizeCountryOrder(parsed.filter((item): item is string => typeof item === 'string'))
  } catch {
    return [...DEFAULT_COUNTRY_ORDER]
  }
}

export function saveCountryOrder(codes: readonly string[]): string[] {
  const normalized = normalizeCountryOrder(codes)
  try {
    if (typeof localStorage !== 'undefined') {
      localStorage.setItem(COUNTRY_ORDER_STORAGE_KEY, JSON.stringify(normalized))
    }
  } catch {
    // Ignore storage quota / private mode failures; in-memory order still works.
  }
  return normalized
}

export function countryDisplayName(code: string): string {
  const normalized = code.trim().toUpperCase()
  return countryZhNameMap.get(normalized) ?? normalized
}

export function compareNaturalName(left: string, right: string): number {
  return left.localeCompare(right, 'zh-CN', { numeric: true, sensitivity: 'base' })
}

export function sortIDsByCountry<T extends { id: number; name: string; countryCode: string }>(
  items: readonly T[],
  countryOrder: readonly string[],
): number[] {
  const rank = new Map<string, number>()
  normalizeCountryOrder(countryOrder).forEach((code, index) => rank.set(code, index))

  return [...items]
    .sort((left, right) => {
      const leftCode = left.countryCode.trim().toUpperCase()
      const rightCode = right.countryCode.trim().toUpperCase()
      const leftRank = leftCode ? (rank.get(leftCode) ?? Number.MAX_SAFE_INTEGER - 1) : Number.MAX_SAFE_INTEGER
      const rightRank = rightCode ? (rank.get(rightCode) ?? Number.MAX_SAFE_INTEGER - 1) : Number.MAX_SAFE_INTEGER
      if (leftRank !== rightRank) return leftRank - rightRank
      if (leftCode !== rightCode) {
        return compareNaturalName(countryDisplayName(leftCode), countryDisplayName(rightCode))
      }
      const byName = compareNaturalName(left.name, right.name)
      return byName !== 0 ? byName : left.id - right.id
    })
    .map((item) => item.id)
}

export function sortIDsByName<T extends { id: number; name: string }>(
  items: readonly T[],
  direction: SortDirection = 'asc',
): number[] {
  const sign = direction === 'desc' ? -1 : 1
  return [...items]
    .sort((left, right) => {
      const byName = compareNaturalName(left.name, right.name)
      return byName !== 0 ? byName * sign : left.id - right.id
    })
    .map((item) => item.id)
}

export function sortServerIDsByExpiration<T extends { id: number; name: string; expires_at: string | null }>(
  items: readonly T[],
  direction: SortDirection = 'asc',
): number[] {
  const sign = direction === 'desc' ? -1 : 1
  const parseExpiry = (value: string | null): number | null => {
    if (!value) return null
    const time = Date.parse(value)
    return Number.isFinite(time) ? time : null
  }
  return [...items]
    .sort((left, right) => {
      const leftTime = parseExpiry(left.expires_at)
      const rightTime = parseExpiry(right.expires_at)
      if (leftTime === null && rightTime === null) {
        const byName = compareNaturalName(left.name, right.name)
        return byName !== 0 ? byName : left.id - right.id
      }
      if (leftTime === null) return 1
      if (rightTime === null) return -1
      if (leftTime !== rightTime) return (leftTime - rightTime) * sign
      const byName = compareNaturalName(left.name, right.name)
      return byName !== 0 ? byName : left.id - right.id
    })
    .map((item) => item.id)
}

export function sortServerIDsByTraffic<T extends {
  id: number
  name: string
  traffic_used_bytes: number
  monthly_traffic_limit_bytes: number | null
}>(
  items: readonly T[],
  direction: SortDirection = 'desc',
): number[] {
  const sign = direction === 'asc' ? 1 : -1
  return [...items]
    .sort((left, right) => {
      const leftLimit = left.monthly_traffic_limit_bytes && left.monthly_traffic_limit_bytes > 0 ? left.monthly_traffic_limit_bytes : null
      const rightLimit = right.monthly_traffic_limit_bytes && right.monthly_traffic_limit_bytes > 0 ? right.monthly_traffic_limit_bytes : null
      const leftRatio = leftLimit !== null ? left.traffic_used_bytes / leftLimit : null
      const rightRatio = rightLimit !== null ? right.traffic_used_bytes / rightLimit : null
      if (leftRatio !== null && rightRatio !== null && leftRatio !== rightRatio) {
        return (leftRatio - rightRatio) * sign
      }
      if (leftRatio !== null && rightRatio === null) return -1
      if (leftRatio === null && rightRatio !== null) return 1
      if (left.traffic_used_bytes !== right.traffic_used_bytes) {
        return (left.traffic_used_bytes - right.traffic_used_bytes) * sign
      }
      const byName = compareNaturalName(left.name, right.name)
      return byName !== 0 ? byName : left.id - right.id
    })
    .map((item) => item.id)
}

export function planReorderSteps(
  currentIDs: readonly number[],
  targetIDs: readonly number[],
): Array<{ id: number; direction: 'up' | 'down' }> {
  if (currentIDs.length !== targetIDs.length) return []
  const working = [...currentIDs]
  const steps: Array<{ id: number; direction: 'up' | 'down' }> = []
  for (let targetIndex = 0; targetIndex < targetIDs.length; targetIndex++) {
    const id = targetIDs[targetIndex]!
    const currentIndex = working.indexOf(id)
    if (currentIndex < 0) return []
    for (let pos = currentIndex; pos > targetIndex; pos--) {
      working[pos] = working[pos - 1]!
      working[pos - 1] = id
      steps.push({ id, direction: 'up' })
    }
  }
  return steps
}
