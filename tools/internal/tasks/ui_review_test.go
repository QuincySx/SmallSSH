package tasks

import (
	"encoding/json"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func writeSolidPNG(t *testing.T, path string, w, h int, c color.RGBA, dot *image.Point, dotColor color.RGBA) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	if dot != nil {
		img.SetRGBA(dot.X, dot.Y, dotColor)
	}
	if err := encodePNG(path, img); err != nil {
		t.Fatal(err)
	}
}

func TestUIReviewDiffDetectsChangedAddedMissingAndPassesIdentical(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	work, err := os.MkdirTemp("build", "ui-review-diff-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(work) })

	baseDir := filepath.Join(work, "base")
	currDir := filepath.Join(work, "curr")
	outSame := filepath.Join(work, "out-same")
	outDiff := filepath.Join(work, "out-diff")

	bg := color.RGBA{250, 250, 252, 255}
	writeSolidPNG(t, filepath.Join(baseDir, "light", "panel.png"), 600, 400, bg, nil, color.RGBA{})
	writeSolidPNG(t, filepath.Join(currDir, "light", "panel.png"), 600, 400, bg, nil, color.RGBA{})

	// Identical directories must pass even with -fail-on-diff.
	if err := runUIReview([]string{"-baseline", baseDir, "-current", currDir, "-output", outSame, "-fail-on-diff"}); err != nil {
		t.Fatalf("identical snapshots failed -fail-on-diff: %v", err)
	}

	// Introduce one changed pixel on a large 600x400 image, one size mismatch, one added and one missing image.
	pt := image.Pt(103, 127)
	writeSolidPNG(t, filepath.Join(currDir, "light", "panel.png"), 600, 400, bg, &pt, color.RGBA{10, 20, 30, 255})
	writeSolidPNG(t, filepath.Join(baseDir, "size.png"), 40, 30, bg, nil, color.RGBA{})
	writeSolidPNG(t, filepath.Join(currDir, "size.png"), 44, 30, bg, nil, color.RGBA{})
	writeSolidPNG(t, filepath.Join(baseDir, "gone.png"), 20, 20, bg, nil, color.RGBA{})
	writeSolidPNG(t, filepath.Join(currDir, "new.png"), 20, 20, bg, nil, color.RGBA{})

	err = runUIReview([]string{"-baseline", baseDir, "-current", currDir, "-output", outDiff, "-fail-on-diff"})
	if err == nil {
		t.Fatal("expected -fail-on-diff to fail when visual diffs exist")
	}

	raw, err := os.ReadFile(filepath.Join(outDiff, "diff.json"))
	if err != nil {
		t.Fatal(err)
	}
	var summary uiDiffSummary
	if err := json.Unmarshal(raw, &summary); err != nil {
		t.Fatal(err)
	}
	if summary.Total != 4 || summary.Unchanged != 0 || summary.Changed != 1 || summary.SizeMismatch != 1 || summary.Added != 1 || summary.Missing != 1 {
		t.Fatalf("unexpected diff summary: %+v", summary)
	}
	for _, entry := range summary.Entries {
		if entry.DiffImage == "" {
			t.Fatalf("expected 3-up diff image for %+v", entry)
		}
		if _, err := os.Stat(entry.DiffImage); err != nil {
			t.Fatalf("diff image missing for %s: %v", entry.Name, err)
		}
		if entry.Name == "light/panel.png" {
			if entry.ChangedPixels != 1 || entry.DiffBounds == nil || entry.DiffBounds.MinX != 103 || entry.DiffBounds.MinY != 127 {
				t.Fatalf("unexpected pixel diff metadata: %+v", entry)
			}
		}
	}
	sheetPath := filepath.Join(outDiff, "diff-sheet-01.png")
	sheetImg, err := decodePNG(sheetPath)
	if err != nil {
		t.Fatalf("expected overview diff sheet: %v", err)
	}
	// Verify downscaling preserved the 1-pixel diff highlight on diff-sheet-01.png.
	foundHighlight := false
	sb := sheetImg.Bounds()
	for y := sb.Min.Y; y < sb.Max.Y && !foundHighlight; y++ {
		for x := sb.Min.X; x < sb.Max.X; x++ {
			if isDiffHighlight(sheetImg.At(x, y)) {
				foundHighlight = true
				break
			}
		}
	}
	if !foundHighlight {
		t.Fatal("downscaled diff-sheet dropped the 1-pixel diff highlight")
	}

	// Re-running with zero diffs into the same output directory must remove stale diff-sheet-*.png.
	if err := runUIReview([]string{"-baseline", baseDir, "-current", baseDir, "-output", outDiff, "-fail-on-diff"}); err != nil {
		t.Fatalf("re-run with identical dirs failed: %v", err)
	}
	if _, err := os.Stat(sheetPath); !os.IsNotExist(err) {
		t.Fatalf("stale diff-sheet-01.png was not cleaned up: %v", err)
	}
}

func TestUIReviewDiffGuardsPathsSymlinksAndNonDirectories(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	work, err := os.MkdirTemp("build", "ui-review-guard-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(work) })

	baseDir := filepath.Join(work, "base")
	currDir := filepath.Join(work, "curr")
	bg := color.RGBA{250, 250, 252, 255}
	singlePNG := filepath.Join(baseDir, "a.png")
	writeSolidPNG(t, singlePNG, 20, 20, bg, nil, color.RGBA{})
	writeSolidPNG(t, filepath.Join(currDir, "a.png"), 20, 20, bg, nil, color.RGBA{})

	// Outside build/.
	outside := t.TempDir()
	if err := runUIReview([]string{"-baseline", outside, "-current", outside, "-output", filepath.Join(work, "out1")}); err == nil {
		t.Fatal("accepted directories outside build/")
	}
	// Output equal to build/ root.
	if err := runUIReview([]string{"-baseline", baseDir, "-current", currDir, "-output", "build"}); err == nil {
		t.Fatal("accepted -output build root")
	}
	// Output overlapping baseline or nested inside current.
	if err := runUIReview([]string{"-baseline", baseDir, "-current", currDir, "-output", baseDir}); err == nil {
		t.Fatal("accepted -output equal to -baseline")
	}
	if err := runUIReview([]string{"-baseline", baseDir, "-current", currDir, "-output", filepath.Join(currDir, "sub")}); err == nil {
		t.Fatal("accepted -output nested inside -current")
	}
	// Single PNG file instead of directory.
	if err := runUIReview([]string{"-baseline", singlePNG, "-current", currDir, "-output", filepath.Join(work, "out2")}); err == nil {
		t.Fatal("accepted single file for -baseline")
	}

	if runtime.GOOS != "windows" {
		// Symlinked ancestor under build/ pointing outside build/ must be rejected BEFORE creating subdirs.
		escapeLink := filepath.Join(work, "escape-link")
		if err := os.Symlink(outside, escapeLink); err != nil {
			t.Fatal(err)
		}
		escapeTarget := filepath.Join(escapeLink, "should-not-exist")
		if err := runUIReview([]string{"-baseline", baseDir, "-current", currDir, "-output", escapeTarget}); err == nil {
			t.Fatal("accepted symlink escaping build/ in -output")
		}
		if _, err := os.Stat(filepath.Join(outside, "should-not-exist")); !os.IsNotExist(err) {
			t.Fatal("ensureBuildOutputDir created a directory outside build/ before rejecting symlink")
		}
		// Symlink inside baseline directory must be rejected.
		if err := os.Symlink(currDir, filepath.Join(baseDir, "linked-dir")); err != nil {
			t.Fatal(err)
		}
		if err := runUIReview([]string{"-baseline", baseDir, "-current", currDir, "-output", filepath.Join(work, "out3")}); err == nil {
			t.Fatal("accepted symlink inside -baseline")
		}
	}
}
