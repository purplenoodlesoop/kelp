//go:build linux

package tests

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"kelp/internal/driver"
)

// TestRedirectOutOfTls: a client of Lib.Http does not follow a redirect from
// https to http. The program trusts the server's certificate through
// SSL_CERT_FILE, which Go reads on Linux.
func TestRedirectOutOfTls(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("from anybody"))
	}))
	defer plain.Close()
	var secure *httptest.Server
	secure = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/out":
			http.Redirect(w, r, plain.URL, http.StatusFound)
		case "/in":
			http.Redirect(w, r, secure.URL+"/end", http.StatusFound)
		default:
			w.Write([]byte("the end"))
		}
	}))
	defer secure.Close()

	proj := t.TempDir()
	copyTree(t, filepath.Join("..", "examples", "uptime"), proj, func(rel string) bool {
		return !strings.HasSuffix(rel, ".kelp") && rel != "flake.nix"
	})
	write(t, filepath.Join(proj, "Main.kelp"), `import Lib.Http (Http, Request)
import Std.Process
import Std.String

main[Go, Async]() {
  Foldable.forEach(Process.arguments(), (url) -> {
    request = Request(method = Http.Get, url, headers = Empty.empty(), body = Empty.empty())
    match try(() -> Http.run(Http.clientDefaults, () -> Http.fetch(request))) {
      Ok(response) -> Process.print(getOr(String.fromBytes(response.body), "not text")),
      Err(error) -> Process.print(Http.errorMessage(error))
    }
  })
}
`)
	bin := filepath.Join(proj, "client")
	var out, errs strings.Builder
	if code := driver.Main([]string{"-C", proj, "build", "-o", bin, "Main.kelp"}, &out, &errs); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errs.String())
	}
	cert := filepath.Join(proj, "cert.pem")
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: secure.Certificate().Raw})
	if err := os.WriteFile(cert, data, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, secure.URL+"/in", secure.URL+"/out")
	cmd.Env = append(os.Environ(), "SSL_CERT_FILE="+cert)
	got, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 2 || lines[0] != "the end" || !strings.Contains(lines[1], "a redirect from https to http") {
		t.Errorf("got %q", lines)
	}
}
