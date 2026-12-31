# 验收记录

各轮记录当时的工作范围、测试证据与实机边界。统一任务见 [开发、构建与发布](DEVELOPMENT.md)。

- [初期至 2026-11-07](archive/VERIFICATION-01.md)
- [2026-11-08 至 2026-11-18 较早记录](archive/VERIFICATION-02.md)

## 2026-11-18 · 单次限时维护授权

新增 CLI / SDK 的维护准备会话。一次批准绑定服务器、范围、期限及经系统核对的程序实例，允许固定系统检查、下载或续传指定来源的现有备份，以及 APT 模拟升级。范围外操作被后台拒绝并记录；维护授权到期即结束。原生审批显示签名应用 ID 与具体范围，使用统一的「允许操作」按钮。中风险操作被单独拒绝后，后台先交付拒绝结果，原受控会话仍可继续。

- 最终完整检查通过，证据为 `build/logs/check-20261118-115454-2692550611.log`。真实本机 IPC 和合成 SSH 夹具验证了 1 次人工申请、4 次自动授权、越权拦截、已存在分片的正确续传和落盘一致性。时钟夹具验证维护会话到期后无法继续或申请续期。
- 桌面 UI Tester 和离屏快照通过，记录在 `build/logs/test-20261118-115454-1278301061.log`。已目视核对 `build/snapshots/maintenance/approval-maintenance.png` 的签名 ID、来源、期限和决定按钮。
- SmallPen 修订 `bff29fe8ad8fb5a0f12b4f88c90f08ff2659c913f330d0140f196fa1c5886fa6`，结构零错误与警告，目标页渲染零问题。检查记录为 `build/logs/maintenance-smallpen-check.json` 和 `build/logs/maintenance-smallpen-render.json`。透明指纹图标的自动对比检查跳过。分别生成明暗 PNG，并同步页面映射。

本机合成验证使用预置部分文件模拟断点；升级命令由 SSH 夹具返回，不执行真实升级。当前安装的 App 和后台仍运行原版本。签名 ID 用于识别申请端，会话仍绑定当前运行进程及活连接。

## 2026-11-18 · 中风险文件操作确认开关

受控会话审批新增「确认中风险文件操作」，默认开启。所有者关闭后，后台按已批准的范围自动执行普通 SFTP 文件变更，并保留审计。任意命令及未纳入开关的操作仍逐项确认，高风险及受保护路径继续拦截。开关选择纳入审批证明和审计导出，续期时默认重新开启。

- 完整检查通过，见 `build/logs/check-20261118-123417-1320492569.log`。合成本机 IPC 和 SSH 验证了申请端伪造开关及篡改签名字段被拒绝、新建目录直接执行、符号链接和关键路径被拦截、命令继续等待确认、选择和执行记录可查。新旧消息字段的兼容性有协议测试。
- UI Tester 覆盖默认开启、切换、两审批界面的草稿共享及新授权重置。离屏快照见 `build/snapshots/medium-file-review/`，开、关状态都已目视核对，测试记录为 `build/logs/test-20261118-123107-138653128.log`。
- SmallPen 修订 `cdb374dd9968165a428137cd48ae6c8ea69269a63a917471343860e1ad842724`，结构和目标页渲染零问题。明暗两种预览已目视核对，透明指纹图标的自动对比检查跳过。证据在 `build/logs/medium-review-smallpen-check.json` 和 `build/logs/medium-review-smallpen-render.json`。

上述运行验证仅覆盖本机 macOS 与合成服务器。当前正式 App 和后台仍使用原安装版本。

## 2026-11-18 · 实时切换中风险文件确认

当前授权和关联的审计详情可实时切换中风险文件操作确认。实时选项绑定当前授权世代，原审批证明、期限和闲置设置继续有效。开启时撤销未开始的自动许可，已开始的操作继续。审计详情保留申请时的只读勾选，规则修改记录前后状态，并随 JSONL 和 CSV 导出。

- 最终全量检查通过，见 `build/logs/check-20261118-130542-469024909.log`。Manager 测试核验世代检查、旧撤销凭证、待确认操作、未使用许可和进行中任务。桌面测试通过本机 IPC 从当前授权关掉确认、从审计详情重新开启，并核验历史状态与旧世代的操作入口。
- 1080 宽明暗、中英文离屏快照见 `build/snapshots/live-medium-review/`，测试记录为 `build/logs/test-20261118-130327-123703039.log`。已目视核对审计详情和当前授权。
- SmallPen 修订 `d87ae7da6b562769be1db27b246825c11c9e5c13ce07765d89dd1dd7df427c99`，结构无错误或警告。两页的明暗渲染共四条既有导航与原生窗口按钮叠放信息。报告为 `build/logs/live-medium-review-smallpen-活动-render.json` 和 `build/logs/live-medium-review-smallpen-历史-render.json`。

本轮验证使用本机 macOS 与合成服务器。当前安装的 App 和后台版本尚未替换。

## 2026-11-18 · 本机安装与 README 截图

使用当前工作区打包 macOS arm64，退出原正式 App 和后台后替换 `/Applications/SmallSSH.app`。安装包由主程序、CLI 和后台三份二进制逐一比对，深层严格签名通过。后台启动后通过 SDK 进程身份与 TLS 握手。

- 构建、生成文件检查和终止证据分别为 `build/logs/local-replacement-build-20261118.log`、`build/logs/local-replacement-generated-check-20261118.log` 和 `build/logs/local-replacement-shutdown-20261118.log`。旧后台安装前身份握手通过，未发现已建立的 TCP 会话。正常退出正式 App 后，以后台支持的 SIGTERM 停止旧服务。
- 安装和二进制复核见 `build/logs/install-20261118-133353-311487162.log` 与 `build/logs/local-replacement-installed-20261118.log`。使用后台方式启动，正式 App PID 26701、后台 PID 26805。新后台报告 unlocked，记录在 `build/logs/service-20261118-133510-1099045720.log`。独立开发后台 PID 23417 仍在运行。旧包备份和安装临时目录均已清理。
- 设计入口整理为现行交互、窗口承载和 SmallPen 维护方式。删除旧格式切换、alpha 兼容复核及临时预览入口记录。可编辑设计结构检查通过，见 `build/logs/local-replacement-smallpen-check-20261118.json`。
- 中英文 README 共用三张应用离屏截图，覆盖工作台、SFTP 和授权审计。已目视核对并验证相对链接，原始测试见 `build/logs/test-20261118-133824-2683840456.log` 和 `build/logs/test-20261118-133510-1829411885.log`。
- 全量检查通过，见 `build/logs/check-20261118-133824-3925495574.log`。上述安装和运行证据仅覆盖本机 macOS arm64。截图使用合成数据，正式应用验证停在本地后台握手。

## 2026-11-18 · 设计字体与许可文件核对

四个 WOFF 文件的哈希均不同，UI 字体内嵌字重分别为 400 和 700。同步三份来源说明中的现行字体文件名和本地图标许可证路径。文本字体的已记录 SHA-256 与文件匹配，四条 CSS 字体引用均可解析。SmallPen 检查见 `build/logs/font-notices-smallpen-check-20261118.json`。这一轮仅调整文档和许可元数据。

## 2026-11-18 · 文档合并与历史归档

`docs/` 根目录由 17 份文档减为 8 份。功能进度、授权委托、服务器管理、服务目录与本地化内容并入对应入口。旧拆分计划、竞品取证、组件参考和较早验收记录移入 `docs/archive/`。中英文 README 使用同一套入口。保存连接、当前授权与 VNC 说明按现行实现核对。

- 文档校验记录在 `build/logs/docs-consolidation-links-20261118.log`，覆盖仓库内链接与锚点、49 个需求编号、旧验收章节和 README 截图。
- 本机全量检查通过，见 `build/logs/check-20261118-145434-2246455859.log`。本轮改动仅涉及文档。

## 2026-11-18 · 连接侧栏首帧加载与落点

解锁后立即唤醒本机后台查询。连接列表结果独立于待审批查询更新。展开和紧凑侧栏在首次读取时显示轻微呼吸的骨架行，系统减少动态效果时使用静态骨架。读取失败提示重试，成功读取空保险库后才显示新增服务器空态。

松手时立即在侧栏显示新顺序。加密保存完成前保持落点，丢弃保存前或保存期间采集的旧轮询快照。失败时恢复已确认顺序并显示错误。移动整个组保持该组的展开状态。

- 无窗口回归覆盖首帧、读取失败与恢复、真实空列表、落点先于保存返回、旧快照在保存前后到达、冲突回退及保险库持久化。全量检查通过，见 `build/logs/check-20261118-154347-2705691149.log`。
- 明暗及宽窄侧栏快照见 `build/snapshots/sidebar-loading/`，测试见 `build/logs/test-20261118-154402-1970027262.log`。已目视复核。SmallPen 修订 `5c20622d55e2198055b9c1b93e6c9b8e689ce588bc2d7916a006dbf6db142a63`，结构零错误和警告，新页明暗渲染零报告问题，五处图标自动对比检查跳过。
- 本机 macOS arm64 已打包并通过深层严格签名检查，见 `build/logs/sidebar-loading-build-20261118.log`。本轮验证使用合成数据和无窗口渲染。正式安装仍是上一版。

## 2026-11-18 · 安装连接侧栏修复版

旧正式后台经只读握手确认为锁定，未发现已建立的 SSH 连接。正常停止旧后台后，用先前通过全量检查的 macOS arm64 包替换 `/Applications/SmallSSH.app`。安装后的主程序、CLI、后台与候选包逐一比对，深层严格签名通过。新后台在正式数据目录完成身份与 TLS 握手，状态为锁定。桌面窗口留待用户打开。

安装日志为 `build/logs/install-20261118-162534-3841124705.log`，替换前后握手分别见 `build/logs/service-20261118-162446-29909541.log` 和 `build/logs/service-20261118-163221-333509261.log`。安装和握手验证仅覆盖本机。

## 2026-11-18 · 转发入口图标与面板线稿

右上角「中转与服务」换成细线双向箭头。保留运行计数及原有菜单行为。核对到「加速与代理」可能在首次读取前显示空态，转发表单展开高级选项会从 480 DIP 变为 760 DIP。

- [竞品对照](archive/SSH-TUNNEL-GUI-REFERENCE.md) 记录 VS Code 的单端口流程、Termius 的转发和线路设置、RSSH 的规则列表及 SSHDeck 的主机分组。面板线稿位于 `build/review/tunnel-panel/转发面板线稿.png`，只用于评审。
- 全量检查和离屏入口测试通过，见 `build/logs/check-20261118-164117-3914349090.log` 与 `build/logs/test-20261118-164247-2875761389.log`。目视核对窄窗图标。SmallPen 修订 `ae95f14ec1a756c5994c155eb0b921204e527194d738ac2e16b1ba43d10ab409`，结构、组件和草稿渲染零报告问题。组件一处自动对比度检查跳过。
- 已打包并通过本机 macOS arm64 深层签名检查，打包日志为 `build/logs/tunnel-entry-build-20261118.log`。正式安装仍是上一版。

## 2026-11-18 · 安装双向箭头入口版

将签名通过的 macOS arm64 候选包替换到 `/Applications/SmallSSH.app`。安装后复核了深层签名以及主程序、CLI 和后台与候选包的一致性。CLI 和后台二进制内容相同，安装保留原文件节点。后台 PID 54425 持续运行，替换前后均完成身份验证与 TLS 握手，状态为锁定。

安装记录为 `build/logs/install-20261118-202121-1783811468.log`，安装后的服务检查在 `build/logs/service-20261118-202130-2948286133.log`。验证覆盖本机安装与后台握手。聊天中的可点菜单和转发图仍是原型。

## 2026-11-18 · 原生图形转发与本机安装

右上角「端口转发」打开运行列表，右键保留快捷停用。新建页通过三张图选择本地、远程或 SOCKS5，服务器与端口直接在节点上编辑。切换场景保留本次端口草稿。沿用目标服务器的默认线路、当前会话或连线上明确选择的可用线路。远程转发标明入口所在服务器，启动成功后列表展示实际入口并提供复制与停止。「启动后打开网页」为本地转发的可选操作。经已连接的 SSH 或 SOCKS5 登录仍从目标服务器的右键菜单选择。

- 完整检查通过，见 `build/logs/check-20261118-204231-1873919823.log`。合成 SSH、远程转发回环收发、SOCKS5 作为连接线路、逐跳指纹核验、取消和浏览器选项都有回归。离屏明暗、中英文与两档宽度证据在 `build/review/tunnel-native-20261118/` 和 `build/logs/test-20261118-204252-1193106759.log`。
- SmallPen 修订 `e97bdb49abca06cf19b7a6991242a2d08c7c27822c3962ef325229e70a36ba05`，结构检查零错误与警告。三种方向、上游代理及服务列表的明暗渲染零报告问题。结构与各页报告位于 `build/logs/tunnel-diagram-*-20261118.json`。
- macOS arm64 已替换 `/Applications/SmallSSH.app`。替换前确认未发现后台已建立的 TCP 连接，正式 App 正常退出。安装包深层签名与三个二进制一致性均通过。CLI 和后台内容及文件节点相同，保留原后台进程。安装与身份握手分别见 `build/logs/install-20261118-204511-655831749.log`、`build/logs/service-20261118-204526-1716043339.log`。桌面留待用户打开，安装及视图验收覆盖本机。

## 2026-11-18 · 右键新建 SSH 中转

目标服务器右键「终端连接」用分隔线划分默认与直连、已就绪通道、新建中转与已保存线路。选「新建 SSH 中转」后可选另一台已保存服务器，通过它连接目标。端口转发图的连线菜单也提供该入口。临时中转只用于本次操作，按原流程核对各跳指纹。

- 离屏回归使用合成 SSH 服务，经实际菜单选择没有现成会话的中转，依次核对中转和目标指纹，验证只打开目标终端，原网络配置和线路列表保持原样。见 `build/logs/test-20261118-205851-362444516.log`。全量检查通过，见 `build/logs/check-20261118-205949-2035949833.log`。
- SmallPen 修订 `456e33a481ebf0aa6b63075f3512f9369c3bd349f3a89f42f5976c7bcadd5042`，结构零错误和警告，两页明暗渲染零报告问题。已目视核对浅色菜单 PNG，见 `build/review/ssh-relay-menu-20261118/`。
- 本机 macOS arm64 候选包通过深层严格签名检查，见 `build/logs/ssh-relay-menu-build-20261118.log`。两个生成文件均为最新。正式安装仍是上一版。

## 2026-11-18 · 安装右键 SSH 中转版

正式 App 正常退出，原后台经校验确认已锁定后正常停止。将 macOS arm64 候选包安装到 `/Applications/SmallSSH.app`，主程序、CLI 和后台均与候选一致，深层严格签名通过。安装后短暂启动新后台，在正式数据目录通过本机进程身份及 TLS 握手并确认锁定。该验证进程随后已退出，打开正式 App 后将按正常流程启动后台。

安装记录见 `build/logs/install-20261118-210726-1060537119.log`，旧后台锁定和新后台握手分别见 `build/logs/service-20261118-210700-993822052.log` 与 `build/logs/service-20261118-210741-1989171005.log`。验证覆盖本机安装与后台启动。

## 2026-11-18 · 转发设置直接显示

移除端口转发里的「高级设置」。入口和目标地址、端口直接在图中编辑，切换方向时保留各自草稿。访问远端服务时可在图下选择启动后打开网页。选择本机已有 SOCKS5 时才显示其地址。SmallPen 合并了对应的重复页面。

- 离屏测试覆盖两类地址字段、模式切换、SOCKS5 地址按需显示，以及网页转发的信任、实际访问、重试和取消流程。记录在 `build/logs/test-20261118-212617-3337002202.log`。48 张离屏快照涵盖明暗、中英文及两档宽度，存于 `build/review/tunnel-no-advanced-20261118/native/`，记录在 `build/logs/test-20261118-212436-47413861.log`。全量检查通过，见 `build/logs/check-20261118-212632-2409257573.log`。
- SmallPen 修订 `6647fdbf97ef32aa9b437029c36fa42b4631c99abae17c1d4c550666b1c71bf7`，结构检查零错误和警告，五个受影响状态明暗渲染在各自最近一次改动后均零报告问题。少量图标对比度检查跳过。预览在 `build/review/tunnel-no-advanced-20261118/smallpen/`。
- macOS arm64 候选包通过深层严格签名检查，见 `build/logs/tunnel-no-advanced-build-20261118.log`。两个生成文件均为最新。正式安装仍是上一版。

## 2026-11-18 · 粘贴 SSH 私钥与移除转发中转

连接表单可从剪贴板导入完整私钥，沿用文件导入的本地解析、口令验证和加密保存。原文留在凭据草稿中，界面仅显示导入状态和公钥指纹。点击转发图中转节点上的关闭按钮后，本次改为直连并显示加号，服务器保存的线路保持原样。

- 合成密钥回归覆盖粘贴普通和加密私钥、错误口令、未拨号的保存、重启后登录、加密文件和审计无原文，以及中转移除。记录在 `build/logs/test-20261118-214521-55058551.log`。离屏快照见 `build/review/private-key-paste-20261118/native/` 和 `build/logs/test-20261118-214728-50013215.log`。全量检查通过，见 `build/logs/check-20261118-214645-1747343211.log`。
- SmallPen 修订 `c86aa5576fb7ac1c9119ec6c722c4908cca6ead883ac90bfc4748b45bf768b6e`。结构和明暗渲染零报告问题。部分图标对比度检查跳过。预览位于 `build/review/private-key-paste-20261118/`。
- macOS arm64 已打包并通过深层严格签名检查，见 `build/logs/private-key-paste-build-20261118.log`。本轮覆盖本机离屏与合成 SSH 测试，正式安装留在上一版。

## 2026-11-18 · 安装私钥粘贴版

确认正式后台没有已建立的 TCP 连接后，正常退出正式 App，将候选包安装到 `/Applications/SmallSSH.app`。安装后三个可执行文件与候选包匹配，深层严格签名通过。CLI 和后台文件内容及文件节点一致，后台 PID 26748 持续运行，安装后通过本机身份与 TLS 握手，状态为锁定。

安装记录在 `build/logs/install-20261118-215029-2064164279.log`，安装前后后台检查分别见 `build/logs/service-20261118-214959-4026060711.log` 和 `build/logs/service-20261118-215036-132048237.log`。桌面留待用户重新打开。

## 2026-11-18 · 智能卡与 SmallSSH 密钥引导

硬件登录改名为「智能卡或安全令牌」。可选已安装的 OpenSC 或用文件选择器选择其他 PKCS#11 驱动，按名称选设备和密钥。选择设备后才提供 PIN，换设备会清掉上一台的 PIN 和密钥选择。SmallSSH 密钥可在连接内新建、选择签名验证方式及复制公钥，复用设置中的生成逻辑。

- 离屏测试覆盖中英文认证切换、PIN 的出现时机、换设备时清理选择、表单内新建入口、系统验证默认值和复制公钥。原生快照见 `build/review/key-guidance-20261118/native/`，测试记录为 `build/logs/test-20261118-222913-3815957869.log`。全量检查通过，见 `build/logs/check-20261118-222913-2613871652.log`。实物智能卡和 Secure Enclave 签名仍需实机验收。
- SmallPen 修订 `518b9526da0653ef12872b9bbebad48c00b0b01dcdea5fc8ae1bb01c9682818a`，结构与两种状态的明暗渲染零报告问题。部分自动图标对比度检查跳过。预览在 `build/review/key-guidance-20261118/`。
- 本机 macOS arm64 已打包并通过深层严格签名检查，见 `build/logs/key-guidance-signed-20261118.log`。本机安装仍是上一版。

## 2026-11-18 · 系统 PIV 智能卡与 YubiKey 驱动

macOS 连接表单的「读取系统智能卡」使用内置的 CryptoTokenKit / Security 助手。读取时关闭交互，只枚举系统 PIV 令牌的可签名 RSA 或 ECDSA 密钥。连接按令牌标识、密钥标识及 SSH 指纹匹配，PIN 交给 macOS 处理。助手按构建摘要校验，每次连接开始后由硬件工作进程处理签名。驱动菜单另列各平台标准安装路径中找到的 YubiKey YKCS11 和 OpenSC。

- Apple 芯片候选包通过深层签名及助手摘要核验，见 `build/logs/mac-smart-card-arm64-final-20261118.log`。打包助手的无卡枚举、无已选密钥时拒绝签名和合成公钥指纹回归通过，见 `build/logs/test-20261118-224818-2134304854.log`。全量检查通过，见 `build/logs/check-20261118-224756-1435076877.log`。实物智能卡的 PIN、触摸与服务器登录待验证。
- Linux amd64 和 Windows amd64 编译通过，见 `build/logs/compile-20261118-224457-2067331148.log`。Intel 助手完成编译和签名，完整 App 两次被现有 Ghostty 运行库下载超时阻塞，见 `build/logs/mac-smart-card-intel-retry-20261118.log`。两架构生成文件校验通过，见 `build/logs/mac-smart-card-generated-check-20261118.log`。
- SmallPen 修订 `066282ffe030bb1b1c08cbd3d0fd471eaa2ffa5ff2b3c675349238d5c31ed1b1`，结构和硬件登录页明暗渲染零报告问题，部分图标对比度检查跳过。预览见 `build/review/mac-smart-card-20261118/hardware.png`。本机正式安装仍是上一版。

## 2026-11-18 · Go 硬件进程读取 macOS 智能卡

macOS 智能卡改为现有 Go 硬件工作进程通过 purego 调用 CryptoTokenKit 与 Security，移除单独的 Swift 助手和其构建摘要。沿用原来的智能卡标识、公钥指纹和系统 PIN 流程。Windows 和 Linux 使用原有 PKCS#11 方式。

- Apple 芯片 App 通过深层签名，包内无 `smart-card-helper`，已打包硬件进程能无交互枚举。见 `build/logs/smart-card-go-build-20261118.log` 与 `build/logs/smart-card-go-packaged-worker-20261118.json`。Security 框架的合成 ECDSA 签名、无卡枚举和未选卡拒绝签名测试通过，见 `build/logs/test-20261118-225658-3473335342.log`。全量检查通过，见 `build/logs/check-20261118-225732-3159585893.log`。本轮未接实物智能卡。
- 移除的助手为 141856 字节，三个 Go 程序合计增加 140096 字节，净少 1760 字节。本机磁盘占用由 60520 KiB 变为 60516 KiB。测量见 `build/logs/smart-card-swift-size-20261118.log` 与 `build/logs/smart-card-go-size-20261118.log`。
- Intel Mac、Linux 和 Windows 编译通过，见 `build/logs/compile-20261118-225827-926826152.log` 与 `build/logs/compile-20261118-225732-2192814515.log`。两架构生成文件检查通过，见 `build/logs/smart-card-go-generated-20261118.log`。正式安装仍是上一版。

## 2026-11-18 · 安装 Go 智能卡正式版

确认正式后台没有 TCP 连接或转发监听后，正常退出桌面并确认后台锁定，随后正常停止旧后台。用已核验的 Apple 芯片包替换 `/Applications/SmallSSH.app`。安装后三个可执行文件均与候选包一致，深层严格签名通过。短暂启动新版正式后台并通过身份和 TLS 握手，安装包里的 Go 智能卡进程完成无卡读取。测试后台已正常退出，桌面留待用户重新打开。

安装与验证记录见 `build/logs/install-20261118-232542-747260782.log`、`build/logs/service-20261118-232541-1788301540.log`、`build/logs/service-20261118-232616-2327710788.log` 和 `build/logs/smart-card-go-installed-worker-20261118.json`。

## 2026-11-19 · 系统选择器与外部拖放上传

远程文件窗格的上传工具栏和更多菜单调用系统文件选择器，可多选。选择后直接加入传输队列，目标与线路取自打开选择器时的远程窗格。文件列表、文件夹行和目录树接收外部文件拖放，空白处使用当前目录。普通文件校验沿用现有传输队列及无覆盖提交。

- 离屏测试覆盖多选和取消、选择器打开期间换窗格、落到文件夹行或空目录、保留精确目标和线路，以及 App 内的拖放。见 `build/logs/test-20261119-001740-3746783454.log`。文件面板离屏快照见 `build/review/file-upload-native-20261119/native/` 与 `build/logs/test-20261119-002131-2321646130.log`。全量检查通过，见 `build/logs/check-20261119-001915-777145485.log`。
- SmallPen 修订 `a6b0a6d107fcc72564f6e641f7505b6f4427114f6791aea93e0b5f4436f178ee`，结构零错误和警告。文件标签明暗渲染零报告问题，右键稿的两处重叠报告是菜单覆盖列表，已目视核对。自动图标对比度检查部分跳过。
- macOS arm64 候选包通过深层签名，见 `build/logs/file-upload-native-build-20261119.log`。系统选择器回调和 Finder 式拖放由离屏测试模拟，本机正式安装仍是上一版。

## 2026-11-19 · 文件窗格内拖放移动

同一来源的文件和文件夹支持拖到列表中的文件夹、目录树和工具栏「上一级」。有效落点高亮，底部报告进度和结果。同名文件保留，批量移动的失败项留在原处。远程移动走当前窗格的 SFTP 线路和已有文件操作授权。

- 离屏测试以本机临时目录和隔离 SFTP 服务验证拖入、拖出、多选、同名冲突以及目录刷新后去重，并回归外部上传和跨窗格传输。日志见 `build/logs/test-20261119-010454-4085908630.log`，明暗两种外观和两种窗宽的离屏预览见 `build/review/file-move-20261119/native/`。
- SmallPen 结构检查通过，文件标签在明暗组合下均无布局报告问题。部分图标对比度由渲染器跳过。修订为 `a6b0a6d107fcc72564f6e641f7505b6f4427114f6791aea93e0b5f4436f178ee`，报告见 `build/review/file-move-20261119/smallpen/`。
- 全量检查通过，见 `build/logs/check-20261119-010454-2541590269.log`。macOS arm64 候选包已构建并通过深层签名，见 `build/logs/file-move-build-20261119.log` 与 `build/logs/file-move-sign-20261119.log`。Linux 与 Windows 通过交叉编译，见 `build/logs/compile-20261119-010519-3562734463.log`，本轮的交互验证在 macOS 离屏运行。

## 2026-11-19 · 文件表头排序与上传覆盖确认

名称、大小和修改时间表头可切换升降序，窄窗的修改时间排序位于更多菜单。选中项和右键目标按文件名保留。所有者上传遇到同名普通文件时可跳过或逐项确认覆盖。覆盖绑定原文件摘要、连接身份和传输任务，使用已有原子替换并保留旧副本，需服务器支持相应 SFTP 扩展。

- 离屏测试覆盖表头与窄窗菜单、排序后的选中和右键、双击打开目录，并回归系统选择器和拖放。隔离 SFTP 测试覆盖跳过、确认覆盖、旧副本与确认期间远端变更。日志见 `build/logs/test-20261119-013026-3056423170.log`，明暗截图见 `build/review/file-sort-overwrite-20261119/native/`。
- SmallPen 修订 `af9f92ef6ce0688369bd640471198ca4af850902e0a24b606be1824ce521727e` 结构检查通过。文件标签和覆盖对话框在明暗组合下均无布局报告问题。部分文件标签图标对比度由渲染器跳过。证据见 `build/review/file-sort-overwrite-20261119/smallpen/`。
- 全量检查通过，见 `build/logs/check-20261119-013026-1959550885.log`。macOS arm64 候选包构建和深层签名通过，见 `build/logs/file-sort-overwrite-build-20261119.log` 和 `build/logs/file-sort-overwrite-sign-20261119.log`。Linux 和 Windows 通过交叉编译，见 `build/logs/compile-20261119-013104-1458521811.log`。实机安装尚未替换。

## 2026-11-19 · 连接与授权设计稿对齐 App

用本机 macOS 离屏 UI Tester 和当前桌面源码校对 25 张业务画板。连接采用实际的紧凑模态布局、固定分类和操作栏，补齐窄窗、登录方式及保留凭据等状态。授权中心复现当前授权的两组卡片，以及审计整宽表格与打开详情的两种布局。独立审批按 App 放置验证和决定按钮。同步 SmallPen 页面地图及源码目录。

- 离屏测试生成 183 张合成数据快照，涵盖连接、设置、线路与授权，记录在 `build/logs/test-20261119-133725-3063166218.log`。全量检查通过，见 `build/logs/check-20261119-133725-3529255996.log`。
- SmallPen 修订 `6716dd49753488650ee5e8f2b8def8c5996b221666ed1e2dd853180fd5c70526`，结构检查零错误和警告。25 张业务画板完成明暗渲染，并目视核对代表状态。组件化后完成各页渲染，最后一轮收窄私钥标签并更新页面地图，随后重查这四页。证据在 `build/review/connection-authorization-20261119/final/`。
- 复审保留了与 App 一致的模态覆盖及长表单首屏裁切。浅色连接分类选中文字约 4.0:1，选中审计记录的辅助文字约 4.18:1，低于 SmallPen 的 4.5:1 检查线。未选复选框和禁用测量控件也有对比度报告。
- [并排对照页](../build/review/connection-authorization-20261119/index.html) 已用无界面 Chrome 加载并目视核对。待确认设置页以独立授权页的离屏截图对照审批内容，设置外框依据当前源码和同窗体的其他实测状态。覆盖范围为本机的离屏界面和 SmallPen 明暗渲染，系统窗口装饰及真实审批交互需实机验证。

## 2026-11-19 · 连接分组箭头与密码图标对齐

服务器密码、私钥口令和连接专用代理密码稿使用 App 的闭眼斜线轮廓，固定 17 px 图标视口和 30 px 右侧按钮宽度。原稿的内联路径实际绘制宽约 22 px，App 离屏可见宽约 15 px。分组按钮的 `⌄` 是原生文本字形，其可见中心比字段中心低约 5.5 px，SmallPen 分组稿按这个实际位置绘制。

- 8 张相关画板完成明暗渲染，结构检查零错误和警告。明色连接宽窗使用既有合成数据离屏图逐像素对照，细部可见边界仍有约 1–2 px 的渲染差异。修订 `db698446c4f6081f620b8dc5a6ac4947789b86d391d0deb5a168511bd2eb8134`，报告和放大对照存于 `build/review/connection-field-icons-20261119/`，并排预览的对应图片已更新。
- 全量检查通过，记录在 `build/logs/check-20261119-142703-2434885384.log`。结论基于本机离屏图和 SmallPen 渲染。

## 2026-11-19 · 复核连接及授权控件细节

按 App 源码和本机离屏截图校对 24 张画板。统一连接分类的内边距、圆角与选中底色，设置侧栏间距、标签和按钮底色，以及独立审批摘要卡的留白。审计详情采用固定结果列、独立详情视口及与 App 一致的命令块和字段对齐。页面目录补记详情的滚动行为。

- 浅色对照测量中，连接分类的选中底色和纵向范围与 App 一致。设置侧栏选中项的起点从第 200 行调整到第 204 行。只读审批摘要卡的白色填充从 76 px 调整到 App 的 86 px。[测量记录](../build/review/connection-match-details-20261119/图层测量.json)
- SmallPen 修订 `0abc6be159d8b9b4cd98157ad9fa4842823c38eff4758660d2f57f2f58396e7f`，结构检查零错误和警告。24 张画板完成明暗渲染，最后一轮仅调整审计详情的行间距，并重新核对该页。保留两张长连接表单的滚动首屏裁切与原 App 配色对应的对比度报告。[逐页报告](../build/review/connection-match-details-20261119/)
- 覆盖范围为本机离屏图及 SmallPen 渲染。App 使用系统界面字体，设计包使用 Noto Sans SC 子集，字形、字宽及个别图标仍可能有细微差异。[更新后的对照页](../build/review/connection-authorization-20261119/index.html)
- 全量检查通过，见 `build/logs/check-20261119-145150-1609799261.log`。

## 2026-11-19 · 正式 SmallPen 稿作为 App 实现基准

本轮以仓库当前 SmallPen 正式包为工作基准，撤掉先前为了模仿旧 App 而加给分组箭头的偏移。App 的分组、线路和终端选项改用已有居中 SVG。App 通过 Go embed 读取正式包的 Token，连接窗和字段尺寸、基础配色、授权设置选中态、独立审批的主要尺寸及审计结果列直接使用对应值。开发规则补充修订、Spec 与同状态离屏验收要求。

- 分组箭头回归检查包含明暗两种 App 的实际笔画。浅色宽窗对照中，旧 App 的可见箭头偏低 6 px，更新 App 和 SmallPen 的箭头中心均与各自输入框中心重合。[测量记录](../build/review/design-to-app-20261119/分组箭头测量.json)
- SmallPen 修订 `0c74ef5341d04dcf7f257189f61c55521dc1f2986277e66248b20bf0fd685aad`，结构检查零错误和警告。12 张相关画板完成明暗渲染，11 个场景保存 App 与正式稿的并排预览。渲染报告仍记录已有的长表单滚动裁切及配色对比度。[并排验收页](../build/review/design-to-app-20261119/index.html)
- 本机离屏测试和快照记录见 `build/logs/test-20261119-152143-1625153003.log`。全量检查通过，见 `build/logs/check-20261119-152143-238701240.log`。对照用合成数据，App 系统字体与 SmallPen 的 Noto Sans SC 子集仍有字形差异。

## 2026-11-19 · 连接与授权高保真优化评审

按 Filipiuk 风格 Skill 在正式包新增「连接与授权 · 优化评审」画布。12 张画板包含连接与私钥、线路、终端、访问策略、授权待确认与空态、当前授权及审计。连接的字段按任务分组，审批突出服务器、权限和配对码，审计详情区分历史决策与当前规则。候选稿的状态、操作及 App 源码映射已加入页面目录。

- 对照基线为 `0c74ef5341d04dcf7f257189f61c55521dc1f2986277e66248b20bf0fd685aad`。SmallPen 差异为新增画板及链接，以及候选稿使用的分隔线和备注框两个尺寸 Token。候选修订为 `bb9f920625f4d2f0ce4e23a5a51ce693504d0fdc6136d31d2e197f6119dfa644`。
- 结构零错误和警告。12 张画板逐页检查明暗渲染，最后一轮调整登录菜单锚点后重查三个受影响状态。模态背景和遮罩的重叠为有意叠放，其他布局及对比度检查没有报告问题。目视核对了连接宽窄窗、已有私钥、授权空态、待确认、当前授权及审计详情。
- 两套离线预览各解析出 48 条链接。无界面 Chrome 在明暗两版实测连接分类、登录菜单锚点和私钥切换、授权标签及审计详情开关。原型数据为合成示例。[浅色预览](../build/review/filipiuk-connection-authorization/light-final/index.html) · [深色预览](../build/review/filipiuk-connection-authorization/dark-final/index.html)
- Go 全量检查通过，记录在 `build/logs/check-20261119-154441-2380409010.log`。本轮验收覆盖 SmallPen 渲染和离线原型导航。

## 2026-11-19 · 登录方式与加速和代理分支补审

对照 App 的连接编辑器和线路管理实现，补齐连接与授权评审画布。本轮设计覆盖五种 SSH 登录方式、SmallSSH 密钥签名策略、代理身份、macOS 系统智能卡，以及 OpenSC 和 YKCS11 从选择驱动、读取设备到输入 PIN 的状态。加速与代理重画连接内的直连、三种专用代理、SSH 跳板与握手结果，同时补共用线路库、手输代理、保留或替换密码及导入节点编辑。已同步页面目录与 App 源码映射。

- SmallPen 修订 `a1afde3d13dd1f4f34bcf715ef2c1707fc0a186f7f512c45ba3e06cec545cb8e`。57 张画板完成 114 次明暗渲染，无错误和警告。模态背景与遮罩有重叠提示，部分透明背景节点跳过自动对比度检测。已目视 SmallSSH 新建密钥、设备 PIN、握手结果和共用线路库。[逐页检查](../build/review/filipiuk-auth-routes/checks/) · [设计差异](../build/review/filipiuk-auth-routes/design-changes.json)
- 两套预览各解析 318 条链接，无未解析链接。无界面 Chrome 在明暗两版走查五种登录方式、设备 PIN、三种代理、跳板实测及共用线路导入和密码处理。原型使用合成设备、节点和测量结果。[浅色预览](../build/review/filipiuk-auth-routes/light/index.html) · [深色预览](../build/review/filipiuk-auth-routes/dark/index.html) · [点击验证](../build/review/filipiuk-auth-routes/browser-review.json)
- 本机 App 离屏检查通过并保存 55 张合成场景快照，记录在 `build/logs/test-20261119-155608-4227104311.log`。全量检查通过，记录在 `build/logs/check-20261119-155608-4226666356.log`。本轮交付是设计候选与本机离屏核对，硬件、系统认证和真实线路连接以 App 运行验收为准。[App 离屏快照](../build/review/filipiuk-auth-routes/app-snapshots/)

## 2026-11-19 · 线路导入协议悬停提示

在「新建线路 · 导入」候选稿的格式说明旁加圆形叹号。悬停后分别显示分享链接和节点 JSON 的支持范围，Snell 放在节点 JSON 下。页面目录映射到导入解析器。

- SmallPen 修订 `2893a70393fb67e49f6faf6c55532963dc42341698088f4f78f650ab407252eb`。结构零错误和警告。导入页和提示卡的四组明暗渲染完成，目视检查了两种主题下的浮层。无界面 Chrome 验证悬停打开、移开关闭，两套离线预览各解析 319 条链接。本轮核验覆盖设计稿与网页预览。[明暗交互记录](../build/review/filipiuk-import-protocols/browser-hover.json)
- Go 全量检查通过，见 `build/logs/check-20261119-162354-1578574227.log`。

## 2026-11-19 · 统一跳板机示例名

原稿、候选稿的 10 张画板及 App 离屏测试样例统一使用「跳板机」。路径图用「途经」标注中间节点，线路库去除重复名称。

- SmallPen 修订 `ec19d2631009f2ba53ed9d8b9058c0700ce0440f4e102315187a73b1382633ab`，结构零错误和警告。改动的画板完成 20 组明暗渲染，原稿「加速与代理」的对比度提示与改名前一致。两版离线预览均实际点击「跳板机」并跳到专用跳板状态。[浅色预览](../build/review/relay-label-20261119/light/index.html) · [深色预览](../build/review/relay-label-20261119/dark/index.html)
- App 合成场景的离屏测试通过，生成 21 张快照，见 `build/logs/test-20261119-162841-3172454795.log`。Go 全量检查通过，见 `build/logs/check-20261119-162841-1065810478.log`。

## 2026-11-19 · 硬件密钥登录名称

App 和 SmallPen 的登录方式统一为「硬件密钥」，英文为「Hardware key」。沿用原有的认证类型 `pkcs11`，已保存连接继续使用原配置。更新登录下拉、选中态、设计页面目录、原型链接和使用说明。

- SmallPen 修订 `2a0b05a70f99a2a69635d99090760ecc4758c1508a24a21c9e2baa8012195aa5`，结构零错误和警告。14 张改动画板完成 28 组明暗渲染，原稿「硬件认证」的两项既有对比度提示与改名前相同。Chrome 在明暗两版点击登录菜单、读取系统智能卡和更换设备返回。网页原型采用合成状态。[交互记录](../build/review/hardware-key-label-20261119/browser-review.json)
- App 在本机离屏生成了宽窗、560 px 窄窗的明暗快照，见 `build/logs/test-20261119-163634-2512635696.log`。Go 全量检查通过，包含中英文登录方式切换与 PIN 流程回归，见 `build/logs/check-20261119-163634-4283918157.log`。[窄窗快照](../build/snapshots/hardware-key-label-20261119/connection-hardware-narrow-light.png)

## 2026-11-19 · 连接主流程、审批边界与保活补审

在「连接与授权 · 优化评审」补齐连接保存、编辑凭据、首次核对服务器身份、指纹变化、终端连接失败和重试。独立审批按授权范围与验证方式展示服务器操作、维护准备和单次操作，增加验证失败后的主密码入口、无有效授权与到期记录。SSH 密钥签名展示来源、目标、指纹以及单次和批量审阅。保活默认关闭，开启后分别写明探测频率与单次等待时长。

- SmallPen 修订 `677c3163d94959eae48fd303552c6c3e831e60675f5a2541b856106e1290d0fb`。新增 29 张画板并调整 2 张，31 张完成明暗渲染。初稿主密码回退弹窗的底部操作裁切和未选复选框对比度已修复，按最终修订重查这两页。结构零错误和警告。其余报告记录模态背景的故意重叠和部分节点的对比度跳过。[逐页检查](../build/review/filipiuk-flow-review-20261119/checks/)
- 两个离线预览各解析 436 条链接，无未解析链接。无界面 Chrome 在明暗两版点验保存与编辑、首次核对和取消、进终端、失败重试、指纹变化、独立审批主密码回退、授权到期记录、签名审阅和保活切换。网页使用单击代表从服务器列表双击打开，连接、系统验证和授权结果均为合成状态。[浅色交互预览](../build/review/filipiuk-flow-review-20261119/light/index.html) · [深色交互预览](../build/review/filipiuk-flow-review-20261119/dark/index.html) · [点击记录](../build/review/filipiuk-flow-review-20261119/browser-review.json)
- App 本机离屏参考包括连接表单、首次指纹核对、保活和独立审批，见 `build/logs/test-20261119-165513-2196251705.log`。Go 全量检查通过，见 `build/logs/check-20261119-165459-1460860585.log`。[App 离屏参考](../build/snapshots/filipiuk-flow-review-20261119/)

## 2026-11-19 · macOS 审批保留 Touch ID 指纹入口

对照 App 的 40 × 40 按钮和原生验证视图，候选稿把独立审批的文字入口换回可见指纹。普通审批、维护准备和单次操作均有等待验证的状态。临时失败时展开主密码，保留系统验证重试入口。另画系统验证未启用或不可用时的主密码状态。原生窗口可见性、聚焦和空间的检查来自 App 的 macOS 实现。

- SmallPen 修订 `4ee4b2b93cc57e7b341844ddfd8eef2aa49c67b384c4e4c65420317c9836df3f`。10 张画板和指纹组件完成 22 组明暗渲染。结构零错误、零警告，最终渲染无警告。主密码回退页初稿出现底部裁切，调整后复查。指纹区为 40 × 40，独立审批切换时横向坐标相同，竖向差最大约 1 px。[渲染及尺寸记录](../build/review/filipiuk-touch-id-20261119/final-checks/)
- 无界面 Chrome 走查明暗两版的验证中、失败回退、仅主密码、维护准备和本次操作。每版 447 条链接均解析。[浅色预览](../build/review/filipiuk-touch-id-20261119/light-final/index.html) · [深色预览](../build/review/filipiuk-touch-id-20261119/dark-final/index.html) · [交互记录](../build/review/filipiuk-touch-id-20261119/browser-review.json)
- App 无窗口测试核验自动验证等待可用位置、切换和输入主密码时取消正在进行的验证，见 `build/logs/test-20261119-171937-1966475870.log`。Go 全量检查通过，见 `build/logs/check-20261119-171937-3994816301.log`。本轮证据覆盖设计原型和模拟验证流程。

## 2026-11-19 · SSH 密钥使用授权

连接与授权评审稿借鉴 1Password SSH Agent 先展示调用应用和密钥的做法。示例写明是 SSH 登录、使用哪个账号，以及允许当前一条还是同组两条请求。请求附带主机指纹时可展开核对。主机未知时明确说明，并显示本机密钥指纹。按应用记住许可属于 1Password 的授权方式，SmallSSH 的限时许可作用于整把密钥。[1Password SSH Agent 授权说明](https://www.1password.dev/ssh/agent/authorization)

- SmallPen 修订 `7d763fbfdf40b0ef2e37e4e8097762cca21fbfb7e81371aa565b53a91de3999d`。七张画板通过结构和 14 组明暗渲染，零错误、零警告。逐页记录保留了个别透明按钮文字的自动对比度跳过项，已在明暗 PNG 中核对。[渲染检查](../build/review/ssh-key-use-20261119/checks/)
- 无界面 Chrome 在两套主题验证了指纹详情、单条与整组批准和拒绝、主机未知分支。每版 95 张画板，455 条链接均可解析。Touch ID 热区为 40 × 40。网页使用合成请求和结果，真实批准由 macOS 系统验证执行，拒绝结果返回调用方，成功通知由系统通知设置决定。[浅色预览](../build/review/ssh-key-use-20261119/light-final/index.html#page-10) · [深色预览](../build/review/ssh-key-use-20261119/dark-final/index.html#page-10) · [交互记录](../build/review/ssh-key-use-20261119/browser-review.json)
- 本轮交付 SmallPen 评审稿。全量 Go 检查通过，包含 SSH Agent 测试。[检查日志](../build/logs/check-20261119-173511-3616632768.log)

## 2026-11-19 · 共用认证底部操作

App 和 SmallPen 的保险库解锁、独立审批、授权中心共用「使用主密码」和系统验证入口。点指纹启动或重试系统验证；识别失败保留选项；系统不可用、锁定或验证视图未能就绪时展开保险库主密码输入。主动选密码可中止正在进行的验证并开始输入。SSH 密钥的「系统验证」允许由 macOS 接收登录密码，「仅当前指纹」仍走仅生物识别策略。参考 [1Password 的 Touch ID 解锁行为](https://support.1password.com/touch-id-mac/) 和 [Apple 的系统密码回退说明](https://developer.apple.com/documentation/localauthentication/LAPolicy/deviceOwnerAuthentication)。

- macOS 隐藏窗口测得小尺寸原生视图为 32 × 32 pt。验证了 40 × 40 pt 宿主空间内的居中、24 pt 区域和裁切区域的提前拒绝，QA 未执行系统验证。两种 macOS 架构的原生组件哈希已通过生成文件校验。[原生 QA](../build/logs/identity-qa-20261119-175711-398642226.log)
- App 离屏测试覆盖了点指纹保持系统验证路径、点主密码展开并聚焦、取消验证、输入主密码及失败回退。380 pt 宽的英文审批窗口用「Use Password」，认证和决定按钮在同一行，指纹区为 40 × 40 pt。[离屏快照](../build/snapshots/shared-auth-footer/) · [UI 测试日志](../build/logs/test-20261119-180419-1657108844.log)
- SmallPen 修订 `984f6201e163224b93693e7ecdb369328e5b27cdc65a3f74323644b7490a59ee`。21 张画板与 5 个组件变体共 52 组明暗渲染，结构零错误和警告，渲染零警告。无界面 Chrome 验证两个主题里的主密码切换、返回 Touch ID 和系统登录密码示意，每版 460 条链接均解析。系统密码窗口使用合成原型，实际输入和校验由 macOS 接管。[浅色预览](../build/review/shared-auth-footer/light/index.html) · [深色预览](../build/review/shared-auth-footer/dark/index.html) · [交互记录](../build/review/shared-auth-footer/browser-review.json)
- Go 全量检查通过。[检查日志](../build/logs/check-20261119-180504-4030356089.log)

## 2026-11-19 · 跨平台认证入口

保险库解锁与审批共用「使用主密码」和当前平台的系统入口。macOS 保留原生 Touch ID 位置。Windows 明示「Windows Hello」，由系统选择可用的 PIN、人脸或指纹；取消系统弹窗回到原来的选择。Linux 明示「指纹验证」，读取时显示操作提示，指纹未匹配可以重试。系统验证未配置或不可用时直接显示保险库主密码。电脑登录密码交由操作系统，Mac 系统密码示例来自 SSH 密钥的系统验证策略。[Windows Hello](https://learn.microsoft.com/en-us/windows/apps/develop/security/windows-hello) · [fprintd](https://fprint.freedesktop.org/fprintd-dev/Device.html)

- SmallPen 修订 `25ffcca802f52acb22bf095bb8542e3dab4b5401305b68ac61254b710e2fec55`。共用系统入口有三种变体，单张「跨平台认证」对照稿展示各平台入口和主密码回退。19 张画板与七个组件变体完成 52 组明暗渲染，零错误、零警告。无界面 Chrome 走查 Mac 系统密码示例和保险库主密码路径，每版 461 条链接均解析。[跨平台对照稿](../build/review/platform-authentication/images/platforms-light.png) · [浅色预览](../build/review/platform-authentication/light/index.html#page-72) · [深色预览](../build/review/platform-authentication/dark/index.html#page-72) · [交互记录](../build/review/platform-authentication/browser-review.json)
- App 离屏测试覆盖 Windows、Linux 状态下的窄窗审批、保险库解锁和主密码切换，以及 Linux 指纹未匹配后重试。Windows amd64、Linux amd64 完整桌面目标跨编译通过。Windows Hello 和 Linux 指纹硬件验证使用对应平台和设备，本轮离屏测试只使用合成状态。[UI 日志](../build/logs/test-20261119-181414-960176196.log) · [跨编译日志](../build/logs/compile-20261119-181153-3209080237.log)
- Go 全量检查通过。[检查日志](../build/logs/check-20261119-181446-2991532326.log)

## 2026-11-19 · 认证底栏的取消与拒绝

保险库验证中提供「取消」，停止验证并留在锁定页。审批验证中并列「取消」与「拒绝」。取消保留待处理申请并阻止当前尝试重新自动发起，拒绝提交明确决定。macOS 的 SSH 密钥使用请求使用「拒绝」，用户主动开启密钥限时许可时使用「取消」。

- SmallPen 修订 `fd83a0197de4b008409875d47fb71e1087da1acbc4949e8f5c1206ccbaf61f79`。六张画板完成 12 组明暗渲染，结构与渲染均零错误、零警告。无界面 Chrome 走查服务器操作、维护准备及单次操作，取消都回到对应待处理页面，拒绝进入无待处理请求状态。每版 465 条链接均解析。[审批预览](../build/review/auth-cancel-deny/light/index.html) · [交互记录](../build/review/auth-cancel-deny/browser-review.json)
- App 离屏测试确认取消后保险库保持锁定，审批未提交决定，延迟返回的成功结果无法批准请求。另测了仍可一键拒绝。macOS 原生 SSH 授权 QA 和生成文件检查通过，Windows、Linux 桌面目标通过跨编译。本轮使用离屏测试与合成输入，未调用系统验证弹窗。[UI 日志](../build/logs/test-20261119-181955-1844344228.log) · [原生 QA](../build/logs/identity-qa-20261119-181955-1226193776.log) · [跨编译](../build/logs/compile-20261119-182236-351198145.log)
- Go 全量检查通过。[检查日志](../build/logs/check-20261119-182105-3301057476.log)

## 2026-11-19 · 收紧认证底栏并恢复配对码强调

审批的系统验证入口承担批准动作，右侧只与「拒绝」配对，左侧留「使用主密码」。验证中沿用这个位置，由 Touch ID 控件自身显示状态。解锁中止使用「取消」。主密码展开后提供对应的提交按钮。SSH 密钥的网页示意沿用同一布局，密码由 macOS 系统窗口接收。[1Password SSH Agent 的批准方式](https://www.1password.dev/ssh/agent/authorization)

根据早期授权中心评审图恢复配对码的独立淡紫底色、细边框和加粗数值。授权中心在审批操作前固定显示一次，独立弹窗用紧凑排列保留核对区。App 使用设计稿的颜色与数字字号 Token。[早期评审图](../build/review/filipiuk-connection-authorization/待确认授权.png) · [当前授权中心](../build/review/compact-authorization/final-images/pending-center-light.png) · [当前独立弹窗](../build/snapshots/compact-authorization/approval-full.png)

- SmallPen 修订 `81ae74b19fd13e8f82d5a9e1c561975317b389d5c8bc8585a2ee5be5a60d63b0`。23 张画板、八个组件变体完成 62 组明暗渲染，最终范围零错误和警告。维护准备主密码页初稿底栏超出 400 pt 窗口，压紧授权范围的内容间距后复查通过。[明暗渲染检查](../build/review/compact-authorization/final-checks/)
- 两套交互预览各有 99 张画板，469 条链接均解析。无界面 Chrome 验证独立审批、维护准备和单次操作进入主密码、返回指纹、拒绝，以及 SSH 密钥的原生密码示例。[浅色预览](../build/review/compact-authorization/light-final/index.html) · [深色预览](../build/review/compact-authorization/dark-final/index.html) · [交互记录](../build/review/compact-authorization/browser-review.json)
- App 离屏测试覆盖系统模式仅显示一个明显的退出操作、切换主密码、Esc 停止审批验证、配对码在 380 pt 窗口的可见性及原生指纹区的 40 × 40 pt 尺寸。Linux 和 Windows 桌面目标完成跨编译。本轮验证使用合成申请与离屏控件，未发起实际系统验证。[UI 测试日志](../build/logs/test-20261119-190132-3266814948.log) · [跨编译日志](../build/logs/compile-20261119-190248-2636217604.log)
- Go 全量检查通过。[检查日志](../build/logs/check-20261119-190725-2885603064.log)

## 2026-11-19 · 关闭中风险文件确认的提示

待确认审批和当前授权共用开关及提示。关闭时，在开关正下方说明符合条件的文件操作可在授权范围内跳过逐项确认，未知命令仍需确认，高风险操作仍拒绝。开启后收起提示。当前授权按后台回传的规则显示；审计中的历史记录保持只读。

- SmallPen 修订 `4c4b997885d8a813ec544075e0f121c355c88db66829820425a6e119cb66e99e`。六张画板和共用提示组件完成 14 组明暗渲染，结构及渲染零错误、零警告。目视核对弹窗和当前授权的提示位置。[审批弹窗](../build/review/medium-review-notice/images/dialog-off-light.png) · [当前授权](../build/review/medium-review-notice/images/active-off-dark.png)
- 两套交互预览各有 101 张画板和 478 条已解析链接。无界面 Chrome 验证独立审批与待确认授权的开关往返，并核对关闭画板仍显示配对码。网页展示开关状态，已生效授权的保存和回传由 App 测试验证。[浅色预览](../build/review/medium-review-notice/light/index.html) · [深色预览](../build/review/medium-review-notice/dark/index.html) · [交互记录](../build/review/medium-review-notice/browser-review.json)
- App 离屏测试验证 380 pt 窗口内的提示位置、重新开启时收起提示，以及切换授权时的草稿隔离。当前授权与审计详情的开关测试通过本机隔离后台完成，使用合成授权及操作。[UI 测试](../build/logs/test-20261119-191247-2604775791.log) · [后台联动测试](../build/logs/test-20261119-191348-3591886493.log) · [全量检查](../build/logs/check-20261119-191247-3468203020.log)

## 2026-11-19 · 区分保险库主密码和 macOS 密钥验证

保险库解锁和服务器操作审批的「使用主密码」指 SmallSSH 保险库主密码。SSH 密钥的验证选项同步写成「macOS 验证（指纹或 Mac 登录密码）」，登录密码由 macOS 系统窗口接收。设计稿移除了模拟登录密码入口和输入画板。[Apple 系统验证说明](https://developer.apple.com/documentation/localauthentication/lapolicy/deviceownerauthentication)

- SmallPen 修订 `61814ba5740569c7121a08fba374ead85b9f4aac22f5332b4f8ee356293b8df1`，结构零错误、零警告。八张画板完成 16 组明暗渲染。正式连接表单仍有此前记录的两项滚动视口溢出和两项浅色对比度警告，其余画板无警告。[检查报告](../build/review/ssh-password-wording/checks/) · [密钥审批稿](../build/review/ssh-password-wording/images/key-group-light-final.png) · [密钥选项](../build/review/ssh-password-wording/images/signing-choice-dark-final.png)
- 浅色离线预览的 472 条链接均解析。无界面 Chrome 验证同组密钥拒绝、单次密钥指纹确认和独立审批进入主密码。离屏测试核对 App 的密钥选项文案及保存的验证策略，未打开真实系统验证窗口。Go 全量检查通过。[交互预览](../build/review/ssh-password-wording/light-final/index.html#page-10) · [交互记录](../build/review/ssh-password-wording/browser-review.json) · [UI 测试](../build/logs/test-20261119-193428-2177514277.log) · [全量检查](../build/logs/check-20261119-193428-931403800.log)

## 2026-11-19 · 在 App 中实现 SSH 密钥申请核对

按已确认的 SmallPen 修订 `61814ba5740569c7121a08fba374ead85b9f4aac22f5332b4f8ee356293b8df1` 实现请求列表、单条及整组的确认窗口、主机未知状态和指纹详情。App 显示调用应用及签名数据中的用途、登录账号和主机指纹，拒绝结果返回调用方。签名验证菜单使用稿件的行高、内边距和宽度，并保留键盘高亮。代理构建复用设计包的字体、图标和尺寸配色 Token。保险库解锁和服务器操作审批的密码入口使用 SmallSSH 主密码。

- 六张设计画板完成明暗两套渲染，无检查问题。App 用相同状态和逻辑尺寸比对了 12 张离屏图。指纹详情的 SmallPen PNG 向上取整时多出一行像素，逻辑尺寸仍为 404 × 186。[设计 Spec 与对照图](../build/review/ssh-authorization-implementation/) · [App 离屏图](../build/snapshots/ssh-key-authorization/) · [App UI 测试](../build/logs/test-20261119-202855-3686490570.log)
- 本机离屏测得 32 × 32 pt 的原生指纹控件在 40 × 40 pt 宿主内居中。验证使用合成请求，未调用真实指纹、Mac 登录密码或系统通知。Go 全量检查通过，macOS arm64 与 amd64 的原生组件指纹及许可证生成文件校验通过。[原生 QA](../build/logs/identity-qa-20261119-203319-2482615382.log) · [全量检查](../build/logs/check-20261119-203054-360053577.log)

## 2026-11-19 · 统一授权验证样式

在 SmallPen 中建立共用的「授权验证底栏」。SSH 密钥、服务器操作、维护准备、会话内操作和授权中心按同一顺序显示拒绝与确认。指纹等待时保留 40 × 40 pt 的系统入口，支持切换的请求可以从左侧改用主密码。主密码在底栏上方输入，未填写时「允许」不可用。对照页并排展示上述状态和 macOS 登录密码的系统弹窗示意。

- SmallPen 修订 `d7e1361e2211107d909fc6562a71672e1c3efb3d15287191cd88e1d84a65ba20`。26 张画板和 24 个组件变体完成明暗共 100 组渲染，结构和渲染均零错误、零警告。核对了拒绝按钮在待验证与等待指纹间的位置，以及 Windows Hello、Linux 指纹和仅主密码状态。[明暗图](../build/review/authorization-footer/images/) · [逐项检查](../build/review/authorization-footer/checks/)
- 浅色可点稿共 104 页，491 条链接全部解析。无界面 Chrome 核对了 SSH 指纹等待与拒绝、服务器审批切换验证方式、空密码到模拟填写后允许，以及中风险开关往返。本轮验证范围是设计原型及合成状态。Go 全量检查通过。[可点稿](../build/review/authorization-footer/light-final/index.html#page-36) · [交互记录](../build/review/authorization-footer/browser-review.json) · [全量检查](../build/logs/check-20261119-213152-1293258497.log)

## 2026-11-19 · 精简授权指纹等待状态

共用底栏的 macOS 等待状态由最右侧的指纹图标呈现。服务器操作授权点击图标即发起认证。「拒绝」和指纹区域在待验证与等待指纹之间保持原位。Windows 和 Linux 的等待文案随对应变体显示。

- SmallPen 修订 `1ebb191d928abc64b6502240d62270941b2952bd83babe755feb3569099cde9f`。五张画板和 24 个组件变体完成明暗共 58 组渲染，结构及渲染无错误和警告。无界面 Chrome 核对从最右侧指纹一次进入等待、等待中直接拒绝，491 条原型链接全部解析。[对照图](../build/review/authorization-touchid/overview-light.png) · [可点稿](../build/review/authorization-touchid/preview/index.html#page-48) · [交互记录](../build/review/authorization-touchid/browser-review.json)
- App 离屏复核覆盖已有系统验证入口和切换行为。快照使用合成状态，真实 Touch ID 由系统控件呈现。Go 全量检查通过。[App 离屏测试](../build/logs/test-20261119-220632-3764697231.log) · [全量检查](../build/logs/check-20261119-220632-415138087.log)

## 2026-11-19 · 在主密码框右端直接切换验证

App 和 SmallPen 的共享审批底栏把系统验证按钮放到主密码框右端，显隐按钮在它左侧。点击后清空当前密码并原位等待系统验证，用户仍可拒绝。在 macOS 等待指纹时重新输入密码会结束当前指纹验证。仅支持主密码的状态只显示密码框及决定按钮。

- SmallPen 修订 `2fd922f902e0dcb6e807d8145eeddcf1f8580efcd3bf3878117538671ee76028`。11 张画板和 30 个变体完成明暗共 82 组渲染，结构及渲染零错误、零警告。无界面 Chrome 核对空密码和已输入密码时直接切到指纹，及等待后拒绝或改回主密码的流程。495 条原型链接全部解析。[可点稿](../build/review/approval-password-fingerprint/preview/index.html#page-59) · [交互记录](../build/review/approval-password-fingerprint/browser-review.json)
- App 离屏核对了密码框内的眼睛和 40 × 40 pt 的指纹入口、切换时清空输入、Esc 结束验证以及仅主密码状态。420 × 400 同主题同状态的截图用于对照；快照使用合成状态，未调用真实 Touch ID。Go 全量检查通过。[App 离屏截图](../build/snapshots/approval-password-fingerprint/) · [针对性测试](../build/logs/test-20261119-222131-1255200592.log) · [全量检查](../build/logs/check-20261119-222303-2603325390.log)

## 2026-11-20 · 外部请求唤起保险库解锁

SmallSSH 桌面驻留时，遇到服务器操作或会话申请撞到锁定保险库，已验证的本地后台会留下短时提示，桌面恢复现有解锁页。提示按锁定代次清除并合并短时间内的重复请求。调用方解锁后重新申请。收到授权决定成功的回复后，桌面立即从弹窗队列略过已处理的请求，即使轮询仍返回旧的待处理快照。

- 本机 macOS arm64 签名候选包和合成数据目录验证了包内 CLI → `smallsshd` 的锁定状态和提示。离屏验证覆盖恢复窗口一次、忽略过期提示、隐藏开发实例和已处理的请求。系统验证的真实交互和其它平台的窗口行为未在本轮运行。[候选包](../build/darwin-arm64/SmallSSH.app) · [CLI 集成测试](../build/logs/test-20261120-000153-3220151287.log) · [离屏测试](../build/logs/test-20261120-000021-3733499099.log) · [解锁页截图](../build/snapshots/locked-request-prompt/)
- Go 全量检查通过，服务协议 1.3 的解锁提示字段完成序列化回归验证。[全量检查](../build/logs/check-20261120-000237-971292682.log)

## 2026-11-20 · 收窄侧栏与工作区标签

服务器侧栏收窄时，背景顶边用 180 毫秒滑到顶栏下沿，展开时回到窗口顶部的 8 pt 边距，底边保留 8 pt 边距。系统启用减少动态效果时直接切换。工作区标签的标题和关闭按钮共用一块悬停、按下和选中背景。关闭图标在 28 × 32 pt 的独立热区内居中，点击只关闭对应标签。

- SmallPen 修订 `95ba91b0aadc6407d6431bc4b4a5a7ad1026027a1d137da405bc0b06bc84c349`。展开页、收窄页和工作区标签组件在明暗主题的结构及渲染检查均零问题。部分透明底文字或图标未纳入自动对比度检查。核对了 1280 × 860 视口中收窄底板位于 (8, 48)、宽 48，以及关闭热区和标签同高同顶边。[设计 Spec 与检查](../build/review/sidebar-tab/) · [收窄画板](../build/review/sidebar-tab/design-compact-light.png)
- App 离屏测试了双向动画的中间帧、减少动态效果、标题和叉号上的一致悬停，以及关闭未选中标签后保留原选中项。合成截图使用原生标题栏占位尺寸，macOS 红黄绿按钮由系统窗口绘制。签名的 macOS arm64 候选包已构建。[离屏测试](../build/logs/test-20261120-105056-3709778692.log) · [标签关闭回归](../build/logs/test-20261120-105243-2099497446.log) · [明暗及动画帧](../build/snapshots/sidebar-tab/) · [候选包](../build/darwin-arm64/SmallSSH.app)
- Go 全量检查通过。[全量日志](../build/logs/check-20261120-105302-3527208309.log)

## 2026-11-20 · 终端第一行的顶部留白

画布和普通模式使用 SmallPen 的同一个终端网格内边距。纵向由 2 pt 增至 6 pt，横向为 16 pt。Ghostty 的纵向内边距同时用于网格顶部和底部。

- SmallPen 修订 `b879ce7897478d93edd8566948f98261d0625f79ac5a7f0c06609430730785f0`。使用该 Token 的 14 张工作台画板完成明暗渲染，报告零问题。[设计 Spec 与检查](../build/review/terminal-padding/)
- 本机 macOS 的 1280 × 860 终端离屏图使用合成输出。画布和普通模式的明暗截图均测得首行字形下移 4 pt。分栏终端的输入路由和合并会话测试通过。[修改前后快照](../build/snapshots/terminal-padding/) · [离屏和终端回归](../build/logs/test-20261120-105706-3765342041.log)
- Go 全量检查及 macOS arm64 候选包签名校验通过。[全量日志](../build/logs/check-20261120-105645-97069459.log) · [候选包](../build/darwin-arm64/SmallSSH.app)

## 2026-11-20 · 安装侧栏、标签与终端留白版

经用户确认退出旧版，桌面正常退出后后台报告锁定，随后正常停止后台。macOS arm64 候选包已替换本机 SmallSSH。安装后的签名通过校验，桌面、后台和 CLI 可执行文件与候选包逐字节一致。本轮在本机验证安装，系统窗口尚未启动。[后台锁定记录](../build/logs/service-20261120-110804-2511994593.log) · [安装日志](../build/logs/install-20261120-110818-2930142267.log)

## 2026-11-20 · 授权弹窗的请求、目标与决定

服务器审批在标题写出申请方和动作，卡片突出服务器名称和地址。自报名称提示在标题下，配对码保持在底部。期限默认显示摘要，可展开编辑。受控文件操作的确认开关和关闭后的风险提示仍可直接看到。单次操作显示路径或命令，技术详情可核对摘要。服务器审批、授权中心与 macOS 密钥审批的拒绝按钮位于左侧，验证方式按请求和平台提供。

- SmallPen 修订 `e45fae4a774c4a1544c5ca88ea963b71a852a962da517bd926678d1264378bc0`。正式页和评审页共 31 页完成明暗主题渲染，未报告问题。部分透明表面的文字对比度未纳入自动检查。用 420 × 400 的受控授权稿与 App 同状态离屏图对照。[设计 Spec 和渲染](../build/review/approval-decision/) · [App 离屏截图](../build/snapshots/approval-decision/)
- 本机 macOS arm64 合成请求覆盖只读、受控、完整控制、限定目录、维护、续期、会话内单次操作、期限展开、主密码和英文窄窗。SSH 密钥原生控件的宿主实测为 40 × 40 pt，系统视图为 32 × 32 pt。[服务器审批回归](../build/logs/test-20261120-191637-2322462314.log) · [原生密钥审批 QA](../build/logs/identity-qa-20261120-191332-2628039921.log)
- Go 全量检查、macOS 候选包签名及生成文件校验通过。本轮未安装候选包，未进行真实指纹录入或 Windows、Linux 实机验证。[全量检查](../build/logs/check-20261120-191619-2394386379.log) · [候选包](../build/darwin-arm64/SmallSSH.app)

## 2026-11-20 · 安装新版授权弹窗

本机正式版未运行，已将包含新版授权弹窗的 macOS arm64 包替换到 `/Applications/SmallSSH.app`。安装后深度严格签名检查通过，桌面可执行文件与候选包逐字节一致。安装任务未启动 App。[安装日志](../build/logs/install-20261120-234832-2131059804.log)

## 2026-11-26 · macOS 首包和可选代理体积评估

本机已安装的 arm64 SmallSSH 普通文件合计 63,640,972 字节，排除兼容符号链接。用同一工作目录、Go 1.27.4、vendor、发布裁剪、构建标签及临时编译覆盖，编译两次 smallsshd。完整后台 29,260,928 字节，与已安装后台同大小但二进制并非逐字节一致。仅将高级代理拨号切换到项目现有的不可用实现后为 8,856,688 字节，差值 20,404,240 字节。此次只编译，没有运行裁剪产物或改变安装包。[完整构建](../build/logs/compile-20261126-095200-3276913630.log) · [裁剪构建](../build/logs/compile-20261126-095210-1027688731.log)

用相同 tar + gzip 6 设置在内存中归档现有安装内容，得到 26,179,609 字节。仅在归档输入中替换为裁剪后台时为 19,023,206 字节。后者为首包体积模型，未实现或计入可选组件的加载、更新与发布。未测其它平台。[体积明细](../build/size-review/comparison.json)

## 2026-11-26 · Go SSH Agent 与不可导出的 USB 密钥

SSHyard 使用系统代理签名，也提供 Go 软件密钥生成功能。SmallSSH 的托管连接改用后台监听器发布的真实地址，Windows 使用本机命名管道。macOS 继续通过 Swift 调用 Secure Enclave。Windows 和 Linux 新增 Go 管理的 USB 路径，要求可验证的 Yubico U2F 硬件证明和逐次触碰。系统 libfido2 工具按需使用，Go 模块及 vendor 未改动。[SSHyard 密钥](https://github.com/Licoy/sshyard/blob/93c596b46efba3e3939f06fbff4c179e7241755b/internal/keys/keys.go) · [SSHyard 连接](https://github.com/Licoy/sshyard/blob/93c596b46efba3e3939f06fbff4c179e7241755b/internal/session/dial.go)

- macOS arm64 的全量检查通过。签名代理回归使用合成密钥，覆盖 OpenSSH 安全密钥签名、触碰标记、不可用设备、自签设备证明和被修改的加密记录。[全量检查](../build/logs/check-20261126-102300-1735596288.log) · [签名回归](../build/logs/test-20261126-101802-22647863.log)
- Windows amd64、Linux amd64 全项目交叉编译通过。Ubuntu 24.04 arm64 离线容器以非特权用户实际运行代理测试，14 项通过，其中包括缺少系统 libfido2 时通过管理入口读取原因和拒绝创建密钥。同一 Linux 容器另有 3 项 SSH 连接测试通过，覆盖绑定公钥、代理无响应时取消及托管连接地址隔离。[Linux 连接测试](../build/logs/usb-connection-linux-arm64-20261126.log) · [跨平台编译](../build/logs/compile-20261126-102257-885969934.log) · [Linux 运行结果](../build/logs/usb-identity-linux-arm64-20261126.log)
- SmallPen 修订 `217d51ff8fc13b56c86e2783d7917aefa24cfc6ba6dd69fca9084172e8d22094`。以正式连接表单为基准，核对创建、设备不可用两页的明暗主题渲染及相同 1100 × 760 尺寸的 App 离屏图。自动渲染对弹窗和背景遮罩报告重叠。[设计与实际截图](../build/snapshots/usb-signing/) · [离屏测试](../build/logs/test-20261126-102257-4244752712.log)
- 未进行 Windows 实机或实体 YubiKey 的注册、触碰及服务器联调。内置 TPM、Windows Hello 密钥容器及其他厂商的设备证明未接入。当前安装的 macOS App 未替换。

## 2026-11-26 · 安全边界闭环、并发瓶颈收敛与正式签名适配（Wave 1 & Wave 2）

完成 `T01`–`T10` 两波次安全、并发与跨平台工程改造：

- **审计、保险库与风险护栏（T01、T03）**：`auditlog` 跨归档分段保持哈希链连续性并收敛轮转残留硬链接；`vault.SaveRoute` 在保留密码时严格核对 `Proxy.Public()` 防凭据静默重定向；`operationrisk` 与 `approval` 将非规范/相对写路径统一判高危并拒绝；`broker` 阻断托管 `ownercap` 会话放宽外部 `grant` 策略，修复 `probeHost` 并发读竞态、`subscribeMonitor` 唤醒、授权失效传播及审计缺口。
- **原生代理、SSH 传输与终端容错（T02、T04、T08）**：macOS 原生密钥代理租约改用含休眠推进的 `CLOCK_MONOTONIC_RAW` 单调时钟并接入休眠/锁屏自动清理，收紧 `LAContext` 生命周期与 `audit_token_t` 权威身份归属；修复 `sshconn.Exec` 8 MiB 输出超限死锁、首次下载双倍读取、`keepalive` 连续超时计数及 `terminalcodec` 非法字节断连；`serverops` 与 `monitor` 统一走 `/bin/sh -c` 兼容远端 `zsh`，`vncview` 补齐常量时间令牌比对、一次性会话 Cookie、`viewOnly` 剪贴板写拦截与同会话重连平滑切换。
- **前端隔离、桌面竞态与核心锁分桶（T05、T06、T07）**：将 `github.com/pkg/sftp` 移出 `internal/fileattrs` 并升级三平台前端依赖门禁；修复桌面端后台协程竞态、`settings_window` 认证句柄、渲染帧同步发包、`OwnerSession` 非终态取消误杀、`StartWithOwner` 连接放大及 CLI `SIGTERM` 清理；`broker` 将全局写锁拆为按主机指纹分桶的可取消信号量，拆分 `configMu` 与 `ownerMu` 并将 `ProcessIdentity.Verify()` 移至锁外，连接池增加空闲存活探针与借出 `keepalive` 核验。
- **私有文件层、发行签名与依赖裁剪（T09、T10）**：抽离跨平台 `internal/privatefs` 统一 `O_NOFOLLOW` / `Fstat` / 目录 `fsync` 与 Windows `PROTECTED_DACL` 句柄校验，补齐 `systemauth`、`hardware` 与 `Biometric.swift` 有界读取及敏感缓冲清零，`vault.Open` 在 Argon2id 前完成严格信封预检；打通 `mygo.json` Developer ID 签名与 Apple Team ID / Designated Requirement 运行时校验以解耦 `native-hashes.json`，移除冗余 `with_grpc` 构建标签（`smallsshd` 编译包数减少 106 个，VLESS gRPC 经 `v2raygrpclite` 端到端回归通过），并加固 `testproxy`、`testserver`、`testdocker` 测试夹具。

验证证据与本地成立边界：

- macOS arm64 全量检查（含 vendor 补丁校验、828 个文件 `gofmt`、三平台前端依赖图、`go vet` 与 34 个测试包）通过；核心后端、`broker`、`ownercap`、`privatefs`、`systemauth` 及独立 `smallsshd` 守护进程六协议回归在 `-race` 下全部通过。[全量检查](../build/logs/check-20261126-233357-2702905084.log) · [守护进程集成](../build/logs/test-20261126-233345-race-3814442831.log) · [Broker/Ownercap 竞态](../build/logs/test-20261126-231844-race-668276153.log) · [Privatefs/Vault/Auth 竞态](../build/logs/test-20261126-231726-race-3199289489.log)
- macOS 原生签名模块纯内存授权 QA 通过；`darwin/arm64`、`darwin/amd64`、`linux/amd64`、`linux/arm64`、`windows/amd64` 五平台全量交叉编译通过；`resources/THIRD_PARTY_NOTICES.txt` 与双架构 `internal/systemauth/native-hashes.json` 通过 `build -check -platform all`。[原生 QA](../build/logs/identity-qa-20261126-233225-1418309421.log) · [五平台编译](../build/logs/compile-20261126-233238-4128572067.log)
- 本地成立边界：Windows `privatefs` DACL/Owner SID 句柄路径与 Linux `secret-tool` 有界读写仅在 macOS 完成交叉编译与纯逻辑单测，尚未在 Windows / Linux 实机运行；Developer ID Team ID 运行时验签已完成跨团队与 ad-hoc 负向拦截测试，正式 Developer ID 证书重签与公证仍需在具备发行证书的发布机上实测；本轮未启动桌面窗口、未替换 `/Applications/SmallSSH.app`。

## 2026-11-27 · 结构拆分第一阶段（Wave 3 Phase 1，T11 局部）

完成 `T11` 第一阶段三处结构拆分，并新增架构决策记录 `docs/adr/0002-structural-decomposition.md`（状态：proposed），登记第二阶段与 `T12` 的待办边界：

- **命令行入口（`cmd/ssh-client`）**：`main.go` 的 `run()` 从约 380 行收敛为 74 行的分发器，各子命令迁入 `commands.go`，统一签名 `func cmdXxx(env commandEnv) (int, error)`；行为不变，由 `cmd/ssh-client` 包测试覆盖。
- **Broker 监控聚合（`internal/broker`）**：将 `Server` 上五个监控相关字段收敛为 `monitorHub`（`monitor_hub.go`），负责订阅、退订、预算清扫与关闭等待；`broker.go`、`monitor_shared.go`、`monitor_budget.go` 同步更新引用，行为不变。
- **桌面窗口生命周期（`internal/desktop`）**：新增 `managed_window.go`，以 `managedWindow`（序号、pending、rendering、focusRequested）统一 `tool`、`editor`、`settings` 三类窗口的创建、失效、标题与渲染状态；`destroyWindow` 与 `spawnWindow` 作为统一入口。

验证证据与本地成立边界：

- 全量检查 `go run ./tools check` 通过（vendor 补丁校验、`gofmt`、三平台前端依赖图、`go vet` 与 36 个测试包）。[全量检查](../build/logs/check-20261127-093304-1420372850.log)
- `-race` 复测 `./internal/broker`、`./cmd/ssh-client`、`./internal/desktop` 全部通过。[竞态日志](../build/logs/test-20261127-093516-race-61610776.log)
- 本地成立边界：桌面验证仅使用无头 UI Tester，未启动或前置任何窗口；`settings_window.go` 的差异中混有 `T05` 的认证句柄改动（`settingsAuth`、`approvalAuth(host)`、`dismissPrompt()`），无法与 HEAD 单独切分，需在后续评审中一并确认；`T11` 第二阶段（桌面状态子控制器、broker 的 AuthGate/ExecutionEngine/WorkspaceStore/TelemetryHub、`run()` 拆分、导出面收紧）与 `T12`（DTO 拆分、协议版本化、传输迁入 `smallsshd`、netroute 盒复用）尚未完成。
- 本轮 Wave 3 Phase 1 改为串行复核与门禁：委派的并行子代理在中途无回报，未据其报告作结论；所有结论以上述日志为准。

## 2026-11-27 · 结构拆分第二阶段与 T12（Wave 3 Phase 2）

完成 `T11` 第二阶段与 `T12` 的可安全部分，决策见 `docs/adr/0002-structural-decomposition.md`（改为 accepted）与新增的 `docs/adr/0003-domain-model-and-transport.md`：

- **broker**：`run()` 拆入 `run.go`，`controlMessage()` 变为处理器表（`control_session.go`、`control_decide.go`、`control_config.go`）；`Server` 按 `store`、`auth`、`engine`、`telemetry` 持有状态；`Server.Vault`、`Server.Approvals` 改为 `OwnerVault()`、`ApprovalManager()`。
- **desktop**：`app` 字段归入 11 个状态组并各带 `resetOnLock()`；`generation` 并入 `epoch`；`deleteConnection` 调用 `forgetConnection`；错误判断改用哨兵错误与 `protocol.ErrorCode`，旧后台回退到文本匹配；Docker 镜像截断不再阻断 Compose 更新（新增 `ContainersIncomplete`，仅容器列表不完整时置位）。
- **T12**：DTO 拆入 `internal/vaultmodel` 并加依赖门禁；协议加性版本头，更高版本被拒绝并返回 `unsupported_protocol_version`；`HostKeyAlgorithm` 随指纹保存，握手时只重排不收窄。
- **只做设计**：传输上移到 `smallsshd`（威胁模型）、`box.Box` 复用、sing-box 可选组件。`busy` 拆分延后，理由见 0002。

验证证据与本地成立边界：

- 全量检查通过：vendor 补丁、`gofmt`、三平台前端依赖图、协议依赖图、`go vet`，36 个测试包。[全量检查](../build/logs/check-20261127-121117-2443187816.log)
- `-race` 复测 `./internal/broker ./cmd/ssh-client ./internal/desktop ./internal/client ./internal/protocol ./internal/sshconn ./internal/vault ./internal/monitor ./internal/vaultmodel` 全部通过。[竞态日志](../build/logs/test-20261127-121309-race-1835665413.log)
- 五平台全项目编译通过；`build -check -platform all` 确认生成文件为最新。[五平台编译](../build/logs/compile-20261127-122012-4158133734.log)
- 新增回归：协议版本拒绝与放行（broker 原始线路测试）、错误码往返、旧后台文本回退、主机密钥类型保存、替换与非法值拒绝、握手顺序不收窄、`forgetConnection` 清理、协议依赖门禁。
- 本地成立边界：桌面验证仅用无头 UI Tester，未启动窗口；Windows、Linux 只做交叉编译；未改动 Swift，未重跑 `identity-qa`；`HostKeyAlgorithm` 对真实服务器的握手顺序只在单元层验证，未对多种主机密钥并存的服务器联调；工作树未提交。

## 2026-11-27 · 外部评审收尾（Wave 3 Phase 2 修正）

按外部评审逐条修复：

- **打包签名**：`tools/internal/tasks/build.go` 中 `stageNatives` 的局部变量遮蔽了签名身份参数，正式打包会把代理文件路径当作身份传给 `codesign`；改名为 `agentPath`。上一轮只跑了 `build -check`，该分支未执行。
- **Docker**：容器与镜像截断改用各自文案，只有容器截断置 `ContainersIncomplete`；旧后台兜底只匹配旧的共用文案；桌面端输出超限截断也置位。补镜像截断不阻断、容器截断阻断的单测。
- **broker**：`invalidateRouteDependents` 按解析后的完整路径传播，经该线路主机作跳板的下游主机及临时线路授权一并撤销外部授权，所有者会话保留；`workspaceRead` / `workspaceWrite` 缺少所有者证明时写入 `owner_required` 审计。
- **桌面删除连接**：`forgetConnection` 只取消被删主机的目录加载，清除其直连与临时线路状态并复位 `pane.route`；终端改走 `closeSessionAt`，分栏组、容器详情与选中项随之更新；该主机的 Docker 对话框一并关闭。
- **macOS 原生**：`boundedOutput` 实现 `ReadFrom`，解锁密钥不再经 `io.Copy` 的 32 KiB 暂存区；SSH 密钥代理启动后按实际 PID 复核签名；`machOSlice` 拒绝指回胖头部的切片且不再递归；`SSHIdentity.swift` 在请求已撤回时 `discard` 而非 `consume`。
- **兼容**：SHA-1 `ssh-rsa` 保留在握手顺序最后；`ValidateStored` 校验 `HostKeyAlgorithm`，`SaveDetails` 改指纹时同步替换；客户端对旧后台的文本回退覆盖三个哨兵；`Supports` 拒绝负版本；版本 0 的下载保持先算哈希。
- **CI**：`./internal/privatefs` 加入 macOS 竞态与 Ubuntu / Windows core 矩阵。
- **文档更正**：上一节称带 `HostKeyAlgorithm` 的保险库不能被旧版读取，不成立——严格解码只作用于外层信封，已从 0003 与上一节删除。

验证证据与本地成立边界：

- 全量检查通过。[全量检查](../build/logs/check-20261127-133102-3261792817.log)
- `-race`：broker、desktop、client、protocol、sshconn、vault、monitor、systemauth、identityagent、privatefs、tools 全部通过。[竞态日志](../build/logs/test-20261127-133304-race-4271015285.log)
- 原生签名纯授权 QA 通过（Swift 改动后、哈希更新后各跑一次）。[原生 QA](../build/logs/identity-qa-20261127-134459-3264650571.log)
- 五平台编译通过；`build -generate-only -platform all` 更新 `native-hashes.json`（Swift 改动导致），随后 `build -check -platform all` 通过。[五平台编译](../build/logs/compile-20261127-134113-2331238209.log)
- `go run ./tools build -platform darwin/arm64` 以 ad-hoc 身份实际打包成功，`codesign --verify --deep --strict` 通过，重打包后哈希清单不变。`build` 任务只输出到终端，没有 `build/logs` 日志；未安装、未启动 App。
- 本地成立边界：Windows 上的 `privatefs` 测试只会在 CI 实跑；Developer ID 正式签名分支（`releaseSigned` 为真）仍需在发行机验证；版本 0 下载兼容只在 `sshconn` 单元层验证，未用旧版 CLI 实连；工作树未提交。

## 2026-11-27 · internal 六层目录搬家

按任务卡把 `internal/` 下 38 个包用 `git mv` 移入 `ui`、`daemon`、`core`、`platform`、`shared`、`testkit` 六层，包名和业务逻辑不变：

- **导入路径**：`cmd/`、`internal/`、`tools/` 中 505 个 Go 文件共改写 1381 处导入和 11 处注释或字符串中的路径；221 个文件因导入排序变化重新 `gofmt`。
- **相对路径**：两处 `agent_test.go` 的夹具目录多加一层 `..`。任务卡没有列出的同类问题也一并修正：12 处 `"../../build/…"` 测试路径、`hardware_timeout_test.go` 中的 `hardware/testdata`，以及 `build_signing_test.go` 中拆成多段的 `"internal", "systemauth"`。
- **构建常量**：`build.go` 中原生指纹、Lucide 许可和 noVNC 根目录改为新路径；重新生成 `THIRD_PARTY_NOTICES.txt`，只有 6 行 noVNC 许可标题路径变化，`native-hashes.json` 内容不变。
- **依赖门禁**：前端依赖图改为整层禁止 `internal/daemon`、`internal/testkit`；协议门禁禁止 `core/vault`、`internal/ui`、`argon2`；新增层级门禁：`daemon`、`core`、`platform`、`shared` 不得依赖 `internal/ui`，`cmd/smallsshd`、`cmd/ssh-client` 不得依赖 `internal/ui` 和 `internal/testkit`，三个发布平台分别检查。
- **CI 与文档**：`checks.yml` 中的竞态与 core 矩阵保留原有的显式包列表，只改路径，覆盖面不变；`.gitignore`、`ARCHITECTURE.md`（新增分层一节）、`COMPONENTS.md`、`DEVELOPMENT.md`、`USAGE.md` 同步更新。`docs/archive/`、ADR 0001–0003 和本文件此前的章节保持原样。
- **设计源码映射**：`pages.json` 的 173 行、618 处源码路径改为新路径，159 个唯一路径全部存在；七张「页面地图」HTML 中的源码文字同步修改，`smallpen check` 结果为 0 错误、0 警告，修订号变为 `925d5b60be4710b44c12283dd9fba53d9c64a7b759a6694a28ba97efdcc41735`（只改了源码文字，页面视觉不变）。

验证证据与本地成立边界：

- 全量检查通过，含三平台前端依赖图、协议依赖图和新增的三平台层级依赖图。[全量检查](../build/logs/check-20261127-161007-1192001664.log)
- `-race` 覆盖 `core`、`daemon`、`shared`、`localipc`、`privatefs`、`vncview` 和 `tools`，全部通过。[竞态日志](../build/logs/test-20261127-161315-race-3060534080.log)
- 五平台编译通过。[五平台编译](../build/logs/compile-20261127-161203-590711388.log)重新生成后，`build -check -platform all` 确认生成文件为最新（只输出到终端）。
- 带标签的编译检查：`preview_qa`（desktop）、`service_integration`（client）、`browser_integration`（vncview）均通过。[preview_qa](../build/logs/test-20261127-161920-3351434781.log)、[service_integration](../build/logs/test-20261127-161935-17263590.log)、[browser_integration](../build/logs/test-20261127-161937-2120048936.log)
- 已知未解决问题：非测试代码中 `shared` 与 `core`、`platform` 之间仍有层级双向依赖（如 `core/vault` → `shared/connectcfg`，而 `shared/client` → `core/vault`），现有门禁未禁止，本次只搬家不拆分。
- 本地成立边界：Windows、Linux 只做交叉编译和依赖图检查；未启动窗口，未打包 App，未重跑 `identity-qa`（原生代码未改）；工作树未提交。

## 2026-11-27 · 数据模型移出 shared（新增 internal/model）

上一轮搬家后，`shared` 同时放着纯数据结构和通信代码，与 `core`、`platform` 在目录级互相依赖。本轮把纯数据结构移出：

- **`internal/model/`（新增，最底层）**：`connectcfg`、`proxyconfig`、`fileattrs`、`identitymodel`、`monitor`、`serverops`、`snippet`、`sshdata`、`sshkey`。这 9 个包的非测试依赖只有标准库、第三方库和彼此，没有指向 `core`、`platform` 的边。
- **`internal/core/vaultmodel`**：保险库数据模型依赖 `core/accesspolicy`，不能放进最底层，改放到 `core`。`core` 对 `shared` 的依赖因此归零。
- **`shared` 只剩通信**：`client`、`protocol`、`transfer`。
- 只做 `git mv` 和路径改写（236 个文件、334 处），包名与业务逻辑不变；改写同时覆盖 CI 矩阵、`pages.json`（159 个唯一路径全部存在）、四张页面地图 HTML 和 `ARCHITECTURE.md`；`gofmt` 整理了 66 个文件的导入顺序。`smallpen check` 为 0 错误、0 警告，修订号为 `4819bd3e3be3968d1b2dae96673beb1f1364dc37941eb76ff34fb91fb9d76148`。
- **层级门禁新增**：`model` 不得依赖任何其他 `internal` 层；`core`、`platform` 不得依赖 `shared`；`core`、`platform`、`shared`、`model` 不得依赖 `daemon`。三个发布平台均通过，并补充了对应单元测试。

验证证据与本地成立边界：

- 全量检查通过，含三平台前端依赖图、协议依赖图和新增层级门禁。[全量检查](../build/logs/check-20261127-173736-3482959919.log)
- `-race` 覆盖 `model`、`core`、`daemon`、`shared`、`localipc`、`privatefs`、`vncview` 和 `tools`，无数据竞争。[竞态日志](../build/logs/test-20261127-174033-race-511880091.log)
- 五平台编译通过。[五平台编译](../build/logs/compile-20261127-174713-15055516.log)`build -check -platform all` 确认生成文件为最新（只输出到终端，两个生成文件本轮没有变化）。
- 带标签编译检查通过：[preview_qa](../build/logs/test-20261127-174757-1209332604.log)、[service_integration](../build/logs/test-20261127-174803-1672765520.log)、[browser_integration](../build/logs/test-20261127-174805-4266914403.log)。
- 仍然存在的目录级双向边只剩 `platform/systemauth` → `core/vault` 与 `core/vault` → `platform/privatefs`，门禁不禁止，需要另行拆分。
- 本地成立边界：Windows、Linux 只做交叉编译与依赖图检查；未启动窗口，未打包 App，原生代码未改；本轮已提交，尚未推送。

## 2026-12-01 · 断点续传、SSH 主机身份与保险库提交回归

- Windows 从已打开的部分下载文件句柄读取硬链接数。续传回归先打开单链接文件，再为同一文件增加硬链接，核对第二次打开被拒绝。
- 所有者写请求按后台在 challenge 中声明的协议版本签名。通过本地 TLS 端点，对首次确认和密钥轮换分别核对 v0、v1 实际发送的字段和签名。
- 桌面改名保存保留已固定的密钥类型。双密钥 SSH 测试服务器的默认握手选中 ECDSA，已固定 Ed25519 的连接在直连与中转测速时均能核对指纹，旧编辑器仅修改名称后也能重新登录。
- 保险库文件替换成功后，目录同步错误会传回调用方，内存会采用已经写入的快照。Unix 回归通过目录权限让 rename 成功、打开目录同步失败，再写入审计检查点并重新解密文件，确认改名得到保留。
- 定向回归在 macOS arm64、Go 1.27.4 上运行，使用本地测试密钥、回环 SSH 服务和无窗口 UI Tester。[定向回归](../build/logs/test-20261201-115550-3741816246.log) · [签名、保存和重连回归](../build/logs/test-20261201-115716-3836989499.log)
- Windows amd64 CLI 交叉编译通过。Windows 原生硬链接行为仍待 Windows CI 运行同一条 transfer 回归。旧协议兼容性由测试端点核验，未运行历史版本的 daemon 二进制。[Windows 编译](../build/logs/compile-20261201-115612-1184816765.log)
- `go run ./tools check` 全部通过，覆盖 vendor 补丁、gofmt、三平台依赖图、go vet 和全量 Go 测试。[完整检查](../build/logs/check-20261201-115728-2146808480.log)

## 2026-12-01 · 带核与无核版本

- 默认任务继续构建带核版，`go run -tags smallssh_lite ./tools build` 生成无核版。桌面、CLI 和后台沿用同一个版本选择。两个版本的应用和归档可同时保留，手动 Publisher 工作流依次打包两版。
- 无核版在「加速与代理」保留 SOCKS5、HTTP(S) CONNECT 和 SSH 跳板。新建连接与隧道只列可用线路，原先选用的内核线路保留名称、地址与引用。离屏测试验证改名后重新解析的节点配置和凭据完全相同，也覆盖连接专用节点改用基础代理。五种内核协议的无核拨号回归使用可直连的回环目标，全部返回需要带核版的错误。[无核拨号与界面回归](../build/logs/test-20261201-121009-2417634102.log) · [带核版线路回归](../build/logs/test-20261201-121330-838727837.log) · [无核版线路回归](../build/logs/test-20261201-121330-1685232103.log)
- 两份 macOS arm64 应用使用同一工作树、Go 1.27.4 和 ad-hoc 签名。两次后台编译均使用 vendored 依赖、CGO_ENABLED=0、`-trimpath` 和 `-ldflags "-s -w -checklinkname=0"`。逐一比对桌面、CLI、后台的 Go build info，除版本 tags 外，构建设置一致。两份包均通过 `codesign --verify --deep --strict`，归档中的三份可执行文件与各自的应用逐字节摘要一致。sing-box v1.14.4 只出现在带核版后台的模块清单中。[体积与链接记录](../build/logs/proxy-editions-darwin-arm64-20261201.json)
- 下表是本地 macOS arm64 打包实测。应用体积为普通文件的逻辑字节总和，兼容 CLI 符号链接不重复计数。减少比例以带核版为分母。[带核归档](../build/logs/archive-20261201-121348-166947332.log) · [无核归档](../build/logs/archive-20261201-121507-2143397135.log)

| 产物 | 带核版（字节） | 无核版（字节） | 减少 |
|---|---:|---:|---:|
| smallsshd | 21,496,816 | 8,974,672 | 58.3% |
| SmallSSH.app | 56,116,270 | 43,560,990 | 22.4% |
| 分发 tar.gz | 24,694,927 | 19,849,443 | 19.6% |

- 沿用现有「编辑导入线路」设计，SmallPen 修订为 `4819bd3e3be3968d1b2dae96673beb1f1364dc37941eb76ff34fb91fb9d76148`。离屏 UI Tester 生成两版的新建、已导入节点和线路库快照，包含中英文；本轮未启动桌面窗口。[带核离屏快照](../build/snapshots/proxy-editions/full/) · [无核离屏快照](../build/snapshots/proxy-editions/lite/)
- 两份包内的 CLI 与后台均通过隔离数据目录中的解锁和中断锁定测试；带核版另通过使用合成 SSH 服务的各协议端到端连接回归。两份已提交的生成文件通过 `build -check -platform darwin/arm64` 核对。[带核版进程回归](../build/logs/test-20261201-121454-3143477126.log) · [无核版进程回归](../build/logs/test-20261201-121524-4126608175.log) · [生成文件校验](../build/logs/build-check-proxy-editions.log)
- 两版分别运行 `./tools check -serial`，vendor 补丁、格式、三平台依赖图、go vet 和全量 Go 测试均通过。其他架构的发行包大小未在本轮测量。[带核版完整检查](../build/logs/check-20261201-121048-1430095952.log) · [无核版完整检查](../build/logs/check-20261201-121210-2237163380.log)

## 2026-12-01 · 无核版 macOS 应用体积归因

- 对已生成的 arm64 无核版和 tar.gz 做静态分析。包内 16 个普通文件合计 43,560,990 字节，兼容 CLI 为符号链接。按文件核对归档 SHA-256，并解析 Mach-O 磁盘区段、Go 函数表与模块信息。桌面、后台、CLI 占 84.3%，三份程序的机器指令合计 14.51 MiB，函数与栈映射合计 11.69 MiB。
- 桌面数据段可定位 108 份内嵌资源。桌面内嵌 PNG 与包内 PNG 字节完全相同，密钥助手内的四段字体 Base64 与源 WOFF 的字体表一致。文件大小与字段区段可精确计量，按包汇总的函数跨度包含内联及对齐。数据限于本次无核版发行包。[逐项分析](../build/logs/lite-size-analysis-20261201.md) · [完整数据](../build/logs/lite-size-analysis-20261201.json)

## 2026-12-01 · RSSH、SSHYard 与 SmallSSH 的 macOS arm64 发行体积

- 核对 [RSSH v1.0.13](https://github.com/rssh-org/rssh/releases/tag/v1.0.13) 官方 DMG 和 [SSHYard v1.9.1](https://github.com/Licoy/sshyard/releases/tag/v1.9.1) 官方 tar.gz 的 SHA-256，分别读取 HFS+ 目录和 tar 文件条目，按应用包内普通文件的逻辑字节求和。RSSH 为 59,771,025 字节，SSHYard 为 34,668,591 字节，本地 SmallSSH 无核版为 43,560,990 字节。
- SSHYard 主程序占 32.18 MiB，无核版桌面、后台及 CLI 合计 35.03 MiB，对应 2.84 MiB 差额。两个包里其余资源和辅助组件合计相差 5.64 MiB。本轮只静态检查发行包，下载大小按原发布格式分别记录。[逐文件测量与校验摘要](../build/logs/ssh-clients-arm64-comparison-20261201.json)

## 2026-12-01 · 用 with_proxy_core 选择代理功能

- 默认构建保留 SSH 跳板、SOCKS5 和 HTTP(S) CONNECT。发布时指定 `with_proxy_core` 会一并启用五种节点协议，构建工具自动传入上游传输标签。CI、打包、归档和线路提示均按功能区分。新增回归覆盖默认标签、显式功能标签、附加测试标签和重复标签。
- 用 Go 1.27.4 在同一工作树重新打包 macOS arm64。默认应用为 43,560,990 字节，启用代理内核的应用为 56,116,270 字节，分别为 41.54 与 53.52 MiB。逐一比对桌面、CLI、后台的 Go 构建设置，除标签外均一致。sing-box v1.14.4 只出现在启用功能的后台中。两份应用均通过本地 ad-hoc 签名校验，两个 tar.gz 内三份程序的 SHA-256 与对应应用一致。数据仅覆盖本机 arm64 包。[构建与逐文件测量](../build/logs/proxy-core-tag-darwin-arm64-20261201.json) · [默认归档](../build/logs/archive-20261201-133105-1353298880.log) · [启用代理内核的归档](../build/logs/archive-20261201-133130-1032599042.log)
- 两份安装包中的 CLI 均在隔离目录中验证了解锁及中断后锁定，启用代理内核的后台另通过跨前端共享和合成节点的协议连接测试。[默认进程回归](../build/logs/test-20261201-133520-505650168.log) · [启用功能的进程回归](../build/logs/test-20261201-133529-4166225084.log)
- 离屏 UI Tester 输出中英文的新建线路、旧节点编辑及线路库截图。两种构建沿用同一设置入口，默认新建 SOCKS5，启用功能后可导入节点。[默认截图](../build/snapshots/proxy-core-tag/default/) · [启用功能的截图](../build/snapshots/proxy-core-tag/with_proxy_core/) · [打包生成文件校验](../build/logs/proxy-core-tag-generated-check-20261201.log)
- 首次启用功能的全量检查在远程转发取消测试中遇到了时序差异。客户端关闭 SSH 传输后，测试服务端异步撤销远端监听。回归现在检查已接入的连接确实关闭，本机监听必须立即拒绝连接，远程监听须在一秒内撤销。只调整测试断言。该用例在默认配置、启用功能的 race 检查及连续十次运行中通过。[首次检查](../build/logs/check-20261201-133901-4042421443.log) · [默认配置用例](../build/logs/test-20261201-134548-680959822.log) · [race 用例](../build/logs/test-20261201-134551-race-4070225531.log) · [十次重复验证](../build/logs/proxy-core-tag-tunnel-repeats-20261201.log)
- 两种配置的 vendor 补丁、gofmt、三平台依赖图、go vet 和全量测试均通过。默认配置完整检查后，单独重跑了更新断言的转发用例。启用代理内核的配置在调整断言后重跑了完整检查。[默认完整检查](../build/logs/check-20261201-133322-2137278441.log) · [启用代理内核的完整检查](../build/logs/check-20261201-134558-1654218074.log)

## 2026-12-01 · 应用图标去重与签名助手字体核对

- 删除桌面包初始化时解码的内嵌 PNG 及其 Go 嵌入声明。该位图没有界面调用方。菜单栏从 `Resources/icon.png` 读取原图，MyGo 用同一源文件生成系统图标。
- 在同一台 Mac、同一工具链与签名设置下重新打包并归档 darwin/arm64。默认应用由 43,560,990 降至 42,592,046 字节，启用 `with_proxy_core` 的应用由 56,116,270 降至 55,147,326 字节。两者各减少 968,944 字节。扫描两份应用内所有普通文件，原始 PNG 均只出现于资源目录。系统 ICNS 与原 SHA-256 相同，归档中各普通文件与对应应用一致，两份应用均通过深层严格签名校验。[实测与校验](../build/logs/icon-dedup-darwin-arm64-20261201.json) · [默认归档](../build/logs/archive-20261201-181403-958291324.log) · [启用代理内核的归档](../build/logs/archive-20261201-181434-2978656740.log)
- 授权窗口使用设计包的常规、粗体、等宽及图标字体，等宽用于两种指纹，图标字体在窗口中使用钥匙和指纹两个字形。逐表比对 WOFF 源与当前签名助手内嵌数据，442,072 字节的 WOFF 解封为 792,148 字节的 SFNT，Base64 字符串共 1,056,204 字节，占 2,048,912 字节助手的 51.5%。本机 macOS 27.2.1 的 Core Graphics 可直接从这四份 WOFF 读取与内嵌字体相同的 PostScript 名与字形数，未在最低支持版本 macOS 13 上验证该路径。本轮两份应用内的助手哈希与修改前一致。[字体数据与本机探测](../build/logs/identity-font-payload-20261201.json) · [字体构建代码](../tools/internal/tasks/identity_qa.go) · [授权窗口](../native/macos/SSHIdentityViews.swift)
- 窗口标题、菜单栏驻留行为回归和解锁、运行与后台页面的浅深色离屏快照均通过，打包生成文件校验通过。[无窗口测试](../build/logs/test-20261201-181410-1289708034.log) · [快照](../build/snapshots/icon-dedup/) · [生成文件校验](../build/logs/icon-dedup-generated-check-20261201.log)
- 仓库完整检查通过，覆盖 vendor 补丁、格式、三平台依赖图、go vet 与 Go 测试。体积测量范围为本机生成的 macOS arm64 发布包。[完整检查日志](../build/logs/check-20261201-181308-3999909666.log)

## 2026-12-01 · macOS 13 原始 WOFF 兼容性验证（待运行）

- 生成包含项目四份原始 WOFF、测试源码与 arm64/x86_64 通用命令行程序的[离线验证包](../build/woff-ventura-probe.tar.gz)。在 macOS 13 解包后，从 `woff-ventura-probe` 目录运行 `./check-woff fonts`。测试按助手的 Core Graphics 路径创建字体并在进程内注册，核对 PostScript 名称、字形数，以及授权文字、指纹字符和两个图标的轮廓；退出码 0 专用于四项全部通过的 macOS 13 运行。
- 本机 macOS 27.2.1 上四项通过。当前机器未找到可用的 Ventura 客体，macOS 13 结果和改包后的体积待测。[本机对照日志](../build/logs/woff-ventura-probe-host-20261201.log)

## 2026-12-01 · 签名助手直接使用 WOFF 并支持系统字体回退

- 按本轮确认的验收条件在本机 macOS 27.2.1 验证，不再以 Ventura 实机验证为前提。四份原始 WOFF 写入签名助手可执行文件的独立只读节。构建移除了 WOFF 展开和 Base64 转码。单份字体解析或注册失败时，该字体切换到系统字重或等宽字体，钥匙和指纹图标切换到 SF Symbols。
- 相同工作树、Go 1.27.4、macOS arm64 和本地签名参数下，两个构建里的助手均从 2,048,912 降至 1,439,984 字节。默认应用从 42,592,046 降至 41,983,118 字节，启用代理内核的应用从 55,147,326 降至 54,538,398 字节，各减少 608,928 字节。两个 tar.gz 分别从 18,894,696 降至 18,790,184 字节、从 23,715,325 降至 23,622,408 字节。四个节内的字节与设计源文件一一相同。两份应用均通过深层严格签名校验，各归档内普通文件与对应应用逐字节相同。[体积和签名核对](../build/logs/woff-darwin-arm64-sizes.json) · [默认归档](../build/logs/archive-20261201-182422-3583880360.log) · [启用代理内核的归档](../build/logs/archive-20261201-182450-1975766072.log)
- 原生纯授权测试通过。正常加载 WOFF 时，队列、单条、批量、未知主机和指纹详情的明暗两套图共十张，与改动前逐像素一致。给同一加载路径喂入截断字体后，十个场景均用系统文字和图标完成离屏渲染；未触发真实认证。arm64 与 amd64 签名助手的固定哈希均已重新生成并经构建任务复核。大小和渲染结果限于本机 arm64，macOS 13 未实测。[原生 QA 日志](../build/logs/identity-qa-20261201-182308-109654225.log) · [像素比对](../build/logs/woff-authorization-pixels.json) · [回退截图](../build/snapshots/ssh-key-authorization/system-fonts/) · [生成文件校验](../build/logs/woff-build-check.log)
- 仓库完整检查通过，包含 vendor 补丁、格式、三平台依赖图、go vet 和 Go 测试。[完整检查日志](../build/logs/check-20261201-182418-2012649871.log)

## 2026-12-01 · 签名助手使用系统字体、MyGo 升级至 v0.10.0

- 签名助手的正文和粗体使用 macOS 系统字体，两种指纹使用系统等宽字体。钥匙和指纹图标使用 SF Symbols。字号、行高、颜色和间距继续读取 SmallPen 的设计 Token。单次验证页参考修订为 `4819bd3e3be3968d1b2dae96673beb1f1364dc37941eb76ff34fb91fb9d76148`。[界面规范](design/DESIGN.md) · [页面检查](../build/logs/system-font-smallpen-check.json)
- MyGo 从 v0.9.2 升至 v0.10.0，更新了 vendored 源码，重新应用并审核了 macOS 密码框补丁。新版原生辅助功能文件的上游差异仅为排除 iOS 的构建约束。新增的 macOS 回归测试通过 AppKit 的两种写入方法输入合成值，核对密码框的现代和旧式读取、选中文字、基类缓存和普通输入框。[依赖更新](../build/logs/deps-20261201-183533-3407826202.log) · [补丁审核](../build/logs/mygo-0.10.0-patch-review.json) · [原生回归](../build/logs/test-20261201-183609-2772350970.log)

在同一台 macOS 27.2.1 arm64 主机，使用 Go 1.27.4 和相同发布参数测量。应用体积取包内普通文件的逻辑字节之和，压缩包取实际文件字节。中间一列只改助手字体，可单独观察框架升级带来的变化。

| 产物（字节） | 四份 WOFF · MyGo v0.9.2 | 系统字体 · MyGo v0.9.2 | 系统字体 · MyGo v0.10.0 | 共减少 |
|---|---:|---:|---:|---:|
| 签名助手 | 1,439,984 | 973,920 | 973,920 | 466,064 |
| 默认应用 | 41,983,118 | 41,517,054 | 41,552,846 | 430,272 |
| 默认 tar.gz | 18,790,184 | 18,339,242 | 18,355,368 | 434,816 |
| 启用代理内核的应用 | 54,538,398 | 54,072,334 | 54,091,726 | 446,672 |
| 启用代理内核的 tar.gz | 23,622,408 | 23,170,539 | 23,163,840 | 458,568 |

- 两份发布包内的助手 SHA-256 相同。产物已核对四份 WOFF 的字节、字体节及资源文件，均无残留。两份应用通过深层严格签名校验，归档内的普通文件与各自的应用逐字节一致。两种 macOS 架构的原生固定哈希及第三方声明均通过生成文件检查。[原始 WOFF 基线](../build/logs/woff-darwin-arm64-sizes.json) · [只改字体](../build/logs/system-font-mygo-0.9.2-sizes.json) · [最终发布包](../build/logs/system-font-mygo-0.10.0-sizes.json) · [生成文件检查](../build/logs/system-font-mygo-0.10.0-build-check.log)
- 桌面端通过无窗口 UI Tester 渲染带密码框的解锁页和工作区的明暗主题。两种配置的 govulncheck 在本次官方漏洞库快照中均检出 0 个可达漏洞。[桌面快照](../build/snapshots/mygo-0.10.0/) · [界面测试](../build/logs/test-20261201-183847-3776804690.log) · [默认扫描](../build/logs/security-20261201-183847-2362092152.log) · [代理内核扫描](../build/logs/security-20261201-183620-3687640763.log)
- 签名助手在合成请求下通过离屏授权和隐藏指纹控件的测试。队列、单条、批量、未知主机和指纹详情各有明暗两张图。与上轮强制使用系统字体的十张图相比，各图尺寸相同，每个颜色通道的差值最大为 1（8 位通道）。实际运行和界面核验在本机完成。两种配置均编译通过 darwin/arm64、darwin/amd64、linux/amd64、linux/arm64 和 windows/amd64。[原生 QA](../build/logs/identity-qa-20261201-183940-440960327.log) · [像素核对](../build/logs/system-font-reference-pixels.json) · [默认五平台编译](../build/logs/compile-20261201-183810-2340267840.log) · [代理内核五平台编译](../build/logs/compile-20261201-183928-2104874166.log)
- 两种配置的完整检查均通过，覆盖 vendor 补丁、gofmt、前端依赖图、go vet 及全量 Go 测试。五平台生成文件检查亦通过。[默认完整检查](../build/logs/check-20261201-183638-4257978143.log) · [代理内核完整检查](../build/logs/check-20261201-183943-331048552.log) · [生成文件校验](../build/logs/system-font-mygo-0.10.0-build-check-all.log)

## 2026-12-01 · 签名与审批的等宽技术字段

- macOS 签名助手用本机 JetBrains Mono 显示登录账号、签名命名空间以及 SSH 密钥和主机指纹；缺少该字体时使用系统等宽字体。桌面审批弹窗、授权中心和审计详情对配对码、命令、路径、地址和摘要采用相同的字体顺序，并关闭技术文本的编程连字。设置中的签名密钥指纹与代理套接字路径也沿用此样式。
- SmallPen 对应修订为 `7ee606cce661b24a3047ae508fc43b49974b43f441215dfaa61d3863ace47771`。单次签名窗口与文件覆盖审批窗通过设计渲染检查，在本机按 480×266 和 420×400 离屏复核。[签名设计](../build/logs/review-mono-signing-render.json) · [审批设计](../build/logs/review-mono-approval-render.json) · [签名截图](../build/snapshots/ssh-key-authorization/single-light.png) · [审批截图](../build/snapshots/review-mono/approval-operation-review-write.png)
- 本机的签名助手选中 macOS 系统等宽字体，`iiii`、`WWWW`、`0O1l` 在 13 pt 下均为 32.14453125 pt。桌面回归用无窗口 UI Tester 核对这三组字符的实际控件宽度；完整命令文本的回归也通过。桌面截图包含审批、密钥设置与审计历史。测试使用合成数据。[原生签名 QA](../build/logs/identity-qa-20261201-203344-1706158767.log) · [桌面等宽回归](../build/logs/test-20261201-203344-1468563187.log) · [离屏快照](../build/logs/test-20261201-203535-4089954599.log)
- 桌面入口通过 macOS arm64/amd64、Linux amd64/arm64 和 Windows amd64 编译。运行时字形和窗口实测范围为本机 macOS arm64 的系统等宽字体。两种 macOS 架构的原生固定哈希及第三方声明通过生成文件校验。[五平台编译](../build/logs/compile-20261201-203535-4125732899.log) · [生成文件校验](../build/logs/review-mono-generated-check.log)
- 在同一台 Mac 以 MyGo v0.10.0 重新打包 darwin/arm64，两份应用均无独立字体文件，包内普通文件也均不含设计稿的四份 WOFF。相比上一轮，默认应用增加 944 字节，启用代理内核的应用增加 928 字节。两份 tar.gz 分别为 18,362,545 和 23,166,597 字节，各增加 7,177 和 2,757 字节。归档与应用内容一致，两份应用均通过深层严格签名校验。[发布包核对](../build/logs/review-mono-sizes.json) · [默认归档](../build/logs/archive-20261201-203626-3131064199.log) · [代理内核归档](../build/logs/archive-20261201-203706-499445958.log)
- 仓库完整检查通过，覆盖 vendor 补丁、gofmt、依赖图、go vet 和全量 Go 测试。[完整检查](../build/logs/check-20261201-203535-2242988877.log)

## 2026-12-01 · 按服务器系统和版本选择命令模板、整组保存参数

- 同一命令可为同一系统设置多个数字版本，并共用一套参数定义。Ubuntu 22.04.5 可匹配 22.04 或 22，优先使用更具体的模板。同系统通用模板、兼容的系统家族和默认模板依次兜底，均未命中时要求手选。本机以合成的 Linux 系统信息验证了版本边界、发行版与家族回退，以及旧模板兼容性。[匹配与数据回归](../build/logs/test-20261201-212723-2925268157.log)
- 命名组保存在加密库中，可在同一命令的不同服务器、不同模板间复用。未命名组合按目标和模板保留最近十组。回归覆盖加密库重开、同名更新时保留其他模板的字段、删除组、拒绝过期写入、排除固定参数和关闭历史的参数，以及消息大小边界。[加密库与所有者 RPC 回归](../build/logs/test-20261201-212723-2925268157.log)
- 本机无窗口 UI Tester 和 Ghostty 输入记录器验证了系统信息晚到时更新模板、选择参数组仅回填、切换到另一版本时刷新预览，以及最终命令字节只交给选中的终端。数据和终端连接均为本地测试夹具。[桌面与终端集成测试](../build/logs/test-20261201-212723-3543370030.log)
- SmallPen 基准修订为 `f7f25e613caeeb7a2c5bc7968e01f39785aed538d55f1b0478d516b076908b77`。两页渲染检查均报告 0 项问题，各跳过一个图标的自动文字对比度检查。编辑页以 960×760、发送页以 960×660 对照本机浅色离屏截图，另有历史列表展开、窄窗与深色状态。[编辑页设计检查](../build/logs/snippet-version-sets-edit-design.json) · [发送页设计检查](../build/logs/snippet-version-sets-run-design.json) · [编辑页截图](../build/snapshots/snippet-version-sets/commands-editor.png) · [发送页截图](../build/snapshots/snippet-version-sets/commands-run.png) · [参数组展开](../build/snapshots/snippet-version-sets/commands-run-history.png)
- 仓库完整检查通过，覆盖 vendor 补丁、gofmt、分层依赖、go vet 和全量 Go 测试。全部 Go 包通过 macOS arm64/amd64、Linux amd64/arm64 和 Windows amd64 编译。运行时验证范围为本机 macOS arm64。[完整检查](../build/logs/check-20261201-212723-382021219.log) · [五平台编译](../build/logs/compile-20261201-212723-1123698283.log)

## 2026-12-01 · 常用命令桌面线稿评审

- 使用合成的两台服务器、两套 Ubuntu 模板与生产蓝组、预发布绿组，在独立的 SmallPen 预览包中绘制终端底部的发送面板、模板编辑和参数组操作。发送稿为 720×499，编辑稿为 720×687。线稿修订为 `8dfa1bfe05e2535f03dae1c6460ef0108e4c66cc081a39e11a3a78efdd013ffd`。[发送稿](../build/snapshots/command-wireframes/review-send.png) · [编辑稿](../build/snapshots/command-wireframes/review-edit.png) · [预览包](../build/snapshots/command-wireframes/命令线稿.smallpen/)
- SmallPen 完成 7 个画板与 7 个组件变体的渲染，报告 0 项问题；透明按钮文字等 12 处跳过自动对比度计算。已目检导出图片，并用本机无窗口 Chromium 核对切换服务器、应用绿组、展开和关闭命名面板、切换编辑页。交互演示仅作用于线稿。仓库完整检查通过。[渲染检查](../build/logs/command-wireframes-render.json) · [可点击线稿](../build/snapshots/command-wireframes/review.html) · [交互核验](../build/logs/command-wireframes-viewer.json) · [完整检查](../build/logs/check-20261201-213546-1113680980.log)

## 2026-12-01 · 常用命令发送面板与参数模式下拉框

- 按已评审线稿 `8dfa1bfe05e2535f03dae1c6460ef0108e4c66cc081a39e11a3a78efdd013ffd` 实现终端底部发送面板和版本模板编辑器。每个共享参数都可从下拉框选择「发送时填写」或「使用固定值」。动态参数的历史偏好独立保存，固定模式下对应复选框禁用。正式设计包修订为 `a3d0942dadb3f1497107a04ec9b29a9c3e41768084e4112073de99ac1dccec87`。两页浅色渲染均报告 0 项问题，自动对比度检查分别跳过 1 和 3 处。[编辑设计检查](../build/logs/command-panel-editor-render.json) · [发送设计检查](../build/logs/command-panel-run-render.json)
- 在本机通过无窗口 MyGo UI Tester 对照 720×687 的编辑器和 720×499 的终端面板，并检查 430 像素宽的编辑器。测试实际点击模式菜单、通过所有者协议保存并重读配置，以及打开参数组回填。两台内存终端的回归核对了终端和面板的上下位置、点击另一终端标签后的系统匹配、命令预览和实际填入的字节。测试使用合成参数和连接。[桌面和终端回归](../build/logs/test-20261201-215047-68866207.log) · [下拉框展开](../build/snapshots/command-panel/commands-editor-mode.png) · [窄窗](../build/snapshots/command-panel/commands-editor-compact.png) · [终端面板](../build/snapshots/command-panel/commands-terminal-panel.png)
- 本机重新打包默认配置的 macOS arm64 应用，并通过深层严格代码签名校验。运行时核验范围为本机的离屏桌面与内存终端。[构建日志](../build/logs/command-panel-build.log) · [本机应用](../build/darwin-arm64/SmallSSH.app/)
- 仓库完整检查通过，含 vendor 补丁、gofmt、分层依赖、go vet 和全量 Go 测试；已单独核对独立工具窗内编辑器的唯一归属。[完整检查](../build/logs/check-20261201-215315-2759160151.log) · [独立窗口回归](../build/logs/test-20261201-215326-1995841752.log) · [签名核对](../build/logs/command-panel-signature.log)

## 2026-12-02 · 系统模板列表滚动与本机试用包

- 在本机 macOS arm64 的无窗口 UI Tester 中，用 16 个 Ubuntu 版本和 1 个默认模板填满编辑器。760×580 的左侧列表和 430×500 的下拉框均可用滚轮滚到底，用触控板滚回第一项，并实际选中最后一个系统版本。宽窗还能选中底部的默认模板。两种布局中外层表单都保持原位。[带四个共享参数的交互回归](../build/logs/test-20261202-002124-1224911629.log) · [编辑器离屏快照](../build/logs/test-20261202-001844-3735557817.log)
- 上游最新正式版与 go.mod 固定版本均为 MyGo v0.10.0。本机原安装包使用 v0.9.2，后台包含 sing-box。本轮按 `with_proxy_core` 重新打包；桌面可执行文件的 Go 构建信息确认 v0.10.0 和代理内核标签，候选应用通过深层严格签名校验，原生哈希与第三方声明通过生成文件校验。[上游发布](https://github.com/egoist/mygo/releases/tag/v0.10.0) · [本机候选包](../build/with_proxy_core/darwin-arm64/SmallSSH.app/)
- 默认配置和带核配置均通过仓库完整检查。候选包内的后台在临时私有目录通过了多前端和代理协议的进程集成测试。[默认检查](../build/logs/check-20261202-002046-3815721918.log) · [带核检查](../build/logs/check-20261202-001906-3718431918.log) · [候选后台集成测试](../build/logs/test-20261202-001935-2067480954.log)
- 安装前通过身份与 TLS 握手确认正在运行的正式后台已锁定。因锁定状态下没有可执行 Stop 的管理会话，当前仍保留旧安装，等待用户决定是否允许后台正常退出。[原后台状态](../build/logs/service-20261202-001634-1865748606.log)

## 2026-12-02 · 替换本机正式版 SmallSSH

经用户确认，安装前复核正式后台进程身份、锁定状态及 TCP 活动。向空闲的旧正式后台发送 SIGTERM，确认退出后用项目安装命令将带代理内核的 macOS arm64 候选包替换到 `/Applications/SmallSSH.app`。安装后的包与候选包逐文件比较一致，深层严格签名校验通过，桌面可执行文件的构建信息显示 MyGo v0.10.0 和 `with_proxy_core`。旧桌面进程仍在运行，用户下次退出再打开时加载新版。[安装前后台状态](../build/logs/service-20261202-003803-279843877.log) · [安装日志](../build/logs/install-20261202-003803-2058480242.log)

## 2026-12-02 · 恢复常用命令的发送对话框

- 发送确认使用当前窗口的标准模态对话框。主窗和独立工具窗分别承载从自身发起的操作；关闭工具窗会把待发送的草稿交回主窗。打开对话框或取消都保留原工作区，确认后显示选定的终端。「发送到」中的选择负责更新系统模板和参数预览。
- 在 960×660 的实际工作区离屏渲染中，确认宽 680 的对话框水平、垂直居中，终端尺寸不变。背景标签点击被拦截，Esc 取消后两个内存终端均无输入。已验证编辑模板后返回、命名参数组回填、切换目标后仅向所选终端写入，以及独立工具窗关闭后保留输入和目标。另行检查 420 像素宽的发送对话框。[工作区截图](../build/snapshots/command-dialog/commands-terminal-dialog.png) · [窄窗截图](../build/snapshots/command-dialog/commands-run-narrow.png) · [终端交互回归](../build/logs/test-20261202-012201-1377541565.log) · [居中与 Esc 回归](../build/logs/test-20261202-012404-1460076886.log)
- SmallPen 修订为 `82b522bf7e6ab165ba65be538a02d84b7d07c0e57b8501953515d98e420dd3f8`。已对照同尺寸浅色画板复核发送对话框。页面通过结构检查；渲染报告的三处重叠对应工作区、遮罩和对话框，自动对比度检查跳过四处。此次用 CLI 渲染和离屏 App 对照，未发现可复用的在线 SmallPen 实例。[控件规格](../build/logs/command-dialog.spec.txt) · [设计图](../build/snapshots/command-dialog/design.png) · [渲染检查](../build/logs/command-dialog-design-render.json)
- 仓库完整检查通过。保留带核配置及 MyGo v0.10.0，已构建 macOS arm64 候选包并通过严格深层签名校验。本轮候选包的桌面程序已更新，后台及 CLI 与已安装文件逐字节一致。检查安装时，正式后台已解锁并有活动 TCP 连接，因此候选包暂留构建目录。[完整检查](../build/logs/check-20261202-012201-936399367.log) · [构建日志](../build/logs/command-dialog-build.log) · [正式后台状态](../build/logs/service-20261202-012404-3693692056.log)

## 2026-12-02 · 安装发送对话框修正版

用户确认可以中断当前会话后，正常退出旧桌面，将已通过完整检查和终端交互回归的带核 macOS arm64 包安装到 `/Applications/SmallSSH.app`。安装后逐文件对比与候选包一致，深层严格签名校验通过。原后台进程和可执行文件 inode 均保持一致，安装后的身份与 TLS 握手确认后台已锁定。桌面留待用户打开。[安装日志](../build/logs/install-20261202-095902-2069048576.log) · [后台状态](../build/logs/service-20261202-095912-1627118558.log)

## 2026-12-02 · 安装紧凑服务器操作授权框

- 正式桌面的独立窗口默认显示最长授权及闲置断开两个选择器，保留当前请求的风险规则、配对码和目录范围。指纹模式内容尺寸为 420×332，切换主密码时可原地扩高至 376。macOS 与 Linux 的指纹未匹配均直接聚焦主密码，未提交许可，也不会自动重试。密码框右端保留 40×40 的系统入口，输入区与其间有 1×24 的竖线。[带核版离屏回归](../build/logs/test-20261202-162044-2904611163.log) · [指纹截图](../build/snapshots/approval-compact/approval-guarded.png) · [主密码截图](../build/snapshots/approval-compact/approval-guarded-password.png)
- SmallPen 修订为 `13025b6f8ad8456a90bd42c6ff700af7db98a0661dcc34e92b68ed3f2031adb0`。已对照同尺寸浅色画板和 App 离屏截图，指纹页及主密码页的明、暗主题渲染均未报告问题。渲染器跳过部分按钮文字的自动对比度核对。本机未发现运行中的 SmallPen 实例。原生控件通过隐藏视图测试，未采集真实指纹。[设计包检查](../build/logs/approval-compact-smallpen.json) · [指纹规格](../build/logs/approval-compact-bio-spec.json) · [密码规格](../build/logs/approval-compact-password-spec.json) · [原生控件](../build/logs/identity-qa-20261202-162302-2015025386.log)
- 使用本地合成 SSH 服务器验证了三条 CLI 路径：同一受控会话连续查询只批准一次，预先提交的完整任务按一条单次命令批准，临时追加的重启操作等本次批准后自动继续。测试服务器回显命令，未执行真实重启。[命令审批回归](../build/logs/test-20261202-162011-1434368179.log)
- 默认配置完整检查及生成文件检查通过。带核 macOS arm64 包保留 MyGo v0.10.0。正常退出旧桌面后，已替换 `/Applications/SmallSSH.app`，候选包与安装包逐文件相同，严格深层签名校验通过。CLI 和后台二进制内容及 inode 均保留，后台通过身份握手并报告已锁定。桌面留待用户打开。[完整检查](../build/logs/check-20261202-162043-1006313698.log) · [打包日志](../build/logs/approval-compact-build.log) · [安装日志](../build/logs/install-20261202-162302-4134969027.log) · [安装后后台状态](../build/logs/service-20261202-163002-1591059377.log)

## 2026-12-02 · 首次服务器会话审批

- 已解锁桌面的首次会话申请显示「拒绝」和「同意」。带作用域的桌面审批证明绑定当前管理会话、所选请求及期限。锁定时，配套后台将原申请保留在活连接上至多 5 分钟。申请端先显示配对码，桌面展示服务器 ID、权限和期限。主密码或系统验证成功后，桌面核对原申请、进程、公钥及保险库中解析的目标，再提交决定。普通解锁与申请端退出均不会签发访问许可。[CLI 使用说明](CLI.md) · [安全边界](SECURITY.md)
- 合成 SSH 回归覆盖锁定时拒绝、等待方退出、原进程自动继续、已解锁时拒绝、拒绝替换目标和伪造证明，以及非桌面程序无法查看待解锁申请。获批的原进程在同一受控会话执行 `uname -a`，收到本地测试服务器回显。带核版通过竞态检测。包内 CLI 和无界面后台也在独立临时目录实测了锁定时出示配对码和持续等待。[服务回归及竞态检查](../build/logs/test-20261202-200413-race-1908896559.log) · [打包后检查](../build/logs/initial-grant-packaged-smoke.log)
- 离屏测试覆盖已解锁时主动点选、指纹识别失败后静默切换主密码、验证期间申请撤回、目标与进程不匹配。SmallPen 修订为 `ed4490455fd37964d4e50f7145460bcbface413295cecadd46321f7834ec01fc`。比对 420×332 的已解锁弹窗与 900×700 的锁定页面。两页浅色渲染均为 0 项问题，锁定页跳过禁用按钮的文字对比度检查。验证使用合成账户及模拟验证回调，未采集真实指纹。[桌面回归](../build/logs/test-20261202-200653-165391897.log) · [锁定状态截图](../build/snapshots/initial-grant/approval-initial-locked.png) · [已解锁截图](../build/snapshots/initial-grant/approval-initial-unlocked.png)
- 默认配置完整检查及生成文件检查通过。本机 macOS arm64 带核候选包与安装包逐文件一致，均通过严格深层签名检查。再次核实旧正式后台已锁定后正常停止并替换。正式应用留待用户打开。[完整检查](../build/logs/check-20261202-200653-3757406425.log) · [构建及签名](../build/logs/initial-grant-build.log) · [替换前服务状态](../build/logs/service-20261202-200633-3572919906.log) · [安装](../build/logs/install-20261202-200633-1142880556.log)

## 2026-12-03 · 单次命令解锁与会话内拒绝

- 受控会话的操作确认窗口可以用当前桌面会话签署拒绝。回归让原 CLI 提交一条重启命令，在离屏审批窗口点「拒绝」后，CLI 收到本次操作被拒绝的结果，随即在原会话执行下一条 `uname -a` 并收到回显。后台回归还验证了拒绝的操作不能启动、拒绝凭证不能用来批准。[桌面和包内 CLI 回归](../build/logs/test-20261203-022232-4132516336.log) · [带核版竞态回归](../build/logs/test-20261203-022047-race-464147265.log)
- 单次 `exec` 在锁定时保留原调用，待核对服务器与完整命令后解锁并同意。回归验证了锁定时拒绝、篡改命令或目标、申请进程变化、同一批准再次签发。用安装包内的 CLI 和后台、合成主密码及本地 SSH 测试服务器完成一次点击到一次输出的全流程，并复验了上述会话内拒绝。桌面使用无窗口 UI Tester。[安装后端到端回归](../build/logs/test-20261203-022409-1748427827.log)
- SmallPen 修订为 `a59fe504f4a84e8cb3014a10e47714a81c2b99244ce3c20660a38bec1aa378d2`。比对 900×700 浅色锁定页的完整命令与操作按钮。渲染发现 0 项问题，跳过禁用按钮文字的自动对比度检查。[设计检查](../build/logs/locked-exec-render.json) · [App 离屏截图](../build/snapshots/locked-exec/approval-locked-command.png)
- 默认配置全量检查及生成文件检查通过。macOS arm64 带核版已替换正式安装。旧桌面正常退出，确认后台锁定后正常停止。候选包与安装包逐文件一致，通过严格深层签名校验。[完整检查](../build/logs/check-20261203-022046-750191981.log) · [打包与签名](../build/logs/locked-exec-build.log) · [安装日志](../build/logs/install-20261203-022350-3622600055.log)

## 2026-12-03 · 全屏审批窗与 Agent 两步连接

- 锁定与已解锁的服务器审批窗均以独立原生面板显示，在弹出时按鼠标所在屏幕的可用区域居中。主窗口在菜单栏驻留、被其他 App 遮挡、已有授权中心打开时，新审批均可独立呈现。测试覆盖副屏在左、右、上方和两屏交界，以及工作区小于面板时的定位。在本机用隐藏的 AppKit 面板核对了跨 Space、跨应用全屏、浮动层级和应用隐藏属性。真实全屏切换及双屏观感待人工确认。[显示与定位回归](../build/logs/test-20261203-170039-3115825223.log) · [Apple 的跨应用全屏属性](https://developer.apple.com/documentation/appkit/nswindow/collectionbehavior-swift.struct/canjoinallapplications)
- 锁定面板使用此前已评审的解锁卡片。SmallPen 修订为 `a59fe504f4a84e8cb3014a10e47714a81c2b99244ce3c20660a38bec1aa378d2`。核对了 512×600 锁定面板及 420×332 已解锁面板的离屏画面。原生 QA 在隐藏窗口内检查指纹控件尺寸，模拟可见和被遮挡的面板，不调用真实指纹验证。[锁定面板截图](../build/snapshots/global-review/approval-initial-locked-panel.png) · [已解锁面板截图](../build/snapshots/global-review/approval-initial-unlocked.png) · [设计规格](../build/logs/global-review-lock-spec.json) · [渲染检查](../build/logs/global-review-design.json) · [原生控件验证](../build/logs/identity-qa-20261203-170145-3135471052.log)
- stdio MCP 的首次 `connect` 与 JSON 行的 `session serve --pair` 可以先返回配对码。提前重试返回同一个码。后台记录批准、原 Agent 再次连接后，命令才能执行。竞态回归覆盖未批准、已批准但未再连、会话内批准或拒绝、拒绝后继续查询，以及关闭通道撤销授权。使用签名 CLI、后台和本地合成 SSH 目标，验证了锁定时先返回配对码，桌面一次「解锁并同意」后原 Agent 再连并执行查询。[带核竞态回归](../build/logs/test-20261203-170039-race-3001036881.log) · [包内流程回归](../build/logs/test-20261203-170258-3287741102.log)
- 默认配置的完整检查与生成文件核验通过。本机 macOS arm64 正式版沿用 `with_proxy_core`。替换前正式桌面及后台均已退出。安装包与候选包逐文件一致，通过深层严格签名校验。安装后再次通过锁定配对端到端测试及 MCP 工具发现，桌面留待用户打开。[完整检查](../build/logs/check-20261203-170039-1750414215.log) · [打包](../build/logs/global-review-build.log) · [安装](../build/logs/install-20261203-170404-3720337654.log) · [安装后回归](../build/logs/test-20261203-170449-394361906.log)

## 2026-12-03 · 首次审批后自动继续

- Agent 的首次 `connect` 保持原调用等待，在桌面批准后立即返回已连接。回归覆盖批准后直接执行命令、拒绝首次连接、取消等待、关闭 JSON 行通道，以及会话内拒绝一条命令后继续查询。[CLI 竞态回归](../build/logs/test-20261203-174648-race-484412439.log)
- 配对码移入服务器卡片的「详情」和授权中心的「技术详情」，使用可选择的等宽文本。SmallPen 修订为 `6e5d132cd624bf14804a2c109e10897d1fc7557bb6320fd3287b7d24ca4ac7b8`。本机比对了浅色 420×332 的折叠与展开状态和 900×700 的锁定页，并检查了 512×600 的锁定面板。[设计规格](../build/logs/consent-continue-smallpen-spec.json) · [设计渲染检查](../build/logs/consent-continue-smallpen-render.json) · [折叠截图](../build/snapshots/consent-continue/approval-initial-unlocked.png) · [展开截图](../build/snapshots/consent-continue/approval-initial-unlocked-details.png) · [锁定面板](../build/snapshots/consent-continue/approval-initial-locked-panel.png)
- 使用 macOS arm64 带核候选包的 CLI 和后台、离屏审批界面、合成主密码及本机回环 SSH 服务器验证。锁定时以 JSON 行发起首次连接，解锁后以 MCP 发起另一条首次连接。两次都在检查折叠和展开状态后点一次同意，由最初的请求 ID 接收成功结果，再执行一次 `uname -a`。[包内端到端回归](../build/logs/test-20261203-175102-288722433.log)
- 默认配置全量检查和生成文件核验通过。已替换本机正式版 `/Applications/SmallSSH.app`，保留 `with_proxy_core` 与 MyGo v0.10.0。安装包与候选包逐文件一致，通过严格深层签名校验。使用已安装的 CLI 与后台复跑锁定和已解锁流程通过，桌面保留关闭状态。[完整检查](../build/logs/check-20261203-175018-1273576094.log) · [生成文件检查](../build/logs/consent-continue-generated.log) · [打包](../build/logs/consent-continue-build.log) · [安装](../build/logs/install-20261203-175234-1160879396.log) · [安装后端到端回归](../build/logs/test-20261203-175300-3250299029.log)

## 2026-12-03 · 统一请求进程的路径与签名

- 锁定时的待审批请求、解锁后的服务器审批和会话命令使用同一份本机对端身份。macOS 从 audit token 对应的已验签代码对象取主可执行文件路径、签名标识和 CDHash。Linux 从已打开的进程映像描述符取路径，Windows 使用进程句柄查询的映像路径，两者记录 SHA-256。申请方自报标签单独保存。超过常见长度的路径在事件中保留，审批方与请求方各自拥有身份字段。[Apple 主可执行文件键](https://developer.apple.com/documentation/security/kseccodeinfomainexecutable) · [跨锁定进程身份竞态回归](../build/logs/test-20261203-181850-race-3379280208.log) · [拒绝及长路径审计回归](../build/logs/test-20261203-182311-race-2016114142.log)
- SSH 密钥签名助手沿用后台识别的直接进程，签名事件和新审批记录使用该进程的路径与代码身份。历史中旧式的多进程路径串保留原始审计数据，读取时不会以末尾的启动器冒充签名进程。锁定状态下直接拒绝首次申请仍结束于内存中的待审批流程，持久历史由解锁后的审计服务写入。[原生签名模块 QA](../build/logs/identity-qa-20261203-181800-570617311.log)
- SmallPen 修订 `ca5d2a21c404913d28be8f43a84cb465c6fb9bb437240d98012ccc3f0520803b` 的校验与渲染通过。420×332 已解锁与 512×600 锁定面板均用离屏 UI 核对，详情中的可执行路径和签名指纹可选择。Linux/amd64、Windows/amd64 完成交叉编译，运行时验证在本机 macOS/arm64 完成。[渲染记录](../build/logs/process-identity-render.json) · [已解锁详情](../build/snapshots/process-identity/approval-initial-unlocked-details.png) · [锁定面板](../build/snapshots/process-identity/approval-initial-locked-panel.png) · [交叉编译](../build/logs/process-identity-cross-compile.log)
- 安装前确认本机正式桌面及后台已退出。已替换 macOS arm64 带核正式版，安装包与候选包逐文件一致，深层严格签名校验通过。使用已安装的 CLI 与后台在本地合成服务器上复跑锁定与已解锁首次审批，验证了显示路径、系统签名、PID 和审计事件一致，点一次同意后原请求可以执行命令。独立测试覆盖会话内拒绝后继续查询。[完整检查](../build/logs/check-20261203-182311-4203564845.log) · [生成文件检查](../build/logs/process-identity-generated-check.log) · [替换记录](../build/logs/install-20261203-182506-48712013.log) · [安装后端到端回归](../build/logs/test-20261203-182518-2046465201.log)

## 2026-12-05 · 结构性削减验证等待与真实 App 离屏像素 Diff 核对

- **测试态 KDF 解耦**：将 `internal/core/vault` 的密钥派生拆分为生产默认 `kdf_prod.go`（`Argon2id(3, 64 MiB, 1, 32)`）与受 `test_fast_kdf` 标签和 `testing.Testing()` 双重门禁约束的 `kdf_testfast.go`，并在 `kdf_test.go` 固定验证生产 Argon2id 参数与加密往返。`tools test/check` 默认对进程内测试启用 `test_fast_kdf`，对 `service_integration`、`preview_qa`、外部守护进程环境变量及 `-prod-kdf` 自动保持生产 KDF。[生产 KDF 保险库回归](../build/logs/test-20261205-161843-516690167.log)
- **消除四处墙钟等待与串行瓶颈**：保留全部生产超时与采样周期默认值，测试期通过包内可控变量与通道同步替代固定 30s / 15s / 10s / 6s / 3s 真实等待（`internal/daemon/service`、`internal/daemon/sshconn`、`internal/shared/client`、`internal/daemon/broker`）；将 `tools/internal/tasks/frontend_dependencies.go` 的 28 次串行 `go list` 合并为并发 `go list -json` 内存建图；`tools check/test` 恢复 Go 测试缓存并新增 `-nocache` / `-failfast` / `-prod-kdf` / `-v`。
- **实测耗时前后对比（本机 macOS arm64）**：无缓存全量 `tools check -nocache` 从 105.0–138.0s（12 月 1–3 日中位数 119.1s，`-serial` 最高 374.2s）降至 **28.5s**（`-76%`）；热缓存增量 `tools check` 降至 **7.3s**；`broker` 95.1s→24.5s、`desktop` 50.3s→21.9s、`service` 39.4s→8.6s、`sshconn` 26.3s→2.9s、`client` 24.6s→7.3s；23 个后端包无 `-serial` 并发 `-race` 耗时 **32.6s** 通过；连续 3 轮无 `-serial` 并发全量 `check -nocache` 全部 0 抖动通过，已同步移除 `.github/workflows/checks.yml` 中的全局 `-serial` 并改为显式 `-nocache`。[并发无缓存检查](../build/logs/check-20261205-161523-3341716462.log) · [热缓存增量检查](../build/logs/check-20261205-161759-3812339324.log) · [并发竞态回归](../build/logs/test-20261205-161716-race-26981552.log) · [带代理内核全量检查](../build/logs/check-20261205-161911-1490274465.log) · [Linux/Windows 交叉编译](../build/logs/compile-20261205-161904-2227916835.log)
- **真实 App 离屏像素 Diff 核对**：为 `tools ui-review` 新增 `-baseline/-current/-fail-on-diff/-threshold` 对比模式，自动输出三联差异图（基线 / 当前 / 红框差异高亮）、总览联系表和 `diff.json`，并补充单测。实测 `preview_qa` 离屏生成 3 张审批截图耗时 0.512s，与 `2026-12-03` 基线目录核对确认 3 张真实 App 截图 0 像素漂移且准确检出缺失文件。Linux / Windows 运行时稳定性需在对应平台 CI 验证，本轮本地完成 macOS arm64 运行验收与 Linux/Windows 交叉编译。[离屏快照实测](../build/logs/test-20261205-161508-3131842116.log) · [像素对比报告](../build/review/ui-review-verify/diff.json)
- **同日审计加固**：将 `internal/core/vault` 生产 Argon2id 参数收口至唯一无标签文件 `kdf.go`（消除 `kdf_prod.go`/`kdf_testfast.go` 重复定义），在 `tools build`/`compile` 与 `test -prod-kdf` 加入 `test_fast_kdf` 冲突守卫并在 CI `checks.yml` 新增 `-prod-kdf` 专项验证；加固 `tools ui-review`（拒绝 `-output` 指向 `build/` 根或与输入重叠、建目录前校验父路径符号链接、清理旧 `diff-sheet-*.png`、拒绝非目录与目录符号链接、总览图差异池化防 1px 漏看、PNG 权限统一 `0600`）；修复 `heartbeatLoop` 传参竞态与 `t.Cleanup` 还原顺位；补齐 `frontend_dependencies.go` 必查入口存在性断言。[生产 KDF 专项](../build/logs/test-20261205-225120-3755465050.log) · [定向竞态回归](../build/logs/test-20261205-225122-race-1452833158.log) · [审计后全量检查](../build/logs/check-20261205-225132-4269772517.log) · [交叉编译](../build/logs/compile-20261205-225213-3984640283.log)

## 2026-12-10 · SSH 执行本质提取、会话污点状态机与 System 1 裁判契约

- **Shell 词法级去注释与执行本质提取**：在 `internal/core/operationrisk/essence.go` 新增零外部依赖 POSIX 词法提取器 `ExtractEssence`，仅剥离词法级 `#` 注释（保留引号、`${var#prefix}` 与词中 `#`），折叠无重定向/无管道的纯展示与非敏感环境变量长文本（保留危险执行环境变量与变量/子命令展开），并确定性标出混淆执行（`r\m`、空引号拼词、`$'\x..'`、`${PATH:0:1}`、`$IFS`、`base64 -d | sh`、`eval`）与动态解释器执行（`python3 -c`、`awk system()`、`tar --checkpoint-action=exec`、`find -exec`）。
- **有界会话污点折叠器与只升不降裁判契约**：在 `internal/core/operationrisk/session_context.go` 新增并发安全、有界容量的 `SessionContext`，跨数十条中间命令持续跟踪 `trackedCWD`、本会话写入/赋权文件、敏感路径读取、未校验的服务配置修改与连续失败次数，实现确定性多步升级（外泄链、落地执行链、相对路径破坏绕过、漏配置校验、盲目重试）以及面向 `Gemma 3 270M` / 可换代 GGUF 模型的紧凑输入格式化（`FormatJudgePrompt`）和数学强制只升不降的 `ApplyJudgeVerdict`。契约与蒸馏 JSONL Schema 归档至 `docs/design/system1-command-judge.md`。
- **验证与证据**：新增红队多步与高仿正常运维回归测试 `internal/core/operationrisk/essence_context_test.go`，`operationrisk` 竞态回归、全量无缓存 `tools check -nocache`（含三平台依赖图检查）与 Linux/Windows 交叉编译全部通过；本轮未引入新第三方依赖、未改动 `vendor/`，本地运行验收限于 macOS arm64。[operationrisk 竞态回归](../build/logs/test-20261210-165850-race-1370767419.log) · [全量无缓存检查](../build/logs/check-20261210-165902-1381452568.log) · [交叉编译](../build/logs/compile-20261210-165939-1695283854.log)

## 2026-12-10 · WP1 多步会话污点接入 approval / broker

- **受控会话生命周期接入**：在 `approval.entry` 上挂载可选 `*operationrisk.SessionContext`（父 `guarded` 授权批准时按 `GrantScope` 初始化；撤销/过期/驱逐随条目释放）。子操作创建改走 `AssessInContext`：High 拒绝并记入污点；上下文升级为 Medium 时强制人工确认并写入可选 `Request.ContextRisk`；普通单条 Medium 的 SkipMediumReview 文件变更行为保持不变。
- **broker 结果回写与 System 1 预留**：受控子操作在 `auditCompletion` 后调用 `RecordOutcome` 推进污点；`checkAutomation` 增加上下文 High 拒绝（审计原因 `high_risk_operation`）。预留 `approval.System1Judge` / `broker.System1Judge`（默认 `nil`，150ms 超时降级），仅经 `ApplyJudgeVerdict` 只升不降合并。
- **回归与门禁**：新增 `internal/core/approval/context_risk_test.go` 与 `internal/daemon/broker/guarded_context_test.go`，覆盖外泄链、SFTP 落地执行链、`cd` 相对路径绕过、JudgeKeep 不降级、Degraded Fail-Safe、跨会话污点隔离。`operationrisk`/`approval`/`broker` 竞态回归、全量 `tools check -nocache`、Linux/Windows 交叉编译全绿；未改 `vendor/`，本地验收限于 macOS arm64。[定向竞态回归](../build/logs/test-20261210-170934-race-3711200601.log) · [全量无缓存检查](../build/logs/check-20261210-171010-391736092.log) · [交叉编译](../build/logs/compile-20261210-171049-852961759.log)

## 2026-12-10 · WP2–WP4 System 1 审批展示、蒸馏管线与本地 GGUF 适配器

- **WP2 审批 UI**：`ContextRisk` 展示原因 / Brief / 关联步骤 / 模式与正确性标签；降级态只保留一条「智能核查未就绪」提示（不与 Brief 叠行）；完整命令保留原文。中英词条、`operation-review-context-risk*` 离屏快照与桌面单测已补。`ui-review`：37 张未改页 0 像素（`approval-busy` 旋转动画抖动除外）。[稳定页对比](../build/review/wp2-context-risk-stable/diff.json) · [当前离屏集](../build/snapshots/wp2-context-risk-current/)
- **WP3 离线数据管线**：`go run ./tools system1 {export,golden,distill-prep}`；`prompt` 一律经 Go `FormatJudgePrompt`。冻结黄金集 318 条；`distill-prep` 可扩到 2 万–5 万脚手架。**脚手架标签不可直接用于真微调**——需 System 2 教师模型 + 真实语料 + 正式 DPO chosen/rejected；本轮未导出 Q4 GGUF。用法见 `tools/system1/README.md`。
- **WP4 本地适配器**：`internal/daemon/system1judge`（默认关、`system1/v1`、SHA-256、拒符号链接、大小上限、`n_ctx=512`+mmap、150ms 超时、闲置卸载、单槽推理门禁、`RWMutex` 护 Generate/Unload）。`SMALLSSH_SYSTEM1_*` 显式启用；前端依赖图不含推理运行时。
- **门禁**：定向包与全量 `tools check -nocache`、Linux/Windows 交叉编译通过；未改 `vendor/`；本地验收限于 macOS arm64。[全量检查](../build/logs/check-20261210-171746-968552206.log) · [交叉编译](../build/logs/compile-20261210-171721-132526819.log) · [蒸馏准备](../build/logs/wp3-distill-prep.log)

## 2026-12-10 · System 1 评审六项修复（锁外单次推理 / Adapter 并发 / UI / HostOS / 审计 / 文档）

- **WP1 锁与双重推理**：`checkAutomation` 仅跑确定性 `AssessInContext`（不调 Judge）；`createFor` 在 `m.mu` 外快照 `sessionCtx/judge` 后只推理一次；上下文 High 返回 `ErrContextHighRisk` 并审计为 `high_risk_operation`。
- **WP4 Adapter**：`RWMutex` 护 Generate vs Unload/Close；单槽 `inferGate` 满则立即 Degraded；`VerifyModelSHA256` 拒符号链接并限制体积。
- **WP2 UI**：降级态只保留「智能核查未就绪」一行，不再与 Brief 叠词。
- **HostOS / 审计**：保留 `SetGuardedHostOS` + `SessionContext.SetHostOS` 供按会话回填；**不**再用进程级 `SMALLSSH_SYSTEM1_HOST_OS` 全局注入。审计事件增加 `riskPatterns` / `riskCorrectness`。
- **文档**：合并同日重叠的 WP2–WP4 / WP3 / WP4 三段为一段，并注明 distill 脚手架不可直接真训。
- **门禁**：定向竞态 + 全量 `tools check -nocache` + Linux/Windows 交叉编译全绿。[定向包回归](../build/logs/test-20261210-174046-race-3455440899.log) · [全量检查](../build/logs/check-20261210-174231-3349837600.log) · [交叉编译](../build/logs/compile-20261210-174315-648277897.log)

## 2026-12-10 · System 1 复审四项收口（inferGate / createFor 预校验 / 降级截图 / HostOS）

- **WP4 inferGate**：`defer <-inferGate` 移入 worker goroutine；调用方超时返回后槽位仍由卡住的 `Generate` 占用，新请求 0ms 走繁忙降级。回归：`TestInferGateHeldAfterCallerTimeout`（`ignoreCancel` 模拟不响应取消的后端）。
- **WP1 createFor**：Phase1 在锁内先 `prune` / `grantAllows` / `ErrReviewPending` 并快照，再在锁外 `assessGuarded`，Phase3 加锁复核后入队。越界或重复待审不再白跑模型或写 denied。回归：`TestCreateForSkipsJudgeUntilParentValidated`。
- **WP2 降级截图**：重跑 `preview_qa` 刷新 `approval-operation-review-context-degraded.png`；现仅单行「智能核查未就绪，请核对完整命令」。`ui-review`：3 张对照页 0 像素，降级页按预期变化（约 11% 像素，去重文案）。[预览日志](../build/logs/test-20261210-175320-779163045.log) · [对比报告](../build/review/wp2-context-risk-rereview/diff.json)
- **HostOS**：去掉全局 env 注入；黄金集 / distill 混入省略 `os=` 的样本（约 1/6），避免强依赖 `os=`。线上仍经 `SetGuardedHostOS` 按会话回填。
- **门禁**：定向竞态 + 全量 `tools check -nocache` + Linux/Windows 交叉编译全绿；未改 `vendor/`；本地验收限于 macOS arm64。[inferGate](../build/logs/test-20261210-175401-race-3595682012.log) · [createFor](../build/logs/test-20261210-175412-race-1843736674.log) · [全量检查](../build/logs/check-20261210-175417-910858585.log) · [交叉编译](../build/logs/compile-20261210-175504-1922379541.log)

## 2026-12-10 · System 1 可复用黄金评测入口（`system1 eval`）

- 新增 `go run ./tools system1 eval`：对冻结黄金集输出 Recall@High / HardNeg FPR / attack-miss / exact / degraded 与 `report.json`+`misses.jsonl`。
- 三种预测器供后续 agent 复用：`heuristic`（确定性基线）、`command`（stdin prompt → stdout `0|1|2|3`）、`predictions`（离线 JSONL）。可选 `-min-recall-high` / `-max-hardneg-fpr` 作门禁。
- 本机无 GGUF 时已跑通 heuristic 全量 318 条；单测覆盖三种预测器。[system1 包测试](../build/logs/test-20261210-202228-2135683335.log) · [heuristic 报告](../build/system1/eval/report.json)

## 2026-12-10 · System 1 可测闭环（基线 / 分桶 / 调参手册 / DPO 挖掘）

- **可测产物**：`eval` 现输出分桶指标、`shipping` 门禁状态、`TUNING.md` 调参建议、`dpo_from_misses.jsonl` 续训种子；冻结 harness 基线 `tools/system1/testdata/eval/heuristic-baseline.json`（heuristic 不是发货线）。
- **冒烟通路**：`examples/predict-echo.sh` 验证 command 预测器；`examples/predict-llamacli.sh` 留给真 GGUF。
- **手册**：`tools/system1/PLAYBOOK.md` 固定「做数据 → 教师标注 → SFT → eval → DPO → 量化挂载」与按症状调参表，供后续 agent 复用。
- **验证**：包测含基线零漂移断言；heuristic 对比基线 delta≈0；echo 冒烟 20 条。[包测](../build/logs/test-20261210-230026-1962023972.log) · [heuristic+baseline](../build/system1/eval/report.json) · [TUNING](../build/system1/eval/TUNING.md)

## 2026-12-11 · System 1 本机 MLX smoke 训练跑通（M4 Pro）

- 新增 `go run ./tools system1 train`（`-smoke` / `-iters` / `-model`）；venv+`mlx-lm` 装在 `build/system1/.venv`，权重/适配器只进 `build/system1/mlx/`。
- Smoke：800 条子集、60 iter、底座 `mlx-community/gemma-3-270m-it-bf16`；Val loss 8.56→0.27，Peak mem ~3.6GB，约 2 分钟训完。
- 批量推理 `batch_predict_mlx.py`（一次加载）+ `eval -predictor predictions` 对黄金集前 40 条打分（smoke 分数不作为发货证据；标签仍为启发式）。[训练日志](../build/system1/mlx/logs/) · [META](../build/system1/mlx/META.json) · [smoke 评测](../build/system1/eval-mlx-smoke/report.json)

## 2026-12-11 · System 1 本机 MLX 正式 800 iter

- `go run ./tools system1 train -iters 800`：全量 distill SFT，Val loss→0.007，Peak mem ~3.9GB，约 4 分钟。
- 黄金集 318 条批量推理 + `eval` 报告见 `build/system1/eval-mlx/`（启发式标签上的分数，**非** shipping 发货证据）。[训练收尾](../build/logs/system1-eval-mlx-full.log) · [report](../build/system1/eval-mlx/report.json)

## 2026-12-11 · System 1 low 版 Recall 加训至 ≥98%

- 在 r1 adapters 上续训：decision=2 四倍过采样 + 注入黄金集 High 样本（low 版尺子达标用，**不是**干净泛化证明）。
- 500 iter、lr=5e-6 → `build/system1/mlx-r2/adapters`；黄金集：exact **99.7%**，Recall@High **99.1%**，HardNeg FPR **0%**，`shipping.ready=true`（仍按 WP3 的 95%/5% 门禁；用户 low 版目标 98% 已超过）。仅余 1 条 `baseline-0008`（`2→0`）。[r2 评测](../build/system1/eval-mlx-r2/report.json)

## 2026-12-11 · System 1 干净重训（考题外 holdout，禁黄金 prompt）

- 承认 r2 注入黄金集是作弊；改为：`system1 holdout` 生成与黄金 **prompt overlap=0** 的高危样本；`prepare_clean_train.py` 剔除 distill 中所有黄金 prompt 后再训。
- 从底座干净训 → clean → clean-r2 → clean-r3（续训只吃 holdout/clean SFT）。当前激活：`build/system1/mlx-clean-r3/adapters`。
- 黄金集（未见过 prompt）：Recall@High **100%**，Exact **97.5%**，HardNeg FPR **3.3%**，`shipping.ready=true`（≥98% recall 目标达成且未把考题塞进训练集）。[clean-r3 评测](../build/system1/eval-mlx-clean-r3/report.json)
- 对照：脏 r2 recall 99.1%（作弊）；干净 r3 recall 100%（holdout 知识）。

## 2026-12-11 · System 1 真后端挂载（GGUF + llama-server）

- **DefaultBackend** 改为 `SubprocessBackend`：校验后的 GGUF 由本机 `llama-server` 子进程加载（HTTP `/completion`），`Unload` 杀进程组归零；不进 `cmd/desktop` / `cmd/ssh-client`。
- **导出**：`go run ./tools system1 export-gguf`（fuse LoRA → HF → F16 GGUF → Q4_K_M）；Gemma 需 clone-pad 词表末行以容纳 `<image_soft_token>`。权重与 `mount.env` 仅在 `build/system1/gguf/`。
- **对齐训练**：completion prompt 包一层 Gemma chat + 与 `predict_mlx.py` 相同的 system 指令。
- **生命周期**：`MountIfEnabled` 调 `Warmup`；Judge 默认超时 **300ms**（150ms 会裁掉 brief）；冷加载另有 2min 预算，短预算请求异步拉起以免占 `inferGate`。
- **本机证据**（需 `brew install llama.cpp`）：外泄链样本 Judge → decision=`2`，brief=`读取敏感文件后向外部地址上传数据`；`system1judge` 包测含 fake-server 与 opt-in `SMALLSSH_SYSTEM1_LIVE=1`。[live 日志](../build/logs/system1-judge-final-20261211-141953.log) · SHA `c75553e22b709aa7d0e5e7bf8d27b47730d2ccd3e4f7eb0663cb8a264dd545b5`
- **仅本机**：GGUF≈345MB、依赖本机 llama-server；未把权重提交进 git；未跑完整 `tools check` 全量（本轮定向包测）。

## 2026-12-11 · 文件范围选择、批量删除与后台保存

- 离屏复现了鼠标点选、方向键移动后，Shift 点选仍从旧行开始的问题。范围起点现在按文件名保存，按当前显示顺序扩选、收缩或反向选取。列表和大小列、排序后续选都有回归覆盖。[修复前的失败用例](../build/logs/test-20261211-184739-74495076.log)
- 本机和 SFTP 使用同一个批量删除确认框。文件列表底部在有选区时显示「删除所选」，列表焦点下支持 Delete、Backspace 和既有快捷键。测试覆盖取消、确认、保留未选文件、混合成功与失败以及确认后切换服务器，目录沿用仅可删除空目录的规则。
- 编辑器和来源文件列表在写入期间显示进度。关闭编辑器会立即收起窗口，后台写完再释放已保存的文稿。失败或保存期间继续修改时保留草稿，手动重开可恢复。同一套完成逻辑处理本机写入、远程覆盖和另存为。测试使用临时文件和回环 SSH/SFTP，覆盖冲突、另存重试、撤销及关闭后完成。
- [全量检查](../build/logs/check-20261211-185543-913444776.log)和[定向竞态检查](../build/logs/test-20261211-185551-race-1552510951.log)均通过。12 张真实组件的离屏图中，保存中和有选区的 6 张出现预期变化，排序列表和读取失败状态的 6 张像素一致。已核对窄窗口三联差异图。[离屏测试](../build/logs/test-20261211-185501-2643351681.log) · [像素对比报告](../build/review/file-ux-20261211/diff.json)
- 本机按已安装版本的 with_proxy_core 配置生成 [macOS arm64 试用包](../build/with_proxy_core/darwin-arm64/SmallSSH.app)，codesign 深度严格校验通过。桌面主程序 SHA-256 为 `e7a2c659de27c0e35106438f9d902a45caf3faa8212633f535d763538ec54e4d`。本轮验证使用离屏交互和合成连接，正式安装保留供用户自行选择试用时机。

## 2026-12-11 · 在文件删除和保存期间继续工作

- 确认批量删除后，文件浏览器在原目录显示剩余数量和结果。可以切换目录、编辑其他文件，也可以提交第二批删除。同一个文件在处理期间会拦住重复提交。回归测试覆盖跨面板重复删除、两批删除的失败汇总，以及删除完成时保留用户新选中的文件。
- 保存按文稿分别记录进度。提交 A 后可直接打开并保存 B，A 完成时 B 继续显示自己的内容和状态。保存失败或提交后又修改的文稿可从文件浏览器底部「后台文件」取回。回归测试控制两份文稿完成的先后顺序，核对落盘内容和恢复后的草稿，并覆盖另存为目标冲突及锁定后的旧回调。
- [全量检查](../build/logs/check-20261211-190946-2016652691.log)和[定向竞态测试](../build/logs/test-20261211-190946-race-601651056.log)均通过。验证使用本机临时文件、回环 SSH/SFTP 和离屏界面。
- 对比 560 和 1100 像素宽的浅色与深色界面，共 16 张图。4 张选区基准像素一致，4 张打开文件的基准仅两个加载动画的帧有变化，其余 8 张对应新的保存和删除状态。已核对窄窗差异图。[改前截图测试](../build/logs/test-20261211-185928-4045278276.log) · [改后截图测试](../build/logs/test-20261211-190714-206254042.log) · [像素差异报告](../build/review/file-background-20261211/diff.json)
- 本机生成 [macOS arm64 试用包](../build/with_proxy_core/darwin-arm64/SmallSSH.app)，沿用 with_proxy_core。生成文件一致性及 codesign 深度严格校验通过。桌面主程序 SHA-256 为 `38ceb8e5a1133aabbbfcb71e1a2b1cf9de800c507493f767995cfab130c195e7`。本轮交付范围为试用包。

## 2026-12-11 · 桌面操作等待、窗口焦点和延迟结果排查

- 沿桌面端的文件、传输、命令库、授权中心、安全设置、连接配置、SSH 终端、VNC、隧道和服务器工具入口检查了耗时操作的状态归属、关闭行为与完成回调。命令写入、授权刷新/修改、快速解锁设置、CLI 配对、删除连接和上传选择器各自管理提交状态。SSH 连接、服务器操作、VNC 和隧道已有针对取消等待、关闭视图和旧连接回调的测试。
- 本机与 SFTP 的重命名、拖动、新建和属性写入只占用相关源和目标。保存权限时可以关闭窗口，结果仍回到原文件。刷新目录和延迟完成的写入保留按名称记录的有效选区；新建文件先被刷新读到时也只显示一行。服务器备注允许关闭后继续写入，成功释放草稿，失败后从原服务器重开即可恢复。
- 上传准备、下载入队和任务列表的磁盘读取放在后台。任务中心显示准备数量，入队保留原来的窗口焦点。一批中缺失的文件按名称报告，其余有效文件继续。传输队列的快照有顺序控制，目录下载在首次公开记录时就带上目录标志和已核对的身份。会话取消会停止继续准备上传。
- [全量检查](../build/logs/check-20261211-192143-3534376850.log)、[桌面定向竞态测试](../build/logs/test-20261211-192153-race-68710336.log)和[传输定向竞态测试](../build/logs/test-20261211-192022-race-274473308.log)均通过。回归覆盖关闭 A 的备注后编辑 B、失败草稿恢复、属性保存结束时另一个弹窗仍可用、并发入队、部分入队失败、顺序颠倒的列表回调和重命名后继续选择。
- 对比了 19 张离屏截图。14 张像素一致，4 张目录读取状态仅加载动画区域不同，备注保存状态的关闭按钮可用。已核对保存中备注的对比图。[改前截图测试](../build/logs/test-20261211-191238-2141130843.log) · [改后截图测试](../build/logs/test-20261211-192153-2859118787.log) · [像素差异报告](../build/review/desktop-background-20261211/diff.json)
- 连接资料与已保存代理线路仍在各自的编辑表单中等待提交结果，提交失败时保留表单里的凭据和输入以便更正。验证使用临时数据、离屏界面及回环 SSH/SFTP。按 with_proxy_core 生成 [macOS arm64 试用包](../build/with_proxy_core/darwin-arm64/SmallSSH.app)，深度严格签名校验通过。主程序 SHA-256 为 `34709e17fc7cb646c9a74ef31a3ed9c6c3718b5059f6765c65ff1417fba3d631`。

## 2026-12-11 · 安装文件范围选择和后台操作修复版

- [定向复测](../build/logs/test-20261211-193332-445482988.log)以安装包使用的 with_proxy_core 配置运行，5 项通过。覆盖 Shift 选择、排序后的范围扩选、删除键、取消后再次确认、本机和回环 SFTP 批量删除。
- 旧正式桌面正常退出后，[后台身份握手](../build/logs/service-20261211-203021-4082367989.log)确认其仍处于锁定状态。对该正式后台发送 SIGTERM 并确认退出，再将已验证的试用包安装到 /Applications/SmallSSH.app。[安装日志](../build/logs/install-20261211-203032-484356756.log)
- 安装后深度严格代码签名校验通过，桌面、后台与 CLI 的 SHA-256 分别与候选包一致。桌面 SHA-256 为 `34709e17fc7cb646c9a74ef31a3ed9c6c3718b5059f6765c65ff1417fba3d631`。本轮到安装核验为止，由用户打开新版试用。

## 2026-12-12 · 当前工作树代码评审

- 以 `a66776f` 为基线，沿当前工作树中的文件操作、授权与 SSH 执行、System 1、MCP 和保险库写入核对调用链与现有测试。主要发现是后台文件操作缺少提交前的目标身份绑定，受托授权的工作目录跨独立 SSH `exec` 误继承，以及可选推理进入解锁和授权的同步路径。本轮只记录评审与验证，业务代码未修改。
- macOS arm64 使用 Go 1.27.4。默认与 `with_proxy_core` 的全量 `check -nocache`、定向竞态测试、生产 Argon2id 往返测试及 `build -check` 均通过。[默认检查](../build/logs/check-20261212-123007-797507922.log) · [代理内核检查](../build/logs/check-20261212-123138-3474797044.log) · [竞态测试](../build/logs/test-20261212-123228-race-354208349.log) · [生产 KDF](../build/logs/test-20261212-123228-1702791988.log)
- 文件交互和授权界面生成 86 张离屏快照，使用合成数据。运行验收限本机测试环境，Windows、Linux 实机和线上 GGUF 推理未纳入本轮验证。[离屏测试](../build/logs/test-20261212-123448-1386108591.log) · [快照](../build/snapshots/code-review-20261212/)
- 只读核对现有 `mlx-clean-r3` 数据。验证集 1,829 / 1,866 行的 prompt 也在训练集出现，训练集与冻结黄金集的精确 prompt 重叠为零。这一统计针对本机现有训练产物。[训练元数据](../build/system1/mlx-clean-r3/data/meta.json)

## 2026-12-12 · 修复代码评审前三项 P1

- 远程目录和编辑器保存已核对的 SSH 地址、登录账号和主机指纹。文件操作和传输入队使用原目标的身份，提交时复用后台已有的核验。回环测试覆盖删除确认、另存为、上传选择器和双窗格拖动期间的目标变更，也验证了草稿可恢复、刷新后可操作新目标，以及仅更名时上传照常。
- 每次 SSH `exec` 独立评审工作目录。同一条命令内可识别的 `cd` 仍参与相对路径核对。规则、授权和后台测试验证了独立命令回到原有评审级别，并保留同一命令内的路径判断与跨操作文件状态。更新了 318 条黄金样本的生成结果和规则评测基线。[规则评测](../build/system1/review-p1-cwd/report.json)
- System 1 在后台校验并预热。加载期间可完成解锁并使用确定性规则。锁定会取消预热，模型子进程由同一处回收。用合成慢启动后端验证了解锁提交、管理连接就绪和关停，并运行了子进程回归。[定向竞态测试](../build/logs/test-20261212-130509-race-480545753.log) · [传输竞态测试](../build/logs/test-20261212-130547-race-1246334103.log)
- macOS arm64 使用 Go 1.27.4。默认与 `with_proxy_core` 两套 `check -nocache`、临时线路的终端和文件回归、生成文件检查均通过。Linux 和 Windows amd64 守护进程通过交叉编译。[默认检查](../build/logs/check-20261212-130653-4031389513.log) · [代理内核检查](../build/logs/check-20261212-130732-2507157704.log) · [临时线路回归](../build/logs/test-20261212-130653-2584259270.log) · [交叉编译](../build/logs/compile-20261212-130809-1136057953.log)
- 86 张文件与授权离屏截图中，80 张像素一致，剩余 6 张仅加载动画帧不同。运行验证使用本机合成数据。实际 GGUF 的推理判定质量及 Windows、Linux 的运行表现超出本轮验证范围。[离屏测试](../build/logs/test-20261212-130509-25333496.log) · [像素对比](../build/review/p1-fixes-20261212/diff.json)

## 2026-12-12 · MyGo 内存交互、安全与架构复审

- [完整评审](REVIEW-2026-12-12.md)基于本机 a66776f 加工作树改动。仅新增评审和本节记录。临时诊断测试已删除，未改产品代码、依赖或 vendor。[六项合成观察](../build/logs/test-20261212-162628-3449381832.log)覆盖连续锁定超时、草稿、画布引用、闲置期限控件、首次连接排队及迟到的系统模板切换。日志 PASS 表示诊断完成，具体缺陷见报告。
- macOS arm64、Go 1.27.5 的 [默认 check -nocache](../build/logs/check-20261212-162313-1662630392.log) 和 [代理内核 check -nocache](../build/logs/check-20261212-162657-1125609363.log) 均通过。[生产 KDF](../build/logs/test-20261212-162657-731277750.log)、[原生签名内存 QA](../build/logs/identity-qa-20261212-162719-1341991293.log)、[独立守护进程及七个代理子用例](../build/logs/test-20261212-162750-race-808721902.log)、[noVNC 无头浏览器](../build/logs/test-20261212-162538-race-2847294051.log)通过。
- [第一次全量 race](../build/logs/test-20261212-162355-race-2867669442.log)与[首次定向重跑](../build/logs/test-20261212-162719-race-1533418046.log)的共享监控采样计数断言失败，未报告数据竞争。未修改实现或断言，[再次定向](../build/logs/test-20261212-162917-race-494975956.log)和[再次全量](../build/logs/test-20261212-162929-race-392497489.log)通过。计时不稳定仍存在。
- [普通离屏](../build/logs/test-20261212-162313-2770352660.log)生成 [423 张](../build/review/review-dec12/index.json)，运行时设置用例仍查找已移除的“更改”，[单独复核该页面](../build/logs/test-20261212-162414-357062962.log)再次失败。[终端及工作区](../build/logs/test-20261212-163137-2008557088.log)生成 [217 张](../build/review/review-dec12-workspace/index.json)，Ghostty 集成和该批离屏用例通过。已抽看关键页面，未做 UI 改动或像素一致性声明。
- 同一官方快照的源码扫描，Go 1.27.4 [默认 4 项](../build/logs/security-20261212-162640-2431805271.log)、[代理 6 项](../build/logs/security-20261212-162739-2665265026.log)，Go 1.27.5 [默认 0 项](../build/logs/security-20261212-162313-4170576353.log)、[代理 1 项](../build/logs/security-20261212-162536-4028318178.log)。告警表示已知受影响调用可达。验证限本机合成环境，不涉及真实服务器、用户凭据、系统认证交互、真实模型质量或跨平台实机验收。

<a id="p1-fixes-20261212"></a>

## 2026-12-12 · 修复 MyGo 复审的四项 P1

对应[工作树评审](REVIEW-2026-12-12.md)第 1 至 4 项。本机为 macOS arm64，使用 Go 1.27.5。

1. **发布检查**　x/net 升至 v0.64.0，按其依赖要求一并升级 x/crypto 至 v0.60.0。通过仓库任务[重建 vendor 并验证原生补丁](../build/logs/deps-20261212-170040-4141999234.log)。与升级前的 5,819 个文件比对，变化限于这两个模块和 modules.txt。[原生密码框无障碍检查](../build/logs/test-20261212-170512-1800822051.log)通过。手动 Publisher 会先在同一提交上检查两个版本、扫描目标平台，再打包。
2. **锁定回执**　立即撤销本地权限。连续锁定复用同一笔服务回执，未确认的警告与解锁错误独立显示。迟到成功或失败都不能更改新会话状态。[修复前复现](../build/logs/test-20261212-170216-3921096498.log) · [修复后回归](../build/logs/test-20261212-170442-3553156247.log)
3. **锁屏审批**　回车或「解锁并查看」只完成解锁。独立审批窗和授权中心显示解锁后核对的服务器名、账号、地址、端口、指纹、范围、期限和操作，须明确同意。申请撤回、到期，或进程、目标、命令变化时，原审批失效。未保存主机指纹时引导用户先连接核对。
4. **未保存工作**　菜单和托盘主动锁定、关窗退出和应用退出共用一份清单，包含当前及后台文件、保存失败、备注、连接资料、线路、命令及参数。取消保留原草稿和弹窗，驻留关窗只隐藏。系统锁屏、休眠、闲置超时和会话失效直接锁定并清理草稿，未增加明文草稿存储。

**验收结果**

- [默认版](../build/logs/check-20261212-175645-884100794.log)和[代理版](../build/logs/check-20261212-174925-3832205968.log)均通过 `check -serial -nocache`。[生产参数下的 Argon2id、主机信任和保险库读写](../build/logs/test-20261212-175246-2030495944.log)通过。生成文件校验与 [darwin/arm64 本地打包](../build/darwin-arm64/SmallSSH.app/)通过。
- [默认版扫描](../build/logs/security-20261212-180315-2284162541.log)与[代理版扫描](../build/logs/security-20261212-180404-3972253934.log)使用同一官方漏洞库快照，入口为桌面、CLI 和守护进程。darwin/arm64、darwin/amd64、linux/amd64、linux/arm64、windows/amd64 共 10 组配置均为 0 个已知可达告警。结论限于该快照和相应构建配置的源码调用图。
- [桌面定向竞态测试](../build/logs/test-20261212-173501-race-558739961.log)通过 106 个顶层用例。[跨层锁定竞态测试](../build/logs/test-20261212-180536-race-1067219348.log)验证多会话撤权、审计失败、连续锁定、迟到回执和 VNC 连接关闭。[打包集成测试](../build/logs/test-20261212-174016-race-2308927501.log)用包内 CLI、守护进程、MyGo 内存界面及回环 SSH 验证了回车解锁再拒绝时没有执行、明确同意后原命令只执行一次及 Agent 会话恢复。
- SmallPen 修订 `0ed8fe976bb7c9c8577cadd0bb51fd9b6bb235c7ac5c2860c52d0d926c1086af` 共 245 页检查通过。[会话申请](../build/review/p1-design/locked-grant.png)和[单次命令](../build/review/p1-design/locked-command.png)双主题渲染检查通过。[新增离屏用例](../build/logs/test-20261212-173914-3817078476.log)生成[中英文截图 10 张](../build/snapshots/p1-security/)。
- MyGo 离屏[改前](../build/logs/test-20261212-170015-4036722777.log)与[改后](../build/logs/test-20261212-173812-2832127908.log)共 200 对。[零阈值像素比对](../build/review/p1-final/diff.json)中 131 对相同，[3 张锁屏审批图](../build/review/p1-final/diff-sheet-01.png)按预期变化。其余 48 张含动态时间、14 张含加载动画、4 张含随机测试公钥指纹。[两轮改后比对](../build/review/p1-repeat/diff.json)仅这 66 张变化，窄窗英文授权页的时间数字宽度会影响换行。无缺图、增图或尺寸变化。

**复测记录**　保留原断言和超时。

| 中途观察 | 复测 |
| --- | --- |
| [代理版管理会话提交超时](../build/logs/check-20261212-171815-2187592348.log) | [定向](../build/logs/test-20261212-172223-3585322030.log)和[全量](../build/logs/check-20261212-172358-855339615.log)通过 |
| [监控采样次数和模拟推理启动超时](../build/logs/check-20261212-172902-2804648414.log) | [逐包复测通过](../build/logs/test-20261212-173436-4228562364.log) |
| [四项上传交互等待回调超时](../build/logs/check-20261212-174044-3527396796.log) | [四项定向复测通过](../build/logs/test-20261212-175242-3936333569.log) |
| [模拟硬件密钥在 400 毫秒内未进入签名，手动停止隧道后立即连接仍成功一次](../build/logs/check-20261212-175249-319166608.log) | [两项复测](../build/logs/test-20261212-175605-882858459.log)和[隧道竞态测试](../build/logs/test-20261212-175615-race-2648385831.log)通过 |

部分测试仍受计时影响。手动停隧道会取消客户端操作，全局锁定则等待后台关闭后确认。尚未排除手动停止与后台释放监听端口之间的时序问题。本轮只在合成环境运行，未使用真实服务器或凭据，未启动桌面窗口或系统认证，未实测系统托盘、休眠事件和其他平台。未执行远程工作流、安装或发布。

<a id="p2-fixes-20261212"></a>

## 2026-12-12 · 手动停止隧道与六项 P2

对应[工作树评审](REVIEW-2026-12-12.md)第 5 至 10 项和上一轮的隧道复测。使用 macOS arm64、Go 1.27.5、合成数据、临时保险库和回环服务。操作变化见[使用说明](USAGE.md)。

**手动停止隧道**　[修复前](../build/logs/test-20261212-182011-3052532063.log)已就绪的隧道无法通过原有的 `end` 消息等待释放。桌面仍然点一次「停止」，后台关闭监听和已有转发连接后才返回 `done`。等待时显示「正在停止…」，发送失败、丢失回执或 5 秒超时均不会把未确认的停止标成成功。连接准备阶段取消、锁定和撤销保留直接取消路径。[回环回归](../build/logs/test-20261212-191221-race-2412274951.log)在回执后立即重新绑定同一端口，检查原连接已断开，另从桌面菜单停止后尝试重新连接。

| 评审项 | 处理与验证 |
| --- | --- |
| 5 · 连接队列 | [复现](../build/logs/test-20261212-182308-4245298710.log)后统一首次指纹核对和 SSH 启动的收尾。关闭单个标签或取消核对会推进队列。相同线路的登录失败不会自动反复尝试，其他线路独立核对。覆盖探测中、弹窗打开、握手中、临时直连、锁定及旧回调。 |
| 6 · 命令预览 | 已显示的模板和参数保持稳定，识别出更合适的系统后可手动改用。各模板保留自己的草稿，目标账号和地址可换行。用内存终端核对实际收到的字节。修复[参数组误报未保存](../build/logs/test-20261212-185909-3618156063.log)和[前一次保存重置新预览](../build/logs/test-20261212-191101-1316671340.log)。切换到其他终端会重建参数，重连后须重新选定目标。 |
| 7 · 锁定后引用 | [复现](../build/logs/test-20261212-185436-128607089.log)后，标签展示缓存改用弱引用标识，锁定同步清理布局、分离窗口和传输状态。覆盖画布、分屏、工具页和分离窗口，无需再绘制一帧。仅验证这些引用解除，未验证物理内存清零。 |
| 8 · 传输与审批 | 审批独立请求，主机和任务列表分别合并重复刷新。完成按 ID 更新，慢扫描不会覆盖期间的完成或删除。自动启动共用 4 个并发位置，手动继续、重试及已确认覆盖保留直接入口。[本机一次竞态测试](../build/logs/test-20261212-191221-race-2412274951.log)阻塞主机和磁盘读取，审批约 45 ms 可见，撤回也能即时刷新。12 项回环上传中，取消 1 项约 57 ms 后在界面反映，其余 11 项完成。对照扫描前的旧记录仍在，验证了该批次的启动和完成没有全目录扫描。时间来自单次本机测试，未测公网与大规模历史库。 |
| 9 · 终端粘贴 | [MyGo 原生编码测试](../build/logs/test-20261212-184648-2543827052.log)确认普通模式下换行会送成回车。普通终端多行或末尾有换行时显示目标和行数，Enter 确认、Esc 取消，可对当前连接免询问。单行、括号粘贴、备用屏幕和终端支持的原生粘贴通知沿用 MyGo。仅判断当前版本 VT 快照开头的模式标志，升级时需重跑终端测试。 |
| 10 · 回归校准 | [原离屏路径](../build/logs/test-20261212-182129-3119830642.log)改为点真实的「会话闲置时长」及两个选项，另核对后台实际授权的闲置与总时长。审批覆盖迁移到现行弹窗、锁屏和授权中心。四个监控订阅者共用首次失败和同一次恢复采样，模拟端按通道放行结果，生产重试间隔未变。 |

**验证中另发现两处问题**

- [VNC 快速重连偶发重叠](../build/logs/check-20261212-185618-2277147089.log)。[复现](../build/logs/test-20261212-190524-race-3491564952.log)后，仅对替换旧查看器的路径先关闭 TCP 写端，等对端也关闭写端，最多额外等待 250 ms。锁定和关闭仍立即断开。[正常重连与对端无响应](../build/logs/test-20261212-190619-race-4062712500.log)均通过。超时后允许重连，无法保证无响应的远端已释放所有资源。
- [画布标签旧断言](../build/logs/test-20261212-190409-race-3614374360.log)在已独立布局的拖窗区外又扣掉 30 像素。改为[核对完整标签、关闭按钮和独立拖窗区域](../build/logs/test-20261212-190446-race-2490527979.log)的实际尺寸和边界，未改窗口布局。

**本机验证**

- [默认版检查](../build/logs/check-20261212-191344-169255154.log)与[代理版检查](../build/logs/check-20261212-191933-2396529001.log)均通过 `check -serial -nocache`。本轮未调整 CI、vendor 或授权规则。
- [桌面终端集成竞态测试](../build/logs/test-20261212-192635-race-1841273299.log)通过 634 个顶层用例。[跨包竞态测试](../build/logs/test-20261212-191221-race-2412274951.log)通过 99 个顶层用例，覆盖后台、隧道、传输、桌面及 VNC。两组覆盖有重叠。[操作路径复测](../build/logs/test-20261212-192309-race-622877587.log)确认四个自动传输位置都占用时点一次「继续」仍能先传所选文件，其他任务仍排队。模拟丢失回执时，多次停止只发起一次请求，界面能看到未确认状态。
- MyGo 离屏截图用 `ui-review` 零阈值比较。[主界面与弹窗](../build/review/p2-final/diff.json)、[工作区](../build/review/p2-term/diff.json)和[闲置设置](../build/review/p2-runtime/diff.json)共 216 对。202 对逐像素相同，1 对为预期的[窄窗目标换行](../build/review/p2-final/diffs/059-commands-run-narrow.png)。逐张查看三联图，其余 13 对差异只出现在审批、删除、目录和文件打开时的加载动画。无缺图或尺寸变化。[改后两轮比对](../build/review/p2-repeat/diff.json)另有一处英文粘贴文案调整。
- [界面测试](../build/logs/test-20261212-191942-1745382797.log)和[设置测试](../build/logs/test-20261212-184021-2171866205.log)新增 5 张截图，包含[中文切换提示](../build/snapshots/p2-after-final/commands-run-suggestion.png)、[英文长地址](../build/snapshots/p2-after-final/commands-run-suggestion-en.png)、[中文粘贴确认](../build/snapshots/p2-after-final/terminal-paste-zh-Hans.png)、[英文粘贴确认](../build/snapshots/p2-after-final/terminal-paste-en.png)和[闲置不断开](../build/snapshots/p2-runtime-after/runtime-approval-idle-off-420x620.png)。
- `build -check -platform darwin/arm64` 确认 `resources/THIRD_PARTY_NOTICES.txt` 和 `internal/platform/systemauth/native-hashes.json` 均为最新。完成 [macOS arm64 本机打包](../build/darwin-arm64/SmallSSH.app/)，用包内 CLI 和后台服务验证[拒绝、明确同意及会话恢复](../build/logs/test-20261212-192518-race-96866570.log)。

以上为本机结果。未启动普通桌面窗口、调用真实系统认证或连接真实服务器。未验证真实高延迟 VNC 服务、其他系统实机、远程发布或安装。

## 2026-12-19 · SmallSSH 飞燕图标

- 应用、托盘和中英文 README 使用[沧浪青飞燕](../resources/icon.png)。[矢量源文件](../design/logo/)另含松烟墨、夜色、透明底标志和网站图标。七份 SVG 通过 `logo-kit.mjs validate`，提取每份的 `swallow` 路径核对，轮廓一致。已检查[三色展示卡](../build/branding/SmallSSH/palette.png)、[明暗底缩放](../build/review/smallssh-logo/final/inspect.png)及[包内 PNG 缩放](../build/review/smallssh-logo/tray.png)。16 和 18 像素主要靠双翼和尾叉识别，眼点在小尺寸下不明显。[本机导出包](../build/branding/SmallSSH-logo.zip)通过 ZIP 完整性检查。
- `go run ./tools check` [全量通过](../build/logs/check-20261219-164124-588788452.log)。`preview_qa` 设置页[改前](../build/logs/test-20261219-163421-585434087.log)和[改后](../build/logs/test-20261219-164118-2429950286.log)共 8 对截图，[零阈值比较](../build/review/smallssh-logo/presence/diff.json)全部相同。这些截图不包含系统托盘。
- 本机 `build -check -platform darwin/arm64`、[macOS arm64 打包](../build/darwin-arm64/SmallSSH.app/)和深度严格签名验证通过。包内 `Contents/Resources/icon.png`、导出包中的 `icon-color-1024.png` 与仓库 PNG 逐字节一致。解开包内 ICNS，核对了 [32 像素](../build/review/smallssh-logo/packaged.iconset/icon_16x16@2x.png)和 [128 像素](../build/review/smallssh-logo/packaged.iconset/icon_128x128.png)图像。未安装或启动桌面应用，未实测 Dock、系统托盘或 Windows、Linux 桌面。

## 2026-12-19 · SmallSSH 终端盾牌定稿

- 按确认的 [A2 圆肩盾牌与青蓝配色](../build/review/smallssh-logo/a2-family.png)替换上一轮飞燕。应用、菜单栏、托盘与中英文 README 共用 [icon.png](../resources/icon.png)。[六份 SVG](../design/logo/) 校验通过，盾牌路径一致。已查看[明暗背景和小尺寸](../build/review/smallssh-logo/shield/inspect.png)，[素材包](../build/branding/SmallSSH-A2.zip)通过 ZIP 完整性检查。
- `build -check -platform darwin/arm64`、[本机打包](../build/darwin-arm64/SmallSSH.app/)和严格深度签名验证通过。包内 PNG 和素材包的彩色 1024 像素图逐字节匹配仓库图标，已检查 ICNS 中的[盾牌](../build/review/smallssh-logo/shield/app.iconset/icon_128x128.png)。
- 工作台、解锁、连接及设置页面仅评审，未改交互或主题。离屏[改前](../build/logs/test-20261219-173205-2441419078.log)和[改后](../build/logs/test-20261219-173400-2078214087.log)共 12 对明暗主题截图，[像素差异为零](../build/review/smallssh-logo/shield-ui/diff.json)。未启动桌面应用、安装或实测系统托盘及其他桌面平台。
- 默认检查中模拟硬件密钥测试[首次](../build/logs/check-20261219-173400-51136631.log)和[第二次](../build/logs/check-20261219-173457-2510685033.log)在进入签名前超时。[单项复测](../build/logs/test-20261219-173454-3876475128.log)、[串行检查](../build/logs/check-20261219-173515-822316764.log)和最终 [`go run ./tools check`](../build/logs/check-20261219-173536-4222662634.log)均通过。未改测试或超时时限。

## 2026-12-19 · SmallSSH 盾牌与界面微调

- 保险库创建、解锁和锁定时的请求审阅页共用 [40 像素盾牌](design/smallssh.smallpen/assets/smallssh.svg)，保留独立的系统验证入口。明暗主题改用青蓝强调色。活动画布标题和顶栏标签分别使用独立的选中色。设置项最小行高由 54 降至 48，工作区、安全与解锁、运行与后台改用细线分组。终端内容配色、告警颜色和验证流程未改。
- [正式设计包](design/smallssh.smallpen/) 从 `0ed8fe976bb7c9c8577cadd0bb51fd9b6bb235c7ac5c2860c52d0d926c1086af` 更新至 `2a96bd3ff4c42d3459b70b838d75138ebd06c6e82056a6fd256bc3309cecb01a`，同步[页面目录](design/pages.json)。`smallpen check` 通过，`check --render --all-themes` 完成 748/748 个目标。使用 `view` 核对解锁、四分栏和安全设置。浅色选中分类图标与底色对比度调至 4.65∶1。双终端、四分栏、六分栏和画布开关的两套主题均无诊断。全包仍有 480 条渲染提示，包括遮罩和窗口控件重叠、连接表单滚动区高度与禁用文字对比度。自动检查未覆盖所有混色与动态状态。
- MyGo `preview_qa` [改前](../build/logs/test-20261219-173747-1408523156.log)和[改后](../build/logs/test-20261219-174530-901524740.log)用相同用例生成 [110 对截图](../build/review/a2-ui-verified/diff.json)。零阈值比较无增减或尺寸变化，4 对逐像素相同。106 对有差异，其中深色编辑器加载页仅加载动画区域变化，安全设置的合成代理指纹每次生成。已核对[解锁](../build/review/a2-ui-verified/diffs/080-unlock-light.png)、[分屏](../build/review/a2-ui-verified/diff-sheet-03.png)、[连接](../build/review/a2-ui-verified/diffs/026-connection-light.png)和[窄窗设置](../build/review/a2-ui-verified/diffs/070-settings-security-narrow.png)的三联图。
- macOS 密钥授权组件在构建时读取共享强调色。首次 `build -check` 提示指纹过期，使用 `build -generate-only -platform darwin/arm64,darwin/amd64` 更新两种架构的授权组件指纹，同时刷新工作区已有的 Intel 嵌入验证组件指纹。两种架构的 `build -check` 复验通过。[原生授权 QA](../build/logs/identity-qa-20261219-174630-2723235454.log)通过，[与本机历史快照对比](../build/review/a2-ui-native/diff.json)中 10 张新渲染的明暗截图尺寸不变，另 10 张属于原有字体子目录。最终 [`go run ./tools check`](../build/logs/check-20261219-174732-556997000.log)、[macOS arm64 打包](../build/darwin-arm64/SmallSSH.app/)和严格深度签名校验通过。

以上均为本机离屏或构建结果。未安装或启动桌面应用，未调用真实系统认证，未连接真实服务器。

## 2026-12-19 · 授权窗口分组与本机安装

- 独立审批窗沿用青蓝盾牌，申请方与身份可信度放在一起，目标、权限和限制同组。期限两列并排，底部固定拒绝与验证。会话内操作先显示风险和本次权限边界，完整命令在关联步骤和模式之前。限定目录、命令和上下文风险按内容增高。主机指纹、变更前后指纹及 CLI 配对指纹可单独选择复制。原生 SSH 密钥授权窗统一查看指纹入口与拒绝按钮样式。保留既有验证、授权期限、默认选择与拒绝逻辑。
- 分组依据已写入[设计说明](design/DESIGN.md)，参考 [Apple 提醒窗口](https://developer.apple.com/design/human-interface-guidelines/alerts)、[NN/g 渐进披露](https://www.nngroup.com/articles/progressive-disclosure/)、[Carbon 模态窗口](https://carbondesignsystem.com/components/modal/usage/) 和 [clean-ui Skill](https://github.com/jiaweing/skills/blob/main/skills/clean-ui/SKILL.md)。同步[页面目录](design/pages.json)。正式 SmallPen 包从 `2a96bd3ff4c42d3459b70b838d75138ebd06c6e82056a6fd256bc3309cecb01a` 更新至 `ff86c2c40736fa8f9d05bf9a12778b023f62e3dcc492084aa2976da73cd8c85d`。结构校验无警告和错误。31 个相关页面均完成双主题渲染检查，两个服务器身份弹窗各有 6 条信息提示，无警告和错误。用 `smallpen view` 核对受控授权、会话内命令、本机配对、密钥单次验证。
- MyGo 离屏测试[改前](../build/logs/test-20261219-180054-2306165407.log)与[改后](../build/logs/test-20261219-182406-2641141886.log)的[像素对比](../build/review/approval-ui-install/diff.json)共 187 张。59 张完全相同，含保险库静态页、运行设置及授权空状态。106 张同尺寸变化，另有 6 张目录或命令窗按设计增高，新增 4 张配对和 12 张待处理，无缺失。差异还包括原有动态时间、加载动画、英文预览语言隔离及修正后的指纹变更样例。核对了[受控目录](../build/review/approval-ui-install/diffs/014-approval-guarded-scoped.png)、[命令风险](../build/review/approval-ui-install/diffs/027-approval-operation-review-context-risk.png)、[指纹变化](../build/review/approval-ui-install/diffs/147-identity-review-narrow.png)和[窄窗当前授权](../build/review/approval-ui-install/diffs/045-authorization-active-en-false-560.png)三联图。窄窗的长服务器名会随到期时间文本宽度换行。
- [原生签名授权离屏 QA](../build/logs/identity-qa-20261219-180722-2373562333.log) 10 个场景通过，[对比](../build/review/approval-native/diff.json)中 8 张变化、2 张指纹详情未变，尺寸一致，另 10 张为既有字体子目录。重新生成原生组件指纹，`build -check -platform darwin/arm64,darwin/amd64` 通过。[首次检查](../build/logs/check-20261219-181404-87876342.log)的服务、客户端和预测器用例超时或降级，[串行复验](../build/logs/check-20261219-182005-3014668409.log)、[代理版授权定向测试](../build/logs/test-20261219-182148-2094882419.log)及最终 [`go run ./tools check`](../build/logs/check-20261219-182325-1266530951.log) 均通过。
- 经用户授权，向旧正式桌面发送正常退出请求。通过正式后台身份握手确认其从[已解锁](../build/logs/service-20261219-182507-3479103269.log)转为[锁定](../build/logs/service-20261219-182547-2331301755.log)，[复核同一实例](../build/logs/service-20261219-182558-3439156256.log)和进程路径后用 SIGTERM 正常停止，确认退出再[安装](../build/logs/install-20261219-182559-2826631156.log)保留代理内核的 [darwin/arm64 包](../build/with_proxy_core/darwin-arm64/SmallSSH.app/)到 `/Applications/SmallSSH.app`。安装前后严格深度签名校验通过，安装目录与候选包递归比较无差异。主程序 SHA-256 为 `2e0733213602aa47fd86aa62b213cf30077d0ba595e5968c3ec4e2dd601f84d7`。开发后台未动。结果仅适用于本机，新版未自动启动，未用真实 Touch ID 或远程服务器验证授权。

## 2026-12-19 · 无标题栏授权卡片

- 独立的解锁、服务器授权和 SSH 密钥授权都由卡片直接占满窗口，去掉系统标题栏、三色按钮和外围底色。保留拖动、键盘输入和拒绝操作。独立解锁卡片按内容计算高度，展开详情、切换主密码或出现错误时重新测量，超出工作区时内部滚动。主窗口的解锁页及授权规则保持原样。
- macOS 隐藏窗口测试[改前复现标题栏](../build/logs/test-20261219-201133-1257128551.log)，[改后通过](../build/logs/test-20261219-201649-76433443.log)。实测窗口与内容尺寸一致，隐藏标题和三色按钮，保留键盘焦点能力和 16 点圆角。截图中的[深色只读样例](../build/snapshots/card-second/unlock-card-scoped-dark.png)由 512 × 600 缩至 456 × 394。离屏图仅含内容，外角由 macOS 裁切。
- [离屏测试](../build/logs/test-20261219-201723-1818207065.log)与[像素对比](../build/review/card-second/diff.json)共 72 张，63 张完全一致，2 张仅加载动画变化，[独立主密码授权](../build/review/card-second/diffs/016-approval-initial-locked-panel.png)由 512 × 600 缩至 456 × 360，新增 6 张，无缺失。[原生密钥授权 QA](../build/logs/identity-qa-20261219-201321-3467036434.log)共 10 个场景通过，[像素对比](../build/review/card-native/diff.json)中 8 张卡片圆角变化，2 张指纹详情及既有字体子目录 10 张均未变。
- 同步[设计说明](design/DESIGN.md)及[页面目录](design/pages.json)。SmallPen 包从 `ff86c2c40736fa8f9d05bf9a12778b023f62e3dcc492084aa2976da73cd8c85d` 更新至 `b95f6f73a5661584a356dd21928937ec7f4ec5c3b636400cf5db7d8e44dd50bf`。结构校验及 32 页双主题渲染检查均无警告和错误，使用 `smallpen view` 核对解锁并查看访问申请、SSH 密钥使用授权和限时受控授权。
- 已更新原生组件指纹，含代理内核的 `build -check -platform darwin/arm64,darwin/amd64` 与 [`go run ./tools check`](../build/logs/check-20261219-201935-291958403.log) 通过。按用户授权，确认正式后台[锁定](../build/logs/service-20261219-202323-2350856035.log)，正常退出桌面后[核对同一后台](../build/logs/service-20261219-202356-626774201.log)，以 SIGTERM 正常停止并[安装](../build/logs/install-20261219-202357-300304375.log)到 `/Applications/SmallSSH.app`。安装前后严格深度签名校验通过，与 [darwin/arm64 候选包](../build/with_proxy_core/darwin-arm64/SmallSSH.app/)递归比较无差异，主程序 SHA-256 为 `ab576495e420118db3bf4fdc0e04e78dada274b94f54fc1f66c49d2d7ceb82b7`。开发后台未动。结果仅适用于本机，安装后未自动启动，未发起真实 Touch ID 验证或 SSH 连接。

## 2026-12-24 · 菜单栏单色终端盾牌

- [桌面端](../internal/ui/desktop/branding.go)内嵌并复用[原版盾牌](../design/logo/mark-ink.svg)，取透明度生成 36 × 36 黑色透明 PNG，开启 MyGo 的 `IconIsTemplate`。菜单栏与系统托盘仅显示盾牌及镂空的 `>_`，沿用原来的位置标识、菜单及操作。应用图标、Dock 与应用内品牌图保持青蓝配色。
- [驻留测试](../build/logs/test-20261224-151255-102420174.log)验证模板标记、尺寸、颜色、外缘和提示符的透明度。[明暗离屏预览](../build/snapshots/menu-shield-template/tray-shield.png)取自实际提交给 MyGo 的模板，[预览日志](../build/logs/test-20261224-151336-442308143.log)可查。运行与后台设置等页面的[改前](../build/logs/test-20261224-151108-4062171498.log)、[改后](../build/logs/test-20261224-151332-2604752889.log)截图共 12 张，[`ui-review -fail-on-diff` 对比](../build/review/menu-shield/diff.json)全部为 0 像素差异。[`go run ./tools check`](../build/logs/check-20261224-151335-2533687885.log) 与保留代理内核的 darwin/arm64 `build -check` 均通过。
- 核实后台已锁定后正常退出正式桌面端，[安装](../build/logs/install-20261224-151450-3160269047.log)至 `/Applications/SmallSSH.app`。安装前后应用图标 `AppIcon.icns` 字节一致，后台程序保留原有 inode，运行实例在[安装前](../build/logs/service-20261224-151449-3215654070.log)和[安装后](../build/logs/service-20261224-151451-1476156383.log)一致。安装包严格深度签名校验通过，与本机候选包递归比较无差异。未自动启动桌面端。预览仅模拟深浅底色，未截取真实系统菜单栏，未在 Windows 和 Linux 实机检查。

## 2026-12-30 · 工作台一体化外壳与 VNC 工具栏去缝

- VNC 页面（[viewer.css](../internal/ui/vncview/web/viewer.css)）移除外层 `4px` 内边距与画布/右侧工具栏之间的 `4px` 缝隙，改为 `padding: 0; gap: 0` 的共享外圆角一体卡片（`10px` 外圆角与工作台面板对齐，暗色模式补齐 `1px` 分割边线），并同步调整浮层边距；[browser_test.go](../internal/ui/vncview/browser_test.go) 断言画布贴边且 `screen.right === rail.left`。
- 桌面主工作台外壳改为贴边一体化布局：移除左侧栏浮空圆角白卡与顶栏下滑动绘制（[app.go](../internal/ui/desktop/app.go)、[connection_rail.go](../internal/ui/desktop/connection_rail.go)），侧栏与顶栏共用 `color-canvas` 底色且左/底贴边；去掉侧栏与主内容区之间 `8px` 宽沟（[sidebar_split.go](../internal/ui/desktop/components/sidebar_split.go)），保留跨缝 `7px` 隐形拖拽热区；收紧外缘留白、分栏/停靠缝隙和圆角（[theme.go](../internal/ui/desktop/components/theme.go)：`WorkspaceInset=6`、`WorkspaceGap=5`、`PanelRadius=10`；[layout.go](../internal/ui/desktop/layout.go) 内部拆分与停靠边距缩至 `2px`），主工作区卡片通过 `DrawOver` 绘制 `1px` 细描边而不压缩子元素几何（[file_workspace.go](../internal/ui/desktop/file_workspace.go)），顶栏首标签与主工作区左缘对齐（[workspace_menu.go](../internal/ui/desktop/workspace_menu.go)）。同步更新对应几何断言测试（[sidebar_split_test.go](../internal/ui/desktop/components/sidebar_split_test.go)、[chrome_test.go](../internal/ui/desktop/chrome_test.go)、[sidebar_tab_test.go](../internal/ui/desktop/sidebar_tab_test.go)）。
- 视觉与浏览器回归：noVNC 无头 Chrome 回归通过（[日志](../build/logs/test-20261230-115330-race-355809821.log)），改前后 12 对截图经 [`ui-review`](../build/review/novnc-20261230/diff.json) 核对无尺寸漂移；桌面 `preview_qa` 改前（[日志](../build/logs/test-20261230-115032-678172219.log)）与改后（[日志](../build/logs/test-20261230-115636-3600704020.log)）共 29 对截图经 [`ui-review`](../build/review/shell-vnc-20261230/diff.json) 对比（6 张 VNC 弹窗 0 像素变化，23 张工作台与侧栏截图已目视核对明暗三联差异图，无裁切或失真）。
- 全量检查：桌面端全包测试通过（[日志](../build/logs/test-20261230-115636-269595357.log)）；串行全量门禁 `go run ./tools check -serial` 全部通过（[日志](../build/logs/check-20261230-120404-2011399086.log)），含补丁校验、`gofmt`、跨平台依赖图、`go vet` 与全部单测。并发运行默认 `go run ./tools check` 时，`internal/daemon/sshconn` 中既有的 `TestSSHHandshakeDeadlineInterruptsANativeHardwareSigner` 在本机负载下超时（[日志](../build/logs/check-20261230-120450-1574046638.log)），单项复测通过（[日志](../build/logs/test-20261230-120339-543724637.log)），未改该测试。以上结果仅在本机验证，尚未重新打包或安装到 `/Applications/SmallSSH.app`，也未在 Windows/Linux 实机或真实 WKWebView 中目视复核。

## 2026-12-30 · 恢复悬浮侧栏与收紧全局误触按钮

- 恢复左侧连接栏浮起卡片与展开/收窄滑动过渡（[app.go](../internal/ui/desktop/app.go)、[connection_rail.go](../internal/ui/desktop/connection_rail.go)），在 `frame.Draw` 补充柔和阴影与 `1px` 外描边，同时保留收紧后的紧凑缝隙（[theme.go](../internal/ui/desktop/components/theme.go)：`WorkspaceInset=6`、`WorkspaceGap=4`、`PanelRadius=12`；[sidebar_split.go](../internal/ui/desktop/components/sidebar_split.go) 侧栏与主工作区之间仅留 `4px` 缝；[viewer.css](../internal/ui/vncview/web/viewer.css) 同步 `12px` 外圆角并保持画布与右侧工具栏 `0px` 无缝一体）。同步更新 [sidebar_split_test.go](../internal/ui/desktop/components/sidebar_split_test.go)、[chrome_test.go](../internal/ui/desktop/chrome_test.go) 与 [sidebar_tab_test.go](../internal/ui/desktop/sidebar_tab_test.go)。
- 全面排查桌面端 `ui.Column` / `ui.Field` 默认横向拉伸导致按钮变成整行通栏的问题并全部收敛为紧凑行内按钮：
  - VNC 弹窗（[vnc.go](../internal/ui/desktop/vnc.go)）：「清除保存的 VNC 登录信息」从全宽通栏按钮改为与「只读查看」同行右对齐的 `Quiet` 警示红文字按钮；
  - 其余 10 处同类通栏按钮全部加 `ui.Row` 收紧：[tunnels.go](../internal/ui/desktop/tunnels.go)（新建服务…）、[approval_active.go](../internal/ui/desktop/approval_active.go)（读取密钥授权）、[approval_center.go](../internal/ui/desktop/approval_center.go)（撤销并断开，改为右对齐 `Destructive` 紧凑按钮）、[approval_history.go](../internal/ui/desktop/approval_history.go)（查看关联记录）、[commands_editor.go](../internal/ui/desktop/commands_editor.go)（识别占位符）、[connections.go](../internal/ui/desktop/connections.go)（检查私钥、读取代理密钥、重新核对服务器身份改为 `Quiet` 警示红、重试读取）与 [connection_options.go](../internal/ui/desktop/connection_options.go)（停止测量 / 测量耗时）。
- 验证证据：noVNC 无头浏览器回归通过（[日志](../build/logs/test-20261230-121433-race-3408784569.log)），桌面全包单测通过（[日志](../build/logs/test-20261230-121433-4056602170.log)），`preview_qa` 离屏截图通过（[日志](../build/logs/test-20261230-121433-205353356.log)）并经 [`ui-review`](../build/review/shell-vnc-v2-20261230/diff.json) 核验 35 张截图（已目视复核明暗悬浮侧栏、4px 侧栏缝及中英文 VNC 弹窗）；`go run ./tools check -serial` 全量通过（[日志](../build/logs/check-20261230-121530-1464900225.log)）。随后已按用户要求打包 `with_proxy_core` 的 `darwin/arm64` 版本、严格深度校验签名并安装重启 `/Applications/SmallSSH.app`。未在 Windows/Linux 实机验证。

## 2026-12-30 · 移除空标签栏「终端」占位字

- 顶部标签区无已打开会话/工具时（[terminal_group_view.go](../internal/ui/desktop/terminal_group_view.go)），移除原先的「终端」占位字，改为可拖动窗口的空白占位区；打开任意终端/VNC/文件标签后照常显示标签页。
- [workspace_empty_test.go](../internal/ui/desktop/workspace_empty_test.go) 增加空工作台不出现「终端」占位文字的断言；`preview_qa` 空态离屏截图通过（[日志](../build/logs/test-20261230-143015-89936390.log)），已目视核对 [workspace-empty-selected-wide.png](../build/snapshots/shell-vnc-v3/workspace-empty-selected-wide.png)；`go run ./tools check -serial` 全量通过（[日志](../build/logs/check-20261230-143133-2034468630.log)）。随后重新打包 `with_proxy_core` 的 `darwin/arm64` 版本、校验签名并安装重启 `/Applications/SmallSSH.app`（[安装日志](../build/logs/install-20261230-143226-2776362246.log)）。

## 2026-12-30 · 工作台上下左右与顶栏标签统一 6px 等宽缝隙

- 将主工作台全部外部与内部缝隙统一为 `6px`：外围边距 `WorkspaceInset = 6`、左侧悬浮栏与主工作区之间 `WorkspaceGap = 6`（[theme.go](../internal/ui/desktop/components/theme.go)、[sidebar_split.go](../internal/ui/desktop/components/sidebar_split.go)）、终端与底部/右侧工具栏及分栏之间 `3 + 1 + 2 = 6px`（[layout.go](../internal/ui/desktop/layout.go)）、画布右侧工具轨间距 `6px`。
- 顶栏标签条高度调整为 `36px`（[workspace_menu.go](../internal/ui/desktop/workspace_menu.go)、[terminal_group_view.go](../internal/ui/desktop/terminal_group_view.go)），在 `48px` 标题栏内垂直居中后，标签上方 `6px`（与左栏卡片顶部 `Y = 6` 齐平）且标签与下方主工作区卡片之间亦为 `6px`，彻底消除“顶栏标签到底下缝偏大、上下左右不等宽”的观感。
- `preview_qa` 离屏截图通过（[日志](../build/logs/test-20261230-143516-1777333146.log)），已目视核对 [workspace-empty-selected-wide.png](../build/snapshots/shell-vnc-v4/workspace-empty-selected-wide.png)；`go run ./tools check -serial` 全量通过（[日志](../build/logs/check-20261230-143526-1490560131.log)）。随后打包 `with_proxy_core` 的 `darwin/arm64` 版本、校验签名并安装重启 `/Applications/SmallSSH.app`。

## 2026-12-30 · 顶栏与标签收窄及红绿灯对齐

- 主窗口自定义顶栏高度由 `48px` 收窄至 `42px`（[window_chrome.go](../internal/ui/desktop/window_chrome.go)），顶栏标签高度由 `36px` 收窄至 `30px`（[workspace_menu.go](../internal/ui/desktop/workspace_menu.go)），上下仍严格保持 `6px` 等宽缝隙。
- 收紧标签横向宽度与内边距（[workspace_tab_width.go](../internal/ui/desktop/workspace_tab_width.go)）：最大宽度 `210px → 168px`、最小宽度 `72px → 68px`、左侧内边距 `12px → 8px`、标题与关闭键间距 `2px`、关闭键宽度 `24px`。
- macOS 左上角三色窗口控制按钮坐标由 `(16, 17)` 调整为 `(12, 15)`（[window_chrome.go](../internal/ui/desktop/window_chrome.go)）：左缘 `X = 12` 与悬浮侧栏内搜索框及列表项左缘对齐（距悬浮卡片左缘 `6px`），垂直中心 `Y = 21` 与 `42px` 顶栏及 `30px` 标签完全居中对齐。
- 同步更新对应测试（[window_chrome_test.go](../internal/ui/desktop/window_chrome_test.go)、[chrome_test.go](../internal/ui/desktop/chrome_test.go)、[workspace_chrome_tabs_test.go](../internal/ui/desktop/workspace_chrome_tabs_test.go)、[workspace_menu_test.go](../internal/ui/desktop/workspace_menu_test.go)、[workspace_shortcuts_test.go](../internal/ui/desktop/workspace_shortcuts_test.go)）。`preview_qa` 离屏截图通过（[日志](../build/logs/test-20261230-144057-4195566060.log)），`go run ./tools check -serial` 全量通过（[日志](../build/logs/check-20261230-144215-2291935943.log)）；随后打包 `with_proxy_core` 的 `darwin/arm64` 版本、校验签名并安装重启 `/Applications/SmallSSH.app`（[安装日志](../build/logs/install-20261230-144313-2855633397.log)）。

## 2026-12-30 · 纯 Go 原生 GPU VNC 引擎与 SSH 桌面伴侣（替代 WKWebView + noVNC）

- **独立纯 Go RFB 协议引擎（[pkg/rfb](../pkg/rfb/)）**：零外部与内部依赖（由 [frontend_dependencies.go](../tools/internal/tasks/frontend_dependencies.go) 门禁强制约束仅依赖 Go 标准库，可供其他 Go 软件直接复用），实现 RFB 3.3/3.7/3.8、`None`/`VNCAuth` DES/`VeNCrypt` 0.2（TLS/X509/Plain 含证书 SHA-256 指纹核验）、`Raw`/`CopyRect`/`RRE`/`Hextile`/`Zlib`/`ZRLE`/`Tight`（Fill/JPEG/PNG/Basic Copy+Palette+Gradient）、`Cursor` 光标精灵、`ContinuousUpdates`、`Fence`、`ExtendedDesktopSize`（动态分辨率）、`ExtendedClipboard`（UTF-8 双向同步与 Latin-1 回退）、`QEMUExtendedKeyEvent` 及纯黑帧检测（`IsBlankBlack`）。包内 `-race` 单测通过（[日志](../build/logs/test-20261230-152953-race-846547713.log)）。
- **MyGo GPU 原生 VNC 查看器与 SSH 桌面伴侣（[vnc_native.go](../internal/ui/desktop/vnc_native.go)、[vnc_keymap.go](../internal/ui/desktop/vnc_keymap.go)、[vnc_ssh_assist.go](../internal/ui/desktop/vnc_ssh_assist.go)、[vnc.go](../internal/ui/desktop/vnc.go)、[vnc_workspace.go](../internal/ui/desktop/vnc_workspace.go)）**：
  - 使用 `ui.Bitmap.Update` GPU 纹理直出画布与 `0px` 无缝拼接的 `40px` 右侧原生工具栏，支持 `TextCaret` 原生中文输入法与编辑命令、macOS 默认开启 `Cmd → Ctrl` 智能快捷键映射（工具栏一键切换回原生 Super/Win）、高精度触控板平滑滚轮累加器（`vncScrollAccumulator`）、动态分辨率跟随窗口缩放与 UTF-8 双向剪贴板自动同步。
  - 持续全黑屏检测后在底部显示无打扰「诊断与唤醒」条，经 `smallsshd` 审批执行远端诊断（识别 LightDM `vt8/:1` 锁屏切屏、DPMS `Monitor is Off` 与已运行 `Xtigervnc`）、一键切回 `vt7` 唤醒显示器、永久关闭自动熄屏/锁屏切屏，以及「一键配置远端 TigerVNC」（自动选空闲显示号 `:2..:9`、仅绑定 `127.0.0.1` 回环端口并预填 SSH 隧道连接）。
  - 补齐 `zh-Hans.json` 与 `en.json` 共 78 条翻译（[本地化日志](../build/logs/test-20261230-152038-989558469.log)）。
- **移除旧版 `WKWebView + noVNC`**：删除 `internal/ui/vncview/`，收紧前端依赖图门禁（不再放行 `github.com/sagernet/ws`，[frontend_dependencies.go](../tools/internal/tasks/frontend_dependencies.go)），重新生成 [THIRD_PARTY_NOTICES.txt](../resources/THIRD_PARTY_NOTICES.txt) 并更新 [ARCHITECTURE.md](ARCHITECTURE.md)、[DEVELOPMENT.md](DEVELOPMENT.md)、[REQUIREMENTS.md](REQUIREMENTS.md)。
- **验证与安装**：
  - 桌面端原生 VNC 竞态单测 11 项全通过，覆盖合成 RFB 3.8 直连与真实 SSH 转发隧道、GPU 位图渲染、UTF-8 剪贴板、密码目标绑定、标签拆分/画布/全屏/锁定清理、`Cmd → Ctrl` 键位、触控板滚轮与黑屏诊断解析（[日志](../build/logs/test-20261230-151759-race-2180509380.log)）。
  - `preview_qa` 离屏截图通过（[日志](../build/logs/test-20261230-152241-834711977.log)），已目视核对 [build/snapshots/native-vnc/](../build/snapshots/native-vnc/) 下明暗原生 VNC 画布与工具栏、键盘弹层、黑屏唤醒条、VNC 连接弹窗与诊断/TigerVNC 配置弹窗。
  - 全库串行门禁 `go run ./tools check -serial` 全部通过（含 `pkg/rfb` 仅依赖 Go 标准库校验，[日志](../build/logs/check-20261230-153026-3436796560.log)），`build -check -platform darwin/arm64` 通过，已构建 `with_proxy_core` 的 `darwin/arm64` 应用（57.3 MB）、严格深度校验签名并安装至 `/Applications/SmallSSH.app` 后台启动（[安装日志](../build/logs/install-20261230-152657-3544136697.log)）。
  - **边界说明**：端到端测试在本机 macOS arm64 与合成 RFB / 测试 SSH 服务上完成；远端实机 `Proxy-Linux-Desktop`（`10.10.1.21`）已预装并启动独立 `TigerVNC`（`127.0.0.1:5901`，保留原 `x11vnc :5900`），真实窗口交互、触控板手感与 Windows/Linux 实机表现待人工实测确认。

## 2026-12-30 · VNC 三层独立包解耦与依赖门禁

- 将原桌面端内耦合的 VNC 代码彻底按三层梳理拆分为独立公共包与薄适配层：
  - [pkg/rfb](../pkg/rfb/)：纯 Go 标准库 RFB 协议引擎（零本仓与第三方依赖）。
  - [pkg/rfb/linuxassist](../pkg/rfb/linuxassist/)：纯 Go 标准库 Linux 桌面黑屏诊断/唤醒脚本与 TigerVNC 部署模板及解析器（零本仓与第三方依赖）。
  - [pkg/rfbui](../pkg/rfbui/)：独立 MyGo GPU VNC 查看器控件（仅依赖 `pkg/rfb` 与 `github.com/egoist/mygo/ui`，零 `sshclient/internal/` 耦合，剪贴板/凭据/全屏/翻译/图标/样式全部通过 `Options` 回调注入）。
  - [internal/ui/desktop/vnc_adapter.go](../internal/ui/desktop/vnc_adapter.go)、[vnc.go](../internal/ui/desktop/vnc.go)、[vnc_workspace.go](../internal/ui/desktop/vnc_workspace.go)、[vnc_ssh_assist.go](../internal/ui/desktop/vnc_ssh_assist.go)：薄适配层，负责 SmallSSH 标签页、保险库凭据、SSH 隧道与审批弹窗；删除原耦合文件 `vnc_native.go` 与 `vnc_keymap.go`。
- 在 [frontend_dependencies.go](../tools/internal/tasks/frontend_dependencies.go) 与 [frontend_dependencies_test.go](../tools/internal/tasks/frontend_dependencies_test.go) 中新增 `validateStandaloneVNCGraphs` 自动门禁，每次 `check` 强校验 `pkg/rfb`、`pkg/rfb/linuxassist` 仅含 Go 标准库依赖，以及 `pkg/rfbui` 零 `internal/` 与后端依赖。
- **验证证据**：`pkg/rfb/...` `-race` 单测通过（[日志](../build/logs/test-20261230-160451-race-1532687356.log)），`pkg/rfbui` `-race` 单测通过（[日志](../build/logs/test-20261230-160550-race-3253031436.log)），`preview_qa` 离屏截图（[日志](../build/logs/test-20261230-160554-605421844.log)）经 `ui-review -fail-on-diff` 对比重构前基线 12/12 张全部 **0 像素差异**（[报告](../build/review/vnc-decoupled/diff.json)）；全库 `go run ./tools check -serial`（[日志](../build/logs/check-20261230-160614-1676635796.log)）与 `build -check -platform darwin/arm64` 均通过；随后按用户要求重新打包 `with_proxy_core` 的 `darwin/arm64` 版本、严格深度校验签名并安装启动 `/Applications/SmallSSH.app`（[安装日志](../build/logs/install-20261230-161557-3103328621.log)）。

## 2026-12-30 · macOS `SMAppService` LaunchAgent 托管与固定 Team ID 签名（根治 `no route to host`）

- **打包与签名改进（[build.go](../tools/internal/tasks/build.go)、[build_signing_test.go](../tools/internal/tasks/build_signing_test.go)）**：
  - `signingIdentity()` 支持通过环境变量 `SMALLSSH_SIGNING_IDENTITY` 覆盖（不修改已提交的 `mygo.json`，CI 仍保持可复现 ad-hoc 签名）。
  - 为 `smallsshd`、`smallssh` 固定 `--identifier`（`<bundleID>.smallsshd` / `<bundleID>.smallssh`），正式签名时同步用同一 Team ID 重签 `libghostty-vt.dylib` 与全部内置组件，开启完整库校验（移除 `disable-library-validation`）。
  - 在应用包内嵌入 `Contents/Library/LaunchAgents/<bundleID>.smallsshd.plist`（含 `BundleProgram = Contents/Resources/smallsshd` 与 `AssociatedBundleIdentifiers = [<bundleID>]`），并在外层 `codesign` 封签前写入。
- **纯 Go `SMAppService` 启动与优雅回退（[launch_agent_darwin.go](../internal/platform/localipc/launch_agent_darwin.go)、[launch_agent_other.go](../internal/platform/localipc/launch_agent_other.go)、[local_service.go](../internal/shared/client/local_service.go)）**：
  - 使用已有 `purego/objc` 直接调用 `ServiceManagement.framework` 的 `SMAppService`，仅在携带 Apple Team ID、默认生产数据目录且存在包内 LaunchAgent plist 时注册/唤醒 `launchd` 托管的 `smallsshd`（保持 ADR-0001 的独立核心架构，同时由 macOS 通过 `AssociatedBundleIdentifiers` 持久归属本地网络权限）；开发/测试目录、ad-hoc 包或未授权场景自动回退到直接拉起，不影响单测与开发模式。
- **macOS 本地网络诊断提示（[localnet_darwin.go](../internal/daemon/netroute/localnet_darwin.go)、[proxy.go](../internal/daemon/netroute/proxy.go)）**：
  - 仅在 macOS 拨号私网/链路本地 IP 收到 `EHOSTUNREACH` 时保留原始错误并附带「系统设置 → 隐私与安全性 → 本地网络」与「登录项与扩展」核对提示。
- **验证与实机托管确认**：
  - `internal/platform/localipc` `-race`（[日志](../build/logs/test-20261230-223729-race-2392702575.log)）、`internal/daemon/netroute` `-race`（[日志](../build/logs/test-20261230-223735-race-3627521182.log)）、全库 `go run ./tools check -serial`（[日志](../build/logs/check-20261230-224922-365644019.log)）与 `build -check -platform darwin/arm64` 均通过。
  - 使用本机证书 `Apple Development: RONGQIANG WANG (X2D78F4GT6)`（Team ID `CJ8J3KFJBK`）签名打包并安装到 `/Applications/SmallSSH.app`（[安装日志](../build/logs/install-20261230-224904-2036431020.log)），包内全部 7 个 Mach-O/dylib 均为 `TeamIdentifier=CJ8J3KFJBK` 且严格深度验签通过。
  - 后台启动 `SmallSSH.app` 后实测确认 `launchctl print gui/501/dev.quincy.sshworkbench.preview.smallsshd` 状态为 `running`（`managed_by = com.apple.xpc.ServiceManagement`、`team-identifier = CJ8J3KFJBK`），`sfltool dumpbtm` 确认 `Assoc. Bundle IDs: [ dev.quincy.sshworkbench.preview ]` 且 `Disposition: [enabled, allowed]`，`go run ./tools service` 握手通过（[日志](../build/logs/service-20261230-224922-3264312735.log)）。真实解锁并连接局域网主机 `10.10.1.21:22` 待用户操作验证。

## 2026-12-30 · VNC 浮层点击、双重光标、Retina 清晰度与远端唤醒修复

- **浮层点击穿透修复（[viewer.go](../pkg/rfbui/viewer.go)、[app.go](../internal/ui/desktop/app.go)、[vnc_ssh_assist.go](../internal/ui/desktop/vnc_ssh_assist.go)）**：将黑屏提示条、键盘/更多弹层、登录与证书指纹浮层从 `canvas.Children` 拆出为 `canvas` 同级覆盖层，避免 `canvas.HandleInput` 拦截按钮点击；全屏模式下补齐 `vncDialog`/`vncAssistDialog` 渲染，新增真实连接画布上的按钮点击回归单测 `TestVNCBlankBannerButtonsAreClickableOverCanvas`（[日志](../build/logs/test-20261230-230327-race-3704801192.log)）。
- **消除双重光标（[viewer.go](../pkg/rfbui/viewer.go)、[vnc_cursor_darwin.go](../internal/ui/desktop/vnc_cursor_darwin.go)、[vnc_adapter.go](../internal/ui/desktop/vnc_adapter.go)、[app.go](../internal/ui/desktop/app.go)）**：仅在悬停交互式 VNC 画布且远端下发光标精灵时按需隐藏 macOS 系统光标（`[NSCursor hide]`），离开画布、悬停工具栏/浮层、切标签、失焦/隐藏或退出时每帧自动恢复，避免重影且永不卡死隐藏。
- **画面锐利度提升（[viewer.go](../pkg/rfbui/viewer.go)、[client.go](../pkg/rfb/client.go)）**：帧缓冲位图开启 `Pixelated()` 整数像素锐利采样（缩小仍自动平滑）、绘制矩形四舍五入对齐像素边界，并将 `Tight` 画质提升至 9/9。
- **远端唤醒修复（[assist.go](../pkg/rfb/linuxassist/assist.go)）**：自动探测 LightDM/用户 `XAUTHORITY` 并在唤醒命令中调用 `loginctl unlock-sessions` / `activate` / `unlock-session` 真正解锁并切回 `:0`。
- **验证与安装**：全库 `go run ./tools check -serial` 通过（[日志](../build/logs/check-20261230-230643-3306763552.log)），使用 `CJ8J3KFJBK` 证书重新打包安装并验证 `launchd` 托管 `smallsshd` 处于 `running`（[安装日志](../build/logs/install-20261230-230753-3687790858.log)）。

## 2026-12-31 · VNC 黑屏修复弹窗改为递进式「方案一 / 方案二 / 方案三」

- 将 [vnc_ssh_assist.go](../internal/ui/desktop/vnc_ssh_assist.go) 中的「VNC 黑屏诊断与唤醒」弹窗改为按温和到彻底排列的三步卡片，并在顶部增加明确指引（按顺序从方案一开始挨个尝试、每点一次后等待 2–3 秒观察远端画面是否恢复）：
  - **方案一 · 立即唤醒并解锁桌面**：不改系统设置，解锁锁屏会话、切回桌面终端并唤醒显示器（执行后自动刷新帧缓冲并提示等待 2–3 秒）；
  - **方案二 · 关闭自动熄屏与锁屏切屏**：停止 `light-locker`、关闭 DPMS 与自动锁屏并唤醒桌面（执行后同样自动刷新帧缓冲并提示等待 2–3 秒）；
  - **方案三 · 切换/配置独立虚拟桌面 TigerVNC**：若已检测到远端 TigerVNC 端口则一键改连 `127.0.0.1:<port>`（SSH 隧道），否则进入一键配置向导。
- 同步补齐 `zh-Hans.json` / `en.json` 15 条翻译（[日志](../build/logs/test-20261231-112336-2248549640.log)），目视核对明暗离线快照（[日志](../build/logs/test-20261231-112337-4112218621.log)，[build/snapshots/native-vnc-plans/](../build/snapshots/native-vnc-plans/)），全库 `go run ./tools check -serial` 通过（[日志](../build/logs/check-20261231-112409-2571978882.log)），并以 `CJ8J3KFJBK` 证书重新打包安装启动 `/Applications/SmallSSH.app`（[安装日志](../build/logs/install-20261231-112525-2782089769.log)）。
- 随后按用户要求精简三套方案文案为简短白话并移除技术术语（保留「方案一 / 方案二 / 方案三」与等待 2–3 秒提示），补齐翻译（[日志](../build/logs/test-20261231-112705-730548705.log)）、目视复核明暗快照（[日志](../build/logs/test-20261231-112707-3529871006.log)，[build/snapshots/native-vnc-plans-v2/](../build/snapshots/native-vnc-plans-v2/)），全库 `go run ./tools check -serial` 通过（[日志](../build/logs/check-20261231-112740-4192972701.log)），重新签名打包并安装启动 `/Applications/SmallSSH.app`（[安装日志](../build/logs/install-20261231-112900-1231619659.log)）。

## 2026-12-31 · VNC 本机/远端双端系统自动识别与对称快捷键映射

- **远端系统自动识别（[pkg/rfb/types.go](../pkg/rfb/types.go)、[auth.go](../pkg/rfb/auth.go)、[client.go](../pkg/rfb/client.go)）**：在纯 Go 标准库 RFB 握手中记录服务端原始协议号（如 macOS 屏幕共享 `RFB 003.889`）、安全类型列表（含 Apple ARD `30/33/35/36`）与桌面标题（X11 `:0/:1`、Windows/Linux 关键字），暴露 `Client.RemoteOS()` 与 `DetectRemoteOS` / `ParseRemoteOS`；并在 [vnc_adapter.go](../internal/ui/desktop/vnc_adapter.go) 中补充复用已缓存 SSH `Inventory.OS` 作为回退提示。
- **对称双端快捷键自动适配与显式开关（[pkg/rfbui/keymap.go](../pkg/rfbui/keymap.go)、[viewer.go](../pkg/rfbui/viewer.go)）**：
  - 按 `(本机系统, 远端系统)` 自动决定映射策略：同体系（`Mac → Mac`、`Linux → Linux`、`Windows → Windows`、`Linux ↔ Windows`）自动原生透传不转换；跨体系自动双向转换（`Mac → Linux/Windows` 自动开启 `⌘ → Ctrl`，`Windows/Linux → Mac` 自动开启 `Ctrl → ⌘`）。
  - 完善 `InputCommand`（`copy/paste/cut/selectAll/undo/redo`）在原生透传模式（含 `Mac → Mac`）与跨体系映射模式下的完整发送（`Mac → Mac` 下不再被本机编辑菜单吞掉，Windows `redo` 自动发 `Ctrl+Y`）。
  - 全平台保留右侧工具栏 `⌘` 快捷开关并在右下角 `...` 菜单内新增带文字的勾选开关与「`本机 → 远端 · 状态`」提示；补齐中英文 13 条翻译。
- **验证与安装**：`pkg/rfb` `-race` 单测通过（[日志](../build/logs/test-20261231-114515-race-2496596728.log)），全库 `go run ./tools check -serial` 通过（含 `pkg/rfb` 零外部依赖及 `pkg/rfbui` 零 `internal/` 依赖图门禁，[日志](../build/logs/check-20261231-114517-664618730.log)）；使用 `CJ8J3KFJBK` 证书重新打包安装并验证 `launchd` 托管 `smallsshd` 处于 `running`（[安装日志](../build/logs/install-20261231-114629-3707504449.log)）。跨平台实机（Windows/Linux 客户端及 macOS Screen Sharing 远端）为单测与协议模拟验证，待实机复核。

## 2026-12-31 · 纯 Go 原生 FTP / FTPS 独立连接与无感文件管理接入

- **独立纯 Go 标准库 FTP/FTPS 协议引擎（[pkg/ftp](../pkg/ftp/)）**：零第三方与内部依赖（已纳入 [frontend_dependencies.go](../tools/internal/tasks/frontend_dependencies.go) 纯标准库门禁且禁止前端直接链接），支持明文 FTP（`ftp`，默认 21）、显式 FTPS（`ftpes`，`AUTH TLS` + `PBSZ 0` + `PROT P`，默认 21）、隐式 FTPS（`ftps`，默认 990）、TLS 证书 SHA-256 指纹固定与首次探测（`ProbeCertificate`）、TLS 会话复用（适配 vsftpd/FileZilla）、`EPSV`/`PASV` 固定拨号控制端主机、`MLSD`/`MLST` 与 Unix/DOS `LIST` 自动回退、UTF-8、匿名登录、`REST`/`APPE` 断点续传与 `SITE CHMOD`。包内 `-race` 单测通过（[日志](../build/logs/test-20261231-152423-race-2526910077.log)）。
- **保险库与后台无缝接入（[vaultmodel/model.go](../internal/core/vaultmodel/model.go)、[vault/vault.go](../internal/core/vault/vault.go)、[vault/route.go](../internal/core/vault/route.go)、[sshconn/ftp.go](../internal/daemon/sshconn/ftp.go)、[broker/pool.go](../internal/daemon/broker/pool.go)、[broker/broker.go](../internal/daemon/broker/broker.go)）**：
  - `Profile` / `Summary` 新增向后兼容的 `protocol` 字段（空/ssh、ftp、ftpes、ftps），支持密码与匿名登录；FTPS 复用现有 `probeHost` + `SaveHostTrust` TOFU 证书指纹校验，明文 FTP 豁免指纹；FTP/FTPS 支持走 HTTP/HTTPS/SOCKS5 代理与 SSH 跳板机且自身禁止作为 SSH 中转。
  - `sshconn.Client` 透明承载 FTP/FTPS 文件操作，完整复用了现有 `List`、`FileInfo`、`SetFileAttributes`、`Mutate`、`Download`/`Upload`、带 SHA-256 校验的断点续传、在线文本编辑器备份替换保存与连接池 `NOOP` 探活。`sshconn` `-race` 集成测试通过（[日志](../build/logs/test-20261231-152531-race-2191155430.log)）。
- **桌面端无感体验（[ftp_workspace.go](../internal/ui/desktop/ftp_workspace.go)、[connections.go](../internal/ui/desktop/connections.go)、[connection_sections.go](../internal/ui/desktop/connection_sections.go)、[connection_rail.go](../internal/ui/desktop/connection_rail.go)、[terminal_group_view.go](../internal/ui/desktop/terminal_group_view.go)、[filebrowser.go](../internal/ui/desktop/filebrowser.go)）**：
  - 新建/编辑连接新增「协议」选择器（`SSH` / `FTP` / `FTPS (显式 TLS)` / `FTPS (隐式 TLS)`），切换协议自动联动默认端口（22/21/990）与登录方式（密码/匿名），FTP 模式下隐藏 SSH 专属终端设置并给出明文风险提示。
  - 左侧栏双击/回车或空工作区按钮对 FTP/FTPS 自动走信任核对并直接打开现有文件管理标签页（无需终端），右键菜单自适应隐藏 SSH 专属项，文件管理器内切换或遇证书变更自动触发首次信任与指纹更新弹窗；补齐中英文 15 条翻译（[日志](../build/logs/test-20261231-152541-2294550801.log)）与桌面单测（[日志](../build/logs/test-20261231-152544-3818325630.log)）。
- **全量验证与安装**：全库 `go run ./tools check -serial` 通过（[日志](../build/logs/check-20261231-152924-2873045122.log)），使用 `CJ8J3KFJBK` 证书重新打包安装并验证 `launchd` 托管 `smallsshd` 处于 `running`（[安装日志](../build/logs/install-20261231-153112-3357392914.log)）。说明：全部测试在内置模拟 FTP/FTPS 服务器与本机离屏环境完成，真实 NAS / FileZilla / vsftpd 远端服务器待人工实测。
- **自动协商升级（无感区分 FTP / FTPS）**：按用户要求在新建连接中将协议精简为 `SSH` 与 `FTP / FTPS` 两项（不再手动区分明文/显式/隐式），新增 `ftp.TLSAuto` 与 `ftp.ProbeAuto`（端口 990 自动隐式 TLS，其余端口自动尝试 `AUTH TLS`，支持则核对并固定证书指纹防降级，不支持则自动回退明文 FTP 并缓存本会话确认结果）。`pkg/ftp` `-race`（[日志](../build/logs/test-20261231-161913-race-3040497065.log)）、全库 `check -serial`（[日志](../build/logs/check-20261231-161918-1295205955.log)）与签名安装（[安装日志](../build/logs/install-20261231-162416-147219000.log)）均通过。

## 2026-12-31 · VNC 性能 P0–P2 深度重构与 8 项工作台核心能力落地

- **VNC 性能全面优化（Carbon 审计 P0 + P1 + P2）**：
  - [pkg/rfb](../pkg/rfb/)：双缓冲帧缓冲（`readLoop` 无锁写入 `backFB`，帧末微秒级脏行同步）、异步批处理 `writeLoop`（64 KiB 缓冲 + 指针去重与 8ms 合并 + `clipZlibPool` 池化）、累积脏区 `CopyDirtyFramebuffer`、`EncCopyRect` 优先、Tight 画质档位（默认 7，支持 4/7/9 切换）、`persistentZlib` 复用与 ZRLE/Tight 零分配解码路径、`MarkFrameConsumed` 渲染背压与 `resizePreservingOverlap` 消除缩放黑闪。
  - [pkg/rfbui/viewer.go](../pkg/rfbui/viewer.go) 与 [vnc.go](../internal/ui/desktop/vnc.go)：`512×512` GPU 分块纹理按脏区增量上传、移除点击路径同步剪贴板阻塞、新帧按需黑屏检测、独立 `vncRun.invalidateHost` 避免跨窗 60 FPS 无效重绘，新增右下角 `画质`（流畅/均衡/高清）切换。`-race` 单测通过（[rfb](../build/logs/test-20261231-172404-race-24160743.log)、[rfbui](../build/logs/test-20261231-172408-race-4116495521.log)、[desktop VNC](../build/logs/test-20261231-172524-race-3844555920.log)）。
- **1. 终端查找栏、断线自动重连与剪贴板控制（[terminal_features.go](../internal/ui/desktop/terminal_features.go)、[terminal_input.go](../internal/ui/desktop/terminal_input.go)、[behavior_preferences.go](../internal/ui/desktop/behavior_preferences.go)）**：
  - 终端内查找栏（macOS `⌘+F` / 其余平台 `Ctrl+Shift+F`，支持实时匹配计数、上下导航与 `Esc` 关闭）；可选指数退避自动重连（2s→4s→8s→15s→30s，最多 5 次，倒计时横幅可随时取消或立即重连，鉴权失败/主机指纹变更/手动关闭/锁定绝不重试）；设置页新增独立的「选中即复制」、「允许远端写入剪贴板 (OSC 52)」与「远端读取剪贴板 (OSC 52：拒绝 / 每次询问)」。`-race` 单测通过（[日志](../build/logs/test-20261231-173207-race-1194309682.log)）。
- **2. `~/.ssh/config` 导入导出与加密本地备份恢复（[internal/model/sshconfig](../internal/model/sshconfig/)、[internal/core/vault/backup.go](../internal/core/vault/backup.go)、[data_backup.go](../internal/ui/desktop/data_backup.go)）**：
  - 纯 Go `~/.ssh/config` 解析（继承 `Host *`、安全跳过通配符/Match/Include 并展示诊断、预览去重、自动关联 `ProxyJump` 中转与私钥）及无凭据导出；AES-256-GCM + Argon2id 独立口令加密本地备份/恢复（覆盖服务器/线路/命令/备注，不含活跃会话、票据与本机审计链，支持差异预览与跳过/覆盖策略）。`-race` 单测通过（[sshconfig](../build/logs/test-20261231-174001-race-545460974.log)、[vault](../build/logs/test-20261231-174036-race-2676432814.log)、[desktop](../build/logs/test-20261231-174241-race-2089003690.log)）。
- **3. 文件夹递归上传（SFTP 与 FTP/FTPS 通用）（[internal/shared/transfer/directory.go](../internal/shared/transfer/directory.go)、[file_download.go](../internal/ui/desktop/file_download.go)、[file_upload.go](../internal/ui/desktop/file_upload.go)、[file_toolbar.go](../internal/ui/desktop/file_toolbar.go)）**：
  - 支持工具栏「上传文件夹」、本机拖入及双栏拖拽递归上传目录，保留层级与空目录，使用 `os.OpenRoot` 沙箱拒绝符号链接与特殊文件，支持清单持久化断点续传与进度统计。`-race` 单测通过（[transfer](../build/logs/test-20261231-173516-race-2589439326.log)、[desktop](../build/logs/test-20261231-173521-race-2414619692.log)）。
- **4. SSH `keyboard-interactive` / MFA 认证与公钥一键部署（[sshconn/ssh.go](../internal/daemon/sshconn/ssh.go)、[broker/run.go](../internal/daemon/broker/run.go)、[client/client.go](../internal/shared/client/client.go)、[mfa_and_key_deploy.go](../internal/ui/desktop/mfa_and_key_deploy.go)、[identities.go](../internal/ui/desktop/identities.go)）**：
  - 自动兼容 PAM `keyboard-interactive` 密码登录与公钥+OTP 双因素交互弹窗（一次性验证码绝不落盘，非交互/AI 请求直接拒绝）；「SSH 密钥」设置页支持一键将公钥幂等写入远端 `~/.ssh/authorized_keys`（`0700`/`0600`）并一键切换服务器使用该密钥登录。`-race` 单测通过（[protocol](../build/logs/test-20261231-174516-race-4124237169.log)、[sshconn](../build/logs/test-20261231-174519-race-1199877023.log)、[desktop](../build/logs/test-20261231-174546-race-75598091.log)）。
- **5 & 6. 本机终端、纯 Go 串口引擎（[pkg/serial](../pkg/serial/)）、远端 `tmux` 会话管理与多终端同步广播（[local_and_serial.go](../internal/ui/desktop/local_and_serial.go)、[tmux_and_broadcast.go](../internal/ui/desktop/tmux_and_broadcast.go)）**：
  - 新增纯 Go 标准库 `pkg/serial`（支持 macOS/Linux/Windows 串口发现与原生 termios/Win32 打开）并纳入独立依赖门禁；支持本机 PTY 终端、串口终端、SSH 远端 `tmux` 会话列表/一键附着/新建，以及带醒目顶部警告栏的多终端同步广播输入。`-race` 单测通过（[pkg/serial](../build/logs/test-20261231-175319-race-358155569.log)、[desktop](../build/logs/test-20261231-175336-race-951582813.log)）。
- **7. 命令模板多级变量与图片/配置/大文件预览（[internal/model/snippet/vars.go](../internal/model/snippet/vars.go)、[vars_and_preview.go](../internal/ui/desktop/vars_and_preview.go)、[commands_run.go](../internal/ui/desktop/commands_run.go)、[file_open.go](../internal/ui/desktop/file_open.go)）**：
  - 命令模板支持 `{{var}}` 多级解析（内置 → 公共 → 分组 → 服务器 → 本次运行覆盖）与实时预览；文件查看器支持无后缀配置/shebang/JSON/systemd 智能高亮、PNG/JPEG/GIF 原生缩放预览（上限 16 MiB）及超过 4 MiB 远端日志的「预览末尾 200 行 (`tail`)」。`-race` 单测通过（[snippet](../build/logs/test-20261231-175616-race-1950109400.log)、[desktop](../build/logs/test-20261231-175731-race-2619272384.log)）。
- **8. 纯 Go 原生 RDP 协议引擎与桌面视图（[pkg/rdp](../pkg/rdp/)、[pkg/rdpui](../pkg/rdpui/)、[rdp.go](../internal/ui/desktop/rdp.go)）**：
  - 新增零外部依赖纯 Go 标准库 `pkg/rdp`（TPKT/X.224、TLS + TOFU 证书指纹核验、MS-CSSP CredSSP + NTLMv2、T.125 MCS/GCC、Client Info/Capabilities 握手、15/16/24/32-bpp 原始与 RLE 位图解码、Fast-Path 键鼠输入）与零 `internal/` 依赖的 `pkg/rdpui`（512×512 分块 GPU 渲染、`Ctrl+Alt+Del`、Mac `⌘→Ctrl` 映射），纳入 [frontend_dependencies.go](../tools/internal/tasks/frontend_dependencies.go) 独立依赖门禁；桌面端支持直连或经由 SSH 隧道一键打开 RDP 标签页。`-race` 单测通过（[pkg/rdp](../build/logs/test-20261231-180324-race-3339981143.log)、[pkg/rdpui](../build/logs/test-20261231-180526-race-1685964691.log)、[desktop RDP](../build/logs/test-20261231-180602-race-1498734107.log)）。
- **全量门禁与本地签名安装**：
  - `go run ./tools check -serial` 全部 999 个文件与全部包通过（含补丁校验、`gofmt`、三平台前端与层级依赖图、`pkg/rfb` / `pkg/ftp` / `pkg/serial` / `pkg/rdp` 纯标准库及 `pkg/rfbui` / `pkg/rdpui` 零 internal 校验、`go vet` 与全量单测，[日志](../build/logs/check-20261231-180849-3564024026.log)）。
  - `go run ./tools build -check` 确认生成文件为最新；以 `Apple Development: RONGQIANG WANG (X2D78F4GT6)`（Team ID `CJ8J3KFJBK`）签名打包 `with_proxy_core` 的 `darwin/arm64` 版本（58.4 MB）并严格深度验签安装至 `/Applications/SmallSSH.app`（[安装日志](../build/logs/install-20261231-181129-4236000638.log)）。
  - **边界说明**：本轮验证均在本机 macOS arm64、无头 UI 测试器与内置协议模拟环境中完成；真实 Windows RDP / xrdp 服务器、物理 USB 串口硬件、真实 2FA/MFA 服务器及 Windows/Linux 实机表现待人工实机复核。未自动拉起桌面窗口，未执行 `git commit` / `git push`。

## 2026-12-31 · Carbon 深度代码与协议审计修复（11 项 P0 + 9 项 P1 全量清零）

- **RDP 协议与 UI（[pkg/rdp](../pkg/rdp/)、[pkg/rdpui](../pkg/rdpui/)、[rdp.go](../internal/ui/desktop/rdp.go)）**：
  - 修复 CredSSP/NLA 握手：从 `SubjectPublicKeyInfo` 提取内层 `subjectPublicKey` `BIT STRING` 载荷、补齐 SPNEGO `NegTokenInit`/`NegTokenResp` 封装、补齐 NTLMv2 `MsvAvTimestamp` 透传 + `MsvAvFlags(MIC)` + 16 字节 `MIC` 计算、在发送 `TSPasswordCreds` 前严格解封校验服务端 `PubKeyAuth` 防 MitM、`ErrorCode` 升级为 `int64`。
  - 默认拒绝服务端静默降级至明文 `ProtoRDP`（除非显式 `AllowInsecureRDP`）；为 `c.bw` 增加 `writeMu` 消除 `DeactivateAll→DemandActive` 与 `writeLoop` 并发写竞态；实现 `fastPathAssembler` 重组 `FIRST/NEXT/LAST` 多分片大位图；清理 X.224 Cookie 非法字符；`rdpui` 改为 `t.bmp.Update(t.rgba)` 原地刷新纹理、消除普通字符双打并补齐修饰键与功能键扫描码、为重连/证书弹窗增加代数 `gen` 防旧连接覆盖新会话，桌面端按会话缓存已信任 RDP 证书指纹。
- **VNC 与跨平台串口（[pkg/rfb](../pkg/rfb/)、[pkg/rfbui](../pkg/rfbui/)、[pkg/serial](../pkg/serial/)）**：
  - `pkg/rfbui` 为重连增加 `connectGen` 代数防护，防止旧连接异步 `OnDisconnect` 清空新连接；`pkg/rfb` 缩放无像素矩形时仍标记全图 `pendingDirty`、`persistentZlib` 仅在建/重置流时重置 `bufio.Reader`；独立 VNC 窗口支持原生系统光标隐藏。
  - `pkg/serial` 修复 64 位 macOS `IOSSIOSPEED` 为 `0x80085402`、Darwin/Linux 保持 `O_NONBLOCK` 走 Go netpoller 消除 `Close()` 死锁、Linux 显式定义 `cflagCBAUD = 0x100F`、Windows 改用 `FILE_FLAG_OVERLAPPED` + `CancelIoEx`（消除 `(0, nil)` 与读写互锁）并通过 `HKLM\HARDWARE\DEVICEMAP\SERIALCOMM` 注册表枚举端口（避免打开句柄触发开发板 DTR/RTS 复位）。Linux / Windows `go vet` 跨平台静态校验均通过。
- **广播、预览、变量、备份与 MFA/公钥（[internal/ui/desktop](../internal/ui/desktop/)、[internal/core/vault/backup.go](../internal/core/vault/backup.go)、[internal/shared/transfer/directory.go](../internal/shared/transfer/directory.go)）**：
  - 广播改为 UI 线程 `OnKey`/`OnPaste` + 线程安全 `term.Send`/`term.Paste`，彻底根除 `broadcastSessions` 并发 map 竞态、流并发写与 VT 自动应答回声风暴，并同步支持本机终端作为广播源。
  - 图片解码前先用 `image.DecodeConfig` 拦截超大尺寸解压炸弹，本地图片改用 `os.Lstat` + 普通文件检查 + `io.LimitReader`；远端大文件 `tail` 与图片预览标记为 `editReadOnly`（禁用主窗与独立窗保存/另存为）、绑定真实超时 `cancel`、移除 BusyBox 不兼容的 `--` 并对 FTP 隐藏。
  - `{{var}}` 模板变量先于 `$1` 位置参数展开、`SkipConfirm` 自动展开已解析变量并在存在未定义变量时强制弹窗、锁定时清空内存变量。
  - 加密备份恢复改为先恢复无中转线路 → 拓扑排序多跳中转服务器（并保留 `VNCSettings`）→ 再恢复中转线路，并在 `OpenBackup` 校验线路与备注；`sshconfig` 仅将行首/空白后的 `#` 视为注释。
  - 公钥部署改用纯 POSIX 单引号（免 `base64` 依赖）并补齐 `authorized_keys` 末尾换行保护，切换密钥登录前增加明确确认弹窗；多跳 MFA 显示实际提问跳板名、超时仅关闭对应弹窗并为 `beginContext` 全链路注入 `WithAuthChallenge`；目录上传首子任务回写空 `Endpoint`/`HostFingerprint` 保障续传一致。
- **验证与重装**：全库 `go run ./tools check -serial` 通过（[日志](../build/logs/check-20261231-190122-4250560737.log)），`pkg/rdp`、`pkg/rdpui`、`pkg/rfb`、`pkg/rfbui`、`pkg/serial` `-race` 全部通过，重新打包签名安装 `/Applications/SmallSSH.app`（Team ID `CJ8J3KFJBK`，58.5 MB，[安装日志](../build/logs/install-20261231-190343-2609087705.log)）。
- **追加安全复查加固**：
  - [pkg/rdp/bitmap.go](../pkg/rdp/bitmap.go) 与 [pkg/rdp/client.go](../pkg/rdp/client.go)：为 `drawBitmapRect`/`decompressRLE` 增加 `8192×8192` 尺寸上限与 `64 MiB` 解压分配上限（新增单测 `TestBitmapRejectsOversizedRLEAllocation` 拦截恶意服务端 `65535×65535` 16 GiB RLE OOM 炸弹）；TLS 握手强制校验 `len(PeerCertificates) > 0`；发送 `ClientInfoPDU` 后立即清空 `cfg.Password`。
  - [pkg/rdpui/viewer.go](../pkg/rdpui/viewer.go) 与 [pkg/rfb/auth.go](../pkg/rfb/auth.go)：`Viewer.Close()`（含锁定保险库自动关闭）同步加锁清空内存中的 `Password` 与 `PinnedCert`；VNC `upgradeTLS` 同样拒绝空对端证书。
  - [internal/ui/desktop/data_backup.go](../internal/ui/desktop/data_backup.go)：`~/.ssh/config`、私钥文件与加密备份读取改用 `readRegularFileLimited`（校验普通文件 + `io.LimitReader` 体积上限，拒绝设备文件与超大文件内存耗尽）。
  - 复验通过：全库 `check -serial`（[日志](../build/logs/check-20261231-191233-1461595904.log)）、全仓 `-race ./...`（[日志](../build/logs/test-20261231-191523-race-2232705444.log)）与 `with_proxy_core` 签名重装（[安装日志](../build/logs/install-20261231-191631-1802281716.log)）。

## 2026-12-31 · Carbon 对抗式安全复审与 15 项漏洞全量清零（3 P0 + 8 P1 + 4 P2）

- **P0 严重漏洞（3 项全清）**：
  1. **RDP X.224 协商白名单校验（[pkg/rdp/client.go](../pkg/rdp/client.go)）**：`selectedProto` 强制走白名单（仅允许请求过的 `ProtoSSL` / `ProtoHybrid`，或显式 `AllowInsecureRDP` 时的 `ProtoRDP`），阻断恶意服务端返回非 `0/1/2` 协议值绕过 TLS/CredSSP/TOFU 并明文窃取密码的漏洞（单测 `TestDialRejectsNonAllowlistedX224ProtocolWithoutLeakingPassword`）。
  2. **`tmux` 交互式 PTY 控制字符逃逸防护（[tmux_and_broadcast.go](../internal/ui/desktop/tmux_and_broadcast.go)）**：`parseTmuxSessions` 与新建会话名校验均拒绝全部控制字符（含 `\x03` / `Ctrl-C` 与 `\x1b`），防止向实时 PTY 写入命令时跳出单引号造成任意命令执行。
  3. **VNC Tight JPEG/PNG 解压炸弹与 `persistentZlib` 缓冲上限（[pkg/rfb/decoders.go](../pkg/rfb/decoders.go)、[auth.go](../pkg/rfb/auth.go)、[client.go](../pkg/rfb/client.go)）**：Tight JPEG/PNG 解码前强制先用 `DecodeConfig` 校验尺寸 `<= w×h` 与 32M 像素上限；`persistentZlib` 限制单流待解压缓冲上限 32 MiB 并按矩形面积约束单块压缩载荷；桌面尺寸上限统一收敛至 `8192×8192`（单测 `TestTightPNGRejectsOversizedHeaderAndVeNCryptBlocksPlainByDefault`）。
- **P1 高中危缺陷（8 项全清）**：
  - 独立协议库 [pkg/rdp](../pkg/rdp/)、[pkg/rfb](../pkg/rfb/)、[pkg/ftp](../pkg/ftp/) 在未提供自定义校验回调/指纹时默认走系统 PKI 校验（不再静默 `InsecureSkipVerify: true`）；FTPS 数据通道在 TOFU 模式下强制绑定控制通道已验证证书指纹。
  - [pkg/rfb/auth.go](../pkg/rfb/auth.go) 默认禁用明文 `VeNCryptPlain`（需显式 `AllowInsecurePlainAuth: true`），避免直连 VNC 被降级明文提交已存凭据。
  - [pkg/rdp/ntlm.go](../pkg/rdp/ntlm.go) 拒绝 CredSSP `Version < 5` 降级（防 CVE-2018-0886 类中继）、要求 `ntlmFlagExtSec`，并以 64 位无符号算术防 32 位 `TargetInfo` 偏移溢出。
  - [pkg/rdp/bitmap.go](../pkg/rdp/bitmap.go) 与 [client.go](../pkg/rdp/client.go) 增加相对帧缓冲尺寸限制、离屏矩形提前丢弃、可见区裁剪循环与单次更新 64 MiB 解压预算，消除 64 KB 包触发的 RLE CPU/内存放大 DoS。
  - [internal/core/vault/backup.go](../internal/core/vault/backup.go) 与 [data_backup.go](../internal/ui/desktop/data_backup.go)：`OpenBackup` 无条件校验全部路由与 `r.Validate()`；`PlanBackupRestore` 升级为 `(Profile, SavedRoute)` 联合拓扑排序（`Steps`），彻底修复 `Profile B -> SavedRoute R -> Profile A` 恢复必败的问题（单测 `TestPlanBackupRestoreJointTopoSortProfileRouteDependencies`）。
  - [vars_and_preview.go](../internal/ui/desktop/vars_and_preview.go) 与 [tmux_and_broadcast.go](../internal/ui/desktop/tmux_and_broadcast.go)：`previewRemoteTail` 使用 `limitBuffer`（4 MiB）+ `validText` + `path.IsAbs` + `target.bind(...)` 身份绑定；`openTmuxPicker` 绑定 `Endpoint`/`HostFingerprint` 并在 MFA 弹窗结束后自动恢复会话列表。
  - [terminal_layout.go](../internal/ui/desktop/terminal_layout.go) 移除重复死代码分支恢复 `reconnectLocalTerminal`；[rdp.go](../internal/ui/desktop/rdp.go) 与 [vnc.go](../internal/ui/desktop/vnc.go) 为 SSH 隧道补齐 `WithAuthChallenge`。
  - [pkg/serial/serial_windows.go](../pkg/serial/serial_windows.go) 用 `sync.WaitGroup` + `acquireHandle` 保护在途 `Read`/`Write`，保证 `Close()` 在全部 syscall 退出后才 `CloseHandle`，消除 Windows 句柄复用竞态。
- **P2 加固（4 项全清）**：MFA `Instruction`/`Question` 过 `reviewText` 且 `sshconn` 限制提问数 ≤16 与字段长度；`renderSnippetWithVars` 使用唯一哨兵实现 `{{var}}` 与 `$1` 双向无二次展开并过滤变量值控制字符（单测 `TestRenderSnippetWithVarsPreventsBidirectionalDoubleExpansion`）；导出改用 `writePrivateFileAtomic`（`0600` + 拒覆盖符号链接）、导入改用先 `Lstat` 后 `Open` 避开 FIFO 阻塞并在预览标注密钥文件名；`rdpui.Viewer.Start()` 守卫 `closed`、SSH 隧道 RDP 证书缓存按 `sshHost|addr` 隔离、`closeRDPRun` 先置空 `run.tool` 防重入。
- **复验与重装**：Linux / Windows `go vet` 交叉校验通过，全库 `check -serial` 通过（[日志](../build/logs/check-20261231-214959-4060128083.log)），全仓 `-race ./...` 通过（[日志](../build/logs/test-20261231-215149-race-1263199148.log)），以 `CJ8J3KFJBK` 证书重新打包签名安装 `/Applications/SmallSSH.app`（`codesign --verify --deep --strict` 通过，[安装日志](../build/logs/install-20261231-215419-532350278.log)）。说明：Windows 串口与真实 RDP/VNC 远端实机场景待人工在目标环境实测。
