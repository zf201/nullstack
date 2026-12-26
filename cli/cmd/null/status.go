package main

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zf201/nullstack/cli/internal/deploy"
)

func statusCommand(args []string, stdout, stderr io.Writer) int {
	asJSON := slices.Contains(args, "--json")
	well, problem := true, stderr
	var said strings.Builder
	if asJSON {
		problem = io.MultiWriter(stderr, &said)
	}
	code := 0
	if i := slices.IndexFunc(args, func(arg string) bool { return arg != "--json" }); i >= 0 {
		code = refuse(problem, "status", args[i])
	} else {
		code = onServer("status", stdout, problem, false, func(c *serverCommand) (err error) {
			well, err = c.status(asJSON)
			return err
		})
	}
	if asJSON && code != 0 {
		// A program always gets an object, and can tell "not known" from "not well".
		_ = json.NewEncoder(stdout).Encode(map[string]string{"error": strings.TrimSpace(said.String())})
	}
	if code == 0 && !well {
		return 1
	}
	return code
}

// status reports whether all is well. It works without a person, so it asks nothing.
func (c *serverCommand) status(asJSON bool) (well bool, err error) {
	s, err := c.session()
	if err != nil {
		return false, err
	}
	defer s.close()
	done := func() {}
	if !asJSON {
		done = during(c.out, "asking the server")
	}
	st, err := s.state(c.ctx)
	problem, sight := "", deploy.Shown
	crash := ""
	if err == nil && st.Live != "" {
		sight, problem = s.visit(st.Live, 0)
		problem = explained(problem, sight, st)
		if !st.Running && st.Stopped == "" && !asJSON {
			crash = s.lastError()
		}
	}
	done()
	if err != nil {
		return false, err
	}
	if c.ctx.Err() != nil {
		return false, c.ctx.Err()
	}
	// Stopped by a person is not wrong: they know it.
	runs := st.Running && sight == deploy.Shown
	if st.Stopped != "" {
		runs = !st.Running && sight == deploy.Closed
	}
	well = st.Live != "" && runs && st.App != nil && st.App.Database == "ok" && st.App.BackupProblem == "" && len(st.MissingTables) == 0
	if asJSON {
		return well, json.NewEncoder(c.out).Encode(struct {
			Error          string `json:"error"` // always empty here
			Address        string `json:"address"`
			AddressProblem string `json:"addressProblem"` // empty if it shows the live version
			deploy.State
		}{"", s.target.Address, problem, st})
	}
	s.table(st, sight, problem, crash)
	return well, nil
}

// table shows the state to people.
func (s *session) table(st deploy.State, sight deploy.Sight, addressProblem, crash string) {
	row := func(m mark, what, text, fix string) { finding{mark: m, what: what, text: text, fix: fix}.write(s.out) }
	if st.Live == "" {
		row(unchecked, "Version", "none is live yet", "null deploy")
		return
	}
	row(fine, "Version", s.describe(st.Live), "")
	if st.Stopped != "" && st.Running {
		row(problem, "App", "still runs, although a person has stopped it", "null stop again")
	} else if st.Stopped != "" {
		row(warn, "App", "stopped by a person since "+sinceWhen(st.Stopped), "null restart starts it")
	} else if st.Running {
		row(fine, "App", "runs for "+ago(time.Duration(st.UptimeSeconds)*time.Second)+", with "+megabytes(st.MemoryBytes)+" of memory", "")
	} else {
		row(problem, "App", "does not run"+crash, "null logs shows more; null restart starts it")
	}
	if len(st.AlsoRunning) > 0 {
		row(warn, "App", "also running: "+strings.Join(st.AlsoRunning, ", ")+". A deploy is under way, or one was broken off", "if it stays: null deploy again, or null rollback")
	}
	switch {
	case sight == deploy.Shown:
		row(fine, "Address", s.target.Address+" shows this version", "")
	case sight == deploy.Closed && st.Stopped != "":
		row(warn, "Address", s.target.Address+" says that it is closed for now", "")
	case sight == deploy.Starting && !st.Running: // the row above says why
		row(problem, "Address", s.target.Address+` shows "Starting, one moment.", because the app does not run`, "")
	default:
		row(problem, "Address", s.target.Address+" "+addressProblem, "null setup looks at the web server")
	}
	if why := needsSetup(st.Scripts, st.WebServerDiffers); why != "" {
		row(warn, "Server", sentence(why), "")
	}
	s.appRows(st, row)
	if st.Previous != "" {
		row(unchecked, "Before", s.describe(st.Previous), "")
	}
	row(unchecked, "Disk", megabytes(st.DiskBytes)+" in the folder of the app", "")
}

func (s *session) appRows(st deploy.State, row func(m mark, what, text, fix string)) {
	a := st.App
	switch {
	case a == nil:
		row(problem, "Database", "not known, because the app gives no status", "null logs may show why")
		return
	case a.Database != "ok":
		row(problem, "Database", a.Database, "null env shows which settings are missing; else ask the host")
	default:
		if len(st.MissingTables) > 0 {
			// Never null deploy: it would make empty tables.
			text := "it lacks tables that this version had: "
			if st.LostDatabase() {
				text = "it is empty, or not the one that this version had. It lacks the tables "
			}
			fix := "null restore brings them back from a backup. If it is the wrong database: null env set DATABASE_URL"
			if !st.LostDatabase() {
				// The last one comes last and apart: somebody in a hurry may only want the red line gone.
				fix = "null restore brings back a whole backup, without what is newer. For a few tables, better:\n" + onlyOneTable +
					".\nIf it is the wrong database: null env set DATABASE_URL" +
					"\n    Only if you know that nothing is missing, because somebody has deleted them on purpose:\n    delete the file tables in " + s.target.Folder + " on the server"
			}
			row(problem, "Database", text+strings.Join(few(st.MissingTables, 8), ", "), fix)
		} else if n := len(a.PendingMigrations); n > 0 {
			row(warn, "Database", fmt.Sprintf("answers, but lacks %d %s of the live version: %s", n, plural(n, "migration", "migrations"), strings.Join(few(a.PendingMigrations, 8), ", ")), "null deploy")
		} else {
			row(fine, "Database", "answers, and has all migrations", "")
		}
		if a.FailedJobs24h > 0 {
			row(warn, "Jobs", fmt.Sprintf("%d failed in the last 24 hours; some of them will be tried again", a.FailedJobs24h), "null logs --errors")
		} else {
			row(fine, "Jobs", "none failed in the last 24 hours", "")
		}
	}
	switch {
	case a.BackupProblem != "":
		row(problem, "Backup", a.BackupProblem, "")
	case a.LastBackup != nil && len(st.MissingTables) > 0: // it may be from after the loss
		row(unchecked, "Backup", "the last one is "+ago(time.Since(*a.LastBackup))+" old, but nobody has looked at what is in it", "null backup verify shows its tables and rows")
	case a.LastBackup != nil:
		row(fine, "Backup", "the last one is "+ago(time.Since(*a.LastBackup))+" old", "")
	default:
		row(unchecked, "Backup", "the app makes none", "")
	}
}

// ---- Logs ----

const (
	fewLines  = 100
	mostLines = 5000 // that remote.sh gives
)

func logsCommand(args []string, stdout, stderr io.Writer) int {
	l := logReader{lines: fewLines, stderr: stderr}
	for i, arg := range args {
		switch {
		case arg == "--errors":
			l.onlyErrors = true
		case arg == "--follow":
			l.follow = true
		default:
			n, err := strconv.Atoi(arg)
			if err != nil || slices.ContainsFunc(args[:i], func(a string) bool { return !strings.HasPrefix(a, "-") }) {
				return refuse(stderr, "logs", arg)
			}
			if n < 1 || n > mostLines {
				complain(stderr, fmt.Sprintf("null logs shows between 1 and %d lines", mostLines))
				return 2
			}
			l.lines = n
		}
	}
	return onServer("logs", stdout, stderr, false, func(c *serverCommand) error {
		s, err := c.session()
		if err != nil {
			return err
		}
		defer s.close()
		l.session = s
		err = l.run()
		if l.follow && c.ctx.Err() != nil {
			return nil // the usual end
		}
		return err
	})
}

// logReader shows the log of the app. Its lines have text of visitors, so nothing in them
// may steer the terminal.
type logReader struct {
	*session
	stderr     io.Writer
	lines      int
	onlyErrors bool
	follow     bool
	day        string // that was shown last
}

func (l *logReader) run() error {
	n := l.lines
	if l.onlyErrors {
		n = mostLines // the errors are somewhere in it
	}
	if l.follow {
		// Without a shared login, each look would log in again.
		if err := l.reader.Open(l.ctx, false, deployIdle); err != nil {
			return l.keyProblem(err)
		}
	}
	before, crashes, err := l.fetch(max(n, l.lines))
	if err != nil {
		return l.keyProblem(err)
	}
	shown := l.wanted(before)
	l.write(shown[max(0, len(shown)-l.lines):])
	l.writeCrashes(crashes)
	if !l.follow {
		if len(shown) == 0 && len(crashes) == 0 {
			fmt.Fprintln(l.stderr, "there is nothing to show")
		}
		return nil
	}
	for lost := false; ; {
		if err := l.sleep(pause); err != nil {
			return err
		}
		if !l.reader.IsOpen() {
			l.reader.Close()
			_ = l.reader.Open(l.ctx, false, deployIdle) // the next look says whether it worked
		}
		now, crashesNow, err := l.fetch(500)
		var lines []string
		if err == nil && len(now) > 0 {
			var found bool
			if lines, found = deploy.Newer(before, now); !found {
				if now, crashesNow, err = l.fetch(mostLines); err == nil {
					if lines, found = deploy.Newer(before, now); !found {
						fmt.Fprintln(l.stderr, "some lines are missing here: more was written than null can ask for at once")
					}
				}
			}
		}
		if isLost(err) {
			if !lost {
				lost = true
				fmt.Fprintln(l.stderr, "the connection broke, trying again until Ctrl+C")
			}
			continue
		}
		if err != nil {
			return err
		}
		lost = false
		if len(now) > 0 {
			before = now
		}
		l.write(l.wanted(lines))
		fresh, _ := deploy.Newer(crashes, crashesNow)
		if len(crashesNow) > 0 {
			crashes = crashesNow
			l.writeCrashes(fresh)
		}
	}
}

// fetch returns the end of the log, and of what the app wrote to standard error.
func (l *logReader) fetch(n int) (lines, crashes []string, err error) {
	out, said, err := l.reader.Ask(l.ctx, nil, "logs "+strconv.Itoa(n))
	if err != nil {
		return nil, nil, err
	}
	for line := range strings.Lines(out) {
		lines = append(lines, strings.TrimRight(line, "\r\n"))
	}
	crashes = deploy.Lines(said)
	if len(crashes) > 0 {
		crashes = crashes[1:] // the title that remote.sh gives them
	}
	return lines, crashes, nil
}

func (l *logReader) wanted(lines []string) []string {
	if !l.onlyErrors {
		return lines
	}
	return slices.DeleteFunc(slices.Clone(lines), func(line string) bool { return !isError(line) })
}

// isError finds the lines about something that went wrong in the app: errors, requests that
// it answered with 500 or more, and what is no line of its log at all, such as a panic.
func isError(line string) bool {
	e, ok := readEntry(line)
	if !ok {
		return strings.TrimSpace(line) != "" && !json.Valid([]byte(line))
	}
	status := ""
	if e.message == "request" {
		for _, v := range e.values {
			if v.name == "status" && httpStatus.MatchString(v.text) {
				status = v.text
				break
			}
		}
	}
	return strings.HasPrefix(e.level, "ERROR") || strings.HasPrefix(status, "5")
}

func (l *logReader) write(lines []string) {
	c, ok := l.out.(*console)
	person := ok && c.person
	var out strings.Builder
	for _, line := range lines {
		e, ok := readEntry(line)
		if !person {
			out.WriteString(visible(line) + "\n")
			continue
		}
		margin := "\n" + strings.Repeat(" ", len(time.TimeOnly)+2)
		if !ok { // not from the log of the app, so it must not look like an entry
			out.WriteString(margin[1:] + paint(l.out, faint, "│ ") + oneLine(line) + "\n")
			continue
		}
		at := e.at.Local()
		if day := at.Format(time.DateOnly); day != l.day {
			l.day = day
			out.WriteString(paint(l.out, bold, day) + "\n")
		}
		out.WriteString(paint(l.out, faint, at.Format(time.TimeOnly)) + "  " + strings.ReplaceAll(e.write(l.out), "\n", margin) + "\n")
	}
	if out.Len() > 0 {
		_, _ = io.WriteString(l.out, out.String())
	}
}

// writeCrashes shows what cannot be in the log. It goes to standard error, so that a pipe
// gets only lines of the log.
func (l *logReader) writeCrashes(lines []string) {
	if len(lines) == 0 {
		return
	}
	fmt.Fprintln(l.stderr, "\nThe app also wrote this to standard error, such as before it ended:")
	for _, line := range lines {
		fmt.Fprintln(l.stderr, line)
	}
}
