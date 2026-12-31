// Command version prints the version in build/config.yml, the one place
// Swara's version is written.
//
//	go run ./build/tools/version              prints 0.1.0
//	go run ./build/tools/version -tag v0.1.0  fails unless the tag is that version
//
// The Taskfile calls it for every build and the release workflow calls it with
// the tag being released.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
)

// The version line under `info:`. It is matched as text so that the tool needs
// nothing outside the standard library.
var versionLine = regexp.MustCompile(`(?m)^\s+version:\s*"?(\d+\.\d+\.\d+)"?\s*(#.*)?$`)

func main() {
	config := flag.String("config", "build/config.yml", "path to config.yml")
	tag := flag.String("tag", "", "a release tag that must match the version, like v0.1.0")
	flag.Parse()

	version, err := readVersion(*config)
	if err == nil && *tag != "" {
		err = checkTag(*tag, version)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "version:", err)
		os.Exit(1)
	}
	fmt.Println(version)
}

func readVersion(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read the configuration: %w", err)
	}
	return parseVersion(data)
}

func parseVersion(config []byte) (string, error) {
	match := versionLine.FindSubmatch(config)
	if match == nil {
		return "", errors.New(`no 'version: "x.y.z"' line under info`)
	}
	return string(match[1]), nil
}

func checkTag(tag, version string) error {
	if tag != "v"+version {
		return fmt.Errorf("tag %s does not match version %s in build/config.yml (expected v%s)", tag, version, version)
	}
	return nil
}
