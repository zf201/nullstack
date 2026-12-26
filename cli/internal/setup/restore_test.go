package setup

import (
	"io"
	"strings"
	"testing"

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

	if fit, err := a.TryDatabase(ctx, at("a")); err != nil || fit != (Fit{}) {
		t.Errorf("TryDatabase = %+v, %v; want that it fits", fit, err)
	}
	token, err := a.StopForRestore(ctx)
	if err != nil || token == "" {
		t.Fatal(token, err)
	}

	t.Log("a connection that breaks in the middle: nothing stays")
	for _, part := range []string{"", good[:1000], good[:len(good)*2/3]} {
		if _, err := a.Load(ctx, token, at("a"), "", strings.NewReader(part), false); err == nil || strings.Contains(err.Error(), "it is loaded") {
			t.Errorf("%d bytes: %v; want an error, and nothing loaded", len(part), err)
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
	if _, err := a.Load(ctx, token, at("a"), "", broken, false); err == nil {
		t.Error("a broken connection is no error")
	}
	r.Shell(`flock -w 20 apps/shop/deploy.lock true`)
	if n := tables("a"); n != "0" {
		t.Errorf("after a broken connection %s tables stay", n)
	}

	t.Log("what is no backup of this app")
	if _, err := a.Load(ctx, token, at("a"), "empty.dump", nil, false); err == nil || !strings.Contains(err.Error(), "no migrations") {
		t.Errorf("an empty backup: %v", err)
	}

	t.Log("from the server")
	rows, err := a.Load(ctx, token, at("a"), "good.dump", nil, false)
	if err != nil || len(rows) != 1 || rows[0] != "50001 customers" {
		t.Errorf("Load = %q, %v; want the rows", rows, err)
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
