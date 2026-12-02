// Package client talks to the agent socket.
package client

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"time"

	"github.com/kentajansltd/hoskiacp/internal/agent/proto"
)

// Client sends requests to the agent.
type Client struct {
	Socket  string
	Timeout time.Duration // per call; default 5 minutes (jobs run synchronously)
}

func New(socket string) *Client { return &Client{Socket: socket} }

// Do sends one request and returns the raw response.
func (c *Client) Do(ctx context.Context, req proto.Request) (*proto.Response, error) {
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return nil, fmt.Errorf("ajana bağlanılamadı (%s): %w", c.Socket, err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Write(append(b, '\n')); err != nil {
		return nil, err
	}
	r := bufio.NewReaderSize(conn, 64<<10)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("ajan yanıtı okunamadı: %w", err)
	}
	var resp proto.Response
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// Call runs op and decodes the result into out (may be nil). A failed op is
// returned as *proto.Error.
func (c *Client) Call(ctx context.Context, req proto.Request, out any) (jobID int64, err error) {
	resp, err := c.Do(ctx, req)
	if err != nil {
		return 0, err
	}
	if !resp.OK {
		if resp.Error == nil {
			return resp.JobID, &proto.Error{Code: proto.CodeInternal, Message: "bilinmeyen hata"}
		}
		return resp.JobID, resp.Error
	}
	if out != nil && len(resp.Result) > 0 {
		if err := json.Unmarshal(resp.Result, out); err != nil {
			return resp.JobID, err
		}
	}
	return resp.JobID, nil
}

// Args marshals v for proto.Request.Args.
func Args(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
