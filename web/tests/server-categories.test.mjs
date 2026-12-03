import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createSSRApp, reactive } from 'vue'
import { renderToString } from 'vue/server-renderer'

let loader, Monitor, List, api
before(async () => {
  loader = await createServer({ configFile: false, root: fileURLToPath(new URL('..', import.meta.url)), plugins: [vue()], resolve: { alias: { 'naive-ui': fileURLToPath(new URL('./helpers/ui-stubs.mjs', import.meta.url)) } }, server: { middlewareMode: true, watch: null, hmr: false, ws: false }, optimizeDeps: { noDiscovery: true, include: [] } })
  ;({ default: Monitor } = await loader.ssrLoadModule('/src/views/MonitorView.vue'))
  ;({ default: List } = await loader.ssrLoadModule('/src/components/server/ServerList.vue'))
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
  await api.listServerCategories(); await api.createServerCategory('A'); await api.renameServerCategory(4, 'B'); await api.deleteServerCategory(4)
  assert.deepEqual(requests, [['/api/server-categories', 'GET', undefined], ['/api/server-categories', 'POST', '{"name":"A"}'], ['/api/server-categories/4', 'PATCH', '{"name":"B"}'], ['/api/server-categories/4', 'DELETE', undefined]])
})
