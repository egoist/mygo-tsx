# Writing Applications in TSX (`package tsx`)

Package `tsx` lets you write MyGo native UI applications in TypeScript/TSX
powered by [moejs](https://github.com/MoeForge/moejs) — a pure-Go, zero-cgo
JavaScript/TypeScript bytecode VM — directly driving MyGo's retained native UI
engine (`package ui`).

There is **no webview**, **no virtual DOM**, **no JSON serialization** on the UI
or signal path, and **no Node/Bun runtime dependency**. Apps that do not import
`github.com/egoist/mygo/tsx` pay zero binary size overhead.

## Quick Start

```go
package main

import (
	"embed"
	"io/fs"
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/tsx"
)

//go:embed app
var appFiles embed.FS

func main() {
	sub, _ := fs.Sub(appFiles, "app")
	app := tsx.New(tsx.Options{
		FS:    sub,
		Entry: "App.tsx",
	})

	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:   "Counter",
			Width:   360,
			Height:  260,
			Content: app.View(),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
```

```tsx
// app/App.tsx
import { Column, Row, Text, Button, PrimaryButton, createSignal, onShortcut } from "mygo/ui"

export default function App() {
  const [count, setCount] = createSignal(0)
  onShortcut("Up", () => setCount(n => n + 1))
  onShortcut("Down", () => setCount(n => n - 1))

  return (
    <Column style={{ width: "fill", height: "fill", align: "center", justify: "center", gap: 16 }}>
      <Text style={{ fontSize: 56, fontWeight: "bold" }}>{count()}</Text>
      <Row style={{ gap: 8 }}>
        <Button label="Decrement" style={{ width: 44 }} onClick={() => setCount(n => n - 1)}>−</Button>
        <Button disabled={count() === 0} onClick={() => setCount(0)}>Reset</Button>
        <PrimaryButton label="Increment" style={{ width: 44 }} onClick={() => setCount(n => n + 1)}>+</PrimaryButton>
      </Row>
    </Column>
  )
}
```

## Why It Runs at Near-Go Speed

1. **Zero Virtual DOM.** Components run once to mount retained native
   `ui.Element` nodes directly onto Go's layout & GPU rendering tree.
2. **Unified Go Reactive Graph.** `createSignal`, `createMemo`, and
   `createEffect` are backed directly by `ui.Signal`, `ui.Memo`, and
   `ui.Effect`. Updating a signal wakes only the single bound property or text
   node that read it.
3. **Fine-Grained TSX Compiler.** Static props and static styles parse once at
   mount time; dynamic expressions (`{count()}`, `disabled={count() === 0}`,
   `style={{ color: active() ? "accent" : "text" }}`) compile to per-property
   reactive getters.
4. **Native Pseudo-States & GPU Rendering.** `hover`, `pressed`, `focused`,
   `disabled`, layout, scrolling, animations, text shaping, and Metal/D3D11/
   Vulkan/GL rendering execute 100% in Go — zero JavaScript runs on hover,
   resize, scroll, or idle frames.
5. **Precompiled Module Cache.** `.tsx`/`.ts` files are transpiled once with
   exact 1-to-1 line number preservation and compiled to immutable `moejs`
   bytecode cached by content hash.

## Calling Go from TypeScript

### Services (`app.Bind` / `app.BindAs`)

```go
type Greeter struct{}

// Synchronous: runs directly in Go at near-native speed (~sub-microsecond).
func (Greeter) Greet(name string) string {
	return "Hello, " + name
}

// Asynchronous: leading context.Context runs on a goroutine and returns a
// JS Promise, auto-canceled when the window closes.
func (Greeter) FetchProfile(ctx context.Context, id int) (Profile, error) {
	...
}

app.Bind(Greeter{})
```

```tsx
import { Greeter } from "mygo/go"

const msg = Greeter.greet("MyGo")             // synchronous
const profile = await Greeter.fetchProfile(1) // non-blocking Promise
```

### Fast Standalone Functions (`app.Func`, `tsx.BindFunc1`, `tsx.BindFunc2`)

```go
tsx.BindFunc2(app, "add", func(a, b int) int { return a + b })
```

### Shared Reactive Signals (`tsx.BindSignal`)

Go and TSX share the exact same `*ui.Signal[T]`:

```go
count := ui.NewSignal(0)
tsx.BindSignal(app, "count", count)
// Later from Go: count.Set(100) -> updates TSX <Text> in the same frame!
```

```tsx
import { useSignal } from "mygo/go"
const [count, setCount] = useSignal<number>("count")
```

### Bidirectional Events (`app.Emit` / `onEvent` / `emit` / `app.On`)

```go
app.Emit("progress", map[string]any{"pct": 75}) // safe from any goroutine
unsub := app.On("saved", func(payload any) { ... })
```

```tsx
import { onEvent, emit } from "mygo/go"
onEvent("progress", (p) => setPct(p.pct))
emit("saved", { id: 1 })
```

## Running TypeScript & Calling TS from Go

```go
// Call any exported TS function (sync, marshals directly to Go type T):
sum, err := tsx.Call[int](app, "add", 20, 22)

// Await an async TS function returning a Promise:
res, err := tsx.CallAsync[string](ctx, app, "loadGreeting", "World")

// Evaluate an arbitrary TS/TSX expression:
val, err := tsx.Eval[int](app, "expr.ts", `const x: number = 21; x * 2`)
```

## TypeScript Definitions (`.d.ts`)

Generate full IDE autocomplete & type-checking definitions—including interfaces
for all your bound Go services, functions, and signals:

```go
_ = app.WriteTypes("app/mygo.d.ts")
```

## Live Reload in Development

Pass `Dir` and `HotReload: true` to reload modified `.tsx`/`.ts` files
automatically while keeping errors visible in an inline native UI error view:

```go
app := tsx.New(tsx.Options{
	Dir:       "./app",
	Entry:     "App.tsx",
	HotReload: true,
})
```
