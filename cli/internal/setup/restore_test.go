package setup

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zf201/nullstack/cli/internal/server/servertest"
)

// The server has the programs of Postgres 17, whose pg_restore makes a setting that a
// database of 16 or older does not know: this is common on hosting accounts.
func TestRestoreSteps(t *testing.T) {
	r := newRig(t, "/home/site/apps/shop")
	r.setup()
	const port = "5433"
	query := r.Postgres("postgres:13-alpine", port)
	query("postgres", "CREATE ROLE ana LOGIN PASSWORD 'secret'")
	at := func(database string) string { return "postgres://ana:secret@127.0.0.1:" + port + "/" + database }
	for _, name := range []string{"shop", "a", "b"} {
		query("postgres", "CREATE DATABASE "+name+" OWNER ana")
	}
	query("shop", `SET ROLE ana; CREATE TABLE goose_db_version (id int); INSERT INTO goose_db_version VALUES (0), (1); CREATE TABLE river_job (id int);
		CREATE TABLE customers AS SELECT i AS id, md5(i::text) AS name FROM generate_series(1, 50000) AS i; INSERT INTO customers VALUES (0, E'\\! touch /home/site/harm\nSET transaction_timeout = 0;')`)
	a := &Account{Conn: r.conn, Folder: r.base, Web: r.target.WebFolder}
	live := "20270101-120000-abcdef1"
	r.GoLive(r.base, live, "")
	ctx := t.Context()
	must(t, func() error { _, err := a.Set(ctx, "DATABASE_URL", at("shop")); return err }())
	dump := func(database, file string) {
		r.Shell(`mkdir -p apps/shop/backups; PGPASSWORD=secret pg_dump -Fc -h 127.0.0.1 -p `+port+` -U ana "$1" > "apps/shop/backups/$2"`, database, file)
	}
	dump("shop", "good.dump")
	dump("a", "empty.dump")
	good := r.Shell(`cat apps/shop/backups/good.dump`)
	tables := func(database string) string {
		return query(database, "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'")
	}

	if fit, err := a.TryDatabase(ctx, at("a")); err != nil || fit != (Fit{Older: true}) {
		t.Errorf("TryDatabase = %+v, %v; want that it fits", fit, err)
	}
	token, err := a.StopForRestore(ctx)
	if err != nil || token == "" {
		t.Fatal(token, err)
	}

	t.Log("a connection that breaks in the middle: nothing stays")
	for _, part := range []string{"", good[:1000], good[:len(good)*2/3]} {
		if got, err := a.Load(ctx, token, at("a"), "", strings.NewReader(part), false); err == nil || strings.Contains(err.Error(), "it is loaded") || !got.Empty {
			t.Errorf("%d bytes: %+v, %v; want an error, and that it is empty", len(part), got, err)
		}
		if n := tables("a"); n != "0" {
			t.Errorf("%d bytes: %s tables stay", len(part), n)
		}
	}
	broken, writer := io.Pipe()
	go func() {
		io.WriteString(writer, good[:len(good)/2])
		r.Root("pkill -9 -u site sshd-session || pkill -9 -u site sshd")
		writer.Close()
	}()
	if got, err := a.Load(ctx, token, at("a"), "", broken, false); err == nil || got.Empty {
		t.Errorf("a broken connection: %+v, %v", got, err)
	}
	r.Shell(`flock -w 20 apps/shop/deploy.lock true`)
	if n := tables("a"); n != "0" {
		t.Errorf("after a broken connection %s tables stay", n)
	}

	t.Log("what is no backup of this app")
	if _, err := a.Load(ctx, token, at("a"), "empty.dump", nil, false); err == nil || !strings.Contains(err.Error(), "no migrations") {
		t.Errorf("an empty backup: %v", err)
	}

	t.Log("what Postgres says, without the rows of people and without who and where")
	query("postgres", "CREATE DATABASE c OWNER ana")
	query("shop", `SET ROLE ana; CREATE DOMAIN age AS int; CREATE TABLE people (name text, age age); INSERT INTO people VALUES ('Zdenka Novak', 7)`)
	dump("shop", "strict.dump")
	r.Shell(`cat apps/shop/backups/strict.dump | pg_restore --file=- | sed 's/^Zdenka Novak\t7$/Zdenka Novak\tsecret-age/' > people.sql; mkdir -p bin
		printf '#!/bin/bash\n[ "$1" != --version ] || exec pg_restore --version\ncat people.sql\n' > bin/pg_restore; chmod 755 bin/pg_restore`)
	must(t, func() error { _, err := a.Set(ctx, "BACKUP_PG_DUMP", servertest.Home+"/bin/pg_dump"); return err }())
	if got, err := a.Load(ctx, token, at("c"), "strict.dump", nil, false); err == nil || !got.Empty || !strings.Contains(err.Error(), "invalid input syntax for type integer") || strings.Contains(err.Error(), "Zdenka") || strings.Contains(err.Error(), "secret-age") {
		t.Errorf("Load = %+v, %v", got, err)
	}
	must(t, func() error { _, err := a.Remove(ctx, "BACKUP_PG_DUMP"); return err }())
	query("shop", "DROP TABLE people; DROP DOMAIN age")

	t.Log("from the server")
	loaded, err := a.Load(ctx, token, at("a"), "good.dump", nil, false)
	if err != nil || len(loaded.Rows) != 1 || loaded.Rows[0] != "50001 customers" {
		t.Errorf("Load = %+v, %v; want the rows", loaded, err)
	}
	if a, b := query("a", "SELECT md5(string_agg(c::text, ',' ORDER BY id)) FROM customers AS c"), query("shop", "SELECT md5(string_agg(c::text, ',' ORDER BY id)) FROM customers AS c"); a != b {
		t.Error("the rows are not the same")
	}
	if got := r.Shell(`ls harm 2> /dev/null || true`); got != "" {
		t.Error("psql has run what is in a row")
	}
	if owner := query("a", "SELECT tableowner FROM pg_tables WHERE tablename = 'customers'"); owner != "ana" {
		t.Errorf("the tables belong to %s", owner)
	}

	t.Log("a pg_restore that does not protect psql, and one from before Postgres 17")
	r.Shell(`mkdir -p bin; printf '#!/bin/bash\n[ "$1" = --version ] || exec pg_restore "$@" | grep -v restrict\npg_restore --version\n' > bin/pg_restore; chmod 755 bin/pg_restore`)
	must(t, func() error { _, err := a.Set(ctx, "BACKUP_PG_DUMP", servertest.Home+"/bin/pg_dump"); return err }())
	if look, err := a.Look(ctx, "good.dump", nil); err != nil || look.Problem != "" || !look.Unsafe {
		t.Errorf("Look = %+v, %v; want that it is not safe", look, err)
	}
	if _, err := a.Load(ctx, token, at("b"), "good.dump", nil, false); err == nil || !strings.Contains(err.Error(), "too old") {
		t.Errorf("Load = %v; want that it is too old", err)
	}
	if n := tables("b"); n != "0" {
		t.Errorf("%s tables stay", n)
	}
	must(t, func() error { _, err := a.Remove(ctx, "BACKUP_PG_DUMP"); return err }())

	t.Log("the app was started in the meantime")
	must(t, a.Restart(ctx))
	for what, err := range map[string]error{
		"Load":        func() error { _, err := a.Load(ctx, token, at("b"), "good.dump", nil, false); return err }(),
		"Upgrade":     a.Upgrade(ctx, token, at("a")),
		"UseDatabase": func() error { _, err := a.UseDatabase(ctx, token, at("a")); return err }(),
	} {
		if err == nil || !strings.Contains(err.Error(), "somebody has started the app") {
			t.Errorf("%s = %v", what, err)
		}
	}
	if n := tables("b"); n != "0" || strings.Contains(r.Shell(`cat apps/shop/.env`), at("a")) {
		t.Error("something was changed")
	}
}

// The tables are where the address says, or in a schema with the name of the user.
func TestRestoreInAnotherSchema(t *testing.T) {
	r := newRig(t, "/home/site/apps/shop")
	r.setup()
	query := r.Postgres("postgres:17-alpine", "5433")
	query("postgres", "CREATE ROLE ana LOGIN PASSWORD 'secret'")
	query("postgres", "CREATE ROLE bor LOGIN PASSWORD 'secret'")
	for _, name := range []string{"shop", "a", "b", "c"} {
		query("postgres", "CREATE DATABASE "+name+" OWNER ana")
		query(name, "REVOKE ALL ON SCHEMA public FROM PUBLIC; ALTER SCHEMA public OWNER TO postgres")
	}
	query("postgres", "ALTER DATABASE c OWNER TO bor")
	query("shop", `SET ROLE ana; CREATE SCHEMA "a b"; SET search_path TO "a b"; CREATE TABLE goose_db_version (id int); INSERT INTO goose_db_version VALUES (0), (1);
		CREATE TABLE river_job AS SELECT 1 AS id; CREATE TABLE customers AS SELECT 7 AS id`)
	a := &Account{Conn: r.conn, Folder: r.base, Web: r.target.WebFolder}
	r.GoLive(r.base, "20270101-120000-abcdef1", "")
	r.Shell(`mkdir -p apps/shop/backups; PGPASSWORD=secret pg_dump -Fc -h 127.0.0.1 -p 5433 -U ana shop > apps/shop/backups/good.dump`)
	ctx := t.Context()
	at := func(user, database string) string { return "postgres://" + user + ":secret@127.0.0.1:5433/" + database }
	const path = "?sslmode=prefer&search_path=%22a%20b%22"
	if fit, err := a.TryDatabase(ctx, at("ana", "a")+path); err != nil || fit.Problem != "" || fit.Things != 0 {
		t.Errorf("TryDatabase = %+v, %v; want that it fits", fit, err)
	}
	if fit, err := a.TryDatabase(ctx, at("bor", "a")+path); err != nil || !strings.Contains(fit.Problem, "may not make tables") {
		t.Errorf("TryDatabase of a user without rights = %+v, %v", fit, err)
	}
	token, err := a.StopForRestore(ctx)
	must(t, err)
	if got, err := a.Load(ctx, token, at("ana", "a")+path, "good.dump", nil, false); err != nil || !slices.Contains(got.Rows, "1 customers") {
		t.Errorf("Load = %+v, %v", got, err)
	}
	if n := query("a", `SELECT count(*) FROM "a b".river_job`); n != "0" {
		t.Errorf("%s jobs are left", n)
	}
	if _, err := a.Load(ctx, token, at("ana", "b"), "good.dump", nil, false); err == nil || !strings.Contains(err.Error(), `it is loaded, but its tables are in the schema "a b", where the app does not look`) || !strings.Contains(err.Error(), "search_path") {
		t.Errorf("Load without the schema in the address = %v", err)
	}
	query("c", "SET ROLE bor; CREATE SCHEMA bor; CREATE TYPE pair AS (a int, b int); CREATE TYPE span AS RANGE (subtype = int)")
	if fit, err := a.TryDatabase(ctx, at("bor", "c")+"?search_path=app"); err != nil || fit.Things < 2 {
		t.Errorf("TryDatabase = %+v, %v; want the types", fit, err)
	}
}

// On a bad day something may hold a lock. Then a person waits a moment, and hears which number
// is missing.
func TestPresentDoesNotWaitForLocks(t *testing.T) {
	r := newRig(t, "/home/site/apps/shop")
	r.setup()
	query := r.Postgres("postgres:17-alpine", "5433")
	query("postgres", "CREATE ROLE ana LOGIN PASSWORD 'secret'")
	query("postgres", "CREATE DATABASE shop OWNER ana")
	query("shop", `SET ROLE ana; CREATE TABLE customers AS SELECT generate_series(1, 5000) AS id; CREATE TABLE users AS SELECT 1 AS id; CREATE TABLE empty (id int);
		CREATE SCHEMA other; CREATE TABLE other.customers AS SELECT generate_series(1, 7) AS id`)
	a := &Account{Conn: r.conn, Folder: r.base, Web: r.target.WebFolder}
	const address = "postgres://ana:secret@127.0.0.1:5433/shop"
	look := func(want ...string) {
		t.Helper()
		begin := time.Now()
		got, err := a.Present(t.Context(), address)
		slices.Sort(got.Rows)
		if err != nil || !got.Known || got.Host != "127.0.0.1:5433" || !slices.Equal(got.Rows, want) || time.Since(begin) > 9*time.Second {
			t.Errorf("Present = %+v, %v after %v; want %q", got, err, time.Since(begin), want)
		}
	}
	look("1 users", "5000 customers", "7 customers")
	r.Shell(`export PGPASSWORD=secret; setsid psql -h 127.0.0.1 -p 5433 -U ana -d shop -c 'BEGIN; LOCK TABLE public.customers; SELECT pg_sleep(60)' > /dev/null 2>&1 < /dev/null &
		until [ "$(PGPASSWORD=secret psql -h 127.0.0.1 -p 5433 -U ana -d shop -A -t -c "SELECT count(*) FROM pg_locks WHERE mode = 'AccessExclusiveLock' AND relation = 'public.customers'::regclass")" = 1 ]; do sleep .1; done`)
	look("1 users", "7 customers", "? customers")
	if got, err := a.Present(t.Context(), "postgres://ana:wrong@127.0.0.1:5433/shop"); err != nil || got.Known || len(got.Rows) > 0 {
		t.Errorf("Present = %+v, %v; want that it is not known", got, err)
	}
}

func TestTidy(t *testing.T) {
	r := newRig(t, "/home/site/apps/shop")
	for said, want := range map[string]string{
		`pg_restore: error: could not execute query: ERROR:  permission denied to create extension "x"
DETAIL:  secret
HINT:  Must be superuser to create this extension.
Command was: CREATE EXTENSION x;
INSERT INTO secret`: `pg_restore: error: could not execute query: ERROR:  permission denied to create extension "x"
HINT:  Must be superuser to create this extension.`,
		`pg_restore: while PROCESSING TOC:
pg_restore: from TOC entry 215; 1259 16385 TABLE customers secret
pg_restore: error: could not execute query: ERROR:  relation "customers" already exists`: `pg_restore: error: could not execute query: ERROR:  relation "customers" already exists`,
		`psql:<stdin>:45: ERROR:  duplicate key value violates unique constraint "people_pkey"
DETAIL:  Key (email)=(secret) already exists.
CONTEXT:  COPY people, line 2`: `psql:<stdin>:45: ERROR:  duplicate key value violates unique constraint "people_pkey"`,
		`pg_restore: error: COPY failed for table "people": ERROR:  invalid input syntax for type integer: "secret: "secret""
CONTEXT:  COPY people, line 3, column age: "secret"`: `pg_restore: error: COPY failed for table "people": ERROR:  invalid input syntax for type integer`,
		`pg_restore: error: connection to server at "secret" (10.0.0.9), port 5433 failed: FATAL:  password authentication failed for user "secret"`: `pg_restore: error: connection to server failed: FATAL:  password authentication failed for user`,
		`psql:<stdin>:9: ERROR:  value "secret" is out of range for type integer
LINE 1: INSERT secret`: `psql:<stdin>:9: ERROR:  value is out of range for type integer`,
		`psql: error: could not translate host name "secret" to address: unknown`:           `psql: error: could not translate host name to address: unknown`,
		"ERROR:  invalid input syntax for type json\nDETAIL:  Token \"secret\" is invalid.": "ERROR:  invalid input syntax for type json",
		`secret`: `pg_restore did not say a reason that null can show`,
	} {
		got := r.Shell(`source <(sed '/^main /d' <<< "$1"); tidy <<< "$2"`, script, said)
		if strings.TrimSpace(got) != want {
			t.Errorf("%s\nbecomes\n%s\nwant\n%s", said, got, want)
		}
	}
}

// A connection that dies without a word does not hold the lock for hours.
func TestAttend(t *testing.T) {
	r := newRig(t, "/home/site/apps/shop")
	quick := strings.Replace(script, "silent < 60", "silent < 3", 1)
	if quick == script {
		t.Fatal("the limit has moved")
	}
	for name, c := range map[string]struct{ input, want string }{
		"silence":            {"sleep 9", "1 3"},
		"the end":            {"true", "1 0"},
		"signs of life":      {`for i in {1..5}; do echo .; sleep 1; done; sleep 9`, "1 7"},
		"the work is done":   {`for i in {1..5}; do echo .; sleep 1; done; pkill -xf 'sleep 60'; sleep 9`, "0 5"},
		"what is no message": {"echo x; sleep 9", "1 0"},
	} {
		got := r.Shell(`source <(sed '/^main /d' <<< "$1"); sleep 60 & pid=$!; { `+c.input+`; } | { SECONDS=0; attend "$pid"; echo "$? $SECONDS"; pkill -xf 'sleep 9'; }; kill "$pid" 2>/dev/null; true`, quick)
		var code, seconds, wantCode, wantSeconds int
		fmt.Sscan(got, &code, &seconds)
		fmt.Sscan(c.want, &wantCode, &wantSeconds)
		if code != wantCode || seconds < wantSeconds || seconds > wantSeconds+2 {
			t.Errorf("%s: %q, want about %q", name, got, c.want)
		}
	}
}
