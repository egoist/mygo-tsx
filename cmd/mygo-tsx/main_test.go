package main

import (
	"encoding/json"
	"flag"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSplitArgs(t *testing.T) {
	var s sources
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	s.flags(fs, true)
	ours, theirs, err := splitArgs(fs, []string{"-dir", "ui", "-platform", "web", "-keep-source", "--entry=Main.tsx", "-debug", "--", "-dir", "x"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"-dir", "ui", "-keep-source", "--entry=Main.tsx"}; !slices.Equal(ours, want) {
		t.Errorf("ours %q, want %q", ours, want)
	}
	if want := []string{"-platform", "web", "-debug", "-dir", "x"}; !slices.Equal(theirs, want) {
		t.Errorf("theirs %q, want %q", theirs, want)
	}
	if _, _, err := splitArgs(fs, []string{"-dir"}); err == nil {
		t.Error("a flag missing its value passed")
	}
}

func TestWithTag(t *testing.T) {
	for _, c := range [][2]string{
		{"", "-tags=t"},
		{"-mod=mod", "-mod=mod -tags=t"},
		{"-tags=a,b -race", "-tags=a,b,t -race"},
		{"--tags=", "-tags=t"},
	} {
		if got := withTag(c[0], "t"); got != c[1] {
			t.Errorf("withTag(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestHasTool(t *testing.T) {
	const tool = "github.com/egoist/mygo/cmd/mygo"
	for mod, want := range map[string]bool{
		"module a\n\ntool " + tool + "\n":                  true,
		"module a\n\ntool (\n\tx/y\n\t" + tool + "\n)\n":   true,
		"module a\n\nrequire " + tool + " v1.0.0\n":        false,
		"module a\n\ntool (\n\tx/y\n)\n\nrequire z v1.0.0": false,
	} {
		if got := hasTool([]byte(mod), tool); got != want {
			t.Errorf("hasTool(%q) = %v", mod, got)
		}
	}
}

// The file embedding the bytecode is Go, and a file of the app's own of
// its name is never overwritten.
func TestWriteEmbed(t *testing.T) {
	dir := t.TempDir()
	if err := writeEmbed(dir, []byte("bytecode")); err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, genFile), nil, 0); err != nil {
		t.Errorf("%s: %v", genFile, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, bytecodeFile)); string(b) != "bytecode" {
		t.Errorf("%s holds %q", bytecodeFile, b)
	}
	if err := writeEmbed(dir, []byte("again")); err != nil {
		t.Errorf("writing over its own files: %v", err)
	}
	removeEmbed(dir)
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("left %v", entries)
	}

	os.WriteFile(filepath.Join(dir, genFile), []byte("package main\n"), 0o644)
	if err := writeEmbed(dir, []byte("bytecode")); err == nil {
		t.Error("overwrote a file of the app's own")
	}
}

func TestInitWritesProject(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "My App")
	if err := runInit([]string{"-no-install", dir}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"main.go", "main_test.go", "app/App.tsx", ".gitignore", "tsconfig.json", typesDir + "/index.d.ts", typesDir + "/package.json"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Error(err)
		}
	}
	for _, f := range []string{"main.go", "main_test.go"} {
		if _, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, f), nil, 0); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	var cfg struct{ Name, Identifier string }
	readJSON(t, filepath.Join(dir, "mygo.json"), &cfg)
	if cfg.Name != "My App" || cfg.Identifier != "com.example.myapp" {
		t.Errorf("mygo.json: %+v", cfg)
	}
	var pkg struct {
		Name            string
		DevDependencies map[string]string
	}
	readJSON(t, filepath.Join(dir, "package.json"), &pkg)
	if pkg.Name != "my-app" || pkg.DevDependencies["@egoist/mygo-tsx-types"] != "file:"+typesDir {
		t.Errorf("package.json: %+v", pkg)
	}
	mod, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	if !strings.HasPrefix(string(mod), "module my-app\n") || !hasTool(mod, "github.com/egoist/mygo-tsx/cmd/mygo-tsx") || !hasTool(mod, "github.com/egoist/mygo/cmd/mygo") {
		t.Errorf("go.mod:\n%s", mod)
	}
	app, _ := os.ReadFile(filepath.Join(dir, "app", "App.tsx"))
	if !strings.Contains(string(app), `<Text style={title}>{"My App"}</Text>`) {
		t.Errorf("App.tsx does not show the name:\n%s", app)
	}
	if err := runInit([]string{"-no-install", dir}); err == nil {
		t.Error("init wrote into a project")
	}
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

// The example's declarations are what generate writes, which builds and
// runs the app without opening a window.
func TestExampleTypesUpToDate(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the example")
	}
	example, err := filepath.Abs(filepath.Join("..", "..", "examples", "todo"))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "mygo.d.ts")
	t.Chdir(example)
	if _, err := generate(".", out); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(out)
	want, _ := os.ReadFile(filepath.Join(example, "app", "mygo.d.ts"))
	if string(got) != string(want) {
		t.Errorf("examples/todo/app/mygo.d.ts is out of date: run go run ./cmd/mygo-tsx generate in examples/todo\n%s", got)
	}
}

// A new project builds and its test passes, with this checkout of mygo-tsx.
func TestInitProjectBuilds(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a project, fetching its dependencies")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "hello")
	if err := runInit([]string{"-no-install", "-local", root, dir}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"mod", "tidy"}, {"vet", "./..."}, {"test", "./..."}} {
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	t.Chdir(dir)
	out := filepath.Join("app", "mygo.d.ts")
	if _, err := generate(".", out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); !strings.Contains(string(b), "export namespace Greeter") {
		t.Errorf("app/mygo.d.ts:\n%s", b)
	}
}
