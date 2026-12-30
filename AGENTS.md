# Development workflow

Rules for anyone (human or agent) changing this repository. Commands live in [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md); this file only states the constraints.

- The user works on this Mac concurrently. Development must never bring a window to the foreground automatically. Do not raise windows, launch a regular desktop build for verification, use global key events, or open system dialogs just to inspect the app. Use `go run ./tools dev show` only after an explicit human request.
- Verify with the headless UI Tester and the opt-in offline snapshots. Do not enter real server credentials into generated QA fixtures.
- Every task is a Go command under `tools/`: `go run ./tools` lists them. Go has no npm scripts, so do not add shell scripts, a Makefile, or ad-hoc `go test` invocations beside that list. CI calls the same entry points; a new need becomes a new task.
- `go run ./tools check` (vendor-patch check + `gofmt -l` + `go vet` + `go test`) is the gate; its log under `build/logs/` is the evidence to quote. Do not scatter logs in `/tmp`.
- Build output belongs to `build/` and the ignored `resources/<goos>-<goarch>/` staging directories. Do not commit either, do not hand-edit them, and do not introduce a third output location. The two committed generated files are listed in [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md); `go run ./tools build -check` verifies them.
- Preserve the pinned vendor tree and the macOS password accessibility patch in `patches/`. Do not regenerate vendor or bypass it with `-mod=mod` except for an explicit dependency upgrade, which must re-apply the patch, update `patches/vendor-integrity.json` and re-check the native password field.
- Versions live in `go.mod` (MyGo, Go, any `tool` directive), never in scripts or workflows.
- Document what changed in `docs/VERIFICATION.md` as one appended section per round: what was done, where the evidence is, and which claims only hold locally.

- UI 页面与窗口的共享 Token 源和新建/大改设计入口是 [docs/design/DESIGN.md](docs/design/DESIGN.md)（`docs/design/smallssh.smallpen/`）。新增整页、重构信息层级或调整共享 `tokens.css` 时，先用 `smallpen help skills --json` 读取当前安装版的 `smallpen-ui-design/SKILL.md`，写入后执行 `smallpen check` / `check --render` / `view` 核验并同步 `docs/design/pages.json`。
- 日常局部 UI 调整以真实 App 的离屏渲染（`preview_qa`）为直接核对对象：用 `go run ./tools ui-review -baseline <改前目录> -current <改后目录> -output build/review/<轮次> [-fail-on-diff]` 核验未改页面的 0 像素回归，并查看改动页面的三联差异图防失真；按 SmallPen 稿实现大改时，记录验收基准修订并用同尺寸、主题和状态的 App 离屏截图复核。发现 App 的视觉缺陷时修 App。
- 页面评审复用用户已运行的 SmallPen 服务，先确认现有实例，再打开正式包并保留其他已打开项目。除非用户明确要求新实例，不另起 Web / Background 服务；日常评审使用在线工作区。
