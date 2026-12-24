package cache_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"example.com/app/internal/platform/cache"
	"example.com/app/internal/platform/jobs"
	"example.com/app/internal/platform/log"
	"example.com/app/internal/platform/testkit"
	"example.com/app/internal/settings"
)

// stores returns a way to make a store of each kind.
func stores() map[string]func(*testing.T) cache.Store {
	open := func(t *testing.T, url string) cache.Store {
		t.Helper()
		var s cache.Store
		var closer io.Closer
		var err error
		if url == "postgres" {
			s, closer, err = cache.New(url, testkit.Database(t))
		} else {
			s, closer, err = cache.New(url, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if closer != nil {
				closer.Close()
			}
		})
		return s
	}
	return map[string]func(*testing.T) cache.Store{
		"memory":   func(t *testing.T) cache.Store { return open(t, "memory") },
		"postgres": func(t *testing.T) cache.Store { return open(t, "postgres") },
		"redis": func(t *testing.T) cache.Store {
			url := os.Getenv("TEST_REDIS_URL")
			if url == "" {
				t.Skip("TEST_REDIS_URL is not set, so Redis is not tested: docker compose --profile redis up -d redis")
			}
			return open(t, url)
		},
	}
}

func TestStores(t *testing.T) {
	for name, make := range stores() {
		t.Run(name, func(t *testing.T) {
			s := make(t)
			ctx := t.Context()
			run := rand.Text() + ":" // a Redis may be used again
			set := func(key string, value []byte, ttl time.Duration) {
				t.Helper()
				if err := s.Set(ctx, run+key, value, ttl); err != nil {
					t.Fatalf("Set = %v", err)
				}
			}
			want := func(key string, value []byte, found bool) {
				t.Helper()
				got, ok, err := s.Get(ctx, run+key)
				if err != nil || ok != found || !bytes.Equal(got, value) {
					t.Errorf("Get(%.20q) = %q, %t, %v; want %q, %t", key, got, ok, err, value, found)
				}
			}

			want("a", nil, false)
			set("a", []byte("one"), time.Minute)
			want("a", []byte("one"), true)
			set("a", []byte("two"), time.Minute)
			want("a", []byte("two"), true)
			if err := s.Delete(ctx, run+"a"); err != nil {
				t.Errorf("Delete = %v", err)
			}
			want("a", nil, false)
			if err := s.Delete(ctx, run+"never set"); err != nil {
				t.Errorf("Delete of a missing key = %v", err)
			}

			binary := []byte{0, 1, 0xff, 0xfe, '\n', 0}
			set("binary", binary, time.Minute)
			want("binary", binary, true)
			set("nil", nil, time.Minute)
			want("nil", nil, true)

			// Keys may hold any bytes and be of any length, and stay apart.
			long := strings.Repeat("k", 300)
			huge := strings.Repeat("š", 5000)
			odd := "nul\x00 and not UTF-8 \xff"
			for i, key := range []string{long, long + "x", huge, huge + "x", odd, odd + "x"} {
				set(key, []byte{byte(i)}, time.Minute)
			}
			for i, key := range []string{long, long + "x", huge, huge + "x", odd, odd + "x"} {
				want(key, []byte{byte(i)}, true)
			}

			for _, ttl := range []time.Duration{0, -time.Second} {
				if err := s.Set(ctx, run+"ttl", []byte("x"), ttl); err == nil {
					t.Errorf("Set with ttl %v = nil, want an error", ttl)
				}
			}
			want("ttl", nil, false)

			// The short one is set last, so when it is gone the first ttl of the
			// renewed one has passed too.
			set("renewed", []byte("x"), 100*time.Millisecond)
			set("renewed", []byte("y"), time.Minute)
			set("short", []byte("x"), 100*time.Millisecond)
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if _, found, err := s.Get(ctx, run+"short"); err == nil && !found {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the entry is still found long after its ttl")
				}
			}
			want("renewed", []byte("y"), true)

			var both sync.WaitGroup
			for range 2 {
				both.Go(func() {
					for range 20 {
						if err := s.Set(ctx, run+"shared", []byte("v"), time.Minute); err != nil {
							t.Errorf("Set = %v", err)
						}
						if _, _, err := s.Get(ctx, run+"shared"); err != nil {
							t.Errorf("Get = %v", err)
						}
					}
				})
			}
			both.Wait()
			want("shared", []byte("v"), true)
		})
	}
}

func newMemory(t *testing.T) cache.Store {
	t.Helper()
	return stores()["memory"](t)
}

func has(s cache.Store, key string) bool {
	_, found, _ := s.Get(context.Background(), key)
	return found
}

func TestMemoryIsBounded(t *testing.T) {
	if settings.CacheMemoryEntries != 10_000 || settings.CacheMemoryBytes != 64<<20 {
		t.Errorf("limits = %d entries, %d bytes; want 10000 and 64 MB", settings.CacheMemoryEntries, settings.CacheMemoryBytes)
	}
	set := func(s cache.Store, key string, value []byte) {
		t.Helper()
		if err := s.Set(t.Context(), key, value, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("entries", func(t *testing.T) {
		s := newMemory(t)
		for i := range settings.CacheMemoryEntries {
			set(s, fmt.Sprint(i), []byte("x"))
		}
		if !has(s, "0") { // now used more recently than 1
			t.Fatal("an entry went before the cache was full")
		}
		set(s, "new", []byte("x"))
		if has(s, "1") || !has(s, "0") || !has(s, "2") || !has(s, "new") {
			t.Error("want only the least recently used entry, 1, to go")
		}
	})
	t.Run("bytes", func(t *testing.T) {
		s := newMemory(t)
		quarter := make([]byte, settings.CacheMemoryBytes/4-1) // and a key of one byte
		for _, key := range []string{"a", "b", "c", "d"} {
			set(s, key, quarter)
		}
		if !has(s, "a") {
			t.Fatal("an entry went before the cache was full")
		}
		set(s, "e", []byte("x"))
		if has(s, "b") || !has(s, "a") || !has(s, "c") || !has(s, "e") {
			t.Error("want only the least recently used entry, b, to go")
		}
		// Replacing and deleting give their bytes back.
		set(s, "a", []byte("x"))
		if err := s.Delete(t.Context(), "c"); err != nil {
			t.Fatal(err)
		}
		set(s, "f", quarter)
		set(s, "g", quarter)
		if !has(s, "d") || !has(s, "a") || !has(s, "f") || !has(s, "g") {
			t.Error("entries went although there was room")
		}
	})
	t.Run("too large", func(t *testing.T) {
		s := newMemory(t)
		set(s, "a", []byte("old"))
		set(s, "b", []byte("x"))
		set(s, "a", make([]byte, settings.CacheMemoryBytes))
		if has(s, "a") {
			t.Error("a value over the limit is found, or the one it replaced")
		}
		if !has(s, "b") {
			t.Error("a value over the limit pushed others out")
		}
	})
}

func TestMemoryKeepsCopies(t *testing.T) {
	s := newMemory(t)
	value := []byte("abc")
	if err := s.Set(t.Context(), "k", value, time.Minute); err != nil {
		t.Fatal(err)
	}
	value[0] = 'x'
	first, _, _ := s.Get(t.Context(), "k")
	first[1] = 'x'
	if got, _, _ := s.Get(t.Context(), "k"); string(got) != "abc" {
		t.Errorf("Get = %q, want abc", got)
	}
}

// fake is a memory store that can fail or hang, and counts the calls.
type fake struct {
	cache.Store
	failGet, failSet, failDelete, hangGet, hangSet bool
	gets, sets, deletes                            int
	keys                                           []string // as the store got them
}

var errDown = errors.New("store is down")

func (f *fake) Get(ctx context.Context, key string) ([]byte, bool, error) {
	f.gets++
	f.keys = append(f.keys, key)
	if f.hangGet {
		<-ctx.Done()
		return nil, false, ctx.Err()
	}
	if f.failGet {
		return nil, false, errDown
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	return f.Store.Get(ctx, key)
}

func (f *fake) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	f.sets++
	f.keys = append(f.keys, key)
	if f.hangSet {
		<-ctx.Done()
		return ctx.Err()
	}
	if f.failSet {
		return errDown
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return f.Store.Set(ctx, key, value, ttl)
}

func (f *fake) Delete(ctx context.Context, key string) error {
	f.deletes++
	f.keys = append(f.keys, key)
	if f.failDelete {
		return errDown
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return f.Store.Delete(ctx, key)
}

func newCache(t *testing.T, s *fake) (*cache.Cache, *testkit.Buffer) {
	t.Helper()
	if s.Store == nil {
		s.Store = newMemory(t)
	}
	var logged testkit.Buffer
	return cache.NewCache(s, "test", log.New(&logged)), &logged
}

// loader returns value and counts how often it is asked.
func loader[T any](value T, calls *int) func(context.Context) (T, error) {
	return func(context.Context) (T, error) { *calls++; return value, nil }
}

// remember calls Remember and fails the test unless it returns want.
func remember[T comparable](t *testing.T, c *cache.Cache, key string, want T, calls *int) {
	t.Helper()
	got, err := cache.Remember(t.Context(), c, key, time.Minute, loader(want, calls))
	if err != nil || got != want {
		t.Errorf("Remember = %v, %v; want %v", got, err, want)
	}
}

type answer struct{ Name string }

func TestRememberLoadsOnce(t *testing.T) {
	s := &fake{}
	c, logged := newCache(t, s)
	calls := 0
	for range 3 {
		remember(t, c, "k", answer{"Ana"}, &calls)
	}
	if calls != 1 {
		t.Errorf("load ran %d times, want once", calls)
	}
	c.Forget(t.Context(), "k")
	remember(t, c, "k", answer{"Bor"}, &calls)
	if calls != 2 {
		t.Errorf("load ran %d times after Forget, want twice", calls)
	}
	if logged.String() != "" {
		t.Errorf("logged %s", logged)
	}
}

// A real store may miss the time limit on a slow machine, which costs a load and
// no more. So each step is tried until it works.
func TestEveryStoreRemembersAndForgets(t *testing.T) {
	for name, make := range stores() {
		t.Run(name, func(t *testing.T) {
			c := cache.NewCache(make(t), rand.Text(), log.New(io.Discard))
			eventually := func(what string, done func() bool) {
				t.Helper()
				for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatal(what)
					}
				}
			}
			ask := func(loads answer) (got answer, loaded bool) {
				t.Helper()
				got, err := cache.Remember(t.Context(), c, "k", time.Minute, func(context.Context) (answer, error) {
					loaded = true
					return loads, nil
				})
				if err != nil {
					t.Fatal(err)
				}
				return got, loaded
			}
			eventually("the value is never found", func() bool {
				got, loaded := ask(answer{"Ana"})
				return !loaded && got == answer{"Ana"}
			})
			eventually("the value is never forgotten", func() bool {
				c.Forget(t.Context(), "k")
				got, _ := ask(answer{"Bor"})
				return got == answer{"Bor"}
			})
		})
	}
}

func TestPrefixesKeepAppsApart(t *testing.T) {
	s := newMemory(t)
	calls := 0
	for i, prefix := range []string{"one", "two"} {
		remember(t, cache.NewCache(s, prefix, log.New(io.Discard)), "k", i, &calls)
	}
	if calls != 2 {
		t.Errorf("load ran %d times, want once per prefix", calls)
	}
	if has(s, "k") || has(s, stored("", "k")) {
		t.Error("the key is stored without the prefix")
	}
}

// stored is the key under which a Cache keeps key: a store, Redis above all, may
// quote a key in an error, so it gets a hash and not the key itself.
func stored(prefix, key string) string {
	sum := sha256.Sum256([]byte(key))
	return prefix + ":" + hex.EncodeToString(sum[:])
}

func TestStoresGetNoKeyAsItIs(t *testing.T) {
	s := &fake{}
	c, _ := newCache(t, s)
	calls := 0
	remember(t, c, "ana@example.com", "v", &calls)
	c.Forget(t.Context(), "ana@example.com")
	c.Check(t.Context())
	want := stored("test", "ana@example.com")
	if !slices.Equal(s.keys, []string{want, want, want, stored("test", "check")}) {
		t.Errorf("the store got %q, want %q and the check's", s.keys, want)
	}
}

func TestRememberSurvivesBrokenStore(t *testing.T) {
	for name, s := range map[string]*fake{
		"all":  {failGet: true, failSet: true},
		"get":  {failGet: true},
		"save": {failSet: true},
	} {
		t.Run(name, func(t *testing.T) {
			c, logged := newCache(t, s)
			calls := 0
			remember(t, c, "ana@example.com:s3cret", "value", &calls)
			if calls != 1 {
				t.Errorf("load ran %d times, want once", calls)
			}
			if n := strings.Count(logged.String(), `"level":"WARN"`); n != 1 || !strings.Contains(logged.String(), "store is down") {
				t.Errorf("log = %s, want one warning with the reason", logged)
			}
			if strings.Contains(logged.String(), "s3cret") {
				t.Errorf("the log shows the key: %s", logged)
			}
			// A store that just failed is not waited for a second time.
			if s.failGet && s.sets != 0 {
				t.Errorf("Set was called %d times after Get failed", s.sets)
			}
		})
	}
}

func TestOutageDoesNotFloodTheLog(t *testing.T) {
	memory := newMemory(t)
	synctest.Test(t, func(t *testing.T) {
		c, logged := newCache(t, &fake{Store: memory, failGet: true, failDelete: true})
		warnings := func() int { return strings.Count(logged.String(), `"level":"WARN"`) }
		calls := 0
		for range 100 {
			remember(t, c, "k", "v", &calls)
			c.Forget(t.Context(), "k")
		}
		// One for reading, and one for forgetting, which leaves old data behind.
		if n := warnings(); n != 2 {
			t.Errorf("%d warnings, want 2: %s", n, logged)
		}
		time.Sleep(settings.CacheWarnInterval)
		remember(t, c, "k", "v", &calls)
		remember(t, c, "k", "v", &calls)
		if n := warnings(); n != 3 {
			t.Errorf("%d warnings a minute later, want 3: %s", n, logged)
		}
		if !strings.Contains(logged.String(), `"unlogged":99`) {
			t.Errorf("log = %s, want the number of failures that were not logged", logged)
		}
	})
}

func TestForgetLogsFailure(t *testing.T) {
	c, logged := newCache(t, &fake{failDelete: true})
	c.Forget(t.Context(), "ana@example.com:s3cret")
	if !strings.Contains(logged.String(), `"level":"WARN"`) || !strings.Contains(logged.String(), "store is down") || strings.Contains(logged.String(), "s3cret") {
		t.Errorf("log = %s, want a warning without the key", logged)
	}
}

// Data has changed when Forget is called, whether the visitor still waits or not.
func TestForgetAfterTheVisitorLeft(t *testing.T) {
	s := &fake{}
	c, logged := newCache(t, s)
	calls := 0
	remember(t, c, "k", "old", &calls)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c.Forget(ctx, "k")
	remember(t, c, "k", "new", &calls)
	if logged.String() != "" {
		t.Errorf("logged %s", logged)
	}
}

func TestRememberDoesNotCacheErrors(t *testing.T) {
	s := &fake{}
	c, logged := newCache(t, s)
	broken := errors.New("broken")
	got, err := cache.Remember(t.Context(), c, "k", time.Minute, func(context.Context) (string, error) { return "partial", broken })
	if !errors.Is(err, broken) || got != "" || s.sets != 0 {
		t.Errorf("Remember = %q, %v after %d writes; want only the error", got, err, s.sets)
	}
	calls := 0
	remember(t, c, "k", "good", &calls)
	if calls != 1 || logged.String() != "" {
		t.Errorf("load ran %d times, logged %q; want it asked again, quietly", calls, logged)
	}
}

func TestRememberWhenTheVisitorLeavesDuringLoad(t *testing.T) {
	s := &fake{}
	c, logged := newCache(t, s)
	ctx, cancel := context.WithCancel(t.Context())
	_, err := cache.Remember(ctx, c, "k", time.Minute, func(ctx context.Context) (string, error) {
		cancel()
		return "", ctx.Err()
	})
	if !errors.Is(err, context.Canceled) || s.sets != 0 || logged.String() != "" {
		t.Errorf("Remember = %v after %d writes, logged %q; want the context's error", err, s.sets, logged)
	}

	// A load that still succeeds is worth keeping for the next visitor.
	ctx, cancel = context.WithCancel(t.Context())
	got, err := cache.Remember(ctx, c, "k", time.Minute, func(context.Context) (string, error) {
		cancel()
		return "loaded", nil
	})
	if err != nil || got != "loaded" {
		t.Errorf("Remember = %q, %v; want the loaded value", got, err)
	}
	calls := 0
	remember(t, c, "k", "loaded", &calls)
	if calls != 0 || logged.String() != "" {
		t.Errorf("load ran %d times, logged %q; want the value stored", calls, logged)
	}
}

func TestRememberBadData(t *testing.T) {
	type answer struct{ A, B int }
	for name, data := range map[string]string{"not JSON": "{{", "empty": "", "another shape": `{"A":7,"B":"seven"}`} {
		t.Run(name, func(t *testing.T) {
			s := &fake{}
			c, logged := newCache(t, s)
			if err := s.Store.Set(t.Context(), stored("test", "k"), []byte(data), time.Minute); err != nil {
				t.Fatal(err)
			}
			calls := 0
			remember(t, c, "k", answer{B: 2}, &calls)
			remember(t, c, "k", answer{B: 2}, &calls)
			if calls != 1 || logged.String() != "" {
				t.Errorf("load ran %d times, logged %q; want the value replaced, quietly", calls, logged)
			}
		})
	}
}

// A value that JSON cannot hold is a mistake in the code, not a reason to fail.
func TestRememberUnencodableValue(t *testing.T) {
	s := &fake{}
	c, logged := newCache(t, s)
	value := make(chan int)
	got, err := cache.Remember(t.Context(), c, "k", time.Minute, func(context.Context) (chan int, error) { return value, nil })
	if err != nil || got != value || s.sets != 0 || !strings.Contains(logged.String(), `"level":"WARN"`) {
		t.Errorf("Remember = %v, %v after %d writes, logged %q; want the value and a warning", got, err, s.sets, logged)
	}
}

func TestStoreCallsHaveATimeLimit(t *testing.T) {
	if settings.CacheTimeout != 500*time.Millisecond {
		t.Errorf("CacheTimeout = %v, want 500ms", settings.CacheTimeout)
	}
	for name, s := range map[string]fake{"get": {hangGet: true}, "set": {hangSet: true}} {
		t.Run(name, func(t *testing.T) {
			s.Store = newMemory(t)
			synctest.Test(t, func(t *testing.T) {
				c, _ := newCache(t, &s)
				begun := time.Now()
				calls := 0
				remember(t, c, "k", "v", &calls)
				if took := time.Since(begun); took != settings.CacheTimeout {
					t.Errorf("Remember waited %v, want %v", took, settings.CacheTimeout)
				}
			})
		})
	}
}

func TestCacheURLErrors(t *testing.T) {
	for _, url := range []string{"", "memory", "postgres", "redis://127.0.0.1:6379/0", "rediss://user:s3cret@redis.example.com:6380",
		"redis://:p%40ss%23%3F%2F@host:6379/2?protocol=3&client_name=a%40b", "rediss://redis.example.com/1?dial_timeout=1s",
	} {
		if err := cache.CheckURL(url); err != nil {
			t.Errorf("CheckURL(%q) = %v", url, err)
		}
	}
	for _, url := range []string{
		"mysql://x", "Memory", "redis", "unix:///tmp/s3cret.sock", "s3cret",
		"redis://user:s3cret/x@host", "redis://:s3cret@host:6379/notanumber", "redis://:s3cret@host?nope=1",
		"rediss://:s3cret%zz@host",
		// A password that is not percent-encoded, taken apart in the wrong place.
		"redis://:48151#s3cret@127.0.0.1:1/0", "redis://:48151/0#s3cret@host", "redis://:48151?client_name=s3cret@host",
		"redis://:48151/0?client_name=s3cret@host", "redis://:s3@s3cret@host", "redis://:48151#s3cret",
	} {
		_, _, newErr := cache.New(url, nil)
		for _, err := range []error{cache.CheckURL(url), newErr} {
			if err == nil {
				t.Errorf("%q: no error", url)
				continue
			}
			for _, name := range []string{"memory", "postgres", "redis://", "rediss://", "percent-encoded"} {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("%q: error = %v, want it to name %q", url, err, name)
				}
			}
			if strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "mysql") {
				t.Errorf("error shows the value: %v", err)
			}
		}
	}
}

// printed catches what the Redis client would write to stderr by itself.
type printed struct{ testkit.Buffer }

func (p *printed) Printf(_ context.Context, format string, v ...any) {
	fmt.Fprintf(p, format+"\n", v...)
}

func TestRedisThatIsDownDoesNotStopTheApp(t *testing.T) {
	var own printed
	redis.SetLogger(&own)
	// Nothing listens on port 1.
	s, closer, err := cache.New("redis://:s3cret@127.0.0.1:1", nil)
	if err != nil {
		t.Fatalf("New = %v, want the app to start", err)
	}
	defer closer.Close()
	var logged testkit.Buffer
	c := cache.NewCache(s, "test", log.New(&logged))
	c.Check(t.Context())
	if !strings.Contains(logged.String(), `"level":"WARN"`) || strings.Contains(logged.String(), "s3cret") {
		t.Errorf("log = %s, want a warning without the password", &logged)
	}
	calls := 0
	begun := time.Now()
	remember(t, c, "k", "v", &calls)
	if took := time.Since(begun); took > 2*settings.CacheTimeout {
		t.Errorf("Remember took %v", took)
	}
	// The client would say by itself that it cannot connect.
	for range 20 {
		c.Forget(t.Context(), "k")
	}
	if own.String() != "" {
		t.Errorf("the Redis client printed: %.500s", own.String())
	}
}

func TestRedisThatDoesNotAnswer(t *testing.T) {
	// It accepts connections and then stays silent.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s, closer, err := cache.New("redis://"+l.Addr().String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closer.Close()
	// Less than the client's own time limit, which would end it too.
	ctx, cancel := context.WithTimeout(t.Context(), settings.CacheTimeout/5)
	defer cancel()
	begun := time.Now()
	if _, _, err := s.Get(ctx, "k"); err == nil {
		t.Error("Get = nil error")
	}
	if took := time.Since(begun); took > settings.CacheTimeout*4/5 {
		t.Errorf("Get took %v, want the context to end it", took)
	}
}

func TestRedisConnectionsAreFew(t *testing.T) {
	if settings.CacheRedisConns < 1 || settings.CacheRedisConns > 10 {
		t.Errorf("CacheRedisConns = %d, want a few", settings.CacheRedisConns)
	}
	// It keeps every connection open and stays silent.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var accepted atomic.Int32
	go func() {
		var open []net.Conn
		for {
			conn, err := l.Accept()
			if err != nil {
				for _, conn := range open {
					conn.Close()
				}
				return
			}
			open = append(open, conn)
			accepted.Add(1)
		}
	}()
	defer l.Close()
	// pool_size in the address does not raise the limit.
	s, closer, err := cache.New("redis://"+l.Addr().String()+"?pool_size=100&max_active_conns=100", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closer.Close()
	// Shorter than the client's own limit, after which it would dial again.
	ctx, cancel := context.WithTimeout(t.Context(), settings.CacheTimeout*3/5)
	defer cancel()
	// Until then all calls surely wait. Later, connections that failed are
	// replaced, and so more are accepted in all.
	end := time.Now().Add(settings.CacheTimeout / 5)
	var all sync.WaitGroup
	for range 50 {
		all.Go(func() { s.Get(ctx, "k") })
	}
	var most int32
	for ; time.Now().Before(end); time.Sleep(time.Millisecond) {
		if n := accepted.Load(); time.Now().Before(end) {
			most = n
		}
	}
	if most > settings.CacheRedisConns {
		t.Errorf("%d connections open for 50 calls at once, want at most %d", most, settings.CacheRedisConns)
	}
	all.Wait()
	for deadline := time.Now().Add(5 * time.Second); accepted.Load() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no connection, so the test says nothing")
		}
	}
}

func TestCheckIsQuietWhenTheStoreWorks(t *testing.T) {
	c, logged := newCache(t, &fake{})
	c.Check(t.Context())
	if logged.String() != "" {
		t.Errorf("logged %s", logged)
	}
}

func TestExpiredRowsAreRemovedByAJob(t *testing.T) {
	pool := testkit.Database(t)
	s, _, err := cache.New("postgres", pool)
	if err != nil {
		t.Fatal(err)
	}
	for key, ttl := range map[string]time.Duration{"gone": time.Microsecond, "kept": time.Hour} {
		if err := s.Set(t.Context(), key, []byte(key), ttl); err != nil {
			t.Fatal(err)
		}
	}
	insertExpired(t, pool, 2*settings.CacheCleanBatch)
	startCleanup(t, pool)
	rows := func() (n int) {
		if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM cache_entries").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for deadline := time.Now().Add(10 * time.Second); rows() != 1; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d rows, want the expired one gone", rows())
		}
	}
	if !has(s, "kept") {
		t.Error("the row that has not expired is gone")
	}
	var kind, unlogged string
	err = pool.QueryRow(t.Context(), "SELECT kind, (SELECT relpersistence::text FROM pg_class WHERE relname = 'cache_entries') FROM river_job").Scan(&kind, &unlogged)
	if err != nil || kind != "cache.remove_expired" || unlogged != "u" {
		t.Errorf("job %q, table persistence %q, %v; want the cleanup and an unlogged table", kind, unlogged, err)
	}
}

func TestOtherStoresHaveNoJob(t *testing.T) {
	pool := testkit.Database(t)
	registry := jobs.NewRegistry()
	client, err := jobs.New(pool, registry, log.New(io.Discard))
	if err != nil {
		t.Fatal(err)
	}
	cache.RegisterJobs(registry, cache.NewCache(newMemory(t), "test", log.New(io.Discard)))
	// Without a worker the jobs do not start, and so no queue appears.
	if err := client.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	var queues int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM river_queue").Scan(&queues); err != nil || queues != 0 {
		t.Errorf("%d queues, %v; want no jobs", queues, err)
	}
}

// The app may be told to stop while it still starts.
func TestCheckIsQuietWhenTheAppStops(t *testing.T) {
	c, logged := newCache(t, &fake{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c.Check(ctx)
	if logged.String() != "" {
		t.Errorf("logged %s", logged)
	}
}

// insertExpired adds rows that have expired, as many as n.
func insertExpired(t *testing.T, pool *pgxpool.Pool, n int) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `INSERT INTO cache_entries (key, value, expires_at)
		SELECT int4send(i), '', now() - interval '1 second' FROM generate_series(1, $1) AS i`, n)
	if err != nil {
		t.Fatal(err)
	}
}

// A first cleanup may have more to do than its time allows. What it has removed
// by then stays removed.
func TestCleanupKeepsItsProgress(t *testing.T) {
	pool := testkit.Database(t)
	insertExpired(t, pool, 2*settings.CacheCleanBatch+1)
	// The second statement that deletes fails, as one cut off by the time limit.
	_, err := pool.Exec(t.Context(), `CREATE SEQUENCE deletes;
		CREATE FUNCTION cut_off() RETURNS trigger LANGUAGE plpgsql AS
			$$ BEGIN IF nextval('deletes') > 1 THEN RAISE 'cut off'; END IF; RETURN NULL; END $$;
		CREATE TRIGGER cut_off AFTER DELETE ON cache_entries FOR EACH STATEMENT EXECUTE FUNCTION cut_off()`)
	if err != nil {
		t.Fatal(err)
	}
	startCleanup(t, pool)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var failed bool
		err := pool.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM river_job WHERE state = 'discarded')").Scan(&failed)
		if err != nil {
			t.Fatal(err)
		}
		if failed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the cleanup did not fail")
		}
	}
	var left int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM cache_entries").Scan(&left); err != nil || left != settings.CacheCleanBatch+1 {
		t.Errorf("%d rows left, %v; want the first batch gone and %d left", left, err, settings.CacheCleanBatch+1)
	}
}

func TestCleanupStopsAfterTheLastRows(t *testing.T) {
	pool := testkit.Database(t)
	insertExpired(t, pool, settings.CacheCleanBatch+1)
	_, err := pool.Exec(t.Context(), `CREATE SEQUENCE deletes;
		CREATE FUNCTION counted() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM nextval('deletes'); RETURN NULL; END $$;
		CREATE TRIGGER counted AFTER DELETE ON cache_entries FOR EACH STATEMENT EXECUTE FUNCTION counted()`)
	if err != nil {
		t.Fatal(err)
	}
	startCleanup(t, pool)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var done bool
		var statements int
		err := pool.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM river_job WHERE state = 'completed'), (SELECT last_value FROM deletes)").Scan(&done, &statements)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			if statements != 2 {
				t.Errorf("%d statements for two batches, the second with one row; want 2", statements)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the cleanup did not finish")
		}
	}
}

// startCleanup runs the jobs of a postgres cache in pool until the test ends.
func startCleanup(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	s, _, err := cache.New("postgres", pool)
	if err != nil {
		t.Fatal(err)
	}
	registry := jobs.NewRegistry()
	client, err := jobs.New(pool, registry, log.New(io.Discard))
	if err != nil {
		t.Fatal(err)
	}
	cache.RegisterJobs(registry, cache.NewCache(s, "test", log.New(io.Discard)))
	if err := client.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
}
