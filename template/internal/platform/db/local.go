package db

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"example.com/app/internal/settings"
)

// Local is a database on this computer.
type Local struct {
	Host, Port, User, Password, Name string
}

// ParseLocal refuses every address that is not on this computer. The commands
// for development use it before they change or delete anything.
func ParseLocal(url string) (Local, error) {
	config, err := pgconn.ParseConfig(url)
	if err != nil {
		return Local{}, errInvalidURL
	}
	// An address can name several servers, also in its options.
	hosts := []string{config.Host}
	for _, f := range config.Fallbacks {
		hosts = append(hosts, f.Host)
	}
	for _, host := range hosts {
		if ip := net.ParseIP(host); host != "localhost" && !ip.IsLoopback() {
			return Local{}, fmt.Errorf("this only works on a local database, not on %s", host)
		}
	}
	return Local{
		Host:     config.Host,
		Port:     strconv.Itoa(int(config.Port)),
		User:     config.User,
		Password: config.Password,
		Name:     config.Database,
	}, nil
}

// Recreate drops the local database at url, with everything in it, and creates it
// again without tables. Clients that are connected to it are cut off.
func Recreate(ctx context.Context, url string) error {
	local, err := ParseLocal(url)
	if err != nil {
		return err
	}
	// Postgres cannot drop the database one is connected to.
	const maintenance = "postgres"
	if local.Name == maintenance || local.Name == "" {
		return errors.New("the database address must name the app's own database")
	}
	config, err := pgx.ParseConfig(url)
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

	name := pgx.Identifier{local.Name}.Sanitize()
	for _, sql := range []string{"DROP DATABASE IF EXISTS " + name + " WITH (FORCE)", "CREATE DATABASE " + name} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}
