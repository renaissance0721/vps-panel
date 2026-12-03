import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'

import { relayEndpointLabel, relayNetworkLabel, relayTargetLabel } from '../src/relay.ts'

test('Relay Network 和目标显示正确', () => {
  assert.equal(relayNetworkLabel('tcp'), 'TCP')
  assert.equal(relayNetworkLabel('udp'), 'UDP')
  assert.equal(relayNetworkLabel('tcp,udp'), 'TCP + UDP')
  assert.equal(relayEndpointLabel('relay.example.com', 9502), 'relay.example.com:9502')
  assert.equal(relayEndpointLabel('2001:db8::1', 9502), '[2001:db8::1]:9502')
  assert.equal(relayEndpointLabel('', 9502), '入口地址不可用')
  assert.equal(relayTargetLabel({
    target_type: 'manual', target_proxy_name: '', target_host: '2001:db8::1',
    target_port: 443, target_address_ready: true,
  }), '[2001:db8::1]:443')
  assert.equal(relayTargetLabel({
    target_type: 'proxy', target_proxy_name: '日本节点', target_host: '203.0.113.10',
    target_port: 8443, target_address_ready: true,
  }), '日本节点 · 8443')
  assert.equal(relayTargetLabel({
    target_type: 'landing', target_proxy_name: '', target_landing_name: 'US Home',
    target_host: '2001:db8::20', target_port: 443, target_address_ready: true,
  }), 'US Home · [2001:db8::20]:443')
})

test('中转支持选择外部节点并按协议推荐 Network', async () => {
  const view = await readFile(new URL('../src/views/RelaysView.vue', import.meta.url), 'utf8')
  assert.match(view, /value="proxy">Panel Proxy/)
  assert.match(view, /value="landing">外部节点/)
  assert.match(view, /value="manual">手动地址/)
  assert.match(view, /target_landing_id: targetLandingID\.value/)
  assert.match(view, /selected\.protocol === 'vless' \? 'tcp' : 'tcp,udp'/)
  assert.match(view, /\/api\/relays\/\$\{value\.id\}\/landing-share/)
  assert.match(view, /relayLandingShare\.uri/)
  assert.match(view, /showLandingQRCode/)
  assert.match(view, /copyLandingURI/)
  assert.match(view, /暂无可用外部节点，请先前往“代理节点 → 外部节点”导入。/)
  assert.doesNotMatch(view, />管理落地</)
  assert.doesNotMatch(view, />导入新落地</)
})

test('中转列表和详情显示目标不可用原因并保留处理入口', async () => {
  const view = await readFile(new URL('../src/views/RelaysView.vue', import.meta.url), 'utf8')
  assert.match(view, /target_unavailable_reason/)
  assert.match(view, /目标不可用/)
  assert.match(view, /配置开关保持不变，目标恢复后会重新生成中转配置/)
  assert.match(view, /startDetailEdit\(selectedRelay\)/)
  assert.match(view, /toggleRelay\(value\)/)
  assert.match(view, /removeRelay\(value\)/)
})

test('中转导航和 CRUD 页面保持 Modal 交互', async () => {
  const app = await readFile(new URL('../src/App.vue', import.meta.url), 'utf8')
  const view = await readFile(new URL('../src/views/RelaysView.vue', import.meta.url), 'utf8')
  assert.match(app, /selectPage\('relays'\)/)
  assert.match(app, />\s*中转\s*<\/(?:span|button)>/)
  assert.match(app, /<RelaysView v-if="currentPage === 'relays'"/)
  assert.match(view, /<th[^>]*>[\s\S]*?名称[\s\S]*?<\/th>[\s\S]*?<th[^>]*>[\s\S]*?服务器[\s\S]*?<\/th>[\s\S]*?<th[^>]*>[\s\S]*?入口[\s\S]*?<\/th>[\s\S]*?<th[^>]*>[\s\S]*?目标[\s\S]*?<\/th>[\s\S]*?<th[^>]*>[\s\S]*?状态[\s\S]*?<\/th>[\s\S]*?<th[^>]*>[\s\S]*?操作[\s\S]*?<\/th>/)
  const list = view.slice(view.indexOf('<table class="server-table relay-table'), view.indexOf('</table>'))
  assert.doesNotMatch(list, /<th>客户端<\/th>|target_client_name/)
  assert.match(view, /target_client_name: string/)
  assert.match(view, /target_client_id: targetClientID\.value/)
  assert.match(view, /<span>目标客户端<\/span>\s*<select v-model.number="targetClientID"/)
  assert.match(view, /relayEndpointLabel\(value\.entry_address, value\.listen_port\)/)
  assert.match(view, /value="tcp">TCP/)
  assert.match(view, /value="udp">UDP/)
  assert.match(view, /value="tcp,udp">TCP \+ UDP/)
  assert.match(view, /targetType === 'proxy'/)
  assert.match(view, /targetHost/)
  assert.match(view, /showRelay\(value\.id\)/)
  assert.match(view, /startDetailEdit\(selectedRelay\)/)
  assert.match(view, /toggleRelay\(value\)/)
  assert.match(view, /removeRelay\(value\)/)
  assert.match(view, /<n-modal v-model:show="formOpen"/)
  assert.match(view, /<n-modal v-if="selectedRelay" v-model:show="detailOpen"/)
})

test('中转入口表单和派生客户端链接保持单一 canonical URI 流程', async () => {
  const view = await readFile(new URL('../src/views/RelaysView.vue', import.meta.url), 'utf8')
  assert.match(view, /v-model="entryHostMode"/)
  assert.match(view, /value="auto"[^>]*>自动检测公网 \{\{ listenFamily === 'ipv6' \? 'IPv6' : 'IPv4' \}\}/)
  assert.match(view, /value="manual">手动填写/)
  assert.match(view, /entryHostMode === 'manual'/)
  assert.match(view, /selectedServerPublicAddress \|\| '未检测到'/)
  assert.match(view, /:disabled="!selectedServerSupportsIPv6Listener"/)
  assert.match(view, /:disabled="listenFamily === 'ipv6' && !selectedServerHasAutoPublicIPv6"/)
  assert.match(view, /serverIPv6StatusMessage/)
  assert.match(view, /\{\{ selectedServerIPv6Status \}\}/)
  assert.match(view, /manualEntryHostMatchesFamily/)
  assert.match(view, /entry_host_mode: savedEntryHostMode/)
  assert.match(view, /entry_host: savedEntryHost/)
  assert.match(view, /\/api\/relays\/\$\{value\.id\}\/clients/)
  assert.match(view, /copyRelayClientURI\(client\)/)
  assert.match(view, /navigator\.clipboard\.writeText\(value\.uri\)/)
  assert.match(view, /手动目标不支持自动生成客户端节点链接/)
  assert.match(view, /入口地址不可用，请填写手动入口地址或等待源服务器上报对应公网地址/)
  assert.match(view, /当前中转 Network 与该 Proxy 不兼容|client\.network_notice/)
  assert.match(view, /:disabled="!client\.network_compatible"/)
  assert.match(view, /clientStatusLabel\(value\.client\.status\)/)
})

test('中转新增时入口域名和监听端口随来源及目标刷新，编辑时保留已有端口', async () => {
  const view = await readFile(new URL('../src/views/RelaysView.vue', import.meta.url), 'utf8')
  assert.match(view, /selectedServerBoundDomain/)
  assert.match(view, /value="bound">已绑定域名：\{\{ selectedServerBoundDomain \}\}/)
  assert.match(view, /entryHostMode\.value = selectedServerBoundDomain\.value[\s\S]*?\? 'bound'[\s\S]*?: listenFamily\.value === 'ipv6' && !selectedServerHasAutoPublicIPv6\.value[\s\S]*?\? 'manual'[\s\S]*?: 'auto'/)
  assert.match(view, /const savedEntryHostMode = entryHostMode\.value === 'auto' \? 'auto' : 'manual'/)
  assert.match(view, /const savedEntryHost = entryHostMode\.value === 'bound'[\s\S]*\? entryHost\.value[\s\S]*: ''/)
  assert.match(view, /function syncCreateListenPortToTarget\(\) \{\s*if \(formMode\.value !== 'create'\) return/s)
  assert.match(view, /targetType\.value === 'proxy'[\s\S]*?listen_port[\s\S]*?targetType\.value === 'landing'[\s\S]*?\.port[\s\S]*?: targetPort\.value/)
  assert.match(view, /function onTargetProxyChange\(\) \{[\s\S]*?syncCreateListenPortToTarget\(\)/s)
  assert.match(view, /function onTargetLandingChange\(\)[\s\S]*?syncCreateListenPortToTarget\(\)/)
  assert.match(view, /v-model\.number="targetPort"[^>]*@input="syncCreateListenPortToTarget"/)
  assert.doesNotMatch(view, /watch\(\s*listenPort/)
})

test('订阅发布中转详情隐藏固定客户端区域且不加载分享', async () => {
  const view = await readFile(new URL('../src/views/RelaysView.vue', import.meta.url), 'utf8')
  const loadStart = view.indexOf('async function loadRelayClientShares')
  const loadEnd = view.indexOf('\n}\n\nfunction setQRCodeOpen', loadStart)
  const loader = view.slice(loadStart, loadEnd)
  assert.match(view, /selectedRelay\.subscription_published[\s\S]*订阅发布/)
  assert.match(loader, /if \(value\.subscription_published\) return/)
  assert.ok(loader.indexOf('if (value.subscription_published) return') < loader.indexOf('/clients`'))
  assert.match(view, /<template v-if="!selectedRelay\.subscription_published">[\s\S]*'目标客户端'[\s\S]*尚未选择目标客户端[\s\S]*中转 URI[\s\S]*showRelayQRCode\(client\)[\s\S]*copyRelayClientURI\(client\)[\s\S]*<\/template>/)
  assert.match(view, /v-if="!selectedRelay\.owner_username && !selectedRelay\.subscription_published"/)
})

test('订阅发布标签紧跟列表名称且不再单独占行', async () => {
  const [view, style] = await Promise.all([
    readFile(new URL('../src/views/RelaysView.vue', import.meta.url), 'utf8'),
    readFile(new URL('../src/style.css', import.meta.url), 'utf8'),
  ])
  assert.match(view, /<div class="relay-name-cell">\s*<span class="relay-name-text"[^>]*>\{\{ value\.name \}\}<\/span>\s*<n-tag v-if="value\.subscription_published" class="relay-subscription-tag" type="warning" size="small" :bordered="false">订阅发布<\/n-tag>\s*<\/div>/)
  assert.doesNotMatch(view, /<div v-if="value\.subscription_published"><n-tag[^>]*>订阅发布<\/n-tag><\/div>/)
  assert.match(style, /\.relay-name-cell\s*{[^}]*display:\s*inline-flex;[^}]*align-items:\s*center;[^}]*gap:\s*7px;[^}]*flex-wrap:\s*nowrap;/s)
  assert.match(style, /\.relay-name-text\s*{[^}]*overflow:\s*hidden;[^}]*text-overflow:\s*ellipsis;[^}]*white-space:\s*nowrap;/s)
  assert.match(style, /\.relay-subscription-tag\s*{[^}]*flex-shrink:\s*0;[^}]*opacity:\s*0\.82;/s)
})

test('中转 Modal 保持小屏可用且列表只在自身容器横向滚动', async () => {
  const source = await readFile(new URL('../src/style.css', import.meta.url), 'utf8')
  assert.match(source, /\.relay-form-card\s*{[^}]*width:\s*min\(640px, calc\(100vw - 32px\)\)/s)
  assert.match(source, /\.relay-detail-card\s*{[^}]*width:\s*min\(960px, calc\(100vw - 48px\)\)/s)
  assert.doesNotMatch(source, /\.relay-table\s*{[^}]*min-width:/s)
  assert.match(source, /\.server-table-wrap\s*{[^}]*overflow-x:\s*auto/s)
  assert.match(source, /@media \(max-width: 720px\)[\s\S]*\.relay-toolbar\s*{[^}]*grid-template-columns:\s*1fr/s)
  assert.match(source, /@media \(max-width: 720px\)[\s\S]*\.relay-detail-card\s*{[^}]*width:\s*calc\(100vw - 24px\)/)
})

test('Relay 源服务器和重新启用受 relay.realm 控制但禁用删除保持可用', async () => {
  const view = await readFile(new URL('../src/views/RelaysView.vue', import.meta.url), 'utf8')
  assert.match(view, /agentSupportsCapability\(server, agentCapabilities\.relayRealm\)/)
  assert.doesNotMatch(view, /'relay\.realm'/)
  assert.match(view, /:disabled="!serverSupportsRealm\(server\.id\)"/)
  assert.match(view, /:disabled="!value\.enabled && !serverSupportsRealm\(value\.server_id\)"/)
  assert.match(view, /enabled && !selectedServerSupportsRealm/)
  assert.match(view, /当前 Agent 不支持 Realm 中转/)
  assert.match(view, /removeRelay\(value\)/)
})
