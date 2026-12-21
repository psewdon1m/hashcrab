package main

import (
	"errors"
	"io"
	"os"
	"strings"
)

// The container receives only the path. A configured file takes precedence over inherited values.
func configuredSecret(name string) (string, error) {
	if name == "" {
		return "", nil
	}
	file := os.Getenv("HASHCRAB_SECRETS_FILE")
	if file == "" {
		return os.Getenv(name), nil
	}
	reader, err := os.Open(file)
	if err != nil {
		return "", errors.New("cannot open the mounted secrets file")
	}
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(reader, 16385))
	if err != nil || len(raw) > 16384 {
		return "", errors.New("cannot read the mounted secrets file")
	}
	value := ""
	found := false
	for line := range strings.SplitSeq(string(raw), "\n") {
		if line == "" {
			continue
		}
		key, text, ok := strings.Cut(line, "=")
		if !ok || key == "" || strings.ContainsAny(key, " \t\r") || strings.ContainsRune(text, '\r') {
			return "", errors.New("invalid line in mounted secrets file")
		}
		if key == name {
			if found {
				return "", errors.New("duplicate field in mounted secrets file")
			}
			value, found = text, true
		}
	}
	return value, nil
}
