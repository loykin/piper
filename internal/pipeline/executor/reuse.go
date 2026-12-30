package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/loykin/piper/internal/pipeline"
	"github.com/loykin/piper/internal/prepared"
)

// prepareReused runs the step's prepare commands with $PIPER_PREPARED_DIR,
// unless the same commands made that directory before from the same inputs
// (prepareKey). Without cfg.PreparedDir, as in a container, the directory
// is the attempt's own and always made. It returns the env with the variable
// and what ends the use.
func prepareReused(ctx context.Context, step *pipeline.Step, cfg ExecConfig, env []string, workDir string, stdout, stderr io.Writer) ([]string, func(), error) {
	if cfg.PreparedDir == nil {
		dir, err := os.MkdirTemp("", "piper-prepared-")
		if err != nil {
			return nil, nil, err
		}
		done := func() { _ = os.RemoveAll(dir) }
		env = setEnv(env, pipeline.PreparedDirVar+"="+dir)
		if err := runPrepare(ctx, step, env, workDir, stdout, stderr); err != nil {
			done()
			return nil, nil, err
		}
		return env, done, nil
	}
	key, err := prepareKey(step, env, workDir)
	if err != nil {
		return nil, nil, fmt.Errorf("read what prepare uses: %w", err)
	}
	path := cfg.PreparedDir(key)
	env = setEnv(env, pipeline.PreparedDirVar+"="+path)
	waiting := func() { slog.Info("another step is making the same prepared directory; waiting for it") }
	dir, err := prepared.Open(ctx, path, waiting, func() error {
		return runPrepare(ctx, step, env, workDir, stdout, stderr)
	})
	if err != nil {
		return nil, nil, err
	}
	if dir.Reused {
		slog.Info("prepare skipped: the same commands made this directory before", "dir", path)
	}
	return env, func() { _ = dir.Close() }, nil
}

var (
	// wordPattern splits a command line, or a file that names others, into words.
	wordPattern = regexp.MustCompile("[^\\s\"'`=;|&<>(){}\\[\\]$,]+")
	varPattern  = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)`)
)

// maxNamingFile is the size up to which a file is searched for names of others.
const maxNamingFile = 1 << 20

// prepareKey names what the prepare commands make: the commands, and what they
// name. That is the variables with their values, the programs on PATH, the
// files, the files those name in turn (requirements.txt with -r base.txt), and
// the directories of the work directory. The step's own env counts whole.
func prepareKey(step *pipeline.Step, env []string, workDir string) (string, error) {
	k := &keyer{h: sha256.New(), workDir: workDir, seen: map[string]bool{}}
	k.add("v1")
	for _, e := range stepEnv(step.Options.Env) {
		k.add("env", e)
	}
	for _, command := range step.Run.Prepare {
		k.add(append([]string{"command"}, command...)...)
		for _, arg := range command {
			for _, m := range varPattern.FindAllStringSubmatch(arg, -1) {
				if m[1] != pipeline.PreparedDirVar {
					k.add("var", m[1], envValue(env, m[1]))
				}
			}
			for _, word := range words(arg) {
				k.program(word, envValue(env, "PATH"))
				if err := k.path(word, workDir, true); err != nil {
					return "", err
				}
			}
		}
	}
	return hex.EncodeToString(k.h.Sum(nil))[:32], nil
}

type keyer struct {
	h       hash.Hash
	workDir string
	seen    map[string]bool
}

func (k *keyer) add(parts ...string) {
	for _, p := range parts {
		fmt.Fprintf(k.h, "%d:%s\n", len(p), p)
	}
}

// words are the words of text, and of an option with its value attached
// (-rrequirements.txt) the value too.
func words(text string) []string {
	out := wordPattern.FindAllString(text, -1)
	for _, w := range out {
		if len(w) > 2 && w[0] == '-' && w[1] != '-' {
			out = append(out, w[2:])
		}
	}
	return out
}

// program adds the file a word runs, so that another Python makes another
// directory.
func (k *keyer) program(word, path string) {
	if strings.ContainsRune(word, '/') || k.seen["program "+word] {
		return
	}
	k.seen["program "+word] = true
	for _, dir := range filepath.SplitList(path) {
		file, err := filepath.EvalSymlinks(filepath.Join(dir, word))
		if err != nil {
			continue
		}
		if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			k.add("program", word, file, fmt.Sprint(info.Size(), info.ModTime().UnixNano()))
			return
		}
	}
}

// path adds the file a word names, seen from dir, or a directory of the work
// directory.
func (k *keyer) path(word, dir string, dirs bool) error {
	path := word
	if !filepath.IsAbs(word) {
		path = filepath.Join(dir, word)
	}
	info, err := os.Stat(path)
	if err != nil || k.seen[path] {
		return nil // not a path
	}
	rel, err := filepath.Rel(k.workDir, path)
	local := err == nil && filepath.IsLocal(rel)
	switch {
	case info.Mode().IsRegular():
		k.seen[path] = true
		return k.file(path, displayPath(path, rel, local), true)
	case info.IsDir() && dirs && local:
		k.seen[path] = true
		return filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			if err != nil || !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".piper-") {
				return err
			}
			rel, err := filepath.Rel(k.workDir, p)
			if err != nil {
				return err
			}
			return k.file(p, rel, false)
		})
	}
	return nil
}

func displayPath(path, rel string, local bool) string {
	if local {
		return rel // the work directory is another in every run
	}
	return path
}

func (k *keyer) file(path, name string, names bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	content := sha256.New()
	var text strings.Builder
	n, err := io.Copy(io.MultiWriter(content, &limited{w: &text, left: maxNamingFile}), f)
	if err != nil {
		return err
	}
	k.add("file", name, hex.EncodeToString(content.Sum(nil)))
	if !names || n > maxNamingFile || strings.ContainsRune(text.String(), 0) {
		return nil
	}
	for _, word := range words(text.String()) {
		if err := k.path(word, filepath.Dir(path), false); err != nil {
			return err
		}
	}
	return nil
}

// limited keeps the first left bytes and drops the rest.
type limited struct {
	w    io.Writer
	left int
}

func (l *limited) Write(p []byte) (int, error) {
	n := min(len(p), l.left)
	l.left -= n
	if _, err := l.w.Write(p[:n]); err != nil {
		return 0, err
	}
	return len(p), nil
}

func envValue(env []string, name string) string {
	i := slices.IndexFunc(env, func(e string) bool { return strings.HasPrefix(e, name+"=") })
	if i < 0 {
		return ""
	}
	return env[i][len(name)+1:]
}
