package client

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"sshclient/internal/platform/localipc"
)

type LocalService struct {
	client ServiceClient
}

func NewLocalService(dir string) (*LocalService, error) {
	if dir == "" {
		dir = localipc.DefaultDir()
	} else {
		absolute, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		dir = absolute
	}

	entry, err := os.Executable()
	if err != nil {
		return nil, err
	}
	entry, err = filepath.EvalSymlinks(entry)
	if err != nil {
		return nil, err
	}
	daemon, err := daemonExecutablePath(entry, runtime.GOOS)
	if err != nil {
		return nil, err
	}
	if err := validateDaemonExecutable(daemon, runtime.GOOS); err != nil {
		return nil, err
	}
	if _, err := localipc.ExecutableCodeID(daemon); err != nil {
		return nil, err
	}

	return &LocalService{client: ServiceClient{Dir: dir, Executable: daemon}}, nil
}

func (s *LocalService) Client() ServiceClient {
	return s.client
}

func daemonExecutablePath(entry, goos string) (string, error) {
	if !filepath.IsAbs(entry) {
		return "", errors.New("程序入口必须是绝对路径")
	}
	entry = filepath.Clean(entry)
	name := "smallsshd"
	if goos == "windows" {
		name += ".exe"
	}

	parent := filepath.Dir(entry)
	if goos == "darwin" && filepath.Base(parent) == "MacOS" && filepath.Base(filepath.Dir(parent)) == "Contents" {
		return filepath.Join(filepath.Dir(parent), "Resources", name), nil
	}
	if filepath.Base(parent) == "cli" {
		return filepath.Join(filepath.Dir(parent), name), nil
	}
	return filepath.Join(parent, name), nil
}

func validateDaemonExecutable(path, goos string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return errors.New("固定本地服务程序必须是普通文件")
	}
	if goos != "windows" && info.Mode().Perm()&0111 == 0 {
		return errors.New("固定本地服务程序不可执行")
	}
	return nil
}

// Ensure starts only the fixed, verified headless executable when its socket is
// absent. An existing endpoint that fails identity checks is never replaced.
func (s *LocalService) Ensure(ctx context.Context) error {
	if _, err := s.client.Status(ctx); err == nil {
		return nil
	} else {
		probe, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if conn, dialErr := localipc.Dial(probe, filepath.Join(s.client.Dir, "service")); dialErr == nil {
			conn.Close()
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// The lock serializes simultaneous frontend starts without trusting socket existence.
	if err := localipc.Prepare(s.client.Dir); err != nil {
		return err
	}
	lockDir := filepath.Join(s.client.Dir, "service-start")
	release, err := localipc.Acquire(lockDir)
	if err != nil {
		if !serviceStartLockBusy(lockDir, err) {
			return fmt.Errorf("获取本地服务启动锁: %w", err)
		}
		return s.pollReady(ctx, nil, "等待本地服务启动超时")
	}
	defer release()
	if _, err := s.client.Status(ctx); err == nil {
		return nil
	}
	if started, err := localipc.StartManagedDaemon(ctx, s.client.Executable, s.client.Dir); started {
		managedCtx, cancelManaged := context.WithTimeout(ctx, 4*time.Second)
		readyErr := s.pollReady(managedCtx, nil, "托管本地服务启动超时")
		cancelManaged()
		if readyErr == nil {
			return nil
		}
		fmt.Fprintf(os.Stderr, "smallssh: LaunchAgent 就绪等待失败，回退直接启动: %v\n", readyErr)
	} else if err != nil {
		fmt.Fprintf(os.Stderr, "smallssh: LaunchAgent 未启用，回退直接启动: %v\n", err)
	}
	command := exec.Command(s.client.Executable, "--data-dir", s.client.Dir)
	configureServiceProcess(command)
	if err := command.Start(); err != nil {
		return fmt.Errorf("启动固定本地服务: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	return s.pollReady(ctx, done, "本地服务启动超时")
}

// serviceStartLockBusy reports whether Acquire failed only because another
// frontend holds the start lock. A file or private-directory error would not
// clear by waiting, so it is returned instead of polling for ten seconds.
func serviceStartLockBusy(dir string, err error) bool {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return false
	}
	return localipc.Prepare(dir) == nil
}

const (
	serviceReadyFirstDelay = 25 * time.Millisecond
	serviceReadyMaxDelay   = 200 * time.Millisecond
)

func nextServiceReadyDelay(delay time.Duration) time.Duration {
	return min(2*delay, serviceReadyMaxDelay)
}

// pollReady waits for the service with a bounded exponential backoff. exited
// is nil when another frontend started the process.
func (s *LocalService) pollReady(ctx context.Context, exited <-chan error, timeout string) error {
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	delay := serviceReadyFirstDelay
	for {
		if _, err := s.client.Status(ctx); err == nil {
			return nil
		}
		wait := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			wait.Stop()
			return ctx.Err()
		case err := <-exited:
			wait.Stop()
			return fmt.Errorf("本地服务未就绪即退出: %v", err)
		case <-deadline.C:
			wait.Stop()
			return errors.New(timeout)
		case <-wait.C:
		}
		delay = nextServiceReadyDelay(delay)
	}
}
