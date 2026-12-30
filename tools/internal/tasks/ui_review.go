package tasks

import (
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"sshclient/tools/internal/project"
)

// runUIReview composes existing offline images or diffs a baseline snapshot
// directory against a current snapshot directory; it never captures a window,
// launches an application or reads the user's live connection data.
func runUIReview(args []string) error {
	fs := flag.NewFlagSet("ui-review", flag.ContinueOnError)
	input := fs.String("input", "", "build/ 下的 PNG 或 SmallPen view JSON glob")
	baseline := fs.String("baseline", "", "改前基线离线 PNG 目录（位于 build/）")
	current := fs.String("current", "", "改后当前离线 PNG 目录（位于 build/）")
	output := fs.String("output", "build/ui-review", "build/ 下的联系表或对比输出目录")
	failOnDiff := fs.Bool("fail-on-diff", false, "对比模式下发现像素漂移、尺寸变化或增删页面时返回失败")
	threshold := fs.Int("threshold", 0, "允许忽略的差异像素数阈值（默认 0，要求严格像素一致）")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("不接受位置参数；请使用 -input 或 -baseline/-current")
	}
	if _, err := project.Chdir(); err != nil {
		return err
	}
	if *baseline != "" || *current != "" {
		if *input != "" {
			return fmt.Errorf("-input 与 -baseline/-current 不能同时使用")
		}
		if *baseline == "" || *current == "" {
			return fmt.Errorf("对比模式必须同时提供 -baseline 与 -current 目录")
		}
		if *threshold < 0 {
			return fmt.Errorf("-threshold 不能为负数")
		}
		return runUIReviewDiff(*baseline, *current, *output, *threshold, *failOnDiff)
	}
	if *input == "" {
		return fmt.Errorf("需要 -input glob，或同时提供 -baseline 与 -current 目录")
	}
	return runUIReviewSheet(*input, *output)
}

func runUIReviewSheet(inputGlob, outputDir string) error {
	if !underBuild(inputGlob) || !strictUnderBuild(outputDir) {
		return fmt.Errorf("输入 glob 必须位于 build/，输出目录必须位于 build/ 的子目录内")
	}
	paths, err := filepath.Glob(inputGlob)
	if err != nil || len(paths) == 0 {
		return fmt.Errorf("没有匹配的评审文件：%s", inputGlob)
	}
	sort.Strings(paths)
	type source struct {
		Index       int
		Name, Image string
	}
	var sources []source
	for _, path := range paths {
		name, imagePath := filepath.Base(path), path
		if filepath.Ext(path) == ".json" {
			var view struct {
				Output string
				Target struct{ Page string }
				Error  json.RawMessage
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(b, &view); err != nil {
				return err
			}
			if len(view.Error) != 0 || view.Output == "" {
				return fmt.Errorf("预览失败或没有 PNG：%s", path)
			}
			name, imagePath = view.Target.Page, view.Output
		}
		if !resolvedUnderBuild(imagePath) {
			return fmt.Errorf("评审图像必须是 build/ 内的文件：%s（来自 %s）", imagePath, path)
		}
		sources = append(sources, source{Index: len(sources) + 1, Name: name, Image: imagePath})
	}
	if err := ensureBuildOutputDir(outputDir); err != nil {
		return err
	}
	const width, height, columns, rows = 400, 310, 3, 3
	for start := 0; start < len(sources); start += columns * rows {
		end := min(start+columns*rows, len(sources))
		canvas := image.NewRGBA(image.Rect(0, 0, columns*width, rows*height))
		draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.RGBA{232, 234, 239, 255}), image.Point{}, draw.Src)
		for i, entry := range sources[start:end] {
			img, err := decodePNG(entry.Image)
			if err != nil {
				return err
			}
			drawScaled(canvas, img, image.Rect(i%columns*width+8, i/columns*height+26, (i%columns+1)*width-8, (i/columns+1)*height-10), false)
			reviewIndex(canvas, entry.Index, i%columns*width+8, i/columns*height+7)
		}
		if err := encodePNG(filepath.Join(outputDir, fmt.Sprintf("sheet-%02d.png", start/(columns*rows)+1)), canvas); err != nil {
			return err
		}
	}
	manifest, err := json.MarshalIndent(sources, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outputDir, "index.json"), append(manifest, '\n'), 0600); err != nil {
		return err
	}
	fmt.Printf("已汇总 %d 张离线预览：%s\n", len(sources), outputDir)
	return nil
}

type uiDiffSummary struct {
	Baseline     string        `json:"baseline"`
	Current      string        `json:"current"`
	Threshold    int           `json:"threshold"`
	Total        int           `json:"total"`
	Unchanged    int           `json:"unchanged"`
	Changed      int           `json:"changed"`
	SizeMismatch int           `json:"sizeMismatch"`
	Added        int           `json:"added"`
	Missing      int           `json:"missing"`
	Entries      []uiDiffEntry `json:"entries"`
}

type uiDiffBounds struct {
	MinX int `json:"minX"`
	MinY int `json:"minY"`
	MaxX int `json:"maxX"`
	MaxY int `json:"maxY"`
}

type uiDiffEntry struct {
	Index           int           `json:"index"`
	Name            string        `json:"name"`
	Status          string        `json:"status"`
	Baseline        string        `json:"baseline,omitempty"`
	Current         string        `json:"current,omitempty"`
	BaselineSize    string        `json:"baselineSize,omitempty"`
	CurrentSize     string        `json:"currentSize,omitempty"`
	ChangedPixels   int           `json:"changedPixels,omitempty"`
	TotalPixels     int           `json:"totalPixels,omitempty"`
	ChangedPercent  float64       `json:"changedPercent,omitempty"`
	MaxChannelDelta int           `json:"maxChannelDelta,omitempty"`
	DiffBounds      *uiDiffBounds `json:"diffBounds,omitempty"`
	DiffImage       string        `json:"diffImage,omitempty"`
}

func runUIReviewDiff(baselineDir, currentDir, outputDir string, threshold int, failOnDiff bool) error {
	if !resolvedUnderBuild(baselineDir) || !resolvedUnderBuild(currentDir) || !strictUnderBuild(outputDir) {
		return fmt.Errorf("-baseline 与 -current 必须位于 build/ 内，-output 必须位于 build/ 的子目录内")
	}
	if err := requireDirectory(baselineDir, "-baseline"); err != nil {
		return err
	}
	if err := requireDirectory(currentDir, "-current"); err != nil {
		return err
	}
	if pathsOverlap(outputDir, baselineDir) || pathsOverlap(outputDir, currentDir) {
		return fmt.Errorf("-output 不得与 -baseline 或 -current 重叠：%s", outputDir)
	}
	baseFiles, err := collectPNGs(baselineDir)
	if err != nil {
		return fmt.Errorf("读取基线目录失败: %w", err)
	}
	currFiles, err := collectPNGs(currentDir)
	if err != nil {
		return fmt.Errorf("读取当前目录失败: %w", err)
	}
	if len(baseFiles) == 0 && len(currFiles) == 0 {
		return fmt.Errorf("基线与当前目录中均未找到 PNG：%s / %s", baselineDir, currentDir)
	}

	keysMap := make(map[string]struct{}, len(baseFiles)+len(currFiles))
	for k := range baseFiles {
		keysMap[k] = struct{}{}
	}
	for k := range currFiles {
		keysMap[k] = struct{}{}
	}
	keys := make([]string, 0, len(keysMap))
	for k := range keysMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	if err := ensureBuildOutputDir(outputDir); err != nil {
		return err
	}
	diffsDir := filepath.Join(outputDir, "diffs")
	if err := os.RemoveAll(diffsDir); err != nil {
		return err
	}
	if err := removeStaleDiffSheets(outputDir); err != nil {
		return err
	}

	summary := uiDiffSummary{
		Baseline:  baselineDir,
		Current:   currentDir,
		Threshold: threshold,
		Total:     len(keys),
	}
	var drifted []uiDiffEntry

	for idx, rel := range keys {
		basePath, hasBase := baseFiles[rel]
		currPath, hasCurr := currFiles[rel]
		entry := uiDiffEntry{
			Index: idx + 1,
			Name:  rel,
		}
		if hasBase {
			entry.Baseline = basePath
		}
		if hasCurr {
			entry.Current = currPath
		}

		switch {
		case !hasBase && hasCurr:
			img, err := decodePNG(currPath)
			if err != nil {
				return err
			}
			entry.Status = "added"
			entry.CurrentSize = formatSize(img.Bounds())
			summary.Added++
			outPath := filepath.Join(diffsDir, fmt.Sprintf("%03d-%s", entry.Index, safeDiffFilename(rel)))
			if err := writeThreeUpDiff(outPath, nil, img, nil); err != nil {
				return err
			}
			entry.DiffImage = outPath
			drifted = append(drifted, entry)

		case hasBase && !hasCurr:
			img, err := decodePNG(basePath)
			if err != nil {
				return err
			}
			entry.Status = "missing"
			entry.BaselineSize = formatSize(img.Bounds())
			summary.Missing++
			outPath := filepath.Join(diffsDir, fmt.Sprintf("%03d-%s", entry.Index, safeDiffFilename(rel)))
			if err := writeThreeUpDiff(outPath, img, nil, nil); err != nil {
				return err
			}
			entry.DiffImage = outPath
			drifted = append(drifted, entry)

		default:
			baseImg, err := decodePNG(basePath)
			if err != nil {
				return err
			}
			currImg, err := decodePNG(currPath)
			if err != nil {
				return err
			}
			entry.BaselineSize = formatSize(baseImg.Bounds())
			entry.CurrentSize = formatSize(currImg.Bounds())
			if baseImg.Bounds().Dx() != currImg.Bounds().Dx() || baseImg.Bounds().Dy() != currImg.Bounds().Dy() {
				entry.Status = "size_mismatch"
				summary.SizeMismatch++
				outPath := filepath.Join(diffsDir, fmt.Sprintf("%03d-%s", entry.Index, safeDiffFilename(rel)))
				if err := writeThreeUpDiff(outPath, baseImg, currImg, nil); err != nil {
					return err
				}
				entry.DiffImage = outPath
				drifted = append(drifted, entry)
			} else {
				diffImg, changedPixels, totalPixels, maxDelta, diffRect := compareImages(baseImg, currImg)
				entry.ChangedPixels = changedPixels
				entry.TotalPixels = totalPixels
				if totalPixels > 0 {
					entry.ChangedPercent = float64(changedPixels) * 100 / float64(totalPixels)
				}
				entry.MaxChannelDelta = maxDelta
				if !diffRect.Empty() {
					entry.DiffBounds = &uiDiffBounds{
						MinX: diffRect.Min.X,
						MinY: diffRect.Min.Y,
						MaxX: diffRect.Max.X,
						MaxY: diffRect.Max.Y,
					}
				}
				if changedPixels <= threshold {
					entry.Status = "unchanged"
					summary.Unchanged++
				} else {
					entry.Status = "changed"
					summary.Changed++
					outPath := filepath.Join(diffsDir, fmt.Sprintf("%03d-%s", entry.Index, safeDiffFilename(rel)))
					if err := writeThreeUpDiff(outPath, baseImg, currImg, diffImg); err != nil {
						return err
					}
					entry.DiffImage = outPath
					drifted = append(drifted, entry)
				}
			}
		}
		summary.Entries = append(summary.Entries, entry)
	}

	if len(drifted) > 0 {
		const rowWidth, rowHeight, rowsPerSheet = 1200, 320, 4
		for start := 0; start < len(drifted); start += rowsPerSheet {
			end := min(start+rowsPerSheet, len(drifted))
			canvas := image.NewRGBA(image.Rect(0, 0, rowWidth, (end-start)*rowHeight))
			draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.RGBA{232, 234, 239, 255}), image.Point{}, draw.Src)
			for i, entry := range drifted[start:end] {
				img, err := decodePNG(entry.DiffImage)
				if err != nil {
					return err
				}
				drawScaled(canvas, img, image.Rect(8, i*rowHeight+26, rowWidth-8, (i+1)*rowHeight-8), true)
				reviewIndex(canvas, entry.Index, 8, i*rowHeight+7)
			}
			if err := encodePNG(filepath.Join(outputDir, fmt.Sprintf("diff-sheet-%02d.png", start/rowsPerSheet+1)), canvas); err != nil {
				return err
			}
		}
	}

	report, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outputDir, "diff.json"), append(report, '\n'), 0600); err != nil {
		return err
	}
	fmt.Printf("视觉对比完成：总计 %d 张（未变 %d，变化 %d，尺寸不一致 %d，新增 %d，缺失 %d），报告：%s\n",
		summary.Total, summary.Unchanged, summary.Changed, summary.SizeMismatch, summary.Added, summary.Missing, filepath.Join(outputDir, "diff.json"))
	if failOnDiff && len(drifted) > 0 {
		var names []string
		for _, d := range drifted {
			names = append(names, fmt.Sprintf("%s(%s)", d.Name, d.Status))
		}
		return fmt.Errorf("检测到 %d 张界面截图差异：%s（详见 %s）", len(drifted), strings.Join(names, ", "), filepath.Join(outputDir, "diff.json"))
	}
	return nil
}

func requireDirectory(path, label string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("读取 %s 失败: %w", label, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s 必须是目录：%s", label, path)
	}
	return nil
}

func removeStaleDiffSheets(outputDir string) error {
	matches, err := filepath.Glob(filepath.Join(outputDir, "diff-sheet-*.png"))
	if err != nil {
		return err
	}
	for _, path := range matches {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func collectPNGs(root string) (map[string]string, error) {
	files := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("对比目录不得包含符号链接：%s", path)
		}
		if d.IsDir() {
			return nil
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), ".png") {
			return nil
		}
		if !resolvedUnderBuild(path) {
			return fmt.Errorf("评审图像经符号链接指向 build/ 之外：%s", path)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = path
		return nil
	})
	return files, err
}

func compareImages(base, curr image.Image) (*image.RGBA, int, int, int, image.Rectangle) {
	b := base.Bounds()
	cb := curr.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	changed := 0
	maxDelta := 0
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := range h {
		for x := range w {
			br, bg, bb, ba := base.At(b.Min.X+x, b.Min.Y+y).RGBA()
			cr, cg, cbVal, ca := curr.At(cb.Min.X+x, cb.Min.Y+y).RGBA()
			dr := absDiff(int(br>>8), int(cr>>8))
			dg := absDiff(int(bg>>8), int(cg>>8))
			db := absDiff(int(bb>>8), int(cbVal>>8))
			da := absDiff(int(ba>>8), int(ca>>8))
			delta := max(max(dr, dg), max(db, da))
			if delta > 0 {
				changed++
				if delta > maxDelta {
					maxDelta = delta
				}
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
				out.SetRGBA(x, y, diffPixelColor)
			} else {
				// Dimmed grayscale context makes changed regions pop immediately.
				luma := uint8((uint32(cr>>8)*299 + uint32(cg>>8)*587 + uint32(cbVal>>8)*114) / 1000)
				dim := uint8(215 + int(luma)/7)
				out.SetRGBA(x, y, color.RGBA{dim, dim, dim, 255})
			}
		}
	}
	var diffRect image.Rectangle
	if maxX >= minX && maxY >= minY {
		diffRect = image.Rect(minX, minY, maxX+1, maxY+1)
		drawRectBorder(out, diffRect.Inset(-2), diffBorderColor)
	}
	return out, changed, w * h, maxDelta, diffRect
}

var (
	diffPixelColor  = color.RGBA{228, 38, 66, 255}
	diffBorderColor = color.RGBA{210, 20, 50, 255}
)

func isDiffHighlight(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	r8, g8, b8 := uint8(r>>8), uint8(g>>8), uint8(b>>8)
	return (r8 == diffPixelColor.R && g8 == diffPixelColor.G && b8 == diffPixelColor.B) ||
		(r8 == diffBorderColor.R && g8 == diffBorderColor.G && b8 == diffBorderColor.B)
}

func writeThreeUpDiff(path string, baseImg, currImg, diffImg image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	panelW, panelH := 1, 1
	for _, img := range []image.Image{baseImg, currImg, diffImg} {
		if img == nil {
			continue
		}
		panelW = max(panelW, img.Bounds().Dx())
		panelH = max(panelH, img.Bounds().Dy())
	}
	const gap = 12
	canvas := image.NewRGBA(image.Rect(0, 0, panelW*3+gap*4, panelH+gap*2))
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.RGBA{232, 234, 239, 255}), image.Point{}, draw.Src)
	panels := [3]image.Image{baseImg, currImg, diffImg}
	placeholder := color.RGBA{244, 245, 248, 255}
	for i, img := range panels {
		box := image.Rect(gap+i*(panelW+gap), gap, gap+i*(panelW+gap)+panelW, gap+panelH)
		draw.Draw(canvas, box, image.NewUniform(placeholder), image.Point{}, draw.Src)
		if img != nil {
			drawScaled(canvas, img, box, i == 2)
		}
		drawRectBorder(canvas, box, color.RGBA{185, 190, 200, 255})
	}
	return encodePNG(path, canvas)
}

func drawRectBorder(dst *image.RGBA, rect image.Rectangle, c color.RGBA) {
	clipped := rect.Intersect(dst.Bounds())
	if clipped.Empty() {
		return
	}
	for x := clipped.Min.X; x < clipped.Max.X; x++ {
		dst.SetRGBA(x, clipped.Min.Y, c)
		dst.SetRGBA(x, clipped.Max.Y-1, c)
	}
	for y := clipped.Min.Y; y < clipped.Max.Y; y++ {
		dst.SetRGBA(clipped.Min.X, y, c)
		dst.SetRGBA(clipped.Max.X-1, y, c)
	}
}

func drawScaled(dst *image.RGBA, src image.Image, box image.Rectangle, preserveDiff bool) {
	bounds := src.Bounds()
	if bounds.Empty() || box.Empty() {
		return
	}
	scale := min(float64(box.Dx())/float64(bounds.Dx()), float64(box.Dy())/float64(bounds.Dy()))
	if scale > 1 {
		scale = 1
	}
	w := max(1, int(float64(bounds.Dx())*scale))
	h := max(1, int(float64(bounds.Dy())*scale))
	x0 := box.Min.X + (box.Dx()-w)/2
	y0 := box.Min.Y + (box.Dy()-h)/2
	for yy := range h {
		sy0 := bounds.Min.Y + yy*bounds.Dy()/h
		sy1 := max(sy0+1, bounds.Min.Y+(yy+1)*bounds.Dy()/h)
		for xx := range w {
			sx0 := bounds.Min.X + xx*bounds.Dx()/w
			sx1 := max(sx0+1, bounds.Min.X+(xx+1)*bounds.Dx()/w)
			chosen := src.At(sx0, sy0)
			if preserveDiff {
				found := false
				for sy := sy0; sy < sy1 && !found; sy++ {
					for sx := sx0; sx < sx1; sx++ {
						c := src.At(sx, sy)
						if isDiffHighlight(c) {
							chosen = c
							found = true
							break
						}
					}
				}
			}
			dst.Set(x0+xx, y0+yy, chosen)
		}
	}
}

// ensureBuildOutputDir verifies existing ancestor components do not escape
// build/ through a symlink BEFORE creating any directory on disk.
func ensureBuildOutputDir(outputDir string) error {
	if !strictUnderBuild(outputDir) {
		return fmt.Errorf("输出目录必须位于 build/ 的子目录内：%s", outputDir)
	}
	absOut, err := filepath.Abs(outputDir)
	if err != nil {
		return err
	}
	probe := absOut
	for {
		if _, err := os.Lstat(probe); err == nil {
			if !resolvedUnderBuild(probe) {
				return fmt.Errorf("输出目录经符号链接指向 build/ 之外：%s", outputDir)
			}
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return fmt.Errorf("无法解析输出目录父路径：%s", outputDir)
		}
		probe = parent
	}
	if err := os.MkdirAll(outputDir, 0700); err != nil {
		return err
	}
	if !resolvedStrictUnderBuild(outputDir) {
		return fmt.Errorf("输出目录经符号链接指向 build/ 之外：%s", outputDir)
	}
	return nil
}

func decodePNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(f)
	closeErr := f.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if img.Bounds().Empty() {
		return nil, fmt.Errorf("空图像：%s", path)
	}
	return img, nil
}

func encodePNG(path string, img image.Image) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	err = png.Encode(f, img)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func formatSize(r image.Rectangle) string {
	return fmt.Sprintf("%dx%d", r.Dx(), r.Dy())
}

func safeDiffFilename(rel string) string {
	return strings.NewReplacer("/", "__", "\\", "__", " ", "_").Replace(rel)
}

func absDiff(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}

// underBuild reports whether path, resolved against the working directory
// (the module root), lies lexically inside build/ (including build/ itself).
func underBuild(path string) bool {
	base, baseErr := filepath.Abs("build")
	full, err := filepath.Abs(path)
	if baseErr != nil || err != nil {
		return false
	}
	return within(base, full)
}

// strictUnderBuild requires path to be a strict descendant of build/, never
// build/ itself.
func strictUnderBuild(path string) bool {
	base, baseErr := filepath.Abs("build")
	full, err := filepath.Abs(path)
	if baseErr != nil || err != nil {
		return false
	}
	return strictlyWithin(base, full)
}

// resolvedUnderBuild also follows symlinks, so a link inside build/ or a path
// named by a SmallPen JSON file cannot reach files elsewhere.
func resolvedUnderBuild(path string) bool {
	if !underBuild(path) {
		return false
	}
	base, baseErr := resolveAbs("build")
	full, err := resolveAbs(path)
	return baseErr == nil && err == nil && within(base, full)
}

func resolvedStrictUnderBuild(path string) bool {
	if !strictUnderBuild(path) {
		return false
	}
	base, baseErr := resolveAbs("build")
	full, err := resolveAbs(path)
	return baseErr == nil && err == nil && strictlyWithin(base, full)
}

func resolveAbs(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func pathsOverlap(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return true
	}
	if within(absA, absB) || within(absB, absA) {
		return true
	}
	resA, errA := filepath.EvalSymlinks(absA)
	resB, errB := filepath.EvalSymlinks(absB)
	if errA == nil && errB == nil {
		return within(resA, resB) || within(resB, resA)
	}
	return false
}

func within(base, full string) bool {
	rel, err := filepath.Rel(base, full)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func strictlyWithin(base, full string) bool {
	rel, err := filepath.Rel(base, full)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func reviewIndex(dst draw.Image, index, x, y int) {
	// Seven-segment index avoids an extra font or image dependency in tools.
	segments := [10]byte{0x3f, 0x06, 0x5b, 0x4f, 0x66, 0x6d, 0x7d, 0x07, 0x7f, 0x6f}
	boxes := [7]image.Rectangle{image.Rect(1, 0, 7, 2), image.Rect(6, 1, 8, 7), image.Rect(6, 7, 8, 13), image.Rect(1, 12, 7, 14), image.Rect(0, 7, 2, 13), image.Rect(0, 1, 2, 7), image.Rect(1, 6, 7, 8)}
	ink := image.NewUniform(color.RGBA{39, 42, 52, 255})
	for i, digit := range fmt.Sprintf("%03d", index) {
		for bit, box := range boxes {
			if segments[digit-'0']&(1<<bit) != 0 {
				draw.Draw(dst, box.Add(image.Pt(x+i*11, y)), ink, image.Point{}, draw.Src)
			}
		}
	}
}
