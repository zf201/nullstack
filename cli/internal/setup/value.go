package setup

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// The app refuses addresses in which a password would be taken apart in the wrong place. The
// same rules are here, so that a person hears it at the question and not in the next
// deploy: see CheckAddress in internal/platform/db, parseURL in mail and redisOptions in
// cache, in the template. If the app has a new rule, this only says less.

var addresses = map[string]func(address string) bool{
	"DATABASE_URL": goodDatabase,
	"SMTP_URL":     goodMailServer,
	"REDIS_URL":    goodRedis,
}

// encode is what is nearly always wrong with such an address.
const encode = "special characters in the password must be encoded: @ as %40, / as %2F, : as %3A, # as %23, ? as %3F, % as %25"

// CheckValue finds what is certainly wrong with a value. The app checks more, and says so in
// a deploy. The error does not have the value.
func CheckValue(name, value string) error {
	if _, err := EnvLine(name, value); err != nil {
		return err
	}
	if starts := forms[name]; len(starts) > 0 && !slices.ContainsFunc(starts, func(start string) bool { return strings.HasPrefix(value, start) }) {
		return fmt.Errorf("%s must start with %s", name, strings.Join(starts, " or "))
	}
	if good := addresses[name]; good != nil && !good(value) {
		return fmt.Errorf("the app cannot read %s in this form. Compare it with %s\nMost often, %s", name, form(name), encode)
	}
	if name == "ENV" && value != "production" {
		return errors.New("on a server ENV must be production")
	}
	return nil
}

func goodPort(port string) bool {
	n, err := strconv.Atoi(port)
	return port == "" || err == nil && n >= 1 && n <= 65535
}

func goodDatabase(address string) bool {
	_, rest, _ := strings.Cut(address, "://")
	if at := strings.IndexByte(rest, '@'); at >= 0 {
		if strings.Contains(rest[:at], "/") || strings.Contains(rest[at+1:], "@") {
			return false
		}
		rest = rest[at+1:]
	} else {
		_, name, _ := strings.Cut(rest, "/")
		name, _, _ = strings.Cut(name, "?")
		if strings.Contains(name, "%40") {
			return false
		}
	}
	_, query, _ := strings.Cut(rest, "?")
	for pair := range strings.SplitSeq(query, "&") {
		key, value, _ := strings.Cut(pair, "=")
		key, err := url.QueryUnescape(key)
		if err != nil || strings.Contains(key, "password") ||
			key == "sslmode" && !slices.Contains([]string{"disable", "allow", "prefer", "require", "verify-ca", "verify-full"}, value) {
			return false
		}
	}
	u, err := url.Parse(address)
	return err == nil && u.Fragment == "" && goodPort(u.Port())
}

func goodMailServer(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !goodPort(u.Port()) {
		return false
	}
	password, _ := u.User.Password()
	return u.User == nil || u.User.Username() != "" && password != ""
}

func goodRedis(address string) bool {
	_, rest, _ := strings.Cut(address, "://")
	if end := strings.IndexAny(rest, "/?#"); end >= 0 && strings.Contains(rest[end:], "@") {
		return false
	}
	if strings.Contains(rest, "#") || strings.Count(rest, "@") > 1 {
		return false
	}
	u, err := url.Parse(address)
	if err != nil || !goodPort(u.Port()) {
		return false
	}
	database := strings.Trim(u.Path, "/")
	_, err = strconv.Atoi(database)
	return database == "" || err == nil
}
