package desktop

import (
	"cmp"
	"slices"
	"strings"

	"sshclient/internal/model/sshdata"
)

// List data and selection share the same order, independently of the tree.
func (b *directoryBrowser) indexFiles() {
	selected := ""
	if b.selected >= 0 && b.selected < len(b.fileRows) {
		selected = b.fileRows[b.selected].Name
	}
	b.fileRows = b.cache[b.dir]
	order := b.fileSort
	b.indexedSort = order
	if order.Column != "" {
		b.fileRows = slices.Clone(b.fileRows)
		slices.SortStableFunc(b.fileRows, func(a, b sshdata.File) int {
			if a.Directory != b.Directory {
				if a.Directory {
					return -1
				}
				return 1
			}
			result := 0
			switch order.Column {
			case "size":
				if !a.Directory {
					result = cmp.Compare(a.Size, b.Size)
				}
			case "modified":
				result = a.Modified.Compare(b.Modified)
			case "name":
				result = strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
			}
			if order.Descending {
				return -result
			}
			return result
		})
	}
	b.filesByName = make(map[string]int, len(b.fileRows))
	for i, f := range b.fileRows {
		b.filesByName[f.Name] = i
	}
	b.selected = -1
	if index, ok := b.filesByName[selected]; ok {
		b.selected = index
	}
	for name := range b.chosen.All() {
		if _, ok := b.filesByName[name]; !ok {
			b.chosen.Remove(name)
		}
	}
}

func (b *directoryBrowser) displayedFiles() []sshdata.File {
	if b.indexedSort != b.fileSort || len(b.fileRows) != len(b.cache[b.dir]) {
		b.indexFiles()
	}
	return b.fileRows
}
