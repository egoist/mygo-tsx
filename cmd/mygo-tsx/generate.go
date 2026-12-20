package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func runGenerate(args []string) error {
	fs := newFlags("generate", "[flags]", `Writes the TypeScript declarations of what the app's Go code binds for its
TSX (services, functions, signals, components: the module "mygo/go") to
app/mygo.d.ts.

It builds the main package and runs it with MYGO_TSX_GENERATE, where the
tsx package writes them as the app binds, and MYGO_GENERATE, which makes
mygo.App.Run return before opening anything. go tool mygo dev writes them
too, as the app starts.`)
	var s sources
	s.flags(fs, false)
	out := fs.String("o", "", "the declarations file (default: mygo.d.ts in -dir)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *out == "" {
		*out = filepath.Join(s.dir, "mygo.d.ts")
	}
	changed, err := generate(s.mainDir(), *out)
	switch {
	case err != nil:
		return err
	case !fileExists(*out):
		logf("No declarations to write: the app makes no tsx.App")
	case changed:
		logf("Wrote %s", *out)
	default:
		logf("%s is up to date", *out)
	}
	return nil
}

// generate builds the main package in pkg and runs it to write its
// declarations to out, from the working directory, and reports whether
// the file changed.
func generate(pkg, out string) (bool, error) {
	abs, err := filepath.Abs(out)
	if err != nil {
		return false, err
	}
	tmp, err := os.MkdirTemp("", "mygo-tsx-generate-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(tmp)
	bin := filepath.Join(tmp, "app")
	if filepath.Separator == '\\' {
		bin += ".exe"
	}
	if !filepath.IsAbs(pkg) && !isDotPath(pkg) {
		pkg = "./" + pkg
	}
	build := exec.Command("go", "build", "-o", bin, pkg)
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		return false, fmt.Errorf("building %s: %w", pkg, err)
	}
	before, _ := os.ReadFile(abs)
	run := exec.Command(bin)
	run.Stdout, run.Stderr = os.Stdout, os.Stderr
	run.Env = append(os.Environ(),
		"MYGO_TSX_GENERATE="+abs,
		// The webview client, which the app writes if it binds anything
		// with mygo.Bind, is not wanted here.
		"MYGO_GENERATE="+filepath.Join(tmp, "client.ts"))
	if err := run.Run(); err != nil {
		return false, fmt.Errorf("running the app to write its declarations: %w", err)
	}
	after, _ := os.ReadFile(abs)
	return !bytes.Equal(before, after), nil
}

func isDotPath(p string) bool {
	return p == "." || len(p) > 1 && p[0] == '.' && (p[1] == '/' || p[1] == '\\' || p[1] == '.')
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
