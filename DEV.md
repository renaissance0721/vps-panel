# VPS Panel Development Guide

本文描述当前 main 分支的主要架构和长期开发约束。若文档与实现冲突，以当前代码、schema / migration、API 和 UI 的实际行为为准。

安装与日常使用见 [README](README.md)，AI 执行规则见 [AGENTS](AGENTS.md)，协议字段与兼容性见 [Agent API v1](docs/agent-api-v1.md)。

## 1. 项目目标与原则

项目将服务器管理、代理、中转、订阅和轻量探针放在一个可独立部署的系统中。
采用 Go 单体 Panel、SQLite 和一个统一 Agent，优先保证简单、可运行、可验证。

Panel 保存业务状态，Agent 执行目标 VPS 操作。受管服务通过 desired state 同步，不提供任意远程 shell。
现有功能按实际需求演进；只有真实重复或多个实际实现出现时，才引入必要抽象。

## 2. 技术栈

| 部分 | 当前实现 |
| --- | --- |
| Panel / Agent | Go；同一个 Go module，独立命令入口 |
| HTTP / WebSocket | 标准库 `net/http`、`github.com/coder/websocket` |
| 数据库 | SQLite，`modernc.org/sqlite` 驱动 |
| Web | Vue 3、TypeScript、Vite、Naive UI |
| 图表 / 分享 | ECharts、qrcode |
| 受管服务 | Xray、Sing-box、Realm；acme.sh 用于自动 TLS |
| 网络探测 | TCP connect、pro-bing ICMP |
| 通知 | Panel 直接调用 Telegram Bot API；独立 Mail Service 连接标准 SMTP Server |
| 部署 | 原生 systemd；Agent 也支持 OpenRC；可选 Docker Compose |

Go 工具链要求见 [go.mod](panel/go.mod)。前端依赖及实际命令见 [package.json](web/package.json)，安装使用锁文件。
Release workflow 使用 Node.js 22；本地使用该系列最新维护版本，避免旧 Node 不支持 Vite 或测试中的 TypeScript 导入。
受管内核版本和校验值维护在 Agent 源码中，不在长期文档复制版本号。

## 3. 仓库结构

| 路径 | 职责 |
| --- | --- |
| [panel/cmd/panel](panel/cmd/panel) | Panel 启动、后台维护任务、备份恢复与健康检查 |
| [panel/cmd/agent](panel/cmd/agent) | Agent 注册、连接、采集、探测、受管服务与自身生命周期 |
| [panel/internal/api](panel/internal/api) | 路由、认证门禁、DTO、安装脚本与业务入口 |
| [panel/internal/agentcontrol](panel/internal/agentcontrol) | Agent 身份、连接、能力、配置同步与升级状态 |
| [panel/internal/server](panel/internal/server) | Server 元数据、访问权限、指标、周期流量和生命周期 |
| [panel/internal/proxy](panel/internal/proxy) / [relay](panel/internal/relay) / [landing](panel/internal/landing) | 代理、Client、中转、外部节点 |
| [panel/internal/subscription](panel/internal/subscription) | 个人订阅、套餐分发、订阅用户、路由与输出 |
| [panel/internal/monitor](panel/internal/monitor) / [notification](panel/internal/notification) | 探测任务与历史、Telegram 通知 |
| [panel/internal/mail](panel/internal/mail) | SMTP 设置、凭据加解密、邮件组装与发送 |
| [panel/internal/auth](panel/internal/auth) / [listorder](panel/internal/listorder) | 用户与会话、按用户保存的列表顺序 |
| [panel/internal/database](panel/internal/database) / [backup](panel/internal/backup) | schema、迁移、数据库备份与恢复 |
| [web/src](web/src) | 页面、组件、composables、类型与共享样式 |
| [scripts](scripts) / [deploy](deploy) | 原生 Panel 安装与管理、可选 Compose 部署 |

业务通常沿 API Handler → 现有领域 Service → SQLite 展开，不要求为简单功能增加额外层级。

## 4. 核心领域模型

| 模型 | 含义与边界 |
| --- | --- |
| Server | 一台受管理 VPS 的业务记录；保存访问权限、归属、流量配置及 Agent 状态 |
| Agent | Server 的执行端身份和连接；使用独立 Agent Token 认证 |
| Proxy | Server 上属于单个内核的入站及协议配置，不等于一个用户凭据 |
| Client | Proxy 下的凭据、配额与生命周期，可分配给拼车用户或由订阅系统管理 |
| Relay | Server 上的 Realm 转发规则，引用目标 Proxy / Landing 或手动地址 |
| Landing | Panel 保存的外部节点，不会因此在远端安装 Agent |
| Subscription | 将可用节点、路由和配置模板组织成用户可获取的订阅 |
| Probe Task | 独立网络探测任务，与代理配置的版本和生效流程分开 |

`created_by_user_id` / `created_by_role` 表示创建来源，`owner_user_id` 表示可调整的归属。
归属、访问权限、创建来源各有用途，不能相互替代；订阅分发等业务还会检查创建来源。

## 5. Panel / Agent 架构

Panel 负责认证、业务校验、持久化、Web API、订阅输出、探测历史和通知。
Agent 负责目标机上的系统采集、探测、Xray / Sing-box / Realm、受管防火墙、诊断和升级。
Web 提供管理与监控界面，不承担最终权限判断。

配置变更在数据库事务内更新业务记录和 Server 的 desired-state version，并记录配置操作。
Panel 通过已有 WebSocket 通知在线 Agent；Agent 获取完整目标配置，执行后回报对应版本的结果。
周期拉取用于恢复漏掉的通知，重连也重新同步。保存成功和目标机应用成功是不同状态，UI 展示 pending / success / failed。

Agent 对受管配置先生成候选内容、校验并替换，失败时保留或尝试恢复可用配置。
不同受管服务的操作不构成跨服务原子事务，不能把某一服务的回滚描述为整台 VPS 的完整恢复。

Server 正常移除进入 decommission 流程，要求 Agent 明确支持清理和自卸载。
标准 Agent 在清理前准备自卸载并核验专用 nftables 表的归属；缺少 `nft` 命令时通过 Linux netlink 检查和清理，无法核实时保留失败状态。Probe 不清理其他版本的受管资源；发现遗留资源或无法核实防火墙状态时拒绝自卸载。Lite 当前不声明自动自卸载，其他 Agent 按实际声明的 capability 处理。
Agent 清理受管资源并准备自卸载后回报成功，Panel 才归档记录并撤销 Agent 凭据；辅助程序暂存于 Agent 目录以避开 systemd 的私有临时目录，并在回报后启动，因此归档不证明辅助进程已执行完毕。删除失败时管理员可升级支持官方升级的在线 Agent；升级期间暂停清理和完成回报。
强制移除仅处理 Panel 侧记录，不能承诺远端已卸载；永久删除与归档也应区分。

## 6. Agent API 与 capability

一次性 Enrollment Token 用于初次注册或受控重新绑定；成功后 Agent 使用长期 Agent Token 访问 HTTP 与 WebSocket。
实现身份、软件版本和协议版本是三个独立概念，不能用版本字符串证明官方身份。

API v1 通过显式 capabilities 表达支持的功能。一般代理能力与 Legacy 的兼容规则，和探测、受管清理等要求显式声明的能力，并不完全相同。
调用现有 capability 判断函数，遵循协议为具体功能定义的规则，避免自行扩大 Legacy 兜底。

在线诊断、探测下发和结果接收使用当前连接的能力；探测历史展示可使用最后声明的能力，任务分配不依赖 capability。
官方自升级对已标识 API v1 Agent 要求官方 implementation 和 `self_upgrade`；第三方实现不能仅凭版本号进入官方升级流程。
升级成功由目标版本 Agent 重新连接确认，失败通过专用 HTTP 结果接口回报。

未知的 WebSocket 消息类型保持可忽略兼容。Panel 下行复用连接写锁，Agent 上行复用主写循环。
状态写入需确认仍是当前连接，避免被替换的旧连接覆盖新状态。

注册字段、认证头、能力列表、desired state、结果与升级接口、Legacy 行为均见 [Agent API v1](docs/agent-api-v1.md)。
本指南不复制其 JSON 定义。

## 7. Server 与 Metrics

Server 管理包含基本信息、分组、归属、访问范围、续期、流量配置和生命周期。

服务器分类为 Panel 元数据，一台服务器可关联多个分类；管理员维护分类，管理账号只能操作有权访问的服务器。分类及关联的变更不会递增 Agent desired-state version 或触发配置同步。

管理员可通过 `GET` / `PUT /api/servers/{id}/china-inbound-whitelist` 管理服务器的来源地址例外；接口仍检查 Server 访问权限，PUT 替换完整列表并独立校验、规范化 IP/CIDR。配置与 desired-state version 在同一事务中更新，Agent 使用独立受管 nftables 表和代际集合排除这些来源，配置保存不等于远端已应用。Agent 能力和兼容性见 [Agent API v1](docs/agent-api-v1.md)。

`bandwidth_mbps` 是可空的套餐标称带宽（1–10000000 Mbps），与月流量额度和实时网速独立；`network_stack` 是可空的管理员网络栈分类（`ipv4` / `ipv6` / `dual`）。历史及未填写的服务器均保留 NULL，界面显示“未设置”。
两者仅属于 Panel 元数据，修改不递增 Agent desired-state version，也不修改实际网络配置；Agent 实际观测的 IPv4 / IPv6 仍由 `SystemInfo` 独立表示。现有 Server 创建、PATCH、Get / List DTO 提供这两个字段，PATCH 中省略保持原值，显式 null 清空。

Server Get / List 的 `system_info.country_code` 为 Panel 按公网 IP 查询得到的两位大写国家/地区代码，未知时为空字符串，Agent 上报协议保持不变。GeoIP 只选明确上报的 `public_ipv4`，为空时选明确上报的 `public_ipv6`，不使用接口列表或旧 Agent 的 IPv6 衍生地址。事务内保存 `country_code`、所选 `country_ip` 和毫秒级 `country_lookup_at`；事务提交后通过可注入 Provider 异步查询 [country.is](https://country.is/)，HTTPS 请求最多等待 2 秒、响应最多 4 KiB。成功结果跨重启复用；地址变化清空旧结果并重新查询，失败在五分钟冷却后的下次 SystemInfo 上报重试。冷却持久化，查询时间戳同时用于条件回写，并校验 Agent 身份，避免旧地址或重绑前的晚返回覆盖结果。Server Get / List 另返回可空的 `country_override_code`；`PATCH /api/servers/{id}` 单独提交该字段，传 ISO 3166-1 alpha-2 代码设置、传 `null` 或空字符串清除，并沿用服务器访问及生命周期门禁。该字段不改变 GeoIP 数据或 desired state。Monitor 优先使用手动代码，再回退到 GeoIP；共用 `CountryFlag` 展示随构建分发的 `flag-icons` SVG，直接使用对应代码（包括 TW / CN / HK / MO），不改变名称、搜索或排序。

Server 的公开 / 私有访问范围只针对 `admin` / `vip`：公开对所有管理账号可见，私有通过 `server_access` 授权指定管理账号。
写入时拒绝 `carpool` / `subscriber`，读取授权和判断私有访问时也检查账号角色，历史无效授权由数据迁移清理。
拼车用户和订阅用户继续使用各自门户、Client 分配和订阅模型，不通过 `server_access` 授权。
管理员也受 Server 访问检查约束，不能把 admin 理解为自动绕过所有资源 ACL。

Agent 连接时报告系统信息，并持续报告 CPU、内存、磁盘、uptime 和 NIC 累计计数。
Panel 保存最新指标与更新时间；Server 在线状态与当前 Agent 连接相关，启动时会清理旧在线状态。

前端网络速度根据相邻有效 NIC 样本计算，重复时间戳不生成新速度；离线、计数回退或重启时重新建立基线。
缺失指标不当作零使用率。当前没有 CPU / RAM / Disk 的历史时序库。

续期信息属于 Panel 业务元数据。自动续期在 Panel 启动和周期维护时处理，不直接执行支付或购买。
日期计算使用既有上海时区和月末规则，修改时复用 [renewal.go](panel/internal/server/renewal.go)。

## 8. Monitor / Probe

[MonitorView](web/src/views/MonitorView.vue) 复用 App 中现有 `ServerRecord` 列表及轮询。
[useMonitor](web/src/composables/useMonitor.ts) 计算资源比例和网络速度；详情使用独立的 `MonitorServerDetail`，不嵌回服务器管理详情。

管理员管理 Probe Task，手动选择当前服务器，并可设置为以后新增 Server 自动继承。
`monitor_probe_servers` 是当前分配关系的唯一来源；`default_on` 不参与 Desired / Ingest / History 的运行时匹配，也不会自动作用于当前未分配的服务器。
Server 创建事务在 pending 阶段写入所有默认任务的分配；关闭默认开关保留已有分配。默认任务总数与每台 Server 的实际分配数分别最多 64，均包含停用任务。
升级迁移会一次性把旧默认任务对未归档、未处于 decommission 状态的服务器的关系写入关联表，保留手动分配及历史记录。
Agent capability 只决定已分配任务能否下发，不决定 assignment 是否存在。
服务器详情的“编辑监测”与全局任务管理共用该分配表。管理员通过 `GET /api/monitor/servers/{server_id}/probe-assignments` 读取全部任务及当前勾选，通过 `PUT` 提交 `task_ids`，两者均校验 Server ACL 和可修改生命周期。Service 在同一事务内校验任务、替换当前 Server 的关联，支持空列表和离线服务器，不修改任务属性、`enabled`、`default_on` 或历史记录。PUT 与全局任务修改共用 `probeMu`，提交后只向当前连接的目标 Server 推送任务；前端重新读取分配并刷新当前时间范围的延迟历史。
TCP 与 ICMP 分别由 `probe.tcp` / `probe.icmp` 声明；不能因 Agent 名称或版本推断支持。
任务通过现有 WebSocket 下发独立的完整 desired task list，不进入 Xray / Realm desired state。

Agent 执行 TCP connect 或 ICMP Echo，Panel 验证当前连接、任务状态、分配范围及能力后保存结果。
历史查询沿用管理角色与 Server ACL；前端支持 1h / 6h / 24h 延迟曲线和相应失败率，SQLite 定期清理过期探测记录。
History 继续以当前已启用、已分配且能力支持的任务为展示范围；取消分配后旧记录保留，重新分配后仍可查看保留期内的数据。
权限错误等本机问题不应被展示成 ICMP 丢包；失败和报告间断保留图表空隙。

精确超时、任务上限、结果枚举、窗口统计及 API 字段见 [网络探测协议](docs/agent-api-v1.md#network-probes)。

## 9. Proxy / Xray / Sing-box

Proxy 保存服务端入站配置和内核归属，Client 保存其下独立凭据。VLESS 和 Shadowsocks 使用 Xray；Hysteria2 默认使用 Sing-box，在 Agent 明确声明能力时也可使用 Xray。历史 Proxy 的内核归属保持不变。

节点来源与用途是两个维度：受管来源为 Proxy，外部来源为 Landing；两者各自支持 `node_role=direct|landing`（直连节点 / 落地节点）。字段保存在 `proxies`、`landing_nodes`，只表示 Panel 业务用途，不改变协议、凭据或网络能力。新增及历史节点默认 direct，以保留既有个人订阅分发行为，不根据名称、协议或拓扑推断用途。

Proxy / Landing 的 Create、Get、List、Update API 均包含 `node_role`；创建省略时使用 direct，PATCH 省略时保留，非法值由 Service 拒绝。修改权限沿用 Server ACL 或外部节点所有权。仅修改用途不会写入运行配置、递增 Agent desired-state version 或触发配置通知。受管节点和外部节点分别在原卡片内展示直连 / 落地分类，搜索与拖拽作用于当前分类；排序沿用全量列表及既有 listorder。

配置校验、分享参数和实际下发应使用相同业务来源，避免 UI、分享链接与 Agent 配置出现三套规则。

TLS 可以使用手动证书，或由 Agent 通过受管 acme.sh 申请 Let's Encrypt HTTP-01 证书并续期。
自动 TLS 要求域名指向目标 Agent VPS、TCP 80 可达；证书申请、候选证书应用和续期由 Agent 处理。
Panel 自身 HTTPS 由部署层的 Caddy 管理，两者不是同一证书流程。

REALITY 的公钥、私钥和客户端展示参数分开处理。普通列表 DTO 不应返回私钥或完整客户端凭据。
需要分享信息时，通过已有受权限控制的接口获取。

Agent 管理专属的 Xray 二进制、配置、服务与防火墙规则；不接管任意既有 Xray 安装。
Sing-box 使用受管二进制、UDP 防火墙归属和组件结果。首次使用 Hysteria2 双内核能力时，systemd Agent 将旧共享 Sing-box 入站转换为每个节点一个独立服务；旧共享服务中的节点在首次转换时可能短暂断线。转换后，Hy2 实例配置位于 `/etc/vps-panel/hy2/<节点 ID>/<内核>/`，服务名按节点和内核区分，VLESS 和 Shadowsocks 保持原 Xray 主实例。OpenRC 继续使用原有共享 Sing-box 运行方式。

Panel 将切换请求与已确认内核分开保存，并通过 desired state 下发；Agent 验证候选配置、监听归属和认证回环，记录恢复日志后再切换目标实例和确认跳跃规则。失败时尝试恢复原实例，未知结果保留待处理状态；只有匹配版本的逐节点成功回执才更新 Panel 内核。详情见 [Agent API v1](docs/agent-api-v1.md)。Xray Hysteria2 的客户端计数由独立实例采集，Sing-box 不提供对应计数；Hysteria2 不支持客户端额度。
禁用最后一个 Proxy 与删除最后一条 Proxy 记录不同：前者停用，后者会请求清理受管运行时。
已记录非空 Agent 版本时，删除最后一条记录要求显式清理能力；版本为空时当前入口跳过此检查，不能据此认定远端支持清理。

## 10. Relay / Realm

Relay 描述入口 Server 的监听与目标，支持 TCP、UDP、TCP+UDP。
目标可以是已有 Proxy、Landing 或手动 host / port；引用更新时按现有逻辑同步所涉及 Server 的 desired state。

Relay 是单 Server 上的一条 L4 转发执行规则，只关心 Server、Listen、Protocol、Target、Enabled、Realm desired state 和 Agent 应用结果。创建原因、业务归属、权限、Client 来源及凭据、发布状态、订阅收录和删除时机由 Subscription / Carpool 等上层业务决定，不向 Relay 继续添加业务布尔字段。

Manual Target 当前只是 Relay 的轻量固定目标能力，不代表完整 Port Forward 产品模型；不要求目标 Client 凭据，也不产生普通 Proxy 分享语义或成为个人订阅来源。Carpool 自定义目标的专用分享仍由其业务入口复用来源 Client。若需要独立 ACL、源 IP 白名单、限速、最大连接数、独立流量配额、计费或复杂 UDP 生命周期，应新增 Port Forward 领域，不继续扩展 Relay。

未来需要同时协调两台 Agent 的托管链路，例如 WireGuard 双端中转、SS2022 双端 Tunnel、入口 VPS 与落地 VPS 联动、两端创建 / 应用 / 回滚 / 退役或多跳路径，应新增独立 Tunnel 领域；不能直接塞入当前 Relay。本项目当前不实现 Port Forward 或 Tunnel。

Proxy、Relay、Published Node 和个人订阅节点的 `enabled` 是保存的期望开关，与当前可用性分离。Agent 离线、公网 IP 探测失败或目标地址暂不可用不会写入禁用；Relay 目标无法解析时只跳过本次 Realm 配置。地址恢复使用既有依赖通知后重新生成配置，不需重新启用。管理员禁用、归档、到期和配额规则仍沿用原有业务生命周期。

分享链接的入口地址来自 Relay，协议及认证参数来自目标节点，不能因中转地址改变而丢失目标 TLS / REALITY 参数。
监听端口与 Proxy 共用现有端口预留检查，避免跨模块冲突。

拼车用户的个人中转使用分配给自己的 Client 和受限来源；订阅发布产生的受管 Relay 由订阅业务维护。

拼车节点入口使用 `carpool_node_assignments` 区分 Proxy 和 Relay，多个入口可引用同一用户的目标 Proxy Client。分享通过节点 assignment ID 校验归属；Relay 入口使用该 Client 的凭据和 Relay 的当前入口地址。迁移按用户和 Proxy 回填最小 Client ID，历史重复 Client 原样保留。移除入口保留 Client；删除 Relay 同事务清理其节点引用，存在节点引用时禁止更改 Relay 目标。
普通 Relay PATCH（包括启停、Target、监听地址和端口）及 DELETE 拒绝修改这些托管资源，admin 也不能绕过；Server 不属于现有 Relay PATCH 字段。拼车中转的修改仍经过拼车用户入口，管理员通过专用用户中转入口删除；数量限制由 Carpool 入口在创建事务内校验。普通及拼车中转删除最后一条 Relay 时沿用与 Proxy 相同的清理能力检查。

中转页面复用只读 `subscription_published` 分类：false 为本地中转，true 为订阅发布中转；不增加分类字段。该兼容标识由已有 `subscription_published_nodes.relay_id` 关联派生，只用于托管保护和展示，不扩展其业务含义。发布分类只提供查看和排障，创建、修改、启停及删除仍由「订阅管理 → 发布节点」和 Subscription Service 负责：Subscription 在自己的事务内读取关联、检查套餐引用、协调订阅 Client 并维护 Relay，Relay 的 `CreateTx` / `UpdateTx` / `DeleteTx` 只执行转发参数校验及持久化。`UpdateTx` 返回变更状态，由调用方在同一事务中合并递增 affected Server 的 desired-state version；创建和删除沿用现有版本与操作记录写入。节点用途不限制 Relay target 或 Published Node target，direct 与 landing 仍遵循原有目标规则。

Agent 在专属目录和服务中管理 Realm；清理只针对本项目拥有的运行时和防火墙资源。

## 11. Subscription / Client / Landing

### Client

Client 有独立凭据、启停状态、流量配额和到期时间，实际可用性由业务状态共同决定。
普通 Client 可分配给 `carpool`；订阅系统创建的 Client 具有专门映射与生命周期，不应通过普通管理入口绕过约束。
Client 分享链接及二维码包含连接凭据，应按敏感信息处理。

### Landing

Landing 解析外部 VLESS / Shadowsocks 分享链接，保存协议、地址和必要参数。
当前解析支持有明确边界，例如 VLESS 传输限制及不支持 Shadowsocks plugin；输入按现有解析器校验，不能原样下发任意配置。

私有节点仅所有者访问；公开节点可被有管理权限的用户使用，修改仍限所有者。
这里的公开可见不等于任何登录角色都获得管理 API 权限。Landing 不创建远端服务，也不增加远端流量采集。

### 订阅

管理用户的个人订阅按 owner 隔离，组织可访问的节点来源、节点实例及路由绑定。

机场订阅来源通过 `/api/remote-subscriptions` 管理，仅 admin / vip 可访问，且所有操作按 owner 隔离。`POST /test` 使用提交的地址预览，`POST /{id}/test` 使用已保存地址预览；`POST /{id}/refresh` 更新缓存，`GET /{id}/nodes` 只返回节点元数据。`PUT /{id}` 的 URL 留空表示保留已有地址，非空时显式替换。创建及更新使用 `name`、`url`、`user_agent`、`enabled` 和 `interval_seconds`，间隔范围为 300–604800 秒，按整分钟设置。创建时可传 `mode=manual` 且 URL 留空，默认 `mode=url`；手动来源不参与网络调度。`POST /{id}/import` 以 `multipart/form-data` 的 `file` 字段导入最多 4 MiB，复用现有解析器、加密缓存和刷新租约。格式错误或空内容不替换缓存；不支持的协议可跳过并返回警告。导入不携带流量元数据，因此清空旧上游流量与到期值；网络来源后续成功刷新会替换导入结果。

升级后的历史手动来源可能仍保存加密 URL。刷新和预览根据来源模式决定是否联网，文件导入继续沿用稳定节点标识和现有引用。

Panel 后台按到期时间调度，限制并发和每来源刷新频率；数据库租约阻止同一来源的跨实例并发刷新，并在进程中断后过期回收。抓取与解析成功后在事务内更新缓存，失败保留上次成功结果。缓存按来源和内容身份维持节点 ID，支持顺序变化；地址更新时不会立即删除旧缓存。来源 URL、节点原始名称、显示名称和完整 payload 使用独立 AEAD 用途标识加密；普通 API、审计和错误不返回 URL 或节点凭据。个人订阅可选择整个来源或单个缓存节点，生成时再次检查 owner 并只读取本地缓存；整源动态展开，停用、删除或移除的来源和节点跳过输出，原选择项及绑定保留。共享订阅不读取远程来源。

机场完整 Mihomo YAML 中的顶层 `hosts` 使用相同密钥用途加密缓存，并与节点、状态及 generation 在同一事务替换；URI/Base64、无映射和旧缓存分别保持不可用状态。个人订阅可选一个所属且启用的机场作为 Mihomo 节点域名映射来源，默认不启用；此引用阻止直接删除来源，账号删除仍按原级联处理。生成时关联实际输出的来源节点并检查缓存 generation 未变化，只处理精确域名及安全的别名链；与其他节点、模板 hosts 或 DNS 策略冲突时明确拒绝。定向策略复用模板节点 DNS 上游，为匹配域名指向本机 DNS；保留其余上游、规则和解析模式，缺少兼容 DNS、循环、通配匹配或 fake-ip 模式返回明确错误。若模板未设置监听器，使用 `127.0.0.1:7874`，实际客户端的端口可用性需自行确认。该功能不影响 Base64、Mihomo Provider、Shadowrocket 或共享订阅。

个人订阅来源列表和节点保存 API 使用 `source_type=remote_source` 与来源 ID，或 `source_type=remote_node` 与缓存节点 ID；这两种来源不接受入口地址和端口覆盖。来源级路由绑定在渲染时展开为可用的当前节点，既有绑定 ID 保持不变。

个人订阅节点保存 API 的 `custom_name` 为空字符串时跟随来源，非空时覆盖来源名称。旧请求省略 `custom_name` 时仍可用 `display_name` 提交覆盖名。节点响应中的 `source_name` 是来源当前名称，`custom_name` 是保存的覆盖值，`display_name` 是分配给该节点的生效名称。数据库的 `display_name` 列只保存覆盖值，`NULL` 表示跟随来源，已有名称作为覆盖值保留。自动名称撞名时按实例 ID 分配 `[2]` 等后缀，显式名称和策略保留名优先。整源的名称用于标识选择项，导出仍展开每个缓存节点。

个人订阅分发有权访问的受管 Proxy、外部 Landing、本地中转及所属用户的远程缓存；Proxy 和 Landing 的直连、落地用途均可选，`inspectPersonalSource` 在保存及生成时继续校验权限、凭据和可用状态，订阅发布中转仍被排除。Relay 的目标用途不改变本地中转自身的分发资格。远程 Mihomo YAML 映射保留原字段；URI 转换及其他输出仅接受可保留的字段，无法转换时明确报错。来源级手动路由绑定展开为当前缓存节点，正则匹配复用现有路由解析。

切换 Proxy 或 Landing 的用途不会影响已有个人订阅节点、排序和绑定。历史误引用订阅发布中转时，已有节点保留并显示来源不可用，生成时跳过；不能新增非法来源，也不能借已有 ID 将来源改为非法节点。

个人订阅在列表与生成时检查服务器连接、入口和 Relay 目标地址；`enabled=true` 但 `status!=ready` 时暂时跳过，不更改存储的开关。依赖恢复后下次请求自动重新输出，`enabled=false` 的节点仍被排除。共享订阅保留既有地址不可用错误处理，不因此禁用发布节点或清理订阅 Client。这些检查不新增 DNS 或网络探测。

来源可访问、可新增和运行时 ready 分开判断：停用的 Proxy / Relay 不进入候选，也不能通过保存 API 新增；原节点 ID 和来源未变时允许继续保存，保留停用状态，重新启用来源后自动恢复输出。永久删除来源时，上层 API / 业务入口在同一事务内完成来源删除、个人订阅悬空引用清理及路由绑定裁剪，覆盖普通删除、发布节点删除、Server 永久删除和账号删除。清理只判断来源记录是否真实存在，并顺带修复历史悬空引用；停用、归档保留的记录和暂时不可用的来源不被当作删除。

管理员的订阅分发维护发布节点、套餐、subscriber 资料及相应 Client / Relay；subscriber 通过独立门户访问自己的资源。

订阅用户详情在同一读取事务中返回本周期总量与按共享订阅节点顺序排列的 `node_usage`。明细直接读取 `subscriber_clients` 已应用倍率的 charged bytes，不再次乘倍率；当前发布节点倍率仅用于展示。移除 Client 后的 charged bytes 沿用 `subscriber_usage` 归档，总量与当前明细的正差额显示为历史 / 已移除节点，手动或周期重置继续同时清零归档及当前 charged usage。详情不新增统计表或轮询，链接与二维码复用个人订阅的格式选择及现有四种 URL；管理端 token 重置和 Mihomo 预览 API 保留。

模板、路由配置及绑定由现有 subscription 模块校验，输出 Base64 节点列表、Mihomo YAML 或 Shadowrocket `.conf`。
引用节点的权限、停用、到期、流量限制和删除影响，都应通过该模块已有生成与协调逻辑处理。
公开订阅地址以不可猜测的 Token 授权；Token 重置后旧链接失效，不应记录到日志。

节点解析继续统一使用 `ResolvedSubscriptionNode`。共享订阅由既有 ClientShare 转换，个人订阅沿用 Proxy / Relay / Landing 的解析结果；renderer 不查询节点或凭据。`render.go` 的策略组解析由 Mihomo 和 `render_shadowrocket.go` 共用，保留 RoutingBindings 的节点顺序、IncludeAll、DIRECT / REJECT 及组间引用。

Shadowrocket 的 SOCKS5 行按地址、端口、用户名、密码的顺序写入 `[Proxy]`。IPv6 地址与端口各占一列。Panel 外部 SOCKS5 沿用普通 TCP，凭据按配置字段转义，格式错误按节点序号提示。Panel 的前置代理仅应用于 Mihomo，Shadowrocket 导出原节点，并在配置注释、公开响应的 `X-VPS-Panel-Chain-Warning` 头及管理端预览的可选 `chain_warning` 字段提示直连行为。机场节点自身携带的 YAML `dialer-proxy` 无法安全转换时返回专门的错误。

Shadowrocket renderer 直接生成原生节点。VLESS 的 UUID 写入 `password`，SNI 写入 `peer`，REALITY 写入 `reality=true`、`pbk`、`sid`、`fp`，flow 与 Mihomo 共用处理。SS / SS2022 使用 resolved password。名称和参数按配置值转义，拒绝控制字符，错误不回显凭据。现有组类型仅支持 `select`。规则支持 DOMAIN、DOMAIN-SUFFIX、DOMAIN-KEYWORD、IP-CIDR、IP-CIDR6、GEOIP、RULE-SET。MATCH 转为 FINAL，IP / GEOIP / RULE-SET 保留可用的 no-resolve。末尾 MATCH 指向简单的 `include_all=true` 的 `select` 组时，Shadowrocket 将该组及其引用映射为原生 `PROXY`，使 `FINAL,PROXY` 跟随首页当前选择。含组间引用、手动绑定或正则筛选的默认组继续按原名输出。识别依据分流结构，Mihomo 始终保留原组和 MATCH。Shadowrocket 单独保留大写 `PROXY` 名称，避免节点或自定义组与原生策略冲突。不兼容的规则返回错误。

个人订阅的 `shadowrocket_defaults_json` 按当前方案的策略组 Key 保存可选默认策略。目标类型为 `node`（个人节点实例 ID）、`group`（方案内策略组 Key）或 `builtin`（`DIRECT` / `REJECT`）。`PUT /api/personal-subscriptions/{id}/routing-bindings` 可附带 `shadowrocket_defaults` 按组更新。省略默认策略字段或某个 Key 保留原值，单个 Key 值为 null 时清除。仅提交默认策略改动时保留节点绑定。更换分流方案时清除原方案的默认策略。节点删除、停用或离开组时保留已保存的选择，新请求提交的无效目标返回错误。

`POST /api/personal-subscriptions/shadowrocket-policy-options` 只解析编辑草稿，复用来源授权、名字规范化及策略组解析，仅返回可选成员名称和稳定目标。负节点 ID 只用于草稿，网页在保存节点后将其转换为实际 ID。整源动态展开的成员没有个人节点实例 ID，因此需单独加入订阅才能选为默认项。正式输出确认目标仍是本组成员后添加 `policy-select-name`，失效时省略该参数，管理端预览返回 `policy_warning`。原本映射为 `PROXY` 的组获得有效默认值时保留原组和引用。组名本身是保留名 `PROXY` 时沿用原生策略。

RoutingPreset 是客户端无关的逻辑分流配置。Rule Provider 推荐使用 http / classical / text：Mihomo 的 rule-providers 使用原 URL，RULE-SET 保留 provider 名称；Shadowrocket 直接将同一 URL 写入 RULE-SET，仅验证类型、行为、格式及安全的 http/https URL，不按名称、域名或后缀猜测和改写。YAML、mrs、非 classical 源及不兼容规则明确拒绝，错误包含规则序号、原文、provider 名和具体原因，上下文限制长度。renderer 不下载远程规则，text 源的实际内容兼容性由配置者确认。

新数据库默认十个规则源使用 Blackmatrix7 Surge classical text `.list`。升级仅修改 is_default=1 方案中仍使用旧内置 Clash YAML URL 的 provider URL / format，保留默认 ID、分组、规则、绑定及引用；自定义方案和自定义 URL 不变。

共享 provider 元数据不保证远程列表内每种规则都被两端支持。例如上游 [YouTube Surge 列表](https://raw.githubusercontent.com/blackmatrix7/ios_rule_script/master/rule/Surge/YouTube/YouTube.list) 含有 USER-AGENT，而 [Mihomo 规则解析器](https://github.com/MetaCubeX/mihomo/blob/Meta/rules/parser.go) 不支持该类型；Panel 不过滤或转换远程列表内容，配置预览不能代替客户端加载验证。

模板模型和管理 API 使用 `type`（`mihomo` / `shadowrocket`）与 `content`，类型创建后不可修改，两个 renderer 严格校验类型。数据库沿用原表，将旧 `config_yaml` 列重命名为 `content`，原数据全部标记为 mihomo；保留 ID、内容、启用状态、时间及引用。个人订阅新增 `shadowrocket_template_id`，套餐数据库保留 `template_id` 的 Mihomo 语义并新增 Shadowrocket 引用；Go 与套餐 API 将原引用明确命名为 `mihomo_template_id`。调用模板管理 API 的旧集成需将 `config_yaml` 改为 `type` / `content`，套餐 API 的 `template_id` 改为 `mihomo_template_id`。

两个模板引用分别保存、独立生效：PATCH 省略字段保留原引用，传 null 清除并使用内置模板。新选择必须启用且类型匹配，已有停用引用允许保留，生成时按各客户端回退内置模板；任一引用仍存在时禁止删除模板。Mihomo 保持原有 YAML 校验和动态字段注入。Shadowrocket 使用轻量 section / marker 校验，保存时拒绝缺失或重复 marker、动态区静态条目、重复或未知 section；静态区及内置骨架规则见 [使用说明](README.md#订阅与客户端模板)。

公开输出路径见 [订阅地址](README.md#订阅与客户端模板)。Shadowrocket 使用 `text/plain; charset=utf-8` 与 `.conf` 文件名，沿用 Profile-Title、Profile-Update-Interval、Subscription-Userinfo 等头部。`/auto` 优先识别大小写不敏感的 Shadowrocket UA，其余识别保持原行为；根地址始终返回 Base64。

管理 API 新增 `GET /api/admin/subscription/builtin-shadowrocket`（admin / vip，返回 name / conf）和 `GET /api/personal-subscriptions/{id}/shadowrocket-preview`（admin / vip 且属于当前 owner，返回 conf，禁止缓存）。模板管理写入仍仅 admin；预览和公开输出经过相同节点解析、权限及状态校验。无法转换时预览返回 422，公开输出返回 503 和不含凭据的中文错误。

## 12. Traffic

Server 流量来自 NIC 累计计数的增量，和 Xray Client 流量是两套不同口径。
前者覆盖 VPS 网络活动，后者用于代理凭据及订阅用户统计，不能互相替代或重复累计。

Server 周期流量支持单向或双向计算、限额、周期重置和手动校准。
单向使用发送量，双向使用接收量加发送量；展示和通知复用正式 `TrafficUsedBytes` 计算，包含周期调整值与边界处理。
计数回退、Agent / VPS 重启和周期切换应沿用既有基线及增量逻辑。

Agent 从受管 Xray 的统计获取 Client 数据，通过认证 HTTP 回报。
Panel 累计使用量并协调 Client 配额、到期及订阅用量，必要时更新 desired state。
流量上限是业务控制，不能视为运营商计费的精确替代。

## 13. Notification

[notification](panel/internal/notification) 目前只发送 Telegram 的 Server 离线、恢复、流量阈值通知。
设置入口位于探针页面，仅管理员可读取配置、修改和测试；读取结果不返回 Bot Token 原文。

Panel watcher 使用当前在线连接和正式 Server 流量数据判断事件，跳过不适用的服务器。
离线需要经过宽限期；恢复通知以实际成功发送过离线通知为前提，避免把尚未通知的短暂断连作为恢复事件。

配置及每台 Server 的离线 / 流量通知状态保存在 SQLite，流量提醒按周期和阈值去重。
异步发送器将 Telegram 网络请求与 Agent 消息处理分开；有界队列和有限重试不构成可靠消息队列，也不承诺消息必达。
重启后结合重建的连接状态重新判断，不直接按陈旧的在线记录群发离线消息。

目前没有 CPU、内存、磁盘或 Probe 延迟阈值通知，也没有其他通知渠道。
具体发送重试和错误处理维护在源码与测试中，不在本指南重复参数。

## Mail Service

[mail](panel/internal/mail) 是独立于 Telegram 通知的通用邮件领域。当前账号邮箱验证和邮箱密码重置通过该 Service 发送；以后如增加安全通知或告警邮件也必须复用它，业务 Handler 不直接连接 SMTP。

管理员 API 为 `GET /api/admin/settings/mail`、`PUT /api/admin/settings/mail` 和 `POST /api/admin/settings/mail/test`。三者都由后端执行 admin 权限校验；测试接口使用当前请求中的未保存配置，表单密码留空时复用已保存凭据，并按管理员限制调用频率。SMTP host 是受信任管理员可配置的外连边界，不能向非管理员账号开放。

SMTP 支持 implicit TLS、STARTTLS 和无 TLS。TLS 始终验证证书链与 SMTP 主机名，没有跳过验证的配置；连接、单次命令和整体发送均有超时并响应 context cancellation。正常业务发送在 `enabled=false` 时返回明确错误，但管理员测试不受启用开关限制。

SMTP 密码和机场订阅密文使用 AES-256-GCM 加密，并使用不同的用途标识；GET API、审计摘要和普通错误不返回密码或密文。随机 32 字节 master key 位于 `PANEL_DATA_DIR/mail.key`，首次保存密码或机场来源时以 `0600` 创建，不与密文同库存储。原生升级和 Docker volume 都会保留整个 data dir；管理员 ZIP 备份会把密钥作为独立敏感文件纳入校验、暂存、恢复和失败回滚。数据库存在需该密钥的密文时，备份导出或导入会检查密钥能否解密数据，缺失或错误时明确失败。

账号邮箱的归属和 token 生命周期由 [auth](panel/internal/auth) 管理：`users.email` 只保存 TrimSpace 后转为小写的已验证地址，`email_verified_at` 保存验证时间；待验证地址保存在 `account_tokens.target`。原始 token 使用 `crypto/rand` 生成，邮件发送 raw token，数据库只保存 SHA-256；token 一次性使用、30 分钟过期，同账号重发至少间隔 60 秒并使旧 token 失效。首次绑定或更换都要求当前密码，验证完成前保留原邮箱，最终占用检查、邮箱更新和 token 消费在同一事务中完成。

验证邮件和密码重置邮件的绝对链接只使用部署配置中的可信 `PANEL_DOMAIN`，不从请求 Host、Origin 或转发头推导。SMTP 未启用、域名不可用或发送失败时不会留下可用的新 token。四种角色通过共享的 `AccountEmailSettings` 使用同一组 Account API；当前不提供邮箱解绑。

`GET /api/account/email` 返回当前邮箱、已验证状态和待验证邮箱；`POST /api/account/email/request` 接收 `email` / `current_password`，`POST /api/account/email/resend` 接收 `current_password`，均要求登录并执行既有 Session origin 校验。公共 `POST /api/auth/email/verify` 只凭一次性 token 验证对应账号，无需原 Session。邮箱由 `lower(email) WHERE email IS NOT NULL` 唯一索引保障；普通账号列表与审计只使用掩码邮箱。邮箱验证不撤销 Session，现有管理员审批密码重置流程保持独立。

## 14. Auth / Access Control

[auth](panel/internal/auth) 负责初始化、账号、邀请、密码和会话；API Handler 执行角色及资源访问校验。

| 角色 | 主要边界 |
| --- | --- |
| `admin` | 系统设置、账号、邀请、通知、探测任务、备份、订阅分发等；管理资源仍检查相应 ACL |
| `vip` | 管理可访问的 Server / Proxy / Relay / Landing 和自己的个人订阅 |
| `carpool` | 拼车用户门户、分配的 Client 节点和授权的个人中转 |
| `subscriber` | 独立订阅门户和自己的套餐资源 |

这里的 User / Account 表示四种角色的所有账号；Carpool 只表示 `carpool` 拼车角色。`requireManager` 对应 admin / vip；拼车用户和订阅用户有分别受限的路由，不应仅用“已登录”代替这些门禁。
Server 的公开可见性不赋予拼车用户管理权限。具体敏感操作还会额外要求 admin。

首次初始化只创建管理员。管理员可生成一次性、有效期 24 小时的邀请，角色为 vip / carpool / subscriber，默认 vip。
用户名去除首尾空白后使用 3–64 个 ASCII 字母、数字、点、下划线或连字符，数据库比较区分大小写。
密码按 UTF-8 字节长度校验为 6–72 字节，使用 bcrypt；已有 Session 和密码变更 / 重置流程需一起考虑。

登录 API 继续接收 `username` / `password`，其中 `username` 可填写用户名或已验证邮箱。identifier 去首尾空白后，含 `@` 时复用 Mail 的邮箱解析和小写规范化，否则按原有大小写敏感用户名查询；不会使用模糊的 username/email OR 查询。邮箱登录要求 `email_verified_at IS NOT NULL`。登录限频按 IP 和规范化 identifier 工作，所有凭据错误使用相同响应。

公开 `POST /api/auth/password-reset/email/request` 接收 `identifier`，只向账号当前已验证邮箱发送链接；账号不存在、无验证邮箱、账号级限频或 SMTP 发送失败均返回相同的 202 accepted，不创建伪审计。SMTP 关闭或可信域名缺失可作为全局不可用状态返回。请求按 IP / 规范化 identifier 原子计数，同账号 token 创建间隔至少 60 秒；发送失败使该 token 失效且保留限频时间，日志不输出上游消息内容。

邮箱找回复用 `account_tokens` 的 `reset_password` purpose、`token.New()` / `token.Hash()` 和 Mail Service；数据库只保存 SHA-256，target 为发送时的已验证邮箱。链接一次性使用、30 分钟过期，重发使旧 reset token 失效，邮箱验证与密码重置的 active 索引独立。公共 `/reset-password` 页清除 URL query 并仅在内存保留 token，`POST /api/auth/password-reset/email/confirm` 接收 token / new_password，不自动登录。

确认重置时重新检查当前已验证邮箱仍等于 token.target，在同一事务内更新密码、消费所有 reset token、删除全部 Session 和 pending 管理员密码申请，避免旧批准覆盖新密码。正常 ChangePassword、管理员批准和已验证邮箱更换也通过共享事务 helper 使旧 reset token 失效；未批准的审核不会撤销邮箱 reset。原管理员审核 API、表和权限保持兼容，作为无可用邮箱或邮件服务不可用时的备用方式。

隐藏按钮只是 UI 行为。新增读写 API、分享、导出或订阅来源时，后端必须独立校验对应角色与资源权限。

MCP 使用 Go SDK 的无状态 Streamable HTTP 处理 `/mcp`，管理接口使用管理员 Session，MCP Bearer Token 不可访问管理接口。令牌仅保存 SHA-256，每次请求重新检查开关、过期 / 撤销状态和所属账号当前管理员角色；写工具还要求 `read_write` 和独立写开关。旧审批计划不再可执行，迁移将历史待处理计划标记撤销，并把旧的单能力读写令牌降为只读，保留历史审计。直接写工具复用现有资源校验和业务处理，输出白名单字段并区分持久化与 Agent 同步；重命名支持 `dry_run`。项目级 Skill 见 [.agents/skills/vps-panel](.agents/skills/vps-panel/SKILL.md)。生产反向代理配置与连接方法见 [README](README.md#mcp-集成)。

MCP 分类管理及排序复用服务器分类业务；远程订阅管理按所有者隔离，导入内容视为敏感输入，普通结果只返回来源和节点摘要。探针、服务器白名单及 Proxy / Relay 查询继续复用原有管理权限和 Server ACL。白名单写入区分保存和 Agent 同步，探针任务下发不等于网络探测成功。

## 15. Database / Migration / Backup

SQLite 使用单连接、外键和 WAL。schema 定义见 [schema.go](panel/internal/database/schema.go)，版本迁移入口见 [versioned_migrations.go](panel/internal/database/versioned_migrations.go)。
`vp db check` 通过不执行 migration 的只读入口检查 SQLite 完整性、外键和关键业务引用；`vp db repair` 停止 Panel 后先用 `VACUUM INTO` 创建私有一致快照，只在事务内清理纯排序表 orphan，并在提交前复检完整性和外键。业务表异常必须人工处理。升级预检因数据库校验失败时，installer 保留独立诊断 binary 并更新 `vp`，使旧 Panel 回滚后仍可执行这两个命令；升级成功后删除该临时 binary。
旧库兼容转换由现有迁移代码衔接；版本号以源码为准，不在文档维护迁移历史清单。

数据库改动必须同时覆盖：

- 空库初始化后的最终 schema。
- 已有数据库的版本升级路径。
- 迁移测试中的数据保留、外键、唯一性、默认值和重复启动行为。

仅修改 `CREATE TABLE IF NOT EXISTS` 无法升级已有表。重建表时需验证外键引用、索引及自增序列等原有约束。
不要用删除用户数据库来替代 migration。

管理员备份导出通过 SQLite 快照生成 ZIP，并包含 manifest、校验信息及相关部署配置；存在邮件加密 key 时也会作为独立敏感文件一起备份。
导入验证归档和数据库后暂存，Panel 重启时替换数据库；迁移成功后提交，否则尝试回滚旧库。
备份域名必须与当前 Panel 匹配，不能把它当作自动重写所有 Agent 地址的工具。

备份包含凭据与业务数据，应按敏感文件保管；它不备份各 Agent VPS 的整个文件系统。
原生安装器的升级快照与用户导入 / 导出备份用途不同，修改其一不能假定另一个自动覆盖。

## 16. Frontend

[App.vue](web/src/App.vue) 使用 Vue 状态切换页面，当前没有 Vue Router 或 Pinia。
管理入口包括概览、探针、服务器、代理、中转、订阅、账号、拼车和审计等页面，按角色显示；carpool / subscriber 使用各自门户。

页面逻辑优先放在现有 views / composables，局部展示放在对应领域组件。
API 访问复用 [api/client.ts](web/src/api/client.ts)，类型与后端 DTO 保持一致，格式化函数和 CSS 变量沿用现有实现。
Naive UI 提供表单、表格、对话框等基础 UI；响应式布局在共享样式和组件中维护。

[drag.ts](web/src/drag.ts) 统一拖拽预览、边缘自动滚动和清理；[reorder.ts](web/src/reorder.ts) 提供顺序移动、持久化和失败恢复。
Server / Proxy / Relay / Landing / 用户 / 个人订阅 / 发布节点列表复用后端 listorder，顺序是当前用户的偏好，不应递增 Agent 配置版本。
个人订阅节点和路由编辑器的顺序属于其自身配置数组，不能机械改用全局列表顺序表。

轮询和拖拽需要协调，避免刷新覆盖正在调整的顺序。组件卸载应清理监听器、计时器及未完成请求。
Monitor 继续共享 Server 数据源，探测任务和通知配置使用各自 API，不再创建另一套 Server 状态缓存。

## 17. Deployment / Release

原生安装与 `vp` 操作见 [README](README.md)，不在此重复安装命令。
Panel 安装器需要 systemd；Agent 安装器根据 systemd / OpenRC 选择服务配置。

Agent 安装及升级脚本检查 `nft`，缺失时提示中国入站过滤需要手动安装 nftables。Agent 自升级由独立 helper 完成，正常 desired-state 协调不会调用包管理器。

同机运行时的核心隔离：

| 内容 | 原生默认位置 |
| --- | --- |
| Panel 程序 / 数据 | `/opt/vps-panel/panel` / `/var/lib/vps-panel/panel` |
| Panel 环境配置 | `/etc/vps-panel/panel/environment` |
| Agent 程序 / 凭据 | `/opt/vps-panel/agent` / `/etc/vps-panel-agent/config.json` |
| 受管 Xray / Realm | 各自专属目录与服务，由 Agent 管理 |

Panel 更新、卸载和历史布局迁移不得跨越其资源边界删除同机 Agent 或受管内核。
Agent 清理也不得删除非本项目拥有的服务、目录和防火墙规则。

Panel 本地运行读取 `PANEL_LISTEN_ADDR`、`PANEL_DATA_DIR`、`PANEL_WEB_DIR`；默认分别为 `127.0.0.1:8080`、`data`、`../web/dist`。
原生安装另外保存公开地址 `PANEL_DOMAIN` 和代理管理方式 `PANEL_PROXY_MODE=caddy|external`。caddy 新安装默认监听 `127.0.0.1:8080`，external 新安装默认监听 `0.0.0.0:8080`；升级保留环境文件中的有效域名、监听地址和代理模式。
只有 caddy 模式管理 `/etc/caddy/vps-panel.caddy` 及 Caddyfile 中对应的精确 import。缺少 `PANEL_PROXY_MODE` 的旧安装仅在两项所有权标记都存在时推断为 caddy，否则推断为 external。IP 模式和 Compose 的对外端口不同，以 README 的对应安装方式为准。

Gitea Release workflow 对 `v*` tag 构建 Linux amd64 / arm64 的 Panel 和 Agent，版本由构建参数注入。仓库需启用 Actions，配置带 `ubuntu-latest` 标签的在线 Runner，并允许任务令牌写入 Release。
Panel 压缩包带构建后的 Web；`SHA256SUMS` 当前覆盖 Agent 文件。手动 workflow dispatch 可构建，但发布 Release 的步骤以 tag 为条件。
发布验证应对应 tag 的实际 commit 和上传产物，不能只看本地代码或工作流已启动。
工作流先创建草稿并上传全部附件，完成后才公开；上传失败时保留草稿，需检查并处理草稿后再重试。

## 18. Security

认证凭据、分享密钥、私钥及备份内容均为敏感数据。
普通列表、审计记录、错误响应和日志应只暴露完成该操作所需的信息。
Telegram Token 保存在数据库中，读取 API 的遮蔽不等于数据库加密。

Panel 与 Agent 的公网连接推荐 HTTPS / WSS，网络层加密不替代 Token 与后端授权。
capability 只描述支持能力，不是额外的授权凭据，也不能证明第三方 Agent 的可信程度。

Agent 执行的操作限定为已定义的配置、探测、诊断和生命周期流程，不提供任意命令执行接口。
路径、端口、下载、归档和外部输入校验应复用已有边界；日志中的上游错误也要检查是否含凭据。

## 19. Testing

以下命令在相应目录执行。根据改动范围选择相关测试；核心 backend、schema 或协议修改运行完整 Go 测试。

Go（从仓库根目录进入 `panel`；第一条格式化实际改动文件）：

```bash
cd panel
gofmt -w path/to/changed.go
go test ./...
go vet ./...
go build ./...
```

`path/to/changed.go` 是待替换的路径，不是仓库内固定文件。
若只验证局部改动，可将 `go test ./...` 换为实际受影响的 package，并覆盖调用方的关键行为。

Frontend（从仓库根目录进入 `web`）：

```bash
cd web
npm ci
npm test
npm run build
```

原生 Panel 安装、升级、回滚和 Caddy 资源隔离使用：

```bash
bash scripts/test-panel-layout.sh
```

`npm run build` 包含 `vue-tsc --noEmit` 和 Vite 构建。项目没有 `npm run lint` 脚本。
测试重点是权限、状态转换、解析、配置生成、流量边界、迁移和真实交互，不为简单 getter 堆覆盖率。

纯文档修改检查 Markdown 渲染、相对链接、代码块、命令与真实行为的一致性，不必运行无关的昂贵业务测试。
运行不了的验证需要注明环境原因，不能以“预计通过”替代实际结果。

## 20. 开发工作流

先从入口路由、领域 Service、schema 与对应页面找到真实行为，再搜索可复用实现。
确认当前任务所需的最少文件，按现有结构修改，补齐受影响的关键验证。

涉及协议或 capability 时同步 [Agent API v1](docs/agent-api-v1.md)；涉及用户安装、支持范围和可见功能时同步 README。
架构变动更新本文，AI 的稳定执行约束维护在 AGENTS，开发历史留在 Git / Release。

提交前检查 diff 范围、凭据泄露、未使用代码及文档链接，报告实际完成内容、主要文件、验证和已知限制。
具体执行要求以 [AGENTS.md](AGENTS.md) 为准。
