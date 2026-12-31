//go:build !windows

package main

import (
	"os"
	"os/exec"
	"sync"

	"github.com/creack/pty"
)

type shellSession struct {
	file      *os.File
	cmd       *exec.Cmd
	waitDone  chan struct{}
	closeOnce sync.Once
}

func startShellSession(args []string, dir string) (*shellSession, error) {
	if len(args) == 0 {
		args = []string{"/bin/sh"}
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 80})
	if err != nil {
		return nil, err
	}
	waitDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waitDone)
	}()
	return &shellSession{file: f, cmd: cmd, waitDone: waitDone}, nil
}

func (s *shellSession) Read(p []byte) (int, error)  { return s.file.Read(p) }
func (s *shellSession) Write(p []byte) (int, error) { return s.file.Write(p) }

func (s *shellSession) Resize(rows, cols int) error {
	if rows <= 0 || cols <= 0 {
		return nil
	}
	return pty.Setsize(s.file, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
}

func (s *shellSession) Close() {
	s.closeOnce.Do(func() {
		if s.file != nil {
			_ = s.file.Close()
		}
		if s.cmd != nil && s.cmd.Process != nil && s.waitDone != nil {
			select {
			case <-s.waitDone:
			default:
				_ = s.cmd.Process.Kill()
			}
			<-s.waitDone
		}
	})
}
