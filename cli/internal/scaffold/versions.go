// The template has the same file as cmd/dev/versions.go, for null doctor. It cannot
// import this one, so change both; a test compares them.

package scaffold

import (
	"encoding/json"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Where to get what is missing.
const (
	goPage     = "https://go.dev/dl"
	nodePage   = "https://nodejs.org/en/download"
	dockerPage = "https://docs.docker.com/get-docker/"
)

// oldestCompose is the first version with "up --wait", which null db up uses.
const oldestCompose = "2.1.1"

func goNeeded(project fs.FS) string {
	mod, _ := fs.ReadFile(project, "go.mod")
	found := regexp.MustCompile(`(?m)^go (\S+)`).FindSubmatch(mod)
	if found == nil {
		return ""
	}
	return string(found[1])
}

func nodeNeeded(project fs.FS) string {
	content, _ := fs.ReadFile(project, "web/package.json")
	var manifest struct{ Engines struct{ Node string } }
	_ = json.Unmarshal(content, &manifest) // without a version there is nothing to compare
	return manifest.Engines.Node
}

var (
	nodeVersion = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)`)
	nodeRange   = regexp.MustCompile(`^(\^|>=)(\d+)\.(\d+)\.(\d+)$`)
)

// inRange knows the forms ^1.2.3 and >=1.2.3 of npm, with || between them. What
// it does not know fits.
func inRange(version, expression string) bool {
	have := numbers(nodeVersion.FindStringSubmatch(version), 1)
	if have == nil {
		return true
	}
	for part := range strings.SplitSeq(expression, "||") {
		found := nodeRange.FindStringSubmatch(strings.TrimSpace(part))
		least := numbers(found, 2)
		if least == nil {
			return true
		}
		if slices.Compare(have, least) >= 0 && (found[1] == ">=" || have[0] == least[0]) {
			return true
		}
	}
	return false
}

func numbers(found []string, from int) (n []int) {
	if found == nil {
		return nil
	}
	for _, s := range found[from:] {
		i, _ := strconv.Atoi(s)
		n = append(n, i)
	}
	return n
}
