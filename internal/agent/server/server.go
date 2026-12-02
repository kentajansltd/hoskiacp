// Package server is the agent's Unix socket listener. It reads the peer's
// UID from the kernel (SO_PEERCRED) and only talks to root and the hoskia
// web user.
package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kentajansltd/hoskiacp/internal/agent/ops"
	"github.com/kentajansltd/hoskiacp/internal/agent/proto"
)

// Server serves the agent socket.
type Server struct {
	Service *ops.Service
	Log     *slog.Logger
	// AllowedUIDs may connect in addition to root (normally just hoskia).
	AllowedUIDs map[int]bool
	// SocketGID is the group that owns the socket (hoskia). -1 keeps the
	// process group (tests).
	SocketGID int

	wg sync.WaitGroup
}

// Listen creates the socket with mode 0660 and returns the listener.
func (s *Server) Listen(path string) (*net.UnixListener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	// Create the socket with no permissions for others from the start.
	old := unix.Umask(0o117)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	unix.Umask(old)
	if err != nil {
		return nil, err
	}
	l.SetUnlinkOnClose(true)
	if s.SocketGID >= 0 {
		if err := os.Chown(path, 0, s.SocketGID); err != nil {
			l.Close()
			return nil, err
		}
		if err := os.Chown(filepath.Dir(path), 0, s.SocketGID); err != nil {
			l.Close()
			return nil, err
		}
	}
	if err := os.Chmod(path, 0o660); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// Serve accepts connections until ctx is done.
func (s *Server) Serve(ctx context.Context, l *net.UnixListener) error {
	go func() {
		<-ctx.Done()
		l.Close()
	}()
	for {
		conn, err := l.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				s.wg.Wait()
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handle(ctx, conn)
		}()
	}
}

// PeerUID returns the UID of the process on the other end of conn.
func PeerUID(conn *net.UnixConn) (int, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return -1, err
	}
	var cred *unix.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return -1, err
	}
	if cerr != nil {
		return -1, cerr
	}
	return int(cred.Uid), nil
}

func (s *Server) handle(ctx context.Context, conn *net.UnixConn) {
	defer conn.Close()
	uid, err := PeerUID(conn)
	if err != nil {
		s.Log.Warn("peercred failed", "err", err)
		return
	}
	if uid != 0 && !s.AllowedUIDs[uid] {
		s.Log.Warn("rejected connection", "uid", uid)
		writeResp(conn, proto.Response{Error: proto.Errf(proto.CodeForbidden, "bu UID (%d) ajana bağlanamaz", uid)})
		return
	}
	conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	r := bufio.NewReaderSize(conn, 64<<10)
	line, err := readLine(r)
	if err != nil {
		writeResp(conn, proto.Response{Error: proto.Errf(proto.CodeInvalid, "istek okunamadı: %v", err)})
		return
	}
	var req proto.Request
	if err := json.Unmarshal(line, &req); err != nil {
		writeResp(conn, proto.Response{Error: proto.Errf(proto.CodeInvalid, "geçersiz JSON: %v", err)})
		return
	}
	conn.SetReadDeadline(time.Time{})
	start := time.Now()
	resp := s.Service.Handle(ctx, ops.Caller{UID: uid, IsRoot: uid == 0}, req)
	s.Log.Info("op", "op", req.Op, "actor", req.Actor, "uid", uid, "ok", resp.OK, "ms", time.Since(start).Milliseconds())
	conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	writeResp(conn, resp)
}

func readLine(r *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		buf = append(buf, chunk...)
		if len(buf) > proto.MaxMessage {
			return nil, fmt.Errorf("istek çok büyük")
		}
		if !isPrefix {
			return buf, nil
		}
	}
}

func writeResp(conn net.Conn, resp proto.Response) {
	b, err := json.Marshal(resp)
	if err != nil {
		b = []byte(`{"ok":false,"error":{"code":"internal","message":"marshal"}}`)
	}
	conn.Write(append(b, '\n'))
}
