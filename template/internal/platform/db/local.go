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
	conn, local, err := connectToServer(ctx, address)
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	name := pgx.Identifier{local.Name}.Sanitize()
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
		return err
	}
	_, err = conn.Exec(ctx, "CREATE DATABASE "+name)
	return err
}

// Drop drops the database name on the server of the local address, with everything in
// it. That it does not exist is no error.
func Drop(ctx context.Context, address, name string) error {
	conn, _, err := connectToServer(ctx, address)
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	_, err = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	return err
}

// CreateLimited creates the database name on the server of the local address, for
// content that may have been made to do harm, and returns its address. The user in that
// is no superuser, who could run programs on the server and read its files. It can
// change nothing outside this database, and has the password of the user in address.
func CreateLimited(ctx context.Context, address, name string) (limited string, err error) {
	conn, local, err := connectToServer(ctx, address)
	if err != nil {
		return "", err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	isSuperuser := func(user string) (is bool, err error) {
		err = conn.QueryRow(ctx, "SELECT rolsuper FROM pg_roles WHERE rolname = $1", user).Scan(&is)
		return is, err
	}

	user := local.User
	is, err := isSuperuser(user)
	if err != nil {
		return "", err
	}
	if is {
		user = user[:min(len(user), 40)] + "_restored"
		var create string // the server puts the values into quotes, which this statement cannot have as parameters
		if err := conn.QueryRow(ctx, "SELECT format('CREATE ROLE %I LOGIN PASSWORD %L', $1::text, $2::text)", user, local.Password).Scan(&create); err != nil {
			return "", err
		}
		if _, err := conn.Exec(ctx, create); err != nil {
			// It is there from the last time, or somebody else makes it right now.
			if is, lookErr := isSuperuser(user); lookErr != nil {
				return "", err
			} else if is {
				return "", fmt.Errorf("the database user %s is a superuser, but it is for content that is not to be trusted", user)
			}
		}
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+" OWNER "+pgx.Identifier{user}.Sanitize()); err != nil {
		return "", err
	}
	return replaceNames(address, user, local.Password, name)
}

// replaceNames returns the address with another user and database.
func replaceNames(address, user, password, name string) (string, error) {
	u, err := url.Parse(address)
	if err != nil {
		return "", errInvalidURL
	}
	options := slices.DeleteFunc(strings.Split(u.RawQuery, "&"), func(option string) bool {
		key, _, _ := strings.Cut(option, "=")
		return slices.Contains([]string{"user", "dbname", "database"}, key) // which win over what comes before them
	})
	u.User = url.UserPassword(user, password)
	u.Path, u.RawPath, u.RawQuery = "/"+name, "", strings.Join(options, "&")
	return u.String(), nil
}

// connectToServer connects to the server of the local database at address, but not to
// that database, which Postgres could not drop then.
func connectToServer(ctx context.Context, address string) (*pgx.Conn, Local, error) {
	local, err := ParseLocal(address)
	if err != nil {
		return nil, local, err
	}
	const maintenance = "postgres"
	if local.Name == maintenance {
		return nil, local, errors.New("the database address must name the app's own database, not " + maintenance)
	}
	config, err := pgx.ParseConfig(address)
	if err != nil {
		return nil, local, errInvalidURL
	}
	config.Database = maintenance
	config.ConnectTimeout = settings.DatabaseConnectTimeout
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return nil, local, fmt.Errorf("cannot reach the database: %w", err)
	}
	return conn, local, nil
}
