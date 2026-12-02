package util

import (
	"fmt"
	"strings"
)

type diffOp int

const (
	opEqual diffOp = iota
	opDelete
	opInsert
)

type diffLine struct {
	op      diffOp
	text    string
	oldLine int // 1-based line number in old file (0 if insert)
	newLine int // 1-based line number in new file (0 if delete)
}

type hunk struct {
	oldStart int
	oldLines int
	newStart int
	newLines int
	lines    []diffLine
}

// GenerateUnifiedDiff generates a unified diff between oldContent and newContent.
// If oldContent and newContent are identical, it returns an empty string.
func GenerateUnifiedDiff(filename, oldContent, newContent string) string {
	if oldContent == newContent {
		return ""
	}

	oldLines := splitLines(oldContent)
	newLines := splitLines(newContent)

	diffs := computeLCSDiff(oldLines, newLines)
	if len(diffs) == 0 {
		return ""
	}

	// Check if there are any actual changes
	hasChanges := false
	for _, d := range diffs {
		if d.op != opEqual {
			hasChanges = true
			break
		}
	}
	if !hasChanges {
		return ""
	}

	var sb strings.Builder
	oldHeader := "a/" + filename
	if oldContent == "" {
		oldHeader = "/dev/null"
	}
	newHeader := "b/" + filename
	if newContent == "" {
		newHeader = "/dev/null"
	}

	sb.WriteString(fmt.Sprintf("--- %s\n", oldHeader))
	sb.WriteString(fmt.Sprintf("+++ %s\n", newHeader))

	hunks := buildHunks(diffs, 3)
	for _, h := range hunks {
		sb.WriteString(fmt.Sprintf("@@ -%d,%d +%d,%d @@\n", h.oldStart, h.oldLines, h.newStart, h.newLines))
		for _, dl := range h.lines {
			switch dl.op {
			case opEqual:
				sb.WriteString(" " + dl.text + "\n")
			case opDelete:
				sb.WriteString("-" + dl.text + "\n")
			case opInsert:
				sb.WriteString("+" + dl.text + "\n")
			}
		}
	}

	return sb.String()
}

func splitLines(s string) []string {
	if len(s) == 0 {
		return []string{}
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimSuffix(s, "\n")
	if len(s) == 0 {
		return []string{""}
	}
	return strings.Split(s, "\n")
}

func computeLCSDiff(a, b []string) []diffLine {
	m := len(a)
	n := len(b)

	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}

	for i := 0; i < m; i++ {
		for j := 0; j < n; j++ {
			if a[i] == b[j] {
				dp[i+1][j+1] = dp[i][j] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i+1][j+1] = dp[i+1][j]
			} else {
				dp[i+1][j+1] = dp[i][j+1]
			}
		}
	}

	var rawDiffs []diffLine
	i, j := m, n
	for i > 0 || j > 0 {
		if i > 0 && j > 0 && a[i-1] == b[j-1] {
			rawDiffs = append(rawDiffs, diffLine{op: opEqual, text: a[i-1]})
			i--
			j--
		} else if j > 0 && (i == 0 || dp[i][j-1] >= dp[i-1][j]) {
			rawDiffs = append(rawDiffs, diffLine{op: opInsert, text: b[j-1]})
			j--
		} else if i > 0 && (j == 0 || dp[i][j-1] < dp[i-1][j]) {
			rawDiffs = append(rawDiffs, diffLine{op: opDelete, text: a[i-1]})
			i--
		}
	}

	// Reverse to normal order
	total := len(rawDiffs)
	diffs := make([]diffLine, total)
	for k := 0; k < total; k++ {
		diffs[k] = rawDiffs[total-1-k]
	}

	// Assign 1-based line numbers
	curOld := 1
	curNew := 1
	for idx := range diffs {
		switch diffs[idx].op {
		case opEqual:
			diffs[idx].oldLine = curOld
			diffs[idx].newLine = curNew
			curOld++
			curNew++
		case opDelete:
			diffs[idx].oldLine = curOld
			curOld++
		case opInsert:
			diffs[idx].newLine = curNew
			curNew++
		}
	}

	return diffs
}

func buildHunks(diffs []diffLine, contextRadius int) []hunk {
	n := len(diffs)
	if n == 0 {
		return nil
	}

	include := make([]bool, n)
	for i, d := range diffs {
		if d.op != opEqual {
			start := i - contextRadius
			if start < 0 {
				start = 0
			}
			end := i + contextRadius
			if end >= n {
				end = n - 1
			}
			for k := start; k <= end; k++ {
				include[k] = true
			}
		}
	}

	var hunks []hunk
	i := 0
	for i < n {
		if !include[i] {
			i++
			continue
		}

		startIdx := i
		for i < n && include[i] {
			i++
		}
		endIdx := i // exclusive

		hunkLines := diffs[startIdx:endIdx]

		oldCount := 0
		newCount := 0
		oldStart := 0
		newStart := 0

		for _, dl := range hunkLines {
			if dl.op == opEqual || dl.op == opDelete {
				if oldStart == 0 && dl.oldLine > 0 {
					oldStart = dl.oldLine
				}
				oldCount++
			}
			if dl.op == opEqual || dl.op == opInsert {
				if newStart == 0 && dl.newLine > 0 {
					newStart = dl.newLine
				}
				newCount++
			}
		}

		if oldStart == 0 {
			oldStart = 1
		}
		if newStart == 0 {
			newStart = 1
		}

		hunks = append(hunks, hunk{
			oldStart: oldStart,
			oldLines: oldCount,
			newStart: newStart,
			newLines: newCount,
			lines:    hunkLines,
		})
	}

	return hunks
}
