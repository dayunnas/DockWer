//go:build windows

package main

import "errors"

type shellSession struct{}

var errPTYUnsupported = errors.New("宿主机终端 PTY 仅支持 Linux/macOS")

func startShellSession(args []string, dir string) (*shellSession, error) {
	return nil, errPTYUnsupported
}

func (s *shellSession) Read(p []byte) (int, error)  { return 0, errPTYUnsupported }
func (s *shellSession) Write(p []byte) (int, error) { return 0, errPTYUnsupported }
func (s *shellSession) Resize(rows, cols int) error { return errPTYUnsupported }
func (s *shellSession) Close()                      {}
