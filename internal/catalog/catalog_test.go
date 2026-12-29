package catalog

import (
	"strings"
	"testing"
)

func row(parts ...string) string {
	for len(parts) < columnCount {
		parts = append(parts, "")
	}
	return strings.Join(parts, "|")
}

func TestLoadRepositoryCatalog(t *testing.T) {
	c, err := Load("../../scripts/tools.catalog")
	if err != nil {
		t.Fatalf("Load repository catalog: %v", err)
	}
	if len(c.Tools) == 0 {
		t.Fatal("catalog has no tools")
	}
	for _, tool := range c.Tools {
		switch tool.Method {
		case "apt", "winget", "remote", "recipe", "manual":
		default:
			t.Fatalf("unexpected method %q for %s", tool.Method, tool.ID)
		}
	}
	linux := c.ForPlatform("linux")
	windows := c.ForPlatform("windows")
	if len(linux) == 0 || len(windows) == 0 {
		t.Fatalf("expected linux and windows tools, got %d/%d", len(linux), len(windows))
	}
	if tool, ok := c.Match("linux", "ripgrep"); !ok || tool.ID != "rg" {
		t.Fatalf("expected pkg match ripgrep -> rg, got %#v %v", tool, ok)
	}
	if tool, ok := c.Match("linux", "claude-code"); !ok || tool.ID != "claude" {
		t.Fatalf("expected alias match claude-code -> claude, got %#v %v", tool, ok)
	}
	if wave, ok := c.Match("windows", "GitHub.cli"); !ok || wave.ID != "gh" {
		t.Fatalf("expected windows pkg match GitHub.cli -> gh, got %#v %v", wave, ok)
	}
	if wave, ok := c.Match("windows", "gh"); !ok || !wave.RequiresScopeChoice() {
		t.Fatalf("expected windows gh to require scope choice, got %#v %v", wave, ok)
	}
	if _, ok := c.Match("windows", "git"); ok {
		t.Fatal("linux-only tool matched windows platform")
	}
	if docker, ok := c.Match("linux", "docker"); !ok || docker.Method != "recipe" || docker.Pkg != "docker-engine" || docker.Scope != "system" {
		t.Fatalf("expected linux docker recipe entry, got %#v %v", docker, ok)
	}
	if codexWin, ok := c.Match("windows", "codex"); !ok || codexWin.Target != `%LOCALAPPDATA%\Programs\OpenAI\Codex\bin\codex.exe` {
		t.Fatalf("expected windows codex target in LOCALAPPDATA\\Programs\\OpenAI\\Codex\\bin, got %#v %v", codexWin, ok)
	}
	if fvmLin, ok := c.Match("linux", "fvm"); !ok || fvmLin.Method != "remote" || fvmLin.Target != "~/fvm/bin/fvm" || fvmLin.EffectiveGroup() != "runtime" || fvmLin.Upstream != "github:btwld/fvm" {
		t.Fatalf("expected linux fvm remote entry in runtime with upstream, got %#v %v", fvmLin, ok)
	}
	if sbLin, ok := c.Match("linux", "shorebird"); !ok || sbLin.Method != "remote" || sbLin.Target != "~/.shorebird/bin/shorebird" || sbLin.EffectiveGroup() != "runtime" || sbLin.Upstream != "github:shorebirdtech/shorebird" || sbLin.UpdateCmd != "shorebird upgrade" {
		t.Fatalf("expected linux shorebird remote entry with update_cmd, got %#v %v", sbLin, ok)
	}
	if uvLin, ok := c.Match("linux", "uv"); !ok || uvLin.Upstream != "github:astral-sh/uv" {
		t.Fatalf("expected linux uv upstream github:astral-sh/uv, got %#v %v", uvLin, ok)
	}
	if fvmWin, ok := c.Match("windows", "fvm"); !ok || fvmWin.Method != "manual" || fvmWin.EffectiveGroup() != "runtime" || fvmWin.Upstream != "github:btwld/fvm" {
		t.Fatalf("expected windows fvm manual entry in runtime with upstream, got %#v %v", fvmWin, ok)
	}
	if sbWin, ok := c.Match("windows", "shorebird"); !ok || sbWin.Method != "remote" || sbWin.Target != `%USERPROFILE%\.shorebird\bin\shorebird.bat` || sbWin.EffectiveGroup() != "runtime" || sbWin.Upstream != "github:shorebirdtech/shorebird" || sbWin.UpdateCmd != "shorebird upgrade" {
		t.Fatalf("expected windows shorebird remote entry with update_cmd, got %#v %v", sbWin, ok)
	}
}

func TestParseInvalidCatalogs(t *testing.T) {
	validApt := row("a", "a", "linux", "apt", "a", "", "", "system", "", "a --version")
	validWinget := row("w", "w", "windows", "winget", "Pkg", "", "", "user,system", "", "w --version")
	validRemote := row("t", "t", "linux", "remote", "", "https://example.invalid/t-{arch}.tar.gz", "binary", "user", "~/.local/bin/t", "t --version")
	validRecipe := row("r", "r", "linux", "recipe", "example-recipe", "", "", "system", "", "r --version")
	cases := []struct {
		name  string
		lines []string
	}{
		{"header", []string{"wrong"}},
		{"columns", []string{"a|a|linux|apt"}},
		{"platform", []string{row("x", "x", "darwin", "apt", "x", "", "", "system", "", "x --version")}},
		{"method", []string{row("x", "x", "linux", "github", "x", "", "", "system", "", "x --version")}},
		{"duplicate-id", []string{validApt, row("a", "a2", "linux", "apt", "a2", "", "", "system", "", "a2 --version")}},
		{"duplicate-name", []string{validApt, row("rg", "a", "linux", "apt", "ripgrep", "", "", "system", "", "rg --version")}},
		{"apt-missing-pkg", []string{row("a", "a", "linux", "apt", "", "", "", "system", "", "a --version")}},
		{"apt-scope", []string{row("a", "a", "linux", "apt", "a", "", "", "user", "", "a --version")}},
		{"apt-url", []string{row("a", "a", "linux", "apt", "a", "https://x", "", "system", "", "a --version")}},
		{"winget-scope", []string{row("w", "w", "windows", "winget", "Pkg", "", "", "any", "", "w --version")}},
		{"winget-missing-pkg", []string{row("w", "w", "windows", "winget", "", "", "", "system", "", "w --version")}},
		{"remote-http", []string{row("t", "t", "linux", "remote", "", "http://example.invalid/tool", "binary", "user", "~/.local/bin/t", "t --version")}},
		{"remote-ver", []string{row("t", "t", "linux", "remote", "", "https://example.invalid/tool-{ver}.tar.gz", "binary", "user", "~/.local/bin/t", "t --version")}},
		{"remote-unknown-var", []string{row("t", "t", "linux", "remote", "", "https://example.invalid/tool-{nope}.tar.gz", "binary", "user", "~/.local/bin/t", "t --version")}},
		{"remote-kind", []string{row("t", "t", "linux", "remote", "", "https://example.invalid/tool", "zip", "user", "~/.local/bin/t", "t --version")}},
		{"remote-scope", []string{row("t", "t", "linux", "remote", "", "https://example.invalid/tool", "binary", "system", "~/.local/bin/t", "t --version")}},
		{"remote-target", []string{row("t", "t", "linux", "remote", "", "https://example.invalid/tool", "binary", "user", "", "t --version")}},
		{"remote-sha", []string{row("t", "t", "linux", "remote", "", "https://example.invalid/tool", "binary", "user", "~/.local/bin/t", "t --version", "abc")}},
		{"remote-pkg", []string{row("t", "t", "linux", "remote", "pkg", "https://example.invalid/tool", "binary", "user", "~/.local/bin/t", "t --version")}},
		{"manual-instructions", []string{row("m", "m", "windows", "manual", "", "", "", "", "", "m --version")}},
		{"manual-scope", []string{row("m", "m", "windows", "manual", "", "", "", "user", "", "m --version", "", "do it")}},
		{"recipe-missing-pkg", []string{row("r", "r", "linux", "recipe", "", "", "", "system", "", "r --version")}},
		{"recipe-pkg-whitespace", []string{row("r", "r", "linux", "recipe", "bad recipe", "", "", "system", "", "r --version")}},
		{"recipe-scope", []string{row("r", "r", "linux", "recipe", "example-recipe", "", "", "user", "", "r --version")}},
		{"invalid-group", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "bad group!")}},
		{"reserved-group-all", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "all")}},
		{"leading-hyphen-group", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "-ai")}},
		{"leading-underscore-group", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "_ai")}},
		{"invalid-upstream", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "core", "gitlab:a/b")}},
		{"apt-update-cmd", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "core", "", "g upgrade")}},
		{"upstream-traversal-owner", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "core", "github:../admin")}},
		{"upstream-traversal-repo", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "core", "github:a/..")}},
		{"upstream-dot-owner", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "core", "github:./a")}},
		{"upstream-dot-repo", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "core", "github:a/.")}},
		{"upstream-trailing-slash", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "core", "github:a/b/")}},
		{"upstream-extra-segment", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "core", "github:a/b/c")}},
		{"upstream-empty-owner", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "core", "github:/b")}},
		{"upstream-empty-repo", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "core", "github:a/")}},
		{"upstream-empty-spec", []string{row("g", "g", "linux", "apt", "g", "", "", "system", "", "g --version", "", "", "", "core", "github:")}},
		{"header15-row14-mismatch", []string{"g|g|linux|apt|g|||system||g --version||||core"}},
		{"header14-row13-mismatch", []string{"g|g|linux|apt|g|||system||g --version|||"}},
		{"recipe-target", []string{row("r", "r", "linux", "recipe", "example-recipe", "", "", "system", "/tmp/r", "r --version")}},
		{"recipe-url", []string{row("r", "r", "linux", "recipe", "example-recipe", "https://example.invalid", "", "system", "", "r --version")}},
		{"recipe-kind", []string{row("r", "r", "linux", "recipe", "example-recipe", "", "binary", "system", "", "r --version")}},
		{"recipe-sha256", []string{row("r", "r", "linux", "recipe", "example-recipe", "", "", "system", "", "r --version", strings.Repeat("a", 64))}},
		{"recipe-instructions", []string{row("r", "r", "linux", "recipe", "example-recipe", "", "", "system", "", "r --version", "", "manual")}},
		{"malformed-alias", []string{row("a", "a", "linux", "apt", "a", "", "", "system", "", "a --version", "", "", "a,")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := Header + "\n" + strings.Join(tc.lines, "\n") + "\n"
			if _, err := Parse(strings.NewReader(raw), "test.catalog"); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
	raw := Header + "\n" + validApt + "\n" + validWinget + "\n" + validRemote + "\n" + validRecipe + "\n"
	c, err := Parse(strings.NewReader(raw), "ok.catalog")
	if err != nil {
		t.Fatalf("valid catalog rejected: %v", err)
	}
	if len(c.Tools) != 4 {
		t.Fatalf("expected 4 tools, got %d", len(c.Tools))
	}
}

func TestMethodHelpers(t *testing.T) {
	if got := (Tool{Method: "apt", Pkg: "git"}).SourceDescription(); got != "apt package git" {
		t.Fatalf("unexpected source description: %q", got)
	}
	if got := (Tool{Method: "recipe", Pkg: "docker-engine"}).SourceDescription(); got != "recipe docker-engine" {
		t.Fatalf("unexpected recipe source description: %q", got)
	}
	if got := (Tool{Method: "manual"}).SourceDescription(); got != "manual instructions" {
		t.Fatalf("unexpected manual source description: %q", got)
	}
	if got := (Tool{Method: "winget", Scope: "user,system"}).AllowedScopes(); len(got) != 2 || got[0] != "user" || got[1] != "system" {
		t.Fatalf("unexpected allowed scopes: %#v", got)
	}
	if (Tool{Method: "winget", Scope: "system"}).RequiresScopeChoice() {
		t.Fatal("fixed winget scope must not prompt")
	}
}

func TestDynamicGroupsAndLegacyHeader(t *testing.T) {
	// 1. Legacy 13-column header stays readable and defaults EffectiveGroup() to "other".
	legacy := legacyHeader + "\n" +
		"git|git|linux|apt|git|||system||git --version|||\n"
	cLegacy, err := Parse(strings.NewReader(legacy), "legacy.catalog")
	if err != nil {
		t.Fatalf("legacy 13-column catalog rejected: %v", err)
	}
	if got := cLegacy.Tools[0].EffectiveGroup(); got != "other" {
		t.Fatalf("expected default group 'other', got %q", got)
	}

	// 2. Dynamic 14-column groups preserve first-seen order without hardcoded enum,
	// normalize uppercase slugs, and stay isolated by platform.
	dynamic := legacyHeader14 + "\n" +
		"a|a|linux|apt|a|||system||a --version||||custom-db\n" +
		"b|b|linux|apt|b|||system||b --version||||AI\n" +
		"c|c|linux|apt|c|||system||c --version||||custom-db\n" +
		"d|d|linux|apt|d|||system||d --version||||\n" +
		"w|w|windows|winget|W.W|||user||w --version||||win-only\n"
	cDyn, err := Parse(strings.NewReader(dynamic), "dyn.catalog")
	if err != nil {
		t.Fatalf("dynamic catalog rejected: %v", err)
	}
	want := []string{"custom-db", "ai", "other"}
	got := cDyn.Groups("linux")
	if len(got) != len(want) {
		t.Fatalf("Groups = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Groups[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if winGroups := cDyn.Groups("windows"); len(winGroups) != 1 || winGroups[0] != "win-only" {
		t.Fatalf("expected windows group [win-only], got %v", winGroups)
	}

	// 3. Legacy 15-column header stays readable and leaves UpdateCmd empty.
	legacy15 := legacyHeader15 + "\n" +
		"uv|uv|linux|remote||https://example.com/uv.tar.gz|binary|user|~/.local/bin/uv|uv --version||||runtime|github:astral-sh/uv\n"
	cLegacy15, err := Parse(strings.NewReader(legacy15), "legacy15.catalog")
	if err != nil {
		t.Fatalf("legacy 15-column catalog rejected: %v", err)
	}
	if cLegacy15.Tools[0].Upstream != "github:astral-sh/uv" || cLegacy15.Tools[0].UpdateCmd != "" {
		t.Fatalf("unexpected legacy15 tool: %#v", cLegacy15.Tools[0])
	}

	// 4. Legacy 14-column header stays readable and leaves Upstream empty.
	legacy14 := legacyHeader14 + "\n" +
		"git|git|linux|apt|git|||system||git --version||||core\n"
	cLegacy14, err := Parse(strings.NewReader(legacy14), "legacy14.catalog")
	if err != nil {
		t.Fatalf("legacy 14-column catalog rejected: %v", err)
	}
	if cLegacy14.Tools[0].EffectiveGroup() != "core" || cLegacy14.Tools[0].Upstream != "" {
		t.Fatalf("unexpected legacy14 tool: %#v", cLegacy14.Tools[0])
	}

	// 4. Legacy 13-column header rejects a 14-column row.
	mixed := legacyHeader + "\n" +
		"git|git|linux|apt|git|||system||git --version||||core\n"
	if _, err := Parse(strings.NewReader(mixed), "mixed.catalog"); err == nil {
		t.Fatal("expected error for 13-col header with 14-col row")
	}
}
