# pkg/rfbui

基于 `pkg/rfb` 与 MyGo（`github.com/egoist/mygo/ui`）构建的独立 GPU 原生 VNC 查看器控件，不依赖任何 `sshclient/internal/...` 业务包，可供其他 MyGo 桌面应用直接复用。

## 依赖边界

- 允许依赖：Go 标准库、`pkg/rfb`、`github.com/egoist/mygo/ui`
- 禁止依赖：`sshclient/internal/...`（包括保险库、SSH 守护进程、桌面主程序、本地化目录、自定义组件库），由 `tools/internal/tasks/frontend_dependencies.go` 自动校验。

## 提供的能力

- `Viewer`：GPU 纹理直出画布（`ui.Bitmap.Update`）、远端光标精灵、自适应分辨率、1:1/等比缩放、无缝 40px 控制栏、组合键弹层、原生登录与 TLS 证书指纹浮层、长时间全黑提示条。
- `MapKeyEvent` / `XTScancode`：MyGo 键盘事件到 X11 keysym 与 QEMU XT 扫描码映射，支持 macOS `Cmd → Ctrl` 智能映射与中文输入法 `TextCaret` 提交。
- `ScrollAccumulator`：高精度触控板平滑滚动累加器与传统鼠标滚轮适配。
- 通过 `Options` 回调注入剪贴板、凭据持久化、全屏、翻译、图标和按钮样式，与宿主应用完全解耦。
