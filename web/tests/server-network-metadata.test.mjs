import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createServer } from 'vite'
import vue from '@vitejs/plugin-vue'
import { createSSRApp, effectScope, reactive, ref } from 'vue'
import { renderToString } from 'vue/server-renderer'

let loader, Detail, Form, useServers
before(async () => {
  loader = await createServer({
    configFile: false, root: fileURLToPath(new URL('..', import.meta.url)), plugins: [vue()],
    resolve: { alias: { 'naive-ui': fileURLToPath(new URL('./helpers/ui-stubs.mjs', import.meta.url)) } },
    server: { middlewareMode: true, watch: null, hmr: false, ws: false }, optimizeDeps: { noDiscovery: true, include: [] },
  })
  ;({ default: Detail } = await loader.ssrLoadModule('/src/components/server/ServerDetail.vue'))
  ;({ default: Form } = await loader.ssrLoadModule('/src/components/server/ServerBasicInfoForm.vue'))
  ;({ useServers } = await loader.ssrLoadModule('/src/composables/useServers.ts'))
})
after(async () => { await loader?.close() })

function server(overrides = {}) {
  return {
    id: 1, name: 'metadata', bandwidth_mbps: null, network_stack: null,
    bound_domain_ipv4: '', bound_domain_ipv6: '', owner_user_id: null, owner_username: '',
    status: 'online', visibility: 'public', access_user_ids: [], outbound_preference: 'auto', block_china_inbound: false,
    desired_state_version: 1, decommission_status: '', expires_at: null, renewal_period_months: null, auto_renew: false,
    last_seen_at: null, created_at: '2026-10-01T00:00:00Z', updated_at: '2026-10-01T00:00:00Z',
    system_info: { ipv4: ['198.51.100.1'], ipv6: ['2606:4700::1111'], public_ipv4: '198.51.100.1', public_ipv6: '2606:4700::1111' },
    metrics: null, monthly_traffic_limit_bytes: null, traffic_count_mode: 'single', traffic_used_bytes: 0, traffic_reset_day: 1, traffic_reset_time: '00:00',
    agent_implementation: 'third-party', agent_api_version: 1, agent_version_status: 'up_to_date',
    agent_capabilities: ['outbound_preference', 'firewall.cn_block'], agent_applied_config_version: 1, agent_config_sync_status: 'success', agent_config_sync_error: '',
    ...overrides,
  }
}

function setup(t, record = server()) {
  const scope = effectScope()
  t.after(() => scope.stop())
  const model = reactive(scope.run(() => useServers(ref({ authenticated: true, user: { id: 1, role: 'admin' } }), ref([]), ref(null), ref(false), ref(''), async action => action())))
  model.selectedServer = record
  model.servers = [record]
  model.serverModalOpen = true
  return model
}

const render = (component, model) => renderToString(createSSRApp(component, { model }))
const buttons = html => [...html.matchAll(/<button\b([^>]*)>([^<]*)<\/button>/g)].map(([, attributes, label]) => ({ attributes, label: label.trim() }))

test('基本信息展示带宽和网络栈，出入站使用同一宽区域', async t => {
  const model = setup(t)
  let html = await render(Detail, model)
  assert.match(html, /<dt>带宽<\/dt><dd>未设置<\/dd>/)
  assert.match(html, /<dt>网络栈<\/dt><dd>未设置<\/dd>/)
  for (const [value, label] of [['ipv4', 'IPv4 单栈'], ['ipv6', 'IPv6 单栈'], ['dual', 'IPv4 + IPv6 双栈']]) {
    model.selectedServer.network_stack = value
    model.selectedServer.bandwidth_mbps = 500
    html = await render(Detail, model)
    assert.ok(html.includes(label))
    assert.match(html, /<dt>带宽<\/dt><dd>500 Mbps<\/dd>/)
    assert.doesNotMatch(html, /<dt>IPv6 状态<\/dt>/)
  }
  const sections = html.split(/<section class="server-detail-section[^>]*>/).slice(1)
  assert.equal(sections.filter(section => section.includes('出入站管理')).length, 1)
  assert.ok(!sections[0].includes('当前出站'))
  const management = sections.find(section => section.includes('出入站管理'))
  for (const label of ['出站', '当前出站策略', '系统默认', '优先 IPv4', '优先 IPv6', '入站', '中国 IP 入站限制', 'SSH 和其他服务不受影响']) assert.ok(management.includes(label), label)
  assert.doesNotMatch(html, /<h3[^>]*>中国 IP 入站限制<\/h3>/)
})

test('基本信息表单回填分类并通过 PATCH 替换和清空', async t => {
  const model = setup(t, server({ category_ids: [1, 2] }))
  let stored = model.selectedServer
  const bodies = []
  t.mock.method(globalThis, 'fetch', async (url, options = {}) => {
    if (options.method === 'PATCH') {
      const body = JSON.parse(options.body); bodies.push(body); stored = { ...stored, ...body }
      return new Response(JSON.stringify({ server: stored }))
    }
    return new Response(JSON.stringify({ servers: url.includes('archived') ? [] : [stored] }))
  })
  model.openBasicInfoModal(); assert.deepEqual(model.categoryIDsInput, [1, 2])
  model.categoryIDsInput = [2]; await model.saveBasicInfo()
  model.openBasicInfoModal(); model.categoryIDsInput = []; await model.saveBasicInfo()
  assert.deepEqual(bodies, [{ category_ids: [2] }, { category_ids: [] }])
})

test('基本信息表单回填、保存、清空与后端错误保留编辑', async t => {
  const model = setup(t)
  let stored = server()
  const requests = []
  t.mock.method(globalThis, 'fetch', async (url, options = {}) => {
    if (options.method === 'PATCH') {
      const body = JSON.parse(options.body)
      requests.push({ url, body })
      stored = { ...stored, ...body }
      return new Response(JSON.stringify({ server: stored }))
    }
    return new Response(JSON.stringify({ servers: url.includes('archived') ? [] : [stored] }))
  })
  model.openBasicInfoModal()
  assert.equal(model.bandwidthMbpsInput, null)
  assert.equal(model.networkStackInput, null)
  const html = await render(Form, model)
  for (const label of ['带宽大小', '填写 VPS 套餐标称网络带宽', '网络栈', 'IPv4 单栈', 'IPv6 单栈', 'IPv4 + IPv6 双栈']) assert.ok(html.includes(label), label)
  for (const stack of ['ipv4', 'ipv6', 'dual', null]) {
    model.openBasicInfoModal()
    model.bandwidthMbpsInput = stack === null ? null : 500
    model.networkStackInput = stack
    await model.saveBasicInfo()
    assert.equal(model.basicInfoFormError, '')
    assert.equal(model.selectedServer.network_stack, stack)
    assert.equal(model.selectedServer.bandwidth_mbps, stack === null ? null : 500)
    assert.equal(model.selectedServer.system_info.public_ipv6, '2606:4700::1111')
    assert.equal(model.basicInfoModalOpen, false)
  }
  assert.equal(requests.length, 4)
  assert.deepEqual(requests[0], { url: '/api/servers/1', body: { bandwidth_mbps: 500, network_stack: 'ipv4' } })
  assert.deepEqual(requests.at(-1).body, { bandwidth_mbps: null, network_stack: null })
  model.openBasicInfoModal()
  for (const value of [0, -1, 1.5, 10000001]) {
    model.bandwidthMbpsInput = value
    await model.saveBasicInfo()
    assert.match(model.basicInfoFormError, /带宽必须/)
  }
  assert.equal(requests.length, 4)
  t.mock.method(globalThis, 'fetch', async (_, options) => options.method === 'PATCH'
    ? new Response(JSON.stringify({ error: '保存失败' }), { status: 400 })
    : new Response(JSON.stringify({ servers: [stored] })))
  model.bandwidthMbpsInput = 500
  await model.saveBasicInfo()
  assert.equal(model.basicInfoFormError, '保存失败')
  assert.equal(model.basicInfoModalOpen, true)
})

test('出入站 capability、offline、apply/failure 与只读门禁保留', async t => {
  const model = setup(t)
  for (const [overrides, message] of [
    [{ status: 'offline', agent_config_sync_status: 'pending' }, '设置会保存，待 Agent 下次上线自动应用。'],
    [{ agent_capabilities: [] }, '当前 Agent 不支持出站 IPv4 / IPv6 偏好。'],
    [{ block_china_inbound: true, agent_config_sync_status: 'pending' }, '应用中'],
    [{ block_china_inbound: true }, '已生效'],
    [{ block_china_inbound: false }, '已关闭'],
    [{ block_china_inbound: true, agent_config_sync_status: 'failed', agent_config_sync_error: 'firewall apply failed' }, '查看报错'],
    [{ block_china_inbound: true, agent_capabilities: [] }, '无法确认'],
  ]) {
    model.selectedServer = server(overrides)
    const html = await render(Detail, model)
    assert.ok(html.includes(message), message)
    if (overrides.agent_capabilities?.length === 0) {
      for (const button of buttons(html).filter(button => /优先 IPv[46]/.test(button.label))) assert.match(button.attributes, /disabled/)
      if (!overrides.block_china_inbound) assert.match(html, /<button[^>]*disabled[^>]*role="switch"/)
    }
  }
  for (const overrides of [{ archived_at: '2026-10-01' }, { decommission_status: 'pending' }, { decommission_status: 'failed' }]) {
    model.selectedServer = server(overrides)
    const html = await render(Detail, model)
    for (const button of buttons(html).filter(button => ['系统默认', '优先 IPv4', '优先 IPv6'].includes(button.label))) assert.match(button.attributes, /disabled/)
    assert.match(html, /<button[^>]*disabled[^>]*role="switch"/)
  }
})

test('三个出站策略和中国入站开关沿用当前 PATCH payload', async t => {
  const model = setup(t, server({ status: 'offline' }))
  const previousWindow = globalThis.window
  globalThis.window = { confirm: () => true, location: { origin: 'http://localhost' } }
  t.after(() => { globalThis.window = previousWindow })
  let stored = { ...model.selectedServer }
  const requests = []
  t.mock.method(globalThis, 'fetch', async (url, options = {}) => {
    if (options.method === 'PATCH') {
      const body = JSON.parse(options.body)
      requests.push({ url, body })
      stored = { ...stored, ...body }
      return new Response(JSON.stringify({ server: stored }))
    }
    return new Response(JSON.stringify({ servers: url.includes('archived') ? [] : [stored] }))
  })
  for (const value of ['prefer_ipv4', 'prefer_ipv6', 'auto']) await model.setOutboundPreference(model.selectedServer, value)
  await model.setBlockChinaInbound(model.selectedServer, true)
  await model.setBlockChinaInbound(model.selectedServer, false)
  assert.deepEqual(requests.map(value => value.body), [
    { outbound_preference: 'prefer_ipv4' }, { outbound_preference: 'prefer_ipv6' }, { outbound_preference: 'auto' },
    { block_china_inbound: true }, { block_china_inbound: false },
  ])
  assert.ok(requests.every(value => value.url === '/api/servers/1'))
})


test('地区选择搜索、保存、清除及重新打开回显', async t => {
  const { countryOptions, filterCountry } = await loader.ssrLoadModule('/src/country.ts')
  assert.equal(countryOptions.length, 249)
  for (const [query, code] of [['hk','HK'], ['Hong Kong','HK'], ['香港','HK'], ['tw','TW'], ['Taiwan','TW'], ['台湾','TW'], ['jp','JP'], ['jap','JP'], ['日本','JP'], ['sing','SG'], ['德国','DE'], ['united states','US'], ['hOnG  kOnG','HK']]) {
    assert.ok(countryOptions.some(option => option.value === code && filterCountry(query, option)), query)
  }
  const model = setup(t, server({ country_override_code: null }))
  let stored = model.selectedServer
  const requests = []
  t.mock.method(globalThis, 'fetch', async (url, options = {}) => {
    if (options.method === 'PATCH') {
      const body = JSON.parse(options.body); requests.push(body); stored = { ...stored, ...body }
      return new Response(JSON.stringify({ server: stored }))
    }
    return new Response(JSON.stringify({ servers: url.includes('archived') ? [] : [stored] }))
  })
  model.openBasicInfoModal()
  assert.match(await render(Form, model), /地区/)
  assert.equal(model.countryOverrideCodeInput, null)
  model.countryOverrideCodeInput = 'TW'
  await model.saveBasicInfo()
  assert.equal(model.selectedServer.country_override_code, 'TW')
  model.openBasicInfoModal()
  assert.equal(model.countryOverrideCodeInput, 'TW')
  model.countryOverrideCodeInput = null
  await model.saveBasicInfo()
  model.openBasicInfoModal()
  assert.equal(model.countryOverrideCodeInput, null)
  assert.deepEqual(requests, [{ country_override_code: 'TW' }, { country_override_code: null }])
})

test('基本信息地区、域名与精简字段随数据和网络栈展示', async t => {
  const model = setup(t)
  for (const [stack, v4, v6, expected4, expected6] of [
    ['ipv4', 'v4.example', 'v6.example', true, false], ['ipv6', 'v4.example', 'v6.example', false, true],
    ['dual', 'v4.example', 'v6.example', true, true], ['dual', 'v4.example', '', true, false],
    ['dual', '', 'v6.example', false, true], ['dual', '', '', false, false], [null, 'v4.example', 'v6.example', true, true],
  ]) {
    model.selectedServer = server({ network_stack: stack, bound_domain_ipv4: v4, bound_domain_ipv6: v6, country_override_code: 'TW', archived_at: '2026-10-01' })
    const html = await render(Detail, model)
    assert.equal(html.includes('<dt>IPv4 已绑定域名</dt>'), expected4)
    assert.equal(html.includes('<dt>IPv6 已绑定域名</dt>'), expected6)
    assert.match(html, /<dt>地区<\/dt><dd>台湾<\/dd>/)
    for (const label of ['IPv6 状态', '最后通信', '创建时间', '更新时间']) assert.ok(!html.includes(`<dt>${label}</dt>`), label)
    assert.match(html, /<dt>移除时间<\/dt>/)
  }
  model.selectedServer = server({ country_override_code: null, system_info: { country_code: 'JP' } })
  assert.match(await render(Detail, model), /日本（自动识别）/)
  model.selectedServer.system_info = null
  assert.match(await render(Detail, model), /<dt>地区<\/dt><dd>自动识别<\/dd>/)
})
