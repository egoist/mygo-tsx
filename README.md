# mygo-tsx

Write [MyGo](https://github.com/egoist/mygo) native UI apps in TypeScript and
TSX. The TSX runs on [moejs](https://github.com/MoeForge/moejs), a pure-Go
JavaScript/TypeScript bytecode VM, and drives MyGo's native UI (`package ui`)
directly: no webview, no virtual DOM, no JSON on the UI or signal path, no
Node or Bun at run time, no cgo.

```tsx
// app/App.tsx
import { Column, Text, PrimaryButton } from "mygo/ui"
import { Greeter, useSignal } from "mygo/go"

export default function App() {
  const [count, setCount] = useSignal<number>("count")
  return (
    <Column>
      <Text>{Greeter.greet("Ada")}</Text>
      <PrimaryButton onClick={() => setCount(n => n + 1)}>Clicked {count()} times</PrimaryButton>
    </Column>
  )
}
```

```go
// main.go
app := tsx.New()                            // runs ./app
app.Bind(Greeter{})                         // import { Greeter } from "mygo/go"
tsx.BindSignal(app, "count", ui.NewSignal(0)) // one signal, read and written by Go and TSX

mygo.App.WhenReady(func() {
	mygo.NewWindow(mygo.WindowOptions{Title: "Hello", Content: app.View()})
})
mygo.App.Run()
```

## Getting started

```sh
go run github.com/egoist/mygo-tsx/cmd/mygo-tsx@latest init my-app
cd my-app
go tool mygo dev            # develop: the TSX in app/ reloads in place as you save it
go test                     # test the TSX view without a window (ui.Tester)
go tool mygo-tsx build      # package the app with MyGo's mygo build, the TSX precompiled
```

The project has MyGo's CLI and `mygo-tsx` as Go tools. MyGo's CLI runs and
packages the app as it does any MyGo app; `mygo-tsx` adds what TSX needs:

| Command | What it does |
| --- | --- |
| `mygo-tsx init <dir>` | creates a project: Go bindings in `main.go`, the view in `app/App.tsx`, a test in `main_test.go` |
| `mygo-tsx build [flags] [mygo build flags]` | precompiles `app/` into `.moebc` bytecode, embeds it, and runs `mygo build` with the TSX compiler left out (about 1 MB smaller) |
| `mygo-tsx generate` | writes `app/mygo.d.ts`, the TypeScript declarations of what Go binds (the app also writes it as it starts in development) |
| `mygo-tsx bytecode [-embed] [-watch]` | precompiles the bytecode alone; `-embed -watch` for `mygo dev` on phones and in browsers |

## Documentation

- [docs/tsx.md](docs/tsx.md): when to choose TSX over Go, components, signals,
  binding Go services and widgets, `<Canvas>` and `ui.Painter`, the
  declarations, bytecode, hot reload
- [examples/todo](examples/todo): a todo list sharing data and a signal with Go
  (`go run ./examples/todo`)
- [packages/tsx-types](packages/tsx-types): `@egoist/mygo-tsx-types`, the
  declarations of `mygo/ui`, `mygo/app`, `mygo/go` and JSX for editors

## Development

```sh
go build ./... && go vet ./...
go test ./...                              # the runtime, the CLI, the example
go test -tags mygo_tsx_prebuilt .          # the runtime without the compiler
go test -race ./...
```

This module uses MyGo's public API only. It started as
[egoist/mygo#3227](https://github.com/egoist/mygo/pull/3227), which moved here
with its history: MyGo's maintainers chose to keep TSX as a module of its own
rather than in MyGo itself.

## License

MIT
