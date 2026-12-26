// Command app stands in for the app of a project in the tests of the server's scripts. It
// has the same commands, a file in place of the database, and can be broken in many ways.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// Set with -ldflags "-X main.version=... -X main.broken=...".
var version, broken = "dev", ""

// migrations has the names of those of this version, with spaces between them. Without it
// each version has one, with its own name. The tests of null deploy change this line.
var migrations = ""

// onlyOnTrial is a setting with which a version passes the trial, but ends when it has jobs.
var onlyOnTrial bool

const database = "database.txt" // its lines are the applied migrations

func main() {
	args := strings.Join(os.Args[1:], " ")
	switch {
	case args == "check":
		if broken == "check" {
			fail("SMTP_URL is required")
		}
		settings()
	case args == "migrate --status":
		for _, name := range pending() {
			fmt.Println(name)
		}
	case args == "migrate":
		if broken == "migrate" {
			fail("migration 2 failed, nothing of it was applied")
		}
		if broken == "rename-and-fail" { // the first of two migrations stays
			content, _ := os.ReadFile("tables-of-test")
			os.WriteFile("tables-of-test", []byte(strings.Replace(string(content), "customers", "clients", 1)), 0o600)
			fail("migration 2 failed, nothing of it was applied")
		}
		if broken == "slow-migrate" { // writes before and after a test cuts the connection
			fmt.Println("begin")
			time.Sleep(3 * time.Second)
			fmt.Println("end")
		}
		if broken == "held-migrate" { // works until a test removes the file
			for _, err := os.Stat("hold"); err == nil; _, err = os.Stat("hold") {
				time.Sleep(50 * time.Millisecond)
			}
		}
		if migrations != "" {
			migrateOneByOne()
			return
		}
		if err := os.WriteFile(database, []byte(version+"\n"), 0o600); err != nil {
			fail(err.Error())
		}
		fmt.Println("applied: " + version)
	case args == "status --json" && isFile("database-is-silent"):
		fmt.Println(`{"version":"` + version + `","database":"nothing answers","pendingMigrations":[],"failedJobs24h":0,"tables":null,"lastBackup":null,"backupProblem":""}`)
	case args == "status --json":
		json.NewEncoder(os.Stdout).Encode(map[string]any{"version": version, "pendingMigrations": pending(),
			"failedJobs24h": 0, "tables": tables(), "lastBackup": lastBackup(), "backupProblem": "", "database": "ok"})
	case len(os.Args) == 4 && strings.HasPrefix(args, "backup --deploy "):
		backup(os.Args[3])
	case args == "serve":
		serve(true)
	case args == "serve --no-jobs":
		serve(false)
	default:
		fmt.Fprintln(os.Stderr, "usage: app <command>")
		os.Exit(2)
	}
}

// lastBackup is a time only for the tests that make the file has-backups.
func lastBackup() any {
	if isFile("has-backups") {
		return time.Now().Add(-14 * time.Minute)
	}
	return nil
}

func isFile(name string) bool { _, err := os.Stat(name); return err == nil }

func fail(problem string) {
	fmt.Fprintln(os.Stderr, problem)
	os.Exit(1)
}

func settings() (port, secret string) {
	values := map[string]string{}
	content, err := os.ReadFile(".env")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		fail(err.Error())
	}
	for line := range strings.Lines(string(content)) {
		if name, value, ok := strings.Cut(line, "="); ok {
			values[strings.TrimSpace(name)] = strings.Trim(strings.TrimSpace(value), `"'`)
		}
	}
	for _, name := range []string{"PORT", "PROXY_SECRET", "LOG_FILE"} {
		if v, ok := os.LookupEnv(name); ok {
			values[name] = v
		}
	}
	onlyOnTrial = values["SMTP_URL"] == "smtp://only-on-trial"
	if len(values["PROXY_SECRET"]) < 32 {
		fail("PROXY_SECRET must have at least 32 characters")
	}
	if strings.Contains(values["SMTP_URL"], "unusable") {
		fail("SMTP_URL is not an address")
	}
	// What PHP or a caller leaves in the environment must not reach the app.
	for _, v := range os.Environ() {
		if name, _, _ := strings.Cut(v, "="); !slices.Contains([]string{"PATH", "HOME", "LC_ALL", "LOG_FILE", "PORT", "PWD", "SHLVL", "OLDPWD", "_"}, name) {
			fail("unexpected variable " + name)
		}
	}
	if file := values["LOG_FILE"]; file != "" {
		log, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			fail(err.Error())
		}
		os.Stdout = log
	}
	return values["PORT"], values["PROXY_SECRET"]
}

func migrateOneByOne() {
	for i, name := range pending() {
		if broken == "second-migration" && i == 1 {
			fail(name + " failed, nothing of it was applied")
		}
		file, err := os.OpenFile(database, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			fail(err.Error())
		}
		fmt.Fprintln(file, name)
		file.Close()
		fmt.Println("applied: " + name)
	}
}

func pending() []string {
	if migrations != "" {
		content, _ := os.ReadFile(database)
		return slices.DeleteFunc(strings.Fields(migrations), func(name string) bool { return strings.Contains(string(content), name) })
	}
	if content, _ := os.ReadFile(database); strings.Contains(string(content), version) {
		return []string{}
	}
	return []string{version}
}

// tables are those that a test has written into a file, or two.
func tables() []string {
	content, err := os.ReadFile("tables-of-test")
	if err != nil {
		return []string{"customers", "goose_db_version"}
	}
	return append([]string{}, strings.Fields(string(content))...)
}

func backup(folder string) {
	if broken == "backup" {
		fail("pg_dump failed")
	}
	name := filepath.Join(folder, time.Now().UTC().Format("20060102-150405")+"-"+version+".dump")
	content := strings.Repeat("x", 1<<20)
	if broken == "empty-backup" {
		content = ""
	}
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		os.Remove(name)
		fail(err.Error())
	}
}

func serve(jobs bool) {
	port, secret := settings()
	if _, err := os.Stat("database-is-down"); err == nil && jobs { // so that it works on trial
		fail("the database does not answer")
	}
	if onlyOnTrial && jobs {
		fail("the mail server refuses the password")
	}
	switch {
	case broken == "crash", broken == "crash-jobs-at-once" && jobs:
		fail("\x1b[31mcannot start")
	case broken == "crash-later", broken == "crash-jobs" && jobs:
		time.AfterFunc(3*time.Second, func() { fail("crashed later") })
	}
	var asked atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		answer := version
		switch broken {
		case "stutter": // one slow answer
			if asked.Add(1) == 2 {
				time.Sleep(3 * time.Second)
			}
		case "unhealthy":
			http.Error(w, "not healthy", http.StatusServiceUnavailable)
			return
		case "wrong-version":
			answer = "20200101-000000-0000000"
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "version": answer})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		given := r.Header.Values("X-Proxy-Secret")
		if len(given) == 0 || given[len(given)-1] != secret {
			http.Error(w, "This app only answers through its web server.", http.StatusForbidden)
			return
		}
		if broken == "private" {
			http.Error(w, "nobody may see this", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/slow" {
			time.Sleep(time.Second)
		}
		json.NewEncoder(w).Encode(map[string]any{"version": version, "path": r.URL.Path, "query": r.URL.RawQuery,
			"forwardedFor": r.Header.Values("X-Forwarded-For"), "secrets": len(given)})
	})

	if strings.HasPrefix(broken, "slow-start") {
		time.Sleep(4 * time.Second)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) (err error) {
		if e := c.Control(func(fd uintptr) { err = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, 0xf, 1) }); e != nil { // SO_REUSEPORT on Linux
			return e
		}
		return err
	}}
	listener, err := lc.Listen(ctx, "tcp", "127.0.0.1:"+port)
	if err != nil {
		fail(err.Error())
	}
	if broken == "slow-start-silent" {
		fmt.Println("ready, but not in the usual words")
	} else {
		fmt.Printf(`{"msg":"listening","version":%q,"jobs":%t}`+"\n", version, jobs)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(listener)
	<-ctx.Done()
	end, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	srv.Shutdown(end)
	if broken == "hang" {
		select {}
	}
}
