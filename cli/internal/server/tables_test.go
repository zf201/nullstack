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
