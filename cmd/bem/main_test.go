package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const runMainEnv = "BEM_TEST_RUN_MAIN"

// TestMain lets the test binary act as the real server, so that tests can run
// main() in its own process.
func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// syncBuffer collects process output that is read while still being written.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func writePEM(t *testing.T, path, blockType string, der []byte) {
	t.Helper()
	data := pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der})
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

type testServer struct {
	url    string
	output *syncBuffer
	exited chan error
}

// startServer runs the server with the given standard input, which is not a
// terminal. An empty string means no input at all.
func startServer(t *testing.T, stdin string) *testServer {
	t.Helper()
	dir := t.TempDir()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	writePEM(t, certPath, "CERTIFICATE", cert)
	writePEM(t, keyPath, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(key))

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()

	config, err := json.Marshal(Config{ListenPort: port, CertPath: certPath, KeyPath: keyPath})
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "bem.json")
	if err := os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatal(err)
	}

	s := &testServer{
		url:    fmt.Sprintf("https://127.0.0.1:%d", port),
		output: &syncBuffer{},
		exited: make(chan error, 1),
	}
	cmd := exec.Command(os.Args[0], "-c", configPath)
	cmd.Env = append(os.Environ(), runMainEnv+"=1")
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = s.output, s.output
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	} // otherwise os/exec connects it to the null device, as systemd does
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		s.exited <- cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		cmd.Process.Kill()
		<-done
	})
	return s
}

func TestServerKeepsRunningWithoutTerminal(t *testing.T) {
	client := &http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
	}
	tests := []struct{ name, stdin, wantOutput string }{
		{"no input", "", ""},
		{"piped command", "help\n", "Commands:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := startServer(t, tt.stdin)

			// Wait for the end of input, then check that requests still work.
			deadline := time.Now().Add(15 * time.Second)
			for !strings.Contains(s.output.String(), "running without the interactive CLI") {
				select {
				case err := <-s.exited:
					t.Fatalf("server exited (error: %v), output:\n%s", err, s.output)
				case <-time.After(20 * time.Millisecond):
				}
				if time.Now().After(deadline) {
					t.Fatalf("server did not report running without a CLI, output:\n%s", s.output)
				}
			}
			for {
				resp, err := client.Get(s.url + "/help")
				if err == nil {
					resp.Body.Close()
					if resp.StatusCode != http.StatusOK {
						t.Fatalf("/help status = %d, want 200", resp.StatusCode)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("server is not responding: %v, output:\n%s", err, s.output)
				}
				time.Sleep(20 * time.Millisecond)
			}
			if !strings.Contains(s.output.String(), tt.wantOutput) {
				t.Errorf("output does not contain %q:\n%s", tt.wantOutput, s.output)
			}
		})
	}
}

func TestPipedExitStopsServer(t *testing.T) {
	s := startServer(t, "exit\n")
	select {
	case err := <-s.exited:
		if err != nil {
			t.Fatalf("server exited with %v, output:\n%s", err, s.output)
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("server did not stop, output:\n%s", s.output)
	}
}
