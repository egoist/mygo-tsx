package tsx

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/engine"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Options configures a tsx.App.
type Options struct {
	// FS provides TSX/TS/JS module files (works with embed.FS and os.DirFS).
	FS fs.FS
	// Dir is a directory on disk containing TSX/TS/JS files. When set, files
	// are read directly from disk (supporting HotReload in development).
	Dir string
	// Entry is the entry module path (default "App.tsx", or "main.tsx" / "index.tsx").
	Entry string
	// Source provides inline TSX/TS source for single-file apps or tests.
	Source string
	// Modules provides inline/virtual modules keyed by path (e.g. "App.tsx", "utils.ts").
	Modules map[string]string
	// HotReload watches Dir for file changes and remounts the view automatically.
	HotReload bool
	// HotReloadInterval controls filesystem watch interval (default 200ms).
	HotReloadInterval time.Duration
	// MemoryLimit optionally caps each moejs runtime's memory in bytes.
	MemoryLimit int64
	// OnError is called whenever a compilation or runtime error occurs in a view.
	OnError func(err error)
	// OnConsole intercepts console.log/warn/error/info/debug output.
	// If nil, output goes to Go's standard log package.
	OnConsole func(level, message string)
}

type cachedModule struct {
	hash [32]byte
	mod  *moejs.Module
}

// App manages a TSX/TypeScript application, its bound Go services/functions/signals,
// compiled module cache, and active UI or headless sessions.
type App struct {
	opts Options

	mu            sync.RWMutex
	services      map[string]*boundService
	serviceOrder  []string
	funcs         map[string]*boundCallable
	funcOrder     []string
	signals       map[string]*boundSignal
	signalOrder   []string
	eventHandlers map[string]map[int]func(any)
	nextEventID   int

	cacheMu    sync.Mutex
	modCache   map[string]cachedModule
	uiMod      *moejs.Module
	appMod     *moejs.Module
	goMod      *moejs.Module
	goModDirty bool

	sessions map[*session]struct{}
	primary  *session // first active UI session or lazy headless session
}

// New creates a new TSX application with the given options.
func New(opts Options) *App {
	return &App{
		opts:     opts,
		modCache: make(map[string]cachedModule),
		sessions: make(map[*session]struct{}),
	}
}

// View returns a *ui.Content ready for mygo.WindowOptions.Content.
// An optional entry module path overrides Options.Entry for multi-window apps.
func (a *App) View(entry ...string) *ui.Content {
	return ui.View(a.viewFunc(true, entry...))
}

// ViewFunc returns a native ui view function suitable for ui.View, ui.NewTester,
// or ui.Render.
func (a *App) ViewFunc(entry ...string) func() {
	return a.viewFunc(false, entry...)
}

func (a *App) viewFunc(inWindow bool, entry ...string) func() {
	entryPath := a.resolveEntryName(entry...)
	return func() {
		if a.opts.HotReload && a.opts.Dir != "" {
			a.mountHotReload(entryPath, inWindow)
			return
		}
		a.mountOnce(entryPath, inWindow)
	}
}

// View is a convenience one-liner creating a *ui.Content from an fs.FS and entry file.
func View(fsys fs.FS, entry string) *ui.Content {
	return New(Options{FS: fsys, Entry: entry}).View()
}

// ViewSource is a convenience one-liner creating a *ui.Content from inline TSX source.
func ViewSource(source string) *ui.Content {
	return New(Options{Source: source}).View()
}

// ViewFuncSource returns a ui view function from inline TSX source (ideal for tests).
func ViewFuncSource(source string) func() {
	return New(Options{Source: source}).ViewFunc()
}

func (a *App) resolveEntryName(entry ...string) string {
	if len(entry) > 0 && entry[0] != "" {
		return cleanModPath(entry[0])
	}
	if a.opts.Entry != "" {
		return cleanModPath(a.opts.Entry)
	}
	if a.opts.Source != "" {
		return "App.tsx"
	}
	for _, cand := range []string{"App.tsx", "main.tsx", "index.tsx", "app.tsx", "main.ts", "index.ts"} {
		if _, err := a.readSource(cand); err == nil {
			return cand
		}
	}
	return "App.tsx"
}

func (a *App) mountHotReload(entryPath string, inWindow bool) {
	rev := ui.NewSignal(0)
	ctx := ui.Current()
	stop := make(chan struct{})
	ui.OnCleanup(func() { close(stop) })

	interval := a.opts.HotReloadInterval
	if interval <= 0 {
		interval = 200 * time.Millisecond
	}
	go a.watchDir(stop, interval, func() {
		a.invalidateCache()
		if ctx != nil {
			ctx.Post(func() {
				rev.Update(func(v int) int { return v + 1 })
			})
		}
	})

	ui.Dynamic(func() {
		_ = rev.Get()
		a.mountOnce(entryPath, inWindow)
	})
}

func (a *App) watchDir(stop <-chan struct{}, interval time.Duration, onChange func()) {
	snap := snapshotDir(a.opts.Dir)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			next := snapshotDir(a.opts.Dir)
			if !sameSnapshot(snap, next) {
				snap = next
				onChange()
			}
		}
	}
}

func snapshotDir(dir string) map[string]int64 {
	m := make(map[string]int64)
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if ext != ".tsx" && ext != ".ts" && ext != ".jsx" && ext != ".js" {
			return nil
		}
		if info, err := d.Info(); err == nil {
			m[p] = info.ModTime().UnixNano() ^ info.Size()
		}
		return nil
	})
	return m
}

func sameSnapshot(a, b map[string]int64) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func (a *App) invalidateCache() {
	a.cacheMu.Lock()
	clear(a.modCache)
	a.cacheMu.Unlock()
}

func (a *App) mountOnce(entryPath string, inWindow bool) {
	s, err := a.newSession(ui.Current(), false, inWindow)
	if err != nil {
		a.reportError(err)
		renderErrorView(err)
		return
	}
	ui.OnCleanup(s.close)

	mod, err := a.loadAndLink(entryPath)
	if err != nil {
		a.reportError(err)
		renderErrorView(err)
		return
	}
	if err := s.rt.Load(mod); err != nil {
		err = formatRuntimeError(s.rt, err)
		a.reportError(err)
		renderErrorView(err)
		return
	}
	s.entryMod = mod

	// Find root component: export default, or export function App, or export function View.
	rootFn, ok := s.rt.Export("default")
	if !ok || rootFn.IsUndefined() {
		rootFn, ok = s.rt.Export("App")
	}
	if !ok || rootFn.IsUndefined() {
		rootFn, ok = s.rt.Export("View")
	}
	if !ok || rootFn.IsUndefined() {
		// Module may have mounted elements directly at top level; that's fine.
		return
	}
	if engine.IsCallable(rootFn) {
		res, err := s.callFn(rootFn.AsObject(), engine.Undefined(), nil)
		if err != nil {
			err = formatRuntimeError(s.rt, err)
			a.reportError(err)
			renderErrorView(err)
			return
		}
		if err := s.mountValue(res); err != nil {
			err = formatRuntimeError(s.rt, err)
			a.reportError(err)
			renderErrorView(err)
		}
		return
	}
	if err := s.mountValue(rootFn); err != nil {
		err = formatRuntimeError(s.rt, err)
		a.reportError(err)
		renderErrorView(err)
	}
}

func (a *App) reportError(err error) {
	if a.opts.OnError != nil {
		a.opts.OnError(err)
		return
	}
	log.Printf("tsx error: %v", err)
}

func renderErrorView(err error) {
	ui.Column().Style(
		style.Width(style.Fill),
		style.Height(style.Fill),
		style.Padding(20),
		style.Gap(10),
		style.Background(style.Palette.Background),
	).Children(func() {
		ui.Text("TSX Error").Style(
			style.FontSize(18),
			style.FontWeight(style.Bold),
			style.TextColor(style.Palette.Danger),
		)
		ui.ScrollView().Style(
			style.Grow(1),
			style.Width(style.Fill),
			style.Padding(12),
			style.Radius(6),
			style.Background(style.Palette.Surface),
			style.BorderWidth(1),
			style.BorderColor(style.Palette.Border),
		).Children(func() {
			ui.Text(err.Error()).Style(
				style.FontSize(13),
				style.TextColor(style.Palette.Text),
			).Selectable()
		})
	})
}

func formatRuntimeError(rt *moejs.Runtime, err error) error {
	var exc *moejs.Exception
	if errors.As(err, &exc) {
		if stack := rt.StackTrace(exc); stack != "" {
			return fmt.Errorf("%s", stack)
		}
	}
	return err
}

// Start initializes a headless TypeScript/TSX runtime session (without opening
// a UI window) and loads the entry module. Useful for running TS logic from Go
// or calling TS functions in CLI tools, servers, and tests.
func (a *App) Start(entry ...string) error {
	s, err := a.ensureHeadlessSession(entry...)
	if err != nil {
		return err
	}
	_ = s
	return nil
}

// Close shuts down any headless session started on App and cancels in-flight
// async Go calls.
func (a *App) Close() {
	a.mu.Lock()
	sessions := make([]*session, 0, len(a.sessions))
	for s := range a.sessions {
		sessions = append(sessions, s)
	}
	a.primary = nil
	a.mu.Unlock()

	for _, s := range sessions {
		s.close()
	}
}

func (a *App) ensureSession() (*session, error) {
	a.mu.RLock()
	p := a.primary
	a.mu.RUnlock()
	if p != nil && !p.isClosed() {
		return p, nil
	}
	return a.ensureHeadlessSession()
}

func (a *App) ensureHeadlessSession(entry ...string) (*session, error) {
	a.mu.Lock()
	if a.primary != nil && !a.primary.isClosed() {
		p := a.primary
		a.mu.Unlock()
		return p, nil
	}
	a.mu.Unlock()

	s, err := a.newSession(nil, true, false)
	if err != nil {
		return nil, err
	}
	entryPath := a.resolveEntryName(entry...)
	if _, readErr := a.readSource(entryPath); readErr == nil {
		mod, err := a.loadAndLink(entryPath)
		if err != nil {
			s.close()
			return nil, err
		}
		if err := s.rt.Load(mod); err != nil {
			err = formatRuntimeError(s.rt, err)
			s.close()
			return nil, err
		}
		s.entryMod = mod
	}
	return s, nil
}

// Call invokes an exported TypeScript function (or dotted member path like
// "math.add") and returns its result converted to a Go value.
//
// If the app is mounted in a UI window and Call is invoked from another
// goroutine, Call marshals onto the UI main thread automatically.
func (a *App) Call(exportName string, args ...any) (any, error) {
	s, err := a.ensureSession()
	if err != nil {
		return nil, err
	}
	var out any
	err = s.runSync(func() error {
		v, err := s.callExport(exportName, args...)
		if err != nil {
			return err
		}
		out, err = s.rt.ToGo(v)
		return err
	})
	return out, err
}

// Call calls an exported TypeScript function and decodes its return value
// directly into Go type T.
func Call[T any](a *App, exportName string, args ...any) (T, error) {
	var zero T
	s, err := a.ensureSession()
	if err != nil {
		return zero, err
	}
	var out T
	err = s.runSync(func() error {
		v, err := s.callExport(exportName, args...)
		if err != nil {
			return err
		}
		out, err = jsToGoTyped[T](s.rt, v)
		return err
	})
	return out, err
}

// CallAsync invokes an exported TypeScript function (which may be async and
// return a Promise awaiting async Go functions or timers) and waits until the
// Promise settles or ctx is canceled.
func CallAsync[T any](ctx context.Context, a *App, exportName string, args ...any) (T, error) {
	var zero T
	s, err := a.ensureSession()
	if err != nil {
		return zero, err
	}
	if s.headless {
		return callAsyncHeadless[T](ctx, s, exportName, args...)
	}
	return callAsyncUI[T](ctx, s, exportName, args...)
}

func callAsyncHeadless[T any](ctx context.Context, s *session, exportName string, args ...any) (T, error) {
	var zero T
	s.headlessMu.Lock()
	defer s.headlessMu.Unlock()

	v, err := s.callExport(exportName, args...)
	if err != nil {
		return zero, err
	}
	return awaitHeadlessValue[T](ctx, s, v)
}

func awaitHeadlessValue[T any](ctx context.Context, s *session, v engine.Value) (T, error) {
	var zero T
	for {
		state, res, isProm := moejs.PromiseResult(v)
		if !isProm {
			return jsToGoTyped[T](s.rt, v)
		}
		switch state {
		case moejs.PromiseFulfilled:
			return jsToGoTyped[T](s.rt, res)
		case moejs.PromiseRejected:
			return zero, fmt.Errorf("tsx: promise rejected: %s", valueToString(s.r, res))
		}
		// Still pending: drain posted async completions until settled or ctx done.
		select {
		case fn := <-s.postCh:
			fn()
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-s.ctx.Done():
			return zero, errors.New("tsx: runtime closed while awaiting promise")
		}
	}
}

func callAsyncUI[T any](ctx context.Context, s *session, exportName string, args ...any) (T, error) {
	var zero T
	type result struct {
		val T
		err error
	}
	ch := make(chan result, 1)
	s.post(func() {
		v, err := s.callExport(exportName, args...)
		if err != nil {
			ch <- result{err: err}
			return
		}
		state, res, isProm := moejs.PromiseResult(v)
		if !isProm {
			gv, err := jsToGoTyped[T](s.rt, v)
			ch <- result{val: gv, err: err}
			return
		}
		switch state {
		case moejs.PromiseFulfilled:
			gv, err := jsToGoTyped[T](s.rt, res)
			ch <- result{val: gv, err: err}
			return
		case moejs.PromiseRejected:
			ch <- result{err: fmt.Errorf("tsx: promise rejected: %s", valueToString(s.r, res))}
			return
		}
		// Attach .then(onFulfill, onReject) on the pending JS promise.
		thenVal, err := v.AsObject().GetProp(s.r, s.r.KeyFromGoString("then"))
		if err != nil || !engine.IsCallable(thenVal) {
			ch <- result{err: errors.New("tsx: promise missing then method")}
			return
		}
		onFulfill := s.r.NewNativeFunction(s.r.InternGoString("onFulfill"), 1, func(_ *engine.Realm, _ engine.Value, a []engine.Value) (engine.Value, error) {
			gv, err := jsToGoTyped[T](s.rt, engine.Arg(a, 0))
			ch <- result{val: gv, err: err}
			return engine.Undefined(), nil
		})
		onReject := s.r.NewNativeFunction(s.r.InternGoString("onReject"), 1, func(_ *engine.Realm, _ engine.Value, a []engine.Value) (engine.Value, error) {
			ch <- result{err: fmt.Errorf("tsx: promise rejected: %s", valueToString(s.r, engine.Arg(a, 0)))}
			return engine.Undefined(), nil
		})
		if _, err := s.r.CallObject(thenVal.AsObject(), v, []engine.Value{
			engine.ObjectValue(onFulfill),
			engine.ObjectValue(onReject),
		}); err != nil {
			ch <- result{err: formatRuntimeError(s.rt, err)}
		}
	})
	select {
	case r := <-ch:
		return r.val, r.err
	case <-ctx.Done():
		return zero, ctx.Err()
	case <-s.ctx.Done():
		return zero, errors.New("tsx: runtime closed while awaiting promise")
	}
}

// Eval transpiles (if TSX) and executes a TypeScript/TSX script expression in
// the app's runtime, returning the result as a Go value.
func (a *App) Eval(name, source string) (any, error) {
	s, err := a.ensureSession()
	if err != nil {
		return nil, err
	}
	jsSrc, err := Transpile(source)
	if err != nil {
		return nil, err
	}
	script, err := moejs.CompileScriptWith(name, jsSrc, moejs.CompileOptions{TypeScript: true})
	if err != nil {
		return nil, err
	}
	var out any
	err = s.runSync(func() error {
		v, err := s.rt.RunScript(script)
		if err != nil {
			return formatRuntimeError(s.rt, err)
		}
		out, err = s.rt.ToGo(v)
		return err
	})
	return out, err
}

// Eval compiles and runs a TypeScript/TSX script and decodes the result into T.
func Eval[T any](a *App, name, source string) (T, error) {
	var zero T
	s, err := a.ensureSession()
	if err != nil {
		return zero, err
	}
	jsSrc, err := Transpile(source)
	if err != nil {
		return zero, err
	}
	script, err := moejs.CompileScriptWith(name, jsSrc, moejs.CompileOptions{TypeScript: true})
	if err != nil {
		return zero, err
	}
	var out T
	err = s.runSync(func() error {
		v, err := s.rt.RunScript(script)
		if err != nil {
			return formatRuntimeError(s.rt, err)
		}
		out, err = jsToGoTyped[T](s.rt, v)
		return err
	})
	return out, err
}

// --- Module reading, transpilation, compilation & linking ---

func (a *App) loadAndLink(entryPath string) (*moejs.Module, error) {
	entry, err := a.compileModule(entryPath)
	if err != nil {
		return nil, err
	}
	// Resolve cache per Link pass so diamond imports return the exact same *Module pointer.
	resolved := map[string]*moejs.Module{entryPath: entry}
	return moejs.Link(entry, func(referrer moejs.Referrer, spec string) (*moejs.Module, error) {
		return a.resolveImport(referrer, spec, resolved)
	})
}

func (a *App) resolveImport(referrer moejs.Referrer, spec string, resolved map[string]*moejs.Module) (*moejs.Module, error) {
	switch spec {
	case "mygo/ui":
		return a.virtualUIModule()
	case "mygo/go":
		return a.virtualGoModule()
	case "mygo/app":
		return a.virtualAppModule()
	case "mygo":
		return a.virtualUIModule()
	}

	var base string
	if m, ok := referrer.(*moejs.Module); ok && m != nil {
		base = path.Dir(cleanModPath(m.Name()))
	}
	target, err := a.resolveModulePath(base, spec)
	if err != nil {
		return nil, err
	}
	if existing, ok := resolved[target]; ok {
		return existing, nil
	}
	mod, err := a.compileModule(target)
	if err != nil {
		return nil, err
	}
	resolved[target] = mod
	return mod, nil
}

func (a *App) resolveModulePath(baseDir, spec string) (string, error) {
	var raw string
	if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
		if baseDir == "" || baseDir == "." {
			raw = path.Clean(spec)
		} else {
			raw = path.Clean(path.Join(baseDir, spec))
		}
	} else {
		raw = cleanModPath(spec)
	}
	candidates := []string{raw}
	if path.Ext(raw) == "" {
		candidates = append(candidates,
			raw+".tsx",
			raw+".ts",
			raw+".jsx",
			raw+".js",
			raw+"/index.tsx",
			raw+"/index.ts",
			raw+"/index.js",
		)
	}
	for _, c := range candidates {
		if _, err := a.readSource(c); err == nil {
			return c, nil
		}
	}
	return "", fmt.Errorf("tsx: module %q not found", spec)
}

func (a *App) readSource(modPath string) (string, error) {
	p := cleanModPath(modPath)
	if a.opts.Modules != nil {
		if src, ok := a.opts.Modules[p]; ok {
			return src, nil
		}
		if src, ok := a.opts.Modules["./"+p]; ok {
			return src, nil
		}
	}
	if a.opts.Source != "" && (p == "App.tsx" || p == cleanModPath(a.opts.Entry)) {
		return a.opts.Source, nil
	}
	if a.opts.Dir != "" {
		data, err := os.ReadFile(filepath.Join(a.opts.Dir, filepath.FromSlash(p)))
		if err == nil {
			return string(data), nil
		}
	}
	if a.opts.FS != nil {
		data, err := fs.ReadFile(a.opts.FS, p)
		if err == nil {
			return string(data), nil
		}
	}
	return "", fmt.Errorf("tsx: file %q not found", p)
}

func (a *App) compileModule(modPath string) (*moejs.Module, error) {
	p := cleanModPath(modPath)
	src, err := a.readSource(p)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(src))

	a.cacheMu.Lock()
	if cached, ok := a.modCache[p]; ok && cached.hash == sum {
		a.cacheMu.Unlock()
		return cached.mod, nil
	}
	a.cacheMu.Unlock()

	ext := strings.ToLower(path.Ext(p))
	compiledSrc := src
	if ext == ".tsx" || ext == ".jsx" || ext == "" {
		compiledSrc, err = Transpile(src)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
	}

	var mod *moejs.Module
	if ext == ".js" || ext == ".mjs" {
		mod, err = moejs.Compile(p, compiledSrc)
	} else {
		mod, err = moejs.CompileTS(p, compiledSrc)
	}
	if err != nil {
		return nil, err
	}

	a.cacheMu.Lock()
	a.modCache[p] = cachedModule{hash: sum, mod: mod}
	a.cacheMu.Unlock()
	return mod, nil
}

func (a *App) virtualUIModule() (*moejs.Module, error) {
	a.cacheMu.Lock()
	defer a.cacheMu.Unlock()
	if a.uiMod != nil {
		return a.uiMod, nil
	}
	m, err := moejs.Compile("mygo/ui", uiModuleSource())
	if err != nil {
		return nil, err
	}
	a.uiMod = m
	return m, nil
}

func (a *App) virtualAppModule() (*moejs.Module, error) {
	a.cacheMu.Lock()
	defer a.cacheMu.Unlock()
	if a.appMod != nil {
		return a.appMod, nil
	}
	m, err := moejs.Compile("mygo/app", appModuleSource())
	if err != nil {
		return nil, err
	}
	a.appMod = m
	return m, nil
}

func (a *App) virtualGoModule() (*moejs.Module, error) {
	a.cacheMu.Lock()
	defer a.cacheMu.Unlock()
	if a.goMod != nil && !a.goModDirty {
		return a.goMod, nil
	}
	m, err := moejs.Compile("mygo/go", a.goModuleSource())
	if err != nil {
		return nil, err
	}
	a.goMod = m
	a.goModDirty = false
	return m, nil
}

func cleanModPath(p string) string {
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimPrefix(p, "/")
	return path.Clean(p)
}

// --- Session: owns one moejs.Runtime bound to a window (or headless engine) ---

type session struct {
	app      *App
	rt       *moejs.Runtime
	r        *engine.Realm
	uiCtx    *ui.Context
	headless bool
	inWindow bool

	ctx    context.Context
	cancel context.CancelFunc

	entryMod     *moejs.Module
	hooks        map[string]moejs.Hook
	keys         propKeys
	pendingAsync sync.WaitGroup

	// Event listeners for Go -> TS events (onEvent)
	evMu      sync.Mutex
	listeners map[string]map[int]*engine.Object
	nextLisID int

	// Timers & RAF tracking for clean disposal
	timerMu    sync.Mutex
	timers     map[int]func()
	nextTmrID  int
	rafs       map[int]*ui.FrameLoop
	nextRafID  int

	// Synchronization for headless mode
	headlessMu sync.Mutex
	postCh     chan func()

	closedMu sync.Mutex
	closed   bool
}

func (a *App) newSession(uiCtx *ui.Context, headless, inWindow bool) (*session, error) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &session{
		app:       a,
		uiCtx:     uiCtx,
		headless:  headless,
		inWindow:  inWindow,
		ctx:       ctx,
		cancel:    cancel,
		listeners: make(map[string]map[int]*engine.Object),
		hooks:     make(map[string]moejs.Hook),
		timers:    make(map[int]func()),
		rafs:      make(map[int]*ui.FrameLoop),
	}
	if headless {
		s.postCh = make(chan func(), 64)
	}

	resolved := make(map[string]*moejs.Module)
	rt := moejs.NewRuntime(moejs.Options{
		MemoryLimit: a.opts.MemoryLimit,
		Importer: &moejs.Importer{
			Resolve: func(ref moejs.Referrer, spec string) (*moejs.Module, error) {
				return a.resolveImport(ref, spec, resolved)
			},
		},
	})
	s.rt = rt
	s.r = rt.Realm()
	s.keys.init(s.r)

	s.installCoreGlobals()
	s.installUIModule()
	s.installAppModule()
	s.installGoModule()

	a.mu.Lock()
	a.sessions[s] = struct{}{}
	if a.primary == nil || a.primary.isClosed() || (!headless && a.primary.headless) {
		a.primary = s
	}
	a.mu.Unlock()
	return s, nil
}

func (s *session) isClosed() bool {
	s.closedMu.Lock()
	c := s.closed
	s.closedMu.Unlock()
	return c
}

func (s *session) close() {
	s.closedMu.Lock()
	if s.closed {
		s.closedMu.Unlock()
		return
	}
	s.closed = true
	s.closedMu.Unlock()

	s.cancel()

	// Cancel all active timers and animation frames
	s.timerMu.Lock()
	for _, cancelFn := range s.timers {
		cancelFn()
	}
	clear(s.timers)
	for _, loop := range s.rafs {
		loop.Stop()
	}
	clear(s.rafs)
	s.timerMu.Unlock()

	s.evMu.Lock()
	clear(s.listeners)
	s.evMu.Unlock()

	s.app.mu.Lock()
	delete(s.app.sessions, s)
	if s.app.primary == s {
		s.app.primary = nil
	}
	s.app.mu.Unlock()
}

// post schedules fn to run on the session's owning thread.
func (s *session) post(fn func()) {
	if s.isClosed() {
		return
	}
	if s.uiCtx != nil {
		s.uiCtx.Post(func() {
			if !s.isClosed() {
				fn()
			}
		})
		return
	}
	if s.headless {
		select {
		case s.postCh <- fn:
		case <-s.ctx.Done():
		}
		return
	}
	fn()
}

// runSync executes fn on the session's owning thread and waits for completion.
func (s *session) runSync(fn func() error) error {
	if s.isClosed() {
		return errors.New("tsx: session closed")
	}
	if s.inWindow {
		var err error
		mygo.RunOnMain(func() {
			if s.isClosed() {
				err = errors.New("tsx: session closed")
				return
			}
			err = fn()
		})
		return err
	}
	s.headlessMu.Lock()
	defer s.headlessMu.Unlock()
	return fn()
}

func (s *session) callFn(fn *engine.Object, this engine.Value, args []engine.Value) (engine.Value, error) {
	return s.rt.CallFunction(engine.ObjectValue(fn), this, args...)
}

func (s *session) callExport(exportName string, args ...any) (engine.Value, error) {
	if s.entryMod == nil {
		return engine.Undefined(), errors.New("tsx: no module loaded")
	}
	hook, ok := s.hooks[exportName]
	if !ok {
		parts := strings.Split(exportName, ".")
		var err error
		hook, err = s.entryMod.Hook(parts[0], parts[1:]...)
		if err != nil {
			return engine.Undefined(), err
		}
		s.hooks[exportName] = hook
	}
	var argBuf [4]engine.Value
	var jsArgs []engine.Value
	if len(args) <= len(argBuf) {
		jsArgs = argBuf[:len(args)]
	} else {
		jsArgs = make([]engine.Value, len(args))
	}
	for i, a := range args {
		v, err := goToJS(s.rt, a)
		if err != nil {
			return engine.Undefined(), err
		}
		jsArgs[i] = v
	}
	res, err := s.rt.Call(hook, jsArgs...)
	if err != nil {
		return engine.Undefined(), formatRuntimeError(s.rt, err)
	}
	return res, nil
}

func (s *session) addEventListener(event string, fn *engine.Object) int {
	s.evMu.Lock()
	defer s.evMu.Unlock()
	if s.listeners[event] == nil {
		s.listeners[event] = make(map[int]*engine.Object)
	}
	s.nextLisID++
	id := s.nextLisID
	s.listeners[event][id] = fn
	return id
}

func (s *session) removeEventListener(event string, id int) {
	s.evMu.Lock()
	defer s.evMu.Unlock()
	if m := s.listeners[event]; m != nil {
		delete(m, id)
	}
}

func (s *session) dispatchEvent(event string, payload any) {
	s.evMu.Lock()
	m := s.listeners[event]
	if len(m) == 0 {
		s.evMu.Unlock()
		return
	}
	fns := make([]*engine.Object, 0, len(m))
	for _, fn := range m {
		fns = append(fns, fn)
	}
	s.evMu.Unlock()

	val, err := goToJS(s.rt, payload)
	if err != nil {
		s.app.reportError(err)
		return
	}
	for _, fn := range fns {
		if _, err := s.callFn(fn, engine.Undefined(), []engine.Value{val}); err != nil {
			s.app.reportError(formatRuntimeError(s.rt, err))
		}
	}
}
