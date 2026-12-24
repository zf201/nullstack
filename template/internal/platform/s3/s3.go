// Package s3 keeps files in storage that speaks the protocol of Amazon S3, which
// many providers have. It knows only what the app needs.
package s3

import (
	"bytes"
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"example.com/app/internal/settings"
)

// Config says where a bucket is, and with which key it is used.
type Config struct {
	// Endpoint is the address of the storage, without the bucket. If the provider
	// wants the bucket in the name of the host, it starts with it:
	// https://my-bucket.s3.example.com.
	Endpoint             string
	Region, Bucket       string
	AccessKey, SecretKey string
}

// CheckEndpoint says what is wrong with an endpoint, without showing it. The rest of
// the message follows the name of the setting.
func CheckEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("must look like https://s3.eu-1.example.com, with nothing after the host")
	}
	// The key is not sent, but what is in the bucket is.
	local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && (u.Scheme != "http" || !local) {
		return errors.New("must start with https://")
	}
	return nil
}

var bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

// CheckBucket is as CheckEndpoint, for the name of a bucket.
func CheckBucket(name string) error {
	if !bucketName.MatchString(name) {
		return errors.New("must be the name of a bucket: 3 to 63 lower-case letters, digits, dots and -")
	}
	return nil
}

// Client uses one bucket. It can be used by many goroutines at once.
type Client struct {
	config   Config
	base     string // the address of the bucket, without a / at the end
	http     *http.Client
	partSize int
	maxParts int           // the protocol allows no more than 10,000
	timeout  time.Duration // of one attempt at a request
	pauses   []time.Duration
}

// New returns a client for a config that was checked. It connects to nothing.
func New(c Config) *Client {
	base := strings.TrimSuffix(c.Endpoint, "/")
	if u, err := url.Parse(c.Endpoint); err != nil || !strings.HasPrefix(u.Host, c.Bucket+".") {
		base += "/" + c.Bucket
	}
	return &Client{
		config: c, base: base, partSize: settings.StoragePartSize, maxParts: 10_000, timeout: settings.StorageTimeout,
		pauses: []time.Duration{time.Second, 5 * time.Second},
		// The signature holds for one address only, so following would not work.
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

// Error is what the storage answered in place of what was asked for.
type Error struct {
	Status        int
	Code, Message string // may be empty
}

func (e *Error) Error() string {
	text := "the storage answered " + strconv.Itoa(e.Status) + " " + http.StatusText(e.Status)
	if e.Code != "" {
		text += ", " + e.Code + ": " + e.Message
	}
	if e.Status >= 300 && e.Status < 400 {
		text += " (are the endpoint and the region right?)"
	}
	return text
}

// mayPass tells whether the same request may work a moment later.
func (e *Error) mayPass() bool {
	return e.Status >= 500 && e.Status != http.StatusNotImplemented || e.Status == http.StatusTooManyRequests
}

// Put saves all of r under key, and returns its size. It holds one part at a time in
// memory. The file appears complete or not at all: if r fails, so does Put, with the
// error of r, and nothing is saved.
func (c *Client) Put(ctx context.Context, key string, r io.Reader) (size int64, err error) {
	part := make([]byte, c.partSize)
	n, last, err := fill(r, part)
	if err != nil {
		return 0, err
	}
	if last {
		_, _, err := c.call(ctx, "PUT", key, nil, part[:n])
		return int64(n), err
	}

	content, _, err := c.call(ctx, "POST", key, url.Values{"uploads": {""}}, nil)
	if err != nil {
		return 0, err
	}
	var upload struct {
		ID string `xml:"UploadId"`
	}
	if err := xml.Unmarshal(content, &upload); err != nil || upload.ID == "" {
		return 0, errors.New("the storage did not start the upload in parts")
	}
	id := url.Values{"uploadId": {upload.ID}}
	defer func() {
		if err != nil { // also when ctx has ended
			end, cancel := context.WithTimeout(context.WithoutCancel(ctx), settings.StorageAbortTimeout)
			defer cancel()
			defer context.AfterFunc(ctx, func() { // the app stops, maybe already
				if errors.Is(ctx.Err(), context.Canceled) {
					time.AfterFunc(settings.StorageStopTimeout, cancel)
				}
			})()
			_, _, _ = c.call(end, "DELETE", key, id, nil) // or else the rules of the bucket remove the parts
		}
	}()

	type done struct {
		PartNumber int
		ETag       string
	}
	var parts struct {
		XMLName xml.Name `xml:"CompleteMultipartUpload"`
		Part    []done
	}
	for {
		number := len(parts.Part) + 1
		if number > c.maxParts {
			return 0, fmt.Errorf("the file is larger than %d parts of settings.StoragePartSize", c.maxParts)
		}
		query := url.Values{"uploadId": {upload.ID}, "partNumber": {strconv.Itoa(number)}}
		_, header, err := c.call(ctx, "PUT", key, query, part[:n])
		if err != nil {
			return 0, err
		}
		size += int64(n)
		parts.Part = append(parts.Part, done{number, header.Get("ETag")})
		if last {
			break
		}
		if n, last, err = fill(r, part); err != nil {
			return 0, err
		}
		if n == 0 {
			break
		}
	}
	list, err := xml.Marshal(parts)
	if err != nil {
		return 0, err
	}
	_, _, err = c.call(ctx, "POST", key, id, list)
	if e, ok := errors.AsType[*Error](err); ok && e.Code == "NoSuchUpload" {
		// The attempt before this one did it, but its answer was lost.
		if saved, sizeErr := c.Size(ctx, key); sizeErr == nil && saved == size {
			return size, nil
		}
	}
	return size, err
}

// fill reads until the part is full or r ends. Unlike io.ReadFull it does not take
// an io.ErrUnexpectedEOF of r, whose source was cut off, for the end.
func fill(r io.Reader, part []byte) (n int, last bool, err error) {
	for n < len(part) && err == nil {
		var more int
		more, err = r.Read(part[n:])
		n += more
	}
	if err == io.EOF {
		return n, true, nil
	}
	return n, false, err
}

// Get opens the file under key. Its end is io.EOF only if all of it was read. It may
// take long, but reading fails if nothing comes for a while.
func (c *Client) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	silence := time.AfterFunc(c.timeout, func() { cancel(fmt.Errorf("the storage sent nothing for %v", c.timeout)) })
	res, err := c.send(ctx, "GET", key, nil, nil) //nolint:bodyclose // download.Close does
	silence.Stop()
	if err != nil {
		err = cmp.Or(context.Cause(ctx), err)
		cancel(nil)
		return nil, err
	}
	return &download{ctx, cancel, res.Body, silence, c.timeout}, nil
}

type download struct {
	ctx     context.Context
	cancel  context.CancelCauseFunc
	body    io.ReadCloser
	silence *time.Timer // runs only while Read waits: what the reader does may take long
	timeout time.Duration
}

func (d *download) Read(p []byte) (int, error) {
	d.silence.Reset(d.timeout)
	n, err := d.body.Read(p)
	d.silence.Stop()
	if err != nil && !errors.Is(err, io.EOF) {
		err = cmp.Or(context.Cause(d.ctx), err)
	}
	return n, err
}

func (d *download) Close() error {
	d.cancel(nil)
	return d.body.Close()
}

// Size returns the size of the file under key. It asks for a list, because HEAD needs
// the right to read the file, which the app does not have.
func (c *Client) Size(ctx context.Context, key string) (int64, error) {
	found, err := c.List(ctx, key)
	if err != nil {
		return 0, err
	}
	for _, o := range found {
		if o.Key == key {
			return o.Size, nil
		}
	}
	return 0, fmt.Errorf("the storage does not have %s", key)
}

// Object is a file in a list.
type Object struct {
	Key  string
	Size int64
}

// List returns the files whose keys start with prefix, sorted by key.
func (c *Client) List(ctx context.Context, prefix string) (all []Object, err error) {
	query := url.Values{"list-type": {"2"}, "prefix": {prefix}}
	for {
		content, _, err := c.call(ctx, "GET", "", query, nil)
		if err != nil {
			return nil, err
		}
		var page struct {
			XMLName  xml.Name `xml:"ListBucketResult"`
			Contents []Object
			Next     string `xml:"NextContinuationToken"`
		}
		if err := xml.Unmarshal(content, &page); err != nil {
			return nil, fmt.Errorf("the storage answered with something else than a list: %w", err)
		}
		all = append(all, page.Contents...)
		if page.Next == "" {
			return all, nil
		}
		query.Set("continuation-token", page.Next)
	}
}

// call sends a request, a few times if the storage does not answer or is busy, and
// returns the content of the answer.
func (c *Client) call(ctx context.Context, method, key string, query url.Values, content []byte) (answer []byte, header http.Header, err error) {
	for attempt := 0; ; attempt++ {
		answer, header, err = c.callOnce(ctx, method, key, query, content)
		refused, answered := errors.AsType[*Error](err)
		if err == nil || answered && !refused.mayPass() || attempt == len(c.pauses) {
			return answer, header, err
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(c.pauses[attempt]):
		}
	}
}

func (c *Client) callOnce(ctx context.Context, method, key string, query url.Values, content []byte) ([]byte, http.Header, error) {
	limited, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	res, err := c.send(limited, method, key, query, content)
	if err == nil {
		defer res.Body.Close()
		var answer []byte
		if answer, err = io.ReadAll(io.LimitReader(res.Body, 8<<20)); err == nil {
			// It may notice an error only after it has begun to answer.
			if e := readError(answer); e.Code != "" {
				e.Status = http.StatusInternalServerError
				return nil, nil, e
			}
			return answer, res.Header, nil
		}
	}
	if limited.Err() != nil && ctx.Err() == nil {
		err = fmt.Errorf("the storage did not answer within %v", c.timeout)
	}
	return nil, nil, err
}

// send makes one attempt at a request. Every answer but a success is an error.
func (c *Client) send(ctx context.Context, method, key string, query url.Values, content []byte) (*http.Response, error) {
	address := c.base + "/" + strings.ReplaceAll(escape(key), "%2F", "/")
	if len(query) > 0 {
		address += "?" + strings.ReplaceAll(query.Encode(), "+", "%20")
	}
	r, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(content))
	if err != nil {
		return nil, errors.New("the address of the storage is not valid")
	}
	if query.Has("lifecycle") && method == "PUT" {
		r.Header.Set("Content-Md5", md5Of(content))
	}
	c.config.sign(r, content, time.Now())
	res, err := c.http.Do(r)
	if err != nil {
		if e, ok := errors.AsType[*url.Error](err); ok {
			err = e.Err // without the address, which is long
		}
		return nil, fmt.Errorf("cannot reach the storage: %w", err)
	}
	if res.StatusCode/100 == 2 {
		return res, nil
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10)) // it is an error already
	e := readError(answer)
	e.Status = res.StatusCode
	return nil, e
}

// readError finds the error that an answer holds, if it holds one.
func readError(answer []byte) *Error {
	var e struct {
		XMLName       xml.Name `xml:"Error"`
		Code, Message string
	}
	if xml.Unmarshal(answer, &e) != nil {
		return &Error{}
	}
	return &Error{Code: e.Code, Message: e.Message}
}
