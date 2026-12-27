package setup

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/zf201/nullstack/cli/internal/project"
	"github.com/zf201/nullstack/cli/internal/remote"
	"github.com/zf201/nullstack/cli/internal/server"
)

// Kind says how serious a note is.
type Kind int

const (
	Fine    Kind = iota
	Warning      // setup goes on, but a person should know
	Problem      // setup changes nothing before it is solved
)

// Note is what a look found, or what is left to do.
type Note struct {
	Kind            Kind
	What, Text, Fix string
}

// Where a step changes something.
const (
	Here   = "On this computer"
	There  = "On the server"
	Public = "What visitors see"
)

// Step is something that setup would change. It does nothing that is not in Changes.
type Step struct {
	Name    string
	Where   string
	Changes []string
	Loses   string // what visitors will no longer see; may be empty
	// Run returns what it did, in a few words. During it ssh-keygen may ask the person.
	Run  func(context.Context) (string, error)
	Asks bool
}

// Setup is one call of null setup.
type Setup struct {
	Root     string // of the project
	Module   string // the path of its Go module
	Name     string // of the project
	Target   remote.Target
	Settings project.Settings
	Keys     remote.Keys
	HostKey  *remote.HostKey // that a person has just confirmed; nil if it is known
	Account  *Account
	Terminal *remote.Terminal
	HTTP     *http.Client // for the address of the app; it must not follow redirects

	// Unattended makes the deploy key without a passphrase, so that null deploy --unattended
	// works. Only a person can want that.
	Unattended bool

	// Later leaves what visitors see for another run, after the first deploy: see ShowsSite.
	Later bool

	seen    facts
	present Settings // on the server
	files   serverFiles
	ways    []way
	written facts // how connect has left the web folder; nil if this call did not
	keys    keyTest
	address []Note // what a visitor sees that is not good
	broken  string // what the web server answers if it cannot work with .htaccess
	refuses bool   // the app that runs has another PROXY_SECRET than the web server
	todo    []Note
	server  int // the version of Postgres there, or 0 if it is not known
}

// keyTest is what was found out about the keys of null.
type keyTest struct {
	tried   bool
	unknown string // why nobody knows; then the next two are empty
	refused string // the server does not accept them
	open    string // they may do more than they should
}

// serverFiles are what null puts on the server.
type serverFiles struct{ page, call, htaccess, cron string }

// way is one of the ways to keep .htaccess from the neighbours: its mode, its group, and the
// mode of the web folder; - leaves it.
type way struct{ file, group, folder string }

func sum(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func (s *Setup) lines() (lines []string, err error) {
	for _, mode := range []server.Mode{server.Read, server.Deploy} {
		line := ""
		if public := s.Keys.Public(mode); public != "" {
			if line, err = server.AuthorizedKey(s.Account.Folder, mode, public); err != nil {
				return nil, fmt.Errorf("%s.pub: %w", s.Keys.File(mode), err)
			}
			line = strings.TrimSuffix(line, "\n")
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// Look finds out how the account is. It changes nothing, but ends a try that was cut off.
func (s *Setup) Look(ctx context.Context) error {
	base := s.Account.Folder
	page, err := server.StartPHP(base)
	if err != nil {
		return err
	}
	call, _ := server.StartPHPCall(base)
	cron, err := server.Crontab(base)
	if err != nil {
		return err
	}
	cron = "# BEGIN nullstack " + base + "\n" + cron + "# END nullstack " + base + "\n"
	s.files = serverFiles{page, call, server.HtaccessTemplate(), cron}
	lines, err := s.lines()
	if err != nil {
		return err
	}
	s.seen, err = s.Account.call(ctx, "look", append([]string{sum(server.RemoteSh), sum(server.RunSh), sum(page), call,
		s.files.htaccess, cron, s.Target.Address}, lines...)...)
	if err != nil {
		return err
	}
	s.present = settingsFrom(s.seen)
	s.ways = nil
	for _, line := range s.seen["way"] {
		if f := strings.Fields(line); len(f) == 3 && !slices.Contains(s.ways, way{f[0], f[1], f[2]}) {
			s.ways = append(s.ways, way{f[0], f[1], f[2]})
		}
	}
	// What an earlier run has made may not work any more, or never did if that run was cut
	// off. So it is tried in every run.
	if s.keys = (keyTest{}); s.HostKey == nil && s.seen.one("scripts") == "same" && s.installed(lines) {
		if s.keys, err = s.tryKeys(ctx); ctx.Err() != nil {
			return ctx.Err()
		} else if err != nil {
			s.keys = keyTest{unknown: notTried + oneLine(err.Error())}
		}
	}
	s.address, s.broken, s.refuses = nil, "", false
	if len(s.seen["part"]) > 0 {
		_, broken, err := s.visit(ctx, 2*time.Second)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			s.address = append(s.address, Note{Warning, "Address", err.Error(), ""})
		} else if broken != "" {
			s.address = append(s.address, Note{Warning, "Address", broken, "look into the error log in the control panel of the host, and at your own lines in .htaccess"})
			if s.webReady() && !s.mustRestart() {
				s.broken = broken
			}
		}
	}
	return nil
}

func (s *Setup) installed(lines []string) bool {
	return !slices.ContainsFunc(lines, func(line string) bool { return line == "" || !slices.Contains(s.seen["key"], line) })
}

// made are the settings that null setup makes itself.
var made = []string{"ENV", "BASE_URL", "PORT", "APP_KEY", "PROXY_SECRET"}

func (s *Setup) absent() (names []string) {
	for _, name := range made {
		if !s.present[name] {
			names = append(names, name)
		}
	}
	return names
}

// mustRestart reports whether the live version runs with other settings than those in .env,
// as far as anybody can tell. A restart too many does no harm: visitors do not notice it. If
// a person has stopped the app, it reads its settings when they start it.
func (s *Setup) mustRestart() bool {
	return s.Live() != "" && !s.seen.yes("stopped") && (len(s.absent()) > 0 || s.seen.yes("restart_due") || s.refuses ||
		len(s.seen["part"]) > 0 && !slices.Contains(s.seen["part"], "same")) // PORT or PROXY_SECRET may be new
}

// ShowsSite reports whether visitors see something in the web folder that would vanish if
// the app took its place now, before any version of it is live. Then a person should decide
// whether that waits: see Later.
func (s *Setup) ShowsSite() bool {
	return s.Live() == "" && len(s.seen["part"]) == 0 &&
		(number(s.seen.one("files")) > 0 || s.seen.one("page") == "other" || s.seen.yes("other_lines"))
}

// Site names what is in the web folder.
func (s *Setup) Site() string {
	names := s.seen["file"]
	switch n := number(s.seen.one("files")); {
	case n == 0:
		return "what .htaccess or start.php does now"
	case n > len(names):
		return strings.Join(names, ", ") + fmt.Sprintf(" and %d more", n-len(names))
	}
	return strings.Join(names, ", ")
}

// Broken says what visitors get if the web server cannot work with the .htaccess that null
// has written, or "". Restore helps then.
func (s *Setup) Broken() string { return s.broken }

// Restore puts everything in the web folder back as it was before the app was connected.
func (s *Setup) Restore(ctx context.Context) (string, error) {
	f, err := s.Account.call(ctx, "disconnect", s.seen.one("htaccess"), s.seen.one("page_sum"), s.seen.one("web_mode"), "first")
	if err != nil {
		return "", err
	}
	text := "the web folder is as it was before null setup"
	if lacking := f["lacking"]; len(lacking) > 0 {
		text = "the app is not connected any more, but not all is as before. These copies are missing:\n" + strings.Join(lacking, "\n")
	}
	return text + ".\nA copy of the .htaccess until now: " + f.one("copy"), nil
}

// Live is the version that is live on the server, or "".
func (s *Setup) Live() string { return s.seen.one("live") }

// Notes says what the look found. With a Problem among them nothing may be changed.
func (s *Setup) Notes() (notes []Note) {
	f, base, web := s.seen, s.Account.Folder, s.Account.Web
	add := func(kind Kind, what, text, fix string) { notes = append(notes, Note{kind, what, text, fix}) }

	switch free := number(f.one("free")) / 1024; {
	case f.yes("noexec"):
		add(Problem, "Disk", "programs may not run from the disk of this account", "ask the host whether the account can run programs of its own")
	case free < 500:
		add(Warning, "Disk", fmt.Sprintf("only %d MB are free; the app needs about 500 MB for its versions, logs and backups", free), "")
	default:
		add(Fine, "Disk", fmt.Sprintf("%.1f GB free, if the account has no lower limit", float64(free)/1024), "")
	}

	switch f.one("base") {
	case "other":
		add(Problem, "App folder", base+" is there already, and is not from null", `write another "folder" into `+remote.TargetFile)
	case "ours":
		text := base + ", from an earlier setup"
		if live := f.one("live"); live != "" {
			text = base + ", version " + live + " is live"
			if f.yes("stopped") {
				text += ", but a person has stopped it: null restart starts it"
			}
		}
		add(Fine, "App folder", text, "")
	}
	switch {
	case f.one("port") == "":
		add(Problem, "Port", "found no free port on the server", "try again, or ask the host")
	case f.yes("port_taken"):
		add(Problem, "Port", "another program has the port "+f.one("port")+", which is in .env", "to get another one: null env remove PORT, and then null setup")
	}
	if f.yes("env_link") {
		add(Problem, "Settings", base+"/.env is a link, and null would put a file in its place", "put the file itself there")
	}
	if f.yes("other_env") && s.present["ENV"] {
		add(Warning, "Settings", "ENV is not production", "null env set ENV")
	}
	if f.yes("other_address") && s.present["BASE_URL"] {
		add(Warning, "Settings", "BASE_URL is not "+s.Target.Address, "null env set BASE_URL")
	}

	switch {
	case f.one("web") == "missing":
		add(Problem, "Web folder", web+" is not on the server", "add the domain in the control panel of the host, or name the right folder")
		return notes
	case f.yes("nested"):
		add(Problem, "Web folder", "the folder of the app and the web folder must not be inside each other", `change "folder" in `+remote.TargetFile)
	case f.yes("web_closed"):
		add(Problem, "Web folder", "this account may not write into "+web, "name the folder of the domain that belongs to this account")
	case f.one("page") == "neighbour":
		add(Problem, "Web folder", web+" already belongs to another app of null", "each app needs a domain of its own. If that app is gone, delete start.php, and in .htaccess the lines from\n"+server.HtaccessBegin+" to "+server.HtaccessEnd)
	case f.yes("htaccess_link"):
		add(Problem, "Web folder", ".htaccess is a link to another file", "replace the link by a copy of the file")
	case f.yes("htaccess_unreadable"):
		add(Problem, "Web folder", "this account cannot read .htaccess, so null cannot keep what is in it", "look at its rights: ls -l "+path.Join(web, ".htaccess"))
	case f.yes("htaccess_broken"):
		add(Problem, "Web folder", "in .htaccess, the lines "+server.HtaccessBegin+" and "+server.HtaccessEnd+" do not fit together", "delete the lines of null in it")
	case len(s.ways) == 0:
		add(Problem, "Web folder", closedAdvice, "")
	default:
		text := web
		if n := number(f.one("files")); n > 0 && len(f["part"]) == 0 {
			text += fmt.Sprintf(", with %d other %s", n, plural(n, "file or folder", "files and folders"))
		}
		add(Fine, "Web folder", text, "")
	}
	if names := f["directive"]; len(names) > 0 {
		add(Warning, "Web folder", "your own lines in .htaccess stay, and these still count: "+strings.Join(names, ", "), "")
	}

	if mode := f.one("repaired"); mode != "" {
		add(Warning, "Web folder", "an earlier null setup was cut off while it tried a mode for this folder. It has its old one again: "+mode, "")
	}

	switch f.one("cron") {
	case "missing":
		add(Warning, "cron", "this account has no cron: after a restart of the server, the app starts with the first visitor", "")
	case "refused":
		add(Warning, "cron", "this account may not use cron: after a restart of the server, the app starts with the first visitor", "ask the host to allow it")
	case "broken":
		add(Problem, "cron", "the lines of null in the crontab do not fit together", "delete them with crontab -e")
	}

	switch {
	case f.yes("keys_link"):
		add(Problem, "Access", "~/.ssh/authorized_keys is a link to a file that does not exist", "delete the link, or make that file")
	case s.keys.refused != "":
		add(Problem, "Access", s.keys.refused, "")
	case s.keys.open != "":
		add(Warning, "Access", s.keys.open, "")
	case s.keys.unknown != "":
		add(Warning, "Access", s.keys.unknown, "run null setup again in some minutes")
	}
	return append(notes, s.address...)
}

const closedAdvice = `other customers of this server could read .htaccess, which has to hold a secret of the app.
Ask the host for one of these:
- the web server runs as your user, or
- the web folder belongs to the group of the web server, so that all others can be locked out`

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// Missing returns the settings that production needs and that have no value yet.
func (s *Setup) Missing() (names []string) {
	for _, name := range s.Settings.Environment() {
		if !s.present[name] {
			names = append(names, name)
		}
	}
	return names
}

// Steps returns what is not yet as it should be, in the order in which it is done: what
// visitors see comes last.
func (s *Setup) Steps() (steps []Step, err error) {
	f, base := s.seen, s.Account.Folder

	// This computer.
	var changes []string
	if s.HostKey != nil {
		changes = append(changes, "remember the key of the server in "+tilde(s.Keys.Folder))
	}
	if !s.Target.Saved(s.Root) {
		changes = append(changes, "write "+remote.TargetFile+": where the server is, no secrets")
	}
	ignored := s.ignored()
	if !ignored {
		changes = append(changes, "add "+remote.TargetFile+" to .gitignore")
	}
	if len(changes) > 0 {
		steps = append(steps, Step{Name: "This project", Where: Here, Changes: changes, Run: func(context.Context) (string, error) { return s.saveHere(ignored) }})
	}
	for _, mode := range []server.Mode{server.Read, server.Deploy} {
		if s.Keys.Public(mode) != "" {
			continue
		}
		step := Step{Name: "Read key", Where: Here, Changes: []string{"make a key that may only read the status and the log"}}
		if mode == server.Deploy {
			step.Name, step.Asks = "Deploy key", !s.Unattended
			step.Changes = []string{"make a key that may deploy; you give it a passphrase, which each deploy asks for"}
			if s.Unattended {
				step.Changes = []string{"make a key that may deploy WITHOUT a passphrase: every program that runs as you on this computer, such as a coding agent, can then put a version online without asking you"}
			}
		}
		step.Run = func(ctx context.Context) (string, error) {
			return tilde(s.Keys.File(mode)), s.Keys.Make(ctx, mode, s.Name, s.Unattended, s.Terminal)
		}
		steps = append(steps, step)
	}

	// The server.
	if f.one("scripts") != "same" || f.one("base_mode") != "700" {
		what := "make the folder " + base + ", only for this account, with the scripts of null"
		if f.one("base") == "ours" {
			what = "bring the scripts of null in " + base + " up to date"
		}
		steps = append(steps, Step{Name: "App folder", Where: There, Changes: []string{what}, Run: func(ctx context.Context) (string, error) {
			_, err := s.Account.call(ctx, "folder", server.RemoteSh, server.RunSh)
			return base, err
		}})
	}
	if f.one("cron") == "ready" {
		steps = append(steps, Step{Name: "cron", Where: There, Changes: []string{"add two lines to the crontab, which start the app after a restart of the server"},
			Run: func(ctx context.Context) (string, error) {
				_, err := s.Account.call(ctx, "schedule", s.files.cron)
				return "at a restart of the server, and every 30 minutes if it does not run", err
			}})
	}
	lines, err := s.lines()
	if err != nil {
		return nil, err
	}
	switch access := (Step{Name: "Access", Where: There, Run: s.installKeys}); {
	case !s.installed(lines):
		access.Changes = []string{"add both keys to ~/.ssh/authorized_keys, limited to one script of null"}
		steps = append(steps, access)
	case s.keys.open != "":
		access.Changes = []string{"take both keys out of ~/.ssh/authorized_keys again, because the server does not limit them.\nAfter that, setup ends"}
		access.Run = func(ctx context.Context) (string, error) { return "", s.dropKeys(ctx, lines, s.keys.open) }
		steps = append(steps, access)
	case !s.keys.tried && s.keys.unknown == "":
		access.Changes = []string{"try whether both keys work, and are limited to one script of null. If not, take them out of ~/.ssh/authorized_keys"}
		steps = append(steps, access)
	}

	// After the slow steps, so that .env, .htaccess and an app that runs disagree only shortly.
	absent := s.absent()
	mode := f.one("env_mode")
	if len(absent) > 0 || mode != "600" {
		var changes []string
		if len(absent) > 0 {
			changes = append(changes, "add to its .env: "+strings.Join(absent, ", ")+secretsStay(absent))
		}
		if mode != "" && mode != "600" {
			changes = append(changes, "let only this account read .env")
		}
		steps = append(steps, Step{Name: "Settings", Where: There, Changes: changes, Run: func(ctx context.Context) (string, error) {
			_, err := s.Account.call(ctx, "settings", s.Target.Address, f.one("port"))
			if len(absent) == 0 {
				return "protected", err
			}
			return strings.Join(absent, ", "), err
		}})
	}

	// The web server.
	if s.Later {
		if !f.yes("proven") {
			steps = append(steps, Step{Name: "Address", Where: Public, Run: s.proveAddress,
				Changes: []string{"nothing yet. Only look whether " + s.Target.Address + " shows this folder, with a small file that is gone again after it"}})
		}
		return steps, nil
	}
	restart := s.mustRestart()
	if !s.webReady() {
		changes, loses := s.webChanges()
		steps = append(steps, Step{Name: "Web server", Where: Public, Changes: changes, Loses: loses, Run: s.connect})
	} else if restart && len(s.Missing()) == 0 { // without them it cannot start: see Todo
		steps = append(steps, Step{Name: "Restart", Where: Public, Changes: []string{"restart the app, so that it reads its settings, which are newer than its start. Visitors do not notice that"}, Run: func(ctx context.Context) (string, error) {
			return s.Live(), s.Account.Restart(ctx)
		}})
	}
	if restart && len(s.Missing()) == 0 || !s.webReady() {
		steps = append(steps, Step{Name: "Address", Where: Public, Run: s.checkAddress})
	}
	return steps, nil
}

// tilde shortens a path in the home folder of the person.
func tilde(file string) string {
	if home, err := os.UserHomeDir(); err == nil {
		if below, ok := strings.CutPrefix(file, home+"/"); ok {
			return "~/" + below
		}
	}
	return file
}

func secretsStay(names []string) string {
	if slices.Contains(names, "APP_KEY") || slices.Contains(names, "PROXY_SECRET") {
		return "\n(the secrets among them are made on the server and never leave it)"
	}
	return ""
}

func (s *Setup) webReady() bool {
	return slices.Contains(s.seen["part"], "same") && s.seen.one("page") == "same" && s.seen.yes("web_known") && !s.seen.yes("exposed")
}

func (s *Setup) webChanges() (changes []string, loses string) {
	f, web := s.seen, s.Account.Web
	htaccess := "write " + path.Join(web, ".htaccess") + ", so that all requests go to the app"
	if len(f["part"]) > 0 {
		htaccess = "bring the part of null in " + path.Join(web, ".htaccess") + " up to date"
	} else if f.one("htaccess") != "none" {
		htaccess = "add a part to " + path.Join(web, ".htaccess") + ", so that all requests go to the app.\nA copy is made before, and your own lines stay"
	}
	changes = append(changes, htaccess, "let only this account and the web server read that file; if this needs it, close the web folder to others (mode 750)")
	switch f.one("page") {
	case "":
		changes = append(changes, "add start.php, which starts the app if it does not run")
	case "other":
		changes = append(changes, "replace your own start.php, which null needs for itself, after a copy")
	case "old":
		changes = append(changes, "bring start.php up to date")
	}
	if number(f.one("files")) > 0 && len(f["part"]) == 0 {
		loses = "visitors will no longer see what is in this folder now: " + s.Site() + ".\nIt stays there, but from this moment all addresses lead to the app"
	}
	if s.mustRestart() {
		changes = append(changes, "restart the app at the same time, so that it reads its settings. If the port or the secret is new,\nvisitors can get an error for a moment")
	}
	if s.Live() == "" {
		changes = append(changes, `until the first deploy, visitors see "Starting, one moment."`)
	}
	return changes, loses
}

// Tracked reports whether deploy.json is in the git repository of a project: then it may be
// from somebody else, and .gitignore has no effect on it.
func Tracked(root string) bool {
	return exec.Command("git", "-C", root, "ls-files", "--error-unmatch", "--", remote.TargetFile).Run() == nil
}

// ignored reports whether .gitignore needs no line for deploy.json, also where there is no
// git.
func (s *Setup) ignored() bool {
	if Tracked(s.Root) {
		return true
	}
	err := exec.Command("git", "-C", s.Root, "check-ignore", "-q", remote.TargetFile).Run()
	exit, failed := errors.AsType[*exec.ExitError](err)
	return !failed || exit.ExitCode() != 1
}

func (s *Setup) saveHere(ignored bool) (string, error) {
	if !ignored { // first, so that the file is never seen by git
		file := filepath.Join(s.Root, ".gitignore")
		// A project from somebody else could lead to another file of this person.
		if info, err := os.Lstat(file); err == nil && !info.Mode().IsRegular() {
			return "", errors.New(".gitignore is not a normal file, so null does not write to it. Add this line to it yourself: /" + remote.TargetFile)
		}
		content, err := os.ReadFile(file)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if len(content) > 0 && !bytes.HasSuffix(content, []byte("\n")) {
			content = append(content, '\n')
		}
		content = append(content, "\n# Where the server is, from null setup\n/"+remote.TargetFile+"\n"...)
		if err := os.WriteFile(file, content, 0o644); err != nil {
			return "", err
		}
		s.todo = append(s.todo, Note{Warning, "This project", ".gitignore has a new line", "git commit -m \"Ignore deploy.json\" .gitignore"})
	}
	if s.HostKey != nil {
		if err := s.Keys.Remember(*s.HostKey); err != nil {
			return "", err
		}
	}
	return remote.TargetFile, s.Target.Save(s.Root)
}

const notTried = "null could not find out whether both keys work and are limited: "

// installKeys adds the keys and tries them: some servers keep the list of keys elsewhere.
func (s *Setup) installKeys(ctx context.Context) (string, error) {
	lines, err := s.lines()
	if err != nil {
		return "", err
	}
	if slices.Contains(lines, "") {
		return "", errors.New("a key is missing on this computer, run null setup again")
	}
	added := !s.installed(lines)
	if added {
		if _, err := s.Account.call(ctx, "keys", append([]string{"add"}, lines...)...); err != nil {
			return "", err
		}
	}
	found, err := s.tryKeys(ctx)
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case err != nil && added:
		return "", fmt.Errorf("%s%w.\nThey stay in ~/.ssh/authorized_keys. Run null setup again in some minutes: it tries them then", notTried, err)
	case err != nil: // they were good before, so this is no reason to stop
		s.keys = keyTest{unknown: notTried + oneLine(err.Error())}
		s.todo = append(s.todo, Note{Warning, "Access", s.keys.unknown, "run null setup again in some minutes"})
		return "not tried", nil
	case found.open != "":
		return "", s.dropKeys(ctx, lines, found.open)
	case found.refused != "":
		return "", errors.New(found.refused)
	}
	return "both keys are limited to the script of null, and work", nil
}

// dropKeys takes the keys out again, also after Ctrl+C, and returns the reason as an error.
func (s *Setup) dropKeys(ctx context.Context, lines []string, why string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if _, err := s.Account.call(ctx, "keys", append([]string{"drop"}, lines...)...); err != nil {
		return fmt.Errorf("%s.\nDelete both lines with null- in ~/.ssh/authorized_keys, or run null setup again: %w", why, err)
	}
	return fmt.Errorf("%s.\nSo both keys were taken out of ~/.ssh/authorized_keys again", why)
}

// tryKeys finds out whether the server accepts both keys, and whether they are limited to
// the script of null. The limit is the same for both, so the read key can show it: the
// deploy key would ask for its passphrase. An error says nothing about the keys.
func (s *Setup) tryKeys(ctx context.Context) (found keyTest, err error) {
	accepted, status, err := remote.Accepted(ctx, s.Target, s.Keys)
	if err != nil {
		return found, err
	}
	for _, mode := range []server.Mode{server.Deploy, server.Read} {
		if !accepted[mode] {
			found.refused = fmt.Sprintf("the %s key is in ~/.ssh/authorized_keys, but the server does not accept it.\nSome hosts want each key added or approved in their control panel: use the files in %s that end in .pub", mode, s.Keys.Folder)
		}
	}
	if !accepted[server.Read] {
		found.tried = true
		return found, nil
	}
	if !strings.HasPrefix(strings.TrimSpace(status), "{") {
		return found, errors.New("the server answers something else than the script of null")
	}
	key := remote.WithKey(s.Target, s.Keys, server.Read)
	var out remote.Limited
	err = key.Run(ctx, nil, &out, "echo not-limited")
	failed, refused := errors.AsType[*remote.Failed](err)
	if isA[*remote.Lost](err) || ctx.Err() != nil {
		return found, err
	}
	if !refused || failed.Code != 2 || strings.Contains(out.String(), "not-limited") {
		found.open = "the server does not limit a key to one script"
	} else if past, err := key.Unlimited(ctx); err != nil {
		return found, err
	} else if past {
		found.open = "the server lets every key set BASH_ENV, and with it run anything.\nAsk the host to take BASH_ENV out of AcceptEnv in the settings of its ssh server"
	}
	found.tried = true
	return found, nil
}

// hints say what a value looks like.
var hints = map[string]string{
	"DATABASE_URL":      "the database: postgres://user:password@127.0.0.1:5432/name",
	"SMTP_URL":          "the mail server: smtp://user:password@mail.example.com:587",
	"MAIL_API_KEY":      "the key of the mail service",
	"REDIS_URL":         "the Redis for the cache: redis://:password@host:6379/0",
	"BACKUP_ENDPOINT":   "the storage for backups: https://s3.eu-1.example.com",
	"BACKUP_REGION":     "the region of the storage, such as eu-1",
	"BACKUP_BUCKET":     "the name of the bucket",
	"BACKUP_ACCESS_KEY": "the name of the app's key for the bucket",
	"BACKUP_SECRET_KEY": "the secret of that key",
}

// Hint says what the value of a setting looks like, or "". For an address with a password it
// also says what people do not expect.
func Hint(name string) string {
	if name == "DATABASE_URL" { // people type the example, and hear that nothing answers there
		return hints[name] + "\n127.0.0.1 is only an example: the mail or the control panel of the host says which it is\n" + encode
	}
	if addresses[name] != nil {
		return hints[name] + "\n" + encode
	}
	return hints[name]
}

// form is the example in a hint.
func form(name string) string {
	_, example, _ := strings.Cut(hints[name], ": ")
	return example
}

var forms = map[string][]string{
	"DATABASE_URL":    {"postgres://", "postgresql://"},
	"SMTP_URL":        {"smtp://", "smtps://"},
	"REDIS_URL":       {"redis://", "rediss://"},
	"BACKUP_ENDPOINT": {"https://", "http://"},
	"BASE_URL":        {"https://"},
}

// Todo says what is left before the first deploy. It asks the server about the database, if
// its address is known.
func (s *Setup) Todo(ctx context.Context) ([]Note, error) {
	now, err := s.Account.call(ctx, "list")
	if err != nil {
		return nil, err
	}
	s.present = settingsFrom(now)
	todo := append(slices.Clone(s.todo), s.address...)
	if names := s.Missing(); len(names) > 0 {
		text := "not yet set on the server:"
		for _, name := range names {
			text += "\n" + fmt.Sprintf("%-17s  %s", name, hints[name])
		}
		fix := "null env set " + names[0]
		if len(names) > 1 {
			fix += ", and so on"
		}
		todo = append(todo, Note{Warning, "Settings", text, fix})
	}
	if now.one("live") != "" && now.yes("restart_due") {
		todo = append(todo, Note{Warning, "Restart", "the settings have changed since the last good start of the app", "null restart, when no setting is missing"})
	}
	if names := s.Settings.Constants(); len(names) > 0 {
		todo = append(todo, Note{Warning, "Code", strings.Join(names, ", ") + " " + plural(len(names), "is", "are") + " not yet set in " + project.SettingsFile, "set " + plural(len(names), "it", "them") + " there, and commit"})
	}
	f, err := s.Account.call(ctx, "database")
	if err != nil {
		return nil, err
	}
	s.server = 0
	if version, _, ok := strings.Cut(f.one("database"), " "); ok {
		s.server = number(version) / 10000
	}
	return append(todo, databaseNotes(f.one("database"), cmp.Or(f.one("pg_dump"), s.seen.one("pg_dump")))...), nil
}

var composeImage = regexp.MustCompile(`(?m)^\s*image:\s*["']?postgres:(\d+)`)

// Advice compares what is on the server with this computer. Nothing of it keeps anybody from
// a deploy. Call it after Todo.
func (s *Setup) Advice() (notes []Note) {
	content, err := os.ReadFile(filepath.Join(s.Root, "compose.yaml"))
	found := composeImage.FindSubmatch(content)
	if err != nil || found == nil || s.server == 0 || number(string(found[1])) == s.server {
		return nil
	}
	fix := fmt.Sprintf("in compose.yaml, image: postgres:%d-alpine", s.server)
	if s.server >= 18 {
		fix += ", and the volume at /var/lib/postgresql"
	}
	return []Note{{Warning, "Database", fmt.Sprintf("the server has Postgres %d, and this project develops and tests with %s. The same is better:\nthen null check finds what does not work there, and null backup verify can read the backups", s.server, found[1]),
		fix + ". Then null db up says what else to do"}}
}

// databaseErrors are the known reasons why nobody can log in. What psql itself says could
// have parts of DATABASE_URL.
var databaseErrors = map[string]string{
	"password":  "it does not accept the password in DATABASE_URL. If it is the right one, " + encode,
	"user":      "it does not know the user in DATABASE_URL",
	"name":      "there is no database with the name in DATABASE_URL",
	"host":      "the server in DATABASE_URL has no address: is its name right?",
	"refused":   "nothing listens at the server and port in DATABASE_URL",
	"forbidden": "it does not let this user in from here, or not into this database: ask the host, or add the user to the database in the control panel",
	"ssl":       "it does not agree with DATABASE_URL about encryption: look at sslmode at its end",
}

// databaseNotes compares the database with what the app needs. answer is its version as a
// number, its encoding and its order of letters.
func databaseNotes(answer, dump string) (notes []Note) {
	const another = "make the backup of deploys possible: put the path of the right pg_dump into BACKUP_PG_DUMP"
	add := func(text, fix string) { notes = append(notes, Note{Warning, "Database", text, fix}) }
	fields := strings.Fields(answer)
	switch {
	case answer == "silent":
		add("it does not answer at the address in DATABASE_URL", "look at the address and the port in the control panel of the host. Then: null env set DATABASE_URL")
	case databaseErrors[answer] != "":
		add(databaseErrors[answer], "null env set DATABASE_URL")
	case len(fields) >= 2:
		version := number(fields[0]) / 10000
		major, _, _ := strings.Cut(dump, ".")
		if version < 13 {
			add(fmt.Sprintf("it is Postgres %d, and the app needs 13 or newer", version), "ask the host for a newer one")
		}
		if dump != "" && number(major) < version {
			add(fmt.Sprintf("pg_dump on the server is version %s, older than the database, which is %d", dump, version), another)
		}
		if fields[1] != "UTF8" {
			add("its encoding is "+fields[1]+", and the app needs UTF8", "make a new database with the encoding UTF8")
		}
		if len(fields) >= 3 && (fields[2] == "C" || fields[2] == "POSIX") {
			add("it sorts by bytes, so that č and ž come after z", "if the app has such names, make the database with a locale such as en_US.UTF-8, before the first deploy")
		}
	}
	if dump == "" {
		add("the server has no pg_dump in its PATH, which deploys need before they change tables", another)
	}
	return notes
}
