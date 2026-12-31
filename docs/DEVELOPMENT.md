# 开发、构建与发布

本文是构建、测试、CI 与依赖升级的唯一权威说明。README 只保留用法；`AGENTS.md` 只保留工作流约束，两者都不重复这里的命令细节。

## 前置条件

- 使用 `go.mod` 的 `go` 指令指定的 Go 工具链或更新的兼容版本；CI 同样从该文件读取版本。
- macOS 上构建系统认证组件还需要 Swift 编译器（`/usr/bin/swiftc`）与 `codesign`。
- 依赖固定在 `vendor/`，普通构建自动使用；**不要用 `-mod=mod` 绕过**，那会丢掉 vendored 的 macOS 密码框修复。

## 任务入口

Go 没有 npm scripts，`go generate` 官方限定为代码生成，所以全部任务都是 `tools/` 下的 Go 命令，并收成一个前门：

```sh
go run ./tools                 # 列出全部任务
go run ./tools <任务> [参数]    # 与 go run ./tools/<任务> 等价
```

| 任务 | 用途 | 日志 |
|---|---|---|
| `archive` | 将指定平台已打包产物收成 `build/dist/*.tar.gz`，保留执行权限与符号链接；CI 与本机使用同一入口（`-platform`） | `build/logs/archive-<时间>.log` |
| `check` | vendor 补丁校验 + `gofmt -l` + 并发全平台依赖图校验 + `go vet` + `go test`（默认启用 Go 测试缓存与 `test_fast_kdf`，支持 `-nocache`、`-failfast`、`-prod-kdf`）。**CI 跑的是 `-nocache`** | `build/logs/check-<时间>-<唯一后缀>.log` |
| `compile` | 只编译 Go / CLI，不打包或启动桌面（`-platform all`、`-pkg`）；产物 `build/compile/<goos>-<goarch>/` | `build/logs/compile-<时间>.log` |
| `proxy-probe` | 在 `build/proxy-probe/` 的独立模块编译选定代理出站，比较基线、无 Hy2、含 Hy2 的体积和首次/重复构建耗时（`-platform`）；不运行产物 | `build/logs/proxy-probe-<时间>.log` |
| `deps` | 显式依赖更新：`-update` 按 go.mod 重建 vendor、重新应用密码框与 Vision 补丁、复核原哈希并生成许可证 | `build/logs/deps-<时间>.log` |
| `security` | 固定 govulncheck 对桌面/守护进程/CLI 做已知漏洞可达性分析；`-snapshot` 下载官方数据库快照离线分析；`-binary` 检查构建产物 | `build/logs/security-<时间>.log`、同名 JSON 与数据库快照 |
| `test` | 只跑 `go vet` + `go test`（`-race`、`-short`、`-nocache`、`-failfast`、`-prod-kdf`、`-v`、`-pkg`、`-run`、`-tags`、`-timeout`、`-serial`）；跨进程 `service_integration` / `preview_qa` 自动保留生产 Argon2id | `build/logs/test-<时间>[-race]-<唯一后缀>.log` |
| `identity-qa` | 编译/签名 macOS SSH 密钥原生模块并运行纯内存授权 QA。`-keychain` 验证隔离的合成钥匙串记录，`-embedded` 测量隐藏的指纹控件，`-snapshots` 离屏渲染合成密钥请求，核对系统图标和技术字段的等宽排版。所有路径均无系统认证弹窗 | `build/logs/identity-qa-<时间>-<唯一后缀>.log`、`build/snapshots/ssh-key-authorization/` |
| `ui-review` | 将 `build/` 内离线 PNG 或 SmallPen view JSON 汇成编号联系表与 `index.json`；或使用 `-baseline` / `-current` 对比改前改后真实 App 离屏 PNG，生成三联差异图、`diff.json` 并支持 `-fail-on-diff` / `-threshold` 像素回归门禁；不捕获真实窗口、访问连接数据或打开 App | `build/review/`（`-output` 必须在 build/） |
| `build` | 编译原生组件与各平台 CLI，再调 MyGo 打包（`-platform`、`-check`）；`-generate-only`仅更新两份受提交生成文件，不打包或下载平台运行库 | 标准输出 |
| `dev` | 静默开发进程：`run` / `status` / `show` / `stop`（`-data-dir`） | — |
| `install` | 将已打包的本机 macOS 版本放入 `/Applications/SmallSSH.app`，校验签名、替换后删除旧版、不启动（可用 `-source` 选择固定候选包） | `build/logs/install-<时间>.log` |
| `service` | 只读核验指定后台的真实 SDK 身份握手与状态，不启动 / 解锁后台（`-executable`、`-data-dir`） | `build/logs/service-<时间>-<唯一后缀>.log` |
| `system1` | System 1 离线数据/评测/训练/导出：`export` / `golden` / `distill-prep` / `eval` / `train` / `holdout` / `export-gguf`；prompt 一律走 Go `FormatJudgePrompt`，权重只进 `build/` | 黄金集 `tools/system1/testdata/golden/`；蒸馏/评测/GGUF 产物 `build/system1/` |

日志名称在时间后追加唯一后缀，避免并行任务互相覆盖；同一轮扫描的 JSON、数据库快照沿用对应日志的文件名前缀。

CI 必须调用同一批入口；需要新能力时新增一个 `tools/` 任务，而不是在工作流里另写一套命令。

`proxy-probe` 是显式运行的依赖评估，不属于 `check` 或发布构建。它复制 `tools/proxy-probe/fixture/` 的独立 `go.mod` 到 `build/`，在那里解析依赖并用纯 Go、裁掉符号的参数编译，不改应用的 `go.mod`、`go.sum` 或 `vendor/`。报告中的独立可执行文件体积包含 Go runtime 和公共依赖，不能直接当成桌面应用包的增量；本任务也不验证协议握手、连接成功或运行时内存。

启用 `with_proxy_core` 时，任务入口会自动附加上游需要的 `with_utls,with_quic` 标签；链接参数由任务统一设置；不带 `with_grpc`，VLESS gRPC 由 sing-box 自带的 HTTP/2 实现（v2raygrpclite）承载，不编入 `google.golang.org/grpc`。MyGo 通过 GOFLAGS 的标签和 MYGO_LDFLAGS 接收同一配置；不要用裸 `go build` 代替任务入口，以免遗漏协议。SSH、SFTP、隧道、代理与会话运行时只编入 `smallsshd`；Desktop 与 CLI 通过已验证的本机 IPC 调用。代理模块在守护进程内按 SSH 连接创建，返回的 socket 关闭时释放会话池，不另起代理内核进程。`check` 检查两个生产前端的 go list 依赖图，禁止重新引入 broker/service/sshconn/netroute 及 sing-box 运行时。共享消息和证明规则放在 protocol，公开 SSH 数据在 sshdata，本机密钥预检在 sshkey。

### 可选代理内核

默认提供基础代理。在任务命令的 `go run` 后加 `-tags with_proxy_core` 即可启用 sing-box 的五种节点协议，桌面、CLI 和后台使用同一配置。保险库格式共用。在同一数据目录切换版本前，通过原版已验证的管理会话停止后台，新版才能启动自己的后台。以下命令在一个工作区依次打包 macOS arm64，两份应用和归档均可保留。

```sh
go run ./tools build -platform darwin/arm64
go run ./tools archive -platform darwin/arm64
go run -tags with_proxy_core ./tools build -platform darwin/arm64
go run -tags with_proxy_core ./tools archive -platform darwin/arm64
```

默认应用位于 `build/darwin-arm64/`，启用代理内核的应用位于 `build/with_proxy_core/darwin-arm64/`。归档分别为 `build/dist/smallssh-darwin-arm64.tar.gz` 与 `build/dist/smallssh-proxy-core-darwin-arm64.tar.gz`。同一个标签也适用于 `check`、`test`、`compile`、`dev` 和 `install`。两种配置均支持基础 SSH、SOCKS5、HTTP(S) CONNECT 和 SSH 跳板机。

依赖版本先改 `go.mod`，然后在明确更新依赖的任务中执行 `go run -mod=mod ./tools deps -update`。该例外仅用于更新，不用于日常编译。密码框补丁应用后必须与原哈希一致；上游变化时任务会失败，不能自动刷新哈希绕过审核。随后运行 `go run ./tools check`、`go run ./tools security -snapshot` 和相应平台的 `compile` / `build -check`。govulncheck 的 JSON 模式不会仅因输出 finding 自动失败，security 任务会解析结果：源码模式对可达漏洞失败，二进制模式对受影响符号告警失败。二进制模式没有调用图，存在符号不代表存在可利用路径。数据库、扫描或结果解析失败同样失败；0 只表示所用数据库内未检出对应告警，不覆盖未知漏洞、未正确归属的 fork 或全部动态调用。

发布用 CLI 与守护进程统一去除调试符号。macOS 本机 ad-hoc 打包后，将资源目录旧 CLI 入口改为指向 `cli/smallssh` 的相对符号链接，避免同一可执行文件重复占用体积；随后只重新封装外层应用签名并执行深层严格校验，保留原生辅助组件的签名与哈希。指定发行签名身份时跳过此压缩步骤；其它目标仍保留兼容副本。

macOS 本机安装使用 `go run ./tools install`。先按本机架构打包；并行构建时可用 `-source /固定候选包/SmallSSH.app` 明确选择已核验的包，避免读入被其它构建替换的产物。安装任务核对已有应用的 bundle ID，在同一目录暂存完整新包并校验签名，再替换。不保留旧版备份或失败的候选副本。替换期间仅临时保留原包用于失败还原，成功后立即删除；若替换和还原都失败，则报告原包的临时位置以便恢复。它不请求管理员权限、不启动或退出应用；没有目录写入权限时直接报错。 主程序、CLI 和后台若与当前版本的权限和 SHA256 完全一致，会通过硬链接保留原可执行文件 inode，再检查完整候选包签名，避免替换同一程序时令仍在运行的 macOS 进程失去身份。后台代码发生变化时仍须按下节先经已验证管理会话 Stop 后更新，不能把身份校验放宽成只认路径。

### 开发时的静默重启

```sh
go run ./tools dev run       # 监听修改并自动重编译，每次重启均隐藏
go run ./tools dev status    # 只读取就绪、可见、焦点和激活次数
go run ./tools dev show      # 只有明确要求查看时才执行，显示已有开发窗口
go run ./tools dev stop      # 正常退出开发进程和监听器
```

`dev run` 先构建并暂存本机 `smallsshd`，由 MyGo 将其放入开发包。修改后端代码前，先通过已验证管理会话的 Stop 停止旧服务，再停止并重新运行开发任务以重建守护进程。服务身份与新产物不同时会拒绝接入，不强制抢占，也不回退 GUI 内嵌后端；跨版本服务更替的用户流程仍属 U04 后续工作。

开发进程默认使用正式数据目录下独立的 `development/`，不会自动解锁或读取正式凭据；`-data-dir /完整/测试目录 run` 可指定，后续 `status / show / stop` 用同一个目录。后台模式在启动原生事件循环前使用 accessory 策略，主窗口以 Hidden 创建，不先显示再隐藏、不恢复上次可见状态。显示窗口不会解锁或批准 SSH 权限。

### 本机后台只读诊断

```sh
go run ./tools service -executable /Applications/SmallSSH.app/Contents/Resources/smallsshd
```

可用 `-data-dir` 指向其它明确选择的私有目录。该任务只通过现有 SDK 完成进程身份与 TLS 校验并读取状态，不读取保险库内容、不解锁、不授予连接权限，也不自动重启身份不符的后台。更新后报“无法验证调用进程实例”时，先用 macOS `codesign --verify --verbose=4 PID` 对照固定后台路径检查进程；不要关闭身份校验来恢复连接。

### 独立守护进程回归

```sh
go run -tags with_proxy_core ./tools compile -platform darwin/arm64
SSH_CLIENT_TEST_DAEMON="$PWD/build/with_proxy_core/compile/darwin-arm64/smallsshd" go run -tags with_proxy_core ./tools test -pkg ./internal/shared/client -tags service_integration -race -run TestDaemonProcessSharesOneCoreAcrossFrontendsAndProxyProtocols
```

该测试只启动真实无界面守护进程、合成 loopback 服务器和临时私有目录，覆盖六种代理 SSH/SFTP、多前端共用、单个管理会话关闭及明确锁定。可将 daemon 路径换为打包产物；macOS 上再设置 SSH_CLIENT_TEST_CLI 指向包内 CLI，并将 run 选择器加上 TestPackagedCLIAgentUsesDaemonAndLocksOnInterrupt，可用私有伪终端验证 agent 解锁/中断锁定，不打开桌面或读取真实凭据。

### 锁屏审批与草稿确认

macOS arm64 上用同一包内的 CLI 和守护进程验证锁屏审批。测试通过 MyGo 内存界面操作临时保险库和回环 SSH 服务，覆盖解锁后拒绝、明确同意后只执行一次及 Agent 会话恢复。不会启动桌面窗口。

```sh
go run ./tools build -platform darwin/arm64
SSH_CLIENT_TEST_CLI="$PWD/build/darwin-arm64/SmallSSH.app/Contents/Resources/cli/smallssh" \
SSH_CLIENT_TEST_DAEMON="$PWD/build/darwin-arm64/SmallSSH.app/Contents/Resources/smallsshd" \
  go run ./tools test -pkg ./internal/ui/desktop -tags service_integration -run TestPackagedLocked -race -v -nocache
```

以下命令单独生成中英文审批、锁定未确认和草稿确认的离屏截图。

```sh
SSH_CLIENT_PREVIEW_QA=1 SSH_CLIENT_UI_SNAPSHOT_DIR="$PWD/build/snapshots/security-interactions" \
  go run ./tools test -pkg ./internal/ui/desktop -tags preview_qa -run TestSecurityInteractionSnapshotsWithoutWindows -nocache
```

### 需要额外依赖的测试

终端集成测试默认不参与 `check`：

```sh
go run ./tools test -race -tags terminal_integration -run TestGhostty -pkg ./internal/ui/desktop
```

该测试需要 Ghostty 库，MyGo 构建会从其官方发布下载并核对固定 SHA256。

离线界面快照须显式启用，输出仍放在 `build/`，不会打开系统窗口：

```sh
SSH_CLIENT_PREVIEW_QA=1 SSH_CLIENT_UI_SNAPSHOT_DIR="$PWD/build/snapshots/connection-capabilities" \
  go run ./tools test -pkg ./internal/ui/desktop -tags preview_qa -run TestConnectionCapabilitiesSnapshotsWithoutWindows
go run ./tools ui-review -baseline build/snapshots/before -current build/snapshots/after -output build/review/diff -fail-on-diff
```

`-tags` 同时传给 vet 和测试；`check` 也接受这些测试参数。PKCS#11 的 macOS / Linux 原生 ABI 与卡住签名回归需要本机 C 编译器，只编译仓库内合成令牌夹具，产物位于 `build/test-fixtures/`。它们不枚举或访问真实硬件。Windows / Linux 的交叉编译不替代各系统的运行验收。


可用 Linux Docker / Compose 测试主机验证更新保留数据和未选中的服务。管理页面快照使用合成数据，无需真实服务器。

```sh
SSH_CLIENT_DOCKER_QA=1 go run ./tools test -pkg ./internal/daemon/broker -run TestLiveDockerComposeUpdatePreservesDataAndUnselectedService -timeout 300s
SSH_CLIENT_PREVIEW_QA=1 SSH_CLIENT_UI_SNAPSHOT_DIR="$PWD/build/snapshots/management" \
  go run ./tools test -tags preview_qa,terminal_integration -pkg ./internal/ui/desktop -run TestManagementResourceSnapshotsWithoutWindows
```

### 原生 VNC 客户端（RFB 引擎与无窗口回归）

VNC 客户端按三层解耦实现，无 WebView、无本机 WebSocket 桥接，前端仍不得引入 SSH 或代理内核：

- `pkg/rfb` 与 `pkg/rfb/linuxassist`：纯 Go 标准库（零外部依赖、零 `internal/` 耦合），可供其他 Go 软件直接复用；
- `pkg/rfbui`：独立 MyGo GPU 原生 VNC 查看器控件（仅依赖 `pkg/rfb` 与 `github.com/egoist/mygo/ui`，零 `internal/` 耦合），可供其他 MyGo 应用直接复用；
- `internal/ui/desktop/vnc*.go`：SmallSSH 工作台薄适配层（标签页、全屏、保险库凭据、SSH 隧道与审批诊断弹窗）。

```sh
go run ./tools test -pkg ./pkg/rfb/... -race -v
go run ./tools test -pkg ./pkg/rfbui -race -v
go run ./tools test -pkg ./internal/ui/desktop -run TestVNC -race -v
```

测试使用合成 RFB 3.8 服务器、临时独立目录与合成凭据，覆盖 `VNCAuth` / `VeNCrypt` TLS 指纹核验、`Raw`/`CopyRect`/`RRE`/`Hextile`/`Zlib`/`ZRLE`/`Tight` 编解码、动态分辨率（`ExtendedDesktopSize`）、UTF-8 双向剪贴板（`ExtendedClipboard`）、macOS `Cmd → Ctrl` 映射、触控板平滑滚动、直连与 SSH 转发隧道、锁定清理，以及黑屏诊断与 TigerVNC 配置命令校验。

## 产物与提交边界

构建会写到的路径只有下表这些：

| 路径 | 谁写 | 是否提交 |
|---|---|---|
| `build/<platform>/`、`build/with_proxy_core/<platform>/`（`SmallSSH.app`、exe、deb、tar.gz） | `tools build`、MyGo | 否（`/build/`） |
| `build/dist/`（按版本和平台的 tar.gz） | `tools archive` | 否（`/build/`） |
| `build/logs/`、`build/snapshots/` | `check` / `test` / 无窗口快照测试 | 否（同上） |
| `build/compile/`、`build/with_proxy_core/compile/`、`build/test-fixtures/` | 交叉编译 / 原生测试夹具 | 否（同上） |
| `resources/<goos>-<goarch>/`（`biometric-helper`、`libsmallssh-auth.dylib`、`cli/smallssh`、`ssh-client`） | `tools build` 暂存 | 否（`/resources/*-*/`） |
| `internal/platform/systemauth/native-hashes.json` | `tools build` | **是**，app 会拒绝与它不匹配的原生组件 |
| `resources/THIRD_PARTY_NOTICES.txt` | `tools build` | **是**，随包分发许可证 |
| `.mygo/` | `tools dev` | 否 |
| 保险库 / 审计 / 传输 / 套接字 | 运行时 | 否，默认位于仓库外的数据目录 |

`resources/<goos>-<goarch>/` 之所以必须在源码目录里，是 MyGo 把这个目录当作应用资源目录；它不含源码，每次构建先整目录删除再生成，所以旧文件不会混进包。源码资源（`icon.png`、`README.md`、`THIRD_PARTY_NOTICES.txt`）留在 `resources/` 顶层。

两个提交进仓库的生成文件只在内容变化时改写，用 `go run ./tools build -check` 确认它们是最新的（只校验、不写入）。

## 依赖与原生补丁升级

MyGo 版本只在 `go.mod` 声明，`tools build` 与 `tools dev` 都从那里读取。升级 MyGo 时必须重新核对 vendored 的 macOS 密码框补丁，不能直接更新哈希跳过：

先编辑 `go.mod` 中的依赖版本，再使用同一更新任务重建 vendor、重应用补丁并核对原哈希：

```sh
go run -mod=mod ./tools deps -update
go run ./tools check
```

补丁覆盖面、新增 AX 路径的核对方法与尚未实机验证的部分见 `patches/README.md`。第三方开发工具同样用 `go.mod` 的 `tool` 指令钉版本，不在脚本里写版本号。

## CI

三个独立工作流，各自一个职责，不要把事情塞进同一个名字下面：

| 工作流 | 触发 | 作用 | 是否阻断 PR |
|---|---|---|---|
| `checks.yml` → `Checks` | push main、PR、手动 | `go run ./tools check`（补丁校验 + gofmt + vet + 全量测试）及 `go run ./tools security -snapshot` | **是**，分支保护里设为 required |
| `cross-build.yml` → `Cross build` | push main、PR、手动 | 五个目标（darwin/arm64、darwin/amd64、linux/amd64、linux/arm64、windows/amd64）各 `go run ./tools compile -platform <目标>`，只编译 | **是**，另一个平台编译坏了也不该合并 |
| `publisher.yml` → `Publisher` | **仅手动** `workflow_dispatch` | 在同一提交上分别执行默认版和代理版的全量检查及目标平台可达性扫描，全部通过后打出发布物（默认 `-platform all`），通过 `tools archive` 收成 tar 包并上传 artifact | 否，不参与合并 |

建议的分支保护设置：`main` 要求 `checks` 与全部五个 `build <goos>/<goarch>` 通过。

CI 只做检查，从不发版：没有 tag 或 release 触发；`Publisher` 也只产出 artifact（保留 7 天），不建 Release、不推任何平台，真正的发布仍由人看过产物后手动完成。发版仍由所有者在自己的机器上手动完成。runner 与 action 版本写死（`macos-26`、`ubuntu-24.04`、`actions/*@v7`，均为 Node 24 运行时），避免 `-latest` 迁移或运行时弃用悄悄改变结果。

打包不进 `Checks` 的理由：`tools build` 需要 macOS 的 swiftc / codesign，且不同 Xcode 版本产出的签名二进制哈希可能不同，`build -check` 放进自动流程会变成假失败。

## 本地化

- 代码里的默认界面文案使用简体中文。界面词条由 `internal/ui/localize/zh-Hans.json` 和 `internal/ui/localize/en.json` 管理。使用 `tr(c, source)` 从当前界面语言取词。添加文案时同时更新两份目录，保持 ICU 与 Go 格式化参数一致。
- 连接名称、命令与输出、路径和服务返回的数据保留原值。语言切换需覆盖同一个窗口打开时的刷新和重启后的设置恢复。
- 用 `go run ./tools test -pkg ./internal/ui/localize` 验证词条。离屏语言快照使用 `TestInternationalizationSnapshotsWithoutWindows`，启用 `preview_qa`。MyGo 版本由 `go.mod` 固定。

## 发布前检查（手动，不由 CI 触发）

1. `go run ./tools check -nocache` 全绿，记录日志路径。
2. `go run ./tools build -check` 确认两个生成文件已提交。
3. `go run ./tools build -platform <目标>` 打包，确认包内原生组件哈希与清单一致、签名有效。
4. 在 `docs/VERIFICATION.md` 追加本轮记录：做了什么、证据在哪、哪些断言只是本地成立。
