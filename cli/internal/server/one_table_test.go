package server

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The commands of docs/backups.md, "Only one table is gone", as they stand there, with the
// tables of the real app and what comes with them. A second database is the one on the
// computer of the person. Only names and what the text tells a person to do are different.
func TestOnlyOneTableIsGone(t *testing.T) {
	docs, err := os.ReadFile("../../../docs/backups.md")
	must(t, err)
	_, section, _ := strings.Cut(string(docs), "### Only one table is gone\n")
	section, _, found := strings.Cut(section, "\n### ")
	if !found {
		t.Fatal("docs/backups.md has no such section")
	}
	// Each block of commands is known by a part of it that no other has.
	blocks := regexp.MustCompile("(?s) *```(?:sh|sql)\n(.*?) *```").FindAllStringSubmatch(section, -1)
	block := func(part string) string {
		var found []string
		for _, b := range blocks {
			if strings.Contains(b[1], part) {
				text := regexp.MustCompile(`(?m)^   `).ReplaceAllString(b[1], "")
				found = append(found, regexp.MustCompile(`(?m)^(scp .*|copy=backups/.*)\n`).ReplaceAllString(text, ""))
			}
		}
		if len(found) != 1 {
			t.Errorf("%d blocks of commands have %q: change this test too", len(found), part)
			return ""
		}
		return found[0]
	}
	take, live, up, went := block("pg_restore -l"), block("git switch"), block("goose Up"), block("CASCADE; ROLLBACK")
	number, links, byHand := block("setval"), block("pg_get_indexdef"), block("--section=post-data")
	rehearse, notValid, compare := block("ROLLBACK;'; }"), block("NOT VALID"), block("diff table.txt")
	do, clean, river := block("COMMIT"), block("rm customers.list"), block("river_")
	if len(blocks) != 13 {
		t.Errorf("it has %d blocks of commands: change this test too", len(blocks))
	}

	const base = `CREATE TYPE customers_status AS ENUM ('new', 'old'); CREATE FUNCTION customers_count() RETURNS bigint LANGUAGE sql AS 'SELECT 1::bigint';
		ALTER TABLE customers ADD number serial, ADD state customers_status DEFAULT 'new'; CREATE INDEX by_name ON customers (name);
		CREATE TABLE orders (id serial PRIMARY KEY, customer uuid CONSTRAINT orders_customer_fk REFERENCES customers);
		CREATE TABLE "order" (id serial PRIMARY KEY, customer uuid CONSTRAINT order_customer REFERENCES customers);
		CREATE TABLE lines (id serial PRIMARY KEY, o int CONSTRAINT lines_o REFERENCES "order");
		CREATE TABLE customers_archive (id serial PRIMARY KEY, name text); CREATE INDEX archive_name ON customers_archive (name);
		CREATE TABLE team (id serial PRIMARY KEY, name text, boss int CONSTRAINT team_boss REFERENCES team); CREATE VIEW names AS SELECT name FROM team;
		CREATE FUNCTION team_touch() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN NEW; END';
		CREATE TRIGGER touch BEFORE UPDATE ON team FOR EACH ROW EXECUTE FUNCTION team_touch();
		CREATE POLICY everybody ON team USING (true); CREATE RULE nobody AS ON DELETE TO team DO INSTEAD NOTHING;
		CREATE STATISTICS name_boss ON name, boss FROM team;
		CREATE TABLE jobs (id serial PRIMARY KEY, team int CONSTRAINT jobs_team REFERENCES team)`
	later := []string{
		`CREATE TABLE tasks (id serial PRIMARY KEY, user_id uuid CONSTRAINT tasks_user REFERENCES users);`,
		`ALTER TABLE customers ADD owner uuid CONSTRAINT customers_owner REFERENCES users;`,
		`ALTER TABLE customers ADD phone text;`,
		`CREATE INDEX by_phone ON customers (phone);`,
		`ALTER TABLE users ADD phone text;`,
		`ALTER TABLE "order" ADD note text;`,
	}
	for _, image := range []string{"postgres:13-alpine", "postgres:17-alpine"} {
		t.Run(image, func(t *testing.T) {
			s := newSite(t, "/home/site/apps/shop", quick)
			query := s.Postgres(image, "5432")
			query("postgres", "CREATE ROLE shop LOGIN PASSWORD 'secret'")
			query("postgres", "CREATE ROLE reader")
			query("postgres", "CREATE DATABASE shop OWNER shop")
			query("postgres", "CREATE DATABASE computer OWNER shop")
			first := version(1)
			s.put(first, "")
			s.Write(s.base+"/app", string(realApp(t, first)), "755")
			s.Write(s.base+"/.env", s.Shell(`cat "$1/.env"`, s.base)+"DATABASE_URL=postgres://shop:secret@127.0.0.1:5432/shop\nBASE_URL=https://shop.test\nSMTP_URL=smtp://127.0.0.1:25\n"+
				"APP_KEY=MDEyMzQ1Njc4OWFiY2RlZmdoaWprbG1ub3BxcnN0dXY=\n", "600")
			// Each call is a new shell, so it gets again what a person has typed. psql asks them
			// for the password. null is only the shell of the local database here.
			run := func(script string) string {
				t.Helper()
				return s.Shell(`export PGPASSWORD=secret; copy=$(cd ~/apps/shop; ls backups/*-` + first + `.dump 2>/dev/null)
					git() { :; }; null() { [ "$*" != "db shell" ] || psql -h 127.0.0.1 -U shop -d computer; }
					` + script)
			}
			fails := func(script string) string {
				t.Helper()
				return run("{\n" + script + "\n} 2>&1; echo \"exit code $?\"")
			}
			const server, computer = "cd ~/apps/shop\n", "mkdir -p ~/project/db/migrations; cd ~/project\n"
			run(server + "./app migrate; DATABASE_URL=postgres://shop:secret@127.0.0.1:5432/computer ./app migrate")
			asShop := func(sql string) { t.Helper(); query("shop", "SET ROLE shop; "+sql) }
			asShop(base)
			query("computer", "SET ROLE shop; "+base)
			asShop(`INSERT INTO customers (name, email) SELECT 'Č' || i || E'\nx', i || '@example.com' FROM generate_series(1, 12) AS i;
				INSERT INTO orders (customer) SELECT id FROM customers; INSERT INTO "order" (customer) SELECT id FROM customers; INSERT INTO lines (o) SELECT id FROM "order";
				INSERT INTO team (name, boss) VALUES ('a', 1), ('b', 1), ('c', 2); INSERT INTO jobs (team) SELECT id FROM team;
				CREATE INDEX fast ON team (name); ALTER TABLE lines ADD team int CONSTRAINT by_hand REFERENCES team;
				INSERT INTO users (name, email) VALUES ('Ana', 'ana@example.com');
				GRANT SELECT ON customers TO reader; GRANT UPDATE (name) ON customers TO reader; COMMENT ON COLUMN customers.email IS 'where the mails go'`)
			run(server + "./app backup --deploy backups")
			applied := strings.Join(later, "\n") + "INSERT INTO goose_db_version (version_id, is_applied) VALUES (7, true)"
			asShop(applied)
			query("computer", "SET ROLE shop; "+applied)
			asShop(`UPDATE customers SET owner = (SELECT id FROM users); INSERT INTO tasks (user_id) SELECT id FROM users`)

			describe := func(table string) string {
				t.Helper()
				return strings.ReplaceAll(query("shop", strings.ReplaceAll(`SELECT string_agg(line, E'\n' ORDER BY line) FROM (
					SELECT 'column ' || attname || ' ' || format_type(atttypid, atttypmod) || ' ' || attnotnull || ' ' || coalesce(attacl::text, '-') || ' ' || coalesce(col_description(attrelid, attnum), '-') AS line
						FROM pg_attribute WHERE attrelid = 'TABLE'::regclass AND attnum > 0
					UNION ALL SELECT 'constraint ' || conrelid::regclass || ' ' || conname || ' ' || pg_get_constraintdef(oid) FROM pg_constraint WHERE contype <> 'n' AND 'TABLE'::regclass IN (conrelid, confrelid)
					UNION ALL SELECT 'index ' || pg_get_indexdef(indexrelid) FROM pg_index WHERE indrelid = 'TABLE'::regclass
					UNION ALL SELECT 'trigger ' || pg_get_triggerdef(oid) FROM pg_trigger WHERE tgrelid = 'TABLE'::regclass AND NOT tgisinternal
					UNION ALL SELECT 'policy ' || polname FROM pg_policy WHERE polrelid = 'TABLE'::regclass
					UNION ALL SELECT 'rule ' || pg_get_ruledef(oid) FROM pg_rewrite WHERE ev_class = 'TABLE'::regclass
					UNION ALL SELECT 'statistics ' || pg_get_statisticsobjdef(oid) FROM pg_statistic_ext WHERE stxrelid = 'TABLE'::regclass
					UNION ALL SELECT 'view ' || relname FROM pg_class WHERE relkind = 'v' AND relnamespace = 'public'::regnamespace
					UNION ALL SELECT 'default ' || pg_get_expr(adbin, adrelid) FROM pg_attrdef WHERE adrelid = 'TABLE'::regclass
					UNION ALL SELECT 'owner and rights ' || relowner::regrole || ' ' || coalesce(relacl::text, '-') FROM pg_class WHERE oid = 'TABLE'::regclass) AS all_of_it`, "TABLE", table)), " NOT VALID", "")
			}
			for _, c := range []struct {
				table, about string // in SQL, and what a person keeps in later.sql
				since        string // what else has happened since the backup
				violated     string
				rows         string
				old          string // from older migrations, for later.sql
			}{
				{"customers", `(TABLE|ON) customers`, `WITH c AS (INSERT INTO customers (name, email) VALUES ('newer', 'n@example.com') RETURNING id) INSERT INTO orders (customer) SELECT id FROM c`, "orders_customer_fk", "12", ""},
				{"users", `TABLE users`, "", "", "1", ""},
				{`"order"`, `TABLE "order"`, `DELETE FROM lines; DELETE FROM "order" WHERE id = 5; DELETE FROM orders WHERE id = 5;
					DELETE FROM customers WHERE NOT EXISTS (SELECT FROM orders WHERE customer = customers.id)`, "order_customer", "12", ""},
				{"team", `TABLE team`, `WITH t AS (INSERT INTO team (name, boss) VALUES ('newer', 1) RETURNING id) INSERT INTO jobs (team) SELECT id FROM t`, "jobs_team", "3",
					"CREATE VIEW names AS SELECT name FROM team;\nCREATE STATISTICS name_boss ON name, boss FROM team;\n"},
			} {
				t.Log(c.table)
				// Quotes only where SQL reads it. In the shell they do no harm.
				here := func(block string) string { return strings.ReplaceAll(block, "customers", c.table) }
				take := strings.ReplaceAll(take, "customers", strings.Trim(c.table, `"`))
				before := describe(c.table)
				if c.since != "" {
					asShop(c.since)
				}
				asShop("DROP TABLE " + c.table + " CASCADE")

				if got := run(take); !regexp.MustCompile(`(?m)^6$`).MatchString(got) {
					t.Errorf("the last migration of the backup:\n%s", got)
				}
				if c.table == "customers" { // as the text says
					run(server + ": > later.sql; : > links.sql")
					if got := fails(server + rehearse); !strings.Contains(got, `"customers_archive_id_seq" already exists`) {
						t.Errorf("a sequence of another table:\n%s", got)
					}
					run(server + "sed -i /customers_archive/d customers.list; " + regexp.MustCompile(`pg_restore -L .*`).FindString(take))
				}
				run(computer + "cat > db/migrations/00007_customer_phone.sql << 'END'\n-- +goose Up\n" + strings.Join(later, "\n") + "\n-- +goose Down\nDROP TABLE tasks;\nEND\n" +
					live + up + "grep -E '" + c.about + "' later.sql > kept; mv kept later.sql\ncp later.sql ~/apps/shop/")

				// Whoever forgets the foreign keys sees it.
				run(server + ": > links.sql")
				fails(server + here(rehearse))
				if got := fails(computer + "cp ~/apps/shop/table.txt .\n" + here(compare)); c.violated != "order_customer" && !regexp.MustCompile(`(?m)^> .*FOREIGN KEY`).MatchString(got) {
					t.Errorf("the comparison does not show the foreign keys that are missing:\n%s", got)
				} else if c.old != "" && (!regexp.MustCompile(`(?m)^> +names$`).MatchString(got) || !regexp.MustCompile(`(?m)^> .*name_boss`).MatchString(got)) {
					t.Errorf("the comparison does not show the view and the statistics that are missing:\n%s", got)
				}
				if got := fails(computer + here(went)); !strings.Contains(got, "drop cascades to constraint") || strings.Contains(got, "view names") != (c.old != "") {
					t.Errorf("what went with it:\n%s", got)
				}
				if n := query("computer", "SELECT to_regclass('"+c.table+"') IS NULL"); n != "f" {
					t.Fatal("the table on the computer is gone")
				}
				if c.table != "customers" && c.table != "users" { // their id is a uuid
					run(computer + "cat >> later.sql << 'END'\n" + c.old + here(number) + "END\ncp later.sql ~/apps/shop/")
				}

				run(computer + here(links) + "cp links.sql ~/apps/shop/")
				list := run(server + strings.ReplaceAll(byHand, "customers", strings.Trim(c.table, `"`)))
				if c.table == "team" {
					for part := range strings.SplitSeq(list, "--\n") {
						if strings.Contains(part, " fast ") || strings.Contains(part, " by_hand ") {
							run(server + "cat >> links.sql << 'END'\n" + part + "\nEND")
						}
					}
				} else if !strings.Contains(list, "REFERENCES") {
					t.Errorf("the indexes and foreign keys in the backup:\n%s", list)
				}
				if c.violated != "" {
					if got := fails(server + here(rehearse)); !strings.Contains(got, `violates foreign key constraint "`+c.violated+`"`) || !strings.Contains(got, "exit code 3") {
						t.Errorf("the rehearsal says\n%s", got)
					}
					run(server + strings.ReplaceAll(here(notValid), "orders_customer_fk", c.violated))
				}
				if got := fails(server + here(rehearse)); !regexp.MustCompile(`(?m)^ +`+c.rows+`$`).MatchString(got) || strings.Contains(got, "ERROR") || !strings.Contains(got, "exit code 0") {
					t.Errorf("the rehearsal:\n%s", got)
				}
				if n := query("shop", "SELECT to_regclass('"+c.table+"') IS NULL"); n != "t" {
					t.Error("the rehearsal has changed something")
				}
				got := fails(computer + "cp ~/apps/shop/table.txt .\n" + here(compare))
				for _, line := range regexp.MustCompile(`(?m)^[<>].*$`).FindAllString(got, -1) {
					if (!strings.Contains(line, c.violated) || c.violated == "") && !(c.table == "team" && regexp.MustCompile(`^< .*(fast|by_hand)`).MatchString(line)) {
						t.Errorf("the comparison shows %s", line)
					}
				}
				if c.violated == "" && !strings.Contains(got, "same") {
					t.Errorf("the comparison:\n%s", got)
				}
				if got := fails(server + here(do)); strings.Contains(got, "ERROR") || !strings.Contains(got, "exit code 0") || strings.Contains(got, "00007") {
					t.Errorf("for real:\n%s", got)
				}
				if after := describe(c.table); after != before {
					t.Errorf("the table is\n%s\n\nwant\n%s", after, before)
				}
				if got := fails(server + here(rehearse)); !strings.Contains(got, "already exists") {
					t.Errorf("a table that is there:\n%s", got)
				}
				run(server + here(clean))
				if left := s.Shell(`cd "$1" && ls`, s.base); regexp.MustCompile(`\.(sql|list|txt)`).MatchString(left) {
					t.Errorf("left: %s", left)
				}
			}
			if n := query("shop", "WITH t AS (INSERT INTO team (name) VALUES ('next') RETURNING id) SELECT count(*) FROM jobs WHERE team IN (SELECT id FROM t)"); n != "0" {
				t.Error("the next row of team has the number of one that is lost, and what belonged to it")
			}
			asShop("INSERT INTO customers (name, email) VALUES ('next', 'next@example.com')") // the sequence goes on

			t.Log("the tables of the jobs")
			tables := `SELECT string_agg(relname, ' ' ORDER BY relname) FROM pg_class WHERE relname LIKE 'river\_%'`
			before := query("shop", tables)
			asShop("INSERT INTO river_job (kind, args, max_attempts) VALUES ('customers.created', '{}', 3); DROP TABLE river_queue")
			run(river)
			if after := query("shop", tables+" AND NOT EXISTS (SELECT FROM river_job)"); after != before {
				t.Errorf("the tables of the jobs are %s, want %s", after, before)
			}

			// Other commands of that page for the server: a comparison, and copies that stay.
			for command, says := range map[string]string{
				`psql -h 127.0.0.1 -p 5432 -U shop -d shop -c "SELECT * FROM customers WHERE created_at > '2027-01-31 03:00+00'"`: "(0 rows)",
				"cd ~/apps/shop && ./app backup --keep backups":                                                                   "by-hand.dump",
			} {
				if !strings.Contains(string(docs), "   "+command+"\n") {
					t.Errorf("docs/backups.md has no %s", command)
				}
				for range 2 {
					if got := run(command); !strings.Contains(got, says) || strings.Contains(got, "deleted") {
						t.Errorf("%s:\n%s", command, got)
					}
				}
			}
			if got := s.Shell(`ls "$1/backups"`, s.base); strings.Count(got, ".by-hand.dump") != 2 || strings.Count(got, ".dump") != 3 {
				t.Errorf("the copies are\n%s", got)
			}
		})
	}
}
