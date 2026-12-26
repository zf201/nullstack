package project

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// SettingsFile holds what an app uses, as constants, seen from the folder of the project.
const SettingsFile = "internal/settings/settings.go"

// Settings are the constants of a project that decide what its server needs.
type Settings struct {
	UsesSMTP, UsesBackups                             bool
	CacheStore, MailFrom, AlertEmail, BackupPublicKey string
}

// ReadSettings reads them from the code. What it does not find there is as in a new project.
func ReadSettings(root string) (Settings, error) {
	s := Settings{UsesSMTP: true, UsesBackups: true, CacheStore: "postgres"}
	parsed, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, filepath.FromSlash(SettingsFile)), nil, parser.SkipObjectResolution)
	if err != nil {
		return s, fmt.Errorf("cannot read the settings of the app: %w", err)
	}
	flags := map[string]*bool{"UsesSMTP": &s.UsesSMTP, "UsesBackups": &s.UsesBackups}
	texts := map[string]*string{"CacheStore": &s.CacheStore, "MailFrom": &s.MailFrom, "AlertEmail": &s.AlertEmail, "BackupPublicKey": &s.BackupPublicKey}
	ast.Inspect(parsed, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok || len(spec.Names) != len(spec.Values) {
			return true
		}
		for i, name := range spec.Names {
			if flag := flags[name.Name]; flag != nil {
				if value, ok := spec.Values[i].(*ast.Ident); ok {
					*flag = value.Name == "true"
				}
			}
			if text := texts[name.Name]; text != nil {
				if value, ok := literal(spec.Values[i]); ok {
					*text = value
				}
			}
		}
		return true
	})
	return s, nil
}

// literal returns a text that may be put together from several with +.
func literal(e ast.Expr) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		text, err := strconv.Unquote(e.Value)
		return text, err == nil && e.Kind == token.STRING
	case *ast.BinaryExpr:
		left, okLeft := literal(e.X)
		right, okRight := literal(e.Y)
		return left + right, okLeft && okRight && e.Op == token.ADD
	}
	return "", false
}

// Environment returns the names of the settings that production needs in the environment,
// besides those that null setup makes itself.
func (s Settings) Environment() []string {
	names := []string{"DATABASE_URL"}
	if s.UsesSMTP {
		names = append(names, "SMTP_URL")
	} else {
		names = append(names, "MAIL_API_KEY")
	}
	if s.CacheStore == "redis" {
		names = append(names, "REDIS_URL")
	}
	if s.UsesBackups {
		names = append(names, "BACKUP_ENDPOINT", "BACKUP_REGION", "BACKUP_BUCKET", "BACKUP_ACCESS_KEY", "BACKUP_SECRET_KEY")
	}
	return names
}

var exampleAddress = regexp.MustCompile(`(?i)[@.]example(\.(com|org|net))?>?\s*$`)

// Constants returns the names of the constants that production refuses as they are.
func (s Settings) Constants() (names []string) {
	refused := func(address string) bool { return address == "" || exampleAddress.MatchString(address) }
	if refused(s.MailFrom) {
		names = append(names, "MailFrom")
	}
	if s.UsesBackups && refused(s.AlertEmail) {
		names = append(names, "AlertEmail")
	}
	if s.UsesBackups && s.BackupPublicKey == "" {
		names = append(names, "BackupPublicKey")
	}
	return names
}

var (
	envName    = regexp.MustCompile(`(?m)^([A-Z_][A-Z0-9_]*)=`)
	usual      = regexp.MustCompile(`^[A-Za-z0-9._~/-]*[A-Za-z0-9]$`)
	moduleLine = regexp.MustCompile(`(?m)^module\s+"?([^\s"]+)`)
)

// EnvironmentNames returns the settings that the app reads, as .env.example lists them.
func EnvironmentNames(root string) (names []string, err error) {
	content, err := os.ReadFile(filepath.Join(root, ".env.example"))
	if err != nil {
		return nil, err
	}
	for _, m := range envName.FindAllStringSubmatch(string(content), -1) {
		names = append(names, m[1])
	}
	return names, nil
}

// Module returns the path of the project's Go module, and its last part, which is the name
// of the project.
func Module(root string) (path, name string, err error) {
	content, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", "", err
	}
	m := moduleLine.FindStringSubmatch(string(content))
	if m == nil {
		return "", "", fmt.Errorf("go.mod in %s has no line with module", root)
	}
	if !usual.MatchString(m[1]) {
		return "", "", errors.New("the line with module in go.mod has characters that the path of a module cannot have")
	}
	return m[1], m[1][strings.LastIndex(m[1], "/")+1:], nil
}
