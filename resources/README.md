`icon.png` 是 SmallSSH 青蓝终端盾牌，来自[矢量原稿](../design/logo/icon.svg)。它保留 1024 × 1024 画布和透明外缘，供 `mygo.json` 生成各平台应用图标。菜单栏和托盘使用独立的[单色盾牌](../design/logo/mark-ink.svg)，由桌面端内嵌并生成透明模板。详见[图标说明](../design/logo/)。

`<goos>-<goarch>/` 是构建暂存目录：`go run ./tools build` 把原生组件与各平台 CLI 写进去，MyGo 随后把它当作应用资源目录打包。它们不含源码、被 git 忽略、每次构建先整目录删除，路径与提交边界见 [docs/DEVELOPMENT.md](../docs/DEVELOPMENT.md)。

`THIRD_PARTY_NOTICES.txt` 也是生成的（`vendor/` 许可证汇总），但提交进仓库并随包分发，`go run ./tools build -check` 可确认它是最新的。
