package desktop

import "sshclient/docs/design"

const (
	workspaceTabMaxWidth = 210
	// About four CJK characters or eight Latin ones stay readable.
	workspaceTabMinWidth = 72
)

var (
	workspaceTabInset      = design.Length("spacing-space-sm")
	workspaceTabGap        = design.Length("spacing-space-xs")
	workspaceTabCloseWidth = design.Length("size-panel-tab")
	workspaceTabStripGap   = design.Length("spacing-workspace-tabs")
	// The title width includes its left inset. The strip also needs room for
	// the close target and the gaps on either side of it.
	workspaceTabChrome = workspaceTabCloseWidth + workspaceTabGap + workspaceTabStripGap
)

// workspaceTabWidth shares the strip between the open tabs, as browsers do,
// so a narrow window still shows that several tabs are open instead of one
// tab filling the strip. Past the minimum the strip scrolls and keeps
// revealing the selected tab, as before; a single tab keeps the old width.
func workspaceTabWidth(available float32, count int) float32 {
	available = max(20, available)
	width := min(workspaceTabMaxWidth, available)
	if count > 1 {
		width = min(width, max(workspaceTabMinWidth, available/float32(count)-workspaceTabChrome))
	}
	return width
}
