package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zf201/nullstack/cli/internal/server/servertest"
)

// fetchDev adds the commands of a real project that null restore calls to the stand-in. The
// backup of a test lies in the file "plain" of the project, and is good unless "damaged"
// is there.
const fetchDev = `case "backup":
		if os.Args[2] == "list" {
			fmt.Println("daily/shop-127.0.0.1-20260131T030000Z-v1.dump.age   3 KB   2 h old")
			fmt.Fprintln(os.Stderr, "✗ the newest backup is too old")
			os.Exit(1)
		}
		plain, err := os.ReadFile("plain")
		if err != nil {
			fmt.Fprintln(os.Stderr, "✗ was made for another key than the private key here")
			os.Exit(1)
		}
		if _, err := os.Stat("damaged"); err == nil && os.Rename("damaged", "damaged-next") == nil {
			// The first look finds nothing.
		} else if _, err := os.Stat("damaged-next"); err == nil {
			os.Stdout.Write(plain[:len(plain)/2])
			fmt.Fprintln(os.Stderr, "✗ the backup is damaged")
			os.Exit(1)
		}
		os.Stdout.Write(plain)
	case "fail":`

func address(port, database string) string {
	return "postgres://ana:s%2Fc%40ret@127.0.0.1:" + port + "/" + database + "?sslmode=disable"
}

func TestRestore(t *testing.T) {
	s := newShop(t)
	write(t, s.root, "cmd/dev/main.go", strings.Replace(fakeDev, `case "fail":`, fetchDev, 1))
	const port = "5433"
	query := s.Postgres("postgres:17-alpine", port)
	query("postgres", `CREATE ROLE ana LOGIN PASSWORD 's/c@ret'`)
	for _, name := range []string{"shop", "next", "third", "used", "fourth", "fifth", "sixth"} {
		query("postgres", "CREATE DATABASE "+name+" OWNER ana")
	}
	asAna := func(database, sql string) { query(database, "SET ROLE ana; "+sql) }
	asAna("shop", `CREATE TABLE goose_db_version (id int); INSERT INTO goose_db_version VALUES (0), (1);
		CREATE TABLE customers AS SELECT i AS id, 'č' || i AS name FROM generate_series(1, 5000) AS i; CREATE TABLE river_job AS SELECT 7 AS id;
		CREATE TYPE color AS ENUM ('red')`)
	asAna("used", "CREATE VIEW v AS SELECT 1")
	query("shop", "CREATE EXTENSION pg_trgm")
	query("next", "CREATE EXTENSION pg_trgm") // that belongs to the host, so the database counts as empty

	s.ends(s.terminal("restore", "backups/a.dump"), 1, "o version is live")
	live := "20270101-120000-abcdef1"
	s.GoLive(appFolder, live, "")
	s.Shell(`sed -i "s|^DATABASE_URL=.*|DATABASE_URL=$1|" apps/shop/.env`, address(port, "shop"))
	dump := "20260131T140731Z-v1.dump"
	s.Shell(`mkdir -p apps/shop/backups; PGPASSWORD=root-secret pg_dump -Fc -h 127.0.0.1 -p `+port+` -U postgres shop > "apps/shop/backups/$1"`, dump)
	write(t, s.root, "plain", s.Shell(`cat "apps/shop/backups/$1"`, dump))
	asAna("shop", "INSERT INTO customers VALUES (5001, 'entered since')")
	inStorage := "daily/shop-127.0.0.1-20260131T030000Z-v1.dump.age"

	running := func() string { return s.Shell(`pgrep -xf './app serve' || true`) }
	pid := running()
	env := s.Shell(`cat apps/shop/.env`)
	untouched := func(what string) {
		t.Helper()
		if running() != pid || s.Shell(`cat apps/shop/.env`) != env || query("shop", "SELECT count(*) FROM customers") != "5001" {
			t.Errorf("%s: something has changed", what)
		}
	}

	t.Log("the list, also without a person")
	code, stdout, stderr := finish(t, s.null("restore"))
	s.Shell(`cd apps/shop/backups && cp -p "$1" 20260131T140731Z-v1.by-hand.dump`, dump)
	code, stdout, stderr = finish(t, s.null("restore"))
	for _, text := range []string{inStorage, "! the newest backup is too old", "backups/" + dump + " ", "less than a minute old, of a deploy", "20260131T140731Z-v1.by-hand.dump ", "less than a minute old, made by a person: nothing deletes it"} {
		if !strings.Contains(stdout, text) {
			t.Errorf("the list has no %q", text)
		}
	}
	if code != 0 {
		t.Errorf("restore = %d, %s\n%s", code, stderr, stdout)
	}

	t.Log("what cannot be restored")
	for name, says := range map[string]string{
		"backups/other.dump":     "here is no backups/other.dump",
		"../.env":                "not the name of a backup",
		"backups/../../x.dump":   "not the name of a backup",
		"daily/$(id)-x.dump.age": "not the name of a backup",
	} {
		s.ends(s.terminal("restore", name), 1, says)
	}
	os.Rename(filepath.Join(s.root, "plain"), filepath.Join(s.root, "hidden"))
	s.ends(s.terminal("restore", inStorage), 1, "he backup cannot be read", "another key")
	os.Rename(filepath.Join(s.root, "hidden"), filepath.Join(s.root, "plain"))
	untouched("a backup that is not there")

	t.Log("databases that do not fit")
	session := s.terminal("restore", inStorage)
	session.Expect("null backup verify " + inStorage)
	session.Expect("What people have entered since then is not in it")
	session.Expect("The database of the app still has 5001 customers")
	session.Expect("Only one table is gone")
	session.Expect("If somebody has broken in")
	session.Expect("leads to 127.0.0.1:" + port)
	for _, c := range [][2]string{
		{"mysql://a", "must start with postgres://"},
		{strings.Replace(address(port, "next"), "s%2Fc", "wrong", 1), "It does not accept the password"},
		{address(port, "nowhere"), "There is no database with the name"},
		{"postgres://postgres:root-secret@127.0.0.1:" + port + "/next", "superuser"},
		{address(port, "postgres"), "may not make tables"},
		{address(port, "used"), "not empty"},
		{address(port, "shop"), "This is the database that the app has now"},
	} {
		session.Answer("Address of the new database:", c[0])
		session.Expect(c[1])
	}
	session.Expect("It has 5001 customers")
	session.Expect("psql -h 127.0.0.1 -p " + port + " -U ana -d shop -c 'DO ")
	session.Answer("Address of the new database:", address(port, "next"))
	session.Answer("Type shop to ", "yes")
	s.ends(session, 1, "nothing was changed")
	untouched("a person who does not agree")
	if out := session.Output(); strings.Contains(out, "c%40ret") || strings.Contains(out, "c@ret") || strings.Contains(out, "root-secret") {
		t.Error("an address is on the screen")
	}

	answer := func(database, name string, more ...string) (session interface {
		End() int
		Output() string
	}) {
		t.Helper()
		p := s.terminal(append([]string{"restore", name}, more...)...)
		p.Answer("Address of the new database:", address(port, database))
		p.Answer("Type shop to ", "shop")
		return p
	}

	t.Log("a backup that is that is cut off: all or nothing")
	write(t, s.root, "damaged", "")
	got := answer("next", inStorage)
	if code := got.End(); code != 1 || !strings.Contains(got.Output(), "the backup is damaged") || !strings.Contains(got.Output(), "To start it with that: null restart") || !strings.Contains(got.Output(), "still empty") {
		t.Errorf("exit code %d\n%s", code, got.Output())
	}
	os.Remove(filepath.Join(s.root, "damaged-next"))
	if running() != "" || s.Shell(`cat apps/shop/.env`) != env || query("next", "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'") != "0" {
		t.Error("it runs, or something was changed")
	}

	t.Log("what is in a backup on the server, before anything is asked")
	asAna("fourth", "CREATE TABLE goose_db_version AS SELECT 1 AS id; CREATE TABLE customers (id int); CREATE TABLE river_job AS SELECT 7 AS id")
	s.Shell(`PGPASSWORD=root-secret pg_dump -Fc -h 127.0.0.1 -p ` + port + ` -U postgres fourth > apps/shop/backups/empty.dump`)
	asAna("fourth", "DROP TABLE goose_db_version, customers, river_job")
	for name, says := range map[string]string{dump: "5000 customers", "empty.dump": "no rows of people at all"} {
		p := s.terminal("restore", "backups/"+name)
		p.Expect(says)
		p.Answer("Address of the new database:", "")
		s.ends(p, 1, "nothing was changed")
	}

	t.Log("the host has made the schema of the backup")
	asAna("shop", `CREATE SCHEMA "my App"; CREATE TABLE "my App".t (id int)`)
	s.Shell(`PGPASSWORD=root-secret pg_dump -Fc -h 127.0.0.1 -p ` + port + ` -U postgres shop > apps/shop/backups/schema.dump`)
	asAna("shop", `DROP SCHEMA "my App" CASCADE`)
	asAna("next", `CREATE SCHEMA "my App"`)
	got = answer("next", "backups/schema.dump")
	if code := got.End(); code != 1 || !strings.Contains(got.Output(), "already exists") || !strings.Contains(got.Output(), `Delete the empty one in the new database, DROP SCHEMA "my App", and restore again`) {
		t.Errorf("exit code %d\n%s", code, got.Output())
	}
	asAna("next", `DROP SCHEMA "my App"`)

	t.Log("from the storage, while the app is stopped")
	got = answer("next", inStorage)
	if code := got.End(); code != 0 {
		t.Errorf("exit code %d", code)
	}
	t.Log(got.Output())
	for _, text := range []string{"✓ Stop", "✓ Load", "✓ Migrate", "✓ Settings", "✓ Start", "✓ Address", "5000  customers", "database-before-"} {
		if !strings.Contains(got.Output(), text) {
			t.Errorf("it does not say %q", text)
		}
	}
	if strings.Contains(got.Output(), "c%40ret") {
		t.Error("an address is on the screen")
	}
	want := strings.Replace(env, address(port, "shop"), address(port, "next"), 1)
	if s.Shell(`cat apps/shop/.env`) != want || s.Shell(`cat apps/shop/database-before-*; stat -c %a apps/shop/database-before-*`) != "DATABASE_URL="+address(port, "shop")+"\n600\n" {
		t.Error("the settings are not right")
	}
	if n := query("next", "SELECT (SELECT count(*) FROM customers) || ' ' || (SELECT count(*) FROM river_job)"); n != "5000 0" {
		t.Errorf("rows and jobs: %s", n)
	}
	if n := query("shop", "SELECT (SELECT count(*) FROM customers) || ' ' || (SELECT count(*) FROM river_job)"); n != "5001 1" {
		t.Errorf("the old database has %s", n)
	}
	if left := s.Shell(`ls -A apps/shop | grep -e htaccess-null -e stopped || true; ls apps/shop/tables`); left != "apps/shop/tables\n" {
		t.Errorf("in the folder of the app: %s", left)
	}
	if code, stdout, _ := finish(t, s.null("status")); code != 0 {
		t.Errorf("status = %d\n%s", code, stdout)
	}

	t.Log("setup of an app that is live does not ask for a deploy, and compares the versions of Postgres")
	write(t, s.root, "compose.yaml", "services:\n  postgres:\n    image: postgres:13-alpine\n")
	again := s.terminal("setup")
	again.Answer("Is this right?", "yes")
	again.Answer("Do all of this?", "yes")
	for _, name := range []string{"SMTP_URL", "BACKUP_ENDPOINT", "BACKUP_REGION", "BACKUP_BUCKET", "BACKUP_ACCESS_KEY", "BACKUP_SECRET_KEY"} {
		again.Answer(name+":", "") // later
	}
	if code := again.End(); code != 0 || !strings.Contains(again.Output(), live+" is live") || strings.Contains(again.Output(), "null deploy") || !strings.Contains(again.Output(), "image: postgres:17-alpine") {
		t.Errorf("setup: exit code %d\n%s", code, again.Output())
	}

	t.Log("from the server, with the jobs")
	got = answer("third", dump, "--keep-jobs")
	if code := got.End(); code != 0 || !strings.Contains(got.Output(), "may go out a second time") {
		t.Errorf("exit code %d\n%s", code, got.Output())
	}
	if n := query("third", "SELECT count(*) FROM river_job"); n != "1" {
		t.Errorf("%s jobs", n)
	}

	t.Log("steps that fail say how the app is")
	s.GoLive(appFolder, "20270102-120000-abcdef2", "migrate")
	env = s.Shell(`cat apps/shop/.env`)
	got = answer("fourth", dump)
	if code := got.End(); code != 1 || !strings.Contains(got.Output(), "Migrate: migration 2 failed") || !strings.Contains(got.Output(), "has its old database, which has not changed") || s.Shell(`cat apps/shop/.env`) != env || running() != "" {
		t.Errorf("exit code %d\n%s", code, got.Output())
	}
	env = s.Shell(`cat apps/shop/.env`)

	t.Log("a person who does not wait for the end: the server ends the loading, and null does not say what it does not know")
	s.Shell(`mkdir -p bin; printf '#!/bin/bash\n[[ "$*" != *single-transaction* ]] || { touch loading; cat > bin/content; sleep 12; pg_restore "$@" < bin/content; exit; }\nexec pg_restore "$@"\n' > bin/pg_restore; chmod 755 bin/pg_restore; echo BACKUP_PG_DUMP=$PWD/bin/pg_dump >> apps/shop/.env`)
	for _, name := range []string{dump, inStorage} {
		p := s.terminal("restore", name)
		p.Answer("Address of the new database:", address(port, "sixth"))
		p.Answer("Type shop to ", "shop")
		s.Shell(`until [ -e loading ]; do sleep .1; done; rm loading; sleep 1`)
		p.Press("\x03")
		if code := p.End(); code != 130 || strings.Contains(p.Output(), "still empty") || !strings.Contains(p.Output(), "does not know whether") {
			t.Errorf("%s: exit code %d\n%s", name, code, p.Output())
		}
		s.Shell(`flock -w 9 apps/shop/deploy.lock true`) // free before the slow one would have ended
		if left := s.Shell(`pgrep -af 'pg_restore|sleep 12' | grep -v pgrep || true`); left != "" {
			t.Errorf("%s: still running: %s", name, left)
		}
		time.Sleep(6 * time.Second)
		if n := query("sixth", "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'"); n != "0" {
			t.Errorf("%s: %s tables were loaded", name, n)
		}
	}

	t.Log("a backup that pg_restore cannot read is found before the app stops")
	s.Shell(`printf '#!/bin/bash\necho "pg_restore: error: unsupported version (1.16) in file header" >&2\nexit 1\n' > bin/pg_restore; bash apps/shop/remote.sh person; rm -f apps/shop/stopped; bash apps/shop/run.sh`)
	for _, name := range []string{dump, inStorage} {
		s.ends(s.terminal("restore", name), 1, "unsupported version (1.16)", "othing was changed")
	}
	if s.Shell(`ls apps/shop/stopped 2>/dev/null || true`) != "" {
		t.Error("the app was stopped")
	}
	s.Shell(`sed -i /^BACKUP_PG_DUMP/d apps/shop/.env; touch apps/shop/stopped`)

	restart := s.terminal("restart")
	restart.Answer("Start it now?", "yes")
	s.ends(restart, 0, "✓ Start")

	s.GoLive(appFolder, "20270103-120000-abcdef3", "")
	s.Shell(`echo SMTP_URL=smtp://only-on-trial >> apps/shop/.env`)
	got = answer("fifth", dump)
	if code := got.End(); code != 1 || !strings.Contains(got.Output(), "refuses the password") || !strings.Contains(got.Output(), "has the new database") || !strings.Contains(got.Output(), "database-before-") || running() != "" {
		t.Errorf("exit code %d\n%s", code, got.Output())
	}

	t.Log("a person who does not wait for the start")
	s.Shell(`sed -i /^SMTP_URL/d apps/shop/.env; cat apps/shop/.env > good`)
	s.GoLive(appFolder, "20270104-120000-abcdef4", "slow-start")
	p := s.terminal("restore", dump)
	p.Answer("Address of the new database:", address(port, "sixth"))
	p.Answer("Type shop to ", "shop")
	p.Expect("starting the app")
	time.Sleep(time.Second)
	p.Press("\x03")
	if code := p.End(); code != 130 || strings.Contains(p.Output(), "is not running") || !strings.Contains(p.Output(), "The server finishes the start alone") || !strings.Contains(p.Output(), "leave behind") {
		t.Errorf("exit code %d\n%s", code, p.Output())
	}
	s.Shell(`for i in {1..400}; do [ -e apps/shop/stopped ] || ! pgrep -xf './app serve' || exit 0; sleep .1; done; exit 1`)

	t.Log("the only database of the host, emptied: nothing speaks of old data")
	s.Shell(`flock -w 60 apps/shop/deploy.lock true`)
	query("sixth", emptySQL("ana")) // as the owner
	if n := query("sixth", "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'"); n != "0" {
		t.Fatalf("%s tables are left", n)
	}
	write(t, s.root, "damaged", "")
	p = s.terminal("restore", inStorage)
	p.Answer("Address of the new database:", address(port, "sixth"))
	p.Answer("Type shop to ", "shop")
	if code := p.End(); code != 1 || strings.Contains(p.Output(), "old database") || !strings.Contains(p.Output(), "null restart cannot bring it back") || !strings.Contains(p.Output(), "still empty") {
		t.Errorf("exit code %d\n%s", code, p.Output())
	}
}

func emptySQL(user string) string { return "SET ROLE " + user + "; " + emptyDatabase }

// The line for a host that gives only one database, for a user who owns the tables but
// neither the database nor, before Postgres 15, the schema public.
func TestEmptyDatabase(t *testing.T) {
	docs, err := os.ReadFile("../../../docs/backups.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(docs), emptyDatabase) {
		t.Error("docs/backups.md has another command to empty a database than null")
	}
	if strings.Contains(emptyDatabase, "'") {
		t.Error("it stands in single quotes of a shell")
	}
	s := servertest.Start(t)
	for port, image := range map[string]string{"5433": "postgres:13-alpine", "5434": "postgres:17-alpine"} {
		query := s.Postgres(image, port)
		query("postgres", `CREATE ROLE "an-A" LOGIN PASSWORD 'secret'`)
		query("postgres", "CREATE DATABASE shop")
		query("shop", `GRANT ALL ON SCHEMA public TO "an-A"; GRANT CREATE ON DATABASE shop TO "an-A"; CREATE EXTENSION pg_trgm;
			CREATE EXTENSION postgres_fdw; CREATE SERVER files FOREIGN DATA WRAPPER postgres_fdw; GRANT USAGE ON FOREIGN SERVER files TO "an-A"`)
		run := func(sql string) string {
			return s.Shell(`PGPASSWORD=secret psql -X -A -t -q -v ON_ERROR_STOP=1 -h 127.0.0.1 -p "$1" -U an-A -d shop -c "$2" 2>&1`, port, sql)
		}
		fill := `CREATE TYPE state AS ENUM ('a'); CREATE TABLE "Order" (id int GENERATED ALWAYS AS IDENTITY PRIMARY KEY, s state);
			CREATE TABLE lines (id serial, o int REFERENCES "Order"); CREATE VIEW v AS SELECT * FROM lines; CREATE MATERIALIZED VIEW m AS SELECT * FROM v;
			CREATE FUNCTION f(state) RETURNS int LANGUAGE sql AS 'SELECT 1'; CREATE SEQUENCE alone; CREATE DOMAIN d AS int; CREATE SCHEMA other; CREATE TABLE other.t (id d);
			CREATE TYPE pair AS (a int, b state); CREATE TABLE pairs (p pair); CREATE TYPE other.pair AS (a int); CREATE TYPE span AS RANGE (subtype = int);
			CREATE FOREIGN TABLE far (a text) SERVER files; CREATE FOREIGN TABLE other.far (a pair) SERVER files;
			CREATE TABLE parts (id int) PARTITION BY RANGE (id); CREATE TABLE part PARTITION OF parts DEFAULT`
		run(fill)
		for range 2 { // also if it is empty already
			run(emptyDatabase)
		}
		if left := query("shop", `SELECT (SELECT count(*) FROM pg_class WHERE relowner = '"an-A"'::regrole) + (SELECT count(*) FROM pg_type WHERE typowner = '"an-A"'::regrole)
			+ (SELECT count(*) FROM pg_proc WHERE proowner = '"an-A"'::regrole) + (SELECT count(*) FROM pg_namespace WHERE nspowner = '"an-A"'::regrole)`); left != "0" {
			t.Errorf("%s: %s things are left", image, left)
		}
		run(fill) // the rights are still there
	}
}
