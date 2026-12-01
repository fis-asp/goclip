// Package mesalaunch stages goclip and selects a renderer before it starts.
package mesalaunch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const (
	Executable       = "goclip-windows-amd64.exe"
	ProbeNativeArg   = "--goclip-probe-opengl"
	ProbeMesaArg     = "--goclip-probe-llvmpipe"
	ProbeUnsupported = 10
	ProbeFailed      = 11
	probeTimeout     = 30 * time.Second
)

var (
	ErrStage       = errors.New("could not prepare goclip")
	ErrNativeProbe = errors.New("native OpenGL probe failed")
	ErrMesaProbe   = errors.New("Mesa LLVMpipe probe failed")
	ErrApp         = errors.New("goclip process failed")
	ErrCleanup     = errors.New("could not remove staged goclip files")

	mesaFiles = []string{"opengl32.dll", "libgallium_wgl.dll"}
)

type childRunner func(ctx context.Context, exe string, mesa bool, args ...string) (exitCode int, err error)

func Run(cacheDir, version string, payload fs.FS) error {
	return launch(cacheDir, version, payload, runChild)
}

func launch(cacheDir, version string, payload fs.FS, run childRunner) (runErr error) {
	runDir, err := os.MkdirTemp(cacheDir, "goclip-"+version+"-")
	if err != nil {
		return fmt.Errorf("%w: %w", ErrStage, err)
	}
	defer func() {
		if err := os.RemoveAll(runDir); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("%w: %w", ErrCleanup, err))
		}
	}()

	if err := stageFile(payload, runDir, Executable); err != nil {
		return fmt.Errorf("%w: %w", ErrStage, err)
	}
	exe := filepath.Join(runDir, Executable)
	status, err := probe(run, exe, false, ProbeNativeArg)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNativeProbe, err)
	}

	switch status {
	case 0:
		return runApp(run, exe, false)
	case ProbeUnsupported:
	default:
		return fmt.Errorf("%w: exit status %d", ErrNativeProbe, status)
	}

	mesaDir := filepath.Join(runDir, "mesa")
	if err := os.Mkdir(mesaDir, 0700); err != nil {
		return fmt.Errorf("%w: %w", ErrStage, err)
	}
	for _, file := range append([]string{Executable}, mesaFiles...) {
		if err := stageFile(payload, mesaDir, file); err != nil {
			return fmt.Errorf("%w: %w", ErrStage, err)
		}
	}
	exe = filepath.Join(mesaDir, Executable)
	status, err = probe(run, exe, true, ProbeMesaArg)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrMesaProbe, err)
	}
	if status != 0 {
		return fmt.Errorf("%w: exit status %d", ErrMesaProbe, status)
	}
	return runApp(run, exe, true)
}

func probe(run childRunner, exe string, mesa bool, arg string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	return run(ctx, exe, mesa, arg)
}

func runApp(run childRunner, exe string, mesa bool) error {
	status, err := run(context.Background(), exe, mesa)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrApp, err)
	}
	if status != 0 {
		return fmt.Errorf("%w: exit status %d", ErrApp, status)
	}
	return nil
}

func runChild(ctx context.Context, exe string, mesa bool, args ...string) (int, error) {
	child := exec.CommandContext(ctx, exe, args...)
	child.Dir = filepath.Dir(exe)
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if mesa {
		child.Env = append(child.Environ(), "GALLIUM_DRIVER=llvmpipe")
	}
	if err := child.Run(); err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), nil
		}
		return 0, err
	}
	return 0, nil
}

func stageFile(payload fs.FS, dir, name string) (err error) {
	source, err := payload.Open(name)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, source.Close())
	}()
	path := filepath.Join(dir, name)
	dest, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		return err
	}
	expected := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(dest, expected), source)
	if err := errors.Join(copyErr, dest.Close()); err != nil {
		return err
	}

	staged, err := os.Open(path)
	if err != nil {
		return err
	}
	actual := sha256.New()
	_, copyErr = io.Copy(actual, staged)
	if err := errors.Join(copyErr, staged.Close()); err != nil {
		return err
	}
	if !bytes.Equal(expected.Sum(nil), actual.Sum(nil)) {
		return fmt.Errorf("staged checksum mismatch for %s", name)
	}
	return nil
}
