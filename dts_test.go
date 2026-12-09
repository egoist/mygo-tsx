//go:build !mygo_noinspector

package tsx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/internal/tsxgen"
	"github.com/egoist/mygo/ui"
)

func TestGenerateTSXTypesHook(t *testing.T) {
	app := New(Options{Source: `export default function App() {}`})
	defer app.Close()

	app.BindAs("Math", mathService{})
	BindSignal(app, "count", ui.NewSignal(0))

	out := filepath.Join(t.TempDir(), "mygo.d.ts")
	if err := tsxgen.Write(out); err != nil {
		t.Fatalf("tsxgen.Write: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	dts := string(raw)
	for _, want := range []string{
		`/// <reference types="@egoist/mygo-tsx-types" />`,
		`declare module "mygo/go"`,
		`export namespace Math`,
		`export function add(arg0: number, arg1: number): number;`,
		`export function slowDouble(arg0: number): Promise<number>;`,
		`export interface testItem`,
		`"count": number;`,
	} {
		if !strings.Contains(dts, want) {
			t.Errorf("generated mygo.d.ts missing %q\ndts tail:\n%s", want, dts[max(0, len(dts)-1200):])
		}
	}
}
