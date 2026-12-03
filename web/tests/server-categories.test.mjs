import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createSSRApp, reactive } from 'vue'
import { renderToString } from 'vue/server-renderer'

let loader, Monitor, MonitorCard, List, Tags, Manager, api
before(async () => {
  loader = await createServer({ configFile: false, root: fileURLToPath(new URL('..', import.meta.url)), plugins: [vue()], resolve: { alias: { 'naive-ui': fileURLToPath(new URL('./helpers/ui-stubs.mjs', import.meta.url)) } }, server: { middlewareMode: true, watch: null, hmr: false, ws: false }, optimizeDeps: { noDiscovery: true, include: [] } })
  ;({ default: Monitor } = await loader.ssrLoadModule('/src/views/MonitorView.vue'))
  ;({ default: MonitorCard } = await loader.ssrLoadModule('/src/components/monitor/MonitorCard.vue'))
  ;({ default: List } = await loader.ssrLoadModule('/src/components/server/ServerList.vue'))
  ;({ default: Tags } = await loader.ssrLoadModule('/src/components/server/ServerCategoryTags.vue'))
  ;({ default: Manager } = await loader.ssrLoadModule('/src/components/server/ServerCategoryManager.vue'))
  api = await loader.ssrLoadModule('/src/api/serverCategories.ts')
})
after(async () => { await loader?.close() })

const categories = [{ id: 1, name: '亚洲' }, { id: 2, name: '欧洲' }]
const servers = [
  { id: 1, name: 'one', category_ids: [1, 2], status: 'online', metrics: null, system_info: null },
  { id: 2, name: 'two', category_ids: [], status: 'offline', metrics: null, system_info: null },
]
async function bindingsOf(component, props) {
  const original = component.setup; let bindings
  component.setup = (p, context) => { bindings = original(p, context); return bindings }
  try { await renderToString(createSSRApp(component, props)); return bindings } finally { component.setup = original }
}

test('探针分类筛选与搜索、状态叠加，未分类独立匹配', async () => {
  const b = await bindingsOf(Monitor, { servers, categories })
  b.categoryFilter.value = 1
  assert.deepEqual(b.visibleServers.value.map(s => s.id), [1])
  b.status.value = 'offline'; assert.equal(b.visibleServers.value.length, 0)
  b.categoryFilter.value = 'uncategorized'; assert.deepEqual(b.visibleServers.value.map(s => s.id), [2])
  b.search.value = 'one'; assert.equal(b.visibleServers.value.length, 0)
})

test('服务器分类筛选限制拖拽并保留全局顺序', async () => {
  const model = reactive({ servers, archivedServers: [], serverListMode: 'active', serverReorderingID: null, submitting: false, visibilityLabel: () => '', statusType: () => 'default', statusLabel: () => '', trafficWarningLevel: () => '', trafficUsageLabel: () => '', formatServerExpiration: () => '', renewalPeriodLabel: () => '', formatTime: () => '' })
  const b = await bindingsOf(List, { model, categories })
  b.categoryFilter.value = 1; assert.deepEqual(b.filteredServers.value.map(s => s.id), [1])
  b.startDrag({ dataTransfer: {} }, 1, false); assert.equal(b.draggedID.value, null)
  b.categoryFilter.value = 'uncategorized'; assert.deepEqual(b.filteredServers.value.map(s => s.id), [2])
  assert.deepEqual(servers.map(s => s.id), [1, 2])
})

test('分类 API 使用预期方法、路径和请求体', async t => {
  const requests = []
  t.mock.method(globalThis, 'fetch', async (url, options) => { requests.push([url, options.method ?? 'GET', options.body]); return new Response(JSON.stringify({ categories: [] }), { status: 200 }) })
  await api.listServerCategories(); await api.createServerCategory('A'); await api.renameServerCategory(4, 'B'); await api.reorderServerCategories([2, 1]); await api.deleteServerCategory(4)
  assert.deepEqual(requests, [
    ['/api/server-categories', 'GET', undefined],
    ['/api/server-categories', 'POST', '{"name":"A"}'],
    ['/api/server-categories/4', 'PATCH', '{"name":"B"}'],
    ['/api/server-categories/order', 'PUT', '{"category_ids":[2,1]}'],
    ['/api/server-categories/4', 'DELETE', undefined],
  ])
})

test('探针卡片直接显示全部标签不折叠下拉，分类管理支持拖拽排序', async () => {
  const fourCategories = [
    { id: 1, name: '中转鸡' },
    { id: 2, name: '落地鸡' },
    { id: 3, name: '项目鸡' },
    { id: 4, name: '玩具鸡' },
  ]
  const cardHtml = await renderToString(createSSRApp(MonitorCard, {
    server: { id: 1, name: 'US Centrix02', category_ids: [1, 2, 3, 4], status: 'online', metrics: null, system_info: null },
    categories: fourCategories,
  }))
  assert.match(cardHtml, /中转鸡/)
  assert.match(cardHtml, /落地鸡/)
  assert.match(cardHtml, /项目鸡/)
  assert.match(cardHtml, /玩具鸡/)
  assert.doesNotMatch(cardHtml, /category-tags-more/)

  const managerHtml = await renderToString(createSSRApp(Manager, {
    show: true,
    categories: fourCategories,
    servers,
  }))
  assert.match(managerHtml, /drag-handle/)
  assert.match(managerHtml, /拖动分类排序/)
})

test('标签列每行最多 4 个固定槽位，超过 4 个通过下拉窗口展开全部标签', async () => {
  const fiveCategories = [
    { id: 1, name: '中转鸡' },
    { id: 2, name: '落地鸡' },
    { id: 3, name: '备份鸡' },
    { id: 4, name: '玩具鸡' },
    { id: 5, name: '项目鸡' },
  ]
  const emptyHtml = await renderToString(createSSRApp(Tags, { ids: [], categories: fiveCategories, limit: 4, grid: true, emptyText: '—' }))
  assert.match(emptyHtml, /—/)

  const fourHtml = await renderToString(createSSRApp(Tags, { ids: [1, 2, 3, 4], categories: fiveCategories, limit: 4, grid: true }))
  assert.match(fourHtml, /category-tags--grid/)
  assert.match(fourHtml, /中转鸡/)
  assert.match(fourHtml, /落地鸡/)
  assert.match(fourHtml, /备份鸡/)
  assert.match(fourHtml, /玩具鸡/)
  assert.doesNotMatch(fourHtml, /category-tags-more/)

  const fiveHtml = await renderToString(createSSRApp(Tags, { ids: [1, 2, 3, 4, 5], categories: fiveCategories, limit: 4, grid: true }))
  assert.match(fiveHtml, /category-tags-more/)
  assert.match(fiveHtml, /\+2/)
  assert.match(fiveHtml, /全部标签（5）/)
  assert.match(fiveHtml, /项目鸡/)
})

test('服务器列表包含独立标签列与固定列宽，不显示所有者、公开私有和列宽拖拽', async () => {
  const model = reactive({ servers, archivedServers: [], serverListMode: 'active', serverReorderingID: null, submitting: false, visibilityLabel: () => '公开', statusType: () => 'default', statusLabel: () => '在线', trafficWarningLevel: () => '', trafficUsageLabel: () => '0 / 不限', formatServerExpiration: () => '不限', renewalPeriodLabel: () => '', formatTime: () => '' })
  const html = await renderToString(createSSRApp(List, { model, categories }))
  assert.match(html, /fixed-list-table/)
  assert.match(html, /<colgroup>/)
  assert.match(html, /<th>标签<\/th>/)
  assert.match(html, /server-tags-cell/)
  assert.doesNotMatch(html, /col-resizer/)
  assert.doesNotMatch(html, /<th>所有者<\/th>/)
  assert.doesNotMatch(html, />公开</)
})
