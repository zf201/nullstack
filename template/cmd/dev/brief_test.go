package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

// briefIn shortens text as in the project's folder /work/shop, and returns the
// whole text from the file that the last line names.
func briefIn(t *testing.T, text string) (short, whole string) {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("TMPDIR", t.TempDir())
	short = brief("web tests", strings.ReplaceAll(text, "/work/shop", root))
	if strings.Contains(short, root) {
		t.Errorf("shows the project's folder: %s", short)
	}
	if file := regexp.MustCompile(`(?m)^shortened; all \d+ lines: (\S+)$`).FindStringSubmatch(short); file != nil {
		content, err := os.ReadFile(file[1])
		if err != nil {
			t.Fatal(err)
		}
		whole = strings.ReplaceAll(string(content), root, "/work/shop")
	}
	if lines := strings.Count(short, "\n"); lines > 61 {
		t.Errorf("%d lines, want at most 61: %s", lines, short)
	}
	return short, whole
}

func TestShortOutputStaysWhole(t *testing.T) {
	for _, text := range []string{
		"",
		"src/a.tsx(25,21): error TS18048: 'list' is possibly 'undefined'.\n",
		"no place at all\n\nand a second line\n",
	} {
		if short, whole := briefIn(t, text); short != text || whole != "" {
			t.Errorf("%q became %q, with a file: %t", text, short, whole != "")
		}
	}
}

// Every line is from a real run.
func TestPanicShowsOnlyTheProjectsCode(t *testing.T) {
	const text = `ok  	shop/internal/platform	0.068s
--- FAIL: TestHandlerRoutes (0.18s)
panic: http: nil handler [recovered, repanicked]

goroutine 6 [running]:
testing.tRunner.func1()
	/home/ana/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/src/testing/testing.go:2128 +0x2c8
net/http.(*ServeMux).register(...)
	/usr/local/go/src/net/http/server.go:2981
shop/cmd/app.newApp({{0x1013ca001, 0x4}, ...}, ...)
	/work/shop/cmd/app/app.go:49 +0x17c
created by testing.(*T).Run in goroutine 1
	/usr/local/go/src/testing/testing.go:2260 +0x3b8
FAIL	shop/cmd/app	0.465s
?   	shop/internal/modules/customers/internal/db	[no test files]
FAIL
`
	const want = `--- FAIL: TestHandlerRoutes (0.18s)
panic: http: nil handler [recovered, repanicked]

goroutine 6 [running]:
shop/cmd/app.newApp({{0x1013ca001, 0x4}, ...}, ...)
	cmd/app/app.go:49 +0x17c
FAIL	shop/cmd/app	0.465s
FAIL
shortened; all 16 lines: `
	if short, whole := briefIn(t, text); !strings.HasPrefix(short, want) || whole != text {
		t.Errorf("short = %s\nwhole = %s", short, whole)
	}
}

func TestLongOutputShowsTheFirstFailures(t *testing.T) {
	page := strings.Repeat("  \x1b[36m<div>\x1b[39m\n", 100)
	failure := func(test string, line int) string {
		return fmt.Sprintf(` FAIL  src/App.test.tsx > %s
TestingLibraryElementError: Unable to find a button

%s
 ❯ src/App.test.tsx:%d:16
     57|   await screen.findByRole("button");
       |                ^
 ❯ diff node_modules/preact/src/diff/index.js:432:28

`, test, page, line)
	}
	t.Run("a page for each", func(t *testing.T) {
		short, whole := briefIn(t, failure("adds", 57)+failure("removes", 80))
		for _, want := range []string{"> adds\n", "Unable to find a button\n", "src/App.test.tsx:57:16\n", "findByRole", "> removes\n", "src/App.test.tsx:80:16\n"} {
			if !strings.Contains(short, want) {
				t.Errorf("lacks %q: %s", want, short)
			}
		}
		if strings.Contains(short, "node_modules") || strings.Contains(short, "\x1b") {
			t.Errorf("shows the code of others, or colours: %q", short)
		}
		if strings.Count(whole, "<div>") != 200 || !strings.Contains(whole, "node_modules") {
			t.Errorf("the file has not all of it: %s", whole)
		}
	})
	t.Run("one mistake", func(t *testing.T) {
		short, _ := briefIn(t, strings.Repeat("TypeError: no\n ❯ src/test/server.ts:10:27\n     10|     requests.push();\n\nThis can mean:\n- one\n- two\n", 46))
		if n := strings.Count(short, "server.ts:10:27"); n != 1 {
			t.Errorf("shows the same place %d times, want once: %s", n, short)
		}
	})
	t.Run("many findings", func(t *testing.T) {
		var text strings.Builder
		for i := range 500 {
			fmt.Fprintf(&text, "internal/a.go:%d:2: undefined: x\n", i+1)
		}
		short, _ := briefIn(t, text.String())
		if !strings.HasPrefix(short, "internal/a.go:1:2:") || !strings.Contains(short, "a.go:60:2") {
			t.Errorf("short = %s, want the first 60", short)
		}
	})
	t.Run("nothing that is known", func(t *testing.T) {
		if short, _ := briefIn(t, strings.Repeat("what\n", 100)); strings.Count(short, "what") != 60 {
			t.Errorf("short = %s, want the first 60 lines", short)
		}
	})
	t.Run("a line without end", func(t *testing.T) {
		if short, whole := briefIn(t, strings.Repeat("x", 100_000)); len(short) > 1000 || len(whole) < 100_000 {
			t.Errorf("%d characters, want few, and all in the file", len(short))
		}
	})
}
