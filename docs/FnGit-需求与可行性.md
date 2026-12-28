# FnGit 需求与可行性

2026-12-27 · 产品目标与技术验证进度

**0.4.0 更新**　当前实现使用 FnGit Link 自带的仓库界面和 Git 后端。跨账号仓库授权、Issue、PR、Release 附件、Git LFS 基本传输和实验性 GitHub 同步已接入，实测范围见 [0.4.0 协作与同步](0.4.0-协作与同步.md)。下文保留最初方案、历史版本和完整目标，真实 GitHub 与 FN Connect 外网验收仍待安排。

目标是在 fnOS 上托管多人协作的 Git 仓库。成员在外网能用浏览器看代码，也能把同一个固定的 HTTPS 仓库地址交给 Git 和 VS Code。每个仓库可独立决定是否与 GitHub 双向同步。

**调研结论**　建议采用 fnOS 原生应用包、Gitea 和独立的 GitHub 同步服务。官方文档支持固定应用路径和仓库权限管理。项目能否满足最关键的外网要求，取决于 FN Connect 下的 Git 授权及长时间上传实测。

## 已确认的使用方式

| 场景 | 预期行为 |
| --- | --- |
| 运行环境 | 验证包面向 x86 飞牛 NAS，应用清单要求 fnOS 1.1.3100 或更高版本。电脑端目标为 Windows 10、Windows 11 和 Linux 的 x64 环境。 |
| 远程访问 | 访问 NAS 只走 FN Connect。无需自备域名、映射公网端口或另配 VPN。 |
| 成员协作 | 每人使用独立、受限的 NAS 本地普通账号。由设备所有者维护 FN Connect，协作者无需另行注册飞牛云账号。 |
| 日常操作 | 允许每台电脑首次配置或安装助手。之后用普通 Git 或 VS Code 执行克隆、拉取和推送。重新授权不应要求更改仓库地址。 |
| 大仓库 | 普通 Git 单次推送可能超过 100 MB。应验证实际传输量、传输时长和最终提交。 |
| 可选同步 | 关闭时 FnGit 独立使用。开启后，GitHub 和 FnGit 任一端收到新提交，另一端自动跟进。仅在本地执行 commit、未推送的内容仍留在本地。 |
| 同步范围 | 目标为仓库全部信息，涵盖所有普通分支、标签、提交、Issue、PR 以及相关协作记录。对无法对等写回的数据逐项列明差异。 |
| 时效 | 飞牛端发生变更后排队处理。NAS 每 5 分钟主动检查 GitHub。该间隔用于发现变化，大文件传输和失败重试另计。 |
| 冲突通知 | 同名分支发生分叉时先尝试自动合并。遇到冲突或失败，只在 FnGit 网页展示，不发邮件、飞牛系统通知或群消息。 |
| HTTP 转发 | 两台电脑位于不同网络，均能登录同一台飞牛。允许两边各运行一份助手。用户自选提供端和调用端的端口，支持模型推理和其他 HTTP 服务。 |

## FnGit Link 0.3.0 的范围

本版沿用 go-git 私有仓库。仓库页新增 GitHub 风格的导航、文件变更、三种主题，桌面端将端口转发升级为多条可保存链接。两端助手需登录同一飞牛账号。新增功能的使用说明和验收边界见 [0.3.0 记录](0.3.0-使用与验收.md)。

## FnGit Link 0.2.0 的范围

独立应用 `fngitlink` 注册 `/app/fngitlink/`，每个 NAS 用户可建立多个独立私有仓库。旧验证仓库 `probe.git` 原地保留。当前采用 go-git 和独立的仓库界面，现有仓库未迁入 Gitea。Windows 通过 WPF 和内置 WebView2 保持飞牛连接，Linux 通过 Tk 窗口和系统浏览器工作。使用方法见[连接和端口映射指南](../README.md)，此前实测范围见[0.2.0 开发与验收](0.2.0-开发与验收.md)。

### 将两台电脑的 HTTP 服务连起来

提供端选本机服务端口，生成随机配对密钥。调用端填写密钥并选择空闲的本机端口。飞牛按 NAS 用户和密钥核对双方，转发到提供端的回环地址。用户无需配置公网 IP 或对外监听模型服务。第一阶段仅限同一用户自己的两台电脑。Git 协作者拥有独立账号，不会由此获得模型访问权。

| 测试 | 目前证据与后续验收 |
| --- | --- |
| HTTP 与推理 | 真实飞牛局域网已测模拟模型列表、鉴权、SSE、取消、6 路并发、服务重启、映射撤销及密钥轮换。跨用户拒绝只在本地模拟环境验证。还需两台电脑、真实模型、长时间生成和网络中断恢复测试。 |
| Git | 两份 Windows 助手经飞牛 WebSocket 完成双向推拉、105 MiB 多文件与单个 101 MiB 文件测试。文件和提交校验结果见[局域网验证记录](局域网验证记录.md)。还需实测 FN Connect、受限账号、VS Code、Git LFS 和各平台。 |
| 同步 | 仓库级开关、Gitea、GitHub 协作数据及冲突处理沿用下文设计，未接入验证包，不收集 GitHub 密钥。 |

只对可信设备开放选定端口的全部 HTTP 接口。调用端仅绑定 `127.0.0.1`，适用于本地 API 客户端。模型 API 仍使用自己的访问令牌。数据会经过 NAS，连接中断后需检查映射状态并重新配对。验证版不支持浏览器网页直接访问映射端口、通用 TCP、UDP 或任意局域网 IP。

## 稳定网址怎么实现

飞牛为 FN ID 提供对应的 HTTPS 子域名，并按网络情况选择连接方式。[飞牛远程访问说明](https://help.fnnas.com/articles/v1/access/how-access)介绍了这一机制。[统一网关](https://developer.fnnas.com/docs/core-concepts/gateway-registration/)支持在系统域名下注册固定路径，转发前校验 NAS 会话，并向应用传递用户身份。安装前请核对[创建应用文档](https://developer.fnnas.com/docs/quick-started/create-application/)中的系统要求。

建议把 FnGit 打成[原生 FPK 应用](https://developer.fnnas.com/docs/examples/native/)，注册 `/app/fngit` 并在桌面提供入口。按 NAS 架构选择 [Gitea 二进制文件](https://docs.gitea.com/installation/install-from-binary/)及兼容的 Git 版本。仓库、LFS 对象、数据库、配置和同步状态持久化到应用数据目录，升级时保留，备份需做恢复验证。以下地址仅表达格式，示例域名不能用于克隆。

| 用途 | 拟用地址 |
| --- | --- |
| 应用首页 | `https://nas.example/app/fngit/` |
| 项目网页 | `https://nas.example/app/fngit/team/demo` |
| Git 远程地址 | `https://nas.example/app/fngit/team/demo.git` |

已在局域网确认应用入口为 `/app/fngitlink/`，Git 地址在本地克隆的配置中保持不变。外网的设备域名、应用路径、异地 Git 传输及连接稳定性仍待验证。短网址用于进入飞牛，不能据此拼出可用的 Git 地址。外网验收时要确认网页复制出的地址不含内网 IP、临时参数或凭据，换网络及重启后仍可使用。

### 浏览器和 Git 如何登录

1. **网页**通过飞牛校验后进入 FnGit。拟由适配服务把获准的 NAS 用户 ID 映射到独立 Gitea 用户，按仓库授予只读、可写或管理权限。默认私有，关闭自由注册。NAS 普通账号还可能使用其他已授权的服务，需独立检查共享目录、配额及应用权限。[飞牛账号类型](https://help.fnnas.com/articles/v1/contact/account-diff) · [普通用户权限](https://help.fnnas.com/articles/v1/contact/user-role) · [Gitea 仓库权限](https://docs.gitea.com/usage/access-control/permissions/)
2. **服务端**只接受系统网关转发的身份，清除外部传入的身份头后再传给 Gitea。Gitea 后端仅供适配服务访问。按公开地址配置 `ROOT_URL`，正确处理子路径和请求头。[Gitea 反向代理](https://docs.gitea.com/administration/reverse-proxies/)和[代理认证](https://docs.gitea.com/administration/authentication/)覆盖网页及 Git over HTTP。
3. **开发电脑**优先验证飞牛支持的用户授权方式能否让 Git 请求通过网关、续期和注销。助手只针对这台设备的 FnGit 路径工作，凭据交给操作系统安全存储。禁止共享管理员会话、手抄浏览器 Cookie 或把长期密钥放进 URL、Git 配置或日志。VS Code 使用所在环境中的 Git，应分别验收三个系统。[Git 凭据管理](https://git-scm.com/docs/gitcredentials) · [VS Code 源代码管理](https://code.visualstudio.com/docs/sourcecontrol/troubleshooting)

**首要未决问题**是登录授权能否覆盖 Git 的实际请求。标准 [Git HTTP 协议](https://git-scm.com/docs/gitprotocol-http)要求服务不依赖浏览器 Cookie。需要在无预先网页登录的终端中验证 `info/refs`、`git-upload-pack` 和 `git-receive-pack`。网页能打开或 `ls-remote` 成功都只证明部分链路可用。现有公开资料没有确认普通 Git 能直接复用飞牛会话，不能把官方 CLI 的授权能力视作第三方应用已获同样权限。

社区项目 [fnos-git-auth](https://github.com/donnel666/fnos-git-auth) 展示了通过客户端助手处理 FN Connect 登录的实践，其说明列有两步验证限制。它只能作为研究参考，无法证明当前系统的统一网关、会话续期和大文件传输都适用。如果没有可用且受支持的授权方式，需明确记录外网推拉未通过，不改用其他公网入口或降低 NAS 安全设置。

## 每个仓库的 GitHub 双向同步

Gitea 官方说明[推送镜像会强制覆盖目标端](https://docs.gitea.com/usage/repository/repo-mirror/)，而[仓库迁移](https://docs.gitea.com/usage/repository/migration/)只解决导入时的数据复制。建议保留两端正常可写的仓库，由 NAS 上的同步服务比较差异、处理冲突并核对结果。以下是设计建议，尚未实测。

### 开关和授权

- 仓库设置增加 **与 GitHub 双向同步**，默认关闭。只允许有管理权限的用户绑定目标。开启前显示目标所有者、仓库名、可见性、读写权限、两端差异和预计对外发送的内容。目标公开、可见性未知或权限明显不同的仓库需单独确认，避免把私有代码或讨论公开。
- 优先采用仅安装到指定仓库的 **GitHub App**，也可支持用户在安全设置页输入仅限该仓库的细粒度个人访问令牌。按需申请 Contents、Issues、Pull requests 读写权限。工作流和其他扩展权限另行列出。SSH 部署密钥可用于 Git 传输，访问协作记录仍需 API 授权。[GitHub App 权限](https://docs.github.com/zh/apps/creating-github-apps/registering-a-github-app/choosing-permissions-for-a-github-app) · [细粒度令牌权限](https://docs.github.com/zh/rest/authentication/permissions-required-for-fine-grained-personal-access-tokens) · [部署密钥](https://docs.github.com/zh/authentication/connecting-to-github-with-ssh/managing-deploy-keys)
- 凭据在 NAS 端受保护地保存，限制为同步服务使用，支持测试连接、轮换和解绑。协作者看不到密钥。开启后，任一端有写权限的人都可能间接改变另一端的内容。绑定时需核对双方成员权限、分支保护和可能触发的 [Actions 工作流](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax)。[GitHub 密钥保管建议](https://docs.github.com/zh/apps/creating-github-apps/about-creating-github-apps/best-practices-for-creating-a-github-app)
- 网页显示目标仓库、最近成功时间、下次检查时间、待处理数量和失败原因，提供立即同步及重试入口。关闭开关后停止发起新的同步并保留两端已有数据，显示已开始传输的最终结果。重新开启前重新比对差异。

### 两个方向怎样工作

| 方向 | 触发与检查 |
| --- | --- |
| FnGit → GitHub | 使用 [Gitea 本机事件通知](https://docs.gitea.com/usage/repository/webhooks/)把变更放进持久任务队列。GitHub 不可用时保留 NAS 上已成功的提交，网页显示待同步。 |
| GitHub → FnGit | NAS 主动出站，每 5 分钟检查[远端分支和标签](https://git-scm.com/docs/git-ls-remote)，用 API 增量获取协作数据。遵循 [GitHub 条件请求和限流指引](https://docs.github.com/zh/rest/using-the-rest-api/best-practices-for-using-the-rest-api)，网络恢复后补齐遗漏。无需把飞牛会话交给 GitHub 或额外开放入站 Webhook。 |

按仓库串行处理，记录两端对象 ID、上次共同版本、变更来源和处理结果。已同步内容再次触发事件时跳过。定期对账，避免重复创建 Issue、循环推送或漏掉服务停止期间的更新。两端分别写入，若只有一端成功，页面显示部分完成，重试前重读双方最新状态。

### 数据范围和差异

| 内容 | 目标行为与限制 |
| --- | --- |
| 普通分支、提交、标签 | 双向同步全部普通分支及新标签，保留原提交及作者。平台内部引用不直接推送。删除、强推改写历史和同名异值标签暂停等待处理，防止误删或恢复已删除的分支。 |
| [Issue](https://docs.github.com/zh/rest/issues/issues)、[评论](https://docs.github.com/zh/rest/issues/comments)、标签、里程碑、指派 | 双向同步新增、修改、关闭及重新打开。维护两端编号、用户和链接映射。同一字段被并发修改时保留两份内容并提示。无对应账号的指派显示原始信息。 |
| [PR](https://docs.github.com/zh/rest/pulls/pulls)、[评审](https://docs.github.com/zh/rest/pulls/reviews)、行内评论 | 先同步来源分支和目标分支，再关联 PR。同步标题、说明、状态与可映射的讨论。来自外部 Fork、已丢失的分支、过期代码行或无法重建的历史合并，保留原始记录和链接。评审意见可展示，不代替人类审批。 |
| [发布版本及附件](https://docs.github.com/zh/rest/releases/releases)、[Wiki](https://docs.github.com/en/communities/documenting-your-project-with-wikis/adding-or-editing-wiki-pages)、表情反应 | 尽量双向复制正文、版本、文件和关联关系，校验附件完整性。Wiki 单独比较历史。无对等接口、权限不足或无法保持原作者时标记差异。 |
| [Discussions](https://docs.github.com/zh/graphql/guides/using-the-graphql-api-for-discussions)、[Projects](https://docs.github.com/zh/issues/planning-and-tracking-with-projects/automating-your-project/using-the-api-to-manage-projects)、Actions、检查结果、包及其他平台数据 | 按 API、权限与目标模型建立支持清单。没有等价字段的内容优先只读展示或保留来源链接。流水线历史、星标和关注等平台行为无法保证在另一平台重建。 |
| 账号、成员权限、分支保护、密钥 | 只展示有权查看的差异，不自动扩权或改写保护规则。密钥、个人令牌和 Actions Secrets 不复制。[GitHub Secrets API](https://docs.github.com/en/rest/actions/secrets)不返回密钥内容。 |

两端能力以 [Gitea API](https://docs.gitea.com/api/) 和 GitHub 对应接口为准。通过 [GitHub App 安装身份](https://docs.github.com/zh/apps/creating-github-apps/authenticating-with-a-github-app/authenticating-as-a-github-app-installation)创建的协作记录会归属于应用。保留来源作者、原编号、原时间及链接，不能承诺原生编号、发布身份和时间完全相同。页面应区分已同步、仅保留来源、需处理、权限不足和不支持的项目。

### 自动合并和冲突

1. 两端提交相同则跳过。一端包含另一端全部历史时，按 [Git 快进规则](https://git-scm.com/docs/git-push)更新落后端。
2. 同名分支从共同提交分叉时，在隔离环境[尝试三方合并](https://git-scm.com/docs/git-merge-tree)。无冲突、分支规则允许且双方最新提交未变化时，只创建一个合并提交并将同一个提交同步到两端。自动合并针对同名分支的分叉，不自动批准或合并业务 PR。
3. 发生冲突、没有共同历史或[分支保护](https://docs.github.com/zh/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches)拒绝时保留两端历史，仅暂停受影响项。网页列出分支、两端提交、涉及的文件和处理入口。人工解决后核对并恢复，其他分支继续同步。
4. 禁用强制覆盖。两端任一端在处理期间又有新提交时重新计算。纯文本合并成功不能保证业务逻辑正确，已有评审及检查要求继续生效。

## 大文件和带宽

| 情况 | 处理建议 |
| --- | --- |
| 多个文件合计推送超过 100 MB | 继续使用普通 Git。以压缩后真正发出的数据量为准，测试分块上传、请求体限制、网关超时、会话有效期和中断恢复。GitHub 另有[单次推送 2 GB 限制](https://docs.github.com/zh/repositories/creating-and-managing-repositories/repository-limits)。 |
| 单个文件超过 100 MiB | [GitHub 会拒绝该普通 Git 文件](https://docs.github.com/zh/repositories/working-with-files/managing-large-files/about-large-files-on-github)。建议首版支持 [Gitea LFS](https://docs.gitea.com/administration/git-lfs-setup/) 与 [GitHub LFS](https://docs.github.com/zh/repositories/working-with-files/managing-large-files/about-git-large-file-storage)，同步指针和真实文件内容。先确认目标端对象齐全，再更新引用。检查 GitHub 套餐额度和单文件上限。 |
| 历史提交已有超限文件 | 首次绑定时检查待发送历史，指出文件和所属提交。暂停受影响的同步，保留 NAS 上的原始数据。开启 LFS 不会自动转换旧提交，不擅自重写历史。 |

按[飞牛公布的中继带宽](https://fnnas.com/fn-connect)，假设实际传输 100 MB 数据，2 Mbps、12 Mbps 和 40 Mbps 下理论最短用时分别约为 6 分 40 秒、67 秒和 20 秒。实际速度取决于连接方式、家庭上行带宽和协议开销。NAS 到 GitHub 的出站同步另行计时。未发现官方对第三方 Git 上传大小及连接时限的明确保证，须实测。

## 建议的验收顺序

以下是正式验收条件。本地模拟测试不能替代真实网络验收。建议先用无敏感内容的测试仓库完成前两项，再投入完整同步功能开发。

| 顺序 | 验收动作 | 通过条件 |
| --- | --- | --- |
| 1 | 确认 NAS 架构、应用入口和实际域名。用受限账号从非局域网打开网页，首次配置助手后关闭浏览器，执行克隆、拉取、推送。 | Git 操作成功，网页能看到相同提交。会话过期可续期或提示重新授权，换网、应用重启后原 HTTPS 地址仍有效。 |
| 2 | 使用实际传输量超过 100 MB 的多文件提交，并单独用一个超过 100 MiB 的 LFS 文件，在中继路径推拉。 | 重新克隆后核对提交和文件内容。中断时不报告成功，重试可完成。记录实际字节数、连接方式、耗时和错误信息。 |
| 3 | 在 Windows 10、Windows 11 和 Linux 的命令行与 VS Code 中交叉使用只读、可写和未授权账号。 | 只读不能推送，可写可推拉，未授权不能读取私有内容，停用账号后原凭据失效。 |
| 4 | 用两个隔离仓库验证同步开关、首次导入、双向新增分支和标签、断网重试、关闭及重新开启。 | 仅绑定仓库发送数据。正常联网时在下个检查周期发现 GitHub 变更。关闭后不发起新同步，不重复推送。 |
| 5 | 双方分别编辑不同文件和同一行，模拟分支保护拒绝、改写历史、一个目标写入失败。 | 可合并时两端最终提交 ID 一致。其余情况保留两边内容，FnGit 网页提示原因与恢复方法。 |
| 6 | 双向创建、编辑和关闭 Issue 与 PR，测试跨库 PR、评审、附件、Wiki、发布版本、LFS 和令牌失效。 | 无重复记录和循环更新。原作者与来源可追溯。无法同步的字段、未传完的文件和权限错误清晰可见。 |

文档使用示例主机名，真实设备标识、访问凭据和配对密钥不写入项目。
