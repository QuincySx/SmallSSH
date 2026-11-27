# 架构

SmallSSH 由桌面、CLI 和本机连接后台组成。三个入口从同一个源码仓库构建。

```text
cmd/desktop ────┬─ internal/ui/*  ─┐
                │                  ├─ internal/shared/client + 本机 IPC ── cmd/smallsshd
cmd/ssh-client ─┴──────────────────┘          (internal/daemon/*)           │
                                                                           ├─ internal/core/*  保险库、授权与审计
                                                                           ├─ internal/platform/*  本机 IPC、私有文件、系统认证
                                                                           └─ SSH / SFTP / 隧道 ── 服务器
```

## 分层

`internal/` 只有六个顶层目录。门禁约束的是边界而不是严格的单向顺序：

| 层 | 目录 | 边界约束（由 `go run ./tools check` 执行） | 职责 |
| --- | --- | --- | --- |
| 界面 | `internal/ui/` | 只被 `cmd/desktop` 使用；其他层不得依赖它 | MyGo 原生窗口、工作区、终端与文件工具、设置、审批，以及随界面打包的资源。 |
| 后台 | `internal/daemon/` | 只被 `cmd/smallsshd` 使用；前端依赖图不得编入 | 本机守护进程：服务编排、broker、SSH 连接池、线路、终端编码和本机 SSH Agent。 |
| 核心 | `internal/core/` | 不依赖界面与后台 | 安全与状态：保险库、审计、审批、访问策略、操作风险判定、所有者能力。 |
| 平台 | `internal/platform/` | 不依赖界面与后台 | 跨平台能力：本机 IPC、私有文件、系统认证与安全存储、硬件与原生签名组件。 |
| 共享 | `internal/shared/` | 不依赖界面；协议包不依赖保险库引擎（`core/vault`）与 `argon2` | 前后端契约与领域模型：协议、客户端 SDK、传输模型、连接配置、监控与服务器操作。 |
| 测试 | `internal/testkit/` | 仅 `*_test.go` 使用 | 合成服务器、代理与 Docker 夹具。 |

当前非测试代码中，`shared`、`core`、`platform` 之间仍有双向依赖：`core/vault` 使用 `shared/connectcfg`，而 `shared/client` 使用 `core/vault`；`platform/systemauth` 使用 `core/vault`，而 `core/vault` 使用 `platform/privatefs`。Go 的包级编译保证没有包循环，但层级之间还不是严格的单向关系。解开这一环需要另行拆分，本次只做搬家。

各层的具体包与职责：

| 包 | 职责 |
| --- | --- |
| `cmd/desktop`、`internal/ui/desktop` | MyGo 原生窗口、工作区、终端与文件工具、设置和审批。界面布局与入口见 [桌面设计](design/DESIGN.md)。 |
| `cmd/ssh-client` | 人类 CLI 和受托调用。所有者验证与受托会话沿用各自的授权入口。 |
| `internal/shared/client`、`internal/shared/protocol`、`internal/shared/vaultmodel` | SDK、进程和连接绑定、请求与响应类型，以及保险库数据模型（协议不依赖保险库引擎）。 |
| `cmd/smallsshd`、`internal/daemon/service` | 本机守护进程、后台身份、解锁交接、管理会话和锁定。 |
| `internal/daemon/broker` | 统一协调授权、目标、SSH 连接池、传输、服务采样和操作审计。 |
| `internal/core/approval`、`internal/core/accesspolicy`、`internal/core/operationrisk` | 会话与子操作、服务器策略、风险判定。 |
| `internal/core/vault`、`internal/core/auditlog` | 加密保存连接和策略，持久化本机审计及校验链。 |
| `internal/daemon/sshconn`、`internal/daemon/netroute`、`internal/shared/serverops` | SSH/SFTP 执行、网络线路、结构化服务器操作。 |
| `internal/daemon/identityagent`、`internal/platform/systemauth`、`native/macos` | 本机 SSH Agent 与 macOS 原生签名授权。 |
| `internal/shared/transfer`、`internal/shared/monitor` | 持久化传输任务、状态采样和有界数据模型。 |

`go run ./tools check` 执行三类依赖门禁：前端依赖图（`cmd/desktop`、`cmd/ssh-client`）禁止编入 `internal/daemon` 与 `internal/testkit`；协议包禁止依赖 `core/vault`、`internal/ui` 与 `argon2`；`internal/daemon`、`core`、`platform`、`shared` 与两个入口（`cmd/smallsshd`、`cmd/ssh-client`）禁止依赖 `internal/ui`，入口还禁止依赖 `internal/testkit`。门禁按各发布平台（darwin/arm64、linux/amd64、windows/amd64）的传递依赖图检查。生产桌面与 CLI 通过 SDK 调用同一个后台，SSH、SFTP、代理出站和端口转发编入 `smallsshd`。更多构建约束见 [开发与发布](DEVELOPMENT.md)。

## 请求、窗口与连接

1. 桌面在 UI 线程提交状态，由工作协程处理阻塞操作。异步结果按窗口、会话世代和请求身份核对，避免断开或重连后旧结果覆盖当前视图。
2. 保存连接只处理本机配置。显式连接按本次线路运行主机身份确认，再由后台完成认证和拨号。
3. 所有者管理能力来自已验证的本机控制连接。CLI 或 SDK 的受托操作走独立权限、挑战、批准与审计路径。签发和执行都复核目标及当前权限，详见 [安全与边界](SECURITY.md)。
4. 短操作在同一有效配置下复用已验证连接。交互式终端和长流使用各自的生命周期上下文。锁定、撤销和到期关闭对应访问，普通标签切换只改变展示。
5. 传输队列保存方向、路径、进度与目标身份。续传核对远端、数据前缀和内容指纹。目录下载通过父任务保留子文件清单和状态。

主窗口关闭是否驻留由「运行与后台」设置决定。独立守护进程的存在与可用的独立服务模式分开追踪，交付状态见 [需求](REQUIREMENTS.md#产品需求)。

## VNC 与 SSH 签名

VNC 默认使用工作区标签，WebView 中运行内置 noVNC。桌面运行固定目标的本机 WebSocket/TCP 适配，连接可直达 VNC 服务或使用经 `smallsshd` 授权的 SSH 回环隧道。关闭视图、取消连接和锁定都会清理它持有的通道。

macOS Secure Enclave 签名由包内原生辅助应用处理。签名调用方、密钥使用许可和服务器操作许可分别核验。SSH Agent 只返回签名，本地服务器操作审计由后台记录。

## 演进

当前交付本机模式。跨设备服务和远程网关需要独立主体、设备身份和授权入口。产品决定见 [本机核心与网关 ADR](adr/0001-local-core-and-gateway-evolution.md)。
