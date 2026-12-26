package server

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// person calls remote.sh as null does through the normal access of a person.
func (s *site) person(asked string) string {
	s.t.Helper()
	return s.Shell(`SSH_ORIGINAL_COMMAND=$2 bash "$1/remote.sh" person 2>&1; echo "exit code $?"`, s.base, asked)
}

func (s *site) get(path string) (*http.Response, string) {
	s.t.Helper()
	res, err := s.Client.Get(s.URL + path)
	must(s.t, err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	must(s.t, err)
	return res, string(body)
}

// wantStopped checks that nothing runs, and that nothing which usually starts the app does.
func (s *site) wantStopped(live, previous string) {
	s.t.Helper()
	for range 2 { // start.php starts something only every two seconds
		res, body := s.get("/health")
		if res.StatusCode != 503 || res.Header.Get("Retry-After") != "300" || !strings.Contains(body, "<p>Closed for now") || strings.Contains(body, "refresh") {
			s.t.Errorf("a visitor gets %s, Retry-After %q\n%s", res.Status, res.Header.Get("Retry-After"), body)
		}
		s.Shell(`bash "$1/run.sh"`, s.base) // as cron does
		time.Sleep(2100 * time.Millisecond)
	}
	if got := s.Shell(`pgrep -af 'app serve|run[.]sh clean' | grep -v pgrep || true`); got != "" {
		s.t.Errorf("still running:\n%s", got)
	}
	st := s.status()
	if st.Stopped == "" || st.Running || st.Live == nil || *st.Live != live || (st.Previous == nil) != (previous == "") || previous != "" && *st.Previous != previous {
		s.t.Errorf("status = %+v, want %s stopped, and %q before it", st, live, previous)
	}
}

func TestStop(t *testing.T) {
	s := newSite(t, oddBase, quick)
	first, second, third := version(1), version(2), version(3)
	if out := s.person("stop"); !strings.Contains(out, "no version is live") || !strings.Contains(out, "exit code 2") {
		t.Errorf("stop without a version:\n%s", out)
	}
	for _, key := range []string{s.read, s.deploy} {
		s.runs(first, "")
		if _, _, code := s.ask(key, nil, "stop"); code != 2 {
			t.Errorf("a key may stop the app: exit code %d", code)
		}
	}
	s.wantLive(first, "")

	t.Log("a request that is under way gets its answer")
	answered := make(chan int, 1)
	go func() {
		res, err := s.Client.Get(s.URL + "/slow")
		if err != nil {
			answered <- 0
			return
		}
		res.Body.Close()
		answered <- res.StatusCode
	}()
	time.Sleep(300 * time.Millisecond)
	if out := s.person("stop"); !strings.Contains(out, "exit code 0") {
		t.Fatalf("stop:\n%s", out)
	}
	if code := <-answered; code != 200 {
		t.Errorf("the request got %d, want 200", code)
	}
	s.wantStopped(first, "")
	since := s.status().Stopped
	if at, err := time.Parse(time.RFC3339, since); err != nil || time.Since(at).Abs() > time.Minute {
		t.Errorf("stopped since %q: %v", since, err)
	}
	if out := s.person("stop"); !strings.Contains(out, "exit code 0") || s.status().Stopped != since {
		t.Errorf("stopping again:\n%s", out)
	}

	t.Log("what does not work leaves it stopped, with the version of before")
	s.put(second, "crash")
	s.put(third, "crash-jobs-at-once")
	for _, version := range []string{second, third} {
		if stderr := s.failing(3, "activate "+version+" "+first); !strings.Contains(stderr, "stays stopped") || strings.Contains(stderr, "again and again") {
			t.Errorf("activate %s:\n%s", version, stderr)
		}
		s.wantStopped(first, "")
	}

	t.Log("a restart, a deploy and a rollback start it")
	s.want(0, "live: "+first, nil, "activate "+first)
	s.wantLive(first, "")
	if s.status().Stopped != "" {
		t.Error("it runs, and is still stopped")
	}
	s.person("stop")
	fourth := version(4)
	s.put(fourth, "")
	s.want(0, "was stopped", nil, "activate "+fourth)
	s.wantLive(fourth, first)
	s.person("stop")
	s.wantStopped(fourth, first)
	s.want(0, "live: "+first, nil, "rollback "+fourth)
	s.wantLive(first, "")
}

// A version that does not end by itself, one that run.sh waits to start again, and one that
// is just starting.
func TestStopsWhatIsBusy(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	v := version(1)
	s.script(replaceOnce(t, s.Shell(`cat "$1/remote.sh"`, s.base), "\nSTOP_SECONDS=20", "\nSTOP_SECONDS=2"))
	s.put(v, "hang")
	start := `cd "$1" && ln -sfn "releases/$2/app" app && rm -f stopped && bash ./run.sh`
	s.Shell(start, s.base, v)
	s.waitFor(v)
	if out := s.person("stop"); !strings.Contains(out, "was killed") || !strings.Contains(out, "exit code 0") {
		t.Errorf("stop:\n%s", out)
	}
	s.wantStopped(v, "")

	s.Shell(`touch "$1/database-is-down"`, s.base)
	s.Shell(start, s.base, v)
	time.Sleep(4 * time.Second)
	begin := time.Now()
	if out := s.person("stop"); !strings.Contains(out, "exit code 0") || time.Since(begin) > 5*time.Second {
		t.Errorf("stop after %s:\n%s", time.Since(begin), out)
	}
	s.Shell(`rm "$1/database-is-down"`, s.base)
	s.wantStopped(v, "")

	for range 10 {
		s.Shell(start+`; SSH_ORIGINAL_COMMAND=stop bash ./remote.sh person`, s.base, v)
	}
	s.wantStopped(v, "")
}

// A person stops the app while somebody deploys: between two steps the lock is free.
func TestStopDuringADeploy(t *testing.T) {
	s := newSite(t, "/home/site/app", quick)
	first, second := version(1), version(2)
	s.goLive(first)
	s.put(second, "")
	if out := s.person("stop"); !strings.Contains(out, "exit code 0") {
		t.Fatal(out)
	}
	since := s.status().Stopped
	for _, asked := range []string{"activate " + second + " " + first + " running", "activate " + second + " " + first + " 2020-01-01T00:00:00Z"} {
		if stderr := s.failing(2, asked); !strings.Contains(stderr, "has stopped the app") {
			t.Errorf("%s says\n%s", asked, stderr)
		}
	}
	s.wantStopped(first, "")

	t.Log("who knew it may start it")
	s.want(0, "live: "+second, nil, "activate "+second+" "+first+" "+since)
	s.wantLive(second, first)
	s.want(0, "live: "+second, nil, "activate "+second+" "+first+" "+since) // repeated
	s.person("stop")
	if stderr := s.failing(2, "rollback "+second+" running"); !strings.Contains(stderr, "has stopped the app") {
		t.Errorf("rollback says\n%s", stderr)
	}
	s.want(0, "live: "+first, nil, "rollback "+second+" "+s.status().Stopped)
}
