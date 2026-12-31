package ftp

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// parseMLSDLine parses a single RFC 3659 MLSD or MLST fact line:
// "fact1=val1;fact2=val2; filename"
func parseMLSDLine(line string) (Entry, bool) {
	line = strings.TrimRight(line, "\r\n")
	trimmed := strings.TrimLeft(line, " ")
	if trimmed == "" {
		return Entry{}, false
	}
	sep := strings.IndexByte(trimmed, ' ')
	if sep <= 0 || sep >= len(trimmed)-1 {
		return Entry{}, false
	}
	factsStr := trimmed[:sep]
	name := trimmed[sep+1:]
	if name == "" {
		return Entry{}, false
	}

	e := Entry{Name: name, Mode: 0o644}
	hasUnixMode := false
	parsedFacts := 0
	for _, part := range strings.Split(factsStr, ";") {
		if part == "" {
			continue
		}
		eq := strings.IndexByte(part, '=')
		if eq <= 0 {
			continue
		}
		parsedFacts++
		k := strings.ToLower(strings.TrimSpace(part[:eq]))
		v := strings.TrimSpace(part[eq+1:])
		switch k {
		case "type":
			switch strings.ToLower(v) {
			case "cdir", "pdir":
				return Entry{}, false
			case "dir":
				e.IsDir = true
			case "os.unix=symlink", "symlink":
				e.IsSymlink = true
			default:
				if strings.HasPrefix(strings.ToLower(v), "os.unix=slink:") {
					e.IsSymlink = true
					e.Target = v[len("os.unix=slink:"):]
				}
			}
		case "size":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
				e.Size = n
			}
		case "modify":
			if t, ok := parseFTPTime(v); ok {
				e.ModTime = t
			}
		case "unix.mode":
			if perm, err := strconv.ParseUint(v, 8, 32); err == nil {
				e.Mode = os.FileMode(perm & 0o7777)
				hasUnixMode = true
			}
		case "unix.uid":
			if uid, err := strconv.ParseUint(v, 10, 32); err == nil {
				e.UID = uint32(uid)
				e.HasOwner = true
			}
		case "unix.gid":
			if gid, err := strconv.ParseUint(v, 10, 32); err == nil {
				e.GID = uint32(gid)
				e.HasOwner = true
			}
		case "unix.owner", "unix.ownername":
			e.Owner = v
			e.HasOwner = true
		case "unix.group", "unix.groupname":
			e.Group = v
			e.HasOwner = true
		}
	}
	if parsedFacts == 0 {
		return Entry{}, false
	}
	if e.IsDir {
		if !hasUnixMode {
			e.Mode = 0o755
		}
		e.Mode |= os.ModeDir
	} else if e.IsSymlink {
		if !hasUnixMode {
			e.Mode = 0o777
		}
		e.Mode |= os.ModeSymlink
	}
	return e, true
}

// parseFTPTime parses RFC 3659 YYYYMMDDHHMMSS(.sss)? timestamps (UTC).
func parseFTPTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if dot := strings.IndexByte(s, '.'); dot > 0 {
		s = s[:dot]
	}
	if len(s) < 14 {
		return time.Time{}, false
	}
	t, err := time.Parse("20060102150405", s[:14])
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// parseLISTLine parses a single POSIX `ls -l` or Windows/DOS FTP `LIST` line.
func parseLISTLine(line string, now time.Time) (Entry, bool) {
	line = strings.TrimRight(line, "\r\n")
	if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "total ") {
		return Entry{}, false
	}
	if e, ok := parseDOSListLine(line); ok {
		return e, true
	}
	return parseUnixListLine(line, now)
}

func parseDOSListLine(line string) (Entry, bool) {
	// Format: MM-DD-YY  HH:MMAM/PM  (<DIR>|size)  filename
	fields := strings.Fields(line)
	if len(fields) < 4 {
		return Entry{}, false
	}
	dateStr, timeStr := fields[0], fields[1]
	if len(dateStr) < 8 || (dateStr[2] != '-' && dateStr[2] != '/') {
		return Entry{}, false
	}
	var mod time.Time
	for _, layout := range []string{"01-02-06 03:04PM", "01-02-2006 03:04PM", "01-02-06 15:04", "01/02/06 03:04PM"} {
		if t, err := time.Parse(layout, dateStr+" "+strings.ToUpper(timeStr)); err == nil {
			mod = t.UTC()
			break
		}
	}
	if mod.IsZero() {
		return Entry{}, false
	}
	sizeOrDir := fields[2]
	// Find exact filename start after the 3rd field to preserve spaces in names.
	pos := 0
	for i := 0; i < 3; i++ {
		for pos < len(line) && (line[pos] == ' ' || line[pos] == '\t') {
			pos++
		}
		for pos < len(line) && line[pos] != ' ' && line[pos] != '\t' {
			pos++
		}
	}
	for pos < len(line) && (line[pos] == ' ' || line[pos] == '\t') {
		pos++
	}
	if pos >= len(line) {
		return Entry{}, false
	}
	name := line[pos:]
	if name == "." || name == ".." {
		return Entry{}, false
	}
	e := Entry{Name: name, ModTime: mod, Mode: 0o644}
	if strings.EqualFold(sizeOrDir, "<DIR>") {
		e.IsDir = true
		e.Mode = os.ModeDir | 0o755
	} else {
		sz, err := strconv.ParseInt(sizeOrDir, 10, 64)
		if err != nil {
			return Entry{}, false
		}
		e.Size = sz
	}
	return e, true
}

func parseUnixListLine(line string, now time.Time) (Entry, bool) {
	// Format: drwxr-xr-x 2 user group 4096 Dec 31 12:34 name with spaces
	if len(line) < 10 {
		return Entry{}, false
	}
	permStr := line[:10]
	mode, isDir, isLink, ok := parseUnixMode(permStr)
	if !ok {
		return Entry{}, false
	}

	// Tokenize keeping byte offsets so filenames with spaces stay intact.
	type tok struct {
		text  string
		start int
		end   int
	}
	var toks []tok
	i := 0
	for i < len(line) {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i >= len(line) {
			break
		}
		start := i
		for i < len(line) && line[i] != ' ' && line[i] != '\t' {
			i++
		}
		toks = append(toks, tok{text: line[start:i], start: start, end: i})
	}
	if len(toks) < 9 {
		// Handle listings missing group column (8 tokens).
		if len(toks) < 8 {
			return Entry{}, false
		}
	}

	// Locate the month token (e.g., Jan..Dec) starting from index 4 or 5.
	monthIdx := -1
	for idx := 4; idx <= 6 && idx+2 < len(toks); idx++ {
		if parseEnglishMonth(toks[idx].text) > 0 {
			monthIdx = idx
			break
		}
	}
	if monthIdx < 0 || monthIdx+3 >= len(toks) {
		return Entry{}, false
	}

	var size int64
	if monthIdx >= 1 {
		if sz, err := strconv.ParseInt(toks[monthIdx-1].text, 10, 64); err == nil && sz >= 0 {
			size = sz
		}
	}
	var owner, group string
	if monthIdx >= 4 {
		owner = toks[2].text
		group = toks[3].text
	} else if monthIdx == 3 {
		owner = toks[2].text
	}

	mod := parseUnixDate(toks[monthIdx].text, toks[monthIdx+1].text, toks[monthIdx+2].text, now)
	name := line[toks[monthIdx+3].start:]
	if name == "." || name == ".." {
		return Entry{}, false
	}
	target := ""
	if isLink {
		if arrow := strings.Index(name, " -> "); arrow > 0 {
			target = name[arrow+4:]
			name = name[:arrow]
		}
	}
	e := Entry{
		Name:      name,
		Size:      size,
		Mode:      mode,
		ModTime:   mod,
		IsDir:     isDir,
		IsSymlink: isLink,
		Target:    target,
		Owner:     owner,
		Group:     group,
		HasOwner:  owner != "" || group != "",
	}
	if uid, err := strconv.ParseUint(owner, 10, 32); err == nil {
		e.UID = uint32(uid)
	}
	if gid, err := strconv.ParseUint(group, 10, 32); err == nil {
		e.GID = uint32(gid)
	}
	return e, true
}

func parseUnixMode(s string) (os.FileMode, bool, bool, bool) {
	if len(s) != 10 {
		return 0, false, false, false
	}
	var mode os.FileMode
	var isDir, isLink bool
	switch s[0] {
	case 'd':
		mode |= os.ModeDir
		isDir = true
	case 'l':
		mode |= os.ModeSymlink
		isLink = true
	case '-':
	case 'b', 'c', 'p', 's':
	default:
		return 0, false, false, false
	}
	bits := []struct {
		idx  int
		ch   byte
		flag os.FileMode
	}{
		{1, 'r', 0o400}, {2, 'w', 0o200}, {3, 'x', 0o100},
		{4, 'r', 0o040}, {5, 'w', 0o020}, {6, 'x', 0o010},
		{7, 'r', 0o004}, {8, 'w', 0o002}, {9, 'x', 0o001},
	}
	for _, b := range bits {
		switch s[b.idx] {
		case b.ch:
			mode |= b.flag
		case 's':
			if b.idx == 3 {
				mode |= 0o100 | os.ModeSetuid
			} else if b.idx == 6 {
				mode |= 0o010 | os.ModeSetgid
			}
		case 'S':
			if b.idx == 3 {
				mode |= os.ModeSetuid
			} else if b.idx == 6 {
				mode |= os.ModeSetgid
			}
		case 't':
			if b.idx == 9 {
				mode |= 0o001 | os.ModeSticky
			}
		case 'T':
			if b.idx == 9 {
				mode |= os.ModeSticky
			}
		case '-':
		default:
			return 0, false, false, false
		}
	}
	return mode, isDir, isLink, true
}

func parseEnglishMonth(s string) time.Month {
	switch strings.ToLower(s) {
	case "jan":
		return time.January
	case "feb":
		return time.February
	case "mar":
		return time.March
	case "apr":
		return time.April
	case "may":
		return time.May
	case "jun":
		return time.June
	case "jul":
		return time.July
	case "aug":
		return time.August
	case "sep":
		return time.September
	case "oct":
		return time.October
	case "nov":
		return time.November
	case "dec":
		return time.December
	default:
		return 0
	}
}

func parseUnixDate(monthStr, dayStr, timeOrYear string, now time.Time) time.Time {
	month := parseEnglishMonth(monthStr)
	day, err := strconv.Atoi(dayStr)
	if month == 0 || err != nil || day < 1 || day > 31 {
		return time.Time{}
	}
	if strings.Contains(timeOrYear, ":") {
		parts := strings.Split(timeOrYear, ":")
		if len(parts) != 2 {
			return time.Time{}
		}
		hour, err1 := strconv.Atoi(parts[0])
		min, err2 := strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil {
			return time.Time{}
		}
		year := now.UTC().Year()
		t := time.Date(year, month, day, hour, min, 0, 0, time.UTC)
		// Files dated more than 24h in the future belong to the previous year.
		if t.After(now.UTC().Add(24 * time.Hour)) {
			t = time.Date(year-1, month, day, hour, min, 0, 0, time.UTC)
		}
		return t
	}
	year, err := strconv.Atoi(timeOrYear)
	if err != nil || year < 1970 || year > 9999 {
		return time.Time{}
	}
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
