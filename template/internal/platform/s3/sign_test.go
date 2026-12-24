package s3

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// The examples in "Signature Calculations for the Authorization Header: Transferring
// Payload in a Single Chunk" of the documentation of Amazon S3.
func TestSignatureOfTheDocumentedExamples(t *testing.T) {
	config := Config{Region: "us-east-1", AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
	const bucket = "https://examplebucket.s3.amazonaws.com"
	for name, c := range map[string]struct {
		method, address string
		header          map[string]string
		content         string
		signature       string
	}{
		"get a file": {"GET", bucket + "/test.txt", map[string]string{"Range": "bytes=0-9"}, "",
			"f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"},
		"save a file": {"PUT", bucket + "/" + escape("test$file.text"),
			map[string]string{"Date": "Fri, 24 May 2013 00:00:00 GMT", "x-amz-storage-class": "REDUCED_REDUNDANCY"}, "Welcome to Amazon S3.",
			"98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd"},
		"get the rules": {"GET", bucket + "/?lifecycle=", nil, "",
			"fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543"},
		"list": {"GET", bucket + "/?max-keys=2&prefix=J", nil, "",
			"34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7"},
	} {
		r, err := http.NewRequest(c.method, c.address, nil)
		if err != nil {
			t.Fatal(err)
		}
		for name, value := range c.header {
			r.Header.Set(name, value)
		}
		config.sign(r, []byte(c.content), time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
		_, got, _ := strings.Cut(r.Header.Get("Authorization"), "Signature=")
		if got != c.signature {
			t.Errorf("%s: signature = %s, want %s", name, got, c.signature)
		}
	}
}
