package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"filippo.io/age"
)

func runRestore(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	archive := fs.String("archive", "", "encrypted backup archive (.tar.gz.age)")
	root := fs.String("root", "", "deployment root to restore into (default: current directory)")
	yes := fs.Bool("yes", false, "skip confirmation")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *archive == "" {
		return errors.New("restore requires --archive")
	}
	if *root == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		*root = cwd
	}
	rootAbs, err := filepath.Abs(*root)
	if err != nil {
		return err
	}
	if !*yes {
		fmt.Fprintf(os.Stderr, "This restores data/stacks/caddy and root config into %s.\nStop Docompose and Caddy first. Continue? [y/N] ", rootAbs)
		var answer string
		_, _ = fmt.Fscanln(os.Stdin, &answer)
		if strings.ToLower(answer) != "y" && strings.ToLower(answer) != "yes" {
			return errors.New("restore cancelled")
		}
	}
	passphrase := strings.TrimSpace(os.Getenv("DOCOMPOSE_BACKUP_PASSPHRASE"))
	if passphrase == "" {
		fmt.Fprint(os.Stderr, "Backup passphrase: ")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			return err
		}
		passphrase = strings.TrimSpace(line)
	}
	if passphrase == "" {
		return errors.New("backup passphrase is required")
	}

	f, err := os.Open(*archive)
	if err != nil {
		return err
	}
	defer f.Close()
	identity, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return err
	}
	ar, err := age.Decrypt(f, identity)
	if err != nil {
		return fmt.Errorf("decrypt archive: %w", err)
	}
	gz, err := gzip.NewReader(ar)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer gz.Close()
	tmp, err := os.MkdirTemp("", "docompose-restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := extractTar(gz, tmp); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(tmp, "manifest.json")); err != nil {
		return errors.New("archive manifest.json is missing")
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	backupDir := filepath.Join(rootAbs, ".restore-before-"+stamp)
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return err
	}
	for _, name := range []string{"data", "stacks", "caddy", "compose.yaml", ".env", "config.yaml"} {
		src := filepath.Join(rootAbs, name)
		if _, err := os.Stat(src); err == nil {
			if err := os.Rename(src, filepath.Join(backupDir, name)); err != nil {
				return fmt.Errorf("backup current %s: %w", name, err)
			}
		}
	}
	for _, name := range []string{"data", "stacks", "caddy", "compose.yaml", ".env", "config.yaml"} {
		src := filepath.Join(tmp, name)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if err := copyPath(src, filepath.Join(rootAbs, name)); err != nil {
			return err
		}
	}
	fmt.Printf("restore complete: %s\nprevious files: %s\n", rootAbs, backupDir)
	return nil
}

func extractTar(r io.Reader, dst string) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(strings.TrimPrefix(h.Name, "/"))
		if name == "." || strings.HasPrefix(name, ".."+string(filepath.Separator)) || filepath.IsAbs(name) {
			return fmt.Errorf("unsafe archive path: %s", h.Name)
		}
		target := filepath.Join(dst, name)
		if h.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
			continue
		}
		if !h.FileInfo().Mode().IsRegular() {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		_, cpErr := io.Copy(out, tr)
		closeErr := out.Close()
		if cpErr != nil {
			return cpErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
}

func copyPath(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		b, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o600)
	}
	return filepath.Walk(src, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if fi.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !fi.Mode().IsRegular() {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		_, cpErr := io.Copy(out, in)
		closeErr := out.Close()
		if cpErr != nil {
			return cpErr
		}
		return closeErr
	})
}
