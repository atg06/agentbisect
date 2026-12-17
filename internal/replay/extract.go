package replay

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// norm normalizes a repo-relative path to a clean, forward-slash form.
func norm(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = path.Clean(p)
	return strings.TrimPrefix(p, "./")
}

// safeRel validates that rel is a relative path that stays inside its root.
func safeRel(rel string) (string, error) {
	rel = strings.ReplaceAll(rel, "\\", "/")
	if rel == "" || strings.HasPrefix(rel, "/") || filepath.IsAbs(rel) || (len(rel) > 1 && rel[1] == ':') {
		return "", fmt.Errorf("unsafe path %q", rel)
	}
	c := path.Clean(rel)
	if c == ".." || strings.HasPrefix(c, "../") || c == "." {
		return "", fmt.Errorf("unsafe path %q", rel)
	}
	return c, nil
}

// safeJoin joins root and rel, refusing traversal and any symlinked parent directory.
func safeJoin(root, rel string) (string, error) {
	c, err := safeRel(rel)
	if err != nil {
		return "", err
	}
	cur := root
	parts := strings.Split(c, "/")
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		if i == len(parts)-1 {
			break
		}
		fi, err := os.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				break // remaining components do not exist yet; cannot be symlinks
			}
			return "", err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("path %q passes through a symlink", rel)
		}
	}
	return filepath.Join(root, filepath.FromSlash(c)), nil
}

// writeFile writes content to rel under root without ever following symlinks.
func writeFile(root, rel string, content string, mode fs.FileMode) error {
	target, err := safeJoin(root, rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if fi, err := os.Lstat(target); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || fi.IsDir() {
			if err := os.RemoveAll(target); err != nil {
				return err
			}
		}
	}
	if mode == 0 {
		mode = 0o644
	}
	return os.WriteFile(target, []byte(content), mode)
}

// removeFile deletes rel under root and prunes now-empty parent directories.
func removeFile(root, rel string) error {
	target, err := safeJoin(root, rel)
	if err != nil {
		return err
	}
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		return err
	}
	for d := filepath.Dir(target); d != root && strings.HasPrefix(d, root); d = filepath.Dir(d) {
		if err := os.Remove(d); err != nil { // fails if non-empty
			break
		}
	}
	return nil
}

// gitArchive exports ref of repo into dst using `git archive` (never touches the worktree).
func gitArchive(repo, ref, dst string) error {
	cmd := exec.Command("git", "-C", repo, "archive", "--format=tar", ref)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("git archive: %w", err)
	}
	xerr := extractTar(out, dst)
	_, _ = io.Copy(io.Discard, out)
	werr := cmd.Wait()
	if werr != nil {
		return fmt.Errorf("git archive %s failed: %v: %s", ref, werr, strings.TrimSpace(stderr.String()))
	}
	return xerr
}

// extractTar unpacks a tar stream into dst, preserving symlinks and guarding against traversal.
func extractTar(r io.Reader, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading archive: %w", err)
		}
		switch hdr.Typeflag {
		case tar.TypeXGlobalHeader:
			continue
		case tar.TypeDir:
			name := strings.TrimSuffix(strings.TrimPrefix(hdr.Name, "./"), "/")
			if name == "" || name == "." {
				continue
			}
			target, err := safeJoin(dst, name)
			if err != nil {
				return fmt.Errorf("archive entry rejected: %w", err)
			}
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			target, err := safeJoin(dst, strings.TrimPrefix(hdr.Name, "./"))
			if err != nil {
				return fmt.Errorf("archive entry rejected: %w", err)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, hdr.FileInfo().Mode().Perm()|0o600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink:
			target, err := safeJoin(dst, strings.TrimPrefix(hdr.Name, "./"))
			if err != nil {
				return fmt.Errorf("archive entry rejected: %w", err)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil && runtime.GOOS != "windows" {
				return err
			}
		default:
			// hardlinks, devices, fifos: ignored
		}
	}
}

// copyTree makes a real copy of src into dst (no hardlinks). Symlinks are preserved.
func copyTree(src, dst string) error {
	if ents, err := os.ReadDir(dst); err == nil && len(ents) > 0 {
		return fmt.Errorf("destination %s is not empty", dst)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if err := os.Symlink(link, target); err != nil && runtime.GOOS != "windows" {
				return err
			}
			return nil
		case d.Type().IsRegular():
			fi, err := d.Info()
			if err != nil {
				return err
			}
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			defer in.Close()
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode().Perm()|0o600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, in); err != nil {
				out.Close()
				return err
			}
			return out.Close()
		}
		return nil
	})
}
