package source

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Pnakoryn/livery/internal/exit"
)

type exportFile struct {
	path string
	oid  string
	mode os.FileMode
}

// exportCommit reads Git trees and raw blobs. Archive attributes and ref
// decorations cannot change the exported content of a pinned commit.
func exportCommit(repo, commit, dir string, includeAllow bool, retry string) error {
	if !ValidCommit(commit) {
		return exit.Usagef("invalid Git commit %q for %s; select a valid commit and run %s", commit, repo, retry)
	}
	out, se, err := runGit("", "--no-replace-objects", "--git-dir", repo, "ls-tree", "-r", "-t", "-z", "--full-tree", commit)
	if err != nil {
		return exit.Environmentf("cannot list Git tree %s in %s: %s; check the repository, then run %s", commit, repo, gitReason(se), retry)
	}

	var files []exportFile
	var requests strings.Builder
	for entry := range strings.SplitSeq(strings.TrimSuffix(out, "\x00"), "\x00") {
		if entry == "" {
			continue
		}
		meta, name, _ := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if len(fields) != 3 || !ValidCommit(fields[2]) {
			return exit.Environmentf("invalid Git tree entry in %s; check the repository, then run %s", repo, retry)
		}
		if unsafeName(name) {
			return exit.Usagef("unsafe path %q in the shared repository; remove it and run %s", name, retry)
		}

		top, _, _ := strings.Cut(name, "/")
		mode := fields[0]
		switch top {
		case "livery.json", "base", "teams":
		case "secrets-allow":
			if !includeAllow {
				continue
			}
			if name != top || (mode != "100644" && mode != "100755") {
				return exit.Usagef("secrets-allow in the shared repository must be a regular file; replace it and run %s", retry)
			}
		default:
			continue
		}

		target := filepath.Join(dir, filepath.FromSlash(name))
		switch mode {
		// Keep gitlinks as empty directories, as git archive did.
		case "040000", "160000":
			if err := os.MkdirAll(target, 0o755); err != nil {
				return exit.Environmentf("cannot create %s: %v; check permissions, then run %s", target, err, retry)
			}
			continue
		case "120000":
			return exit.Usagef("%q in the shared repository is a link; links are not allowed, replace it with a regular file and run %s", name, retry)
		case "100644", "100755":
		default:
			return exit.Usagef("%q in the shared repository has an unsupported file type; remove it and run %s", name, retry)
		}
		perm := os.FileMode(0o644)
		if mode == "100755" {
			perm = 0o755
		}
		files = append(files, exportFile{target, fields[2], perm})
		requests.WriteString(fields[2] + "\n")
	}
	if len(files) > 0 {
		if err := exportBlobs(repo, files, requests.String(), retry); err != nil {
			return err
		}
	}
	return chmodDirs(dir, retry)
}

func unsafeName(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || part == "." || part == ".." {
			return true
		}
	}
	return false
}

func exportBlobs(repo string, files []exportFile, requests, retry string) error {
	gp, err := gitPath()
	if err != nil {
		return err
	}
	cmd := exec.Command(gp, slices.Concat(hardening, []string{"--no-replace-objects", "--git-dir", repo, "cat-file", "--batch"})...)
	cmd.Env = GitEnv("GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1")
	cmd.Stdin = strings.NewReader(requests)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return exit.Environmentf("cannot read Git blobs from %s: %v; check Git, then run %s", repo, err, retry)
	}
	if err := cmd.Start(); err != nil {
		return exit.Environmentf("cannot read Git blobs from %s: %v; check Git, then run %s", repo, err, retry)
	}
	reader := bufio.NewReader(stdout)
	for _, file := range files {
		if err := file.write(reader); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return exit.Environmentf("cannot export %s from %s: %v; check the repository and cache permissions, then run %s", file.path, repo, err, retry)
		}
	}
	_, readErr := io.Copy(io.Discard, reader)
	if err := cmd.Wait(); err != nil {
		return exit.Environmentf("cannot read Git blobs from %s: %s; check the repository, then run %s", repo, gitReason(stderr.String()), retry)
	}
	if readErr != nil {
		return exit.Environmentf("cannot read Git blobs from %s: %v; check the repository, then run %s", repo, readErr, retry)
	}
	return nil
}

func (file exportFile) write(reader *bufio.Reader) error {
	line, err := reader.ReadString('\n')
	if err != nil {
		return err
	}
	sizeText, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), file.oid+" blob ")
	size, err := strconv.ParseInt(sizeText, 10, 64)
	if !ok || err != nil || size < 0 {
		return fmt.Errorf("invalid Git blob header %q", line)
	}
	f, err := os.OpenFile(file.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, file.mode)
	if err != nil {
		return err
	}
	_, copyErr := io.CopyN(f, reader, size)
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	end, err := reader.ReadByte()
	if err != nil {
		return err
	}
	if end != '\n' {
		return fmt.Errorf("invalid Git blob terminator")
	}
	return os.Chmod(file.path, file.mode)
}
