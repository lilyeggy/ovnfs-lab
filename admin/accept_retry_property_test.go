//go:build darwin || linux

package admin

// Property for fix fc18858 ("retried a temporary accept error instead of
// ending serve"): every temporary accept errno, in every wrapping, makes
// Serve back off and keep accepting; unrelated errors still end Serve. The
// bounded domain is the five temporary errnos crossed with three error
// shapings and one to three consecutive failures, plus one non-temporary
// error.

import (
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
)

// acceptErrno returns err wrapped as an Accept failure, as a wrapped op error
// or a fmt-wrapped errno.
func acceptErrno(errno syscall.Errno, shape int) error {
	switch shape {
	case 0:
		return errno
	case 1:
		return &net.OpError{Op: "accept", Net: "unix", Err: os.NewSyscallError("accept", errno)}
	default:
		return fmt.Errorf("accept: %w", errno)
	}
}

func TestServeSurvivesTemporaryAcceptErrorsProperty(t *testing.T) {
	temporary := []syscall.Errno{syscall.EMFILE, syscall.ENFILE, syscall.ENOBUFS, syscall.ENOMEM, syscall.ECONNABORTED}
	for _, errno := range temporary {
		for shape := 0; shape < 3; shape++ {
			for failures := 1; failures <= 3; failures++ {
				errno, shape, failures := errno, shape, failures
				name := fmt.Sprintf("%v-shape%d-x%d", errno, shape, failures)
				t.Run(name, func(t *testing.T) {
					s := NewServer()
					logged := make(chan string, failures+1)
					s.Logf = func(format string, args ...any) { logged <- format }
					steps := make([]acceptStep, failures)
					for i := range steps {
						err := acceptErrno(errno, shape)
						steps[i] = func(net.Listener) (net.Conn, error) { return nil, err }
					}
					path, served := scriptedServe(t, s, steps...)
					s.Ready(Welcome{Version: 1}, nil, nil)
					select {
					case err := <-dialAsync(path):
						if err != nil {
							t.Fatalf("client after %d temporary errors: %v", failures, err)
						}
					case err := <-served:
						t.Fatalf("Serve ended on a temporary accept error: %v", err)
					case <-time.After(5 * time.Second):
						t.Fatal("client got no welcome")
					}
					if n := len(logged); n != failures {
						t.Fatalf("logged %d lines for %d temporary errors, want %d", n, failures, failures)
					}
				})
			}
		}
	}
}

func TestServeEndsOnNonTemporaryAcceptErrorProperty(t *testing.T) {
	for shape := 0; shape < 3; shape++ {
		shape := shape
		t.Run(fmt.Sprintf("shape%d", shape), func(t *testing.T) {
			s := NewServer()
			err := acceptErrno(syscall.EINVAL, shape)
			closed := func(net.Listener) (net.Conn, error) { return nil, err }
			_, served := scriptedServe(t, s, closed)
			select {
			case got := <-served:
				if !errors.Is(got, syscall.EINVAL) {
					t.Fatalf("Serve returned %v, want EINVAL", got)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("Serve kept running on a non-temporary accept error")
			}
		})
	}
}
