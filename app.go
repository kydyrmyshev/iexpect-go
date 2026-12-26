// Package iexpect — инструмент для тестирования HTTP API тестами на YAML/JSON.
//
// Обычно используется как бинарник (cmd/iexpect). Чтобы добавить свои
// генераторы или операторы, сделай свой main:
//
//	func main() {
//		app := iexpect.New()
//		app.Gens["bank.account"] = myAccountGen
//		app.Matchers.Register("$luhn", myLuhnMatcher)
//		os.Exit(app.Run(os.Args[1:]))
//	}
package iexpect

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/kydyrmyshev/iexpect-go/config"
	"github.com/kydyrmyshev/iexpect-go/gen"
	"github.com/kydyrmyshev/iexpect-go/matcher"
	"github.com/kydyrmyshev/iexpect-go/report"
	"github.com/kydyrmyshev/iexpect-go/runner"
	"github.com/kydyrmyshev/iexpect-go/spec"
)

// Version выставляется при сборке: -ldflags "-X github.com/kydyrmyshev/iexpect-go.Version=v0.1.0"
var Version = "dev"

// FullVersion — версия для вывода. Если её не подставили при сборке
// (go install …@v0.4.1), берётся версия модуля из данных сборки Go.
func FullVersion() string {
	if Version != "dev" {
		return Version
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		if v := bi.Main.Version; v != "" && v != "(devel)" {
			return v
		}
	}
	return Version
}

// Коды выхода.
const (
	ExitOK     = 0
	ExitFailed = 1 // есть упавшие тесты
	ExitError  = 2 // ошибка использования, конфига или загрузки
)

type App struct {
	Gens     gen.Registry
	Matchers *matcher.Engine
	Stdout   io.Writer
	Stderr   io.Writer
}

func New() *App {
	return &App{
		Gens:     gen.Default(),
		Matchers: matcher.New(),
		Stdout:   os.Stdout,
		Stderr:   os.Stderr,
	}
}

const usage = `iexpect — тестирование HTTP API тестами на YAML/JSON

Использование:
  iexpect run [flags] <файлы или папки>...   запустить тесты
  iexpect validate <файлы или папки>...      проверить синтаксис без запросов
  iexpect gens                               список генераторов
  iexpect ops                                список операторов проверки
  iexpect version

Флаги run:
`

// Run — точка входа CLI. Возвращает код выхода.
func (a *App) Run(args []string) int {
	if len(args) == 0 {
		a.printUsage()
		return ExitError
	}

	cmd, rest := args[0], args[1:]
	switch cmd {
	case "run":
		return a.cmdRun(rest)
	case "validate":
		return a.cmdValidate(rest)
	case "gens":
		for _, n := range a.Gens.Names() {
			fmt.Fprintln(a.Stdout, n)
		}
		return ExitOK
	case "ops":
		for _, n := range a.Matchers.Operators() {
			fmt.Fprintln(a.Stdout, n)
		}
		return ExitOK
	case "version", "-version", "--version":
		fmt.Fprintln(a.Stdout, "iexpect", FullVersion())
		return ExitOK
	case "help", "-h", "-help", "--help":
		a.printUsage()
		return ExitOK
	default:
		// iexpect tests/ — то же, что iexpect run tests/
		return a.cmdRun(args)
	}
}

func (a *App) printUsage() {
	fmt.Fprint(a.Stderr, usage)
	a.runFlags(&runOpts{}).PrintDefaults()
}

type runOpts struct {
	configPath string
	env        string
	baseURL    string
	parallel   int
	seed       uint64
	filter     string
	junit      string
	timeout    time.Duration
	verbose    bool
	noColor    bool
	vars       map[string]any
}

func (a *App) runFlags(o *runOpts) *flag.FlagSet {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	fs.StringVar(&o.configPath, "config", "", "путь к конфигу (по умолчанию ищется iexpect.yaml в текущей папке)")
	fs.StringVar(&o.env, "env", "", "окружение из конфига (envs.<name>)")
	fs.StringVar(&o.baseURL, "base-url", "", "базовый URL, перекрывает конфиг")
	fs.IntVar(&o.parallel, "parallel", 8, "сколько файлов выполнять одновременно")
	fs.Uint64Var(&o.seed, "seed", 0, "seed для генераторов данных (0 — случайный)")
	fs.StringVar(&o.filter, "filter", "", "запускать только файлы, чьё имя или путь содержит строку (или подходит под glob: client*)")
	fs.StringVar(&o.junit, "junit", "", "записать JUnit XML отчёт в файл")
	fs.DurationVar(&o.timeout, "timeout", 0, "таймаут одного запроса (перекрывает конфиг)")
	fs.BoolVar(&o.verbose, "v", false, "подробный вывод: шаги и у прошедших тестов")
	fs.BoolVar(&o.noColor, "no-color", false, "без цветов")
	o.vars = map[string]any{}
	fs.Func("var", "переменная key=value (можно несколько раз)", func(s string) error {
		k, v, ok := strings.Cut(s, "=")
		if !ok || k == "" {
			return fmt.Errorf("expected key=value, got %q", s)
		}
		o.vars[k] = v
		return nil
	})
	return fs
}

// parseInterspersed позволяет писать флаги и после путей:
// iexpect run tests/ -env staging
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

func (a *App) cmdRun(args []string) int {
	o := &runOpts{}
	fs := a.runFlags(o)
	paths, err := parseInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitError
	}
	if len(paths) == 0 {
		fmt.Fprintln(a.Stderr, "iexpect: укажи файлы или папки с тестами")
		return ExitError
	}

	cfg, err := config.Load(o.configPath)
	if err != nil {
		fmt.Fprintln(a.Stderr, "✗", err)
		return ExitError
	}
	res, err := cfg.Resolve(o.env)
	if err != nil {
		fmt.Fprintln(a.Stderr, "✗ config:", err)
		return ExitError
	}
	if o.baseURL != "" {
		res.BaseURL = o.baseURL
	}
	if o.timeout > 0 {
		res.Timeout = o.timeout
	}
	for k, v := range o.vars {
		res.Vars[k] = v
	}

	files, ok := a.loadAll(paths, o.filter)
	if !ok {
		return ExitError
	}
	if len(files) == 0 {
		fmt.Fprintln(a.Stderr, "iexpect: тесты не найдены")
		return ExitError
	}

	seed := o.seed
	if seed == 0 {
		seed = randomSeed()
	}

	dbs := make(map[string]runner.DB, len(res.Databases))
	for name, db := range res.Databases {
		dbs[name] = runner.DB{Driver: db.Driver, DSN: db.DSN}
	}
	r := runner.New(runner.Options{
		BaseURL:   res.BaseURL,
		Headers:   res.Headers,
		Vars:      res.Vars,
		Timeout:   res.Timeout,
		Seed:      seed,
		RunID:     fmt.Sprintf("%x", seed),
		Gens:      a.Gens,
		Matchers:  a.Matchers,
		Databases: dbs,
	})
	defer r.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	console := report.Console{W: a.Stdout, Color: useColor(a.Stdout, o.noColor), Verbose: o.verbose}
	start := time.Now()
	// Каждый файл печатается сразу, как только выполнен (в порядке завершения).
	results := r.RunAllFunc(ctx, files, o.parallel, console.File)
	total := time.Since(start)

	console.Summary(results, seed, total)

	if o.junit != "" {
		if err := writeJUnit(o.junit, results, total); err != nil {
			fmt.Fprintln(a.Stderr, "✗ junit:", err)
			return ExitError
		}
	}

	if runner.Summarize(results).FilesFailed > 0 {
		return ExitFailed
	}
	return ExitOK
}

func (a *App) cmdValidate(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(a.Stderr, "iexpect: укажи файлы или папки с тестами")
		return ExitError
	}
	files, ok := a.loadAll(args, "")
	for _, f := range files {
		fmt.Fprintf(a.Stdout, "✓ %s (%s, %d steps)\n", f.Path, f.Name, len(f.Steps))
	}
	if !ok {
		return ExitError
	}
	return ExitOK
}

// loadAll находит и загружает все тесты. Ошибки загрузки печатает все сразу.
func (a *App) loadAll(paths []string, filter string) ([]*spec.File, bool) {
	found, err := discover(paths)
	if err != nil {
		fmt.Fprintln(a.Stderr, "✗", err)
		return nil, false
	}

	ok := true
	var files []*spec.File
	for _, p := range found {
		f, err := spec.Load(p)
		if err != nil {
			fmt.Fprintln(a.Stderr, "✗", strings.ReplaceAll(err.Error(), "\n", "\n    "))
			ok = false
			continue
		}
		if matchFilter(filter, f) {
			files = append(files, f)
		}
	}
	return files, ok
}

// discover раскрывает папки в список тестовых файлов (рекурсивно, по алфавиту).
// Пропускает скрытые папки и файлы конфига iexpect.yaml.
func discover(paths []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}

	for _, root := range paths {
		info, err := os.Stat(root)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			add(root)
			continue
		}
		var inDir []string
		err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := d.Name()
			if d.IsDir() {
				if p != root && strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !spec.Exts[strings.ToLower(filepath.Ext(name))] || isConfigName(name) {
				return nil
			}
			inDir = append(inDir, p)
			return nil
		})
		if err != nil {
			return nil, err
		}
		sort.Strings(inDir)
		for _, p := range inDir {
			add(p)
		}
	}
	return out, nil
}

func isConfigName(name string) bool {
	for _, c := range config.FileNames {
		if strings.EqualFold(name, c) {
			return true
		}
	}
	return false
}

func matchFilter(filter string, f *spec.File) bool {
	if filter == "" {
		return true
	}
	if strings.ContainsAny(filter, "*?[") {
		for _, s := range []string{f.Name, filepath.Base(f.Path), filepath.ToSlash(f.Path)} {
			if ok, _ := path.Match(filter, s); ok {
				return true
			}
		}
		return false
	}
	lf := strings.ToLower(filter)
	return strings.Contains(strings.ToLower(f.Name), lf) || strings.Contains(strings.ToLower(f.Path), lf)
}

func writeJUnit(p string, results []runner.FileResult, total time.Duration) error {
	if dir := filepath.Dir(p); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	f, err := os.Create(p)
	if err != nil {
		return err
	}
	if err := report.JUnit(f, results, total); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func randomSeed() uint64 {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return uint64(time.Now().UnixNano())
	}
	// Держим seed в пределах 1..2^53, чтобы он печатался и вводился без потерь.
	return binary.LittleEndian.Uint64(b[:])%(1<<53-1) + 1
}

func useColor(w io.Writer, disabled bool) bool {
	if disabled || os.Getenv("NO_COLOR") != "" {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
