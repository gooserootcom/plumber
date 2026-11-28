package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// mcpCmd bridges an MCP client that speaks stdio (newline-delimited JSON-RPC) to
// a Plumber server's /mcp endpoint. Messages are forwarded concurrently so a
// long call (wait_for_run) doesn't hold up pings or other tool calls.
func mcpCmd(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	server := fs.String("server", env("GOOSE_SERVER", env("GOOSE_URL", "http://localhost:8080")), "server URL")
	token := fs.String("token", env("GOOSE_TOKEN", ""), "API token (Profile → API tokens)")
	fs.Parse(args)
	if *token == "" {
		return fmt.Errorf("an API token is required: --token or GOOSE_TOKEN")
	}
	endpoint := strings.TrimRight(*server, "/") + "/mcp"
	ctx, cancel := signalContext()
	defer cancel()

	client := &http.Client{Timeout: 10 * time.Minute} // wait_for_run may block for minutes
	var outMu sync.Mutex
	write := func(b []byte) {
		var buf bytes.Buffer
		if json.Compact(&buf, b) != nil {
			return
		}
		buf.WriteByte('\n')
		outMu.Lock()
		os.Stdout.Write(buf.Bytes())
		outMu.Unlock()
	}
	var wg sync.WaitGroup
	in := bufio.NewReader(os.Stdin)
	for {
		line, err := in.ReadBytes('\n')
		if msg := bytes.TrimSpace(line); len(msg) > 0 {
			wg.Add(1)
			go func(msg []byte) {
				defer wg.Done()
				resp, err := mcpForward(ctx, client, endpoint, *token, msg)
				if err != nil {
					fmt.Fprintln(os.Stderr, "goose mcp:", err)
					if id := rpcID(msg); id != nil {
						b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32603, "message": err.Error()}})
						write(b)
					}
					return
				}
				if len(resp) > 0 {
					write(resp)
				}
			}(msg)
		}
		if err != nil {
			wg.Wait()
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func mcpForward(ctx context.Context, client *http.Client, endpoint, token string, msg []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(msg))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusAccepted {
		return nil, nil
	}
	if (res.StatusCode >= 400 && !json.Valid(body)) || res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		var e struct{ Error string }
		_ = json.Unmarshal(body, &e)
		if e.Error == "" {
			e.Error = strings.TrimSpace(string(body))
		}
		return nil, fmt.Errorf("%s: %s %s", endpoint, res.Status, e.Error)
	}
	return body, nil
}

// rpcID returns the id of a JSON-RPC request, or nil for notifications.
func rpcID(msg []byte) any {
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if json.Unmarshal(msg, &m) != nil || len(m.ID) == 0 || m.Method == "" {
		return nil
	}
	return m.ID
}
