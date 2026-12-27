package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/zf201/nullstack/cli/internal/deploy"
	"github.com/zf201/nullstack/cli/internal/project"
	"github.com/zf201/nullstack/cli/internal/remote"
	"github.com/zf201/nullstack/cli/internal/server"
)

func deployCommand(args []string, stdout, stderr io.Writer) int {
	unattended := len(args) == 1 && args[0] == "--unattended"
	if len(args) > 0 && !unattended {
		return refuse(stderr, "deploy", args[len(args)-1])
	}
	return onServer("deploy", stdout, stderr, !unattended, func(c *serverCommand) error {
		if unattended {
			c.unattended, c.terminal = true, nil
		}
		return c.deploy()
	})
}

// deployment is one call of null deploy.
type deployment struct {
	*session
	commit  deploy.Commit
	version string
	binary  deploy.Binary
	before  deploy.State // that the person has seen when they agreed
	shown   []string     // the migrations that they have seen
	pending []string     // those that the server really lacks
	// database says what happened to it so far, for the message after a failure.
	database string
	touched  bool // a step has begun that changes something for visitors or in the database
}

// notTouched is true as long as no command was sent that could change the database.
const notTouched = "This deploy has not changed the database."

// deploy does everything first that can fail on this computer. Only after the person has
// agreed does anything reach the server.
func (c *serverCommand) deploy() error {
	s, err := c.session()
	if err != nil {
		return err
	}
	defer s.close()
	if c.unattended && !s.keys.Open(c.ctx, server.Deploy) {
		return errors.New("the deploy key has a passphrase, so a person has to deploy, in a terminal: null deploy.\nOnly a person can allow deploys without one: null setup --unattended")
	}
	fmt.Fprintf(c.out, "%s\n\n", paint(c.out, bold, "Deploy "+c.name+" to "+s.target.Address))
	d := &deployment{session: s, database: notTouched}
	if err := d.prepare(); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "null-deploy-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	if err := d.build(work); err != nil {
		return err
	}

	done := during(c.out, "asking the server")
	d.before, err = d.state(c.ctx)
	done()
	if err != nil {
		return fmt.Errorf("nothing was sent to the server, because it does not say how it is: %w", err)
	}
	if d.before.LostDatabase() {
		return fmt.Errorf("nothing was sent to the server, because the database is not the one that the live version had: it lacks %s.\n"+
			"A deploy would make empty tables there. What do you want?\n\n"+
			"  the data of before     null restore, which loads a backup\n"+
			"  another database       null env set DATABASE_URL, if the address of the database is wrong\n"+
			"  begin without data     on the server: cd %s && ./app migrate\n"+
			"  nothing is missing     on the server: rm %s\n"+
			"                         Only if you know that nothing of this app is missing, such as after\n"+
			"                         another app was deleted from the database\n\nThen null deploy",
			strings.Join(few(d.before.MissingTables, 8), ", "), shellWord(d.target.Folder), shellWord(d.target.Folder+"/tables"))
	}
	if d.before.Works(d.version) {
		finding{mark: fine, what: "Server", text: "this commit is live already, there is nothing to deploy"}.write(c.out)
		return d.addressShows(d.version, true)
	}
	if why := needsSetup(d.before.Scripts, d.before.WebServerDiffers); why != "" {
		return errors.New("nothing was sent to the server. " + sentence(why) + ".\nThen null deploy")
	}
	if err := d.show(); err != nil {
		return err
	}
	if err := d.confirm("deploy this to " + d.host()); err != nil {
		return err
	}
	d.agreed = d.unchanged
	if err := d.send(); err != nil {
		return err
	}
	if err := d.addressShows(d.version, d.before.Live == ""); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "\n%s\n", paint(c.out, bold, "Live: "+d.version))
	if d.before.Live != "" && d.before.Live != d.version {
		fmt.Fprintf(c.out, "To go back to %s: %s\n", d.before.Live, paint(c.out, cyan, "null rollback"))
	}
	return nil
}

// prepare finds what keeps this commit from being deployed, the quick things first.
func (d *deployment) prepare() (err error) {
	if d.commit, err = d.repo.Head(d.ctx); err != nil {
		return err
	}
	if err := d.isClean(); err != nil {
		return err
	}
	if folders, err := d.repo.Submodules(d.ctx, d.commit); err != nil {
		return err
	} else if len(folders) > 0 {
		return fmt.Errorf("this repository has submodules, which null cannot deploy, because their files are not in the commit: %s.\nPut their files into the repository itself, or use a published package", strings.Join(few(folders, 5), ", "))
	}
	names, err := d.repo.Migrations(d.ctx, d.commit)
	if err != nil {
		return err
	}
	for _, name := range names {
		if visible(name) != name {
			return fmt.Errorf("the name of the migration %q has characters that cannot be shown: rename it, and commit", name)
		}
	}
	d.version = d.commit.Version()
	finding{mark: fine, what: "Commit", text: d.commit.Short() + "  " + d.commit.Subject}.write(d.out)
	if pushed, err := d.repo.Pushed(d.ctx, d.commit); err != nil {
		return err
	} else if !pushed {
		finding{mark: warn, what: "Not pushed", text: "no remote repository has this commit, as far as this computer knows,\nso others cannot see what is live", fix: "git push"}.write(d.out)
	}
	if names := d.settings.Constants(); len(names) > 0 {
		return fmt.Errorf("production refuses these constants as they are: %s.\nSet them in %s, and commit", strings.Join(names, ", "), project.SettingsFile)
	}
	fmt.Fprintln(d.out)
	if err := d.check(); err != nil {
		return err
	}
	// The checks have looked at the files, and the build takes the commit. So both must
	// still be the same.
	now, err := d.repo.Head(d.ctx)
	if err != nil {
		return err
	}
	if now.Hash != d.commit.Hash {
		return errors.New("another commit was checked out while the checks ran: start again")
	}
	return d.isClean()
}

func (d *deployment) isClean() error {
	files, err := d.repo.Changes(d.ctx)
	if err != nil || len(files) == 0 {
		return err
	}
	return fmt.Errorf("only what is committed can be deployed, and these files are not:\n%s\nCommit them, or put them aside with git stash -u", strings.Join(few(files, 10), "\n"))
}

// lastWords is where to look after a version did not work. A version on trial does not write
// into the log.
const lastWords = "Above is what the server says. If the version was live for a moment, null logs shows more."

// few keeps a list short enough for a screen.
func few(list []string, most int) []string {
	if len(list) <= most {
		return list
	}
	return append(slices.Clone(list[:most]), fmt.Sprintf("and %d more", len(list)-most))
}

// tool builds the commands of the project, and returns the program.
func (c *serverCommand) tool() (binary string, err error) {
	signals, over := make(chan os.Signal, 1), make(chan struct{})
	defer close(over)
	go func() {
		select {
		case <-c.ctx.Done():
			signals <- os.Interrupt
		case <-over:
		}
	}()
	binary, stopped, err := build(c.root, signals)
	if stopped != nil {
		return "", context.Canceled
	}
	if err != nil {
		return "", fmt.Errorf("the commands of this project cannot be built: %w", err)
	}
	return binary, nil
}

// check runs null check of the project, which writes its own lines.
func (d *deployment) check() error {
	binary, err := d.tool()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(d.ctx, binary, "check")
	cmd.Dir = d.root
	cmd.Env = append(os.Environ(), "PWD="+d.root)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if c, ok := d.out.(*console); ok { // perhaps the terminal instead of standard output
		cmd.Stdout = c.w
	}
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 20 * time.Second
	err = cmd.Run()
	if d.ctx.Err() != nil {
		return d.ctx.Err()
	}
	if err != nil {
		return errors.New("null check does not pass, so nothing was sent to the server")
	}
	fmt.Fprintln(d.out)
	return nil
}

func (d *deployment) build(work string) (err error) {
	begin := time.Now()
	done := during(d.out, "building the app for the server")
	d.binary, err = d.repo.Build(d.ctx, d.commit, d.target.Arch, work)
	done()
	if err != nil {
		if d.ctx.Err() != nil {
			return err
		}
		return fmt.Errorf("the build failed, so nothing was sent to the server.\n%w", err)
	}
	finished(d.out, "Build", d.version+", "+megabytes(d.binary.Size), begin).write(d.out)
	return nil
}

// show says what this deploy changes, so that the person knows what they agree to.
func (d *deployment) show() error {
	live, first := d.before.Live, d.before.Live == ""
	fmt.Fprintf(d.out, "\n%s\n\n", paint(d.out, bold, "What changes"))
	line := func(name, text string) { fmt.Fprintf(d.out, "%-12s%s\n", name, text) }
	line("from", d.describe(live))
	line("to", d.describe(d.version))
	d.warnIfStopped(d.before)
	if gone := d.before.MissingTables; len(gone) > 0 {
		d.warn("The database lacks tables that the live version had: " + strings.Join(few(gone, 8), ", ") + ".\nIf nobody deleted them on purpose, answer no, and look at null status.")
	}
	if len(d.before.AlsoRunning) > 0 {
		d.warn("Another version runs beside the live one: somebody deploys now, or a deploy was broken off. This deploy ends that.")
	}

	old, known := d.repo.Of(d.ctx, live)
	if known {
		news, err := d.repo.Between(d.ctx, old, d.commit)
		if err != nil {
			return err
		}
		lost, err := d.repo.Between(d.ctx, d.commit, old)
		if err != nil {
			return err
		}
		d.list("commits", news)
		if len(lost) > 0 {
			d.warn(fmt.Sprintf("The live version has %d %s that this one does not have. They go away:", len(lost), plural(len(lost), "commit", "commits")))
			d.list("", lost)
		}
	} else if !first {
		d.warn("This computer does not have the commit of the live version, so null cannot say what is different.\nPerhaps you need git fetch, or a colleague has not pushed it.")
	}

	names, err := d.expected(old, known)
	switch {
	case err != nil:
		return err
	case names == nil && !first:
		line("database", "not known yet: if it changes, null shows the migrations after the upload, and asks again")
	case len(names) == 0:
		line("database", "no migrations")
	default:
		line("database", fmt.Sprintf("%d %s, after a backup", len(names), plural(len(names), "migration", "migrations")))
		if err := d.listMigrations(names); err != nil {
			return err
		}
	}
	d.shown = names
	return nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (d *deployment) list(name string, commits []deploy.Commit) {
	var lines []string
	for _, c := range commits {
		lines = append(lines, paint(d.out, amber, c.Short())+"  "+c.Subject)
	}
	for _, line := range few(lines, 15) {
		fmt.Fprintf(d.out, "%-12s%s\n", name, line)
		name = ""
	}
}

// expected returns the migrations that this version brings, as far as they are known before
// the upload; nil if they are not. It can name too many: a deploy that failed later has
// applied them already.
func (d *deployment) expected(old deploy.Commit, known bool) ([]string, error) {
	if slices.Contains(d.before.Releases, d.version) { // a second try
		if names, err := d.ask(); err == nil || !isRefusedOrFailed(err) {
			return names, err
		}
	}
	all, err := d.repo.Migrations(d.ctx, d.commit)
	if err != nil {
		return nil, err
	}
	names := append([]string{}, all...)
	switch {
	case d.before.Live == "":
	case !known:
		return nil, nil
	default:
		had, err := d.repo.Migrations(d.ctx, old)
		if err != nil {
			return nil, err
		}
		if a := d.before.App; a != nil {
			had = deploy.Without(had, a.PendingMigrations)
		}
		names = deploy.Without(names, had)
	}
	return names, nil
}

func isRefusedOrFailed(err error) bool { _, ok := errors.AsType[*remote.Failed](err); return ok }

// ask returns the migrations that the database lacks for this version, which has to be on
// the server.
func (d *deployment) ask() ([]string, error) {
	out, _, err := d.reader.Ask(d.ctx, nil, "pending "+d.version)
	return append([]string{}, deploy.Lines(out)...), err
}

func (d *deployment) listMigrations(names []string) error {
	all, err := d.repo.Migrations(d.ctx, d.commit)
	if err != nil {
		return err
	}
	for _, name := range names {
		fmt.Fprintf(d.out, "%-12s%s\n", "", name)
		if !slices.Contains(all, name) {
			continue // of the job queue
		}
		reasons, err := d.repo.Safe(d.ctx, d.commit, name)
		if err != nil {
			return err
		}
		for _, reason := range reasons {
			fmt.Fprintf(d.out, "%-14s%s\n", "", paint(d.out, amber, "marked as safe: "+reason))
		}
	}
	return nil
}

// send does the part on the server. Each command can be repeated, so after a failure the
// next null deploy goes through all of them again.
func (d *deployment) send() error {
	if err := d.login(); err != nil {
		return d.failed("Login", err, "Try again: null deploy.")
	}
	var sent atomic.Int64
	upload := func() io.Reader {
		sent.Store(0)
		file, err := os.Open(d.binary.File)
		if err != nil {
			return strings.NewReader("") // the server notices that it is not complete
		}
		return &counted{file, &sent}
	}
	status := func() string {
		if n := sent.Load(); n > 0 && n < d.binary.Size {
			return fmt.Sprintf("uploading %.0f of %s", float64(n)/1e6, megabytes(d.binary.Size))
		}
		return "uploading"
	}
	again := "Nothing has to be cleaned up. When the reason is solved: null deploy"
	if _, err := d.step("Upload", status, "put "+d.version+" "+d.binary.Sum, upload, nil, func(string) string { return megabytes(d.binary.Size) }); err != nil {
		if failed, ok := errors.AsType[*remote.Failed](err); ok && strings.Contains(failed.Said, "with other content") {
			again = "The same commit was built with other tools, such as another version of Go or Node.js, perhaps on another computer.\n" +
				"With those tools the deploy goes on. Or make a new version: git commit --allow-empty -m \"Deploy again\", and null deploy"
		}
		return d.failed("Upload", err, again)
	}
	if _, err := d.step("Check", nil, "check "+d.version, nil, nil, firstLine("the settings are valid")); err != nil {
		return d.failed("Check", err, "A setting on the server: null env set <NAME>. A constant: change it in "+project.SettingsFile+", and commit. Then null deploy")
	}

	names, _, err := d.order(func() func() { return during(d.out, "asking for the migrations") }, "pending "+d.version, nil, nil)
	if err != nil {
		return d.failed("Migrations", err, again)
	}
	d.pending = deploy.Lines(names)
	if err := d.askAboutMore(); err != nil {
		return err
	}
	if len(d.pending) > 0 {
		if _, err := d.step("Backup", nil, "backup "+d.version, nil, nil, backupLine); err != nil {
			return d.failed("Backup", err, "Without a backup null does not change the database. "+again)
		}
		if err := d.migrate(); err != nil {
			return err
		}
	}

	d.touched = true
	isLive := func() (bool, error) {
		st, err := d.settled()
		return st.Works(d.version), err
	}
	if _, err := d.step("Go live", nil, "activate "+d.version+" "+orNone(d.before.Live)+" "+orRunning(d.before.Stopped), nil, isLive, func(string) string { return "tried on the server, and then switched" }); err != nil {
		return d.failed("Go live", err, lastWords+" Correct the code, commit, and null deploy")
	}
	return nil
}

// counted counts what was sent of the upload.
type counted struct {
	file *os.File
	sent *atomic.Int64
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.file.Read(p)
	c.sent.Add(int64(n))
	if err != nil {
		c.file.Close()
	}
	return n, err
}

// backupLine also says if old ones of deploys were deleted for this one.
func backupLine(out string) string {
	text := firstLine("on the server, in backups/")(out)
	if n := strings.Count("\n"+out, "\ndeleted "); n > 0 {
		text += fmt.Sprintf(". %d old %s of deploys deleted", n, plural(n, "one", "ones"))
	}
	return text
}

// firstLine takes what the server says as the text of a step, or another text if it says
// nothing.
func firstLine(otherwise string) func(string) string {
	return func(out string) string {
		if lines := deploy.Lines(out); len(lines) > 0 {
			return lines[0]
		}
		return otherwise
	}
}

// step runs a command on the server and writes its line. During one that has no status of
// its own, the name of the step stands there.
func (s *session) step(name string, status func() string, command string, stdin func() io.Reader, isDone func() (bool, error), text func(out string) string) (out string, err error) {
	if err := s.login(); err != nil { // before the time and the moving line
		return "", err
	}
	begin := time.Now()
	busy := func() func() {
		if status != nil {
			return watch(s.out, status)
		}
		return during(s.out, strings.ToLower(name))
	}
	out, said, err := s.order(busy, command, stdin, isDone)
	if err != nil {
		return out, err
	}
	finished(s.out, name, text(out), begin).write(s.out)
	for _, line := range deploy.Lines(said) { // such as that the old version had to be killed
		s.warn(line)
	}
	return out, nil
}

// askAboutMore asks the person again if the server lacks migrations that they have not seen.
// Those of the job queue come with its package, and are only named.
func (d *deployment) askAboutMore() error {
	all, err := d.repo.Migrations(d.ctx, d.commit)
	if err != nil {
		return err
	}
	var more, queue []string
	for _, name := range deploy.Without(d.pending, d.shown) {
		if slices.Contains(all, name) {
			more = append(more, name)
		} else {
			queue = append(queue, name)
		}
	}
	if len(queue) > 0 {
		finding{mark: fine, what: "Migrations", text: "also of the job queue: " + strings.Join(few(queue, 8), ", ")}.write(d.out)
	}
	if len(d.pending) == 0 && len(d.shown) > 0 {
		finding{mark: fine, what: "Migrations", text: "the database has them already, from an earlier try"}.write(d.out)
	}
	if len(more) == 0 {
		return nil
	}
	fmt.Fprintf(d.out, "\nThe database also needs %d %s, which null could not know before:\n", len(more), plural(len(more), "migration", "migrations"))
	if err := d.listMigrations(more); err != nil {
		return err
	}
	if d.unattended {
		return errors.New("a person has to agree to these migrations, so the version that runs stays: null deploy, in a terminal")
	}
	d.logout() // it would end by itself while the person reads
	err = d.confirm("apply them too, after a backup. The server then needs your passphrase again")
	if errors.Is(err, errStopped) {
		return errors.New("stopped. The new version stays on the server beside the live one, and this deploy has changed nothing else")
	}
	return err
}

// unchanged makes sure that the live version is still the one that the person has seen. The
// new one may be live too: a repeated command finds it so.
func (d *deployment) unchanged() error {
	st, err := d.state(d.ctx)
	if err != nil {
		return err
	}
	if err := stoppedSince(d.before, st); err != nil {
		return err
	}
	if st.Live != d.before.Live && st.Live != d.version {
		return &changed{fmt.Sprintf("somebody else has deployed in the meantime: %s is live now, and you have agreed to replace %s", orNothing(st.Live), orNothing(d.before.Live))}
	}
	return nil
}

// orNone is how remote.sh calls it that no version is live.
func orNone(version string) string {
	if version == "" {
		return "none"
	}
	return version
}

// orRunning is how remote.sh calls it that nobody has stopped the app.
func orRunning(since string) string {
	if since == "" {
		return "running"
	}
	return since
}

// shellWord quotes a path for a command that a person copies, if it has to be.
func shellWord(path string) string {
	if strings.ContainsFunc(path, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("/._-", r)
	}) {
		return server.ShellQuote(path)
	}
	return path
}

func orNothing(version string) string {
	if version == "" {
		return "nothing"
	}
	return version
}

func (d *deployment) migrate() error {
	d.touched = true
	n := len(d.pending)
	_, err := d.step("Migrate", nil, "migrate "+d.version, nil, nil, func(string) string {
		return fmt.Sprintf("%d %s applied", n, plural(n, "migration", "migrations"))
	})
	if err == nil {
		d.database = "The database was changed: " + strings.Join(few(d.pending, 8), ", ") + "."
		if d.before.Live != "" {
			d.database += " The version before works with that, unless a line \"-- safe:\" was wrong."
		}
		return nil
	}
	todo := "Look at null status, and then null deploy again"
	if d.unanswered {
		// Not even the list of missing migrations tells: while one runs, it is still missing.
		d.database = "Whether the database has changed is not known, and the server may still be working on it.\n" +
			"Do not change the files of these migrations: " + strings.Join(few(d.pending, 8), ", ") + "."
		todo = "null status shows what is live, but not this. null deploy of the same commit does: it waits until the server has finished, and then sees what is missing"
	}
	// This text comes from the step itself, under the lock, so nothing runs any more. Each
	// migration is applied completely or not at all, so what is missing says it.
	if failedWith(err, 1, "the migration failed") {
		left, askErr := d.ask()
		applied := deploy.Without(d.pending, left)
		switch {
		case askErr != nil:
			d.database = "Whether the database has changed is not known, because the server does not say which migrations are missing."
			todo = "Do not change the files of the migrations yet. null deploy shows before its question which ones are missing"
		case len(applied) > 0:
			d.database = "The database was changed, up to the migration that failed: " + strings.Join(few(applied, 8), ", ") + "."
			todo = "Correct the migration that failed, commit, and null deploy. It was not applied, so its file may be changed"
		default:
			d.database = "The database was not changed."
			todo = "Correct the migration that failed, commit, and null deploy. It was not applied, so its file may be changed"
		}
	}
	return d.failed("Migrate", err, todo)
}

// failed says where a deploy has stopped, what the server said, what is live, what happened
// to the database, and what to do. todo is for the case that the server has said that the
// step failed; the others have the same answer for each step.
func (d *deployment) failed(step string, err error, todo string) error {
	if d.ctx.Err() != nil {
		d.interrupted()
		return err
	}
	switch {
	case d.unanswered && step == "Migrate": // todo says it
	case isChanged(err):
		todo = "Talk to them, and look at null status. Then null deploy, if you still want it"
	case d.unanswered:
		todo = "The server may still be working on this step. Look at null status, and then null deploy again: it goes on from there"
	case isBusy(err):
		todo = "Wait until null status shows only one version, and then null deploy again"
	case !isRefusedOrFailed(err):
		todo = "This step was not done. When the reason is solved: null deploy"
	case failedWith(err, 2, "null setup changes both"):
		todo = "Run null setup, and then null deploy"
	case failedWith(err, 2, "this key may"):
		todo = "The scripts on the server are older than this null: null setup brings them up to date. Then null deploy"
	}
	return fmt.Errorf("%s: %w\n\n%s\n%s\n%s", step, err, d.liveNow(err, d.before.Live), d.database, todo)
}

// liveNow says what runs after a failure. Only the server knows, so it is asked.
func (s *session) liveNow(err error, before string) string {
	if nothingRuns(err) && !failedWith(err, 3, staysStopped) && before == "" {
		return "Nothing runs, as the server says above. No version was live before."
	}
	if nothingRuns(err) && !failedWith(err, 3, staysStopped) {
		return "At that moment nothing ran on the server, as it says above. null status shows whether the app has started since."
	}
	st, stateErr := s.state(s.ctx)
	switch {
	case stateErr == nil && st.Stopped != "" && !st.Running:
		return "The app is stopped. null restart starts " + st.Live + "."
	case stateErr != nil:
		return "What is live is not known, because the server does not answer now. Before, it was " + orNothing(before) + "; null status shows it when the server is back."
	case len(st.AlsoRunning) > 0:
		return "At this moment " + orNothing(st.Live) + " is live, and " + strings.Join(st.AlsoRunning, ", ") + " runs beside it: the server may still be switching. null status shows how it ends."
	case !st.Running && st.Live == "":
		return "No version is live."
	case !st.Running:
		return "Live is " + st.Live + ", but it does not run at this moment. null status shows whether it has started since."
	case st.Live == before:
		return "Live is still " + st.Live + "."
	}
	return "Live is now " + st.Live + "."
}

// interrupted is the last word after Ctrl+C.
func (d *deployment) interrupted() {
	fmt.Fprintln(d.out)
	if d.touched {
		d.warn("If the server has begun this step, it finishes it. null status shows what is live, and null deploy goes on from there. " + d.database)
		return
	}
	d.warn("This deploy has changed nothing that is live. " + d.database)
}
