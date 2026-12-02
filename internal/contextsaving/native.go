package contextsaving

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// This file is a Go reimplementation of the deterministic tool-output filters
// published by rtk-ai/rtk (Apache-2.0). Only format-recognised, size-reducing,
// idempotent filters are included; generic deduplication and blind truncation
// are deliberately omitted.

const (
	nativeFilterMinBytes  = 500
	nativeDetectWindow    = 1024
	gitDiffHunkMaxLines   = 100
	gitDiffMaxLines       = 500
	statusMaxFiles        = 10
	statusMaxUntracked    = 10
	gitLogMaxCommits      = 50
	gitLogBodyMaxLines    = 3
	grepPerFileMax        = 10
	findPerDirMax         = 10
	findTotalDirMax       = 20
	lsExtSummaryTop       = 5
	treeMaxLines          = 200
	readNumberedMinLines  = 250
	readNumberedHeadLines = 120
	readNumberedTailLines = 60
	readNumberedHitRatio  = 0.7
	buildDeprecationKeep  = 3
	buildWarningsKeep     = 5
)

type nativeFilter struct {
	name string
	fn   func(string) string
}

var (
	reGitDiff          = regexp.MustCompile(`(?m)^diff --git `)
	reGitDiffHunk      = regexp.MustCompile(`(?m)^@@ `)
	reOnBranchLine     = regexp.MustCompile(`(?m)^On branch `)
	reChangesSection   = regexp.MustCompile(`(?m)^Changes (not |to be )`)
	reUntrackedSection = regexp.MustCompile(`(?m)^Untracked files:`)
	reNothingToCommit  = regexp.MustCompile(`(?m)^nothing to commit`)
	reBuildOutput      = regexp.MustCompile(`(?im)^(npm (warn|error|ERR!)|yarn (warn|error)|\s*Compiling\s+\S+|\s*Downloading\s+\S+|added \d+ package|\[ERROR\]|BUILD (SUCCESS|FAILED)|\s*Finished\s+|Successfully (installed|built)|ERROR:)`)
	reTreeGlyph        = regexp.MustCompile(`[├└]──|│  `)
	reLsRow            = regexp.MustCompile(`(?m)^[-dlbcps][rwx-]{9}`)
	reLsTotal          = regexp.MustCompile(`(?m)^total \d+$`)
	// Porcelain is XY + space, and X/Y are never both spaces. That exclusion
	// keeps indented git-log bodies (`"    text"`) from looking like status.
	rePorcelainLine = regexp.MustCompile(`^(?:[MADRCU?!][ MADRCU?!]| [MADRCU?!]) `)
	reCommitHeader  = regexp.MustCompile(`(?m)^commit [0-9a-f]{4,40}`)
	reOnelineCommit = regexp.MustCompile(`(?m)^[0-9a-f]{4,40}\s`)
	reAuthor        = regexp.MustCompile(`^Author:\s+(.+)`)
	reDate          = regexp.MustCompile(`^Date:\s+(.+)`)
	reMerge         = regexp.MustCompile(`^Merge:\s+`)
	reDiffMarker    = regexp.MustCompile(`^(diff --git |@@ |index |--- |\+\+\+ )`)
	reCargoCont     = regexp.MustCompile(`^\s*(-->|\||\d+\s*\||=)`)
	reLineNumbered  = regexp.MustCompile(`^\s*\d+\|`)
	reOnBranch      = regexp.MustCompile(`^On branch (\S+)`)
	reLongStatus    = regexp.MustCompile(`^\s*(modified|new file|deleted|renamed|both modified):\s+(.+)$`)
	reLsDate        = regexp.MustCompile(`\s+(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)\s+\d{1,2}\s+(\d{4}|\d{2}:\d{2})\s+`)
	reGraphPrefix   = regexp.MustCompile(`^[*|/\\ ]+`)
	reGraphOnly     = regexp.MustCompile(`^[|/\\ *]+$`)
)

var nativeFilters = []nativeFilter{
	{"git-diff", filterGitDiff},
	{"git-status", filterGitStatus},
	{"build-output", filterBuildOutput},
	{"git-log", filterGitLog},
	{"grep", filterGrep},
	{"find", filterFind},
	{"tree", filterTree},
	{"ls", filterLS},
	{"read-numbered", filterReadNumbered},
}

var lsNoiseDirs = map[string]bool{
	"node_modules": true, ".git": true, "target": true, "__pycache__": true,
	".next": true, "dist": true, "build": true, ".cache": true, ".turbo": true,
	".vercel": true, ".pytest_cache": true, ".mypy_cache": true, ".tox": true,
	".venv": true, "venv": true, "env": true, "coverage": true, ".nyc_output": true,
	".DS_Store": true, "Thumbs.db": true, ".idea": true, ".vscode": true, ".vs": true,
	"*.egg-info": true, ".eggs": true,
}

// compressNativeMessages rewrites eligible message content in place (on a copy)
// and returns the filter names that fired. Only tool messages are compressed by
// default; user messages are opt-in and assistant prose is never touched.
func compressNativeMessages(messages []any, compressUser bool) ([]any, []string) {
	out := make([]any, len(messages))
	copy(out, messages)
	filters := map[string]bool{}
	for i, raw := range messages {
		msg, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role, _ := msg["role"].(string)
		if role != "tool" && !(compressUser && role == "user") {
			continue
		}
		compressed, filter, changed := compressMessageContent(msg["content"])
		if !changed {
			continue
		}
		clone := make(map[string]any, len(msg))
		for k, v := range msg {
			clone[k] = v
		}
		clone["content"] = compressed
		out[i] = clone
		filters[filter] = true
	}
	if len(filters) == 0 {
		return messages, nil
	}
	names := make([]string, 0, len(filters))
	for name := range filters {
		names = append(names, name)
	}
	sort.Strings(names)
	return out, names
}

func compressMessageContent(content any) (any, string, bool) {
	switch c := content.(type) {
	case string:
		if looksLikeError(c) {
			return content, "", false
		}
		out, filter := compressText(c)
		if filter == "" {
			return content, "", false
		}
		return out, filter, true
	case []any:
		blocks := make([]any, len(c))
		copy(blocks, c)
		changed := false
		filter := ""
		for i, raw := range c {
			block, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if text, ok := block["text"].(string); ok && block["type"] == "text" && !looksLikeError(text) {
				if out, name := compressText(text); name != "" {
					clone := make(map[string]any, len(block))
					for k, v := range block {
						clone[k] = v
					}
					clone["text"] = out
					blocks[i] = clone
					changed = true
					filter = name
				}
			}
		}
		if !changed {
			return content, "", false
		}
		return blocks, filter, true
	}
	return content, "", false
}

// compressText applies the first structural filter that matches. The output is
// accepted only when it is non-empty and strictly smaller.
func compressText(text string) (string, string) {
	if len(text) < nativeFilterMinBytes {
		return text, ""
	}
	f := detectNativeFilter(text)
	if f == nil {
		return text, ""
	}
	out := f.fn(text)
	// Ignore trivial wins (for example a trailing newline) so a receipt never
	// claims savings that do not exist.
	if out == "" || len(text)-len(out) < 16 {
		return text, ""
	}
	return out, f.name
}

// looksLikeError keeps failure traces byte-for-byte; heuristics over readable
// output are worse than losing a few compression bytes.
func looksLikeError(text string) bool {
	first := strings.TrimSpace(firstLine(text, 400))
	lower := strings.ToLower(first)
	for _, prefix := range []string{"error", "fatal", "panic", "traceback", "exception", "failed:"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func firstLine(s string, max int) string {
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		s = s[:idx]
	}
	if len(s) > max {
		s = s[:max]
	}
	return s
}

func detectNativeFilter(text string) *nativeFilter {
	head := text
	if len(head) > nativeDetectWindow {
		head = head[:nativeDetectWindow]
	}
	if reGitDiff.MatchString(head) || reGitDiffHunk.MatchString(head) {
		return findFilter("git-diff")
	}
	if looksLikeGitStatus(head) {
		return findFilter("git-status")
	}
	if reBuildOutput.MatchString(head) {
		return findFilter("build-output")
	}
	if mostlyPorcelain(head) {
		return findFilter("git-status")
	}
	if countGitLogLines(head) >= 2 {
		return findFilter("git-log")
	}
	lines := strings.Split(head, "\n")
	nonEmpty := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			nonEmpty = append(nonEmpty, line)
		}
	}
	first5 := nonEmpty
	if len(first5) > 5 {
		first5 = first5[:5]
	}
	for _, line := range first5 {
		if isGrepLine(line) {
			return findFilter("grep")
		}
	}
	if len(nonEmpty) >= 3 && allPathLike(nonEmpty) {
		return findFilter("find")
	}
	if reTreeGlyph.MatchString(head) {
		return findFilter("tree")
	}
	if reLsTotal.MatchString(head) || countMatches(head, reLsRow) >= 3 {
		return findFilter("ls")
	}
	if len(lines) >= readNumberedMinLines && isLineNumbered(lines) {
		return findFilter("read-numbered")
	}
	return nil
}

func findFilter(name string) *nativeFilter {
	for i := range nativeFilters {
		if nativeFilters[i].name == name {
			return &nativeFilters[i]
		}
	}
	return nil
}

// looksLikeGitStatus requires a real status skeleton, not just a stray
// "On branch" line inside a file read.
func looksLikeGitStatus(head string) bool {
	if !reOnBranchLine.MatchString(head) {
		return false
	}
	return reChangesSection.MatchString(head) || reUntrackedSection.MatchString(head) || reNothingToCommit.MatchString(head)
}

func mostlyPorcelain(head string) bool {
	lines := strings.Split(head, "\n")
	nonEmpty, hits := 0, 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		nonEmpty++
		if rePorcelainLine.MatchString(line) {
			hits++
		}
	}
	return nonEmpty >= 3 && float64(hits)/float64(nonEmpty) >= 0.6
}

func countGitLogLines(head string) int {
	count := 0
	for _, line := range strings.Split(head, "\n") {
		trimmed := strings.TrimSpace(line)
		stripped := strings.TrimLeft(reGraphPrefix.ReplaceAllString(trimmed, ""), " ")
		if reCommitHeader.MatchString(stripped) || reOnelineCommit.MatchString(stripped) {
			count++
		}
	}
	return count
}

func isGrepLine(line string) bool {
	first := strings.IndexByte(line, ':')
	if first < 0 {
		return false
	}
	second := strings.IndexByte(line[first+1:], ':')
	if second < 0 {
		return false
	}
	num := line[first+1 : first+1+second]
	if num == "" {
		return false
	}
	for _, r := range num {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func allPathLike(lines []string) bool {
	for _, line := range lines {
		if !isPathLike(line) {
			return false
		}
	}
	return true
}

func isPathLike(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" {
		return false
	}
	winPath := len(t) >= 3 && ((t[0] >= 'A' && t[0] <= 'Z') || (t[0] >= 'a' && t[0] <= 'z')) && t[1] == ':' && (t[2] == '\\' || t[2] == '/')
	if strings.Contains(t, ":") && !winPath {
		return false
	}
	return strings.HasPrefix(t, ".") || strings.HasPrefix(t, "/") || winPath ||
		strings.Contains(t, "/") || strings.Contains(t, "\\")
}

func isLineNumbered(lines []string) bool {
	sample := lines
	if len(sample) > 100 {
		sample = sample[:100]
	}
	nonEmpty, hits := 0, 0
	for _, line := range sample {
		if line == "" {
			continue
		}
		nonEmpty++
		if reLineNumbered.MatchString(line) {
			hits++
		}
	}
	return nonEmpty >= 5 && float64(hits)/float64(nonEmpty) >= readNumberedHitRatio
}

func countMatches(s string, re *regexp.Regexp) int {
	return len(re.FindAllStringIndex(s, -1))
}

// ---------- filters ----------

func filterGitDiff(diff string) string {
	var result []string
	currentFile := ""
	added, removed := 0, 0
	inHunk := false
	hunkShown, hunkSkipped := 0, 0
	truncated := false
	lines := strings.Split(diff, "\n")

outer:
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "diff --git"):
			if hunkSkipped > 0 {
				result = append(result, fmt.Sprintf("  ... (%d lines truncated)", hunkSkipped))
				truncated = true
				hunkSkipped = 0
			}
			if currentFile != "" && (added > 0 || removed > 0) {
				result = append(result, fmt.Sprintf("  +%d -%d", added, removed))
			}
			parts := strings.Split(line, " b/")
			if len(parts) > 1 {
				currentFile = strings.Join(parts[1:], " b/")
			} else {
				currentFile = "unknown"
			}
			result = append(result, "", currentFile)
			added, removed, hunkShown = 0, 0, 0
			inHunk = false
		case strings.HasPrefix(line, "@@"):
			if hunkSkipped > 0 {
				result = append(result, fmt.Sprintf("  ... (%d lines truncated)", hunkSkipped))
				truncated = true
				hunkSkipped = 0
			}
			inHunk = true
			hunkShown = 0
			result = append(result, "  "+line)
		case inHunk:
			switch {
			case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
				added++
				if hunkShown < gitDiffHunkMaxLines {
					result = append(result, "  "+line)
					hunkShown++
				} else {
					hunkSkipped++
				}
			case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
				removed++
				if hunkShown < gitDiffHunkMaxLines {
					result = append(result, "  "+line)
					hunkShown++
				} else {
					hunkSkipped++
				}
			case hunkShown < gitDiffHunkMaxLines && !strings.HasPrefix(line, `\`):
				if hunkShown > 0 {
					result = append(result, "  "+line)
					hunkShown++
				}
			}
		}
		if len(result) >= gitDiffMaxLines {
			result = append(result, "... (more changes truncated)")
			truncated = true
			break outer
		}
	}
	if hunkSkipped > 0 {
		result = append(result, fmt.Sprintf("  ... (%d lines truncated)", hunkSkipped))
		truncated = true
	}
	if currentFile != "" && (added > 0 || removed > 0) {
		result = append(result, fmt.Sprintf("  +%d -%d", added, removed))
	}
	if truncated {
		result = append(result, "[full diff truncated]")
	}
	return strings.Join(result, "\n")
}

func filterGitStatus(input string) string {
	lines := strings.Split(input, "\n")
	if len(lines) == 0 || (len(lines) == 1 && strings.TrimSpace(lines[0]) == "") {
		return "Clean working tree"
	}
	branch := ""
	var stagedFiles, modifiedFiles, untrackedFiles []string
	staged, modified, untracked, conflicts := 0, 0, 0, 0

	for _, raw := range lines {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if m := reOnBranch.FindStringSubmatch(raw); m != nil {
			branch = m[1]
			continue
		}
		if strings.HasPrefix(raw, "##") {
			branch = strings.TrimSpace(strings.TrimPrefix(raw, "##"))
			continue
		}
		if len(raw) >= 3 && rePorcelainLine.MatchString(raw) {
			x, y := raw[0], raw[1]
			file := raw[3:]
			if raw[:2] == "??" {
				untracked++
				untrackedFiles = append(untrackedFiles, file)
				continue
			}
			if strings.ContainsRune("MADRC", rune(x)) {
				staged++
				stagedFiles = append(stagedFiles, file)
			} else if x == 'U' {
				conflicts++
			}
			if y == 'M' || y == 'D' {
				modified++
				modifiedFiles = append(modifiedFiles, file)
			}
			continue
		}
		if m := reLongStatus.FindStringSubmatch(raw); m != nil {
			kind, path := m[1], strings.TrimSpace(m[2])
			switch kind {
			case "both modified":
				conflicts++
			case "modified", "deleted":
				modified++
				modifiedFiles = append(modifiedFiles, path)
			case "new file", "renamed":
				staged++
				stagedFiles = append(stagedFiles, path)
			}
		}
	}

	var b strings.Builder
	if branch != "" {
		b.WriteString("* " + branch + "\n")
	}
	writeStatusGroup(&b, "+ Staged", stagedFiles, staged, statusMaxFiles)
	writeStatusGroup(&b, "~ Modified", modifiedFiles, modified, statusMaxFiles)
	writeStatusGroup(&b, "? Untracked", untrackedFiles, untracked, statusMaxUntracked)
	if conflicts > 0 {
		fmt.Fprintf(&b, "conflicts: %d files\n", conflicts)
	}
	if staged == 0 && modified == 0 && untracked == 0 && conflicts == 0 {
		b.WriteString("clean - nothing to commit\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func writeStatusGroup(b *strings.Builder, label string, files []string, count, cap int) {
	if count == 0 {
		return
	}
	fmt.Fprintf(b, "%s: %d files\n", label, count)
	show := files
	if len(show) > cap {
		show = show[:cap]
	}
	for _, f := range show {
		b.WriteString("   " + f + "\n")
	}
	if len(files) > cap {
		fmt.Fprintf(b, "   ... +%d more\n", len(files)-cap)
	}
}

func filterGitLog(input string) string {
	lines := strings.Split(input, "\n")
	first := ""
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			first = line
			break
		}
	}
	if first == "" {
		return input
	}
	stripped := strings.TrimLeft(reGraphPrefix.ReplaceAllString(first, ""), " ")
	oneline := reOnelineCommit.MatchString(stripped) && !reCommitHeader.MatchString(first)

	var result []string
	skipped := 0
	if oneline {
		shown := 0
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || reGraphOnly.MatchString(trimmed) {
				continue
			}
			clean := strings.TrimSpace(reGraphPrefix.ReplaceAllString(trimmed, ""))
			if shown < gitLogMaxCommits {
				result = append(result, clean)
				shown++
			} else {
				skipped++
			}
		}
	} else {
		shown := 0
		inCommit, inBody, subjectPushed := false, false, false
		bodyLines := 0
		var header *commitHeader
		for _, line := range lines {
			trimmed := strings.TrimLeft(line, " \t")
			if reCommitHeader.MatchString(trimmed) {
				if inCommit && bodyLines > gitLogBodyMaxLines {
					result = append(result, fmt.Sprintf("    ... (%d body lines truncated)", bodyLines-gitLogBodyMaxLines))
				}
				if shown >= gitLogMaxCommits {
					skipped++
					inCommit, inBody, subjectPushed = true, false, true
					bodyLines = 0
					continue
				}
				inCommit, inBody, subjectPushed = true, false, false
				bodyLines = 0
				fields := strings.Fields(trimmed)
				sha := ""
				if len(fields) >= 2 {
					sha = fields[1]
				}
				if len(sha) > 12 {
					sha = sha[:12]
				}
				header = &commitHeader{sha: sha}
				continue
			}
			if !inCommit {
				continue
			}
			if reMerge.MatchString(trimmed) {
				if header != nil {
					header.merge = true
				}
				continue
			}
			if m := reAuthor.FindStringSubmatch(trimmed); m != nil {
				if header != nil {
					header.author = strings.TrimSpace(m[1])
				}
				continue
			}
			if m := reDate.FindStringSubmatch(trimmed); m != nil {
				if header != nil {
					header.date = strings.TrimSpace(m[1])
				}
				continue
			}
			if trimmed == "" && !inBody && header != nil && !subjectPushed {
				inBody = true
				tag := ""
				if header.merge {
					tag = " [merge]"
				}
				author := ""
				if header.author != "" {
					author = " " + header.author
				}
				date := ""
				if header.date != "" {
					date = " (" + header.date + ")"
				}
				result = append(result, header.sha+tag+author+date)
				shown++
				subjectPushed = true
				continue
			}
			if inBody {
				if reDiffMarker.MatchString(trimmed) || trimmed == "" {
					continue
				}
				if shown > gitLogMaxCommits {
					bodyLines++
					continue
				}
				if bodyLines < gitLogBodyMaxLines {
					result = append(result, "    "+trimmed)
					bodyLines++
				}
			}
		}
		if inCommit && bodyLines > gitLogBodyMaxLines {
			result = append(result, fmt.Sprintf("    ... (%d body lines truncated)", bodyLines-gitLogBodyMaxLines))
		}
	}
	if len(result) == 0 {
		return input
	}
	if skipped > 0 {
		result = append(result, fmt.Sprintf("... (%d more commits truncated)", skipped))
	}
	return strings.Join(result, "\n")
}

type commitHeader struct {
	sha    string
	merge  bool
	author string
	date   string
}

func filterBuildOutput(input string) string {
	lines := strings.Split(input, "\n")
	if len(lines) == 0 {
		return input
	}
	var errorsOut, warnings, deprecations, summaryLines []string
	compiling, downloading := 0, 0
	inCargoError := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if inCargoError {
			if trimmed == "" {
				inCargoError = false
				continue
			}
			if reCargoCont.MatchString(line) {
				errorsOut = append(errorsOut, line)
				continue
			}
			inCargoError = false
		}
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		switch {
		case strings.HasPrefix(lower, "npm err!") || strings.HasPrefix(lower, "npm error") || strings.HasPrefix(lower, "yarn error"):
			errorsOut = append(errorsOut, line)
		case strings.HasPrefix(lower, "npm warn deprecated"):
			deprecations = append(deprecations, line)
		case strings.HasPrefix(lower, "npm warn") || strings.HasPrefix(lower, "yarn warn"):
			warnings = append(warnings, line)
		case strings.HasPrefix(lower, "error[") || strings.HasPrefix(lower, "error:") || strings.HasPrefix(lower, "error -->"):
			errorsOut = append(errorsOut, line)
			inCargoError = true
		case strings.HasPrefix(lower, "warning[") || strings.HasPrefix(lower, "warning:") || strings.HasPrefix(lower, "warning -->"):
			warnings = append(warnings, line)
			inCargoError = true
		case strings.HasPrefix(lower, "error:"), strings.HasPrefix(trimmed, "[ERROR]"), strings.HasPrefix(trimmed, "BUILD FAILED"):
			errorsOut = append(errorsOut, line)
		case strings.HasPrefix(trimmed, "[WARNING]"):
			warnings = append(warnings, line)
		case strings.HasPrefix(lower, "compiling "):
			compiling++
		case strings.HasPrefix(lower, "downloading "), strings.HasPrefix(lower, "fetching "):
			downloading++
		case isBuildSummary(trimmed):
			summaryLines = append(summaryLines, line)
		}
	}

	var b strings.Builder
	for i, d := range deprecations {
		if i >= buildDeprecationKeep {
			break
		}
		b.WriteString(d + "\n")
	}
	if len(deprecations) > buildDeprecationKeep {
		fmt.Fprintf(&b, "... +%d more deprecated packages\n", len(deprecations)-buildDeprecationKeep)
	}
	if compiling > 0 {
		fmt.Fprintf(&b, "Compiled %d packages\n", compiling)
	}
	if downloading > 0 {
		fmt.Fprintf(&b, "Downloaded %d packages\n", downloading)
	}
	for _, e := range errorsOut {
		b.WriteString(e + "\n")
	}
	for i, w := range warnings {
		if i >= buildWarningsKeep {
			break
		}
		b.WriteString(w + "\n")
	}
	if len(warnings) > buildWarningsKeep {
		fmt.Fprintf(&b, "... +%d more warnings\n", len(warnings)-buildWarningsKeep)
	}
	for _, s := range summaryLines {
		b.WriteString(s + "\n")
	}
	out := strings.TrimRight(b.String(), "\n")
	if out == "" {
		return input
	}
	return out
}

func isBuildSummary(line string) bool {
	lower := strings.ToLower(strings.TrimSpace(line))
	for _, prefix := range []string{"added ", "removed ", "changed ", "audited ", "installed ", "finished ", "build success", "successfully installed", "successfully built", "to address ", "run `npm audit`", "run `npm fund`"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	if strings.Contains(lower, "packages are looking for funding") {
		return true
	}
	fields := strings.Fields(lower)
	if len(fields) >= 2 {
		if _, err := strconv.Atoi(fields[0]); err == nil {
			word := fields[1]
			if strings.HasPrefix(word, "vulnerabilit") || strings.HasPrefix(word, "package") || strings.HasPrefix(word, "warning") || strings.HasPrefix(word, "error") {
				return true
			}
		}
	}
	return false
}

func filterGrep(input string) string {
	type match struct{ line, content string }
	byFile := map[string][]match{}
	total := 0
	for _, line := range strings.Split(input, "\n") {
		first := strings.IndexByte(line, ':')
		if first < 0 {
			continue
		}
		second := strings.IndexByte(line[first+1:], ':')
		if second < 0 {
			continue
		}
		file := line[:first]
		num := line[first+1 : first+1+second]
		content := line[first+1+second+1:]
		if !digits(num) {
			continue
		}
		total++
		byFile[file] = append(byFile[file], match{num, strings.TrimSpace(content)})
	}
	if total == 0 {
		return input
	}
	files := make([]string, 0, len(byFile))
	for f := range byFile {
		files = append(files, f)
	}
	sort.Strings(files)
	var b strings.Builder
	fmt.Fprintf(&b, "%d matches in %dF:\n\n", total, len(files))
	for _, file := range files {
		matches := byFile[file]
		fmt.Fprintf(&b, "[file] %s (%d):\n", file, len(matches))
		show := matches
		if len(show) > grepPerFileMax {
			show = show[:grepPerFileMax]
		}
		for _, m := range show {
			fmt.Fprintf(&b, "  %4s: %s\n", m.line, m.content)
		}
		if len(matches) > grepPerFileMax {
			fmt.Fprintf(&b, "  +%d\n", len(matches)-grepPerFileMax)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func filterFind(input string) string {
	var lines []string
	for _, line := range strings.Split(input, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return input
	}
	byDir := map[string][]string{}
	for _, path := range lines {
		last := strings.LastIndexAny(path, `/\`)
		dir, base := ".", path
		if last >= 0 {
			dir = path[:last]
			if dir == "" {
				dir = "/"
			}
			base = path[last+1:]
		}
		byDir[dir] = append(byDir[dir], base)
	}
	dirs := make([]string, 0, len(byDir))
	for d := range byDir {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	var b strings.Builder
	fmt.Fprintf(&b, "%d files in %d dirs:\n\n", len(lines), len(dirs))
	showDirs := dirs
	if len(showDirs) > findTotalDirMax {
		showDirs = showDirs[:findTotalDirMax]
	}
	for _, dir := range showDirs {
		files := byDir[dir]
		fmt.Fprintf(&b, "%s/  (%d)\n", dir, len(files))
		show := files
		if len(show) > findPerDirMax {
			show = show[:findPerDirMax]
		}
		for _, f := range show {
			b.WriteString("  " + f + "\n")
		}
		if len(files) > findPerDirMax {
			fmt.Fprintf(&b, "  +%d\n", len(files)-findPerDirMax)
		}
	}
	if len(dirs) > findTotalDirMax {
		fmt.Fprintf(&b, "\n+%d more dirs\n", len(dirs)-findTotalDirMax)
	}
	return b.String()
}

func filterLS(input string) string {
	var dirs []string
	var files [][2]string
	byExt := map[string]int{}
	for _, line := range strings.Split(input, "\n") {
		if strings.HasPrefix(line, "total ") || line == "" {
			continue
		}
		idx := reLsDate.FindStringIndex(line)
		if idx == nil {
			continue
		}
		name := line[idx[1]:]
		before := strings.Fields(line[:idx[0]])
		if len(before) < 4 {
			continue
		}
		perms := before[0]
		fileType := perms[0]
		size := 0
		for i := len(before) - 1; i >= 0; i-- {
			if n, err := strconv.Atoi(before[i]); err == nil && strconv.Itoa(n) == before[i] {
				size = n
				break
			}
		}
		if name == "." || name == ".." || lsNoiseDirs[name] {
			continue
		}
		switch fileType {
		case 'd':
			dirs = append(dirs, name)
		case '-', 'l':
			ext := "no ext"
			if dot := strings.LastIndexByte(name, '.'); dot > 0 {
				ext = name[dot:]
			}
			byExt[ext]++
			files = append(files, [2]string{name, humanSize(size)})
		}
	}
	if len(dirs) == 0 && len(files) == 0 {
		return input
	}
	var b strings.Builder
	for _, d := range dirs {
		b.WriteString(d + "/\n")
	}
	for _, f := range files {
		b.WriteString(f[0] + "  " + f[1] + "\n")
	}
	fmt.Fprintf(&b, "\nSummary: %d files, %d dirs", len(files), len(dirs))
	if len(byExt) > 0 {
		type extCount struct {
			ext   string
			count int
		}
		counts := make([]extCount, 0, len(byExt))
		for ext, n := range byExt {
			counts = append(counts, extCount{ext, n})
		}
		sort.Slice(counts, func(i, j int) bool {
			if counts[i].count != counts[j].count {
				return counts[i].count > counts[j].count
			}
			return counts[i].ext < counts[j].ext
		})
		show := counts
		if len(show) > lsExtSummaryTop {
			show = show[:lsExtSummaryTop]
		}
		parts := make([]string, 0, len(show))
		for _, c := range show {
			parts = append(parts, fmt.Sprintf("%d %s", c.count, c.ext))
		}
		b.WriteString(" (" + strings.Join(parts, ", "))
		if len(counts) > lsExtSummaryTop {
			fmt.Fprintf(&b, ", +%d more", len(counts)-lsExtSummaryTop)
		}
		b.WriteString(")")
	}
	return b.String()
}

func humanSize(bytes int) string {
	switch {
	case bytes >= 1_048_576:
		return fmt.Sprintf("%.1fM", float64(bytes)/1_048_576)
	case bytes >= 1024:
		return fmt.Sprintf("%.1fK", float64(bytes)/1024)
	default:
		return fmt.Sprintf("%dB", bytes)
	}
}

func filterTree(input string) string {
	lines := strings.Split(input, "\n")
	var filtered []string
	for _, line := range lines {
		if strings.Contains(line, "director") && strings.Contains(line, "file") {
			continue
		}
		if strings.TrimSpace(line) == "" && len(filtered) == 0 {
			continue
		}
		filtered = append(filtered, line)
	}
	for len(filtered) > 0 && strings.TrimSpace(filtered[len(filtered)-1]) == "" {
		filtered = filtered[:len(filtered)-1]
	}
	if len(filtered) > treeMaxLines {
		cut := len(filtered) - treeMaxLines
		return strings.Join(filtered[:treeMaxLines], "\n") + fmt.Sprintf("\n... +%d more lines", cut)
	}
	return strings.Join(filtered, "\n")
}

func filterReadNumbered(input string) string {
	lines := strings.Split(input, "\n")
	if len(lines) < readNumberedMinLines {
		return input
	}
	head := lines[:readNumberedHeadLines]
	tail := lines[len(lines)-readNumberedTailLines:]
	cut := len(lines) - len(head) - len(tail)
	out := make([]string, 0, len(head)+1+len(tail))
	out = append(out, head...)
	out = append(out, fmt.Sprintf("... +%d lines truncated (file continues)", cut))
	out = append(out, tail...)
	return strings.Join(out, "\n")
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
