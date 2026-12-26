package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"example.com/app/internal/settings"
)

const npmRegistry = "https://registry.npmjs.org"

// tooYoung has the number of days of settings.MinPackageAge. npm itself holds back young
// packages too: see web/.npmrc.
const tooYoung = `Packages must come from the npm registry and be at least %d days old. Set an older version in web/package.json,
under "overrides" if another package brings it, then run: npm install --prefix web`

// packageAge finds npm packages that were published too recently. Attacks usually
// sit in fresh releases, and are found within days.
type packageAge struct {
	registry  string
	now       time.Time
	ci        bool
	timeout   time.Duration     // for all requests together
	transport http.RoundTripper // nil for the network
}

// packageAgeStep returns no step if the lockfile is the one of the main branch.
func packageAgeStep(ctx context.Context) ([]Step, error) {
	lock, err := os.ReadFile("web/package-lock.json")
	if err != nil {
		return nil, err
	}
	p := packageAge{registry: npmRegistry, now: time.Now(), ci: inCI(), timeout: 30 * time.Second}
	var base []byte
	if !p.ci {
		if base = mainLockfile(ctx); bytes.Equal(lock, base) {
			return nil, nil
		}
	}
	return []Step{{
		Name: "package age",
		Run:  func(ctx context.Context, w io.Writer) error { return p.check(ctx, w, lock, base) },
	}}, nil
}

// check reports to w every package of lock that is too young, except those that
// base has in the same version. A nil base has none.
func (p packageAge) check(ctx context.Context, w io.Writer, lock, base []byte) error {
	packages, err := lockedPackages(lock)
	if err != nil {
		return fmt.Errorf("web/package-lock.json: %w", err)
	}
	if known, err := lockedPackages(base); err == nil { // or else all are checked
		maps.DeleteFunc(packages, func(l lockedPackage, _ bool) bool { return known[l] })
	}

	versions := map[string][]string{}
	var problems []string
	for l := range packages {
		if l.foreign != "" {
			problems = append(problems, fmt.Sprintf("%s %s does not come from the npm registry, so its age is unknown", l.name, l.version))
			continue
		}
		versions[l.name] = append(versions[l.name], l.version)
	}

	found, err := p.ask(ctx, versions)
	problems = append(problems, found...)
	slices.Sort(problems)
	for _, problem := range problems {
		fmt.Fprintln(w, problem)
	}
	if _, ok := errors.AsType[panicked](err); ok {
		return err // not a matter of the network
	}
	unchecked := ""
	if err != nil {
		unchecked = "could not ask the npm registry about every package: " + err.Error()
	}
	switch {
	case len(problems) > 0:
		return errors.New(strings.TrimSpace(fmt.Sprintf(tooYoung, days(settings.MinPackageAge)) + "\n" + unchecked))
	case err != nil && p.ci:
		return errors.New(unchecked)
	case err != nil:
		return warning(unchecked)
	}
	return nil
}

// ask looks up a few packages at a time. It gives up at the first one for which
// the registry does not answer.
func (p packageAge) ask(ctx context.Context, versions map[string][]string) (problems []string, err error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	const parallelRequests = 8
	client := &http.Client{Transport: p.transport}
	if p.transport == nil {
		client.Transport = &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			ForceAttemptHTTP2:   true,
			MaxIdleConnsPerHost: parallelRequests,
		}
	}
	defer client.CloseIdleConnections()

	names := make(chan string, len(versions))
	for name := range versions {
		names <- name
	}
	close(names)
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	for range parallelRequests {
		wg.Go(func() {
			for name := range names {
				var found []string
				failure := recovered(func() (err error) {
					found, err = p.askOne(ctx, client, name, versions[name])
					return err
				})
				mu.Lock()
				problems = append(problems, found...)
				if failure != nil && err == nil {
					err = failure
					cancel()
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return problems, err
}

// release is a version and when it was published.
type release struct {
	version   string
	published time.Time
}

// askOne returns what is wrong with these versions of one package.
func (p packageAge) askOne(ctx context.Context, client *http.Client, name string, versions []string) (problems []string, err error) {
	// The whole answer can have many megabytes. If the package did not change
	// lately, none of its versions is young, and the date alone is enough.
	head, err := p.request(ctx, client, http.MethodHead, name)
	if err != nil {
		return nil, err
	}
	if modified, err := http.ParseTime(head.modified); err == nil && p.now.Sub(modified) >= settings.MinPackageAge {
		return nil, nil
	}
	releases := []release{}
	if !head.unknown {
		full, err := p.request(ctx, client, http.MethodGet, name)
		if err != nil {
			return nil, err
		}
		releases = full.releases
	}

	for _, version := range versions {
		i := slices.IndexFunc(releases, func(r release) bool { return r.version == version })
		if i < 0 {
			problems = append(problems, fmt.Sprintf("%s %s is not in the npm registry; it may have been taken down", name, version))
			continue
		}
		if age := p.now.Sub(releases[i].published); age < settings.MinPackageAge {
			advice := "no version is old enough"
			if older := p.newestOldEnough(releases, version); older != "" {
				advice = "the newest version old enough is " + older
			}
			problems = append(problems, fmt.Sprintf("%s %s is %s old; %s", name, version, describeAge(age), advice))
		}
	}
	return problems, nil
}

type registryAnswer struct {
	modified string
	unknown  bool // the registry does not have the package
	releases []release
}

// request tries twice, because one of hundreds of requests may well fail.
func (p packageAge) request(ctx context.Context, client *http.Client, method, name string) (answer registryAnswer, err error) {
	for range 2 {
		if answer, err = p.requestOnce(ctx, client, method, name); err == nil || ctx.Err() != nil {
			break
		}
	}
	return answer, err
}

func (p packageAge) requestOnce(ctx context.Context, client *http.Client, method, name string) (registryAnswer, error) {
	r, err := http.NewRequestWithContext(ctx, method, p.registry+"/"+url.PathEscape(name), nil)
	if err != nil {
		return registryAnswer{}, err
	}
	r.Header.Set("User-Agent", "nullstack")
	res, err := client.Do(r)
	if err != nil {
		return registryAnswer{}, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return registryAnswer{unknown: true}, nil
	case res.StatusCode != http.StatusOK:
		return registryAnswer{}, fmt.Errorf("%s: %s", name, res.Status)
	case method == http.MethodHead:
		return registryAnswer{modified: res.Header.Get("Last-Modified")}, nil
	}

	var document struct {
		Versions map[string]struct{} // those that still exist
		Time     map[string]string   // also holds "created" and "modified"
	}
	if err := json.NewDecoder(res.Body).Decode(&document); err != nil {
		return registryAnswer{}, fmt.Errorf("%s: %w", name, err)
	}
	var answer registryAnswer
	for version := range document.Versions {
		published, err := time.Parse(time.RFC3339, document.Time[version])
		if err != nil {
			return registryAnswer{}, fmt.Errorf("%s %s: no publish time", name, version)
		}
		answer.releases = append(answer.releases, release{version, published})
	}
	return answer, nil
}

// newestOldEnough returns the highest version to use instead, or "". One with the
// same major number is preferred, because others may not fit.
func (p packageAge) newestOldEnough(releases []release, instead string) string {
	major := func(version string) string { first, _, _ := strings.Cut(version, "."); return first }
	best := func(accept func(string) bool) string {
		highest := ""
		for _, r := range releases {
			preRelease := strings.Contains(r.version, "-")
			if !preRelease && p.now.Sub(r.published) >= settings.MinPackageAge && accept(r.version) &&
				(highest == "" || compareVersions(r.version, highest) > 0) {
				highest = r.version
			}
		}
		return highest
	}
	same := best(func(v string) bool { return major(v) == major(instead) })
	return cmp.Or(same, best(func(string) bool { return true }))
}

// compareVersions compares numbers. It is only for versions without a part such as
// -beta.
func compareVersions(a, b string) int {
	numbers := func(version string) (parts []int) {
		version, _, _ = strings.Cut(version, "+")
		for part := range strings.SplitSeq(version, ".") {
			n, _ := strconv.Atoi(part)
			parts = append(parts, n)
		}
		return parts
	}
	return slices.Compare(numbers(a), numbers(b))
}

func days(d time.Duration) int { return int(d.Hours() / 24) }

func describeAge(age time.Duration) string {
	switch n := days(age); n {
	case 0:
		return "less than a day"
	case 1:
		return "1 day"
	default:
		return strconv.Itoa(n) + " days"
	}
}

// lockedPackage is one version of a package that npm installs.
type lockedPackage struct {
	name, version string
	// foreign is where it comes from, if not from the npm registry. It is never
	// shown, because it can hold a password.
	foreign string
}

const nodeModulesDir = "node_modules/"

// registryName returns the name in an address of the npm registry, which looks
// like https://registry.npmjs.org/@scope/name/-/name-1.0.0.tgz.
func registryName(address string) (name string, ok bool) {
	path, ok := strings.CutPrefix(address, npmRegistry+"/")
	if !ok {
		return "", false
	}
	name, _, ok = strings.Cut(path, "/-/")
	if name, err := url.PathUnescape(name); err == nil && name != "" {
		return name, ok
	}
	return "", false
}

// lockedPackages returns each version once, wherever in node_modules it is.
func lockedPackages(lock []byte) (map[lockedPackage]bool, error) {
	var file struct {
		Packages map[string]struct {
			Name, Version, Resolved string
			Link, InBundle          bool
		}
	}
	if err := json.Unmarshal(lock, &file); err != nil {
		return nil, err
	}
	if len(file.Packages) == 0 {
		return nil, errors.New("has no list of packages, run: npm install --prefix web")
	}
	packages := map[lockedPackage]bool{}
	for path, p := range file.Packages {
		// Only what is in node_modules was installed. The rest is the project itself
		// and its own folders, to which links in node_modules lead.
		i := strings.LastIndex(path, nodeModulesDir)
		if i < 0 || p.Link {
			continue
		}
		// A bundled package is a part of the one that brings it, and as old.
		if p.InBundle && p.Resolved == "" {
			continue
		}
		l := lockedPackage{name: p.Name, version: p.Version}
		if l.name == "" {
			l.name = path[i+len(nodeModulesDir):]
		}
		if name, ok := registryName(p.Resolved); ok {
			l.name = name // what is installed, whatever name it gets here
		} else {
			l.foreign = cmp.Or(p.Resolved, "unknown")
		}
		packages[l] = true
	}
	return packages, nil
}
