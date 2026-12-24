package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// Environment looks up settings in the environment, and those that are not set
// there in the file at path, which may be missing.
func Environment(path string) (getenv func(string) string, err error) {
	file, err := ReadDotEnv(path)
	if err != nil {
		return nil, err
	}
	return func(name string) string {
		if v, ok := os.LookupEnv(name); ok {
			return v
		}
		return file[name]
	}, nil
}

// ReadDotEnv reads NAME=value lines from path. A missing file gives an empty map.
// Values may be quoted. There are no inline comments, since URLs can contain "#".
func ReadDotEnv(path string) (map[string]string, error) {
	values := map[string]string{}
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return values, nil
	}
	if err != nil {
		return nil, err
	}
	for i, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, found := strings.Cut(line, "=")
		if !found {
			// The line itself may be a secret, so only its number is reported.
			return nil, fmt.Errorf("%s: line %d is not NAME=value", path, i+1)
		}
		values[strings.TrimSpace(name)] = unquote(strings.TrimSpace(value))
	}
	return values, nil
}

func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}
