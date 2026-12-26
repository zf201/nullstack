package server

import (
	"slices"
	"strings"
	"testing"
)

func TestMissingTables(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	first, second := version(1), version(2)
	has := func(names string) { s.t.Helper(); s.Shell(`echo "$2" > "$1/tables-of-test"`, s.base, names) }
	want := func(what string, names ...string) {
		s.t.Helper()
		if got := s.status().MissingTables; !slices.Equal(got, names) {
			t.Errorf("%s: missing %q, want %q", what, got, names)
		}
	}
	has("")
	s.put(first, "")
	s.want(0, "applied", nil, "migrate "+first) // no version is live, so the database may be empty
	has("customers goose_db_version river_job")
	s.want(0, "live: "+first, nil, "activate "+first)
	want("after the first deploy")

	has("goose_db_version river_job")
	want("one is gone", "customers")
	s.want(0, "live: "+first, nil, "activate "+first)
	want("after a restart", "customers")
	s.put(second, "")
	s.want(0, "applied", nil, "migrate "+second)
	want("after a deploy", "customers")

	has("")
	want("all are gone", "goose_db_version", "river_job", "customers")
	if stderr := s.failing(2, "migrate "+second); !strings.Contains(stderr, "null restore") {
		t.Errorf("migrate says\n%s", stderr)
	}
	s.want(0, "live: "+first, nil, "activate "+first)
	want("after another restart", "goose_db_version", "river_job", "customers")

	has("customers goose_db_version river_job")
	want("they are back")
	s.want(0, "applied", nil, "migrate "+second)
	s.Shell(`mv "$1/tables" "$1/tables.old"`, s.base)
	want("nobody knows")
	s.want(0, "live: "+second, nil, "activate "+second)
	has("goose_db_version")
	want("after the file was deleted", "customers", "river_job")
}

// The app gives the names as SQL needs them, so "order" has its quotes.
func TestOddNamesOfTables(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	has := func(names string) { s.t.Helper(); s.Shell(`echo "$2" > "$1/tables-of-test"`, s.base, names) }
	const odd = `"order" "a],b\c" "Kunden_č"`
	v := version(1)
	has("goose_db_version customers " + odd)
	s.goLive(v)
	if got := s.status().MissingTables; len(got) != 0 {
		t.Errorf("nothing is gone, but %q", got)
	}
	has("goose_db_version customers")
	if got := s.status().MissingTables; !slices.Equal(got, strings.Fields(odd)) {
		t.Errorf("missing %q, want %s", got, odd)
	}
	has("")
	if got := s.status().MissingTables; !slices.Contains(got, `"order"`) || !slices.Contains(got, "goose_db_version") {
		t.Errorf("missing %q, want all", got)
	}
}

// What is known without the file: a version was live, and its table of migrations is gone.
func TestLostWithoutTheFile(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	first, second := version(1), version(2)
	s.goLive(first)
	s.put(second, "")
	s.Shell(`cd "$1" && rm -f tables && echo customers > tables-of-test`, s.base)
	if got := s.status().MissingTables; !slices.Equal(got, []string{"goose_db_version"}) {
		t.Errorf("missing %q", got)
	}
	if stderr := s.failing(2, "migrate "+second); !strings.Contains(stderr, "null restore") {
		t.Errorf("migrate says\n%s", stderr)
	}
	s.want(0, "live: "+first, nil, "activate "+first)
	if got := s.Shell(`cat "$1/tables" 2>/dev/null || true`, s.base); got != "" {
		t.Errorf("a database without migrations was written down: %s", got)
	}
	// One from before the file is healthy.
	s.Shell(`cd "$1" && rm -f tables tables-of-test`, s.base)
	s.want(0, "applied", nil, "migrate "+second)
}

func TestTablesAfterAFailedMigration(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	has := func(names string) { s.t.Helper(); s.Shell(`echo "$2" > "$1/tables-of-test"`, s.base, names) }
	record := func() string { return s.Shell(`cat "$1/tables"`, s.base) }
	first, second, third := version(1), version(2), version(3)
	has("customers goose_db_version orders")
	s.goLive(first)
	s.put(second, "rename-and-fail")
	s.put(third, "")

	s.failing(1, "migrate "+second)
	if got := s.status().MissingTables; len(got) != 0 {
		t.Errorf("a renamed table counts as lost: %q", got)
	}
	s.want(0, "applied", nil, "migrate "+third)
	if got := s.status().MissingTables; len(got) != 0 {
		t.Errorf("after the next deploy, a renamed table counts as lost: %q", got)
	}

	t.Log("a real loss before a migration that fails is not forgotten")
	has("customers goose_db_version")
	s.failing(1, "migrate "+second)
	if got := s.status().MissingTables; !slices.Equal(got, []string{"orders"}) {
		t.Errorf("missing %q, want orders", got)
	}
	before := record()
	has("")
	s.failing(2, "migrate "+second)
	if record() != before {
		t.Errorf("a refused migration has changed what is written down:\n%s", record())
	}
}
