# Fn统一网关客户端独立发布计划

2026-12-30 交接，基于独立分支 `fn-gateway` 的功能提交 `ef53b06`。本文是开发计划，尚未实现。当前可用功能与已测结果见[开发交接](HANDOFF.md)、[使用说明](Fn统一网关-使用说明.md)和[验收记录](Fn统一网关-验收记录.md)。

## 用户希望解决的问题

Windows 每次修复界面后都要重新把 EXE 放进 FPK，用户得升级飞牛才能在桌面窗口下载新版。目标是一次升级飞牛加入订阅能力，之后只发布 Windows 安装包，飞牛自动显示最新版并保持旧版可下载。需要新协议或服务端修复时再升级飞牛。

**首期验收以飞牛自动发现、展示和提供兼容安装包为准。** Windows 一键更新属于后续建议，单独开发。以下检查间隔、标签、签名格式、缓存数量均为建议值。此轮只要求交接，尚未授权公开发布二进制文件、创建正式发布标签或安装新包。

## 接手第一步

在项目根目录使用 PowerShell 7.3 及以上版本。先确认远端读写地址均属于 `Wait-R/FnGit-Link`，目标分支为 `fn-gateway`。如远端有并行更新，先保留本地变更、合入并复核。不得强推、重置工作区或改动 `main`。不要把本机未跟踪的 `AGENTS.md` 一起提交。

```powershell
git status -sb
git remote get-url origin
git remote get-url --push origin
git ls-remote origin refs/heads/fn-gateway refs/heads/main
git log -3 --oneline
go version
go mod verify
go test ./internal/gateway -run '^TestHelperDownloads$|^TestUnified' -count=1
```

完整依赖、打包与桌面自检命令见[构建与验证](HANDOFF.md#构建与验证)。优先在本机用临时目录和模拟发布服务开发，第一步不需要登录 NAS、配置 GitHub 令牌或上传真实附件。

## 优先实施顺序

### 1. 分开三种版本号，先写回归测试

| 版本 | 现有代码与改动方向 |
| --- | --- |
| 飞牛服务端 | `standalone/package/manifest` 和 `cmd/nas/main.go` 的 `release` 表示实际安装的 FPK。单独保存该值。检查 `internal/gateway/gateway.go` 的 `X-FnGit-Version` 与 `ports.go` 的界面版本，两处目前都读取 `g.helpers.Version`。 |
| FPK 内置客户端 | `build-gateway.ps1` 现用同一个版本编译引擎和飞牛，并复制 EXE 到 `app/helpers`。记录内置客户端自己的版本和指纹，保留离线兜底。旧包缺少独立版本信息时沿用原逻辑。 |
| 推荐下载客户端 | `internal/gateway/downloads.go` 的 `LoadHelpers` 在启动时填充下载索引。保留原 `/v1/helpers` 返回的 `Version`、`Packages` 形状，将推荐客户端版本与飞牛版本分开。旧客户端和旧网页仍能识别下载文件名。 |

先用本机测试模拟飞牛版本固定、内置包与新下载包版本不同。切换推荐包后，下载版本、大小、指纹和文件内容要一起变化，飞牛页面与诊断版本保持不变。旧版 FnGit Link 的下载逻辑仍需通过 `TestHelperDownloads`。

### 2. 让 Windows 可以单独构建

- 从 `build-gateway.ps1` 提取可复用的 Windows 构建步骤，复用 `desktop/build-windows.ps1`。仅构建客户端时无需 fnpack，也不写飞牛清单、不生成 FPK。保留完整打包入口。
- 用同一客户端版本驱动 `desktop/Program.cs`、程序集产品和文件版本、Go 引擎的 `gatewayRelease` 及桌面测试夹具。继续检查 Rain 署名、x64 架构和诊断版本。调整 `standalone/verify.py`，让完整打包校验对照指定的内置包，避免将以后单独构建的新 EXE 误当作内置包。
- 建议 Windows 发布标签为 `gateway-windows-v<版本>`，明确指向 `fn-gateway` 已验证提交。飞牛标签另用 `gateway-fnos-v<版本>`。Windows 附件为 `FnGateway-<版本>-windows-x64.exe`、`update.json`、`update.json.sig` 和 `SHA256SUMS.txt`。普通源码推送无需触发正式发布。
- 发布清单至少包含产品、平台、客户端版本、最低飞牛版本、文件名、字节数、SHA-256 及简短中文说明。先生成本地发布目录并用测试密钥跑通验签，生产签名私钥由发布者在仓库外保管。订阅端只内置可信公钥，验证原始清单字节，再校验附件。清单签名、Windows 程序签名和飞牛包签名分别记录。首次公开发布前确认发布范围和签名安排。

### 3. 飞牛后台检查、校验和缓存

- 仅在 `cmd/nas/main.go` 独立网关模式启动可取消的后台任务。与现有 `UsageLoop` 并行，启动和关停都不能等待 GitHub 长时间响应。测试中注入模拟源，避免自动化测试访问真实外网。
- 启动时检查一次，随后建议每 30 分钟检查，提供手动刷新。并发触发合并为一次请求，支持条件请求、超时、失败退避和限流等待。只读公开仓库，使用 [GitHub Releases 列表接口](https://docs.github.com/en/rest/releases/releases#list-releases)与[发布附件接口](https://docs.github.com/en/rest/releases/assets)。无需 NAS 提供入站回调端口。
- 同一仓库有多个产品。分页筛选独立网关 Windows 正式发布，排除草稿、预发布、其他产品、错误平台和附件不完整的版本。按四段数字比较，缺省修订号按 0 处理，例如 `0.3.0-10` 高于 `0.3.0-2`。若最新版本要求更高的飞牛版本，提示原因并保留最高兼容版。拒绝自动降级和同版本不同指纹的静默替换。
- 仅从指定仓库的合法 HTTPS 发布附件获取文件，限制跳转、超时和体积，沿用当前 128 MiB 上限。安装包放在应用持久数据目录的独立缓存里。先写临时文件，核对签名、名称、大小、架构和摘要，通过后再原子切换索引。不要直接覆盖 FPK 内置文件或在 NAS 执行 EXE。
- 现有 `g.helpers` 仅启动时赋值。加入后台更新后使用不可变快照或锁保护，网络和文件传输期间不持有网关全局锁。保留最近两个已验证缓存版本及内置包。旧下载进行中避免清理对应文件。校验失败、空间不足或 GitHub 不可用时，依次回退到有效缓存和内置包。重启时重新核对缓存。

### 4. 沿用飞牛桌面入口

- 修改 `internal/gateway/portal.js` 中的 `guide()` 及对应样式。在现有「Windows 客户端」窗口显示推荐版本、大小、更新说明、最近检查时间、GitHub 直连和飞牛缓存下载。指纹和历史版本默认折叠，界面保持简洁。
- NAS 上行约 2 Mbps，外网优先提供 GitHub 直连，访问 GitHub 困难时仍可从飞牛下载。下载索引从飞牛同源接口读取。发布说明按纯文本展示，不向外部请求附带飞牛登录信息。
- `internal/gateway/portal.go` 沿用现有登录身份。普通账号可查看、下载，订阅开关、手动触发后台更新和缓存管理建议复用全站限速的 `g.manages` 权限判断。保留下载端点的 GET、HEAD、Range、ETag 和文件变化检查。

### 5. 后续可选的 Windows 一键更新

复用同一份签名清单。建议默认提示、由用户点击安装。先处理活动 HTTP、TCP、WebSocket 连接和多实例共用 EXE 的情况，保留原路径、启动参数、自启动偏好、登录状态、映射和规则。测试文件占用、无写权限、启动失败回退与更新中断。飞牛 FPK 仍由用户确认安装。

## 交付前检查

- [ ] 本机模拟发布列表混入 FnGit Link、飞牛包、预发布、错误平台及不兼容新版，始终选对最高兼容 Windows 包。
- [ ] 覆盖断网、限流、损坏清单、签名错误、摘要不符、缓存写入中断、服务重启和首次离线启动。失败时当前可用包仍能下载。
- [ ] 验证受限账号权限、并发检查、旧包断点续传与切换新版本同时发生。下载和检查期间持续运行 HTTP 与 TCP 回显，确认转发不受阻。
- [ ] 执行交接里的 Go、竞态、网页脚本、打包和 Windows 桌面自检，新增版本、订阅和缓存用例。复查「···」菜单不会随更新状态刷新跳位。
- [ ] 经用户确认发布范围后，使用已签名的发布清单和已核对的附件做真实 GitHub 验收。用户确认指纹并保留数据升级一次支持订阅的 FPK 后，再发布一个仅 Windows 变化的版本。记录飞牛版本未变、页面发现新包、两种渠道下载指纹一致、离线回退可用的证据。
- [ ] 每个功能提交附对应中文说明，更新交接、使用说明和验收记录。只暂存本轮源码与文档，执行 `git diff --cached --check`，再次核对远端后仅推送 `HEAD:refs/heads/fn-gateway`，核对远端提交并给出链接。二进制文件不进入源码提交。
