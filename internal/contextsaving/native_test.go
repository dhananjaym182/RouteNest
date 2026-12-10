package contextsaving

import (
	"context"
	"strings"
	"testing"

	"routenest/internal/config"
)

func TestNativeGitDiff(t *testing.T) {
	in := `diff --git a/a.txt b/a.txt
index 1111111..2222222 100644
--- a/a.txt
+++ b/a.txt
@@ -1,3 +1,4 @@
 context line
-removed line
+added one
+added two
 context two
`
	out := filterGitDiff(in)
	if len(out) >= len(in) {
		t.Fatalf("not smaller: %q", out)
	}
	if !strings.Contains(out, "a.txt") || !strings.Contains(out, "@@") || !strings.Contains(out, "+2 -1") {
		t.Fatalf("lost essentials: %q", out)
	}
}

func TestNativeGitStatus(t *testing.T) {
	in := "## main...origin/main\n M a.go\n M b.go\n?? c.txt\nA  d.go\n"
	out := filterGitStatus(in)
	for _, want := range []string{"* main...origin/main", "~ Modified: 2 files", "? Untracked: 1 files", "+ Staged: 1 files"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
}

func TestNativeStatusDetectionRequiresSkeleton(t *testing.T) {
	// A file read that merely mentions "On branch" must not become a status.
	text := "On branch main\n" + strings.Repeat("some unrelated file content line\n", 40)
	if f := detectNativeFilter(text); f != nil && f.name == "git-status" {
		t.Fatalf("misdetected status from plain text: %q", f.name)
	}
	// A real long-form status keeps the branch plus a changes/untracked section.
	statusText := "On branch main\nChanges not staged for commit:\n  modified:   a.go\n" + strings.Repeat("  modified:   file.go\n", 30)
	if f := detectNativeFilter(statusText); f == nil || f.name != "git-status" {
		t.Fatalf("status not detected: %+v", f)
	}
}

func TestNativeGrep(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 30; i++ {
		b.WriteString("src/a.go:" + itoa(i) + ":match line " + itoa(i) + "\n")
	}
	out := filterGrep(b.String())
	if !strings.Contains(out, "30 matches in 1F") || !strings.Contains(out, "+20") {
		t.Fatalf("grep compaction = %q", out)
	}
}

func TestNativeFind(t *testing.T) {
	in := "src/a.go\nsrc/b.go\nsrc/c.go\npkg/d.go\n"
	out := filterFind(in)
	if !strings.Contains(out, "4 files in 2 dirs") || !strings.Contains(out, "src/  (3)") {
		t.Fatalf("find compaction = %q", out)
	}
}

func TestNativeLS(t *testing.T) {
	in := `total 8
drwxr-xr-x  2 user group 4096 Jan  1 12:00 src
-rw-r--r--  1 user group 1234 Jan  1 12:00 a.txt
-rw-r--r--  1 user group 2048 Jan  1 12:00 b.go
`
	out := filterLS(in)
	if !strings.Contains(out, "src/") || !strings.Contains(out, "a.txt  1.2K") || !strings.Contains(out, "Summary: 2 files, 1 dirs") {
		t.Fatalf("ls compaction = %q", out)
	}
}

func TestNativeReadNumbered(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 260; i++ {
		b.WriteString("  " + itoa(i) + "|line " + itoa(i) + "\n")
	}
	out := filterReadNumbered(b.String())
	if !strings.Contains(out, "lines truncated (file continues)") {
		t.Fatalf("read-numbered compaction = %q", out)
	}
}

func TestNativeBuildOutput(t *testing.T) {
	in := `npm warn deprecated left-pad@1.0.0
Compiling core
Compiling util
error[E0432]: unresolved import
 --> src/main.rs:2:5
  |
2 | use missing::Thing;
  |     ^^^^^^^
npm ERR! code ELIFECYCLE
added 12 packages
`
	out := filterBuildOutput(in)
	if !strings.Contains(out, "Compiled 2 packages") || !strings.Contains(out, "unresolved import") || !strings.Contains(out, "added 12 packages") {
		t.Fatalf("build compaction = %q", out)
	}
	if strings.Contains(out, "Compiling core") {
		t.Fatalf("progress kept: %q", out)
	}
}

func TestNativeSkipsErrorToolResults(t *testing.T) {
	params := map[string]any{"messages": []any{
		map[string]any{"role": "tool", "tool_call_id": "c1", "content": "Error: build failed\n" + strings.Repeat("x", 2000)},
	}}
	policy := config.ContextSaver{Enabled: true, Engine: config.ContextSaverEngineNative, MinTokens: 1}
	receipt := CompressParams(context.Background(), policy, "m", params)
	if receipt.Applied || receipt.Skipped != "no_filter" {
		t.Fatalf("error output compressed: %+v", receipt)
	}
}

func TestNativeCompressionIsIdempotent(t *testing.T) {
	fixtures := []string{
		buildGrepFixture(40),
		buildPorcelainFixture(40),
	}
	for _, in := range fixtures {
		out, filter := compressText(in)
		if filter == "" {
			t.Fatalf("fixture not compressed: %q", in[:20])
		}
		again, filter2 := compressText(out)
		if filter2 != "" || again != out {
			t.Fatalf("not idempotent for %s: %q -> %q", filter, out, again)
		}
	}
}

// TestNativeGitLogVerboseRejectsStatusMisdetection guards the regression where
// indented verbose commit bodies matched the porcelain status heuristic, so a
// git log was "compacted" to "clean - nothing to commit".
func TestNativeGitLogVerboseRejectsStatusMisdetection(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 4; i++ {
		b.WriteString("commit " + strings.Repeat("abcdef0123456789", 3) + itoa(i) + "\n")
		b.WriteString("Author: A <a@example.com>\n")
		b.WriteString("Date:   Fri Nov 27 23:37:20 2026 +0530\n\n")
		b.WriteString("    subject line " + itoa(i) + "\n")
		for j := 0; j < 8; j++ {
			b.WriteString("    indented commit body line " + itoa(j) + " with enough detail to fill the block\n")
		}
		b.WriteString("\n")
	}
	in := b.String()
	out, filter := compressText(in)
	if filter != "git-log" {
		t.Fatalf("filter = %q, want git-log", filter)
	}
	if strings.Contains(out, "clean - nothing to commit") || strings.Contains(out, "Clean working tree") {
		t.Fatalf("git log misdetected as status: %q", out)
	}
	if !strings.Contains(out, "abcdef012345") {
		t.Fatalf("commit hashes lost: %q", out)
	}
}

func TestCompressParamsNative(t *testing.T) {
	params := map[string]any{"messages": []any{
		map[string]any{"role": "system", "content": "sys"},
		map[string]any{"role": "tool", "tool_call_id": "c1", "content": buildGrepFixture(60)},
	}}
	policy := config.ContextSaver{Enabled: true, Engine: config.ContextSaverEngineNative, MinTokens: 1}
	receipt := CompressParams(context.Background(), policy, "m", params)
	if !receipt.Applied || receipt.Engine != "native" {
		t.Fatalf("receipt = %+v", receipt)
	}
	if len(receipt.Filters) == 0 || receipt.Filters[0] != "grep" {
		t.Fatalf("filters = %v", receipt.Filters)
	}
	msgs, _ := params["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("messages = %v", msgs)
	}
	if content, _ := msgs[1].(map[string]any)["content"].(string); !strings.Contains(content, "matches in") {
		t.Fatalf("compressed content = %q", content)
	}
}

func buildGrepFixture(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		b.WriteString("src/file.go:" + itoa(i) + ":some matching content on line " + itoa(i) + "\n")
	}
	return b.String()
}

func buildPorcelainFixture(n int) string {
	var b strings.Builder
	b.WriteString("## main\n")
	for i := 0; i < n; i++ {
		b.WriteString(" M file" + itoa(i) + ".go\n")
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := []byte{}
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
