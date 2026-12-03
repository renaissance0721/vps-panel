import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'

const source = async (path) => readFile(new URL(`../src/${path}`, import.meta.url), 'utf8')

test('全局主题使用 FLVX 风格冷灰白与科技蓝 token，支持亮/暗双模式', async () => {
  const [app, style] = await Promise.all([source('App.vue'), source('style.css')])
  assert.match(app, /primaryColor: '#2563eb'/)
  assert.match(app, /<n-config-provider :theme="naiveTheme" :theme-overrides="themeOverrides">/)
  assert.match(app, /toggleThemeMode/)
  for (const token of ['--color-primary', '--color-primary-soft', '--color-surface', '--color-border', '--radius-control: 6px', '--radius-card: 24px']) {
    assert.match(style, new RegExp(token))
  }
  assert.match(app, /borderRadius: '6px'/)
  assert.match(app, /Tag:\s*\{\s*borderRadius: '9999px'/)
  assert.match(app, /Card:\s*\{\s*borderRadius: '24px'/)
  assert.match(app, /Dialog:\s*\{\s*borderRadius: '24px'/)
  assert.match(style, /:root\[data-theme="dark"\]/)
  assert.match(style, /\.sidebar\s*\{[\s\S]*?border-right: 1px solid var\(--color-border\);[\s\S]*?background: var\(--color-surface\);[\s\S]*?\}/)
  assert.match(style, /\.settings-input[\s\S]*border-radius: var\(--radius-control\)/)
  assert.doesNotMatch(style, /#168a55|#18a058|#237b4b|#eef8f2|#f2faf5|#c9e7d5/)
})

test('Sidebar 和 Portal 共用扁平细边框品牌语言', async () => {
  const [app, userPortal, subscriberPortal, style] = await Promise.all([
    source('App.vue'),
    source('views/CarpoolPortalView.vue'),
    source('views/SubscriberPortalView.vue'),
    source('style.css'),
  ])
  assert.match(app, /class="app-brand app-brand--sidebar">夕凪云/)
  assert.match(userPortal, /class="app-brand app-brand--portal">夕凪云/)
  assert.match(subscriberPortal, /class="app-brand app-brand--portal">夕凪云/)
  assert.match(style, /\.app-brand\s*\{[\s\S]*?border: 1px solid var\(--color-border\);[\s\S]*?\}/)
  assert.match(style, /\.app-brand--portal\s*\{[\s\S]*font-size: 22px/)
  assert.match(style, /\.app-brand--sidebar\s*\{[\s\S]*font-size: 18px/)
  assert.doesNotMatch(style, /\.portal-brand|\.sidebar-brand/)
})

test('Sidebar 导航支持线性图标、扁平 hover/active 与底部主题切换', async () => {
  const [app, style] = await Promise.all([source('App.vue'), source('style.css')])
  const sidebar = app.slice(app.indexOf('<aside class="sidebar"'), app.indexOf('</aside>'))
  assert.ok(sidebar.indexOf('app-brand--sidebar') < sidebar.indexOf('<nav class="sidebar-nav"'))
  assert.ok(sidebar.indexOf('<nav class="sidebar-nav"') < sidebar.indexOf('class="sidebar-footer"'))
  assert.match(sidebar, /class="sidebar-icon"/)
  assert.match(sidebar, /class="theme-toggle-btn"/)
  assert.match(style, /\.sidebar-nav button:hover\s*\{[\s\S]*background-color: var\(--color-hover\)/)
  assert.match(style, /\.sidebar-nav button\.active,[\s\S]*background-color: var\(--color-primary-soft\)/)
})

test('主要交互使用统一克制动效并尊重减少动画设置', async () => {
  const [app, style] = await Promise.all([source('App.vue'), source('style.css')])
  for (const token of ['--motion-fast: 160ms', '--motion-base: 220ms', '--ease-standard', '--ease-out']) {
    assert.match(style, new RegExp(token))
  }
  assert.match(app, /<transition name="page-fade" mode="out-in" appear>[\s\S]*:key="currentPage"[\s\S]*class="admin-page-content"/)
  assert.match(style, /\.page-fade-enter-from\s*\{[\s\S]*opacity: 0;[\s\S]*translateY\(4px\)/)
  assert.match(style, /\.n-button:not\([\s\S]*:hover\s*\{[\s\S]*translateY\(-1px\)/)
  assert.match(style, /\.n-button:not\([\s\S]*:active,[\s\S]*scale\(0\.98\)/)
  assert.match(style, /\.overview-page \.n-card:hover\s*\{[\s\S]*border-color:[\s\S]*translateY\(-1px\)/)
  assert.match(style, /\.n-modal\.fade-in-scale-up-transition-enter-from,[\s\S]*scale\(0\.98\)/)
  assert.match(style, /\.n-modal-mask\.fade-in-transition-enter-active,[\s\S]*transition: opacity var\(--motion-base\)/)
  assert.match(style, /\.n-switch__rail\s*\{[\s\S]*background-color var\(--motion-base\)/)
  assert.match(style, /\.n-switch__button\s*\{[\s\S]*left var\(--motion-base\)/)
  assert.match(style, /\.server-table tbody tr:not\(\.row-dragging\):hover\s*\{[\s\S]*background-color:/)
  assert.match(style, /\.app-brand:hover\s*\{[\s\S]*translateY\(-1px\)/)
  assert.match(style, /@media \(prefers-reduced-motion: reduce\)[\s\S]*animation-iteration-count: 1 !important;[\s\S]*transition: none !important;/)
  assert.doesNotMatch(style, /animation-iteration-count:\s*infinite/)
})

test('布尔型选项统一使用 NSwitch，真正的账号和节点多选保留 checkbox', async () => {
  const booleanFiles = [
    'components/proxy/ClientForm.vue',
    'components/proxy/ProxyForm.vue',
    'views/RelaysView.vue',
    'views/CarpoolPanelView.vue',
    'views/SubscriptionManagementView.vue',
  ]
  for (const path of booleanFiles) {
    const value = await source(path)
    assert.match(value, /NSwitch/)
  }
  const client = await source('components/proxy/ClientForm.vue')
  const proxy = await source('components/proxy/ProxyForm.vue')
  const relay = await source('views/RelaysView.vue')
  assert.doesNotMatch(client, /type="checkbox"|n-checkbox/i)
  assert.doesNotMatch(proxy, /type="checkbox"|n-checkbox/i)
  assert.doesNotMatch(relay, /type="checkbox"|n-checkbox/i)

  const [serverForm, basicInfo, subscriptions] = await Promise.all([
    source('components/server/ServerForm.vue'),
    source('components/server/ServerBasicInfoForm.vue'),
    source('views/SubscriptionManagementView.vue'),
  ])
  assert.match(serverForm, /允许访问的管理账号[\s\S]*type="checkbox"/)
  assert.match(basicInfo, /允许访问的管理账号[\s\S]*type="checkbox"/)
  assert.match(subscriptions, /包含节点[\s\S]*type="checkbox"/)
})

test('二级编辑弹窗关闭返回详情，客户端区分个人与订阅，中转顶栏对齐且无重复标题', async () => {
  const [relayView, proxyDetail, externalNodes, clientList] = await Promise.all([
    source('views/RelaysView.vue'),
    source('components/proxy/ProxyDetail.vue'),
    source('components/proxy/ExternalNodeManager.vue'),
    source('components/proxy/ClientList.vue'),
  ])
  assert.doesNotMatch(relayView, /<n-card title="中转"/)
  assert.match(relayView, /class="relay-header-bar"[\s\S]*class="subscription-tabs relay-header-tabs"[\s\S]*class="relay-toolbar relay-header-toolbar"/)
  assert.match(relayView, /@close="detailEditing \? cancelDetailEdit\(\) : \(detailOpen = false\)"/)
  assert.match(proxyDetail, /@close="proxyDetailEditing \? cancelProxyDetailEdit\(\) : \(proxyDetailOpen = false\)"/)
  assert.match(externalNodes, /@close="detailEditing \? cancelDetailEdit\(\) : setDetailOpen\(false\)"/)
  assert.match(clientList, /aria-label="客户端分类"/)
  assert.match(clientList, /个人 \{\{ personalClients\.length \}\}/)
  assert.match(clientList, /订阅 \{\{ subscriptionClients\.length \}\}/)
})
