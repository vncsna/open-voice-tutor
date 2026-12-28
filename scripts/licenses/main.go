// Command licenses collects notices for the modules linked into the release.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

type module struct {
	Path, Dir string
	Main      bool
	Replace   *module
}
type pkg struct{ Module *module }

func main() {
	out := flag.String("out", "", "output notice file")
	tags := flag.String("tags", "", "build tags used for the release")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "missing -out")
		os.Exit(2)
	}
	cmd := exec.Command("go", "list", "-deps", "-json", "-tags", *tags, ".")
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		panic(err)
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	modules := map[string]string{}
	for {
		var p pkg
		err := dec.Decode(&p)
		if err == io.EOF {
			break
		}
		if err != nil {
			panic(err)
		}
		if p.Module == nil || p.Module.Main {
			continue
		}
		m := p.Module
		if m.Replace != nil {
			m = m.Replace
		}
		if m.Dir != "" {
			modules[p.Module.Path] = m.Dir
		}
	}
	var names []string
	for name := range modules {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	appendFile := func(label, path string) {
		contents, err := os.ReadFile(path)
		if err != nil {
			panic(err)
		}
		fmt.Fprintf(&b, "\n===== %s =====\n%s\n", label, contents)
	}
	goLicense := filepath.Join(runtime.GOROOT(), "LICENSE")
	if _, err := os.Stat(goLicense); err != nil {
		goLicense = "packaging/Go-LICENSE.txt"
	}
	appendFile("Go runtime", goLicense)
	appendFile("PortAudio", ".build/portaudio/src/LICENSE.txt")
	for _, name := range names {
		entries, err := os.ReadDir(modules[name])
		if err != nil {
			panic(err)
		}
		for _, e := range entries {
			upper := strings.ToUpper(e.Name())
			if !e.IsDir() && (strings.HasPrefix(upper, "LICENSE") || strings.HasPrefix(upper, "COPYING") || strings.HasPrefix(upper, "NOTICE")) {
				appendFile(name+" / "+e.Name(), filepath.Join(modules[name], e.Name()))
			}
		}
	}
	if err := os.WriteFile(*out, []byte(b.String()), 0644); err != nil {
		panic(err)
	}
}
