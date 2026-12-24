package config

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeDotEnv(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadDotEnv(t *testing.T) {
	path := writeDotEnv(t, "# comment\n\nPORT=9000\n NAME = \"a b\" \nURL='x?y=1#z'\nEMPTY=\n")
	got, err := ReadDotEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"PORT": "9000", "NAME": "a b", "URL": "x?y=1#z", "EMPTY": ""}
	if !maps.Equal(got, want) {
		t.Errorf("ReadDotEnv = %q, want %q", got, want)
	}
}

func TestReadDotEnvMissingFile(t *testing.T) {
	got, err := ReadDotEnv(filepath.Join(t.TempDir(), ".env"))
	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("ReadDotEnv = %v, %v, want an empty map", got, err)
	}
}

func TestReadDotEnvBadLineHidesContent(t *testing.T) {
	_, err := ReadDotEnv(writeDotEnv(t, "PORT=1\nsecret-without-equals\n"))
	wantError(t, err, "line 2")
	if err != nil && strings.Contains(err.Error(), "secret") {
		t.Errorf("error shows file content: %v", err)
	}
}
