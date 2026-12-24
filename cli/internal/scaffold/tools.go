package scaffold

import (
	"context"
	"encoding/json"
	"fmt"
	"go/version"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// missingTools says which of the programs that the project needs are not on this
// computer, or too old. When in doubt it says nothing.
func missingTools(ctx context.Context, project fs.FS) (notes []string) {
	const goPage, nodePage, dockerPage = "https://go.dev/dl", "https://nodejs.org/en/download", "https://docs.docker.com/get-docker/"

	if need := goNeeded(project); need != "" {
		out, err := toolOutput(ctx, "go", "env", "GOVERSION", "GOTOOLCHAIN")
		have, toolchain, _ := strings.Cut(out, "\n")
		switch {
		case err != nil:
			notes = append(notes, fmt.Sprintf("Go %s is missing: %s", need, goPage))
		case version.IsValid(have) && version.Compare(have, "go"+need) < 0 && !updatesItself(have, toolchain):
			notes = append(notes, fmt.Sprintf("Go %s or newer is needed, and here is %s: %s", need, strings.TrimPrefix(have, "go"), goPage))
		}
	}

	if need := nodeNeeded(project); need != "" {
		have, err := toolOutput(ctx, "node", "--version")
		switch {
		case err != nil:
			notes = append(notes, fmt.Sprintf("Node.js is missing, version %s: %s", need, nodePage))
		case !inRange(have, need):
			notes = append(notes, fmt.Sprintf("Node.js must be %s, and here is %s: %s", need, strings.TrimPrefix(have, "v"), nodePage))
		}
	}

	if _, err := exec.LookPath("docker"); err != nil {
		notes = append(notes, "Docker is missing, in which the database runs: "+dockerPage)
	} else if have, err := toolOutput(ctx, "docker", "compose", "version", "--short"); err != nil {
		notes = append(notes, "Docker has no Compose, which starts the database: "+dockerPage)
	} else if !inRange(have, ">="+oldestCompose) {
		notes = append(notes, fmt.Sprintf("Docker Compose %s or newer is needed, and here is %s: %s", oldestCompose, strings.TrimPrefix(have, "v"), dockerPage))
	}
	return notes
}

// oldestCompose is the first version with "up --wait", which null db up uses.
const oldestCompose = "2.1.1"

// updatesItself reports whether this Go downloads the version that go.mod asks for.
func updatesItself(have, toolchain string) bool {
	return version.Compare(have, "go1.21") >= 0 && (toolchain == "auto" || strings.HasSuffix(toolchain, "+auto"))
}

func toolOutput(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = os.TempDir() // not in a project, which can choose another version of Go
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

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
