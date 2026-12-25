package s3_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"example.com/app/internal/platform/s3"
	"example.com/app/internal/platform/testkit"
)

const partSize = 1000

// newClient returns a client for small files and short waits.
func newClient(c s3.Config) *s3.Client {
	client := s3.New(c)
	s3.Hurry(client, partSize, 200*time.Millisecond)
	return client
}

func content(size int) []byte {
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(rand.Int())
	}
	return b
}

func TestPutSavesEverySize(t *testing.T) {
	storage := testkit.NewStorage(t)
	client := newClient(storage.Config)
	for _, size := range []int{0, 1, partSize - 1, partSize, partSize + 1, 2 * partSize, 5*partSize + 7} {
		want := content(size)
		// In pieces of odd sizes, as a program writes them.
		n, err := client.Put(t.Context(), "a/b c+č.bin", iotest.HalfReader(bytes.NewReader(want)))
		if err != nil || n != int64(size) || !bytes.Equal(storage.File("a/b c+č.bin"), want) {
			t.Errorf("size %d: Put = %d, %v, and the file has %d bytes", size, n, err, len(storage.File("a/b c+č.bin")))
		}
	}
	if n := storage.Unfinished(); n != 0 {
		t.Errorf("%d uploads are unfinished", n)
	}
}

// Whatever goes wrong, there must be no file, and no parts that cost money.
func TestPutLeavesNothingBehind(t *testing.T) {
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		before func(w http.ResponseWriter, r *http.Request) bool
		size   int
		end    error // of the content
		want   string
	}{
		"content fails in the first part":  {nil, 10, broken, "broken"},
		"content fails in the third part":  {nil, 2*partSize + 10, broken, "broken"},
		"content is cut off":               {nil, 10, io.ErrUnexpectedEOF, "unexpected EOF"},
		"content is cut off in a part":     {nil, partSize + 10, io.ErrUnexpectedEOF, "unexpected EOF"},
		"content is cut off after a part":  {nil, partSize, io.ErrUnexpectedEOF, "unexpected EOF"},
		"storage refuses a small file":     {refuse("PUT", ""), 10, nil, "403 Forbidden, AccessDenied"},
		"storage refuses the third part":   {refuse("PUT", "partNumber=3"), 5 * partSize, nil, "403 Forbidden, AccessDenied"},
		"storage refuses to complete":      {refuse("POST", "uploadId"), 2 * partSize, nil, "403 Forbidden, AccessDenied"},
		"storage hangs up at a part":       {hangUp("partNumber=2"), 3 * partSize, nil, "cannot reach the storage"},
		"storage is silent at a part":      {silent("partNumber=2"), 3 * partSize, nil, "did not answer within"},
		"error after the answer has begun": {lateError, 2 * partSize, nil, "InternalError"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			storage := testkit.NewStorage(t)
			storage.Before = c.before
			end := c.end
			if end == nil {
				end = io.EOF
			}
			r := io.MultiReader(bytes.NewReader(content(c.size)), iotest.ErrReader(end))
			_, err := newClient(storage.Config).Put(t.Context(), "file", r)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("Put = %v, want %q", err, c.want)
			}
			if storage.Files() != nil || storage.Unfinished() != 0 {
				t.Errorf("left %q and %d unfinished uploads", storage.Files(), storage.Unfinished())
			}
		})
	}
}

func matches(r *http.Request, query string) bool { return strings.Contains(r.URL.RawQuery, query) }

func refuse(method, query string) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != method || !matches(r, query) {
			return false
		}
		testkit.StorageError(w, http.StatusForbidden, "AccessDenied")
		return true
	}
}

func hangUp(query string) func(http.ResponseWriter, *http.Request) bool {
	return func(_ http.ResponseWriter, r *http.Request) bool {
		if matches(r, query) {
			panic(http.ErrAbortHandler)
		}
		return false
	}
}

func silent(query string) func(http.ResponseWriter, *http.Request) bool {
	return func(_ http.ResponseWriter, r *http.Request) bool {
		if matches(r, query) {
			_, _ = io.Copy(io.Discard, r.Body) // or the server does not notice the end
			<-r.Context().Done()
			return true
		}
		return false
	}
}

func lateError(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == "POST" && matches(r, "uploadId") {
		testkit.StorageError(w, http.StatusOK, "InternalError")
		return true
	}
	return false
}

func TestPutStopsWithItsContext(t *testing.T) {
	storage := testkit.NewStorage(t)
	ctx, cancel := context.WithCancel(t.Context())
	storage.Before = func(_ http.ResponseWriter, r *http.Request) bool {
		if matches(r, "partNumber=2") {
			cancel()
		}
		return false
	}
	_, err := newClient(storage.Config).Put(ctx, "file", bytes.NewReader(content(5*partSize)))
	if !errors.Is(err, context.Canceled) || storage.Files() != nil || storage.Unfinished() != 0 {
		t.Errorf("Put = %v, left %q and %d uploads; want canceled and nothing", err, storage.Files(), storage.Unfinished())
	}
}

func TestBusyStorageIsAskedAgain(t *testing.T) {
	storage := testkit.NewStorage(t)
	var requests atomic.Int32
	storage.Before = func(w http.ResponseWriter, _ *http.Request) bool {
		switch requests.Add(1) % 3 {
		case 1:
			testkit.StorageError(w, http.StatusServiceUnavailable, "SlowDown")
		case 2:
			testkit.StorageError(w, http.StatusTooManyRequests, "")
		default:
			return false
		}
		return true
	}
	want := content(3*partSize + 1)
	if _, err := newClient(storage.Config).Put(t.Context(), "file", bytes.NewReader(want)); err != nil || !bytes.Equal(storage.File("file"), want) {
		t.Errorf("Put = %v, and the file has %d bytes; want all of it", err, len(storage.File("file")))
	}
}

func TestListAndGet(t *testing.T) {
	storage := testkit.NewStorage(t)
	client := newClient(storage.Config)
	for _, name := range []string{"a/1", "a/2", "a/3", "a/4", "a/5", "b/1", "b/1.more"} {
		storage.Save(name, []byte(name))
	}
	list, err := client.List(t.Context(), "a/")
	var names []string
	for _, o := range list {
		names = append(names, o.Key)
	}
	if want := []string{"a/1", "a/2", "a/3", "a/4", "a/5"}; err != nil || !slices.Equal(names, want) || list[0].Size != 3 {
		t.Errorf("List = %v, %v; want %q", list, err, want)
	}
	if n, err := client.Size(t.Context(), "b/1"); n != 3 || err != nil {
		t.Errorf("Size = %d, %v; want 3", n, err)
	}
	r, err := client.Get(t.Context(), "b/1")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got, err := io.ReadAll(r); string(got) != "b/1" || err != nil {
		t.Errorf("Get = %q, %v", got, err)
	}
	if _, err := client.Size(t.Context(), "nope"); err == nil || !strings.Contains(err.Error(), "does not have nope") {
		t.Errorf("Size of nothing = %v, want that it is not there", err)
	}
	if _, err := client.Get(t.Context(), "nope"); err == nil || !strings.Contains(err.Error(), "NoSuchKey") {
		t.Errorf("Get of nothing = %v, want NoSuchKey", err)
	}
}

func TestGetNoticesAFileThatIsCutOff(t *testing.T) {
	storage := testkit.NewStorage(t)
	storage.Before = func(w http.ResponseWriter, _ *http.Request) bool {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("half"))
		return true
	}
	r, err := newClient(storage.Config).Get(t.Context(), "file")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := io.ReadAll(r); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("reading = %v, want an unexpected end", err)
	}
}

func TestRules(t *testing.T) {
	storage := testkit.NewStorage(t)
	client := newClient(storage.Config)
	if rules, err := client.Rules(t.Context()); err != nil || rules != nil {
		t.Errorf("Rules = %v, %v; want none", rules, err)
	}
	want := []s3.Rule{{ID: "x", Prefix: "x/", Days: 7}, {ID: "y", Prefix: "y/", Days: 70, Replaced: 5}}
	if err := client.SetRules(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	if rules, err := client.Rules(t.Context()); err != nil || !slices.Equal(rules, want) {
		t.Errorf("Rules = %v, %v; want %v", rules, err, want)
	}
}

// What an upload leaves that was cut off costs money, and no list shows it.
func TestRulesRemoveUnfinishedUploads(t *testing.T) {
	storage := testkit.NewStorage(t)
	if err := newClient(storage.Config).SetRules(t.Context(), []s3.Rule{{ID: "x", Prefix: "x/", Days: 7}, {ID: "y", Prefix: "y/", Days: 7}}); err != nil {
		t.Fatal(err)
	}
	const abort = "<AbortIncompleteMultipartUpload><DaysAfterInitiation>2</DaysAfterInitiation></AbortIncompleteMultipartUpload>"
	if got := storage.Setting("lifecycle"); strings.Count(got, abort) != 2 || strings.Contains(got, "Noncurrent") {
		t.Errorf("rules = %s, want %s in each", got, abort)
	}
}

func TestKeepsVersions(t *testing.T) {
	storage := testkit.NewStorage(t)
	for content, want := range map[string]bool{
		"<VersioningConfiguration/>": false,
		"<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>": true,
	} {
		storage.SetSetting("versioning", content)
		if got, err := newClient(storage.Config).KeepsVersions(t.Context()); err != nil || got != want {
			t.Errorf("KeepsVersions = %t, %v for %s", got, err, content)
		}
	}
}

func TestStorageWithoutVersions(t *testing.T) {
	storage := testkit.NewStorage(t)
	asked := 0
	storage.Before = func(w http.ResponseWriter, _ *http.Request) bool {
		asked++
		testkit.StorageError(w, http.StatusNotImplemented, "NotImplemented")
		return true
	}
	if keeps, err := newClient(storage.Config).KeepsVersions(t.Context()); err != nil || keeps || asked != 1 {
		t.Errorf("KeepsVersions = %t, %v after %d requests; want no after one", keeps, err, asked)
	}
}

// The app may stop while an upload that failed is cleaned up.
func TestStopDuringTheAbortOfAnUpload(t *testing.T) {
	t.Parallel()
	storage := testkit.NewStorage(t)
	ctx, cancel := context.WithCancel(t.Context())
	storage.Before = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == "DELETE" {
			cancel()
			<-r.Context().Done()
			return true
		}
		return refuse("PUT", "partNumber=2")(w, r)
	}
	client := s3.New(storage.Config)
	s3.Hurry(client, partSize, time.Minute)
	start := time.Now()
	_, err := client.Put(ctx, "file", bytes.NewReader(content(3*partSize)))
	if took := time.Since(start); err == nil || took > 5*time.Second {
		t.Errorf("Put = %v after %v, want an error soon", err, took)
	}
}

func TestFileWithTooManyParts(t *testing.T) {
	storage := testkit.NewStorage(t)
	client := newClient(storage.Config)
	s3.LimitParts(client, 3)
	if _, err := client.Put(t.Context(), "fits", bytes.NewReader(content(3*partSize))); err != nil {
		t.Error(err)
	}
	_, err := client.Put(t.Context(), "file", bytes.NewReader(content(3*partSize+1)))
	if err == nil || !strings.Contains(err.Error(), "larger than 3 parts") || len(storage.Files()) != 1 || storage.Unfinished() != 0 {
		t.Errorf("Put = %v, and the storage has %q and %d uploads", err, storage.Files(), storage.Unfinished())
	}
}

// The storage completes an upload, but its answer is lost, so it is asked again and
// knows of no such upload.
func TestAnswerToTheLastRequestIsLost(t *testing.T) {
	storage := testkit.NewStorage(t)
	storage.Before = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != "POST" || !matches(r, "uploadId") || storage.Files() != nil {
			return false
		}
		before := storage.Before
		storage.Before = nil
		storage.ServeHTTP(httptest.NewRecorder(), r)
		storage.Before = before
		panic(http.ErrAbortHandler)
	}
	want := content(2*partSize + 1)
	if n, err := newClient(storage.Config).Put(t.Context(), "file", bytes.NewReader(want)); err != nil || n != int64(len(want)) || !bytes.Equal(storage.File("file"), want) {
		t.Errorf("Put = %d, %v; want no error, because the file is there", n, err)
	}
	// Without the file, it is one.
	storage = testkit.NewStorage(t)
	storage.Before = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == "POST" && matches(r, "uploadId") {
			testkit.StorageError(w, http.StatusNotFound, "NoSuchUpload")
			return true
		}
		return false
	}
	if _, err := newClient(storage.Config).Put(t.Context(), "file", bytes.NewReader(want)); err == nil || !strings.Contains(err.Error(), "NoSuchUpload") {
		t.Errorf("Put = %v, want NoSuchUpload", err)
	}
}

func TestGetGivesUpOnASilentStorage(t *testing.T) {
	storage := testkit.NewStorage(t)
	storage.Before = func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/half") {
			_, _ = w.Write([]byte("half"))
			w.(http.Flusher).Flush()
		}
		<-r.Context().Done()
		return true
	}
	client := newClient(storage.Config)
	if _, err := client.Get(t.Context(), "nothing"); err == nil || !strings.Contains(err.Error(), "sent nothing for") {
		t.Errorf("Get = %v, want that nothing came", err)
	}
	r, err := client.Get(t.Context(), "half")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	time.Sleep(300 * time.Millisecond) // the reader may take its time
	if got, err := io.ReadAll(r); string(got) != "half" || err == nil || !strings.Contains(err.Error(), "sent nothing for") {
		t.Errorf("reading = %q, %v; want that no more came", got, err)
	}
}

func TestVirtualHostAddress(t *testing.T) {
	var hosts []string
	storage := testkit.NewStorage(t)
	storage.Before = func(_ http.ResponseWriter, r *http.Request) bool {
		hosts = append(hosts, r.Host+r.URL.Path)
		return false
	}
	u, _ := url.Parse(storage.Config.Endpoint)
	c := storage.Config
	c.Bucket = "localhost" // so that localhost.… leads to the test
	for _, endpoint := range []string{"http://localhost.localhost:" + u.Port(), "http://127.0.0.1:" + u.Port() + "/"} {
		c.Endpoint = endpoint
		client := newClient(c)
		s3.DialAlways(client, u.Host)
		_, _ = client.Get(t.Context(), "a/b")
	}
	want := []string{"localhost.localhost:" + u.Port() + "/a/b", "127.0.0.1:" + u.Port() + "/localhost/a/b"}
	if !slices.Equal(hosts, want) {
		t.Errorf("asked %q, want %q", hosts, want)
	}
}

func TestCheckEndpointAndBucket(t *testing.T) {
	for endpoint, ok := range map[string]bool{
		"https://s3.example.com": true, "https://s3.example.com/": true, "https://b.s3.example.com:8443": true, "http://127.0.0.1:9000": true,
		"http://localhost:9000": true, "http://s3.example.com": false, "s3.example.com": false, "https://": false, "ftp://127.0.0.1": false,
		"https://key:s3cret@s3.example.com": false, "https://s3.example.com/s3cret": false, "https://s3.example.com?s3cret": false, "https://s3cret\x7f": false,
	} {
		err := s3.CheckEndpoint(endpoint)
		if (err == nil) != ok || err != nil && strings.Contains(err.Error(), "s3cret") {
			t.Errorf("CheckEndpoint(%q) = %v, want ok = %t, without the value", endpoint, err, ok)
		}
	}
	for name, ok := range map[string]bool{"shop-backups": true, "a.b": true, "ab": false, "Shop": false, "a/b": false, "shop-": false} {
		if err := s3.CheckBucket(name); (err == nil) != ok {
			t.Errorf("CheckBucket(%q) = %v, want ok = %t", name, err, ok)
		}
	}
}

// TEST_S3_URL is a real server with an empty bucket, which has to exist:
// http://access:secret@127.0.0.1:9000/bucket.
func TestRealServer(t *testing.T) {
	address := os.Getenv("TEST_S3_URL")
	if address == "" {
		t.Skip("TEST_S3_URL is not set")
	}
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal("TEST_S3_URL is not a valid URL")
	}
	secret, _ := u.User.Password()
	config := s3.Config{Endpoint: u.Scheme + "://" + u.Host, Region: "us-east-1", Bucket: strings.Trim(u.Path, "/"), AccessKey: u.User.Username(), SecretKey: secret}
	client := s3.New(config)
	for name, size := range map[string]int{"test/small č+ &.bin": 10, "test/parts.bin": 17 << 20} {
		want := content(size)
		if n, err := client.Put(t.Context(), name, bytes.NewReader(want)); err != nil || n != int64(size) {
			t.Fatalf("Put = %d, %v", n, err)
		}
		if n, err := client.Size(t.Context(), name); err != nil || n != int64(size) {
			t.Errorf("Size = %d, %v; want %d", n, err, size)
		}
		r, err := client.Get(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, want) {
			t.Errorf("Get = %d bytes, %v; want the same %d", len(got), err, size)
		}
		r.Close()
	}
	if list, err := client.List(t.Context(), "test/"); err != nil || len(list) != 2 || list[1].Key != "test/small č+ &.bin" {
		t.Errorf("List = %v, %v", list, err)
	}
	broken := io.MultiReader(bytes.NewReader(content(9<<20)), iotest.ErrReader(io.ErrUnexpectedEOF))
	if _, err := client.Put(t.Context(), "test/broken", broken); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("Put = %v, want the error of the content", err)
	}
	if _, err := client.Size(t.Context(), "test/broken"); err == nil {
		t.Error("a file that was cut off is there")
	}
	want := []s3.Rule{{ID: "x", Prefix: "x/", Days: 7}, {ID: "y", Prefix: "y/", Days: 70, Replaced: 5}}
	if err := client.SetRules(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	if rules, err := client.Rules(t.Context()); err != nil || !slices.Equal(rules, want) {
		t.Errorf("Rules = %v, %v; want %v", rules, err, want)
	}
	config.SecretKey += "x"
	if _, err := s3.New(config).List(t.Context(), ""); err == nil || !strings.Contains(err.Error(), "SignatureDoesNotMatch") {
		t.Errorf("with a wrong key: %v, want SignatureDoesNotMatch", err)
	}
}
