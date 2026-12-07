package reviews

import (
	"iter"
	"regexp"
	"strconv"
	"strings"

	"github.com/k1-end/merge-pipeline/internal/gitremote"
)

var hunkHeader = regexp.MustCompile(`^@@ -([0-9]+)(?:,([0-9]+))? \+([0-9]+)(?:,([0-9]+))? @@(?: |$)`)

type commentHunk struct {
	oldLine, newLine int
	body             string
}

func commentableHunks(diff string) iter.Seq[commentHunk] {
	return func(yield func(commentHunk) bool) {
		var hunk commentHunk
		var begin, oldLeft, newLeft, offset int
		var valid bool
		for line := range strings.SplitSeq(diff, "\n") {
			start := offset
			offset += len(line) + 1
			if match := hunkHeader.FindStringSubmatch(line); match != nil {
				if valid && oldLeft == 0 && newLeft == 0 && start > begin {
					hunk.body = diff[begin:start]
					if !yield(hunk) {
						return
					}
				}
				hunk.oldLine, oldLeft = hunkRange(match[1], match[2])
				hunk.newLine, newLeft = hunkRange(match[3], match[4])
				begin, valid = offset, oldLeft >= 0 && newLeft >= 0
				continue
			}
			if !valid || line == `\ No newline at end of file` || (line == "" && start == len(diff)) {
				continue
			}
			if line == "" || !strings.ContainsRune(" +-", rune(line[0])) {
				valid = false
				continue
			}
			if line[0] != '+' {
				oldLeft--
			}
			if line[0] != '-' {
				newLeft--
			}
			valid = oldLeft >= 0 && newLeft >= 0
		}
		if valid && oldLeft == 0 && newLeft == 0 && begin < len(diff) {
			hunk.body = diff[begin:]
			yield(hunk)
		}
	}
}

func hunkRange(start, count string) (int, int) {
	if count == "" {
		count = "1"
	}
	line, errLine := strconv.ParseInt(start, 10, 32)
	n, errCount := strconv.ParseInt(count, 10, 32)
	if errLine != nil || errCount != nil || (n > 0 && (line == 0 || line+n-1 > 1<<31-1)) {
		return 0, -1
	}
	return int(line), int(n)
}

func findAnchor(changes []gitremote.Change, file string, line int, side string) (gitremote.Anchor, bool) {
	var fallback gitremote.Anchor
	var priority int
	for _, change := range changes {
		sameFile := change.Path == file || change.OldPath == file
		for hunk := range commentableHunks(change.Diff) {
			for text := range strings.SplitSeq(hunk.body, "\n") {
				if text == "" || text[0] == '\\' {
					continue
				}
				anchor := gitremote.Anchor{OldPath: change.OldPath, NewPath: change.Path, Side: "old"}
				if text[0] != '+' {
					anchor.OldLine = hunk.oldLine
					hunk.oldLine++
				}
				if text[0] != '-' {
					anchor.NewLine = hunk.newLine
					hunk.newLine++
					anchor.Side = "new"
				}
				if sameFile && line > 0 && ((side == "old" && line == anchor.OldLine) || (side == "new" && line == anchor.NewLine)) {
					anchor.Side = side
					return anchor, true
				}
				rank := 1
				if anchor.NewLine > 0 {
					rank++
				}
				if sameFile {
					rank += 2
				}
				if rank > priority {
					anchor.Fallback = true
					fallback, priority = anchor, rank
				}
			}
		}
	}
	return fallback, priority != 0
}
