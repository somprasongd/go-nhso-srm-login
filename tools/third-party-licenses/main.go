// Command third-party-licenses writes THIRD_PARTY_LICENSES.txt for the modules
// that are linked into the agent:
//
//	go run ./tools/third-party-licenses > THIRD_PARTY_LICENSES.txt
//
// CI runs it on Linux, macOS and Windows and fails when the file in the
// repository is not what it writes, so every system ships the same license
// list and the installers do not ship one that is out of date.
//
// The agent does not link the same modules on every system: x/sys comes with
// the Windows agent only. So the modules are listed for each system the
// installers are built for, and the file is the same wherever the command
// runs.
package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
)

// licenseFiles are the names of a license file in a module, in the order they
// are looked for.
var licenseFiles = []string{"LICENSE", "LICENSE.md", "LICENSE.txt", "LICENSE.rst", "COPYING", "COPYING.md", "COPYING.txt", "LICENCE"}

type module struct{ path, version, dir string }

// target is a system the installers are built for (.github/workflows/package.yml),
// with cgo as the agent is built there.
type target struct {
	goos, goarch string
	cgo          bool
}

var targets = []target{
	{"linux", "amd64", true},
	{"darwin", "arm64", true},
	{"darwin", "amd64", true},
	{"windows", "amd64", false},
}

func main() {
	modules, err := linkedModules()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := write(os.Stdout, modules); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// linkedModules returns the modules that are linked into the agent on any of
// the targets, other than the standard library and this module, sorted by path.
func linkedModules() ([]module, error) {
	seen := map[string]module{}
	for _, t := range targets {
		if err := listTarget(t, seen); err != nil {
			return nil, err
		}
	}
	paths := make([]string, 0, len(seen))
	for path := range seen {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	modules := make([]module, 0, len(paths))
	for _, path := range paths {
		modules = append(modules, seen[path])
	}
	return modules, nil
}

// listTarget adds to seen the modules of the agent as it is built for one system.
func listTarget(t target, seen map[string]module) error {
	// -e keeps a package that can not be built here in the list, its module is what matters
	cmd := exec.Command("go", "list", "-deps", "-e", "-f",
		"{{if and (not .Standard) (not .Module.Main)}}{{.Module.Path}}|{{.Module.Version}}|{{.Module.Dir}}{{end}}",
		"./cmd/agent")
	cgo := "0"
	if t.cgo {
		cgo = "1"
	}
	cmd.Env = append(os.Environ(), "GOOS="+t.goos, "GOARCH="+t.goarch, "CGO_ENABLED="+cgo)
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("go list for %s/%s: %w", t.goos, t.goarch, err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		parts := strings.Split(line, "|")
		if len(parts) != 3 {
			continue
		}
		seen[parts[0]] = module{path: parts[0], version: parts[1], dir: parts[2]}
	}
	return nil
}

func write(w io.Writer, modules []module) error {
	_, err := io.WriteString(w, `Third-party licenses for go-nhso-srm-login

These components retain their original licenses. The project Apache-2.0
license does not replace them. Versions correspond to go.mod. This file is
written by go run ./tools/third-party-licenses; run it again when the
dependencies change. System libraries installed separately, such as PC/SC,
are not bundled here.

`)
	if err != nil {
		return err
	}
	for _, m := range modules {
		name, text, err := licenseOf(m.dir)
		if err != nil {
			return fmt.Errorf("%s: %w", m.path, err)
		}
		_, err = fmt.Fprintf(w, "========================================================================\n%s %s\nSource module: %s\n\n--- %s ---\n\n%s\n\n", m.path, m.version, m.path, name, strings.TrimSpace(text))
		if err != nil {
			return err
		}
	}
	return nil
}

// licenseOf returns the name and the text of the license file of a module.
func licenseOf(dir string) (string, string, error) {
	for _, name := range licenseFiles {
		data, err := os.ReadFile(dir + string(os.PathSeparator) + name)
		if err == nil {
			return name, strings.ReplaceAll(string(data), "\r\n", "\n"), nil
		}
	}
	return "", "", fmt.Errorf("no license file found in %s", dir)
}
