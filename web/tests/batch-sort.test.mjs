import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import { createServer } from 'vite'

let loader
let batchSort
let serverNaming

before(async () => {
  loader = await createServer({
    root: new URL('..', import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1'),
    server: { middlewareMode: true, hmr: false },
    appType: 'custom',
    logLevel: 'error',
  })
  batchSort = await loader.ssrLoadModule('/src/batchSort.ts')
  serverNaming = await loader.ssrLoadModule('/src/serverNaming.ts')
})

after(async () => {
  await loader?.close()
})

test('自定义国家顺序支持冷门国家（如塞舌尔 SC）并自动去重与过滤无效代码', () => {
  assert.deepEqual(batchSort.normalizeCountryOrder(['sc', 'jp', 'SC', 'INVALID', ' hk ']), ['SC', 'JP', 'HK'])
  assert.equal(batchSort.countryDisplayName('SC'), '塞舌尔')
})

test('按国家排序遵循自定义顺序，未列国家随后，未识别排最后，同国家按自然名称兜底', () => {
  const items = [
    { id: 1, name: '节点 10', countryCode: 'JP' },
    { id: 2, name: '未识别节点', countryCode: '' },
    { id: 3, name: '塞舌尔 01', countryCode: 'SC' },
    { id: 4, name: '节点 2', countryCode: 'JP' },
    { id: 5, name: '德国 01', countryCode: 'DE' },
    { id: 6, name: '香港 01', countryCode: 'HK' },
  ]
  assert.deepEqual(batchSort.sortIDsByCountry(items, ['SC', 'JP']), [3, 4, 1, 5, 6, 2])
})

test('按名称自然排序支持正序和倒序', () => {
  const items = [
    { id: 1, name: 'US 10' },
    { id: 2, name: 'US 2' },
    { id: 3, name: 'HK 1' },
  ]
  assert.deepEqual(batchSort.sortIDsByName(items, 'asc'), [3, 2, 1])
  assert.deepEqual(batchSort.sortIDsByName(items, 'desc'), [1, 2, 3])
})

test('按到期时间排序即将到期优先，不限始终排最后', () => {
  const servers = [
    { id: 1, name: '永久机', expires_at: null },
    { id: 2, name: '下月到期', expires_at: '2026-12-30T00:00:00Z' },
    { id: 3, name: '明天到期', expires_at: '2026-12-01T00:00:00Z' },
  ]
  assert.deepEqual(batchSort.sortServerIDsByExpiration(servers, 'asc'), [3, 2, 1])
  assert.deepEqual(batchSort.sortServerIDsByExpiration(servers, 'desc'), [2, 3, 1])
})

test('按流量使用排序优先按使用率，无额度服务器按已用字节跟在后面', () => {
  const servers = [
    { id: 1, name: '不限低用', traffic_used_bytes: 100, monthly_traffic_limit_bytes: null },
    { id: 2, name: '限额20%', traffic_used_bytes: 200, monthly_traffic_limit_bytes: 1000 },
    { id: 3, name: '限额80%', traffic_used_bytes: 80, monthly_traffic_limit_bytes: 100 },
    { id: 4, name: '不限高用', traffic_used_bytes: 5000, monthly_traffic_limit_bytes: null },
  ]
  assert.deepEqual(batchSort.sortServerIDsByTraffic(servers, 'desc'), [3, 2, 4, 1])
  assert.deepEqual(batchSort.sortServerIDsByTraffic(servers, 'asc'), [2, 3, 1, 4])
})

test('planReorderSteps 生成精确相邻上移步骤且已有序时返回空', () => {
  assert.deepEqual(batchSort.planReorderSteps([1, 2, 3], [1, 2, 3]), [])
  const current = [10, 20, 30, 40, 50]
  const target = [40, 20, 50, 10, 30]
  const steps = batchSort.planReorderSteps(current, target)
  const simulated = [...current]
  for (const step of steps) {
    const idx = simulated.indexOf(step.id)
    assert.ok(idx > 0 && step.direction === 'up')
    ;[simulated[idx - 1], simulated[idx]] = [simulated[idx], simulated[idx - 1]]
  }
  assert.deepEqual(simulated, target)
})

test('服务器一键命名支持自定义模板、冷门地区并自动清理缺省分隔符', () => {
  assert.equal(serverNaming.formatServerName('{region} | {vendor}', 'JP', 'AWS'), '日本 | AWS')
  assert.equal(serverNaming.formatServerName('[{code}] {region}-{vendor}', 'SC', 'RackNerd'), '[SC] 塞舌尔-RackNerd')
  assert.equal(serverNaming.formatServerName('{region} | {vendor}', null, 'DMIT'), 'DMIT')
  assert.equal(serverNaming.formatServerName('{region} | {vendor}', 'HK', ''), '香港')
})
