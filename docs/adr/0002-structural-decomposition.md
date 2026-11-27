---
status: accepted
---

# 分阶段拆解桌面、守护进程与领域模型

代码审查发现 `internal/desktop` 的 `app` 结构体有 172 个字段，`internal/broker` 的 `Server` 有 35 个字段且 `run()` 长 500 余行，`cmd/ssh-client` 的 `run()` 长 380 行。三者都把多类职责放在同一个可变状态里，导致清理遗漏、竞态和修改牵连。本 ADR 约定拆解的目标形态、顺序和边界，使每一步都可以独立合并、独立回归，而不是一次性重写。

## 决策

1. **按职责分组，不按文件分组。** 每个子结构持有自己的互斥、生命周期和清理方法（`ResetOnLock()` / `Shutdown()`），外层只组合它们。拆分不得改变对外行为、协议消息或授权判断。
2. **每一步保持可回归。** 迁移一组字段或方法时，原有测试必须原样通过；若测试需要改动，只能改引用路径，不能放宽断言。
3. **先内部后外部。** 先把未导出字段收拢进子结构；只有在两个以上调用方需要时才导出接口。`Server.Vault` 与 `Server.Approvals` 的导出收紧放在最后一步，因为它们是测试和桌面端共用的入口。
4. **协议与存储解耦后置。** 公开 DTO 从 `internal/vault` 拆出、协议版本化、传输后台化会改变线协议或安全边界，必须在对应小步完成后单独立项，不与结构拆分混在同一次提交中。

## 阶段一（本轮）

| 包 | 动作 | 验收 |
| :--- | :--- | :--- |
| `cmd/ssh-client` | 将 `run()` 按子命令拆为独立 handler，入口只做参数分发与退出码 | 既有 CLI 测试与 `-race` 通过；命令行为与退出码不变 |
| `internal/broker` | 将监控相关字段（预算、采集器表、关闭状态、等待组）收拢为 `monitorHub`，其方法负责订阅、唤醒与清理 | `monitor_shared_test` 与 broker `-race` 通过；`Server` 字段减少 |
| `internal/desktop` | 抽取通用 `managedWindow`，统一工具、编辑器、设置三个附属窗口的打开、关闭、代次与焦点样板 | 桌面离屏测试与 `-race` 通过；不打开任何系统窗口 |

## 阶段二（已完成，除 `busy` 拆分）

- `internal/desktop`：将 `app` 字段归组为会话、连接编辑、文件、传输、审批、设置等子控制器，每个实现 `ResetOnLock()`；把全局 `busy` 拆成域级状态；用单一 `sessionEpoch` 替代 `generation` 与 `epoch` 双计数。
- `internal/desktop`：将 `deleteConnection` 残留的路由键缓存、未停隧道和 VNC 清理收进对应子控制器的 `Shutdown()`。
- `internal/desktop`：以 `protocol.ErrorCode` 与 sentinel error 替代硬编码中文错误匹配。
- `internal/broker`：将 `run()` 与 `controlMessage()` 拆为 `AuthGate`、`ExecutionEngine`、`WorkspaceStore`、`TelemetryHub` 四个协作者。
- `internal/broker`：收紧 `Server.Vault` / `Server.Approvals` 导出。

### 阶段二结果

- `app` 的 28 个状态字段归入 11 个嵌入的状态组，字段名保持不变；每组提供 `resetOnLock()`。`generation` 并入唯一的 `epoch`。`deleteConnection` 统一调用 `forgetConnection` 清理路由键缓存、隧道与 VNC。
- 中文错误文本匹配改为 `sshdata` 的哨兵错误与 `protocol.ErrorCode`；旧后台不带错误码时，客户端回退到文本匹配。
- broker 的 `run()` 拆入 `run.go`（`admitRun` 与 `execution`），`controlMessage()` 变为处理器表；`Server` 按 `store`、`auth`、`engine`、`telemetry` 四组持有状态。`Server.Vault`、`Server.Approvals` 由访问器 `OwnerVault()`、`ApprovalManager()` 取代，收紧的只是可变性。
- **未做：`busy` 拆分。** 它同时门控文件、传输、连接与设置的互斥，拆开会改变哪些操作可以同时进行，属于交互行为变更而不是结构整理。需要先按域列出现有互斥，再逐域改，建议单独立项。

## 领域模型与传输（T12，见 0003）

以下事项各自需要独立 ADR 或评审后再实施：

1. **DTO 拆包。** 将 `Profile`、`Route`、`Workspace` 等公开数据模型从 `internal/vault` 移到独立包，使 `internal/protocol`、前端和 `sshdata` 不再依赖加解密存储引擎。Vault 格式变更（HKDF 按用途拆分密钥、Header 记录 KDF 参数）是另一个版本迁移，必须带旧版读取回归。
2. **协议版本化。** 为 `protocol.Message` 增加版本头与按域嵌套结构。旧客户端的兼容窗口与拒绝策略在实施前确定。
3. **传输上移。** 评估将 `internal/transfer` 的断点续传队列上移到 `smallsshd`，使桌面退出不中断传输（对齐 0001 的“后台任务不依赖窗口”）。涉及授权复用与审计归属，需先给出威胁模型。
4. **代理内核复用。** `internal/netroute` 按代理节点缓存复用 `box.Box`，并评估把 `sing-box` 拆为可选组件以减少 `vendor/` 与 `-checklinkname=0` 的维护面。

## 后果

- 阶段一完成后，`app` 与 `Server` 的字段数量和 `run()` 长度有可度量的下降；每次拆分都有独立提交与日志证据。
- 拆分期间会短暂存在新旧两套访问路径；每个阶段结束时删除旧路径，不长期保留双实现。
- 协议与存储类改动延后，不在本 ADR 的阶段一中承诺完成时间。
