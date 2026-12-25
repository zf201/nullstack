package scaffold

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The names of the template itself. They are made up, so that they can be found
// wherever they stand.
const (
	templateModule   = "example.com/app"
	templateName     = "nullapp"
	templateTitle    = "Nullapp"
	templatePassword = "nullapp-password"
	templatePostgres = "127.0.0.1:55432"
	templateRedis    = "127.0.0.1:55379"
	templateAPI      = "\nPORT=8080\n"
	templateBaseURL  = "BASE_URL=http://127.0.0.1:5173"
	templateWeb      = "\nWEB_PORT=5173\n"
)

type replacer interface{ Replace(string) string }

// renames replaces the names of the template with those of the project. Where two
// of them fit, the first one counts. What decides which database the project gets
// is random, so that a project never gets into that of another one, even if both
// have the same name. It is committed, so the copies of one project share theirs.
func (o Options) renames() (replacer, error) {
	random := make([]byte, 3)
	rand.Read(random) // never fails
	suffix := hex.EncodeToString(random)
	port, err := ports(suffix, portIsFree)
	if err != nil {
		return nil, err
	}
	// Names in SQL have no "-". A project's name has no "_", so two projects never
	// get the same one.
	database := strings.ReplaceAll(o.Name, "-", "_")
	return strings.NewReplacer(
		templateModule, o.module(),
		"nullstack-"+templateName, "nullstack-"+o.Name+"-"+suffix,
		templatePassword, rand.Text(),
		templateName+"__test_", testPrefix(database)+"__test_",
		templateName+"__template_", testPrefix(database)+"__template_",
		templateName, database,
		templateTitle, title(o.Name),
		templatePostgres, "127.0.0.1:"+strconv.Itoa(port[0]),
		templateRedis, "127.0.0.1:"+strconv.Itoa(port[1]),
		templateAPI, "\nPORT="+strconv.Itoa(port[2])+"\n",
		templateBaseURL, "BASE_URL=http://127.0.0.1:"+strconv.Itoa(port[3]),
		templateWeb, "\nWEB_PORT="+strconv.Itoa(port[3])+"\n",
	), nil
}

func (o Options) module() string {
	if o.Module != "" {
		return o.Module
	}
	return o.Name
}

// testPrefix shortens a long name, because Postgres cuts names off after 63 bytes
// and the tests add up to 33. What follows it starts with "__", which no name of a
// database has, so that the tests of a project shop never drop a shop_test.
func testPrefix(database string) string {
	const longest = 63 - 33
	if len(database) <= longest {
		return database
	}
	return fmt.Sprintf("%s_%08x", database[:longest-9], hash(database))
}

// title turns demo-shop into Demo Shop.
func title(name string) string {
	words := strings.FieldsFunc(name, func(r rune) bool { return r == '-' })
	for i, word := range words {
		words[i] = strings.ToUpper(word[:1]) + word[1:]
	}
	return strings.Join(words, " ")
}

func hash(s string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(s))
	return h.Sum32()
}

const (
	// From here on, a group for each project. Linux takes ports from 32768 for outgoing
	// connections. Browsers refuse some ports, but none that is so high.
	firstPort  = 20000
	portGroups = 3000
)

// commonPorts in this range belong to other programs that developers run.
var commonPorts = []int{
	20000, 21027, 22000, 22222, 24224, 24678, 25565, 26257, 26379, 26656, 26657,
	27015, 27017, 27018, 27019, 28015, 28017, 28080, 28081, 29092, 30000, 30303, 31000,
}

// ports returns the ports of the project's Postgres, Redis, API and web app. They come
// from the project's suffix, so that projects rarely share one, and move on when one
// is taken.
func ports(suffix string, free func(port int) bool) (group [4]int, err error) {
	unusable := func(port int) bool { return slices.Contains(commonPorts, port) || !free(port) }
	start := int(hash(suffix) % portGroups)
	for i := range 100 {
		for j := range group {
			group[j] = firstPort + (start+i)%portGroups*len(group) + j
		}
		if !slices.ContainsFunc(group[:], unusable) {
			return group, nil
		}
	}
	return group, errors.New("found no free ports on 127.0.0.1")
}

func portIsFree(port int) bool {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	// macOS lets a program listen here although another one does on all addresses.
	if conn, err := net.DialTimeout("tcp", address, time.Second); err == nil {
		conn.Close()
		return false
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return false
	}
	listener.Close()
	return true
}

var (
	validName    = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	validElement = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9_-])?$`)
)

// Check says what is wrong with the options. It changes nothing.
func (o Options) Check() error {
	switch {
	case !validName.MatchString(o.Name):
		return fmt.Errorf("the name %q does not work\nStart with a letter, then use lower-case letters, digits and single -, such as my-shop.", o.Name)
	case len(o.Name) < 3 || len(o.Name) > 40:
		return fmt.Errorf("the name %s does not work: it must have 3 to 40 characters", o.Name)
	case o.Name == templateName:
		return fmt.Errorf("the name %s does not work: it is the one of the template itself", o.Name)
	case slices.Contains([]string{"postgres", "template0", "template1", "public", "none"}, o.Name) || strings.HasPrefix(o.Name, "pg-"):
		return fmt.Errorf("the name %s does not work: Postgres keeps it for itself, and the database is named like the project", o.Name)
	case isDeviceName(o.Name):
		return fmt.Errorf("the name %s does not work: %w", o.Name, errDeviceName)
	}
	if err := checkModule(o.module()); err != nil {
		if o.Module == "" {
			return fmt.Errorf("the name %s needs a module path: %w. Add one, such as --module github.com/you/%s", o.Name, err, o.Name)
		}
		return fmt.Errorf("the module path %q does not work: %w", o.Module, err)
	}
	return checkTarget(o.dir())
}

// goNames are the packages of Go and the words that its commands take for a set of
// packages. A path that starts with one could mean two things.
var goNames = strings.Fields(`all archive arena bufio builtin bytes cmd cmp compress container context crypto
	database debug embed encoding errors expvar flag fmt go hash html image index internal io iter log maps
	math mime net os path plugin reflect regexp runtime simd slices sort std strconv strings structs sync
	syscall testdata testing text time tool unicode unique unsafe uuid vendor weak work`)

var errDeviceName = errors.New("Go refuses names that mean a device on Windows, such as con, aux, nul or com1")

var deviceName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\.|$)`)

func isDeviceName(element string) bool { return deviceName.MatchString(element) }

func checkModule(module string) error {
	if len(module) > 200 {
		return errors.New("it is longer than 200 characters")
	}
	elements := strings.Split(module, "/")
	for _, element := range elements {
		if !validElement.MatchString(element) {
			return errors.New("use a path such as github.com/you/shop, of letters, digits and . _ - only")
		}
		if isDeviceName(element) {
			return fmt.Errorf("%s: %w", element, errDeviceName)
		}
		if element == "vendor" {
			return errors.New("Go keeps the folder name vendor for itself")
		}
	}
	if slices.Contains(goNames, elements[0]) {
		return fmt.Errorf("%s is a name that Go itself uses", elements[0])
	}
	return nil
}
