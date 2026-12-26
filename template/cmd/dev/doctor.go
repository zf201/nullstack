package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"example.com/app/internal/platform/backup"
	"example.com/app/internal/platform/config"
	"example.com/app/internal/platform/db"
)

// Each lookAt… function looks at one thing, and returns a finding: how it is, and what
// repairs it. A new check is one more of them, and one more line in doctor.

const (
	// npmHoldsBack is the first version that knows min-release-age, see web/.npmrc.
	npmHoldsBack = "11.10.0"
	// oldestPostgres is what the app is tested with.
	oldestPostgres = 13
	// generatedPatience is enough once the generators are built.
	generatedPatience = 15 * time.Second
)

// doctor finds what keeps the project from running here. A problem has to be
// repaired by somebody. A warning is what null dev repairs by itself, or what most
// commands work without.
func doctor(ctx context.Context, t *tool, _ []string) error {
	settings := findSettings()
	database := findDatabase(ctx, settings)
	cfg, invalid := checkedSettings(settings)

	found := map[mark]int{}
	say := func(findings ...finding) {
		for _, f := range findings {
			if ctx.Err() != nil || f.what == "" {
				continue
			}
			f.write(t.out)
			found[f.mark]++
		}
	}
	say(lookAtTool(ctx, "Go", goPage, "go", "env", "GOVERSION"))
	say(lookAtNode(ctx))
	say(lookAtNpm(ctx))
	say(lookAtGit(ctx))
	say(lookAtDocker(ctx, database))
	say(lookAtSettings(settings, invalid))
	say(lookAtPort(ctx, settings, "PORT", cfg.Port, invalid))
	say(lookAtWebPort(ctx, settings, cfg.Port))
	say(lookAtDatabase(database))
	say(lookAtMigrations(database)...)
	say(lookAtBackup(ctx, cfg, database))
	say(lookAtPackages())
	say(lookAtGenerated(ctx))
	if ctx.Err() != nil {
		return ctx.Err()
	}

	summary := "no problems"
	if n := found[problem]; n > 0 {
		summary = count(n, "problem")
	}
	if n := found[warn]; n > 0 {
		summary += ", " + count(n, "warning")
	}
	fmt.Fprintf(t.out, "\n%s\n", summary)
	if found[problem] > 0 {
		return errReported
	}
	return nil
}

// lookAtTool asks a program for its version. The fix is where to get it.
func lookAtTool(ctx context.Context, what, fix string, args ...string) finding {
	if _, err := exec.LookPath(args[0]); err != nil {
		return finding{problem, what, "not installed, or not in PATH", fix}
	}
	have, err := askVersion(ctx, args...)
	if err != nil {
		return finding{problem, what, "does not work: " + err.Error(), fix}
	}
	return finding{mark: fine, what: what, text: have}
}

// lookAtNode compares with the versions in web/package.json.
func lookAtNode(ctx context.Context) finding {
	f := lookAtTool(ctx, "Node.js", nodePage, "node", "--version")
	need := nodeNeeded(os.DirFS("."))
	switch {
	case f.mark != fine || need == "" || inRange(f.text, need):
		return f
	case isNewer(f.text, need):
		return finding{warn, f.what, f.text + " should work, but the web packages are only made for " + need, nodePage}
	}
	return finding{problem, f.what, f.text + ", but web/package.json needs " + need, nodePage}
}

// lookAtNpm only warns of an old npm: it installs the same packages, but does not hold
// back those that were released a moment ago.
func lookAtNpm(ctx context.Context) finding {
	f := lookAtTool(ctx, "npm", nodePage, "npm", "--version") // comes with Node.js
	if f.mark == fine && !inRange(f.text, ">="+npmHoldsBack) {
		return finding{warn, f.what, f.text + " installs packages of any age; from " + npmHoldsBack + " on it holds back those that are too young",
			"npm install --global npm@11"}
	}
	return f
}

func lookAtGit(ctx context.Context) finding {
	f := lookAtTool(ctx, "git", "https://git-scm.com/downloads", "git", "--version")
	if f.mark == problem {
		f.mark = warn // null check --fast then tests everything
	}
	return f
}

// lookAtDocker only warns if the database answers: then it runs somewhere else.
func lookAtDocker(ctx context.Context, d databaseFacts) finding {
	f := dockerState(ctx)
	if f.mark == problem && d.problem == "" {
		f.mark = warn
		f.text += "\nThe database answers without it."
	}
	return f
}

// dockerState tells apart what people repair in different ways: Docker is missing, too
// old, or not started.
func dockerState(ctx context.Context) finding {
	const what = "Docker"
	if _, err := exec.LookPath("docker"); err != nil {
		return finding{problem, what, "not installed, or not in PATH; the database runs in it", dockerPage}
	}
	silent := func(err error) finding {
		return finding{problem, what, "installed, but does not work: " + err.Error(), startDocker(err)}
	}
	compose, err := askVersion(ctx, "docker", "compose", "version", "--short")
	if errors.Is(err, errNoAnswer) {
		return silent(err)
	}
	if err != nil {
		return finding{problem, what, "has no Compose, which starts the database", dockerPage}
	}
	if !inRange(compose, ">="+oldestCompose) {
		return finding{problem, what, "Compose " + compose + ", but null db up needs " + oldestCompose + " or newer", dockerPage}
	}
	server, err := askVersion(ctx, "docker", "version", "--format", "{{.Server.Version}}")
	if err != nil {
		return silent(err)
	}
	return finding{mark: fine, what: what, text: server + " with Compose " + compose}
}

// startDocker returns how to start it here, or how to get the right to use it.
func startDocker(err error) string {
	switch {
	case strings.Contains(err.Error(), "permission denied"):
		return "https://docs.docker.com/engine/install/linux-postinstall/"
	case os.Getenv("DOCKER_HOST") != "":
		return "unset DOCKER_HOST, or start the Docker that it names"
	case runtime.GOOS == "darwin":
		return "open -a Docker"
	}
	return "sudo systemctl start docker"
}

// checkedSettings are those that the app itself accepts.
func checkedSettings(s settingsFacts) (config.Config, error) {
	if s.err != nil {
		return config.Config{}, s.err
	}
	return config.Load(s.getenv)
}

// lookAtSettings also names what the environment sets, because a change of .env does
// nothing for those.
func lookAtSettings(s settingsFacts, invalid error) finding {
	const what = ".env"
	others := ""
	if set := exportedSettings(); len(set) > 0 {
		others = "\nThe environment wins over .env for " + strings.Join(set, ", ") + "."
	}
	switch {
	case onlyConstants(invalid):
		return finding{problem, "settings.go", invalid.Error(), repairSettings(s, invalid)}
	case invalid != nil:
		return finding{problem, what, invalid.Error() + others, repairSettings(s, invalid)}
	case s.file != what:
		return finding{warn, what, "missing; null dev makes it from " + s.file, "null db up"}
	case !isFile(what):
		return finding{mark: fine, what: what, text: "missing, but the environment has all settings"}
	}
	return finding{mark: fine, what: what, text: "valid" + others}
}

// onlyConstants reports whether the environment is fine, and settings.go is not.
func onlyConstants(invalid error) bool {
	return len(config.InvalidConstants(invalid)) > 0 && len(config.InvalidSettings(invalid)) == 0
}

// repairSettings blames the environment for what it sets, and the files for the
// rest.
func repairSettings(s settingsFacts, invalid error) string {
	var fixes []string
	add := func(fix string) {
		if !slices.Contains(fixes, fix) {
			fixes = append(fixes, fix)
		}
	}
	inFile := "set what is missing in the environment"
	if s.file == ".env" && isFile(s.file) {
		inFile = "correct .env; .env.example explains each setting"
	} else if isFile(s.file) {
		inFile = "correct " + s.file
	}
	names, constants := config.InvalidSettings(invalid), config.InvalidConstants(invalid)
	if len(names)+len(constants) == 0 {
		add(inFile) // it cannot be read
	}
	for _, name := range names {
		if _, exported := os.LookupEnv(name); exported {
			add(s.change(name))
		} else {
			add(inFile)
		}
	}
	if len(constants) > 0 {
		add("correct internal/settings/settings.go")
	}
	return strings.Join(fixes, ", and ")
}

// exportedSettings are often left over from another project, and the reason why a change
// of .env has no effect.
func exportedSettings() []string {
	names, _ := settingNames() // without the example there is nothing to compare
	return slices.DeleteFunc(names, func(name string) bool {
		_, set := os.LookupEnv(name)
		return !set
	})
}

// notRight is what is said of everything that depends on the settings.
const notRight = "not checked, because the settings are not right"

// lookAtWebPort also looks at what else has to fit the port: PORT, which must be another
// one, and BASE_URL.
func lookAtWebPort(ctx context.Context, s settingsFacts, api int) finding {
	const what = "WEB_PORT"
	if s.err != nil {
		return finding{mark: unchecked, what: what, text: notRight}
	}
	port, err := webPort(s.getenv)
	if err != nil {
		return finding{problem, what, err.Error(), s.change(what)}
	}
	if port == api {
		one := what
		if _, exported := os.LookupEnv("PORT"); exported {
			one = "PORT"
		}
		return finding{problem, what, fmt.Sprintf("%d is also PORT", port), s.change(one)}
	}
	if err := sameWebPort(s.getenv, port); err != nil {
		return finding{problem, what, err.Error(), s.change("BASE_URL")}
	}
	return lookAtPort(ctx, s, what, port, nil)
}

// lookAtPort only warns if a program of this project has the port, which most likely is
// null dev, or if it cannot see whose program has it. Another program is a problem.
func lookAtPort(ctx context.Context, s settingsFacts, setting string, port int, invalid error) finding {
	if invalid != nil {
		return finding{mark: unchecked, what: setting, text: notRight}
	}
	number := strconv.Itoa(port)
	switch err := tryPort(port); {
	case err == nil:
		return finding{mark: fine, what: setting, text: number + " is free"}
	case !errors.Is(err, syscall.EADDRINUSE):
		return finding{problem, setting, err.Error(), s.change(setting)}
	}
	fix := "stop that program, or " + s.change(setting)
	user := findPortUser(ctx, number)
	switch {
	case user.ours:
		return finding{warn, setting, number + " is used by this project: " + user.name + "; null dev cannot start a second time", user.stop()}
	case user.name == "":
		return finding{warn, setting, number + " is taken, and it cannot be seen by whom; null dev of this project would be right", fix}
	}
	return finding{problem, setting, number + " is taken by another program: " + user.name, fix}
}

// portUser is the program that listens on a port.
type portUser struct {
	name    string // with its process; empty if not known
	ours    bool   // it runs in the project's folder
	process string // the one to stop, for one of ours
	dev     bool   // that is null dev
}

func (u portUser) stop() string {
	if u.dev {
		return "kill " + u.process + ", or Ctrl+C where null dev runs"
	}
	return "kill " + u.process
}

// findPortUser asks lsof, which may not be installed, or not be allowed to tell.
func findPortUser(ctx context.Context, port string) (user portUser) {
	out, err := ask(ctx, "lsof", "-nP", "-iTCP:"+port, "-sTCP:LISTEN", "-FpcR")
	if err != nil {
		return user
	}
	pid, parent := lsofField(out, 'p'), lsofField(out, 'R')
	user.name = lsofField(out, 'c') + ", process " + pid
	if _, user.ours = ownProcess(ctx, pid); !user.ours {
		return user
	}
	user.process = pid
	// null dev, or go run ./cmd/dev, would start it again.
	if name, ours := ownProcess(ctx, parent); ours && (name == "dev" || strings.HasPrefix(name, "dev-")) {
		user.process, user.dev = parent, true
	}
	return user
}

// ownProcess reports whether a process runs in the project's folder.
func ownProcess(ctx context.Context, pid string) (name string, ours bool) {
	out, err := ask(ctx, "lsof", "-a", "-p", pid, "-d", "cwd", "-Fcn")
	if err != nil {
		return "", false
	}
	theirs, err := findRoot(lsofField(out, 'n'))
	return lsofField(out, 'c'), err == nil && sameFolder(theirs, ".")
}

// lsofField returns the first line with this letter, without it.
func lsofField(out string, letter byte) string {
	for line := range strings.Lines(out) {
		if line[0] == letter {
			return strings.TrimSpace(line[1:])
		}
	}
	return ""
}

// sameFolder compares the folders and not their paths, which differ if one leads through
// a link.
func sameFolder(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
}

// lookAtDatabase only warns of what null dev or a moment of waiting repairs.
func lookAtDatabase(d databaseFacts) finding {
	const what = "database"
	switch {
	case d.settings:
		return finding{mark: unchecked, what: what, text: notRight}
	case d.stopped:
		return finding{warn, what, d.problem + "; null dev starts it", d.fix}
	case d.passing:
		return finding{warn, what, d.problem, d.fix}
	case d.problem != "":
		return finding{problem, what, d.problem, d.fix}
	case db.Major(d.version) > 0 && db.Major(d.version) < oldestPostgres:
		return finding{problem, what, d.name + ", Postgres " + d.version, fmt.Sprintf("use Postgres %d or newer", oldestPostgres)}
	}
	return finding{mark: fine, what: what, text: d.name + ", Postgres " + d.version}
}

// lookAtMigrations finds a problem only if none can be applied.
func lookAtMigrations(d databaseFacts) []finding {
	const what = "migrations"
	switch {
	case d.problem != "":
		return []finding{{mark: unchecked, what: what, text: "not checked, because the database cannot be asked"}}
	case slices.ContainsFunc(d.changed, func(f finding) bool { return f.mark == problem }):
		return d.changed // none can be applied
	case len(d.pending) > 0:
		pending := finding{warn, what, fmt.Sprintf("%d pending: %s; null dev applies them", len(d.pending), some(d.pending)), "null db migrate"}
		return append(d.changed, pending)
	case len(d.changed) > 0:
		return d.changed
	}
	return []finding{{mark: fine, what: what, text: "all applied"}}
}

// lookAtBackup finds nothing to say where nobody uses backups, as in most projects on
// most computers.
func lookAtBackup(ctx context.Context, cfg config.Config, d databaseFacts) finding {
	const what = "backups"
	if err := checkBackupFile(); err != nil {
		return finding{problem, what, err.Error(), ""}
	}
	switch {
	case cfg.Backup == nil:
		return finding{}
	case d.problem != "":
		return finding{mark: unchecked, what: what, text: "not checked, because the database cannot be asked"}
	}
	_, version, err := backup.FindPGDump(ctx, cfg.Backup.PGDump, d.version)
	if err != nil {
		return finding{mark: problem, what: what, text: err.Error()}
	}
	return finding{mark: fine, what: what, text: "with pg_dump " + version}
}

func lookAtPackages() finding {
	const what, fix = "web packages", "npm ci --prefix web"
	if nodeModules() != nil {
		return finding{problem, what, "not installed", fix}
	}
	differ, err := packagesThatDiffer()
	switch {
	case err != nil:
		return finding{problem, what, "cannot be compared with web/package-lock.json: " + err.Error(), fix}
	case len(differ) > 0:
		return finding{problem, what, "not as in web/package-lock.json: " + some(differ), fix}
	}
	return finding{mark: fine, what: what, text: "as in web/package-lock.json"}
}

// packagesThatDiffer compares the lockfile with the one that npm keeps of what it
// has installed.
func packagesThatDiffer() (differ []string, err error) {
	type locked struct {
		Version, Integrity    string
		Optional, DevOptional bool
	}
	packages := func(file string) (map[string]locked, error) {
		content, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var lock struct{ Packages map[string]locked }
		if err := json.Unmarshal(content, &lock); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		delete(lock.Packages, "") // the project itself
		return lock.Packages, nil
	}
	want, err := packages("web/package-lock.json")
	if err != nil {
		return nil, err
	}
	have, err := packages("web/node_modules/.package-lock.json")
	if err != nil {
		return nil, err
	}
	name := func(path string) string { return strings.TrimPrefix(path, nodeModulesDir) }
	for path, w := range want {
		h, installed := have[path]
		// Those for another system are not installed.
		if !installed && (w.Optional || w.DevOptional) {
			continue
		}
		if h.Version != w.Version || h.Integrity != w.Integrity {
			differ = append(differ, name(path))
		}
	}
	for path := range have {
		if _, wanted := want[path]; !wanted {
			differ = append(differ, name(path))
		}
	}
	slices.Sort(differ)
	return differ, nil
}

// lookAtGenerated gives up when the generators are not built yet, because that
// takes minutes and a network.
func lookAtGenerated(ctx context.Context) finding {
	const what, fix = "generated files", "null gen"
	if nodeModules() != nil {
		return finding{mark: unchecked, what: what, text: "not checked, because the web packages are not installed"}
	}
	limited, cancel := context.WithTimeout(ctx, generatedPatience)
	defer cancel()
	switch _, err := offline(limited, "list", "-deps", "./cmd/app"); {
	case errors.Is(err, errNotDownloaded):
		return finding{unchecked, what, "not checked, because " + err.Error(), "go mod download"}
	case err != nil:
		return finding{mark: unchecked, what: what, text: "not checked, because Go cannot load the app: " + firstLine(err)}
	}
	if _, err := offline(limited, "tool", "-modfile=tools/go.mod", "sqlc", "version"); err != nil {
		return finding{unchecked, what, "not checked, because the generators are not built yet, which takes minutes", fix}
	}
	stale, err := compareGenerated(limited)
	switch {
	case limited.Err() != nil:
		return finding{unchecked, what, "not checked, because it takes too long now", "null check"}
	case err != nil:
		return finding{mark: warn, what: what, text: "cannot be compared: " + firstLine(err)}
	case len(stale) > 0:
		return finding{problem, what, strings.Join(stale, "\n"), fix}
	}
	return finding{mark: fine, what: what, text: "up to date"}
}
