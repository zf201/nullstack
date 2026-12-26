package db

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"
)

// Reason says why the database cannot be used, for commands whose output leaves the
// server. The errors of pgx name the user, the host and the database, and those of
// Postgres can too.
func Reason(err error) string {
	const cannot = "cannot reach the database: "
	if e, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch {
		case strings.HasPrefix(e.Code, "28"):
			return cannot + "it refuses the user or the password in DATABASE_URL"
		case e.Code == "3D000":
			return cannot + "it has no database with the name in DATABASE_URL"
		case e.Code == "53300":
			return cannot + "it has too many connections"
		case strings.HasPrefix(e.Code, "57P0"):
			return cannot + "it starts or stops at this moment"
		case e.Code == "42501":
			return "the database does not allow this to the user in DATABASE_URL"
		}
		return "the database answered with the error " + e.Code
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return cannot + "the host in DATABASE_URL is not known"
	}
	_, unknownAuthority := errors.AsType[x509.UnknownAuthorityError](err)
	_, otherHost := errors.AsType[x509.HostnameError](err)
	timeout, isNet := errors.AsType[net.Error](err)
	switch {
	case errors.Is(err, errInvalidURL):
		return err.Error()
	case errors.Is(err, context.Canceled):
		return cannot + "the command was stopped"
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ENOENT):
		return cannot + "nothing answers at the host and port in DATABASE_URL"
	case errors.Is(err, context.DeadlineExceeded), isNet && timeout.Timeout():
		return cannot + "it does not answer in time"
	case errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE):
		return cannot + "the connection broke"
	case unknownAuthority, otherHost:
		return cannot + "its certificate is not valid for the host in DATABASE_URL"
	}
	return cannot + "is DATABASE_URL right, also its sslmode?"
}
