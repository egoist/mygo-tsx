package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"text/template"

	tsxtypes "github.com/egoist/mygo-tsx/packages/tsx-types"
)

//go:embed all:template
var templateFS embed.FS

// project is what the templates read.
type project struct {
	Name, Slug, Module, Identifier string
	// Types is the npm specifier of @egoist/mygo-tsx-types.
	Types string
}

// typesDir is where init writes the npm package of the declarations in a
// project, when -types names none on npm.
const typesDir = "types/mygo-tsx-types"

func runInit(args []string) error {
	fs := newFlags("init", "[flags] <dir>", `Creates a project of native UI written in TSX: Go binds services, functions
and signals for it (main.go), the TSX draws the window (app/App.tsx), and a
test clicks through it without a window (main_test.go). The module has
MyGo's CLI and mygo-tsx as tools: go tool mygo dev, go tool mygo-tsx build.`)
	name := fs.String("name", "", "the app's name (default: the directory's)")
	module := fs.String("module", "", "the Go module path (default: the name, as a slug)")
	local := fs.String("local", "", "a checkout of mygo-tsx to use through a replace directive")
	types := fs.String("types", "", "the npm specifier of @egoist/mygo-tsx-types (default: a copy in "+typesDir+")")
	noInstall := fs.Bool("no-install", false, "only write the files: no go get, bun install or declarations")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return fmt.Errorf("init takes the project's directory")
	}
	dir, err := filepath.Abs(fs.Arg(0))
	if err != nil {
		return err
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s is not empty", dir)
	}
	p := newProject(dir, *name, *module)
	p.Types = *types
	if p.Types == "" {
		p.Types = "file:" + typesDir
		if err := writeTypesPackage(filepath.Join(dir, filepath.FromSlash(typesDir))); err != nil {
			return err
		}
	}
	logf("Creating %s", dir)
	if err := writeTemplate(dir, p); err != nil {
		return err
	}
	if err := writeGoMod(dir, p.Module, *local); err != nil {
		return err
	}
	if *noInstall {
		return nil
	}
	if err := installGo(dir, *local); err != nil {
		return err
	}
	if _, err := exec.LookPath("bun"); err != nil {
		logf("Bun is not installed: install it (https://bun.sh) and run bun install for the TypeScript declarations in your editor")
	} else if err := command(dir, "bun", "install").Run(); err != nil {
		logf("bun install failed: %v", err)
	}
	if err := inDir(dir, func() error {
		_, err := generate(".", filepath.Join("app", "mygo.d.ts"))
		return err
	}); err != nil {
		logf("Could not write app/mygo.d.ts: %v (go tool mygo-tsx generate writes it)", err)
	}
	rel, err := filepath.Rel(".", dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = dir
	}
	fmt.Printf(`
Created %s. Next steps:

  cd %s
  go tool mygo dev            # develop: the TSX reloads as you save it
  go test                     # test the TSX view without a window
  go tool mygo-tsx build      # package the app, the TSX precompiled

`, p.Name, rel)
	return nil
}

// newProject names the project in dir as MyGo's own init does.
func newProject(dir, name, module string) project {
	p := project{Name: name, Module: module}
	if p.Name == "" {
		p.Name = filepath.Base(dir)
	}
	p.Slug = slugify(p.Name)
	if p.Module == "" {
		p.Module = p.Slug
		switch p.Module {
		case "all", "cmd", "go", "main", "std", "tool", "toolchain", "work", "tsx":
			p.Module += "-app"
		}
	}
	id := strings.ReplaceAll(p.Slug, "-", "")
	if id[0] <= '9' {
		id = "app" + id // the names of an Android package start with a letter
	}
	p.Identifier = "com.example." + id
	return p
}

// slugify returns name in lowercase ASCII letters, digits and dashes.
func slugify(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if 'a' <= r && r <= 'z' || '0' <= r && r <= '9' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
	}
	if b.Len() == 0 {
		return "app"
	}
	return b.String()
}

// writeTemplate writes the template into dir: files ending in .tmpl are
// executed with p, gitignore becomes .gitignore.
func writeTemplate(dir string, p project) error {
	funcs := template.FuncMap{"json": func(v any) (string, error) {
		b, err := json.Marshal(v)
		return string(b), err
	}}
	return fs.WalkDir(templateFS, "template", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(name, "template/")
		data, err := templateFS.ReadFile(name)
		if err != nil {
			return err
		}
		if strings.HasSuffix(rel, ".tmpl") {
			rel = strings.TrimSuffix(rel, ".tmpl")
			t, err := template.New(rel).Funcs(funcs).Parse(string(data))
			if err != nil {
				return err
			}
			var b strings.Builder
			if err := t.Execute(&b, p); err != nil {
				return err
			}
			data = []byte(b.String())
		}
		if rel == "gitignore" {
			rel = ".gitignore"
		}
		out := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, data, 0o644)
	})
}

// writeTypesPackage writes the npm package of the declarations into dir.
func writeTypesPackage(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fs.WalkDir(tsxtypes.Files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := tsxtypes.Files.ReadFile(name)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, path.Base(name)), data, 0o644)
	})
}

// writeGoMod writes the project's go.mod, with MyGo's CLI and mygo-tsx as
// tools and a replace directive for a local checkout of mygo-tsx.
func writeGoMod(dir, module, local string) error {
	mod := fmt.Sprintf("module %s\n\ngo %s\n\ntool (\n\tgithub.com/egoist/mygo-tsx/cmd/mygo-tsx\n\tgithub.com/egoist/mygo/cmd/mygo\n)\n", module, goVersion())
	if local != "" {
		abs, err := filepath.Abs(local)
		if err != nil {
			return err
		}
		mod += fmt.Sprintf("\nrequire github.com/egoist/mygo-tsx v0.0.0\n\nreplace github.com/egoist/mygo-tsx => %s\n", abs)
	}
	return os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o644)
}

// goVersion returns the version of Go of new projects: the toolchain's,
// as go1.27.5 says 1.27.5.
func goVersion() string {
	out, err := exec.Command("go", "env", "GOVERSION").Output()
	if v, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "go"); err == nil && ok && v != "" {
		if i := strings.IndexAny(v, " -"); i >= 0 {
			v = v[:i]
		}
		return v
	}
	return "1.27"
}

// installGo adds the dependencies of the project, and of its tools.
func installGo(dir, local string) error {
	if local == "" {
		if err := command(dir, "go", "get", "github.com/egoist/mygo-tsx@latest").Run(); err != nil {
			return fmt.Errorf("go get github.com/egoist/mygo-tsx: %w", err)
		}
	}
	return command(dir, "go", "mod", "tidy").Run()
}

func command(dir, name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd
}

// inDir runs fn in dir as the working directory.
func inDir(dir string, fn func() error) error {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	if err := os.Chdir(dir); err != nil {
		return err
	}
	defer os.Chdir(wd)
	return fn()
}
