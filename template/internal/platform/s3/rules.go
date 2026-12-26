package s3

import (
	"context"
	"crypto/md5" //nolint:gosec // the protocol wants this checksum; it protects nothing
	"encoding/base64"
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// Rule says after how many days the storage itself removes files.
type Rule struct {
	ID     string
	Prefix string // of the keys for which it holds
	Days   int    // 0 if it removes nothing by age
	// Replaced is after how many days it removes what was replaced or deleted, in a
	// bucket that keeps versions. 0 is never.
	Replaced int
	// OnlyUploads is a rule for nothing but uploads that were never finished. Some
	// providers give each new bucket one.
	OnlyUploads bool
	Off         bool
}

// lifecycle and lifecycleRule are the XML in which S3 has the rules. Others are the
// parts that this package does not know.
type lifecycle struct {
	XMLName xml.Name        `xml:"LifecycleConfiguration"`
	Rules   []lifecycleRule `xml:"Rule"`
}

type lifecycleRule struct {
	ID         string
	Prefix     string `xml:",omitempty"` // where old servers have it
	Filter     struct{ Prefix string }
	Status     string
	Expiration *struct{ Days int }
	Noncurrent *struct {
		Days int `xml:"NoncurrentDays"`
	} `xml:"NoncurrentVersionExpiration"`
	Abort *struct {
		Days int `xml:"DaysAfterInitiation"`
	} `xml:"AbortIncompleteMultipartUpload"`
	Others []struct{ XMLName xml.Name } `xml:",any"`
}

// Rules returns the rules of the bucket.
func (c *Client) Rules(ctx context.Context) (rules []Rule, err error) {
	content, _, err := c.call(ctx, "GET", "", url.Values{"lifecycle": {""}}, nil)
	if e, ok := errors.AsType[*Error](err); ok && e.Status == http.StatusNotFound && e.Code != "NoSuchBucket" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var found lifecycle
	if err := xml.Unmarshal(content, &found); err != nil {
		return nil, err
	}
	for _, r := range found.Rules {
		rule := Rule{ID: r.ID, Prefix: r.Prefix + r.Filter.Prefix, Off: r.Status != "Enabled"}
		rule.OnlyUploads = r.Abort != nil && r.Expiration == nil && r.Noncurrent == nil && len(r.Others) == 0
		if r.Expiration != nil {
			rule.Days = r.Expiration.Days
		}
		if r.Noncurrent != nil {
			rule.Replaced = r.Noncurrent.Days
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

// KeepsVersions tells whether the bucket keeps files that were replaced or deleted, or
// once did. A storage that does not know the question keeps none.
func (c *Client) KeepsVersions(ctx context.Context) (bool, error) {
	content, _, err := c.call(ctx, "GET", "", url.Values{"versioning": {""}}, nil)
	if e, ok := errors.AsType[*Error](err); ok && e.Status == http.StatusNotImplemented {
		return false, nil
	}
	return strings.Contains(string(content), "<Status>"), err
}

// abortDays is when the storage forgets an upload that was cut off.
const abortDays = 2

// SetRules replaces all rules of the bucket.
func (c *Client) SetRules(ctx context.Context, rules []Rule) error {
	var all lifecycle
	for _, rule := range rules {
		r := lifecycleRule{ID: rule.ID, Status: "Enabled", Expiration: &struct{ Days int }{rule.Days}}
		r.Filter.Prefix = rule.Prefix
		r.Abort = &struct {
			Days int `xml:"DaysAfterInitiation"`
		}{abortDays}
		if rule.Replaced > 0 {
			r.Noncurrent = &struct {
				Days int `xml:"NoncurrentDays"`
			}{rule.Replaced}
		}
		all.Rules = append(all.Rules, r)
	}
	content, err := xml.Marshal(all)
	if err != nil {
		return err
	}
	_, _, err = c.call(ctx, "PUT", "", url.Values{"lifecycle": {""}}, content)
	return err
}

func md5Of(content []byte) string {
	sum := md5.Sum(content) //nolint:gosec // see above
	return base64.StdEncoding.EncodeToString(sum[:])
}
