// Package catalog loads and validates the flat, pipe-delimited tool catalog.
package catalog

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

// Header is the 16-column catalog header (with optional group, upstream, and update_cmd columns).
const Header = "id|cmd|platform|method|pkg|url|kind|scope|target|version_cmd|sha256|instructions|aliases|group|upstream|update_cmd"

const (
	legacyHeader15      = "id|cmd|platform|method|pkg|url|kind|scope|target|version_cmd|sha256|instructions|aliases|group|upstream"
	legacyHeader14      = "id|cmd|platform|method|pkg|url|kind|scope|target|version_cmd|sha256|instructions|aliases|group"
	legacyHeader        = "id|cmd|platform|method|pkg|url|kind|scope|target|version_cmd|sha256|instructions|aliases"
	legacyColumnCount   = 13
	legacyColumnCount14 = 14
	legacyColumnCount15 = 15
	columnCount         = 16
)

// Tool is one explicit platform/method provisioning row.
type Tool struct {
	ID           string
	Cmd          string
	Platform     string
	Method       string
	Pkg          string
	URL          string
	Kind         string
	Scope        string
	Target       string
	VersionCmd   string
	SHA256       string
	Instructions string
	Aliases      []string
	Group        string
	Upstream     string
	UpdateCmd    string
	Line         int
}

// Catalog is an immutable ordered set of tools.
type Catalog struct {
	Path  string
	Tools []Tool
}

var (
	sha256Pattern = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	placeholderRe = regexp.MustCompile(`\{([a-zA-Z0-9_]+)\}`)
	groupSlugRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	upstreamRe    = regexp.MustCompile(`^github:([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)$`)
	allowedVars   = map[string]bool{
		"arch": true, "os": true, "arch_rust": true, "os_lower": true,
	}
)

// Load reads and validates a catalog file.
func Load(path string) (*Catalog, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("catalog: open %s: %w", path, err)
	}
	defer f.Close()
	c, err := Parse(f, path)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// Parse reads and validates a catalog from an io.Reader.
func Parse(r io.Reader, path string) (*Catalog, error) {
	if path == "" {
		path = "<catalog>"
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	c := &Catalog{Path: path}
	headerSeen := false
	expectedCols := columnCount
	lineNo := 0
	seenID := map[string]bool{}
	seenName := map[string]map[string]string{}

	for scanner.Scan() {
		lineNo++
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if lineNo == 1 {
			line = strings.TrimPrefix(line, "\ufeff")
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !headerSeen {
			switch trimmed {
			case Header:
				expectedCols = columnCount
			case legacyHeader15:
				expectedCols = legacyColumnCount15
			case legacyHeader14:
				expectedCols = legacyColumnCount14
			case legacyHeader:
				expectedCols = legacyColumnCount
			default:
				return nil, fmt.Errorf("%s:%d: invalid catalog header", path, lineNo)
			}
			headerSeen = true
			continue
		}

		fields := strings.Split(line, "|")
		if len(fields) != expectedCols {
			return nil, fmt.Errorf("%s:%d: expected %d columns, got %d", path, lineNo, expectedCols, len(fields))
		}
		for i := range fields {
			fields[i] = strings.TrimSpace(fields[i])
		}

		aliases, err := ParseAliases(fields[12])
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
		}
		group := ""
		if expectedCols >= legacyColumnCount14 {
			group = strings.ToLower(fields[13])
		}
		upstream := ""
		if expectedCols >= legacyColumnCount15 {
			upstream = fields[14]
		}
		updateCmd := ""
		if expectedCols == columnCount {
			updateCmd = fields[15]
		}
		t := Tool{
			ID:           fields[0],
			Cmd:          fields[1],
			Platform:     fields[2],
			Method:       fields[3],
			Pkg:          fields[4],
			URL:          fields[5],
			Kind:         fields[6],
			Scope:        fields[7],
			Target:       fields[8],
			VersionCmd:   fields[9],
			SHA256:       fields[10],
			Instructions: fields[11],
			Aliases:      aliases,
			Group:        group,
			Upstream:     upstream,
			UpdateCmd:    updateCmd,
			Line:         lineNo,
		}
		if err := validateTool(&t); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
		}

		idKey := strings.ToLower(t.ID) + "|" + t.Platform
		if seenID[idKey] {
			return nil, fmt.Errorf("%s:%d: duplicate id/platform %q", path, lineNo, idKey)
		}
		seenID[idKey] = true

		if seenName[t.Platform] == nil {
			seenName[t.Platform] = map[string]string{}
		}
		names := append([]string{t.ID, t.Cmd}, t.Aliases...)
		if t.Pkg != "" {
			names = append(names, t.Pkg)
		}
		for _, name := range names {
			key := strings.ToLower(name)
			if prev, ok := seenName[t.Platform][key]; ok && !strings.EqualFold(prev, t.ID) {
				return nil, fmt.Errorf("%s:%d: duplicate name %q for platform %s", path, lineNo, name, t.Platform)
			}
			seenName[t.Platform][key] = t.ID
		}

		c.Tools = append(c.Tools, t)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("catalog: read %s: %w", path, err)
	}
	if !headerSeen {
		return nil, fmt.Errorf("%s: catalog header missing", path)
	}
	if len(c.Tools) == 0 {
		return nil, fmt.Errorf("%s: catalog contains no tools", path)
	}
	return c, nil
}

// ParseGitHubUpstream validates a "github:<owner>/<repo>" upstream spec,
// rejecting path traversal segments (".", ".."), and returns "<owner>/<repo>".
func ParseGitHubUpstream(spec string) (string, error) {
	m := upstreamRe.FindStringSubmatch(spec)
	if len(m) != 3 {
		return "", fmt.Errorf("invalid upstream %q (expected github:<owner>/<repo>)", spec)
	}
	owner, repo := m[1], m[2]
	if owner == "." || owner == ".." || repo == "." || repo == ".." {
		return "", fmt.Errorf("invalid upstream %q (path traversal segment not allowed)", spec)
	}
	return owner + "/" + repo, nil
}

func validateTool(t *Tool) error {
	if t.ID == "" || t.Cmd == "" || t.Platform == "" || t.Method == "" {
		return fmt.Errorf("id, cmd, platform, and method are required")
	}
	if t.Platform != "linux" && t.Platform != "windows" {
		return fmt.Errorf("unknown platform %q", t.Platform)
	}
	if strings.ContainsAny(t.ID, " \t") || strings.ContainsAny(t.Cmd, " \t") {
		return fmt.Errorf("id and cmd must not contain whitespace")
	}
	if t.SHA256 != "" && !sha256Pattern.MatchString(t.SHA256) {
		return fmt.Errorf("sha256 must be 64 hex characters")
	}
	if t.Group != "" {
		if t.Group == "all" {
			return fmt.Errorf("group name %q is reserved", t.Group)
		}
		if !groupSlugRe.MatchString(t.Group) {
			return fmt.Errorf("invalid group %q (expected lowercase slug [a-z0-9][a-z0-9_-]*)", t.Group)
		}
	}
	if t.Upstream != "" {
		if _, err := ParseGitHubUpstream(t.Upstream); err != nil {
			return err
		}
	}
	if t.UpdateCmd != "" && t.Method != "remote" {
		return fmt.Errorf("update_cmd is only supported for method remote")
	}

	switch t.Method {
	case "apt":
		if t.Pkg == "" {
			return fmt.Errorf("method apt requires pkg")
		}
		if t.Scope != "system" {
			return fmt.Errorf("method apt requires scope=system")
		}
		if t.URL != "" || t.Kind != "" || t.SHA256 != "" || t.Instructions != "" {
			return fmt.Errorf("method apt does not accept url, kind, sha256, or instructions")
		}
	case "winget":
		if t.Pkg == "" {
			return fmt.Errorf("method winget requires pkg")
		}
		if t.Scope != "user" && t.Scope != "system" && t.Scope != "user,system" {
			return fmt.Errorf("method winget requires scope user, system, or user,system")
		}
		if t.URL != "" || t.Kind != "" || t.SHA256 != "" || t.Instructions != "" {
			return fmt.Errorf("method winget does not accept url, kind, sha256, or instructions")
		}
	case "remote":
		if t.URL == "" {
			return fmt.Errorf("method remote requires url")
		}
		if !strings.HasPrefix(t.URL, "https://") {
			return fmt.Errorf("method remote requires an https:// url")
		}
		if err := validateURLTemplate(t.URL); err != nil {
			return err
		}
		if t.Kind != "script" && t.Kind != "binary" {
			return fmt.Errorf("method remote requires kind=script or kind=binary")
		}
		if t.Scope != "user" {
			return fmt.Errorf("method remote requires scope=user")
		}
		if t.Target == "" {
			return fmt.Errorf("method remote requires target")
		}
		if t.Pkg != "" || t.Instructions != "" {
			return fmt.Errorf("method remote does not accept pkg or instructions")
		}
	case "recipe":
		if t.Pkg == "" {
			return fmt.Errorf("method recipe requires pkg (recipe id)")
		}
		if strings.ContainsAny(t.Pkg, " \t") {
			return fmt.Errorf("method recipe pkg must not contain whitespace")
		}
		if t.Scope != "system" {
			return fmt.Errorf("method recipe requires scope=system")
		}
		if t.Target != "" || t.URL != "" || t.Kind != "" || t.SHA256 != "" || t.Instructions != "" {
			return fmt.Errorf("method recipe does not accept target, url, kind, sha256, or instructions")
		}
	case "manual":
		if t.Instructions == "" {
			return fmt.Errorf("method manual requires instructions")
		}
		if t.Scope != "" {
			return fmt.Errorf("method manual does not accept scope")
		}
		if t.Pkg != "" || t.URL != "" || t.Kind != "" || t.SHA256 != "" {
			return fmt.Errorf("method manual does not accept pkg, url, kind, or sha256")
		}
	default:
		return fmt.Errorf("unknown method %q", t.Method)
	}
	return nil
}

func validateURLTemplate(raw string) error {
	for _, m := range placeholderRe.FindAllStringSubmatch(raw, -1) {
		name := m[1]
		if name == "ver" {
			return fmt.Errorf("versioned url placeholder {ver} is not supported; use a static/latest URL")
		}
		if !allowedVars[name] {
			return fmt.Errorf("unknown url placeholder {%s}", name)
		}
	}
	return nil
}

// ParseAliases splits the comma-separated aliases column.
func ParseAliases(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			return nil, fmt.Errorf("malformed aliases %q", raw)
		}
		out = append(out, p)
	}
	return out, nil
}

// EffectiveGroup returns the tool's group or "other" when unspecified.
func (t Tool) EffectiveGroup() string {
	if t.Group == "" {
		return "other"
	}
	return t.Group
}

// Groups returns distinct effective group names for platform in first-seen catalog order.
func (c *Catalog) Groups(platform string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range c.Tools {
		if t.Platform != platform {
			continue
		}
		g := t.EffectiveGroup()
		if !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	return out
}

// ForPlatform returns catalog rows for the given platform.
func (c *Catalog) ForPlatform(platform string) []Tool {
	out := make([]Tool, 0, len(c.Tools))
	for _, t := range c.Tools {
		if t.Platform == platform {
			out = append(out, t)
		}
	}
	return out
}

// Match finds a tool by id, cmd, pkg, or alias on the given platform.
func (c *Catalog) Match(platform, name string) (*Tool, bool) {
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" {
		return nil, false
	}
	for i := range c.Tools {
		t := &c.Tools[i]
		if t.Platform != platform {
			continue
		}
		if strings.EqualFold(t.ID, want) || strings.EqualFold(t.Cmd, want) || (t.Pkg != "" && strings.EqualFold(t.Pkg, want)) {
			return t, true
		}
		for _, alias := range t.Aliases {
			if strings.EqualFold(alias, want) {
				return t, true
			}
		}
	}
	return nil, false
}

// AllowedScopes returns the selectable winget scopes for a tool.
func (t Tool) AllowedScopes() []string {
	if t.Method != "winget" {
		return []string{t.Scope}
	}
	if t.Scope == "user,system" {
		return []string{"user", "system"}
	}
	return []string{t.Scope}
}

// RequiresScopeChoice reports whether install must prompt for a winget scope.
func (t Tool) RequiresScopeChoice() bool {
	return t.Method == "winget" && t.Scope == "user,system"
}

// IsManual reports whether the tool has no automated install/update/remove lifecycle.
func (t Tool) IsManual() bool {
	return t.Method == "manual"
}

// NeedsSudoPreflight reports whether executing this tool typically requires cached sudo credentials.
func (t Tool) NeedsSudoPreflight() bool {
	return t.Method == "apt" || t.Method == "recipe"
}

// IsInteractiveScript reports whether the tool executes a remote vendor script requiring direct TTY stdio.
func (t Tool) IsInteractiveScript() bool {
	return t.Method == "remote" && t.Kind == "script"
}

// SourceDescription returns the explicit source configured for a tool.
func (t Tool) SourceDescription() string {
	switch t.Method {
	case "apt":
		return "apt package " + t.Pkg
	case "winget":
		return "winget package " + t.Pkg
	case "remote":
		return t.Kind + " " + t.URL
	case "recipe":
		return "recipe " + t.Pkg
	case "manual":
		return "manual instructions"
	default:
		return t.Method
	}
}
