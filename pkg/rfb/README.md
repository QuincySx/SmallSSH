# pkg/rfb

独立、零外部依赖的纯 Go RFB / VNC 客户端协议引擎（仅使用 Go 标准库），可直接被本仓库以外的其他 Go 软件复用或独立抽仓。

## 特性

- **协议版本**：RFB 3.3 / 3.7 / 3.8
- **认证与安全**：
  - `None`（类型 1）
  - `VNCAuth`（类型 2，DES 挑战应答）
  - `VeNCrypt` 0.2（类型 19：`Plain`、`TLSNone`/`TLSVnc`/`TLSPlain`、`X509None`/`X509Vnc`/`X509Plain`，支持回调核对服务端证书 SHA-256 指纹）
- **像素编解码**：
  - `Raw`、`CopyRect`、`RRE`、`Hextile`
  - `Zlib`、`ZRLE`（支持持久化 zlib 流）
  - `Tight`（Fill / JPEG / PNG / Basic Copy + Palette + Gradient，含 4 路持久化 zlib 流）
  - `Cursor` 远端光标精灵
- **现代交互扩展**：
  - `ContinuousUpdates` & `Fence` 流控
  - `ExtendedDesktopSize` 动态分辨率协商与客户端窗口尺寸同步（`RequestDesktopSize`）
  - `ExtendedClipboard` 双向 UTF-8 剪贴板（兼容经典 Latin-1 `ServerCutText` / `ClientCutText` 回退）
  - `QEMUExtendedKeyEvent` 物理 XT 扫描码按键事件与 Unicode Keysym 辅助
  - 线程安全 `CopyFramebuffer` 与 `IsBlankBlack` 全黑帧检测

## 快速开始

```go
client, err := rfb.Dial(ctx, "127.0.0.1:5901", rfb.Config{
	Shared: true,
	OnCredentials: func(ctx context.Context, req rfb.CredentialRequest) (rfb.Credentials, error) {
		return rfb.Credentials{Password: "secret"}, nil
	},
	OnFrame: func(dirty image.Rectangle) {
		// 将帧缓冲拷贝到渲染纹理
	},
	OnClipboard: func(text string) {
		// 同步远端 UTF-8 剪贴板
	},
})
if err != nil {
	return err
}
defer client.Close()
```

也可通过 `rfb.Connect(ctx, conn, cfg)` 接入任意自定义 `net.Conn`（如 SSH 转发隧道、TLS、Unix socket 或内存管道）。

## 独立复用约束

本目录不得依赖 `sshclient/internal/...` 或任何第三方库（CI 门禁 `tools/internal/tasks/frontend_dependencies.go` 会自动校验 `pkg/rfb` 仅依赖 Go 标准库）。如需在其他项目中单独使用，直接复制 `pkg/rfb/` 目录或单独初始化 `go.mod` 即可编译运行。
