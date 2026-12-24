package db

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"example.com/app/internal/settings"
)

// tlsSettings are the options of an address that psql and pg_dump need too, by the
// name under which these read them from the environment.
var tlsSettings = map[string]string{
	"sslmode": "PGSSLMODE", "sslrootcert": "PGSSLROOTCERT", "sslcert": "PGSSLCERT", "sslkey": "PGSSLKEY",
	"channel_binding": "PGCHANNELBINDING",
}

// ToolEnvironment leads a program of Postgres, such as psql or pg_dump, to the
// database at address, and to no other. All inherited PG variables go, because some
// win over PGHOST, such as PGHOSTADDR and PGSERVICE. Only those of TLS stay, which
// pgx reads too. The address, with its password, must not be an argument: other users
// of the computer can see those.
func ToolEnvironment(inherited []string, address string) ([]string, error) {
	if err := CheckAddress(address); err != nil {
		return nil, err
	}
	config, err := pgconn.ParseConfig(address)
	if err != nil {
		return nil, errInvalidURL
	}
	// An address can name several servers. The same one without TLS is a fallback too.
	hosts, ports := []string{config.Host}, []string{strconv.Itoa(int(config.Port))}
	for _, f := range config.Fallbacks {
		port := strconv.Itoa(int(f.Port))
		if last := len(hosts) - 1; f.Host != hosts[last] || port != ports[last] {
			hosts, ports = append(hosts, f.Host), append(ports, port)
		}
	}
	set := map[string]string{
		"PGHOST": strings.Join(hosts, ","), "PGPORT": strings.Join(ports, ","),
		"PGUSER": config.User, "PGPASSWORD": config.Password, "PGDATABASE": config.Database,
		"PGCONNECT_TIMEOUT": strconv.Itoa(int(settings.DatabaseConnectTimeout.Seconds())),
	}
	u, err := url.Parse(address)
	if err != nil {
		return nil, errInvalidURL
	}
	for pair := range strings.SplitSeq(u.RawQuery, "&") {
		option, value, _ := strings.Cut(pair, "=")
		// As Postgres and pgx read it: a "+" is no space here.
		if value, err := url.PathUnescape(value); err == nil && tlsSettings[option] != "" {
			set[tlsSettings[option]] = value
		}
	}

	env := slices.DeleteFunc(slices.Clone(inherited), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		_, replaced := set[name]
		return replaced || strings.HasPrefix(name, "PG") && !strings.HasPrefix(name, "PGSSL")
	})
	for name, value := range set {
		if value != "" {
			env = append(env, name+"="+value)
		}
	}
	return env, nil
}

// Major reads the first number of a version of Postgres or its programs:
// 19beta1 is 19, and what does not start with a number is 0.
func Major(version string) int {
	end := strings.IndexFunc(version+".", func(r rune) bool { return r < '0' || r > '9' })
	n, _ := strconv.Atoi(version[:end])
	return n
}

// Container returns the ID of the Docker container in which this database runs.
func (l Local) Container(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", "ps", "--quiet", "--filter", "publish="+l.Port).Output()
	if err != nil {
		return "", fmt.Errorf("docker ps: %w", err)
	}
	ids := strings.Fields(string(out))
	if len(ids) != 1 {
		return "", errors.New("no container of Docker is at port " + l.Port)
	}
	return ids[0], nil
}
