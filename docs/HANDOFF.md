# Fn统一网关 · Windows 0.3.2-1 开发交接

只在 [fn-gateway 独立分支](https://github.com/Wait-R/FnGit-Link/tree/fn-gateway) 维护网关。原 [FnGit Link](https://github.com/Wait-R/FnGit-Link/tree/main) 留在 main。[浏览器扩展修订](Fn统一网关-0.3.2-1修订.md) · [登录恢复与设备授权调研](Fn统一网关-0.3.2修订.md) · [上版修订](Fn统一网关-0.3.1-1修订.md) · [使用说明](Fn统一网关-使用说明.md) · [验收记录](Fn统一网关-验收记录.md) · [客户端独立发布计划](Fn统一网关-客户端独立发布计划.md)

## 0.3.2-1 当前状态

Windows 访问端增加了每个服务独立的浏览器扩展授权。[0.3.2-1 正式版](https://github.com/Wait-R/FnGit-Link/releases/tag/gateway-windows-v0.3.2-1) 已于 2026-12-31 发布。标签 `gateway-windows-v0.3.2-1` 指向实际构建提交 `2f6c88d`。后续文档提交不移动该标签。同一版本不得更换文件。

飞牛端仍为 0.3.1-1，内置基础包不变。管理员手动检查触发真实订阅，自动缓存后下载窗口与 `/v1/helpers` 均已推荐 0.3.2-1。通过 FN Connect 从飞牛下载的文件与公开附件一致。旧版 Windows 引擎从公开源下载后已显示就绪。两端检查互相独立，Windows 无需等待飞牛缓存。文件指纹、渠道和验收边界见[验收记录](Fn统一网关-验收记录.md)。

- `internal/client/website.go` 先校验回环地址与服务 Host，仅将扩展来源交给 `extensions.go`。精确授权后走内部固定接口链路，脱离网页 Cookie，保留流式响应。外部 `/f/`、控制接口、普通网页同源策略不变。
- 授权按访问电脑本机端口、账号目录标识、UID 和服务 ID 保存。写入在 actions 锁内串行执行，请求只在取通道和授权快照时持有 mu 读锁。不要在等待流式响应时持有管理锁。清除、替换、断开时取消相关请求。
- `desktop/Ports.cs` 提供单条授权、复制接口地址、撤销和本机批量清除。扩展 ID 不写入仓库。服务端无需知道浏览器扩展 ID。
- 在下方常规检查之外运行 `./desktop/test-extension.ps1`，它在临时 Edge WebView2 配置中运行自建扩展。实机排查时先区分基础路径错误、网关来源限制、插件浏览器站点权限与上游鉴权。不要记录私人链接或授权头。

## 0.3.2 登录恢复（历史）

本轮仅修改 Windows 客户端和测试。飞牛实机仍是 0.3.1-1，保留原协议、用户、应用标识、转发和分享数据。源码已更新，未发布安装包，未替换日常程序。飞牛的内置下载不会跟随源码提交变化。

- `internal/client/client.go` 和 `forwards.go` 在开放通道前验证账号与目录标识。原页面重新建立套接字时保留绑定。手动断开清除绑定。桌面重建页面时通过 `retire-pairing` 核对来源、代次和离线状态，避免断开刚恢复的连接。
- `desktop/Recovery.cs` 保存上次成功连接的设备与非凭据身份标识。默认端口保留原目录，其他端口采用独立浏览器目录。原来两行配置缺少账号标识，首次成功配对后才有完整记录。无需更改现有转发文件。
- `desktop/Devices.cs` 只向原设备发起会话检查，区分网络问题、明确失效、登录恢复和主动停止。已连接的通道不会因一次异常被重建。`desktop/Program.cs` 在托盘也补查尚未发布成功的已启用规则。失效后需要本人验证时不能绕过登录。
- 排查时记录两端版本、断线时间、托盘状态、通道类型、自动重连次数和上游服务在本机是否可用。不要把账号、地址、固定链接、会话数据或原始请求写入版本库。通道 12 小时到期与账号有效期分开检查。
- 当前公开接口不足以确认能用独立设备授权通过 FN Connect 的统一网关入口。后续如平台开放，先核实设备级撤销、续期和同账号多设备策略。暂未改变 fnOS 鉴权。

当前进度可从 `d2eb14b` 的账号核对、`c21cd8a` 的 Windows 恢复和 `782a93d` 的提示时间修正开始查阅。两轮实测中 22 次受控中断均恢复。第二轮另有两次 7 秒超时未确定原因，继续复查时保留两端与本机的同步对照，分别记录 HTTP、TCP 耗时和连接代次。不要自动重放可能产生副作用的请求。

本轮测试以[验收记录](Fn统一网关-验收记录.md)为准。先在项目根目录执行 `./build-windows-gateway.ps1` 和下方 Windows 自检。其余 Go、竞态、静态检查和替换器测试照旧。只改 Windows 版本时保留历史 FPK，勿用同一飞牛版本覆盖历史交付。校验旧 FPK 时请在独立目录配套使用构建记录指定的原内置 EXE。新版 Windows 的独立测试副本不能代替这个文件。

## 0.3.1-1 安装与基线（历史）

用户已安装 0.3.1-1。经 FN Connect 确认飞牛桌面、Windows 客户端与内置下载均为该版本。交付构建对应 `f2b0cf4`，未创建公开 Release 或标签。详见[实机验收记录](Fn统一网关-验收记录.md)。

同一账号独立登录后可同时使用，短时测试未复现互踢。若再次出现「需登录」，先核对 `desktop/Devices.cs` 的会话探测与 `internal/gateway/pairing.js` 的通道重试。配对断开时会检查飞牛的登录响应。0.3.1-1 收到 401 或明确的无效令牌响应会显示需登录。单次提示不能确认另一台电脑触发了失效。另需区分 `internal/gateway/gateway.go` 中单条通道 12 小时的生命周期与飞牛登录有效期。后续重点复核断网、休眠及长时间运行后的官方续期和再次配对。

### 版本与发布边界

- 飞牛版本取 `standalone/package/manifest`，通过 `main.release` 注入 NAS。诊断、门户和握手使用网关自己的版本。Windows 版本取 `standalone/windows-version.txt`，同时注入 Go 引擎和桌面程序。0.3.1-1 时两端同版。0.3.2 已使用 Windows 独立构建。
- `build-gateway.ps1` 把内置客户端版本单独注入飞牛端，`standalone/verify.py` 按 FPK 构建记录检查内嵌 EXE。指定内置程序时，必须匹配 Rain、产品名与 Windows 版本。推荐包优先选已验证且兼容的最高版本。旧的 `/v1/helpers` 返回形状不变，详细信息见 `/v1/desktop`。
- GitHub 发布标签为 `gateway-windows-v<版本>`。四个附件是 `FnGateway-<版本>-windows-x64.exe`、`update.json`、`update.json.sig` 和 `SHA256SUMS.txt`。清单的 `minFnOS` 指所需的飞牛端网关版本。Ed25519 签名覆盖原始清单。两端都内嵌 `internal/release/trusted_ed25519.pub`，私钥应单独保管。换公钥会影响旧客户端的验证，须另行安排。
- 使用已提交的干净源码和默认引擎、图标构建。发布前核对推送目标、分支、远端历史、EXE 实际版本和同目录的 `.exe.build.json` 构建记录。该记录仅供本地核对，不作为第五个附件。发布脚本即使不传 `-Publish` 也会用到签名私钥，常规测试用离线检查脚本。

### 飞牛端订阅、缓存与界面（internal/gateway/desktop_updates.go、downloads.go、portal.*）

- 数据目录：应用数据根下的 desktop-updates/（settings.json、state.json、tmp/、versions/<版本>/ 含 update.json、update.json.sig、origin.json、安装包）。不写账号规则与授权文件。settings 默认 AutoCheck=true、AutoDownload=true；state 只存 current、lastCheck、lastAttempt；ETag/候选清单在进程内存，重启后首次检查全量读取。
- 后台循环：cmd/nas 启动 DesktopUpdateLoop（与 UsageLoop 并行，关停时 cancel；启动检查一次，随后约每 30 分钟；失败退避 1 分钟起指数至 30 分钟；限流按 Retry-After/X-RateLimit-Reset 等待到上限 1 小时）。并发检查通过 checking/checkDone 单飞；手动检查等待同一结果。网络/下载不持网关全局锁；抓取使用 internal/release.DefaultSource（匿名、HTTPS、只允许 github.com / objects.githubusercontent.com / release-assets.githubusercontent.com、拒绝带参数/用户信息的地址、最多 5 次跳转、清单 64 KiB、签名 1 KiB、安装包 128 MiB、Releases 分页最多 5 页/200 条）。
- 选择规则：只认 gateway-windows-v<版本> 标签，排除草稿与预发布，要求 update.json、update.json.sig、安装包附件齐全且签名有效、清单版本与标签一致、附件大小与清单一致；版本按四段数值比较（缺省修订 0）；跳过坏清单/坏签名/错误平台并给出提示。最高兼容版本 = minFnOS ≤ 当前飞牛端；若最高发布不兼容，status 显示 LatestVersion/LatestCompatible=false/Requirement，同时继续推荐最高的已缓存兼容版本或内置包。不自动降级；同版本不同摘要（对比缓存或内置）拒绝并忽略。推荐版本只在安装包下载、SHA-256、PE x64 与落盘后的清单签名复验全部通过后切换。
- 下载：异步单飞写 tmp/<随机>.part，限制大小并边写边算 SHA-256；校验清单和 PE x64 头后原子移动到 versions/<版本>/，再整目录复验（签名、版本、大小、SHA-256、PE）。失败清理 .part 并保留原有推荐/缓存，lastError 用固定中文文案，不泄露 URL。成功清空 lastError、持久化 current、触发清理。
- 保留与回退：仅保留版本号最高的 2 个已验证缓存 + 内置基础包；下载中的版本有引用计数，清理跳过并延后到下载结束。启动时扫描 versions/ 并复验，无效目录移除并回退到下一有效缓存或内置包；运行中下载请求发现文件变化/失效会隔离该版本并回退（后续刷新 /v1/helpers 即得到回退后的推荐）。旧 /v1/helpers/<name> 按缓存/内置名称提供，仅兼容版本可下载；旧包下载与新版本切换并发安全（测试覆盖 6 MiB 慢速下载期间清理延后）。Range/HEAD/ETag 沿用 http.ServeContent。
- HTTP：GET /v1/desktop（登录即可，返回 Recommended/History/Latest*/Requirement/Checking/Downloading/Downloaded/DownloadSize/LastCheck/LastAttempt/LastError/AutoCheck/AutoDownload/Admin/SignatureNote 等）；POST /v1/desktop/check、/settings（AutoCheck/AutoDownload 至少一项）、/download（Version 可选）仅 g.manages 的安装管理账号可调用，需 pageOrigin 校验与 JSON Content-Type，未知字段 400。普通账号只能查看与下载。门户 portal.js 的「Windows 客户端」弹窗展示推荐版本、大小、更新说明、默认折叠的历史版本与校验信息、上次检查时间、管理员检查按钮与订阅设置；外网优先 GitHub 直连，飞牛备用标签注明占用 NAS 上行；发现待缓存版本时显示进度/管理员缓存按钮/不兼容提示；更新说明按纯文本行渲染，不使用 innerHTML。
- 界面版本：/v1/ports 的 Version 与 /ready 的 X-FnGit-Version 使用飞牛端版本（g.releaseVersion）；旧 FnGit Link 模式仍沿用 helpers 版本语义。

### 0.3.1-1 订阅修正

- `internal/release/source.go` 在原分页范围内按版本排序。飞牛端找到最高兼容发布后只再读取内置版本的清单。与内置包同版、同摘要、同大小时合并直连地址和说明。手动刷新强制重新读取，部分清单失败时清空条件请求值以便重试。
- 手动缓存只接受空 JSON 对象或仅含有效 `Version` 的对象。拼错、重复字段、空值和额外内容会返回 400。门户对不兼容版本只提示最低版本要求。

### Windows 引擎与桌面

- `internal/client/updates.go` 从本地 `updates` 目录读取设置、检查记录、签名暂存和上次安装结果。初始化不联网。默认开启自动检查、自动下载、仅稳定版和有活动连接时延迟，关闭自动安装。桌面启动后约 3 秒开始判断是否要检查，自动检查间隔至少 6 小时。手动检查、下载通过本机 API 发起。
- `internal/link/link.go` 复用配对时的 `/ready` 响应头。未确认版本时以 0.3.0 为基线。换渠道、换飞牛或断开时重新判断候选。切回稳定版即使重启也不能凭预发布暂存包安装。暂存与候选清单完全一致才显示就绪。重连后可在后台复验并复用原包。下载使用独立临时文件。
- `update-prepare` 复验签名和包内容。桌面检查另一实例、可写性与空间，准备计划及替换器副本。最后的 `update-handoff` 重新核对会话、包、自动安装设置与活动连接。等待期间继续接入。交接期间新 HTTP 请求返回 503，新 TCP 连接关闭。失败时 `update-resume` 恢复，30 秒超时兜底。
- `desktop/Updates.cs` 的替换器等待旧进程退出，核验原文件和新包，先备份再原子替换。新进程在消息循环、托盘和本机引擎版本正常后确认，不等待飞牛登录。超时或刚写完信号就退出时自动恢复。替换前失败也尝试重启已确认未变的原程序。检查结果见 `updates/result.json`，恢复失败时保留备份供人工核对。启动时清理七天前的指定临时文件，不递归删除用户内容。
- `desktop/Devices.cs` 在独立测试配置下验证旧文件清理、预检、启动确认、结果刷新和界面。替换器测试只操作临时编译的模拟程序。两者都不替换日常运行的 EXE。

### 本机复核

使用 PowerShell 7.3+、Go 1.26.12、Node.js、WebView2 SDK 1.0.2903.40、.NET Framework 编译器和官方 fnpack。将 Go 缓存、`GOTMPDIR`、`TMP`、`TEMP` 设为可写的真实目录。若目录经过 Windows 目录联接，旧版迁移用例会按设计拒绝该路径。无需放宽路径保护。

~~~powershell
go test -p 1 ./... -count=1 -timeout 12m
go test -race ./internal/client ./internal/gateway -run '^TestUpdate|^TestUnified|^TestDesktopUpdates|^TestHelperDownloads' -count=1 -timeout 300s
go test -race ./internal/release -count=1
go vet ./...
go vet -tags desktoptest ./internal/client
node --check internal/gateway/portal.js
node --check internal/gateway/pairing.js
./build-gateway.ps1
python -B -X utf8 standalone/verify.py
./standalone/test-release-checks.ps1
go test -tags desktoptest ./internal/client -run '^TestUnifiedWindowsDesktop$' -count=1 -timeout 4m -v
./desktop/test-update-apply.ps1
~~~

另在独立终端用 `GOOS=linux`、`GOARCH=amd64`、`CGO_ENABLED=0` 执行 `go vet ./cmd/nas ./internal/...`。仅构建客户端可使用 `./build-windows-gateway.ps1`。

### 后续实机验证

1. 本次只发布 Windows。后续未签名飞牛安装包仍需逐包核对指纹，由用户确认后保留数据升级。
2. 另测无人操作时的定时发现、普通账号只读权限、离线及 NAS 重启后从已验证缓存下载。
3. 使用隔离的 Windows 实例验证跨版本替换，分别覆盖托盘静默启动、活动连接等待、映射和自启动保留、失败恢复。真实设备验收结果单独补记。

## 0.3.0-2 交接点与下一步（历史）

**下一步先拆开飞牛版本和 Windows 下载版本，再做 GitHub Releases 订阅。** 目标是仅发布一次 Windows 安装包，飞牛桌面「Windows 客户端」就能显示并提供兼容新版，日后修客户端无需反复升级 FPK。详见[客户端独立发布计划](Fn统一网关-客户端独立发布计划.md)，内含改动位置、验收条件和接手命令。

| 项目 | 已确认的状态 |
| --- | --- |
| 代码 | 最近功能提交 [ef53b06](https://github.com/Wait-R/FnGit-Link/commit/ef53b06cd36a2dd756432db58ba5b8f0a967bd37694738f8176939211577a10e)，独立版 0.3.0-2。本次交接仅更新文档。 |
| 飞牛 | 用户最后确认已装 0.3.0。0.3.0-1、0.3.0-2 是 Windows 修订，对应 FPK 均未替用户安装。飞牛 0.3.0 的下载入口仍返回原内置版。 |
| Windows | 0.3.0-2 已交付到本机下载目录的 `Fn统一网关-0.3.0-2`，日常客户端未由开发者替换，当前运行版本待核实。安装包与指纹见[验收记录](Fn统一网关-验收记录.md)。 |
| 已验收 | 飞牛 0.3.0 经真实 FN Connect 完成同机双实例、两个真实账号的状态、计量、两级限速、限时分享和分钟级长连接测试。0.3.0-1 复测发布详情、诊断与重新连接。0.3.0-2 在本机双屏验证菜单定位，累计刷新 100 次。 |
| 待验证 | 两台异地实体电脑、持续数小时传输、物理断网、实际 2 Mbps 上行持续饱和、NAS 系统重启及不同显示缩放组合。不要将旧版本结果计为新版实测。 |
| 尚未开发 | GitHub 订阅、缓存更新、Windows 独立发布及客户端自更新均处于方案阶段。本轮没有创建发布标签、上传安装包或实施升级。 |

接手时先核对远端、分支和工作区。仅向 `Wait-R/FnGit-Link` 的 `fn-gateway` 推送源码与文档。用户要求全程中文、保留现有功能与简洁界面。不得提交本机路径、账号、设备地址、令牌、签名私钥、测试数据或构建产物。测试使用隔离实例和临时服务，保留日常转发、原有账号和数据。不要擅自迁移真实数据、创建账号或安装 FPK。未签名 FPK 由用户逐包核对指纹后确认并保留数据升级。

## 0.3.0-2 Windows 更多操作菜单

0.3.0-1 在流量或检查时间变化后清空并重建所有连接行。WPF 的 `ContextMenu` 仍在独立窗口中打开，原 `PlacementTarget` 已脱离界面，双屏环境中可跳到另一块屏幕。

- `desktop/Ports.cs` 把决定行结构和操作权限的字段与可达状态、活动数分开比较。流量、请求计数和检查时间不触发重建。打开菜单期间保留原按钮，收起后从最新 `state` 补绘。后续新增菜单命令或显示字段时，同步检查 `PortRowKey`。
- 菜单以按钮右边缘为准，先尝试向下，再向上。按钮随滚动或布局移动、窗口变化、页面隐藏时关闭菜单。规则或会话变化时，先关闭旧菜单再替换连接行。
- `desktop/Devices.cs` 的 `TestPortMenu` 在桌面自检中实际打开 WPF 菜单，核对刷新前后的坐标、按钮、收起后的列表更新、滚动和会话切换。复测与交付指纹见[验收记录](Fn统一网关-验收记录.md)。

本次仅修订 Windows 界面。已有飞牛 0.3.0 或 0.3.0-1 可继续使用。独立 FPK 更新版本和内置 EXE，飞牛服务、数据与协议均未修改。

## 0.3.0-1 外网复测与 Windows 修订（历史）

飞牛继续运行 0.3.0。现有用户只需单独更换 Windows 客户端。新 FPK 更新版本及内置下载，飞牛转发逻辑、数据格式、授权与网络协议均未改动。本轮没有在 NAS 上安装新包。若需更新内置下载，须由用户单独确认未签名 FPK 指纹并选择保留数据升级。

- 在 Windows 0.3.0 新建或恢复端口时，首次返回的目录早于注册，详情可能为空。`internal/client/forwards.go` 在本批成功注册后补读一次目录，确认账号与设备标识一致再使用。失败时提示刷新，不重复注册。`TestUnifiedSettingsAndUsage` 覆盖新建和恢复。真实外网首次发布 HTTP、TCP 均已返回统计。
- 打开原版「连接诊断」时，标题固定显示 0.2.0，限速沿用旧的大文件用语。`build-gateway.ps1` 从独立清单向引擎注入 `gatewayRelease`，源码直跑显示「开发版」。诊断分开显示全站共享和本机 HTTP 下载上限。更新版本时同步修改独立清单、`desktop/Program.cs` 和桌面测试夹具。执行 `TestUnifiedDiagnosticBuild` 和下方桌面自检，核对成品引擎、外壳和飞牛版本各自正确。
- 同机双实例经真实 FN Connect 完成两个飞牛账号之间的限时分享、流量、服务可达性、两级限速与分钟级长连接验证。修订版主动断开后重新连接，原授权、限速与映射继续有效。详见[本轮数据、清场和安装包指纹](Fn统一网关-验收记录.md)。尚未覆盖两台异地物理电脑、长时间运行、物理断网与 NAS 系统重启。

## 0.3.0 连接管理（历史）

该版本飞牛和 Windows 均更新到 0.3.0。功能入口与计数口径见[连接管理](Fn统一网关-连接管理.md)。继续使用独立包 `fngateway`、现有应用数据目录与账号绑定。0.2.0 系列的旧规则和长期分享可继续加载。未配置证书的本机包需要用户独立核对指纹后确认安装。不要直接回退到会忽略分享截止时间的旧飞牛版本，降级前先撤销限时分享。

- `internal/gateway/rules.go` 和 `sharing.go` 在已认证的规则所有者名下保存显示名称和限速，在查看者名下保存置顶。沿用原授权文件的原子替换。提供服务的电脑需在线才能编辑。保留原始 ID，授权按服务端时间到期，受邀者只能设置个人置顶。失效授权不进入目录，暂时不可用的授权在单独的 Inactive 列表中返回，禁止用它启动映射。
- `internal/link/usage.go`、`tcp.go`、`website.go` 仅在独立网关中转点附加统计和双向独立限速。聚合键为账号和原始规则 ID，分享别名不产生第二份额度。全局 HTTP 优先级保留，升级连接和 TCP 上行也受全站限速约束。流量快照由 `internal/gateway/usage.go` 在独立进程中定期保存，重启只恢复当日汇总。勿在持有网关锁时等待网络或限速。
- `internal/client/forwards.go`、`bindings.go` 处理能力协商、名称缓存和空闲端口建议。飞牛端只接收服务标识，无法让提供端检查任意地址。Windows 端使用 `desktop/RuleDetails.cs`、`Ports.cs` 和 `Ports.xaml`，飞牛界面位于 `internal/gateway/portal.*`。两端均采用列表加详情模式。
- 在临时目录下用 `go test -race ./internal/... -run '^TestUnified' -count=1` 检查账号隔离、计量、限速、检查队列、过期中断和恢复。按下方命令重建 Windows 客户端再运行桌面测试，确保配套 EXE 和飞牛网页来自同一源码。桌面自检使用模拟账号，不操作真实剪贴板或系统自启动设置。实机与外网事项见[本版验收记录](Fn统一网关-验收记录.md)。

## 0.2.0-3 应用中心资料（历史）

旧版应用中心将开发者显示为 FnGit，介绍没有说明访问端的使用方式。独立包 `standalone/package/manifest` 现将开发者和发布者都设为 Rain。介绍使用简单 HTML 分段，说明网页与 API、TCP、分享权限和首次使用步骤。查看新资料需要升级飞牛端。应用标识仍为 `fngateway`，桌面入口、账号绑定、转发协议与数据目录不变。

仅独立版 Windows 构建写入公司名 Rain、产品名 Fn统一网关、产品版本 0.2.0-3 和文件版本 0.2.0.3。下次升级同步修改清单、`desktop/Program.cs` 的版本和 `internal/client/desktop_windows_test.go` 中的版本。脚本在打包前检查 EXE 属性，`standalone/verify.py` 在打包后检查 FPK 署名、介绍及内置 EXE。一并核对[验收记录](Fn统一网关-验收记录.md)中的待测项。

## 0.2.0-2 真实双账号联测（历史）

飞牛 0.2.0 与 Windows 0.2.0-1 已完成真实双账号、同机双实例外网互访。Windows 0.2.0-2 继续兼容现有飞牛端，修复了重新分享时旧映射占用原端口的问题。飞牛后端、配置格式和网络协议未改变。现有用户可直接更新 Windows 客户端。新的未签名 FPK 仅在需要更新内置下载时使用，安装前另行核对指纹并由用户确认。

- 复现时先在访问端映射收到的 TCP 服务。提供端撤销并重新分享，访问端在新授权上填回原端口。旧授权已失效，但本地设置为断线恢复保留了端口，原版会提示已分配给其他连接。
- `desktop/Ports.cs` 在旧映射离线且未监听时询问是否替换，默认选「否」。本机 `map-port` 操作仅在用户明确同意后附带旧标识 `ReplaceID`。不能根据服务名、端口号或用户名自动继承旧授权。
- `internal/client/bindings.go` 核对本地映射、会话代数、当前账号和配置标识，再从飞牛重新拉取目录确认旧服务仍离线、新 TCP 服务仍可用。先申请端口，保存成功后再接受转发，错误时保留原设置。此操作只涉及本机，实际访问仍由飞牛按新授权逐次校验。
- `TestUnifiedReplaceOfflineMapping` 及 `TestUnifiedReplaceChecksLiveDirectory` 验证过期请求、未同意替换、占用冲突、授权变化与重连恢复。真实受限账号撤销并重新分享后，修订版测试实例成功复用原端口，双路回显和再次登录后访问均通过。

复测时只向用户指定并登录的测试账号授权临时服务。使用不同的 WebView2 会话和客户端配置目录，测试前核对两端登录身份确实不同。双向分批授权，分别检查接收人、其他规则和撤销后的在途连接。结束时只移除本次测试规则和映射，核对临时授权计数、监听端口以及日常客户端状态。

## 静默登录提示修正

双账号外网联测时，主账号的 WebView2 在刚打开时短暂返回登录失效，约 4 秒后自行恢复。原逻辑一收到信号便可能发出托盘提醒。现在窗口仍立即更新状态，只有静默运行且 8 秒后同一窗口仍需登录、客户端仍离线时才发出提醒。正常登录、关闭窗口、退出程序或切换会话都会使过期的提醒失效。配对和重试时序不变。

Windows 自检已覆盖登录失效与重新登录。修订版测试实例已用原主账号自动接入现有飞牛端。未强制让真实账号过期，系统通知中心的实际显示仍取决于 Windows 的通知设置。

## 0.2.0-1 外网修订（历史）

飞牛端 0.2.0 可以直接配合 Windows 0.2.0-1。本次修改登录窗口、断线时的身份检查和自检，未改数据目录、权限格式、转发协议或 NAS 后端。0.2.0-1 的 FPK 用于需要从飞牛下载新版客户端的场景，现有 NAS 无需为本次修复重新安装。新版未签名 FPK 指纹见验收记录，未经用户核对确认不得安装。

- 已验证 FN Connect 可能在会话失效时返回 HTTP 200 和纯文本 `invalid token`。旧版只识别成功状态，其他情况都留在等待连接。独立版在 `desktop/Devices.cs` 中识别该正文及 HTTP 401。只有同一设备来源、当前窗口的状态消息生效。配对窗口离线期间最多每 10 秒定时检查一次，成功在线后跳过。登录窗口继续检查就绪状态，重新授权后自动连接。登录检查只返回状态，Cookie 和凭据留在飞牛登录页面。
- `desktop/Program.cs` 区分需登录和普通掉线，托盘模式每个窗口首次识别时提醒一次。程序不会替用户提交密码、清空会话或重新发送断线前的请求。故障重现和使用方式见[使用说明](Fn统一网关-使用说明.md)。
- `TestUnifiedWindowsDesktop` 使用真实 WebView2 及模拟网关，依次覆盖首次登录返回 200 无效会话、正常登录、连接中断后返回 401、重新连接并通过 HTTP 备用通道恢复网页和 TCP。自检仅对本地测试服务触发失效，外网复测未强制注销用户。
- 后续复测用两个隔离的桌面实例和独立回环服务，保留用户日常运行的客户端、启动项和 NAS 规则。当前已经通过外网实测的组合以及仍需真机确认的范围见[验收记录](Fn统一网关-验收记录.md)。

## 账号、权限和存储

- `standalone/package` 定义 fnOS 应用 `fngateway`。按[应用入口](https://developer.fnnas.com/docs/core-concepts/app-entry/)将 `fngateway.main` 配置为 iframe，允许多用户进入，系统应用权限仍由 fnOS 管理。服务只在 `app.sock` 上接收[统一网关](https://developer.fnnas.com/docs/core-concepts/gateway-registration/)的请求。身份取自受信任的网关头，切勿将该处理器直接监听公网。
- fnOS 安装一次，各账号按 UID 管理自己的 NAS 和电脑规则。[运行环境变量](https://developer.fnnas.com/docs/core-concepts/environment-variables/)中的包用户及脚本执行用户不能作为安装人的登录账号。用[安装和升级向导](https://developer.fnnas.com/docs/core-concepts/wizard/)收集登录名，回调在 `$TRIM_PKGVAR/gateway-owner` 留存。首次匹配该管理员后将全局限速权限绑定到 UID，以后仍需管理员身份，不因其他管理员先登录而改变。升级保留已有归属。
- `cmd/nas --gateway` 跳过旧版 Git、迁移、同步功能。`internal/gateway/ports.go` 读取 `$TRIM_PKGVAR/ports/<UID>/ports.json`。0.1.0 缺少 TCP 字段时按网页处理，无需改写，固定地址不变。管理权限属于规则创建者，所有能进入网关的用户均可选择同一个宿主机端口。只能接入可信用户，目标服务应保留自己的鉴权。
- `internal/gateway/sharing.go` 在同一规则根目录的 `gateway-access.json` 存放账号、归属和按接收人分配的标识。不能按用户输入的 UID 改变当前调用身份。登录名仅供精确匹配，收件号以 # 开头。每个授权限一个接受账号、一条服务和一种协议。实际访问再次查表，撤销取消在途请求。对方无法管理这条规则，但底层业务写入仍取决于目标服务。
- `internal/link/tcp.go` 仅在已登录的多路连接内传输二进制，通过空帧保留 TCP 半关闭。提供端只拨本机预设端口，访问端只监听 `127.0.0.1`。每条映射最多 64 个同时连接。`internal/client/bindings.go` 用网关端口、账号和飞牛配置标识分开保存映射，掉线后释放监听，重连时恢复。HTTP 大响应的限速不覆盖原始 TCP 与 WebSocket。
- 网页仍用独立域名、同服务跳转及 Cookie。HTTP 备用通道核对账号与权限变化。在途轮询取消时清理会话，不重放不确定是否已收到的数据。切换账号先断开旧连接。安装包不提供任意目标主机输入。

## 界面与启动

飞牛 `internal/gateway/portal.*` 采用网页和 TCP 两种类型，支持 Docker 映射预览与按收件人撤销。Windows 独立版在加载时用 `desktop/Ports.xaml` 和 `desktop/Ports.cs` 替换原转发页，不显示模型检测、监测或旧的 Git 入口。两端都用服务器授权结果检查实际访问。端口暂停、分享撤销和共享的第三方服务权限是三件不同的事。

Windows 使用独立的 `%LOCALAPPDATA%\FnGateway` 目录。首次成功登录按当前 Windows 用户设置静默自启动，显式关闭后保留选择。自检用临时配置和模拟启动项，设置 `FNGIT_RENDER_TEST=1` 可导出界面预览。fnOS 使用应用中心生命周期和 `cmd/main`，未添加系统级启动脚本。真实重启仍待验证。

## 开发者署名与证书签名

应用中心的开发者和发布者取自 [fnOS 应用清单](https://developer.fnnas.com/docs/core-concepts/manifest/) 中的 `maintainer` 和 `distributor`。这些是展示字段，不能证明文件已通过证书签名。

本机调试仍使用 `./build-gateway.ps1` 生成未签名包。需要数字签名时，先在本机运行 `fnpack cert status` 核对已配置的开发者证书及身份，再执行 `./build-gateway.ps1 -Sign`。构建脚本直接调用 `fnpack build`，不读取或复制私钥。签名失败会停止构建，保留上一次成功生成的交付文件。不要把旧文件当成本次产物。仅在构建成功后核对本次输出的 SHA-256。证书及私钥应由开发者在本机管理。

在未配置开发者证书的 fnpack 1.3.4 上验证了签名失败路径。工具返回错误，原有 EXE 和 FPK 的 SHA-256 均未变化。正式证书签名成功路径尚未实测。

## 构建与验证

在 Windows x64 上准备 go.mod 指定的 Go、Node.js、.NET Framework 4.x 编译器、PowerShell 7.3 或更新版本、WebView2 Runtime、WebView2 SDK 1.0.2903.40、fnpack 与 Python 3。将 `FNGIT_WEBVIEW_SDK` 指向 SDK 解压目录。fnpack 可置于 PATH 或通过 `-Fnpack` 指定。竞态检测需要可用的 C 编译器。

```powershell
go mod verify
go vet ./...
go test ./... -count=1 -timeout 8m
go test -race ./internal/... -count=1 -timeout 10m
node --check internal/gateway/portal.js
node --check internal/gateway/pairing.js
./build-gateway.ps1
python -B standalone/verify.py
go test -tags desktoptest ./internal/client -run '^TestUnifiedWindowsDesktop$' -count=1 -timeout 3m
```

另在 Linux amd64 编译目标上执行 `go vet ./cmd/nas ./internal/...`。用 `go test ./internal/... -run TestUnified -count=1` 快速回归。上述自动化测试只使用临时目录、本机回环服务及模拟网关身份，不把登录信息或设备地址写入仓库。

公开仓库仅推送源码与文档。未签名包只供本机调试，重建后重新核对指纹，用户确认前不安装。实机验收顺序见验收记录。

<details>
<summary>展开原 FnGit Link 的历史资料（仅供维护旧版时查阅）</summary>

# FnGit Link 开发交接 · 0.4.4-3 测试版

**从这里开始**　在新电脑上克隆 [Wait-R/FnGit-Link](https://github.com/Wait-R/FnGit-Link) 的 `main`，核对源码基线，先跑本机回归。开发本项目不需要启动「Fn统一网关」、登录 NAS 或配置 GitHub 同步密钥。

0.4.2-1 的原始应用源码提交为 `27474efdc4b8b7570f6527f56ec9fe802a2685c284b67f0c06d5f823650091a8`。交接文档在后续提交中加入。克隆当前分支即可，保留后续提交。当前开发基线为 0.4.4-3。飞牛最近一次实测版本为 0.4.4-2。下方 0.4.2 系列的验收结果只适用于原版本。另见[新版说明](0.4.4-使用说明.md)和[验收记录](0.4.4-验收记录.md)。

### 0.4.4 变更

- 0.4.4-3 的[构建指纹和回归范围](0.4.4-验收记录.md#044-3-交付核验)。飞牛程序、网页和内置助手版本一起更新，未改仓库格式、同步配置或分区。实机 0.4.4-2 可以先完成原测试库授权恢复，无需等待安装新包。核对现有 10 个引用未改变，两条新增分支交换后应为 10 个分支、2 个标签。用两个空 LFS 缓存分别验证接收端，再做一次无变化同步。

- 实测出现长时间读取后自动重试和 HTTP 401 暂停。0.4.4-3 将 Git 退出后的只读授权核对独立显示，限制为 20 秒。保留 Git 命令原有低速超时判断和整轮时间上限。用 `TestSyncGitDiagnosis`、`TestSyncGitDiagnosisTimeout`、`TestSyncCredentialRecovery` 区分核对超时、用户取消和凭据拒绝。不要把 Git 输出和上游正文写入日志。

- GitHub LFS 批量请求成功时仍须检查单对象错误。408、429 和 5xx 复用退避与限流处理。每次传输使用独立的原子计数，在读取状态时计算当前对象进度。用 `TestSyncLFSBatchError`、`TestSyncLFSRecovery` 覆盖半途取消、丢失校验回执、短读和重试去重。

- 网页状态刷新按仓库页面和请求顺序核对结果。0.4.4-3 在读取超时或失败时保留上次结果并显示警告，切换阶段和插入新历史时保留原记录展开状态。用 `node internal/client/testdata/sync_status.mjs` 检查迟到的响应不会覆盖暂停状态，限流结束后操作会重新可用。

- 0.4.4-2 的[构建指纹和回归范围](0.4.4-验收记录.md#044-2-交付核验)。服务端同步进度通过 `syncStatus` 从内存读取。仅记录固定阶段，配置文件保留原有结构。测试 `TestSyncCancelDuringRequest` 让 HTTP 请求阻塞，确认主动取消不会被误报成连接超时。`node internal/client/testdata/sync_status.mjs` 检查更新阶段文字、保留已展开记录及切换仓库后忽略旧响应。此用例也随 `TestPageScripts` 运行。
- `sync_refs.go` 只解读 `git push --porcelain` 的状态。没有明确拒绝时先只读检查仓库，再走退避和全量引用核对，避免回执丢失后盲目推送。不可在日志中记录 Git 输出。用 `TestSyncGitPushOutcome` 和 `TestSyncLostResponse` 复查。

- [真实 GitHub 双向同步](0.4.4-验收记录.md#真实-github-双向同步)采用两个独立私有库。飞牛 0.4.4-1 上传 LFS 时拒绝校验端点。见 `internal/gateway/sync_lfs.go`，新增的独立校验地址只接受当前仓库和对象，传文件前预检。用 `go test -race ./internal/gateway -run 'Test(SyncGitHubLFSVerify|SyncLFSVerifyScope|LFSCloudFixture)$' -count=2` 复查。0.4.4-2 已保留原映射并上传先前失败的对象，见[实机复验](0.4.4-验收记录.md#044-2-实机复验)。新一对 4 MiB 和 512 KiB 样本在各自来源端，等待所有者在飞牛更新授权。复验时不得直接向接收端补传同一对象。

- 飞牛和助手均为 0.4.4-1 时已完成[双实例外网实测](0.4.4-验收记录.md#飞牛实机-044-1-双实例外网验收)。全站 160 KiB/s 时两路合计约 155 KiB/s，交互压力下 Git 中位数 156 ms。服务暂停、重发、监测和设备下线通过。全站已恢复测试前的 0。旧连接页与新版页面需分别记录，无法用独立新连接证明旧页面自动恢复。

- 0.4.4-1 的 `POST /ready` 在已配对通道上报告飞牛运行版本和全站限速，诊断另列本机上限。`TestSiteReport` 核对两者独立更新、旧版兼容和字段校验。升级前的真实外网读到飞牛 0.4.3-1，Windows 交付版两个实例完成外网复测。管理员页面及设备列表在隔离环境验证，全站限速另经实际转发链路联测。实机状态与[本次包指纹](0.4.4-验收记录.md#044-1-交付核验)要分别核对。

- 0.4.4-1 内嵌配对页保留快速重试，已配对且远端持续中断时再按 5 分钟间隔尝试。Windows 的 `RetrySession` 复查当前连接再重建。改动后用 `TestPageScripts` 和 Windows 的 `TestWindowsDesktop` 检查。

- 0.4.4-1 以当前注册成功的服务修正本机计数，暂停和移除时清理探测结果。Linux 设备窗口跟随当前连接代次。回归用 `TestGatewayDevices`、`TestMonitorRepublish`、`TestMonitorAccountChange` 以及 `linux_queue_test.py`。

- 0.4.4-1 在 `internal/client/blob.go` 为低速 LFS 和 Release 下载限制上游预读，保留原响应语义。实测飞牛运行版本为 0.4.3-1，连接后再限速的旧助手出现延迟和双路提前结束，修复版同条件完整通过。用 `go test -race ./internal/client -run 'Test(NarrowDownload|BlobWindow|LiveLimitDownloads|SiteRateAcrossPeers|BandwidthMix)'` 复测。

- 真实外网已测飞牛 0.4.3 与 0.4.4 Windows 双实例、本机上限、服务监测和静默流。该阶段的飞牛 0.4.4 FPK 在本机构建，当时的安装包为 0.4.4-1。

- `internal/gateway/forwards.go` 按已验证的 UID 统计在线连接。`internal/client/devices.go` 按账号保存别名与监测开关，列表刷新调度检测。`TestGatewayDevices` 和 `TestMonitorAccountChange` 覆盖隔离和失效。

- `internal/link/stream.go` 仅在提供端处理 SSE 空闲保活。保持双缓冲有界，取消下游时要解除阻塞的读写。使用 `go test -race ./internal/... -run 'Test(Event|StreamCancel|ForwardHTTP)'` 复测。

- [使用说明](0.4.4-使用说明.md)和[验收记录](0.4.4-验收记录.md)。`internal/link/pace.go` 提供限速和交互优先策略。飞牛管理员配置保存为数据根目录 `.fngit-bandwidth.json`，桌面设置为每端口 `rate.json`。默认均为 0。`TestBandwidthMix` 通过限速的回环 WebSocket 对比两种设置。

### 0.4.3 变更

- Linux 界面用主线程待处理请求数恢复状态轮询。新增 `linux_queue_test.py`。0.4.3-1 未签名包指纹见验收记录。该阶段 NAS 运行 0.4.3，保留配置和数据。

- 0.4.3-1 在 `internal/client/forward_probe.go` 增加逐链接检测。只访问当前已发布的服务，经原账号通道发送固定请求。Windows 双实例已用真实 FN Connect 联测两个方向，飞牛为 0.4.3。两台独立电脑仍待验收。

- 0.4.3-1 将 HTTP 路径和同服务跳转处理限定在固定链接，未改 Git 路径。`TestForwardHTTP` 包含原生客户端跟随跳转、拒绝跨链接来源、编码路径和双工收发。

- 0.4.3-1 助手按连接代次刷新仓库列表和诊断。任务中心区分已缓存进度与本轮网络接收量。飞牛端 0.4.3 已实机复测，沿用原配置、分区和应用数据目录。

- `internal/gateway/sync_recovery.go` 统一计算下次运行时间，区分授权、限流和暂时失败。保留 `syncRuns` 去重和单仓库锁。写操作丢失响应时先重新读取远端并核对标记，避免直接重放 POST。使用 `go test -race ./internal/gateway -run 'TestSync|TestTwoWaySync' -count=1` 覆盖恢复路径。

- Windows 专项测试需先用 `build.ps1` 构建当前助手，再执行 `go test -tags desktoptest -run TestWindowsDesktop ./internal/client -count=1 -v`。测试只用回环服务、临时配置和临时仓库。真实 FN Connect 已验证部分项目，边界见 0.4.3 验收记录。

- 连接诊断见 `internal/client/diagnostics.go`，利用现有 `/ready` 和复用通道计数。服务端在成功探测时返回通道类型，兼容缺少该响应头的旧版。诊断文本使用固定文案，切勿拼接命令输出、用户路径、异常原文或 URL。

- `internal/client/tasks.go` 在桌面专用接口中按设备、登录地址、账号和端口分开保存队列。控制操作、最终发布由 `actions` 串行化，网络传输并行。缓存按文件互斥，清理跳过活跃文件。UI 入口为 `desktop/Tasks.cs` 和 `cmd/helper/linux.py`。回归执行 `go test -race ./internal/client -run TestTask -count=2`。

## 1. 新电脑上的第一轮检查

在准备放项目的父目录打开 PowerShell 7。Git 需要支持 SHA-256 仓库。若同名目录已存在，请换一个空目录克隆，先保留原有改动。

```powershell
git clone --branch main https://github.com/Wait-R/FnGit-Link.git
Set-Location -LiteralPath ./FnGit-Link
git status -sb
git remote get-url origin
git rev-parse --show-object-format
git log -2 --oneline
git merge-base --is-ancestor 27474efdc4b8b7570f6527f56ec9fe802a2685c284b67f0c06d5f823650091a8 HEAD
if ($LASTEXITCODE -ne 0) { throw '请核对远端、分支和克隆历史' }
```

预期 `main` 跟踪 `origin/main`，工作区干净，对象格式为 `sha256`。原电脑的开发目录名是 `FnGit`，默认克隆目录名为 `FnGit-Link`，都可以使用。已有完整克隆时先检查 `git status -sb` 和远端，确认干净后用 `git pull --ff-only` 更新。遇到分歧先检查提交历史，保留两端改动。

### 依赖

| 做什么 | 所需环境 |
| --- | --- |
| 编译及回归 | [Go](https://go.dev/dl/) 1.26.12，见 `go.mod`。使用 [Git](https://git-scm.com/downloads)、[Git LFS](https://git-lfs.com/) 和 [Node.js](https://nodejs.org/) 24+。交接机使用 Git for Windows 2.51.0、Git LFS 3.7.0、Node 24.20.0 |
| 构建整套安装包 | Windows x64、PowerShell 7.3+、.NET Framework 4.8 的 64 位编译器和 WPF 程序集、飞牛官方 `fnpack.exe` |
| 构建 Windows 界面 | [Microsoft.Web.WebView2 SDK 1.0.2903.40](https://www.nuget.org/packages/Microsoft.Web.WebView2/1.0.2903.40)，脚本检查三个 DLL 的版本。运行程序还需要 WebView2 Runtime |
| 使用 Linux 助手 | x86-64 图形桌面、Python 3、Tk、浏览器、Git。实际 Linux 桌面验收待做 |

Windows 上尽量使用 Git for Windows 的默认安装目录。服务端测试会检查 `%ProgramFiles%\Git\cmd\git.exe`。Linux 检查 `/usr/bin/git`、`/bin/git` 和 `/usr/local/bin/git`。单凭终端能运行 Git 无法确定服务端选中了系统 Git。

### 本机回归

在仓库根目录执行。首次下载 Go 依赖需要可访问的模块源或完整的本地模块缓存。Web 页面由 Go 嵌入，前端无需运行 npm 安装。

```powershell
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
go version
git --version
git lfs version
node --version
go mod download
go mod verify
node --check internal/gateway/workspace.js
go vet ./...
go test ./... -count=1 -timeout 9m -v
git status -sb
```

核对输出中的 `SKIP`，特别是网页脚本、Git LFS 和系统 Git 能力。Windows 默认不会编译 Linux 专用的 `cmd/nas`，可另开 PowerShell 窗口运行下面的检查，关闭该窗口后再做 Windows 测试。

```powershell
$env:GOOS = 'linux'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
go vet ./cmd/nas
```

改动传输或并发逻辑时补跑以下两组。在本机目标平台执行，Windows 的竞态检测需要可用的 C 编译器和 CGO。

```powershell
go test -race ./... -count=1 -timeout 9m
$env:FNGIT_LARGE = '1'
try {
    go test ./... -count=1 -timeout 9m -v
} finally {
    Remove-Item Env:FNGIT_LARGE -ErrorAction SilentlyContinue
}
```

### 单独复查助手重启后的附件续传

在仓库根目录执行以下命令。默认使用 4 MiB 随机附件，设置 `FNGIT_LARGE=1` 时使用 110 MiB。完整回归也会运行这一项。

```powershell
go test ./internal/client -run '^TestReleaseResumeAcrossProcesses$' -count=1 -v -timeout 2m
```

测试在临时目录创建独立仓库，通过本机回环地址模拟 NAS 和两个 UID。子进程在接收端中断下载并退出。父进程核对磁盘缓存后，用同一端口和缓存目录启动新的助手实例。撤权期间列表和下载均应返回 404。恢复只读权限后，任务中的 `Saved` 和下载响应的 `X-FnGit-Resumed` 都应等于缓存字节数。最后核对完整长度、SHA-256、缓存文件清理和任务进度归零。中断位置随实际读写分块变化，不要硬编码偏移量。

### 0.4.2-1 之后的传输回归

以下回归从 `7107fad` 起加入，0.4.3 延续这些修复。保留原缓存路径和 NAS 接口。

- `go test ./internal/client -run '^TestReleaseCache$' -count=1 -v` 检查过期、四项上限、越界、损坏和同名替换。旧缓存无需转换。收到 416 时仅在原连接上保留原摘要重试一次，412 清除被替换附件的缓存，404 保留有效缓存。拼接时最后一个字节要等完整摘要匹配才发送，桌面端仍需自行校验。
- `go test -race ./internal/client -run '^TestRelease(WeakNetwork|Disconnect)$' -count=3 -v` 在模拟浏览器中继内延迟下行帧并两次切断 WebSocket，再对同一助手重复配对。并发断开时，缓存目录须与连接一起在读锁内取得，不能在解锁后重新取转发配置。
- `python -B cmd/helper/testdata/linux_download_test.py -v` 使用标准库加载 Linux 助手的下载与重试函数，模拟响应提前结束、重试成功和次数耗尽、取消、摘要错误和目标文件已存在。另用 `python -B cmd/helper/testdata/linux_queue_test.py -v` 测试状态轮询、并发排队和连续连接。两组都无需 Tk 窗口。
- `go test ./internal/client -run '^TestConcurrentTransfers$' -count=1 -v -timeout 3m` 在同一助手连接上同时验证 Git、LFS、Release 和 HTTP 流式转发。默认附件和 LFS 对象各 8 MiB，6 路 SSE 与 48 个短请求。设置 `FNGIT_LARGE=1` 后两份文件各 110 MiB，12 路 SSE 与 96 个短请求。

以下用例包含在 Go 完整回归中，0.4.4-3 共 66 个顶层测试。Python 的 9 项检查另行运行。单独打乱顺序重复运行新增 Go 用例时，在仓库根目录执行以下命令。

```powershell
go test ./internal/client -run '^Test(ConcurrentTransfers|ReleaseCache|ReleaseDisconnect|ReleaseWeakNetwork)$' -shuffle=on -count=10 -timeout 3m -v
```

## 2. 从哪里改

| 需求 | 代码和测试入口 |
| --- | --- |
| fnOS 应用启动、数据位置和迁移 | `package/manifest`、`package/cmd/main`、`cmd/nas/main.go`、`internal/gateway/location.go` 和 `location_test.go` |
| 仓库主页、Issue、PR、差异、主题和右栏 | `internal/gateway/workspace.{go,js,css}`、`gateway.html`、`browse.go`、`sidebar.go`、`tickets.go`。脚本集成测试见 `internal/client/pages_test.go` |
| Git HTTP、权限、分支保护和并发 | `internal/gateway/{smartgit,access,gitops,locks}.go`、`internal/client/{compat,features,stress}_test.go`、`internal/gateway/locks_test.go` |
| GitHub 同步、分类、审查及冲突 | `internal/gateway/github.go`、`sync*.go`。先跑 `TestTwoWaySync`、`TestMetadataConflictAndReviews` 和 `TestLFSCloudFixture` |
| LFS、Release 分片、助手下载 | `internal/gateway/{objects,transfers,downloads}.go`、`internal/client/releases.go`、`internal/client/{cache,reconnect,releases}_test.go`、`desktop/Devices.cs`、`cmd/helper/linux.py` |
| 登录、配对与 HTTP 转发 | `cmd/helper/main.go`、`internal/link/`、`internal/client/{client,forwards}.go`、`internal/gateway/{bridge,forwards}.go`。测试见 `TestPageScripts` 和 `TestFixedForwards` |
| Windows 托盘、偏好设置和品牌 | `desktop/Main.xaml`、`desktop/{Program,Devices,Forwards}.cs`、`cmd/icon/main.go`。Linux 使用 `cmd/helper/linux.py` |

**请求路径**　Git 或 VS Code 通过仓库级 `insteadOf` 把固定地址映射到助手的 `127.0.0.1:19540`，助手通过已登录的飞牛连接转发到应用。NAS 入口为 `/app/fngitlink/`，服务端通过 Unix socket 接入飞牛网关。首次克隆 NAS 项目使用助手的完整命令。用 `git config --get remote.origin.url` 查看原始地址，用 `git remote get-url origin` 查看实际路由。本文第一节克隆 GitHub 源码直接使用 GitHub 的 URL。

**数据与身份**　应用默认数据根为 `$TRIM_PKGVAR/probes`，可由管理员计划迁移。助手连接配置和下载缓存保存在各电脑上。换电脑开发只需克隆源码，重新登录所需服务即可。不要复制旧电脑的浏览器会话、凭据、生产数据目录或同步密钥。开发和测试用临时目录，避免把正式 NAS 数据挂给本机服务。

## 3. 打包与版本管理

仅在需要新安装包时执行。使用干净的 Windows 工作目录，在项目根目录启动 PowerShell 7，把以下两个示例路径改为本机实际路径。对于解压的 NuGet 包，SDK 根目录应包含 `lib/net462` 和 `runtimes/win-x64/native`。也可用同时包含两个托管 DLL 和一个 x64 Loader DLL 的目录。

```powershell
$env:FNGIT_WEBVIEW_SDK = 'C:\tools\Microsoft.Web.WebView2.1.0.2903.40'
pwsh -NoProfile -File ./build.ps1 -Fnpack 'C:\tools\fnpack.exe'
if ($LASTEXITCODE -ne 0) { throw '构建失败，停止打包' }
pwsh -NoProfile -File ./bundle.ps1
if ($LASTEXITCODE -ne 0) { throw '归档失败' }
Get-Content -LiteralPath ./dist/SHA256SUMS.txt
```

使用独立的 `pwsh` 进程可避免 `build.ps1` 切换到 Linux 交叉编译环境后影响本机测试。流程会生成 Windows 单文件、Linux 助手，并将两者嵌入 x86 FPK。归档脚本生成离线 ZIP、源码 ZIP 和校验清单。归档前检查 `docs/` 等打包目录中没有本机私有资料。`.tools/`、`build/`、`dist/` 均不随 Git 克隆，旧电脑临时自动化脚本和截图也不在源码内。

升级版本时先运行 `git grep -n -F '0.4.4-3' -- package cmd desktop internal README.md THIRD-PARTY-NOTICES.txt`，同步更新 manifest、两端界面、控制台、网页和第三方声明版本。`bundle.ps1` 统一声明的换行符，发现生成内容与仓库不同会提示。请核对版本与依赖后同步根目录的声明，脚本不覆盖工作区文件。保留历史验收记录。飞牛不接受同版本覆盖。重新打包后重新计算 SHA-256，现有未签名包的安装确认仅适用于已核对的文件。构建脚本不会安装应用。

## 4. 目前验证到哪里

| 范围 | 已有证据及限制 |
| --- | --- |
| 飞牛局域网 | 0.4.2-1 已原地升级。一个真实 NAS 身份，独立测试仓库只读 clone、fetch、fsck、LFS 拉取及校验、110 MiB Release 附件中断重试通过。原有数据未迁移 |
| 本机隔离环境 | 普通 Git 105 MiB 推送、LFS 和附件、并发、脚本、分支保护、模拟双用户及模拟 GitHub 已测。跨进程续传、任务队列、诊断和同步恢复结果见[验收记录](0.4.3-验收记录.md) |
| 真实 FN Connect | Windows 0.4.3 开发版配合飞牛 0.4.2-1，固定地址、独立分支小文件推送验证和 110 MiB LFS 下载通过。设备所有者已升级飞牛至 0.4.3，升级后完成独立仓库读取和 110 MiB Release 附件续传。0.4.4-1 双实例已核验飞牛 0.4.3-1 的兼容性。飞牛升级至 0.4.4-1 后已验证双实例共享额度、设备数、服务监测和模型流式响应。记录见 [0.4.4 验收记录](0.4.4-验收记录.md) |
| GitHub 同步 | 可选范围、约五分钟轮询、无冲突分歧自动合并、冲突页。已有里程碑按编号关联。导入审查摘要，发出署名 COMMENT，不代批、不复制逐行审查。新机器克隆源码无需开启同步 |
| Git 兼容性 | 首选系统 Git。默认分支保护需要系统 Git，开启后会阻止直推及自动同步写入该分支，PR 需要另一位有写权限的成员审批。部分克隆、原子推送等能力依赖后端。SSH 和 LFS 文件锁尚未覆盖 |

## 5. 下一轮工作顺序

1. **本机回归。** 新环境先执行第一节的检查。缓存边界与跨进程续传分别覆盖预写分片和真实中断缓存，两组都要保留。
2. **局域网协作。** 由设备所有者自行创建并登录第二个受限 NAS 账号。只用独立测试库，核对只读、讨论、写入、撤权、禁止直推、禁止自批及新提交使审批失效。两个使用同一身份的助手无法覆盖此项。
3. **继续外网验收。** 新版飞牛双实例已验收。按 [外网测试指南](0.4.2-外网测试指南.md) 验证 LFS 上传、切网重连、VS Code 和两台异地电脑的 HTTP、模型流式响应及提供端掉线恢复。
4. **继续实机验证 GitHub 同步。** 独立私有测试库已暂停，保留加密凭据、映射和历史。分支与议题冲突已解决。已在 0.4.4-2 验证旧的 32 KiB 样本和重复同步。新样本准备后 GitHub 返回 401，需由账号所有者在飞牛 HTTPS 页面更换授权。先核对双方各自独有的分支，再复验双向传输和重复同步。不得将本源码库或生产仓库作为同步实验目标。
5. **尚待实测。** 原生 Linux 桌面、真实系统重启后的自启动、真实 NAS 跨卷迁移。保持现有仓库位置和系统设置，直到有相应测试安排。

继续阅读 [使用说明](0.4.4-使用说明.md)、[验收记录](0.4.4-验收记录.md) 和 [项目 README](../README.md)。记录结果时区分本机模拟、真实局域网、外网及第三方服务，日志和截图先去除设备标识与登录信息。

</details>