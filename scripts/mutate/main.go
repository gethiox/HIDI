// Mutate tests the tests: it puts one small fault after another into the
// code of a package and says which of them no test of the package notices.
// It is run by hand, now and then, to find what the tests leave out; it
// takes minutes for a package, and changes no file.
//
// Go would keep what it compiled for every fault, megabytes each, in its
// cache for days. So it gets a cache of its own, which is emptied on the way
// and removed in the end, with all that the tests leave behind.
//
// Not every fault it lists needs a test. Some change nothing that counts,
// such as the size of a buffer, and what only another package or the tests
// in the virtual machine check is listed as well.
//
//	go run ./scripts/mutate internal/engine internal/midi/encode.go
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// mutant is one fault: the bytes of a file from start to end replaced.
type mutant struct {
	file       string
	line       int
	start, end int
	with       string
	what       string
	survived   bool
	covered    bool
}

func main() {
	jobs := flag.Int("j", max(runtime.NumCPU(), 1), "how many faults to try at a time")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: go run ./scripts/mutate [-j jobs] directory|file.go ...")
		os.Exit(2)
	}
	if err := run(flag.Args(), *jobs); err != nil {
		fmt.Fprintln(os.Stderr, "mutate:", err)
		os.Exit(1)
	}
}

func run(args []string, jobs int) (err error) {
	temp, err := os.MkdirTemp("", "mutate-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(temp)) }()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	c := cache(filepath.Join(temp, "cache"))
	tests := filepath.Join(temp, "tests")
	if err := os.Mkdir(tests, 0o755); err != nil {
		return err
	}
	os.Setenv("GOCACHE", string(c))
	os.Setenv("TMPDIR", tests)
	os.Setenv("TMP", tests) // Windows
	for _, arg := range args {
		if err := try(ctx, filepath.Clean(arg), jobs, temp, c); err != nil {
			return fmt.Errorf("%s: %w", arg, err)
		}
	}
	return nil
}

// cache is the directory of a build cache of Go.
type cache string

// files lists what is in the cache.
func (c cache) files() map[string]bool {
	all := map[string]bool{}
	filepath.WalkDir(string(c), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			all[path] = true
		}
		return nil
	})
	return all
}

// only removes the rest. No Go may be running.
func (c cache) only(keep map[string]bool) {
	for path := range c.files() {
		if !keep[path] {
			os.Remove(path)
		}
	}
}

func try(ctx context.Context, arg string, jobs int, temp string, c cache) error {
	dir, only := arg, ""
	if strings.HasSuffix(arg, ".go") {
		dir, only = filepath.Dir(arg), filepath.Base(arg)
	}
	pkg, err := build.ImportDir(dir, 0)
	if err != nil {
		return err
	}
	// Compiled first, which is not to count as time the tests take.
	exec.CommandContext(ctx, "go", "test", "-vet=off", "-run", "^$", "./"+dir).Run()
	profile := filepath.Join(temp, "cover")
	start := time.Now()
	if out, err := exec.CommandContext(ctx, "go", "test", "-count=1", "-coverprofile", profile, "./"+dir).CombinedOutput(); err != nil {
		return fmt.Errorf("the tests fail as they are: %v\n%s", err, out)
	}
	limit := 20*time.Second + 5*time.Since(start)
	reached, err := coverage(profile)
	if err != nil {
		return err
	}

	var mutants []*mutant
	for _, name := range pkg.GoFiles {
		if only != "" && name != only {
			continue
		}
		found, err := mutantsOf(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		mutants = append(mutants, found...)
	}

	keep := c.files()
	var using sync.RWMutex // the cache
	work := make(chan *mutant)
	var workers sync.WaitGroup
	var mu sync.Mutex
	tried, invalid := 0, 0
	for n := range jobs {
		workers.Go(func() {
			for m := range work {
				using.RLock()
				noticed, valid := noticed(ctx, filepath.Join(temp, strconv.Itoa(n)), dir, m, limit)
				using.RUnlock()
				mu.Lock()
				if valid {
					tried++
					m.survived = !noticed
				} else {
					invalid++
				}
				full := (tried+invalid)%100 == 0
				mu.Unlock()
				if full {
					using.Lock()
					c.only(keep)
					using.Unlock()
				}
			}
		})
	}
	left := 0
	for _, m := range mutants {
		if ctx.Err() != nil {
			break
		}
		if m.covered = reached(filepath.Base(m.file), m.line); m.covered {
			work <- m
		} else {
			left++
		}
	}
	close(work)
	workers.Wait()
	c.only(keep)
	if ctx.Err() != nil {
		return errors.New("ended before it was done")
	}

	survived := 0
	for _, m := range mutants {
		if m.survived {
			survived++
			fmt.Printf("%s:%d: %s\n", m.file, m.line, m.what)
		}
	}
	fmt.Printf("%s: of %d faults the tests notice %d; %d more are where no test gets, in %v\n",
		arg, tried, tried-survived, left, time.Since(start).Round(time.Second))
	return nil
}

// coverage reads which lines of which files the tests run.
func coverage(profile string) (reached func(file string, line int) bool, err error) {
	data, err := os.ReadFile(profile)
	if err != nil {
		return nil, err
	}
	type block struct{ from, to int }
	run := map[string][]block{}
	for line := range strings.Lines(string(data)) {
		// name.go:line.column,line.column statements count
		at, rest, ok := strings.Cut(line, ".go:")
		var b block
		var c1, c2, statements, count int
		if !ok {
			continue
		}
		if _, err := fmt.Sscanf(rest, "%d.%d,%d.%d %d %d", &b.from, &c1, &b.to, &c2, &statements, &count); err == nil && count > 0 {
			name := at[strings.LastIndex(at, "/")+1:] + ".go"
			run[name] = append(run[name], b)
		}
	}
	return func(file string, line int) bool {
		return slices.ContainsFunc(run[file], func(b block) bool { return b.from <= line && line <= b.to })
	}, nil
}

// noticed runs the tests with a fault in place. A fault that does not
// compile is not valid.
func noticed(ctx context.Context, temp, dir string, m *mutant, limit time.Duration) (noticed, valid bool) {
	source, err := os.ReadFile(m.file)
	if err != nil {
		return false, false
	}
	os.MkdirAll(temp, 0o755)
	faulty, overlay := filepath.Join(temp, "faulty.go"), filepath.Join(temp, "overlay.json")
	os.WriteFile(faulty, slices.Concat(source[:m.start], []byte(m.with), source[m.end:]), 0o644)
	abs, _ := filepath.Abs(m.file)
	replace, _ := json.Marshal(map[string]map[string]string{"Replace": {abs: faulty}})
	os.WriteFile(overlay, replace, 0o644)

	ctx, cancel := context.WithTimeout(ctx, limit+30*time.Second)
	defer cancel()
	args := []string{"go", "test", "-overlay", overlay, "-vet=off", "-count=1", "-failfast", "-timeout", limit.String(), "./" + dir}
	if runtime.GOOS != "windows" {
		// A fault can make a loop that never ends fill the memory: no
		// program gets more than 4 GB of it.
		args = append([]string{"sh", "-c", `ulimit -v 4194304; exec "$0" "$@"`}, args...)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if bytes.Contains(out, []byte("[build failed]")) || bytes.Contains(out, []byte("[setup failed]")) {
		return false, false
	}
	var failed *exec.ExitError
	return errors.As(err, &failed) || ctx.Err() != nil, true
}

// swaps are the operators that are taken for one another.
var swaps = map[token.Token]token.Token{
	token.EQL: token.NEQ, token.NEQ: token.EQL,
	token.LSS: token.LEQ, token.LEQ: token.LSS, token.GTR: token.GEQ, token.GEQ: token.GTR,
	token.LAND: token.LOR, token.LOR: token.LAND,
	token.ADD: token.SUB, token.SUB: token.ADD, token.MUL: token.QUO, token.QUO: token.MUL,
}

// mutantsOf lists the faults for a file: operators taken for others, true
// for false, conditions that always or never hold, and statements left out.
func mutantsOf(file string) ([]*mutant, error) {
	source, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	files := token.NewFileSet()
	tree, err := parser.ParseFile(files, file, source, parser.ParseComments)
	if err != nil || ast.IsGenerated(tree) {
		return nil, err
	}
	var out []*mutant
	add := func(from, to token.Pos, with, what string) {
		at := files.Position(from)
		out = append(out, &mutant{file: file, line: at.Line, start: at.Offset, end: files.Position(to).Offset, with: with, what: what})
	}
	text := func(n ast.Node) string {
		t := strings.Join(strings.Fields(string(source[files.Position(n.Pos()).Offset:files.Position(n.End()).Offset])), " ")
		if len(t) > 90 {
			t = t[:90] + "..."
		}
		return t
	}
	leaveOut := func(s ast.Stmt) {
		switch s := s.(type) {
		case *ast.ExprStmt:
			if strings.Contains(text(s), "log.") {
				return // what the log says is not tested
			}
		case *ast.AssignStmt:
			if s.Tok == token.DEFINE {
				return
			}
		case *ast.IncDecStmt, *ast.DeferStmt, *ast.GoStmt, *ast.BranchStmt:
		default:
			return
		}
		add(s.Pos(), s.End(), "{}", "left out: "+text(s))
	}
	ast.Inspect(tree, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GenDecl:
			return n.Tok == token.VAR // constants and types have no faults to find
		case *ast.BinaryExpr:
			if other, ok := swaps[n.Op]; ok {
				if lit, ok := n.X.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					break
				}
				add(n.OpPos, n.OpPos+token.Pos(len(n.Op.String())), other.String(), fmt.Sprintf("%s for %s: %s", other, n.Op, text(n)))
			}
		case *ast.IfStmt:
			add(n.Cond.Pos(), n.Cond.End(), "true || ("+string(source[files.Position(n.Cond.Pos()).Offset:files.Position(n.Cond.End()).Offset])+")", "always true: "+text(n.Cond))
			add(n.Cond.Pos(), n.Cond.End(), "false && ("+string(source[files.Position(n.Cond.Pos()).Offset:files.Position(n.Cond.End()).Offset])+")", "never true: "+text(n.Cond))
		case *ast.Ident:
			if n.Name == "true" {
				add(n.Pos(), n.End(), "false", "false for true")
			} else if n.Name == "false" {
				add(n.Pos(), n.End(), "true", "true for false")
			}
		case *ast.BlockStmt:
			for _, s := range n.List {
				leaveOut(s)
			}
		case *ast.CaseClause:
			for _, s := range n.Body {
				leaveOut(s)
			}
		case *ast.CommClause:
			for _, s := range n.Body {
				leaveOut(s)
			}
		}
		return true
	})
	return out, nil
}
