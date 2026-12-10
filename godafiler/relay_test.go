package godafiler

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gw31415/goda-filer.vim/internal/lsp"
)

// TestRelayHelper is the relay itself, run by TestRelayLSP as a process of
// its own (GODA_FILER_RELAY is its argument).
func TestRelayHelper(t *testing.T) {
	addr := os.Getenv("GODA_FILER_RELAY")
	if addr == "" {
		t.Skip("run by TestRelayLSP")
	}
	os.Exit(relayLSP([]string{addr}))
}

// The relay waits for a server that is not listening yet (the editor
// starting the Go side again), passes the messages both ways, and ends
// with the client's stdin.
func TestRelayLSP(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "lsp-e1.sock")
	cmd := exec.Command(os.Args[0], "-test.run=^TestRelayHelper$")
	cmd.Env = append(os.Environ(), "GODA_FILER_RELAY=unix:"+sock)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Not listening yet when the relay starts.
	time.Sleep(500 * time.Millisecond)
	l, err := lsp.Listen("unix:" + sock)
	if err != nil {
		t.Fatal(err)
	}
	s := lsp.New("test", nil)
	go s.Serve(l)
	defer s.Close()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}})
	fmt.Fprintf(in, "Content-Length: %d\r\n\r\n%s", len(b), b)
	r := bufio.NewReader(out)
	n := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		if v, ok := strings.CutPrefix(line, "Content-Length:"); ok {
			n, _ = strconv.Atoi(strings.TrimSpace(v))
		}
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		t.Fatal(err)
	}
	var m struct {
		ID     int `json:"id"`
		Result struct {
			ServerInfo struct{ Name string } `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &m); err != nil || m.ID != 1 {
		t.Fatalf("got %s (%v)", body, err)
	}
	in.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the relay: %v", err)
		}
	case <-time.After(5 * time.Second):
		cmd.Process.Kill()
		t.Fatal("the relay did not end with its stdin")
	}
}

func TestRelayUsage(t *testing.T) {
	if code := relayLSP(nil); code != 2 {
		t.Fatalf("no address: %d", code)
	}
	if code := relayLSP([]string{"/tmp/x.sock"}); code != 2 {
		t.Fatalf("no network: %d", code)
	}
}
