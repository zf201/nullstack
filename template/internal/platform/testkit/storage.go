package testkit

import (
	"cmp"
	"crypto/md5" //nolint:gosec // the protocol of S3 names files by it
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"example.com/app/internal/platform/s3"
)

// Storage is an S3-compatible server with one empty bucket. It does not check
// signatures: the tests of package s3 do.
type Storage struct {
	Config s3.Config
	// Before sees each request before the server does, if it is set. It may answer in
	// its place, as a storage that fails, and then returns true. Set it before the
	// first request.
	Before func(w http.ResponseWriter, r *http.Request) bool

	mu       sync.Mutex
	files    map[string][]byte
	uploads  map[string]map[int][]byte // parts by upload and number
	settings map[string][]byte         // of the bucket, such as its lifecycle
	started  int
}

// NewStorage starts a Storage, which stops after the test.
func NewStorage(t testing.TB) *Storage {
	t.Helper()
	s := &Storage{files: map[string][]byte{}, uploads: map[string]map[int][]byte{}, settings: map[string][]byte{}}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	s.Config = s3.Config{Endpoint: server.URL, Region: "eu-1", Bucket: "test-backups", AccessKey: "test-access", SecretKey: "s3cret-storage"}
	return s
}

// Files returns the names of the files, sorted.
func (s *Storage) Files() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.files))
}

// File returns the content of a file. Save replaces it.
func (s *Storage) File(name string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files[name]
}

// Save puts a file there without a request.
func (s *Storage) Save(name string, content []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[name] = content
}

// Setting returns the XML of a setting of the bucket: lifecycle or versioning. SetSetting
// replaces it without a request.
func (s *Storage) Setting(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.settings[name])
}

func (s *Storage) SetSetting(name, content string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings[name] = []byte(content)
}

// Unfinished returns how many uploads in parts were neither completed nor aborted.
func (s *Storage) Unfinished() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.uploads)
}

func (s *Storage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.Before != nil && s.Before(w, r) {
		return
	}
	content, err := io.ReadAll(r.Body)
	if err != nil {
		return // the client is gone
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path, inBucket := strings.CutPrefix(r.URL.Path, "/"+s.Config.Bucket+"/")
	sum := sha256.Sum256(content)
	switch {
	case !inBucket:
		StorageError(w, http.StatusNotFound, "NoSuchBucket")
	case r.Header.Get("X-Amz-Content-Sha256") != hex.EncodeToString(sum[:]):
		StorageError(w, http.StatusBadRequest, "XAmzContentSHA256Mismatch")
	case path == "":
		s.bucket(w, r, content)
	default:
		s.file(w, r, path, content)
	}
}

func (s *Storage) bucket(w http.ResponseWriter, r *http.Request, content []byte) {
	query := r.URL.Query()
	for _, setting := range []string{"lifecycle", "versioning"} {
		if !query.Has(setting) {
			continue
		}
		if sum := md5.Sum(content); r.Method == "PUT" && r.Header.Get("Content-Md5") != base64.StdEncoding.EncodeToString(sum[:]) { //nolint:gosec // see above
			StorageError(w, http.StatusBadRequest, "InvalidDigest")
		} else if r.Method == "PUT" {
			s.settings[setting] = content
		} else if s.settings[setting] == nil && setting == "lifecycle" {
			StorageError(w, http.StatusNotFound, "NoSuchLifecycleConfiguration")
		} else {
			_, _ = w.Write(s.settings[setting])
		}
		return
	}
	// Two on a page, so that every longer list has several.
	page := struct {
		XMLName               xml.Name `xml:"ListBucketResult"`
		Contents              []s3.Object
		NextContinuationToken string `xml:",omitempty"`
	}{}
	for _, name := range slices.Sorted(maps.Keys(s.files)) {
		if !strings.HasPrefix(name, query.Get("prefix")) || name <= query.Get("continuation-token") {
			continue
		}
		if len(page.Contents) == 2 {
			page.NextContinuationToken = page.Contents[1].Key
			break
		}
		page.Contents = append(page.Contents, s3.Object{Key: name, Size: int64(len(s.files[name]))})
	}
	_ = xml.NewEncoder(w).Encode(page)
}

func (s *Storage) file(w http.ResponseWriter, r *http.Request, name string, content []byte) {
	query := r.URL.Query()
	upload := query.Get("uploadId")
	if upload != "" && s.uploads[upload] == nil {
		StorageError(w, http.StatusNotFound, "NoSuchUpload")
		return
	}
	switch {
	case r.Method == "POST" && query.Has("uploads"):
		s.started++
		upload = strconv.Itoa(s.started)
		s.uploads[upload] = map[int][]byte{}
		fmt.Fprintf(w, "<InitiateMultipartUploadResult><UploadId>%s</UploadId></InitiateMultipartUploadResult>", upload)
	case r.Method == "PUT" && upload != "":
		number, _ := strconv.Atoi(query.Get("partNumber"))
		s.uploads[upload][number] = content
		w.Header().Set("ETag", etag(content))
	case r.Method == "POST" && upload != "":
		var list struct {
			Part []struct {
				PartNumber int
				ETag       string
			}
		}
		var whole []byte
		err := xml.Unmarshal(content, &list)
		for i, part := range list.Part {
			stored := s.uploads[upload][part.PartNumber]
			if part.PartNumber != i+1 || part.ETag != etag(stored) {
				err = cmp.Or(err, io.ErrUnexpectedEOF)
			}
			whole = append(whole, stored...)
		}
		if err != nil || len(list.Part) != len(s.uploads[upload]) {
			StorageError(w, http.StatusBadRequest, "InvalidPart")
			return
		}
		s.files[name] = whole
		delete(s.uploads, upload)
	case r.Method == "DELETE" && upload != "":
		delete(s.uploads, upload)
		w.WriteHeader(http.StatusNoContent)
	case r.Method == "PUT":
		s.files[name] = content
	case r.Method == "GET":
		found, ok := s.files[name]
		if !ok {
			StorageError(w, http.StatusNotFound, "NoSuchKey")
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(found)))
		_, _ = w.Write(found)
	default: // such as deleting a file, which the app's key may not
		StorageError(w, http.StatusForbidden, "AccessDenied")
	}
}

// StorageError answers as S3 does when it refuses a request.
func StorageError(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	fmt.Fprintf(w, "<Error><Code>%s</Code><Message>refused by the test</Message></Error>", code)
}

func etag(content []byte) string {
	return fmt.Sprintf(`"%x"`, md5.Sum(content)) //nolint:gosec // see above
}
