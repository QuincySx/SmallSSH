# SmallSSH 终端盾牌

圆肩盾牌的左侧和右下角留出终端提示符 `>_`。左侧三角与盾身使用同一渐变。青蓝底和暖白剪影沿用「听懂世界」与 QR Scan 的配色方式。

| 青蓝 · 默认 | 松烟墨 |
| --- | --- |
| <img src="icon.svg" width="144" alt="青蓝底终端盾牌"> | <img src="icon-ink.svg" width="144" alt="暖白底单色盾牌"> |

- 应用图标和 Dock 使用 [icon.svg](icon.svg) 导出的 [1024 × 1024 PNG](../../resources/icon.png)，保留青蓝底板、透明边距和投影。
- 菜单栏和系统托盘只使用 [mark-ink.svg](mark-ink.svg) 的透明轮廓。[桌面端](../../internal/ui/desktop/branding.go)将其渲染成 36 × 36 像素的黑色透明模板，交给系统着色。macOS 按 18 点显示。
- 透明底标志有[青色](mark.svg)、[墨色](mark-ink.svg)和[深底用的反白版](mark-night.svg)。[网站图标](favicon.svg)的底板铺到画布边缘。

各版共用同一条手绘 `shield` 路径。调整轮廓时同步该路径，保留每个用途各自的缩放。用 `logo-design` 的 `logo-kit.mjs` 校验、审图、导出，尤其检查 16、18 和 32 像素下的轮廓。
