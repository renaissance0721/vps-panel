# VPS Panel

VPS Panel 是一个轻量的多 VPS 管理面板，集服务器管理、代理节点、中转、订阅和轻量探针于一体。

Panel 与 Agent 通过认证 WebSocket 保持连接，统一管理 VPS 状态、Xray / Sing-box / Realm 配置、流量和网络探测。

## ✨ 功能

| 功能 | 当前支持 |
| --- | --- |
| 服务器 | 系统信息、在线状态、分组、访问权限、到期与续期信息 |
| 轻量探针 | CPU / RAM / Disk、网络速度、周期流量；TCPing / ICMP Ping 与 1h / 6h / 24h 延迟历史 |
| Telegram | Server 离线、恢复和流量阈值通知 |
| 邮件服务 | 可选的标准 SMTP 配置、管理员测试邮件与账号邮箱验证，支持 TLS、STARTTLS 和无 TLS |
| 代理节点 | 直连 / 落地分类；Xray 的 VLESS、Shadowsocks 2022，以及 Sing-box / Xray 的 Hysteria2 |
| 中转 | 受管 Realm；TCP、UDP、TCP+UDP；目标可选代理节点、外部节点或手动地址 |
| 外部节点 | 导入 VLESS / Shadowsocks / 认证 SOCKS5 分享链接，支持直连 / 落地用途分类。SOCKS5 可用于 Mihomo 和 Shadowrocket 个人订阅 |
| Client 与流量 | 独立凭据、流量配额、到期控制、分享链接与二维码；Server / Client 流量统计 |
| 订阅 | 个人订阅、订阅套餐与专用用户入口、Mihomo / Shadowrocket 完整配置、路由配置与绑定 |
| Agent | 一次性注册、自动重连、配置同步、诊断和官方 Agent 自升级 |
| 管理 | 四种用户角色、列表拖拽排序、备份导入导出、审计日志 |

## 🚀 快速开始

原生安装使用 systemd，推荐 Debian / Ubuntu。以下命令在目标 Linux VPS 执行，需要 root 权限。

### IP 安装

```bash
curl -fsSL https://git.lvrin.com/refrain/vps-panel/raw/branch/main/scripts/install-panel.sh | sudo bash -s -- \
  --domain :80 \
  --proxy-mode external
```

安装后访问 `http://服务器IP:8080`，首次打开页面创建管理员账号。

管理员可在服务器页管理分类；每台服务器可分配多个分类，并可在服务器页和探针页筛选。分类筛选时请先切回“全部”再拖动调整服务器顺序。
此处 `:80` 是脚本的无域名标记；原生安装的访问端口仍为 **8080**，请放行该端口。

### 域名 + Panel 自管 HTTPS

先将域名解析到 Panel 所在 VPS，并确保 TCP 80 / 443 可从公网访问：

```bash
curl -fsSL https://git.lvrin.com/refrain/vps-panel/raw/branch/main/scripts/install-panel.sh | sudo bash -s -- \
  --domain panel.example.com \
  --proxy-mode caddy
```

将 `panel.example.com` 替换为自己的域名。脚本配置 Caddy 和 HTTPS，完成后访问 `https://panel.example.com`。
公网部署推荐此方式；Caddy 的自动安装适配 Debian / Ubuntu。

### 已有外部反向代理

已有 Nginx、Nginx Proxy Manager、Traefik 或 Cloudflare Tunnel 时使用 external 模式：

```bash
curl -fsSL https://git.lvrin.com/refrain/vps-panel/raw/branch/main/scripts/install-panel.sh | sudo bash -s -- \
  --domain panel.example.com \
  --proxy-mode external
```

external 模式默认写入 `PANEL_LISTEN_ADDR=0.0.0.0:8080`，由用户把外部反向代理指向该地址；可用 `--listen-addr HOST:PORT` 显式修改。此模式保留实际公网域名，但安装、更新、域名修改和卸载都不管理 Caddy。

### 系统与架构

| 组件 | 安装环境 | Release 架构 |
| --- | --- | --- |
| Panel 原生安装 | Linux + systemd，推荐 Debian / Ubuntu | amd64、arm64 |
| Agent | Linux + systemd；或 Alpine Linux + OpenRC | amd64、arm64 |
| Panel Docker | 可运行 Docker Compose 的 Linux 主机 | 构建方式见下文 |

Agent 安装器按服务管理器选择 systemd 或 OpenRC；OpenRC 环境需要 `supervise-daemon`。

Agent 安装和脚本升级会检查 `nft`。需要中国 IP 入站过滤时，请在服务器上安装 nftables，并确保内核和当前容器允许 Agent 管理其所在网络命名空间的防火墙。面板内的一键自升级使用独立流程。

服务器详情中的中国 IP 入站限制支持由管理员设置最多 128 条来源 IP / CIDR 白名单；填写目标服务器实际看到的来源地址。白名单仅排除此项限制，不影响 SSH、其他防火墙规则或服务认证。关闭限制后白名单仍会保留；保存后需查看 Agent 配置同步状态，旧 Agent 须升级后才支持白名单。

## 🖥️ Agent

1. 在 Panel 的服务器页面创建 Server。
2. 由管理员生成一次性 Agent 安装命令。
3. 在目标 VPS 以 root 执行页面提供的命令。
4. Agent 注册成功后连接 Panel，服务器状态与指标会自动更新。

使用页面生成的完整命令，避免手动拼接安装令牌。Agent 支持自动重连、Metrics、Probe 和受管 Xray / Sing-box / Realm 配置同步。
管理员可升级符合条件的官方 Agent；第三方 Agent 的可用功能取决于其声明的能力。

正常移除 Server 会请求兼容 Agent 清理受管服务并自卸载，成功后归档服务器。
离线或不兼容 Agent 可由管理员强制移除 Panel 记录，但目标 VPS 上的残留需要自行清理。

实现第三方 Agent 请阅读 [Agent API v1](docs/agent-api-v1.md)。

### 自动 TLS

VLESS TLS 和 Hysteria2 支持手动证书，也支持通过 Let's Encrypt HTTP-01 申请证书。
自动申请时，节点域名应正确解析到对应 Agent VPS，并保持该 VPS 的 TCP 80 可访问；Agent 负责自动续期。

Panel 页面使用的 HTTPS 与代理节点的 TLS 证书分别管理。

### Hysteria2

创建 Hysteria2 节点时默认使用 Sing-box；支持独立实例的 systemd Agent 也可以选择 Xray，并在编辑节点时申请切换内核。填写 UDP 监听端口、证书域名和客户端名称；可选设置带宽和 Salamander 混淆。Xray 选项和内核切换需要 Agent 明确声明对应能力；OpenRC 和旧 Agent 继续使用原有 Sing-box 运行方式。

节点切换期间该节点可能短暂断线。首次将旧共享 Sing-box 服务转换为逐节点实例时，同一旧服务中的其他 Hysteria2 节点也可能短暂断线；完成转换后，各节点独立运行。面板显示切换中时保留原内核，收到 Agent 的成功确认后才更新；失败时显示原内核和失败状态。

受管内核版本更新时，Agent 会验证下载的固定版本和现有受管配置，并保存可恢复的二进制备份；已运行的实例不会仅因文件替换而重启。候选通过检查并完成安装后会删除备份，因此后续实例启动失败时不能保证自动恢复旧二进制，升级后仍需在测试环境检查连接与回滚。

可选的 UDP 端口跳跃使用独立的 nftables NAT 表，将选择的端口范围重定向到基础监听端口。跳跃范围须在 1024–65535 内，最多 10000 个端口，且不能包含基础端口；Panel 会检查受管 UDP 端口冲突。Agent 在声明相应 IP 版本能力前探测 nftables 和 inet NAT，应用前只读检查 nftables 及可用的 iptables-legacy NAT 规则；无法判断是否冲突或读取失败时会拒绝应用。旧版本保存的超限范围不会被自动修改，须手动调整后才能由新 Agent 同步。主机防火墙和云安全组仍需手动放行，实际公网连通需验证。

当跳跃范围内存在已连接的 UDP socket 时，Agent 会保守报告冲突：这类 socket 既可能是出站客户端，也可能接收特定对端的数据，不能仅凭状态码确认用途。

分享链接和 Mihomo 配置包含跳跃端口范围；端口切换间隔由客户端决定。启用时必须自行在云服务商安全组、上游 NAT 和其他主机防火墙中开放或转发整个 UDP 范围，Agent 无法代替这些设置。

请在主机和服务商侧放行或转发相应 UDP 端口；NAT VPS 还需确认公网 UDP 映射。自动签发证书另外需要域名解析到该服务器并开放公网 TCP 80。页面显示的应用成功不等于公网连通，可从外部网络导入客户端链接测试。

应用失败时先查看服务器详情中的实例和端口跳跃组件结果，再核对证书有效期、域名、UDP 监听端口和 Agent 日志。旧共享服务可用 `journalctl -u vps-panel-sing-box` 查看；逐节点 systemd 服务名为 `vps-panel-hy2-<节点 ID>-<内核>`。OpenRC 环境请查看系统服务日志。

IPv4 监听由 IPv6 双栈 socket 承载时，Agent 通过 Linux socket diagnostic 检查该 socket 的 `IPV6_V6ONLY` 状态；若内核不支持诊断或权限不足，Agent 会拒绝确认监听，避免错误地认定 IPv4 可用。

每个客户端使用独立密码，可复制 `hysteria2://` 链接或显示二维码。URI/Base64 和 Mihomo 订阅输出支持 Hysteria2；Shadowrocket 完整配置输出目前不支持 Hysteria2，会返回错误。Xray Hysteria2 可记录客户端流量，可作为共享订阅的直连或 UDP 中转发布节点；Sing-box Hysteria2 不提供客户端流量统计，不能用于共享订阅发布节点。两者均不支持为普通客户端单独设置流量额度。

### 探针与通知

在探针页面查看资源状态和网络延迟。管理员可配置 TCPing / ICMP Ping 任务并手动选择当前执行服务器。
服务器基本信息可手动选择地区；探针卡片和详情标题优先显示手动地区的本地 SVG 旗帜，清除选择后恢复按公网 IP 自动识别。Panel 优先使用 Agent 明确上报的公网 IPv4，其次公网 IPv6，通过 [country.is](https://country.is/) 查询国家/地区（会向该服务发送所选公网 IP）；未手动选择且识别失败时不显示旗帜，也不影响上报。详情基础信息只展示公网地址，不展示接口地址列表。
也可打开某台服务器详情，在“网络延迟 → 编辑监测”中搜索并选择这台服务器要执行的现有任务；支持全选当前搜索结果、清空及保存空列表，不影响其他服务器。全局停用或 Agent 暂不支持的任务仍可分配，离线服务器的设置将在下次连接后生效；保存后自动刷新当前延迟视图，取消分配不删除历史记录。
“默认应用到以后新增的服务器”仅让未来创建的 Server 自动继承，不影响当前未选择的服务器；关闭开关也不会移除已经继承的分配。
尚未声明探测能力的服务器保留分配，Agent 支持对应能力后才会收到任务。
延迟图支持 1h / 6h / 24h；CPU、内存和磁盘目前展示最新指标，暂未提供资源历史曲线。

管理员在探针页面配置 Telegram Bot Token 和 Chat ID，并可发送测试通知。
支持离线宽限、恢复提醒、流量首次阈值、后续提醒步进和用尽提醒。

### 邮件服务

管理员可在“系统设置”中配置任意标准 SMTP 服务；SMTP 服务器可以与 Panel 部署在不同主机，也不要求使用相同域名。
支持 implicit TLS（通常为 465）、STARTTLS（通常为 587）以及无 TLS；无 TLS 可能明文传输认证信息和邮件内容，不推荐使用。
测试邮件直接使用当前表单内容，因此可以在保存前验证 `smtp.example.com`、`noreply@example.com` 等实际配置。

邮件服务是可选功能。未配置或停用 SMTP 不影响现有服务器、Agent、代理、中转、订阅、探针和 Telegram 通知。
启用 SMTP 且配置可信的 `PANEL_DOMAIN` 后，admin、vip、carpool、subscriber 均可从账户菜单绑定、验证或更换邮箱；验证完成前不会覆盖原邮箱。四种角色都支持“用户名或已验证邮箱 + 密码”登录，邮箱不是必填项，未验证邮箱不能用于登录或找回密码。

忘记密码时可选择“邮箱找回”或“管理员审核”。邮箱找回只向账号已经验证的邮箱发送一次性链接，30 分钟内可设置新密码；成功后全部登录会话失效，需要重新登录。没有可用的已验证邮箱，或邮件服务不可用时，仍可提交新密码等待管理员审核。邮箱更换或任何方式成功修改密码后，旧的邮箱密码重置链接会失效。

## 🔐 用户与权限

| 角色 | 用途 |
| --- | --- |
| `admin` | 系统管理、账号与邀请、探测任务、通知、订阅分发，以及有权访问的服务器资源 |
| `vip` | 管理有权访问的服务器、代理和中转，维护自己的个人订阅 |
| `carpool` | 使用分配给自己的节点，并在授权范围内管理个人中转（拼车用户） |
| `subscriber` | 使用订阅套餐和专用订阅入口，查看自己的节点、流量及到期信息 |

首次初始化创建管理员，后续账号通过管理员管理或邀请加入。
用户名区分大小写。服务器访问权限由后端校验；完整权限边界见 [开发指南](DEV.md)。

Server 的公开 / 私有访问范围仅用于 `admin` / `vip`：公开对所有管理账号可见，私有仅对指定管理账号可见。
`carpool` / `subscriber` 继续使用独立门户、Client 分配和订阅权限。

<a id="mcp-只读集成"></a>

## MCP 集成

管理员可在「系统设置 → AI / MCP 集成」启用默认关闭的 MCP 服务，并创建 `read` 或 `read_write` 令牌。写操作总开关单独控制且默认关闭；启用后读写令牌可直接执行已提供的管理工具。令牌绑定创建者，仍受管理员身份和服务器访问权限限制，过期、撤销或创建者降权后失效。令牌仅创建时显示一次，请通过 HTTPS 使用并妥善保管。

从旧审批版本升级时，原只读令牌继续有效；原仅授权服务器重命名的读写令牌会降为只读，避免自动扩大权限，需要写入时请创建新读写令牌。旧待审批计划会失效，历史审批审计予以保留。

当前工具覆盖服务器、Proxy、Relay、订阅管理和监控等领域。服务器、代理、中转、外部节点、用户、个人订阅和订阅发布节点支持个人列表排序，排序工具需要完整的可见资源 ID，并支持 `dry_run`。服务器重命名也支持 `dry_run`；分流 INI 提供独立的校验与预览工具。Proxy / Relay 返回的 Agent 同步状态与 Panel 保存状态分开，网络连通性需另行验证。服务器创建不会通过 MCP 返回 Agent 注册令牌，请在 Panel 中生成安装命令。Codex 可使用项目内 [VPS Panel Skill](.agents/skills/vps-panel/SKILL.md) 辅助选择和组合工具。

MCP 还支持代理客户端、外部节点、服务器访问权限与流量校准，以及 Agent 注册和升级。分享链接和 Agent 注册命令含敏感凭据，须由读写令牌显式请求；Agent 注册命令要求面板配置可信公网域名。配置保存、Agent 同步和升级完成属于不同状态，请查询状态确认。

在运行 Codex 的环境设置 `VPS_PANEL_MCP_TOKEN` 后，在管理页面复制并执行生成的 `codex mcp add` 命令。令牌应由运行 Codex 的进程环境提供，不要写入命令示例；可用 `codex mcp list` 检查配置。连接语法见 [OpenAI MCP 文档](https://learn.chatgpt.com/docs/extend/mcp?surface=cli)。

工具读取 Panel 已保存的数据，不执行远程命令或主动网络探测。网速没有服务器端相邻样本时标记为不可用；中转健康检查只分析现有配置。最近的工具调用在管理页查看。原生部署通过本机反向代理转发时，须正确配置 `PANEL_DOMAIN`。

## 订阅与客户端模板

分流方案支持可视编辑和 INI 导入、导出；INI 的受支持语法、正则节点匹配及客户端限制见 [分流 INI 文档](docs/routing-ini.md)。

受管节点和外部节点各自在原卡片内切换“直连节点 / 落地节点”，新增、导入和历史节点默认直连，可在编辑表单修改用途。用途分类不改变节点协议或连接配置；SOCKS5 不支持作为服务端中转目标。

个人订阅可添加有权访问的受管 Proxy、外部 Landing 和本地中转，直连与落地用途均可选择；变更用途不会改变已有订阅节点或路由绑定。中转页面的“订阅发布”分类只供查看，此类中转由「订阅管理 → 发布节点」统一维护。

管理员和 VIP 可在「订阅管理 → 机场订阅」管理各自的远程来源，测试、手动或定时刷新并查看缓存节点。来源地址和节点内容加密保存，列表不展示原始地址或凭据；刷新失败保留上次成功的缓存。个人订阅可选择整个来源或单个缓存节点；整源会包含刷新后的当前节点，停用或删除的来源不会输出。共享订阅不使用机场节点。Mihomo 保留导入的 YAML 字段，URI 转换、Shadowrocket 和 Base64 仅支持可安全表示的参数，不兼容时返回错误；可在个人订阅编辑器中预览已保存的配置。

机场订阅支持创建不需要地址的手动来源，并从本地文件导入 Mihomo / Clash YAML、Base64 内容或纯文本节点链接；现有网络来源也可导入文件。文件最大 4 MiB；无效或空文件不会覆盖原有缓存，不支持的协议会显示警告。手动来源不会自动联网；网络来源导入后仍会按原计划刷新，成功刷新可能覆盖导入的缓存。

个人订阅可在 Mihomo 设置中选择一个机场来源，自动继承该来源中与实际输出节点域名精确匹配的 `hosts` 映射；默认关闭。先刷新网络来源或重新导入完整 Mihomo YAML，再更新客户端订阅；Base64 / 节点链接不包含映射。映射通过节点专用 DNS 策略生效，保留当前模板的 DNS 上游和解析模式；第一版要求启用 DNS、使用 redir-host（或默认模式）并配置代理节点 DNS。若无监听地址则设置本机 `127.0.0.1:7874`，客户端须确保端口可用。模板或其他节点与机场映射冲突时预览和生成会报错，不自动覆盖；如曾手工配置固定机场映射，启用自动继承前应在预览中确认或移除重复的旧映射。机场来源不可用、未刷新或不含映射时需要先处理来源或关闭此功能。

升级时，原先仅通过 Windows 本地刷新的来源自动转为手动来源。原加密地址、缓存节点、流量和到期信息以及个人订阅引用均保留。可在「机场订阅 → 导入文件」更新缓存。

已停用的代理和中转不出现在个人订阅的添加候选中；已经选中的节点保留停用状态，重新启用来源后自动恢复。永久删除来源时，同时清理个人订阅中的对应节点及策略组绑定；如果来源被选为机场域名映射来源，须先取消该选择。

拼车用户创建的个人中转也不能通过普通中转 API 修改、启停或删除（包括管理员）。目标修改和删除使用拼车用户入口，管理员可在「拼车面板」中删除用户中转。

管理员可在拼车面板分配直连 Proxy 或指向 Proxy 的普通中转。相同目标 Proxy 的多个入口共享用户 Client 的凭据、流量和到期设置；停用的中转保留已分配节点，但不能用于新分配或分享。移除节点入口时保留 Client 和用户中转。

个人订阅地址前缀为 `/sub/personal/<token>`，共享订阅为 `/sub/<token>`；两者使用相同的输出后缀：

| 后缀 | 输出 |
| --- | --- |
| 无后缀 | Base64 节点列表，保持原有兼容行为 |
| `/mihomo` | Mihomo 完整 YAML 配置 |
| `/shadowrocket` | Shadowrocket 完整 `.conf` 配置 |
| `/auto` | 按 User-Agent 选择；Shadowrocket 返回 `.conf`，Clash / Mihomo / Clash Verge / FlClash / Stash 返回 YAML，其他客户端保留原有识别行为 |

个人订阅额外支持 `/mihomo-provider`，只输出所选本地节点的 Mihomo 代理集合。节点可配置独立的前置策略组；客户端合并示例和格式限制见 [Mihomo 链式代理](docs/mihomo-chain.md)。

在个人订阅卡片中可复制 Shadowrocket 地址、预览最终配置。将该地址添加到 Shadowrocket 的配置文件 URL 导入入口；它包含节点、策略组和规则，不能按普通节点二维码导入。共享订阅用户可在自己的门户复制对应地址。

管理员在现有“客户端模板”区域创建 Mihomo 或 Shadowrocket 模板。个人订阅与共享套餐分别选择两种模板，留空使用对应内置模板；停用模板的已有引用保留，生成时回退到对应内置模板。旧 Mihomo 模板与选择在升级时保留。

Shadowrocket 模板保留 `[General]`，可添加 `[Host]`、`[URL Rewrite]`；`[Proxy]`、`[Proxy Group]`、`[Rule]` 必须分别包含唯一的独立行 `{{PROXIES}}`、`{{PROXY_GROUPS}}`、`{{RULES}}`，不能放入旧节点或规则。策略组和规则统一来自分流方案与节点绑定。

Shadowrocket 支持 VLESS（TCP，含 REALITY）、Shadowsocks / SS2022、兼容的机场 Trojan 节点、认证 SOCKS5 外部节点和 `select` 策略组。SOCKS5 以独立 TCP 节点导出。配置及预览会标出哪些链式节点会直接连接各自的服务器。需要保留机场前置链路时使用 Mihomo，或在 Shadowrocket 客户端为相应落地节点手动设置「代理通过」。[Mihomo 链式代理](docs/mihomo-chain.md)

在「订阅管理 → 个人订阅 → 编辑 → 指定策略组节点」中，可为 AI、YouTube、Google 等分组分别选择「Shadowrocket 默认策略」。候选项来自该组实际成员。整条机场订阅展开的节点可先作为单节点加入订阅，再选择为默认策略。保存后预览 Shadowrocket 配置，确认对应组出现 `policy-select-name`，然后在客户端更新原配置链接。客户端会自行决定是否沿用上次手动选择。默认策略失效时，预览会提醒并保留已保存的设置，便于恢复或替换。

通用分流方案由两个客户端共用。Shadowrocket 将简单的全节点默认组映射为 `FINAL,PROXY`，默认节点跟随首页当前选择。包含嵌套组、手动绑定或正则选择的默认组继续按组名分流。Rule Provider 推荐使用 http / classical / text 列表，默认规则源使用 Blackmatrix7 Surge `.list`。Mihomo 保留 provider 名称引用，Shadowrocket 将同一个 URL 直接写入 `RULE-SET`，不要求 URL 有 `.list` 后缀。自定义 YAML 源保留原数据供 Mihomo 使用，在 Shadowrocket 中会与 GEOSITE 等不兼容规则一样返回明确错误。Script、MITM、Module 不在支持范围内。[订阅架构](DEV.md#11-subscription--client--landing)

## 项目结构

Panel、Agent 和 Web 位于同一个 monorepo：

```text
vps-panel/
├── panel/     # Go 模块，包含 Panel 与 Agent
├── web/       # Vue 管理界面
├── docs/      # Agent 协议规范
├── scripts/   # Panel 安装及 vp 管理命令
└── deploy/    # 可选 Docker Compose / Caddy 配置
```

## 管理命令

原生安装完成后，可执行 `sudo vp` 打开管理菜单，也可直接使用：

| 命令 | 用途 |
| --- | --- |
| `sudo vp update` | 更新到最新 Release |
| `sudo vp db check` | 检查 SQLite 完整性、外键和关键业务引用，发现问题时返回非零状态 |
| `sudo vp db repair` | 先创建一致快照，再事务化清理纯排序表 orphan；不修改 Proxy、Relay、订阅等业务数据 |
| `sudo vp domain [DOMAIN]` | 修改 Panel 公网域名，保留当前代理模式和监听地址 |
| `sudo vp proxy caddy\|external [LISTEN_ADDR]` | 切换代理模式，可同时指定新的监听地址 |
| `sudo vp status` | 查看 Panel 服务状态 |
| `sudo vp logs` | 查看 Panel 日志 |
| `sudo vp restart` | 重启 Panel |
| `sudo vp uninstall` | 卸载 Panel，交互选择是否删除数据 |
| `vp help` | 查看命令帮助 |

修改 Panel 地址后，已有 Agent 的连接地址需要同步处理。`vp update` 会保留当前 `PANEL_DOMAIN`、`PANEL_LISTEN_ADDR` 和 `PANEL_PROXY_MODE`。
更新会保留业务数据；跨服务器迁移可使用管理员的备份导出 / 导入功能，并保持 Panel 访问域名一致。

## 🛠️ 本地开发

准备 Go 1.26 或更新版本，以及 Node.js 22 的最新维护版本和 npm。
具体依赖以 [go.mod](panel/go.mod)、[package.json](web/package.json) 和锁文件为准。

在仓库根目录构建前端并启动 Panel：

```bash
cd web
npm ci
npm run build
cd ../panel
go run ./cmd/panel
```

默认访问 `http://127.0.0.1:8080`。需要前端热更新时，另开终端，在仓库根目录执行：

```bash
cd web
npm run dev
```

Vite 开发服务器将 `/api` 转发给本地 Panel；订阅链接使用 Panel 地址访问。
开发配置、测试和 Agent 边界见 [DEV.md](DEV.md)。

## Release

配置好 Gitea Actions Runner 后，推送 `v*` tag 会触发 [Release workflow](.gitea/workflows/release.yml)，产出：

- `vps-panel-linux-amd64.tar.gz` / `vps-panel-linux-arm64.tar.gz`：Panel 与构建后的 Web。
- `vps-panel-agent-linux-amd64` / `vps-panel-agent-linux-arm64`：Agent 二进制。
- `SHA256SUMS`：Agent 二进制的 SHA-256 校验值。

正式版本以 [Gitea Releases](https://git.lvrin.com/refrain/vps-panel/releases) 为准。下载需要仓库和发布附件可公开访问。

从 GitHub 迁移已有安装时，先在 Gitea 发布包含上述全部附件的新版本。然后在 Panel 主机执行以下命令，安装器会读取已有配置并更新 `vp`；此操作会重启 Panel。

```bash
curl -fsSL https://git.lvrin.com/refrain/vps-panel/raw/branch/main/scripts/install-panel.sh | sudo bash
```

旧版 Agent 的自升级程序仍指向 GitHub，首次切换时请使用新版 Panel 页面提供的 Agent 升级脚本，脚本会重启 Agent。升级后的 Agent 才会从 Gitea 自升级。

## Docker（可选）

仓库保留从源码构建 Panel 的 Compose 方式。在仓库根目录执行：

```bash
docker compose -f deploy/docker-compose.yml up -d --build
```

默认由 Caddy 提供 `http://服务器IP`，使用端口 80。
如需域名 HTTPS，可在同一命令前设置环境变量（Linux shell）：

```bash
PANEL_DOMAIN=panel.example.com docker compose -f deploy/docker-compose.yml up -d --build
```

Compose 使用持久化卷保存 Panel 与 Caddy 数据，不包含 Agent；Agent 仍安装在各目标 VPS 上。

## 📚 文档

- [DEV.md](DEV.md)：当前架构、模块边界和开发验证。
- [AGENTS.md](AGENTS.md)：Codex / AI Coding Agent 的执行规则。
- [Agent API v1](docs/agent-api-v1.md)：Agent 实现者的正式协议规范。

## Roadmap

持续完善探针、通知、订阅和管理体验。

## License

[MIT](LICENSE)
