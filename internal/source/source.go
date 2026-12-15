package source

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Pnakoryn/livery/internal/exit"
)

// Resolved is a channel resolved to one commit of the source.
type Resolved struct {
	Source  string
	Channel string
	Tag     string // empty for channel next
	Commit  string // full Git commit ID
	Newest  string // the newest vX.Y.Z tag in the cache after the fetch; empty when there is none
}

func gitPath() (string, error) {
	p, err := exec.LookPath("git")
	if err != nil {
		return "", exit.Environmentf("git is needed but was not found in PATH; install git and run the command again")
	}
	return p, nil
}

// gitReason returns git's reason from its stderr: the text of the first "fatal: " line, else of
// the first "error: " line, else the last non-empty line.
func gitReason(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for _, prefix := range []string{"fatal: ", "error: "} {
		for _, l := range lines {
			if t, ok := strings.CutPrefix(strings.TrimSpace(l), prefix); ok {
				return strings.TrimSpace(t)
			}
		}
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return ""
}

// isLocalPath reports whether addr is a path: no "://" and no ":" before the first "/"
// (host:path is a remote address).
func isLocalPath(addr string) bool {
	if strings.Contains(addr, "://") {
		return false
	}
	i := strings.Index(addr, ":")
	return i < 0 || strings.Contains(addr[:i], "/")
}

// localEnvVars are the repository-local variables of `git rev-parse --local-env-vars`.
// git exports them to hooks, `rebase -x` commands and `!` aliases; they must not reach
// livery's own git calls, which work in the source cache.
var localEnvVars = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR", "GIT_NAMESPACE", "GIT_PREFIX",
	"GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT", "GIT_GRAFT_FILE",
	"GIT_IMPLICIT_WORK_TREE", "GIT_NO_REPLACE_OBJECTS", "GIT_REPLACE_REF_BASE",
	"GIT_SHALLOW_FILE", "GIT_INTERNAL_SUPER_PREFIX",
}

func isLocalEnv(kv string) bool {
	name, _, _ := strings.Cut(kv, "=")
	for _, v := range localEnvVars {
		if name == v {
			return true
		}
	}
	return strings.HasPrefix(name, "GIT_CONFIG_KEY_") || strings.HasPrefix(name, "GIT_CONFIG_VALUE_")
}

// GitEnv returns the environment for a git subprocess: os.Environ() without the
// repository-local variables, plus extra.
func GitEnv(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !isLocalEnv(kv) {
			env = append(env, kv)
		}
	}
	return append(env, extra...)
}

// hardening is passed to every git call, before the subcommand: livery never runs a command the
// repository's own config names (a core.fsmonitor program) or a hook from it.
var hardening = []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null"}

// remoteTransports are the transports a git call that talks to a source may use: the ones
// behind an https:// or ssh:// address (also host:path), a git:// address, and a folder or file://
// address. Every other one, ext:: and fd:: and any remote helper included, is refused whatever the
// user's git config or GIT_ALLOW_PROTOCOL say.
var remoteTransports = []string{"https", "ssh", "git", "file"}

// remoteArgs is passed to git calls that talk to a source, in addition to hardening.
var remoteArgs = func() []string {
	args := []string{"-c", "protocol.allow=never"}
	for _, t := range remoteTransports {
		args = append(args, "-c", "protocol."+t+".allow=always")
	}
	return args
}()

// remoteEnv is the extra environment of a git call that talks to a source. GIT_ALLOW_PROTOCOL
// beats every protocol.* key of the git config (also a protocol.ext.allow=always that a
// protocol.allow=never does not override), so it is always set: to remoteTransports, or to the
// part of the user's own value that is in remoteTransports (the user may forbid more).
func remoteEnv() []string {
	allowed := remoteTransports
	if list, ok := os.LookupEnv("GIT_ALLOW_PROTOCOL"); ok {
		allowed = nil
		for t := range strings.SplitSeq(list, ":") {
			if slices.Contains(remoteTransports, t) {
				allowed = append(allowed, t)
			}
		}
	}
	return []string{"GIT_PROTOCOL_FROM_USER=0", "GIT_ALLOW_PROTOCOL=" + strings.Join(allowed, ":")}
}

// runGit runs git with args (in dir when non-empty) and returns stdout and the stderr.
func runGit(dir string, args ...string) (stdout, stderr string, err error) {
	return runGitInput(dir, nil, args...)
}

func runGitInput(dir string, stdin io.Reader, args ...string) (stdout, stderr string, err error) {
	return runGitEnv(dir, stdin, nil, args...)
}

// runGitRemote runs a git call that talks to a source (ls-remote, fetch): only remoteTransports
// are allowed.
func runGitRemote(dir string, args ...string) (stdout, stderr string, err error) {
	return execGit(dir, nil, remoteEnv(), remoteArgs, args)
}

// runGitEnv is runGitInput with extra environment variables.
func runGitEnv(dir string, stdin io.Reader, extra []string, args ...string) (stdout, stderr string, err error) {
	return execGit(dir, stdin, extra, nil, args)
}

// execGit is the one place livery starts git for its own calls: hardening, then the config
// options in config, then args.
func execGit(dir string, stdin io.Reader, extra, config, args []string) (stdout, stderr string, err error) {
	gp, err := gitPath()
	if err != nil {
		return "", "", err
	}
	cmd := exec.Command(gp, slices.Concat(hardening, config, args)...)
	cmd.Dir = dir
	cmd.Stdin = stdin
	cmd.Env = GitEnv(append([]string{"GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1"}, extra...)...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err = cmd.Run()
	return out.String(), errb.String(), err
}

// ErrNotCheckout is HeadCommit's error for a folder that is not inside a git checkout, or whose
// checkout has no commit yet.
var ErrNotCheckout = errors.New("not in a git checkout")

// HeadCommit returns the full commit ID that the git checkout holding dir is at and the
// checkout's top-level folder. It returns ErrNotCheckout when dir is not inside a checkout (or
// it has no commit), and an error with git's own message when git refuses the checkout for
// another reason (a repository owned by another user, a broken .git/config). It only reads;
// there is no fetch.
func HeadCommit(dir string) (commit, toplevel string, err error) {
	// LC_ALL=C: the reason is told apart by git's message, so it must not be translated.
	out, stderr, err := runGitEnv(dir, nil, []string{"LC_ALL=C"}, "rev-parse", "--show-toplevel", "--verify", "--quiet", "HEAD^{commit}")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if err == nil && len(lines) == 2 && lines[0] != "" && lines[1] != "" {
		return lines[1], lines[0], nil
	}
	var msg string
	for l := range strings.SplitSeq(stderr, "\n") {
		if m, ok := strings.CutPrefix(strings.TrimSpace(l), "fatal: "); ok {
			msg = m
			break
		}
	}
	if msg == "" || strings.Contains(msg, "not a git repository") {
		return "", "", ErrNotCheckout
	}
	return "", "", errors.New(msg)
}

// WorktreeRoot finds the Git working tree containing dir, including linked worktrees.
// It returns "" when Git cannot find a valid working tree.
func WorktreeRoot(dir string) string {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return ""
	}
	out, _, err := runGit(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	root := strings.TrimSuffix(out, "\n")
	if !filepath.IsAbs(root) {
		return ""
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return root
}

func cacheName(source string) string {
	base := strings.TrimRight(filepath.ToSlash(source), "/")
	if base != "" {
		base = path.Base(base)
	}
	base = strings.TrimSuffix(base, ".git")
	var b strings.Builder
	for _, r := range base {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	name := b.String()
	if name == "" {
		name = "src"
	}
	sum := sha256.Sum256([]byte(source))
	return name + "-" + hex.EncodeToString(sum[:])[:12] + ".git"
}

// ShortCommit returns the first 12 characters of a commit hash.
func ShortCommit(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}

// ValidCommit reports whether s is a full Git commit ID in hexadecimal.
func ValidCommit(s string) bool {
	return objectFormat(s) != ""
}

func objectFormat(oid string) string {
	var format string
	switch len(oid) {
	case 40:
		format = "sha1"
	case sha256.Size * 2:
		format = "sha256"
	default:
		return ""
	}
	if _, err := hex.DecodeString(oid); err != nil {
		return ""
	}
	return format
}

// advertisedFormat reads an object ID from git ls-remote output.
func advertisedFormat(refs string) string {
	for line := range strings.SplitSeq(refs, "\n") {
		oid, _, ok := strings.Cut(line, "\t")
		if format := objectFormat(oid); ok && format != "" {
			return format
		}
	}
	return "sha1" // An empty repository has no advertised object IDs.
}

// Canonical cleans absolute local paths and makes existing relative local paths absolute.
// Remote addresses and missing relative paths are returned unchanged.
func Canonical(src string) string {
	if src == "" || !isLocalPath(src) {
		return src
	}
	if filepath.IsAbs(src) {
		return filepath.Clean(src)
	}
	if _, err := os.Stat(src); err == nil {
		if abs, err := filepath.Abs(src); err == nil {
			return abs
		}
	}
	return src
}

// HasCredentials reports whether addr carries credentials: scheme://user:password@host with any
// scheme, or a user part alone over http or https (a token). git@host:path, ssh://git@host/path,
// paths and addresses without a user part have none.
func HasCredentials(addr string) bool {
	scheme, rest, ok := strings.Cut(addr, "://")
	if !ok || scheme == "" || strings.ContainsAny(scheme, "/@") {
		return false
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	at := strings.LastIndex(rest, "@")
	if at <= 0 {
		return false
	}
	if strings.Contains(rest[:at], ":") {
		return true
	}
	scheme = strings.ToLower(scheme)
	return scheme == "http" || scheme == "https"
}

// CredentialsError is the refusal of an address with credentials; prefix names where the
// address came from (a config file) or is empty; setup is the setup command to run again.
// The address itself is never in the message.
func CredentialsError(prefix, setup string) error {
	return exit.Usagef("%sthe source address has credentials in it; use an SSH address or a git credential helper, then run %s --source <address without credentials>", prefix, setup)
}

// Resolve fetches source into the bare cache below cacheDir and resolves channel to a commit.
func Resolve(cacheDir, source, channel, retry string) (Resolved, error) {
	if HasCredentials(source) {
		setup := "livery setup"
		if strings.HasSuffix(retry, " --project") {
			setup += " --project"
		}
		return Resolved{}, CredentialsError("", setup)
	}
	if !ValidChannel(channel) {
		return Resolved{}, exit.Usagef("channel %q is not valid; %s", channel, InvalidChannel(channel))
	}
	if strings.HasPrefix(source, "-") {
		return Resolved{}, exit.Usagef("source %q starts with '-' and would be read as a git option; give a URL or a path (use ./%s for a local directory)", source, source)
	}
	if _, err := gitPath(); err != nil {
		return Resolved{}, err
	}
	if retry == "" {
		retry = "livery update"
	}
	local := isLocalPath(source)
	if local {
		if _, err := os.Stat(source); err != nil && errors.Is(err, fs.ErrNotExist) {
			// A wrong path is a bad --source (or source key), not the environment: exit 2.
			return Resolved{}, exit.Usagef("source %s: no such folder; check the path, then run %s", source, retry)
		}
	}
	source = Canonical(source)
	fetchError := func(reason string) error {
		if local {
			return exit.Environmentf("cannot fetch source %s: %s; a shared repository folder needs a commit and a tag: in that folder run git init -b main, git add -A, git commit -m \"first release\", git tag v0.1.0; then run %s", source, reason, retry)
		}
		return exit.Environmentf("cannot fetch source %s: %s; check the address, your network and your git credentials (livery never lets git ask for a password: use an SSH address or a credential helper), then run %s", source, reason, retry)
	}
	repo := filepath.Join(cacheDir, "src", cacheName(source))
	var refs string
	var probed bool
	if _, err := os.Stat(filepath.Join(repo, "HEAD")); err != nil {
		if err := os.MkdirAll(repo, 0o755); err != nil {
			return Resolved{}, exit.Environmentf("cannot create cache %s: %v; check the directory permissions, then run %s", repo, err, retry)
		}
		out, se, err := runGitRemote("", "ls-remote", "--symref", "--", source)
		if err != nil {
			return Resolved{}, fetchError(gitReason(se))
		}
		refs, probed = out, true
		if _, se, err := runGit("", "init", "--bare", "-q", "--object-format="+advertisedFormat(refs), repo); err != nil {
			return Resolved{}, exit.Environmentf("cannot create cache %s: %s; check the directory permissions, then run %s", repo, gitReason(se), retry)
		}
	}
	if se, err := fetchRefs(repo, source); err != nil {
		reason := gitReason(se)
		if strings.Contains(reason, "mismatched algorithms") || strings.Contains(reason, "different hash algorithm") {
			return Resolved{}, exit.Environmentf("cannot fetch source %s into cache %s: %s; remove the cache directory %s, then run %s", source, repo, reason, repo, retry)
		}
		return Resolved{}, fetchError(reason)
	}

	so, se, err := runGit(repo, "tag", "-l")
	if err != nil {
		return Resolved{}, exit.Environmentf("cannot list tags of %s: %s; remove the cache directory %s, then run %s", source, gitReason(se), repo, retry)
	}
	tags := strings.Fields(so)
	releases := ReleaseTags(tags)
	res := Resolved{Source: source, Channel: channel}
	if len(releases) > 0 {
		res.Newest = releases[0]
	}
	var ref string
	switch channel {
	case "stable":
		if res.Newest == "" {
			skipped := ""
			for _, t := range tags {
				if why := NotRelease(t); why != "" {
					skipped += "; " + why
				}
			}
			return Resolved{}, exit.Findingf("%s: has no release yet (no vX.Y.Z tag%s); use the newest commit with livery setup --channel next, or tag a release in the shared repository", source, skipped)
		}
		res.Tag = res.Newest
		ref = "refs/tags/" + res.Tag
	case "next":
		if !probed {
			refs, se, err = runGitRemote("", "ls-remote", "--symref", "--", source, "HEAD")
			if err != nil {
				return Resolved{}, exit.Environmentf("cannot read HEAD of source %s: %s; then run %s", source, gitReason(se), retry)
			}
		}
		branch, ok := DefaultBranch(refs)
		if !ok {
			return Resolved{}, exit.Findingf("%s: no default branch (HEAD is not a symbolic ref); check the shared repository", source)
		}
		ref = "refs/heads/" + branch
	default:
		if _, _, err := runGit(repo, "rev-parse", "-q", "--verify", "refs/tags/"+channel); err != nil {
			return Resolved{}, exit.Usagef("%s", unknownTag(channel, source, releases))
		}
		res.Tag = channel
		ref = "refs/tags/" + channel
	}

	so, se, err = runGit(repo, "rev-parse", ref+"^{commit}")
	if err != nil {
		return Resolved{}, exit.Findingf("cannot resolve %s in source %s: %s", ref, source, gitReason(se))
	}
	res.Commit = strings.TrimSpace(so)
	return res, nil
}

// fetchRefs mirrors the source branches and tags into a bare repository.
func fetchRefs(repo, source string) (string, error) {
	_, stderr, err := runGitRemote(repo, "fetch", "--prune", "--force", "-q", "--", source,
		"+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*")
	return stderr, err
}

// ErrNotCached is wrapped by the error Cached returns when the cache does not hold the commit.
var ErrNotCached = errors.New("commit not in the cache")

// Cached resolves a commit already known (from a lock) in the bare cache below cacheDir without
// git fetch: no network. source must be the canonical address the lock records. Newest is the
// newest release tag the cache holds from the last fetch. A cache without the commit is an
// Environment error wrapping ErrNotCached.
func Cached(cacheDir, source, channel, tag, commit string) (Resolved, error) {
	res := Resolved{Source: source, Channel: channel, Tag: tag, Commit: commit}
	notCached := func() (Resolved, error) {
		e := exit.Environmentf("commit %s of %s is not in the cache %s", commit, source, cacheDir)
		e.Cause = ErrNotCached
		return res, e
	}
	if _, err := gitPath(); err != nil {
		return res, err
	}
	repo := filepath.Join(cacheDir, "src", cacheName(source))
	if _, err := os.Stat(filepath.Join(repo, "HEAD")); err != nil {
		return notCached()
	}
	if strings.HasPrefix(commit, "-") {
		return notCached()
	}
	if _, _, err := runGit(repo, "cat-file", "-e", commit+"^{commit}"); err != nil {
		return notCached()
	}
	if so, _, err := runGit(repo, "tag", "-l"); err == nil {
		if releases := ReleaseTags(strings.Fields(so)); len(releases) > 0 {
			res.Newest = releases[0]
		}
	}
	return res, nil
}

// Export extracts the selected Git commit into a private, temporary directory in the cache.
// The caller must call cleanup after reading the export.
func Export(cacheDir string, r Resolved) (dir string, cleanup func(), err error) {
	scratch, err := os.MkdirTemp(cacheDir, "export-")
	if err != nil {
		return "", nil, exit.Environmentf("cannot create an export in the cache %s: %v; check the cache permissions, then rerun livery", cacheDir, err)
	}
	cleanup = func() { _ = os.RemoveAll(scratch) }
	dir = filepath.Join(scratch, "tree")
	if err := os.Mkdir(dir, 0o755); err != nil {
		cleanup()
		return "", nil, exit.Environmentf("cannot create %s: %v; check the cache permissions, then rerun livery", dir, err)
	}
	repo := filepath.Join(cacheDir, "src", cacheName(r.Source))
	if err := exportCommit(repo, r.Commit, dir, false, "livery update"); err != nil {
		cleanup()
		return "", nil, err
	}
	return dir, cleanup, nil
}

// chmodDirs sets every directory below root (and root) to 0755, whatever the umask.
func chmodDirs(root, retry string) error {
	return filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return exit.Environmentf("cannot read %s: %v; check permissions, then run %s", p, err, retry)
		}
		if d.IsDir() {
			if err := os.Chmod(p, 0o755); err != nil {
				return exit.Environmentf("cannot chmod %s: %v; check permissions, then run %s", p, err, retry)
			}
		}
		return nil
	})
}

// unknownTag is the message for a channel tag the source does not have; releases is newest first.
func unknownTag(tag, source string, releases []string) string {
	if len(releases) == 0 {
		return fmt.Sprintf("tag %s does not exist in the shared repository %s; it has no release yet; use channel next, or tag a release", tag, source)
	}
	list := releases
	more := ""
	if len(list) > 10 {
		list = list[:10]
		more = ", ..."
	}
	return fmt.Sprintf("tag %s does not exist in the shared repository %s; the releases, newest first: %s%s; use channel stable or next, or one of them",
		tag, source, strings.Join(list, ", "), more)
}
