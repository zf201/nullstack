package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckValue(t *testing.T) {
	const secret = "s3cret"
	for _, c := range []struct {
		name, value string
		good        bool
	}{
		{"DATABASE_URL", "postgres://app:s3cret@127.0.0.1:5432/shop", true},
		{"DATABASE_URL", "postgresql://app:s3cret%40%2F%23@db.example.com/shop?sslmode=require", true},
		{"DATABASE_URL", "postgres://app:s3cret!$&'()*+,;=:@[::1]:5432/shop", true},
		{"DATABASE_URL", "postgres:///shop?host=/var/run/postgresql", true},
		{"DATABASE_URL", "mysql://app:s3cret@127.0.0.1/shop", false},
		{"DATABASE_URL", "host=127.0.0.1 password=s3cret", false},
		{"DATABASE_URL", "postgres://app:s3cret/x@127.0.0.1/shop", false},
		{"DATABASE_URL", "postgres://app:s3cret@x@127.0.0.1/shop", false},
		{"DATABASE_URL", "postgres://app:s3cret#x@127.0.0.1/shop", false},
		{"DATABASE_URL", "postgres://app:s3cret%x@127.0.0.1/shop", false},
		{"DATABASE_URL", "postgres://app:s3cret?x@127.0.0.1/shop", false},
		{"DATABASE_URL", "postgres://app:s3cret%40127.0.0.1/shop", false},
		{"DATABASE_URL", "postgres://127.0.0.1/shop?user=app&password=s3cret", false},
		{"DATABASE_URL", "postgres://app:s3cret@127.0.0.1:99999/shop", false},
		{"DATABASE_URL", "postgres://app:s3cret@127.0.0.1/shop?sslmode=s3cret", false},
		{"SMTP_URL", "smtp://user:s3cret@mail.example.com:587", true},
		{"SMTP_URL", "smtps://user%40example.com:s3cret%2F@mail.example.com", true},
		{"SMTP_URL", "smtp://127.0.0.1:25", true},
		{"SMTP_URL", "smtp://user:s3cret/x@mail.example.com", false},
		{"SMTP_URL", "smtp://user:s3cret#x@mail.example.com", false},
		{"SMTP_URL", "smtp://user:s3cret@mail.example.com/", false},
		{"SMTP_URL", "smtp://user@mail.example.com", false},
		{"SMTP_URL", "smtp://user:s3cret@mail.example.com:0", false},
		{"SMTP_URL", "smtp://", false},
		{"REDIS_URL", "redis://:s3cret@127.0.0.1:6379/0", true},
		{"REDIS_URL", "rediss://cache.example.com", true},
		{"REDIS_URL", "redis://:s3cret/x@127.0.0.1:6379/0", false},
		{"REDIS_URL", "redis://:s3cret#x@127.0.0.1:6379/0", false},
		{"REDIS_URL", "redis://:s3cret@127.0.0.1:6379/s3cret", false},
		{"MAIL_API_KEY", "s3cret/#@", true},
	} {
		err := CheckValue(c.name, c.value)
		if (err == nil) != c.good || err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("CheckValue(%s, %s) = %v; want good: %t, and nothing of the value", c.name, c.value, err, c.good)
		}
	}
}

func TestAdvice(t *testing.T) {
	root := t.TempDir()
	for _, c := range []struct {
		image  string
		server int
		want   string
	}{
		{"postgres:13-alpine", 13, ""},
		{"postgres:13-alpine", 0, ""},
		{"postgis/postgis:16", 17, ""},
		{"postgres:13-alpine", 16, "image: postgres:16-alpine. Then null db up"},
		{"postgres:13-alpine", 18, "the volume at /var/lib/postgresql"},
	} {
		must(t, os.WriteFile(filepath.Join(root, "compose.yaml"), []byte("services:\n  postgres:\n    image: "+c.image+"\n"), 0o600))
		notes := (&Setup{Root: root, server: c.server}).Advice()
		if (len(notes) == 0) != (c.want == "") || len(notes) == 1 && !strings.Contains(notes[0].Fix, c.want) {
			t.Errorf("%s here and %d there: %+v, want %q", c.image, c.server, notes, c.want)
		}
	}
}
