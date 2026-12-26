package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/zf201/nullstack/cli/internal/remote"
)

// State is what remote.sh says about the app. The names are an agreement with it, and with
// the programs that read null status --json.
type State struct {
	App      *App     `json:"app"` // null if the live version does not answer the question
	Running  bool     `json:"running"`
	Live     string   `json:"live"`
	Previous string   `json:"previous"`
	Releases []string `json:"releases"`
	// AlsoRunning has the versions of other processes of the app. There are some during a
	// deploy, or after one that was killed.
	AlsoRunning   []string `json:"alsoRunning"`
	UptimeSeconds int64    `json:"uptimeSeconds"`
	MemoryBytes   int64    `json:"memoryBytes"`
	DiskBytes     int64    `json:"diskBytes"`
	// WebServerDiffers says that .htaccess has another PORT or PROXY_SECRET than .env. The
	// server then starts no version, because visitors would not reach it.
	WebServerDiffers bool   `json:"webServerDiffers"`
	Scripts          string `json:"scripts"` // of the server, see server.Scripts; older ones do not say it
	// Stopped is since when a person has stopped the app, or empty.
	Stopped string `json:"stopped"`
	// MissingTables are gone from the database since the last migration. Then its data is
	// lost, or DATABASE_URL leads to another one.
	MissingTables []string `json:"missingTables"`
}

// App is what the live version says about itself.
type App struct {
	Version           string     `json:"version"`
	Database          string     `json:"database"` // ok, or why not; then the next two say nothing
	PendingMigrations []string   `json:"pendingMigrations"`
	FailedJobs24h     int        `json:"failedJobs24h"`
	LastBackup        *time.Time `json:"lastBackup"`
	BackupProblem     string     `json:"backupProblem"`
}

// ParseState reads the answer to status. All texts in it are made printable.
func ParseState(answer string) (s State, err error) {
	if err := json.Unmarshal([]byte(answer), &s); err != nil {
		return s, errors.New("the server gave no answer that null understands; null setup brings its scripts up to date")
	}
	clean := func(list []string) []string {
		for i := range list {
			list[i] = remote.Printable(list[i])
		}
		return append([]string{}, list...) // never null in JSON
	}
	s.Live, s.Previous, s.Scripts = remote.Printable(s.Live), remote.Printable(s.Previous), remote.Printable(s.Scripts)
	s.Stopped = remote.Printable(s.Stopped)
	s.Releases, s.AlsoRunning, s.MissingTables = clean(s.Releases), clean(s.AlsoRunning), clean(s.MissingTables)
	if a := s.App; a != nil {
		a.Version, a.Database, a.BackupProblem = remote.Printable(a.Version), remote.Printable(a.Database), remote.Printable(a.BackupProblem)
		a.PendingMigrations = clean(a.PendingMigrations)
	}
	return s, nil
}

// LostDatabase reports whether the database is not the one that the live version had: not even
// its table of migrations is there.
func (s State) LostDatabase() bool {
	return s.Live != "" && slices.ContainsFunc(s.MissingTables, func(table string) bool {
		// With its schema in front, if that is not public. A name in quotes ends with one.
		return table == "goose_db_version" || strings.HasSuffix(table, ".goose_db_version")
	})
}

// Works reports whether exactly this version runs, and nothing beside it.
func (s State) Works(version string) bool {
	return s.Live == version && s.Running && len(s.AlsoRunning) == 0
}

// Lines are the lines of an answer, such as the names of migrations, printable.
func Lines(answer string) (lines []string) {
	for line := range strings.Lines(answer) {
		if line = strings.TrimSpace(remote.Printable(line)); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// Without returns what is in all and not in some.
func Without(all, some []string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(s string) bool { return slices.Contains(some, s) })
}

// Refusal is what an app says to a request without the right secret, see httpx/proxy.go in
// the template. A test compares them.
const Refusal = "only answers through its web server"

// ClosedPage is in the page of start.php while a person has stopped the app.
const ClosedPage = "<p>Closed for now"

// Sight is what a visitor of the address gets.
type Sight int

const (
	Shown     Sight = iota // the version
	Odd                    // the version, but its first page is not as it should be
	Elsewhere              // something that is neither the app nor the page of null: the web server may not be connected
	Closed                 // the page that a person has stopped the app
	Starting               // the page that the app starts: the web server does not reach it
	Broken                 // the web server is connected, but the app does not get through
)

// Visit asks the address of an app on a new connection, as a visitor would, and says why it
// does not show the version. client must not follow redirects.
func Visit(ctx context.Context, client *http.Client, address, version string) (Sight, string) {
	res, body, err := get(ctx, client, address+"/health")
	if err != nil {
		return Elsewhere, "does not answer: " + remote.Printable(err.Error())
	}
	var health struct {
		OK      bool
		Version string
	}
	_ = json.Unmarshal(body, &health)
	switch {
	case health.OK && health.Version == version:
		// /health is free, but all else needs the secret that .htaccess and .env share.
		res, body, err := get(ctx, client, address+"/")
		if err != nil {
			return Odd, "shows the version at /health, but / does not answer: " + remote.Printable(err.Error())
		}
		// Every answer of the app has this header, and that of a web server rarely.
		fromApp := res.Header.Get("Content-Security-Policy") != ""
		switch code := res.StatusCode; {
		case code == http.StatusForbidden && strings.Contains(string(body), Refusal):
			return Broken, "answers 403: the web server and the app do not have the same PROXY_SECRET"
		case code < 400, fromApp && (code == http.StatusUnauthorized || code == http.StatusForbidden):
			return Shown, ""
		default:
			return Odd, fmt.Sprintf("shows the version at /health, but / answers %d", code)
		}
	case health.OK && health.Version != "":
		return Broken, "shows version " + remote.Printable(health.Version) + ": the domain may lead to another server, or something in between keeps old answers"
	case res.StatusCode == http.StatusServiceUnavailable && strings.Contains(string(body), ClosedPage):
		return Closed, `shows "Closed for now", because a person has stopped the app`
	case res.StatusCode == http.StatusServiceUnavailable && strings.Contains(string(body), "<p>Starting"):
		return Starting, `shows "Starting, one moment.", because the web server does not reach the app`
	case res.Header.Get("Location") != "":
		return Elsewhere, "sends visitors on to " + remote.Printable(res.Header.Get("Location"))
	}
	return Elsewhere, fmt.Sprintf("answers %d, and not with the app", res.StatusCode)
}

func get(ctx context.Context, client *http.Client, address string) (*http.Response, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// The query keeps caches out of it.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s?null=%x", address, time.Now().UnixNano()), nil)
	if err != nil {
		return nil, nil, err
	}
	req.Close = true
	res, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	return res, body, err
}
