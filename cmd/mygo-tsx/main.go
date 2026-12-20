// Command mygo-tsx makes, builds and types MyGo apps written in TSX.
//
// It works beside MyGo's own CLI (go tool mygo), which still runs and
// packages the app: mygo-tsx adds what TSX needs, its bytecode and its
// declarations, and hands the rest to it.
//
//	go tool mygo-tsx init my-app        # a new project
//	go tool mygo dev                    # develop, the TSX reloading in place
//	go tool mygo-tsx build [flags]      # mygo build, with the TSX precompiled
//	go tool mygo-tsx generate           # app/mygo.d.ts, the types of what Go binds
//	go tool mygo-tsx bytecode [flags]   # the bytecode alone
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
)

const usage = `mygo-tsx makes, builds and types MyGo apps written in TSX.

Usage:

	mygo-tsx <command> [arguments]

Commands:

	init [flags] <dir>   create a project of native UI in TSX
	build [flags] [mygo build flags]
	                     precompile the TSX into bytecode, embed it, and run
	                     mygo build with the compiler left out
	generate [flags]     write app/mygo.d.ts, the TypeScript declarations of
	                     what the app's Go code binds
	bytecode [flags]     precompile the TSX into a .moebc file; -embed into
	                     the main package, for mygo dev on phones and in
	                     browsers, -watch to keep it up to date

During development run MyGo's own CLI, go tool mygo dev: the app reads the
TSX in ./app and reloads it as it changes, and writes app/mygo.d.ts.

Run mygo-tsx <command> -h for a command's flags.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch cmd, args := os.Args[1], os.Args[2:]; cmd {
	case "init":
		err = runInit(args)
	case "build":
		err = runBuild(args)
	case "generate":
		err = runGenerate(args)
	case "bytecode":
		err = runBytecode(args)
	case "help", "-h", "-help", "--help":
		fmt.Print(usage)
		return
	default:
		fmt.Fprintf(os.Stderr, "mygo-tsx: unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "mygo-tsx:", err)
		os.Exit(1)
	}
}

// newFlags returns a flag set of a command, which reports its errors.
func newFlags(name, args, doc string) *flag.FlagSet {
	fs := flag.NewFlagSet("mygo-tsx "+name, flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: mygo-tsx %s %s\n\n%s\n\nFlags:\n", name, args, doc)
		fs.PrintDefaults()
	}
	return fs
}

// logf tells what the command did.
func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
}
