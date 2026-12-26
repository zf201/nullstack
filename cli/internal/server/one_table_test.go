package server

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The commands of docs/backups.md, "Only one table is gone", as they stand there, with the
// tables of the real app. Only the name of the backup is another one.
func TestOnlyOneTableIsGone(t *testing.T) {
	docs, err := os.ReadFile("../../../docs/backups.md")
	must(t, err)
	_, section, _ := strings.Cut(string(docs), "### Only one table is gone\n")
	section, _, found := strings.Cut(section, "\n### ")
	if !found {
		t.Fatal("docs/backups.md has no such section")
	}
	var blocks []string
	for _, block := range regexp.MustCompile("(?s)   ```sh\n(.*?)   ```").FindAllStringSubmatch(section, -1) {
		blocks = append(blocks, regexp.MustCompile(`(?m)^   `).ReplaceAllString(block[1], ""))
	}
	if len(blocks) != 8 {
		t.Fatalf("it has %d blocks of commands: change this test too", len(blocks))
	}
	take, names, migrations, up, rehearse, notValid, do, clean := blocks[0], blocks[1], blocks[2], blocks[3], blocks[4], blocks[5], blocks[6], blocks[7]

	for _, image := range []string{"postgres:13-alpine", "postgres:17-alpine"} {
		t.Run(image, func(t *testing.T) {
			s := newSite(t, "/home/site/apps/shop", quick)
			query := s.Postgres(image, "5432")
			query("postgres", "CREATE ROLE shop LOGIN PASSWORD 'secret'")
			query("postgres", "CREATE ROLE reader")
			query("postgres", "CREATE DATABASE shop OWNER shop")
			first := version(1)
			s.put(first, "")
			s.Write(s.base+"/app", string(realApp(t, first)), "755")
			s.Write(s.base+"/.env", s.Shell(`cat "$1/.env"`, s.base)+"DATABASE_URL=postgres://shop:secret@127.0.0.1:5432/shop\nBASE_URL=https://shop.test\nSMTP_URL=smtp://127.0.0.1:25\n"+
				"APP_KEY=MDEyMzQ1Njc4OWFiY2RlZmdoaWprbG1ub3BxcnN0dXY=\n", "600")
			// One shell for all, as a person has it. psql asks for the password there.
			run := func(script string) string {
				t.Helper()
				return s.Shell("export PGPASSWORD=secret; copy=$(cd ~/apps/shop; ls backups/*.dump 2>/dev/null)\n" + script)
			}
			fails := func(script string) string {
				t.Helper()
				return run("{\n" + script + "\n} 2>&1; echo \"exit code $?\"")
			}
			in := "cd ~/apps/shop\n"
			run(in + "./app migrate")
			asShop := func(sql string) { query("shop", "SET ROLE shop; "+sql) }
			asShop(`INSERT INTO customers (name, email) SELECT 'Č' || i || E'\nx', i || '@example.com' FROM generate_series(1, 12) AS i;
				CREATE TABLE orders (id serial PRIMARY KEY, customer uuid CONSTRAINT orders_customer_fk REFERENCES customers);
				INSERT INTO orders (customer) SELECT id FROM customers; CREATE INDEX by_name ON customers (name);
				ALTER TABLE customers ADD number serial; GRANT SELECT ON customers TO reader; CREATE TABLE customers_archive (id int)`)
			run(in + "./app backup --deploy backups")
			// What came after the backup: a migration, a user, and a customer with an order.
			asShop(`ALTER TABLE customers ADD phone text; INSERT INTO goose_db_version (version_id, is_applied) VALUES (7, true);
				INSERT INTO users (name, email) VALUES ('newer', 'newer@example.com')`)
			describe := func() string {
				return query("shop", `SELECT string_agg(line, E'\n' ORDER BY line) FROM (
					SELECT 'column ' || attname || ' ' || format_type(atttypid, atttypmod) || ' ' || attnotnull AS line FROM pg_attribute WHERE attrelid = 'customers'::regclass AND attnum > 0
					UNION ALL SELECT 'constraint ' || conname || ' ' || pg_get_constraintdef(oid) FROM pg_constraint WHERE conrelid = 'customers'::regclass OR confrelid = 'customers'::regclass
					UNION ALL SELECT 'index ' || indexdef FROM pg_indexes WHERE tablename = 'customers'
					UNION ALL SELECT 'default ' || column_name || ' ' || column_default FROM information_schema.columns WHERE table_name = 'customers' AND column_default IS NOT NULL
					UNION ALL SELECT 'owner and rights ' || relowner::regrole || ' ' || relacl::text FROM pg_class WHERE oid = 'customers'::regclass
					UNION ALL SELECT 'rows ' || count(*) || ' ' || md5(string_agg(id || name || email || number || created_at, ',' ORDER BY id)) FROM customers) AS all_of_it`)
			}
			before := describe()
			asShop(`WITH c AS (INSERT INTO customers (name, email) VALUES ('newer', 'n@example.com') RETURNING id) INSERT INTO orders (customer) SELECT id FROM c;
				DROP TABLE customers CASCADE`)

			take := strings.Replace(take, "copy=backups/20270131T140731Z-20270131-140509-3f2a91c4b5d6.dump\n", "", 1)
			if list := run(take); !strings.Contains(list, "TABLE DATA public customers ") || !strings.Contains(list, "ACL public TABLE customers ") || !strings.Contains(list, "customers_number_seq") {
				t.Errorf("the list is\n%s", list)
			}
			if got := run(in + names); !strings.Contains(got, "by_name") || !strings.Contains(got, "orders_customer_fk") {
				t.Errorf("other names:\n%s", got)
			}
			// As the text says: the other names go into the pattern, and lines of other tables out.
			take = strings.Replace(take, "' customers( |_)'", "' customers( |_)| orders_customer_fk | by_name ' | grep -v customers_archive", 1)
			run(take)
			if got := run(in + migrations); !regexp.MustCompile(`(?m)^\d+\t6\t`).MatchString(got) || regexp.MustCompile(`(?m)^\d+\t7\t`).MatchString(got) {
				t.Errorf("migrations:\n%s", got)
			}
			run("mkdir -p project/db/migrations; cd project; printf '%s\\n' '-- +goose Up' 'ALTER TABLE customers ADD phone text;' '-- +goose Down' 'ALTER TABLE customers DROP phone;' > db/migrations/00007_customer_phone.sql\n" +
				up + "mv later.sql ~/apps/shop/")

			if got := fails(in + rehearse); !strings.Contains(got, `violates foreign key constraint "orders_customer_fk"`) || !strings.Contains(got, "exit code 3") {
				t.Errorf("the rehearsal with an order of a newer customer:\n%s", got)
			}
			run(in + notValid)
			if got := fails(in + rehearse); !regexp.MustCompile(`(?m)^ +12$`).MatchString(got) || strings.Contains(got, "ERROR") || !strings.Contains(got, "exit code 0") {
				t.Errorf("the rehearsal:\n%s", got)
			}
			if n := query("shop", "SELECT to_regclass('customers') IS NULL"); n != "t" {
				t.Error("the rehearsal has changed something")
			}
			if got := fails(in + do); strings.Contains(got, "ERROR") || !strings.Contains(got, "exit code 0") || strings.Contains(got, ".sql") {
				t.Errorf("for real:\n%s", got)
			}
			if after, want := describe(), strings.Replace(before, "REFERENCES customers(id)", "REFERENCES customers(id) NOT VALID", 1); after != want {
				t.Errorf("the table is\n%s\n\nwant\n%s", after, want)
			}
			if n := query("shop", "SELECT (SELECT count(*) FROM users) || ' ' || (SELECT count(*) FROM orders)"); n != "1 13" {
				t.Errorf("users and orders: %s", n)
			}
			asShop("INSERT INTO customers (name, email) VALUES ('next', 'next@example.com')") // the sequence goes on
			if got := fails(in + rehearse); !strings.Contains(got, "already exists") {
				t.Errorf("a table that is there:\n%s", got)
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
			run(in + clean)
			if left := s.Shell(`cd "$1" && ls`, s.base); strings.Contains(left, ".sql") || strings.Contains(left, ".list") {
				t.Errorf("left: %s", left)
			}
		})
	}
}
