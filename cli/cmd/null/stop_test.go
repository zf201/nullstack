package main

import (
	"strings"
	"testing"
)

func TestStop(t *testing.T) {
	s := newShop(t)
	s.ends(s.terminal("stop"), 1, "nothing to stop")
	first := "20270101-120000-abcdef1"
	s.GoLive(appFolder, first, "")

	session := s.terminal("stop")
	session.Expect("What it does")
	session.Answer("Stop it now? Type yes:", "y")
	s.ends(session, 1, "nothing was changed")
	if s.Shell(`pgrep -xf './app serve' || true`) == "" {
		t.Error("it was stopped without a yes")
	}
	session = s.terminal("stop")
	session.Answer("Stop it now? Type yes:", "yes")
	s.ends(session, 0, "✓ Stop", "closed for now", "null restart")
	if got := s.Shell(`pgrep -xf './app serve' || true`); got != "" {
		t.Errorf("still running: %s", got)
	}

	code, stdout, _ := finish(t, s.null("status"))
	for _, text := range []string{"! App", "stopped by a person since", "less than a minute ago", "null restart starts it", "closed for now"} {
		if !strings.Contains(stdout, text) {
			t.Errorf("status does not say %q", text)
		}
	}
	if code != 0 || strings.Contains(stdout, "✗") {
		t.Errorf("status = %d\n%s", code, stdout)
	}
	if code, stdout, _ := finish(t, s.null("status", "--json")); code != 0 || !strings.Contains(stdout, `"stopped":"20`) {
		t.Errorf("status --json = %d, %s", code, stdout)
	}

	t.Log("scripts of another null: they stop the app if they know how to")
	s.Shell(`cd apps/shop && cp remote.sh good.sh && echo '# another' >> remote.sh && rm stopped`)
	s.Shell(`bash /home/site/apps/shop/run.sh`)
	session = s.terminal("stop")
	session.Answer("Stop it now? Type yes:", "yes")
	s.ends(session, 0, "✓ Stop", "null setup")
	if got := s.Shell(`pgrep -xf './app serve' || true`); got != "" {
		t.Errorf("still running: %s", got)
	}
	s.Shell(`cd apps/shop && sed -i 's/person stop/person nothing/' remote.sh`)
	s.ends(s.terminal("stop"), 1, "The app was not stopped", "null setup", "is safe")
	s.Shell(`cd apps/shop && mv good.sh remote.sh`)

	t.Log("neither a setting nor null setup starts it")
	session = s.terminal("env", "set", "SMTP_URL")
	session.Answer("SMTP_URL:", "smtp://mail.example.com:587")
	s.ends(session, 0, "The app is stopped, and reads it when you start it")
	s.Shell(`for i in ENDPOINT REGION BUCKET ACCESS_KEY SECRET_KEY; do echo "BACKUP_$i=x" >> apps/shop/.env; done`)
	if _, stdout, _ := finish(t, s.null("env")); !strings.Contains(stdout, "A person has stopped the app") {
		t.Errorf("env:\n%s", stdout)
	}
	session = s.terminal("setup")
	session.Answer("Is this right?", "")
	session.Expect("a person has stopped it")
	s.ends(session, 0, "Everything is as it should be")
	if got := s.Shell(`pgrep -xf './app serve' || true`); got != "" {
		t.Error("null setup has started it")
	}
	s.Shell(`cd apps/shop && rm restart-due`)

	t.Log("a deploy says that it starts it")
	s.ready()
	s.commit("Next")
	session = s.terminal("deploy")
	session.Expect("A person has stopped the app, since")
	session.Answer("Type shop to ", "no")
	s.ends(session, 1)

	t.Log("who agreed to a deploy or a rollback has not agreed to start what somebody stops then")
	live := s.Shell(`readlink apps/shop/app`)
	for _, command := range []string{"deploy", "rollback"} {
		s.Shell(`mv apps/shop/stopped before; echo 20261224-120000-abcdef0 > apps/shop/previous; mkdir -p apps/shop/releases/20261224-120000-abcdef0; cp apps/shop/app apps/shop/releases/20261224-120000-abcdef0/app`)
		session = s.terminal(command)
		session.Expect("Type shop to ")
		s.Shell(`mv before apps/shop/stopped`)
		session.Answer("", "shop")
		session.Answer("Enter passphrase", passphrase)
		s.ends(session, 1, "person has stopped the app in the meantime", "The app is stopped.")
		if got := s.Shell(`pgrep -xf './app serve' || true`); got != "" || s.Shell(`readlink apps/shop/app`) != live {
			t.Errorf("null %s has started it", command)
		}
	}
	s.Shell(`rm -f apps/shop/previous`)

	t.Log("a restart that does not work, and one that does")
	s.Shell(`cd apps/shop && cp -p .env good && echo SMTP_URL=smtp://only-on-trial >> .env`)
	session = s.terminal("restart")
	session.Answer("Start it now? Type yes:", "yes")
	s.ends(session, 1, "so it stays stopped", "refuses the password", "null env set")
	s.Shell(`cd apps/shop && mv good .env`)
	session = s.terminal("restart")
	session.Expect("A person has stopped it")
	session.Answer("Start it now? Type yes:", "yes")
	s.ends(session, 0, "✓ Start", "shows it")
	if code, stdout, _ := finish(t, s.null("status")); code != 0 || strings.Contains(stdout, "stopped") {
		t.Errorf("status = %d\n%s", code, stdout)
	}
}

// The database is gone, or DATABASE_URL leads to another one.
func TestLostDatabase(t *testing.T) {
	s := newShop(t)
	s.ready()
	s.GoLive(appFolder, "20270101-120000-abcdef1", "")
	if code, stdout, _ := finish(t, s.null("status")); code != 0 {
		t.Fatalf("status = %d\n%s", code, stdout)
	}
	s.commit("Next")

	s.Shell(`touch apps/shop/has-backups`)
	if _, stdout, _ := finish(t, s.null("status")); !strings.Contains(stdout, "✓ Backup") {
		t.Errorf("status:\n%s", stdout)
	}
	s.Shell(`echo goose_db_version > apps/shop/tables-of-test`)
	code, stdout, _ := finish(t, s.null("status"))
	if code != 1 || !strings.Contains(stdout, "✗ Database") || !strings.Contains(stdout, "lacks tables that this version had: customers") || !strings.Contains(stdout, "null restore") || strings.Contains(stdout, "null deploy") {
		t.Errorf("status = %d\n%s", code, stdout)
	}
	if hint := strings.LastIndex(stdout, "nly if you know that nothing is missing"); hint < strings.LastIndex(stdout, "null env set DATABASE_URL") || !strings.Contains(stdout, "Only one table is gone") {
		t.Errorf("the file tables comes last:\n%s", stdout)
	}
	if strings.Contains(stdout, "✓ Backup") || !strings.Contains(stdout, "nobody has looked at what is in it") {
		t.Errorf("a backup that nobody knows:\n%s", stdout)
	}
	session := s.terminal("deploy")
	session.Expect("The database lacks tables that the live version had: customers.")
	session.Answer("Type shop to ", "no")
	s.ends(session, 1)

	s.Shell(`: > apps/shop/tables-of-test`)
	code, stdout, _ = finish(t, s.null("status"))
	if code != 1 || !strings.Contains(stdout, "is empty, or not the one") || !strings.Contains(stdout, "null restore") || strings.Contains(stdout, "null deploy") {
		t.Errorf("status = %d\n%s", code, stdout)
	}
	t.Log("names that SQL has to quote")
	s.Shell(`cd apps/shop && echo '"\"order\""' >> tables && rm tables-of-test && echo 'goose_db_version customers' > tables-of-test`)
	if code, stdout, stderr := finish(t, s.null("status")); code != 1 || !strings.Contains(stdout, `lacks tables that this version had: "order"`) || !strings.Contains(stdout, "null restore") {
		t.Errorf("status = %d\n%s%s", code, stdout, stderr)
	}
	if code, stdout, _ := finish(t, s.null("status", "--json")); code != 1 || !strings.Contains(stdout, `"missingTables":["\"order\""]`) {
		t.Errorf("status --json = %d\n%s", code, stdout)
	}
	s.Shell(`: > apps/shop/tables-of-test`)
	s.ends(s.terminal("deploy"), 1, "othing was sent", "null restore", "cd /home/site/apps/shop && ./app migrate", "null env set DATABASE_URL",
		"rm /home/site/apps/shop/tables", "nly if you know that nothing of this app is missing")

	t.Log("an app that does not start: its own words, and no guess about PORT")
	s.Shell(`cd apps/shop && rm tables-of-test && touch database-is-down && pkill -xf './app serve'; until grep -q 'does not answer' logs/stderr.log; do sleep .1; done`)
	code, stdout, _ = finish(t, s.null("status"))
	if code != 1 || !strings.Contains(stdout, "the database does not answer") || strings.Contains(stdout, "PORT") || strings.Contains(stdout, "exit code") {
		t.Errorf("status = %d\n%s", code, stdout)
	}
}

func TestBackupLine(t *testing.T) {
	for out, want := range map[string]string{
		"": "on the server, in backups/",
		"kept backups/a.dump, 5 bytes\nmade other/a.age, 6 bytes\n":                                              "kept backups/a.dump, 5 bytes",
		"kept backups/a.dump, 5 bytes\ndeleted backups/b.dump, an old one\ndeleted backups/c.dump, an old one\n": "kept backups/a.dump, 5 bytes. 2 old ones of deploys deleted",
	} {
		if got := backupLine(out); got != want {
			t.Errorf("%q: %q, want %q", out, got, want)
		}
	}
}

func TestTablesInALine(t *testing.T) {
	if got := tables([]string{"? customers", "2 users"}); got != "customers (not counted), 2 users" {
		t.Errorf("tables = %q", got)
	}
}
