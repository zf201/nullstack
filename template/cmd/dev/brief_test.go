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

func TestPassedPackagesAreNotMissed(t *testing.T) {
	const failed = "--- FAIL: TestA (0.00s)\n    a_test.go:3: no\nFAIL\tshop/a\t0.1s\n"
	if short, whole := briefIn(t, "ok  \tshop/b\t0.1s\n"+failed+"?   \tshop/c\t[no test files]\n"); short != failed || whole != "" {
		t.Errorf("short = %q, with a file: %t; want only the failure", short, whole != "")
	}
}

func TestWholeOutputHasOneFileForEachStep(t *testing.T) {
	t.Chdir(t.TempDir())
	last := func(name, line string) string {
		short := brief(name, strings.Repeat(line+"\n", 100))
		return short[strings.LastIndex(short, " ")+1:]
	}
	first, second, other := last("go test", "one"), last("go test", "two"), last("go lint", "three")
	if first != second || first == other || !strings.Contains(read(t, "/", strings.TrimSpace(second)), "two") {
		t.Errorf("files = %q, %q, %q; want the same for the same step, with the last output", first, second, other)
	}
	t.Chdir(t.TempDir())
	if elsewhere := last("go test", "one"); elsewhere == first {
		t.Errorf("another project uses the same file %s", elsewhere)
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
	source, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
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
		if n := strings.Count(short, "server.ts:10:27"); n > 2 {
			t.Errorf("shows the same place %d times, want it once, and at the end: %s", n, short)
		}
	})
	t.Run("two differences", func(t *testing.T) {
		short, _ := briefIn(t, read(t, source, "testdata/vitest-equal.txt"))
		for _, want := range []string{
			"> lists the first page\n", `-       "email": "bob0@example.com"`, `+       "name": "ana 0"`, "page.test.ts:4:26\n",
			"> lists the second page\n", `-       "email": "none"`, `+       "email": "ana2@example.com"`, "page.test.ts:8:15\n", "2 failed",
		} {
			if !strings.Contains(short, want) {
				t.Errorf("lacks %q: %s", want, short)
			}
		}
	})
	t.Run("five differences", func(t *testing.T) {
		var text strings.Builder
		for i := range 5 {
			fmt.Fprintf(&text, " FAIL  src/lib/page.test.ts > page %d\nAssertionError: expected { …(2) } to deeply equal { …(2) }\n\n- Expected\n+ Received\n\n", i)
			fmt.Fprintf(&text, "  {\n    \"items\": [\n      {\n-       \"id\": 1,\n+       \"id\": 7%d,\n", i)
			text.WriteString(strings.Repeat("        \"tag\": \"a\",\n", 20) + "  }\n\n")
			fmt.Fprintf(&text, " ❯ src/lib/page.test.ts:%d:26\n      1| x\n\n", i+10)
		}
		short, _ := briefIn(t, text.String())
		for i := range 2 {
			if want := fmt.Sprintf(`+       "id": 7%d`, i); !strings.Contains(short, want) {
				t.Errorf("lacks %q: %s", want, short)
			}
		}
	})
	t.Run("a long difference in Go", func(t *testing.T) {
		text := "--- FAIL: TestA (0.00s)\n    a_test.go:3: differs:\n"
		for i := range 40 {
			text += fmt.Sprintf("        want %d\n", i)
		}
		short, _ := briefIn(t, text+strings.Repeat("        got\n", 60)+"FAIL\n")
		if !strings.Contains(short, "want 39\n") {
			t.Errorf("short = %s, want free lines to be used", short)
		}
	})
	t.Run("a test that logs much", func(t *testing.T) {
		text := "--- FAIL: TestA (0.00s)\n"
		for i := range 100 {
			text += fmt.Sprintf("    a_test.go:%d: x\n", i)
		}
		short, _ := briefIn(t, text+"--- FAIL: TestB (0.00s)\n    b_test.go:7: the cause\n"+strings.Repeat("log\n", 50)+"FAIL\n")
		if !strings.Contains(short, "b_test.go:7: the cause") {
			t.Errorf("short = %s, want the second test too", short)
		}
	})
	t.Run("a data race", func(t *testing.T) {
		frames := "  testing.tRunner()\n      /usr/local/go/src/testing/testing.go:2193 +0x164\n"
		race := "==================\nWARNING: DATA RACE\nRead at 0x00c0000122c8 by goroutine 8:\n  shop/a.Count()\n      /work/shop/a/a.go:9 +0x30\n" + frames
		short, _ := briefIn(t, strings.Repeat("log\n", 70)+"the disk is full\n"+race+strings.Repeat("log\n", 70)+"--- FAIL: TestA (0.00s)\n")
		for _, want := range []string{"the disk is full", "WARNING: DATA RACE", "Read at", "      a/a.go:9 +0x30", "--- FAIL: TestA"} {
			if !strings.Contains(short, want) {
				t.Errorf("lacks %q: %s", want, short)
			}
		}
		if strings.Contains(short, "testing.go") {
			t.Errorf("shows the code of others: %s", short)
		}
	})
	t.Run("an error among other lines", func(t *testing.T) {
		for _, line := range []string{"error during build:", "Caused by: Error: no", "ERROR in x", "fatal: no", "npm error code 1", "Error [ERR_X]: no"} {
			if short, _ := briefIn(t, strings.Repeat("what\n", 100)+line+"\n"+strings.Repeat("what\n", 100)); !strings.Contains(short, line) {
				t.Errorf("lacks %q: %s", line, short)
			}
		}
	})
	t.Run("many findings", func(t *testing.T) {
		var text strings.Builder
		for i := range 500 {
			fmt.Fprintf(&text, "internal/a.go:%d:2: undefined: x\n", i+1)
		}
		short, _ := briefIn(t, text.String())
		if !strings.HasPrefix(short, "internal/a.go:1:2:") || !strings.Contains(short, "a.go:40:2") {
			t.Errorf("short = %s, want the first ones", short)
		}
	})
	t.Run("nothing that is known", func(t *testing.T) {
		short, _ := briefIn(t, "first\n"+strings.Repeat("what\n", 100)+"no space left on device\n"+strings.Repeat("bye\n", 9))
		if !strings.HasPrefix(short, "first\nwhat\n") || !strings.Contains(short, "no space left on device") || strings.Count(short, "\n") < 50 {
			t.Errorf("short = %s, want the start and the end", short)
		}
	})
	t.Run("a line without end", func(t *testing.T) {
		if short, whole := briefIn(t, strings.Repeat("x", 100_000)); len(short) > 1000 || len(whole) < 100_000 {
			t.Errorf("%d characters, want few, and all in the file", len(short))
		}
	})
}
