package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestInRange(t *testing.T) {
	const node = "^22.22.2 || ^24.15.0 || >=26.0.0"
	for version, want := range map[string]bool{
		"v22.22.2": true, "v22.30.0": true, "v22.22.1": false, "v23.9.0": false, "v24.15.0": true, "24.14.9": false,
		"v25.4.0": false, "v26.0.0": true, "v30.1.2": true, "v9.0.0": false, "v26.0.0-nightly1": true,
		"strange": true, // nothing to complain about
	} {
		if got := inRange(version, node); got != want {
			t.Errorf("inRange(%s) = %t, want %t", version, got, want)
		}
	}
	for version, want := range map[string]bool{"v22.12.0": false, "v23.3.0": false, "v24.4.1": false, "v25.4.0": true, "devel": false} {
		if got := isNewer(version, node); got != want {
			t.Errorf("isNewer(%s) = %t, want %t", version, got, want)
		}
	}
	if isNewer("v3.0.0", ">=2.1.1") {
		t.Error("a range without a line has no newest one")
	}
	if !inRange("v1.0.0", "~2.0") {
		t.Error("a range of an unknown form must not lead to a complaint")
	}
}

// Projects cannot import this module, but null doctor judges versions as null new
// does.
func TestProjectsJudgeVersionsTheSame(t *testing.T) {
	code := func(file, declaration string) string {
		_, code, found := strings.Cut(read(t, file), declaration)
		if !found {
			t.Fatalf("%s has no %q", file, declaration)
		}
		return code
	}
	if code("versions.go", "\npackage scaffold\n") != code(templateFolder+"/cmd/dev/versions.go", "package main\n") {
		t.Error("versions.go and template/cmd/dev/versions.go differ: copy the change to the other one")
	}
}

// fakeTools makes programs that only print something, and nothing else is there.
func fakeTools(t *testing.T, tools map[string]string) {
	t.Helper()
	bin := t.TempDir()
	for name, script := range tools {
		file := filepath.Join(bin, name)
		write(t, file, "#!/bin/sh\n"+script+"\n")
		if err := os.Chmod(file, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
}

func TestMissingTools(t *testing.T) {
	project := fstest.MapFS{
		"go.mod":           {Data: []byte("module shop\n\ngo 1.27.5\n")},
		"web/package.json": {Data: []byte(`{"engines": {"node": "^24.15.0"}}`)},
	}
	good := map[string]string{"go": "echo go1.27.5; echo local", "node": "echo v24.16.0", "docker": "echo 2.1.1"}
	for name, c := range map[string]struct {
		change map[string]string
		want   []string // the parts of the only note; none if all is well
	}{
		"all there":                  {nil, nil},
		"no Go":                      {map[string]string{"go": ""}, []string{"Go 1.27.5", "https://go.dev/dl"}},
		"old Go":                     {map[string]string{"go": "echo go1.27.4; echo local"}, []string{"Go 1.27.5", "1.27.4", "https://go.dev/dl"}},
		"old Go that updates":        {map[string]string{"go": "echo go1.26.2; echo auto"}, nil},
		"old Go pinned but updating": {map[string]string{"go": "echo go1.26.2; echo go1.26.2+auto"}, nil},
		"old Go only from PATH":      {map[string]string{"go": "echo go1.26.2; echo path"}, []string{"Go 1.27.5", "1.26.2"}},
		"old Go pinned":              {map[string]string{"go": "echo go1.26.2; echo go1.26.2"}, []string{"Go 1.27.5", "1.26.2"}},
		"Go that cannot update":      {map[string]string{"go": "echo go1.20.14; echo"}, []string{"Go 1.27.5", "1.20.14"}},
		"new Go pinned":              {map[string]string{"go": "echo go1.28.0; echo go1.28.0"}, nil},
		"old Compose":                {map[string]string{"docker": "echo v2.1.0"}, []string{"Docker Compose 2.1.1", "2.1.0", "https://docs.docker.com"}},
		"Compose 1":                  {map[string]string{"docker": "echo 1.29.2"}, []string{"Docker Compose 2.1.1", "1.29.2"}},
		"Compose of the desktop":     {map[string]string{"docker": "echo 2.20.2-desktop.1"}, nil},
		"unknown Compose":            {map[string]string{"docker": "echo dev"}, nil},
		"unknown Go":                 {map[string]string{"go": "echo devel; echo local"}, nil},
		"no Node":                    {map[string]string{"node": ""}, []string{"Node.js", "https://nodejs.org"}},
		"old Node":                   {map[string]string{"node": "echo v23.0.0"}, []string{"Node.js", "23.0.0", "https://nodejs.org"}},
		"Node between two lines":     {map[string]string{"node": "echo v25.4.0"}, nil},
		"no Docker":                  {map[string]string{"docker": ""}, []string{"Docker", "https://docs.docker.com"}},
		"no compose":                 {map[string]string{"docker": "exit 1"}, []string{"Docker", "Compose", "https://docs.docker.com"}},
	} {
		tools := map[string]string{}
		for tool, script := range good {
			if changed, ok := c.change[tool]; ok {
				script = changed
			}
			if script != "" {
				tools[tool] = script
			}
		}
		fakeTools(t, tools)
		notes := missingTools(t.Context(), project)
		if c.want == nil && len(notes) > 0 || c.want != nil && (len(notes) != 1 || !hasNote(notes, c.want...)) {
			t.Errorf("%s: notes = %q, want one with %q", name, notes, c.want)
		}
	}
}
