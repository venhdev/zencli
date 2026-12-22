package manifest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestAdditiveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", ".installed.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := `{
  "version": "1.0.0",
  "installed_at": "2020-01-02T03:04:05Z",
  "custom_top": {"keep": true},
  "tools": {
    "old": {"origin": "script", "installed_version": "1.0.0", "installed_at": "2020-01-02T03:04:05Z", "custom_tool": "keep"}
  }
}`
	if err := os.WriteFile(path, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	store := New(path)
	data, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC)
	Upsert(data, "old", ToolFields{Method: "remote", Package: "old", Scope: "user", Version: "1.0.0", BinaryPath: "/home/me/.local/bin/old"}, now)
	if err := store.Save(data); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > 3 && raw[0] == 0xef && raw[1] == 0xbb && raw[2] == 0xbf {
		t.Fatal("manifest contains UTF-8 BOM")
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out["version"] != "1.1.0" {
		t.Fatalf("version = %v", out["version"])
	}
	if out["installed_at"] != "2020-01-02T03:04:05Z" {
		t.Fatalf("top-level installed_at lost: %v", out["installed_at"])
	}
	if _, ok := out["custom_top"]; !ok {
		t.Fatal("unknown top-level key lost")
	}
	old := out["tools"].(map[string]any)["old"].(map[string]any)
	if old["custom_tool"] != "keep" || old["installed_at"] != "2020-01-02T03:04:05Z" {
		t.Fatalf("additive fields not preserved: %#v", old)
	}
	if old["updated_at"] == "" {
		t.Fatalf("updated_at missing: %#v", old)
	}
}

func TestTimestampsAndRemove(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".installed.json")
	store := New(path)
	data, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	t1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rec := Upsert(data, "foo", ToolFields{Method: "remote", Package: "", Scope: "user", Version: "1.0.0", BinaryPath: "~/.local/bin/foo"}, t1)
	if rec["installed_at"] != "2026-01-01T00:00:00Z" || rec["updated_at"] != "2026-01-01T00:00:00Z" {
		t.Fatalf("first install timestamps wrong: %#v", rec)
	}
	t2 := t1.Add(time.Hour)
	rec = Upsert(data, "foo", ToolFields{Method: "remote", Package: "", Scope: "user", Version: "1.0.0", BinaryPath: "~/.local/bin/foo"}, t2)
	if rec["installed_at"] != "2026-01-01T00:00:00Z" || rec["updated_at"] != "2026-01-01T00:00:00Z" {
		t.Fatalf("same-version update changed timestamps: %#v", rec)
	}
	t3 := t2.Add(time.Hour)
	rec = Upsert(data, "foo", ToolFields{Method: "remote", Package: "", Scope: "user", Version: "1.1.0", BinaryPath: "~/.local/bin/foo"}, t3)
	if rec["installed_at"] != "2026-01-01T00:00:00Z" || rec["updated_at"] != "2026-01-01T02:00:00Z" {
		t.Fatalf("version change timestamps wrong: %#v", rec)
	}
	Upsert(data, "bar", ToolFields{Method: "apt", Package: "jq", Scope: "system", Version: "1.7", BinaryPath: "/usr/bin/jq"}, t3)
	if err := store.Save(data); err != nil {
		t.Fatal(err)
	}
	Remove(data, "foo")
	if err := store.Save(data); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := Tools(loaded)["foo"]; ok {
		t.Fatal("removed tool still present")
	}
	if _, ok := Tools(loaded)["bar"]; !ok {
		t.Fatal("other tool removed")
	}
}

func TestLoadInvalidJSONFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".installed.json")
	if err := os.WriteFile(path, []byte(`{"tools": {}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := New(path).Load(); err == nil {
		t.Fatal("expected invalid JSON to return an error")
	}
	if err := os.WriteFile(path, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := New(path).Load(); err == nil {
		t.Fatal("expected empty manifest to return an error")
	}
}

func TestConcurrentSavesLeaveValidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".installed.json")
	store := New(path)
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			data, err := store.Load()
			if err != nil {
				t.Errorf("load: %v", err)
				return
			}
			Upsert(data, "tool", ToolFields{Method: "manual", Version: "1", Scope: "", BinaryPath: "-"}, time.Now())
			if err := store.Save(data); err != nil {
				t.Errorf("save: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if _, err := store.Load(); err != nil {
		t.Fatalf("final manifest invalid: %v", err)
	}
	if _, err := os.Stat(path + ".lock"); !os.IsNotExist(err) {
		t.Fatalf("lock directory left behind: %v", err)
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".installed-*.tmp"))
	if len(matches) != 0 {
		t.Fatalf("temp files left behind: %v", matches)
	}
}

func TestDefaultPathHonorsEnv(t *testing.T) {
	t.Setenv("ZEN_MANIFEST", "/tmp/explicit.json")
	if got := DefaultPath(); got != "/tmp/explicit.json" {
		t.Fatalf("DefaultPath = %q", got)
	}
}
