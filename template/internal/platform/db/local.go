package db

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"example.com/app/internal/settings"
)

// Local is a database on this computer.
type Local struct {
	Host, Port, User, Password, Name string
	SSLMode                          string // empty if not set
}

var errIncomplete = errors.New("the database address must name the host, the port and the database, as in postgres://user:password@127.0.0.1:5432/name")

// ParseLocal refuses every address that is not on this computer. The commands
// for development use it before they change or delete anything.
func ParseLocal(address string) (Local, error) {
	u, err := url.Parse(address)
	if err != nil {
		return Local{}, errInvalidURL
	}
	// pgx fills in what is missing from PGHOST, PGPORT, PGDATABASE and the like,
	// which may lead to the database of another project.
	query := u.Query()
	host := cmp.Or(query.Get("host"), u.Hostname())
	port := cmp.Or(query.Get("port"), u.Port())
	name := cmp.Or(query.Get("dbname"), query.Get("database"), strings.Trim(u.Path, "/"))
	if u.Scheme != "postgres" && u.Scheme != "postgresql" || host == "" || name == "" {
		return Local{}, errIncomplete
	}
	if err := CheckAddress(address); err != nil {
		return Local{}, err
	}
	config, err := pgconn.ParseConfig(address)
	if err != nil {
		return Local{}, errors.New("the database address is not valid, or a PG variable in the environment is not, such as PGSERVICE")
	}
	first, _, _ := strings.Cut(host, ",")
	if config.Host != first || config.Database != name {
		return Local{}, errIncomplete // such as an empty option after a full address
	}
	// An address can name several servers, also in its options.
	hosts := []string{config.Host}
	for _, f := range config.Fallbacks {
		hosts = append(hosts, f.Host)
	}
	for _, host := range hosts {
		if ip := net.ParseIP(host); !strings.EqualFold(host, "localhost") && !ip.IsLoopback() {
			return Local{}, fmt.Errorf("this only works on a local database, not on %s", host)
		}
	}
	if strconv.Itoa(int(config.Port)) != port {
		return Local{}, errIncomplete
	}
	return Local{
		Host:     config.Host,
		Port:     port,
		User:     config.User,
		Password: config.Password,
		Name:     config.Database,
		SSLMode:  cmp.Or(query.Get("sslmode"), os.Getenv("PGSSLMODE")), // as pgx reads it
	}, nil
}

// Unreadable is what Describe says of an address that cannot be taken apart.
const Unreadable = "an address that is not valid"

// Describe names the database at address and its servers, for people, and never
// the user or the password.
func Describe(address string) string {
	if CheckAddress(address) != nil {
		return Unreadable
	}
	config, err := pgconn.ParseConfig(address)
	if err != nil {
		return Unreadable
	}
	server := func(host string, port uint16) string { return net.JoinHostPort(host, strconv.Itoa(int(port))) }
	servers := []string{server(config.Host, config.Port)}
	for _, f := range config.Fallbacks { // the same server without TLS is one too
		if s := server(f.Host, f.Port); !slices.Contains(servers, s) {
			servers = append(servers, s)
		}
	}
	return config.Database + " on " + strings.Join(servers, ", ")
}

// Recreate drops the local database at address, with everything in it, and
// creates it again without tables. Clients that are connected to it are cut off.
func Recreate(ctx context.Context, address string) error {
	return onServerOf(ctx, address, func(name string) []string { return []string{dropDatabase + name + force, "CREATE DATABASE " + name} })
}

// Drop drops the local database at address, if it exists, with everything in it.
func Drop(ctx context.Context, address string) error {
	return onServerOf(ctx, address, func(name string) []string { return []string{dropDatabase + name + force} })
}

// Replace drops the local database at address, if it exists, and gives its name to the
// database by of the same server.
func Replace(ctx context.Context, address, by string) error {
	by = pgx.Identifier{by}.Sanitize()
	return onServerOf(ctx, address, func(name string) []string {
		return []string{dropDatabase + name + force, "ALTER DATABASE " + by + " RENAME TO " + name}
	})
}

const dropDatabase, force = "DROP DATABASE IF EXISTS ", " WITH (FORCE)"

// Named returns the address of another database of the same server.
func Named(address, name string) (string, error) {
	if err := CheckAddress(address); err != nil {
		return "", err
	}
	u, err := url.Parse(address)
	if err != nil {
		return "", errInvalidURL
	}
	options := slices.DeleteFunc(strings.Split(u.RawQuery, "&"), func(option string) bool {
		return strings.HasPrefix(option, "dbname=") || strings.HasPrefix(option, "database=") // which win over the path
	})
	u.Path, u.RawPath, u.RawQuery = "/"+name, "", strings.Join(options, "&")
	return u.String(), nil
}

// onServerOf runs statements about the local database at address, whose name they
// get in quotes.
func onServerOf(ctx context.Context, address string, statements func(name string) []string) error {
	local, err := ParseLocal(address)
	if err != nil {
		return err
	}
	// Postgres cannot drop the database one is connected to.
	const maintenance = "postgres"
	if local.Name == maintenance {
		return errors.New("the database address must name the app's own database, not " + maintenance)
	}
	config, err := pgx.ParseConfig(address)
	if err != nil {
		return errInvalidURL
	}
	config.Database = maintenance
	config.ConnectTimeout = settings.DatabaseConnectTimeout
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return fmt.Errorf("cannot reach the database: %w", err)
	}
	defer conn.Close(context.WithoutCancel(ctx))

	for _, sql := range statements(pgx.Identifier{local.Name}.Sanitize()) {
		if _, err := conn.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}
