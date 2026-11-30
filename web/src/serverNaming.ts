import { countryOptions } from './country'

export const SERVER_NAMING_TEMPLATE_KEY = 'vps-panel:server-naming-template'
export const DEFAULT_SERVER_NAMING_TEMPLATE = '{region} | {vendor}'

export const SERVER_NAMING_PRESETS: Array<{ label: string; template: string }> = [
  { label: '地区 | 商家', template: '{region} | {vendor}' },
  { label: '代码 商家', template: '{code} {vendor}' },
  { label: '地区 商家', template: '{region} {vendor}' },
  { label: '仅商家', template: '{vendor}' },
]

const countryZhNameMap = new Map(countryOptions.map((option) => [option.value, option.zhName]))

export function loadServerNamingTemplate(): string {
  try {
    if (typeof localStorage === 'undefined') return DEFAULT_SERVER_NAMING_TEMPLATE
    const saved = localStorage.getItem(SERVER_NAMING_TEMPLATE_KEY)?.trim()
    return saved || DEFAULT_SERVER_NAMING_TEMPLATE
  } catch {
    return DEFAULT_SERVER_NAMING_TEMPLATE
  }
}

export function saveServerNamingTemplate(template: string): string {
  const normalized = template.trim() || DEFAULT_SERVER_NAMING_TEMPLATE
  try {
    if (typeof localStorage !== 'undefined') {
      localStorage.setItem(SERVER_NAMING_TEMPLATE_KEY, normalized)
    }
  } catch {
    // Ignore storage errors in private mode / SSR.
  }
  return normalized
}

export function formatServerName(template: string, countryCode: string | null | undefined, vendor: string): string {
  const code = (countryCode ?? '').trim().toUpperCase()
  const region = code ? (countryZhNameMap.get(code) ?? code) : ''
  const cleanVendor = vendor.trim()
  const tpl = template.trim() || DEFAULT_SERVER_NAMING_TEMPLATE

  const rendered = tpl
    .replaceAll('{region}', region)
    .replaceAll('{code}', code)
    .replaceAll('{vendor}', cleanVendor)
    // Collapse duplicate spaces and strip dangling separators when one side is empty.
    .replace(/\s+/g, ' ')
    .replace(/^[\s|\-·/]+|[\s|\-·/]+$/g, '')
    .replace(/\s*[|\-·/]\s*[|\-·/]\s*/g, ' | ')
    .trim()

  return rendered
}
