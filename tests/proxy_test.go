package tests

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"kelp/internal/driver"
)

// client prints what is at each address it is given.
const client = `import Lib.Http (Patience)
import Lib.Url
import Std.Process
import Std.Time

main[Go, Async]() {
  Http.run(Http.usual, () ->
    Foldable.forEach(Functor.map(Process.arguments(), Url.parse), (known) ->
      Foldable.forEach(known, (url) ->
        match Http.fetch(Http.get(url), Within(Time.seconds(20))) {
          Fail.raise(why) -> abort Process.print(Http.noAnswerMessage(why)),
          else response -> Process.print(getOr(Http.toText(response.content), "not text"))
        }
      )
    )
  )
}
`

// TestProxy: a client of Lib.Http goes over the proxy that the environment
// names, and past it for the hosts of NO_PROXY.
func TestProxy(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the go command is not on PATH")
	}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("asked for " + r.URL.String()))
	}))
	defer proxy.Close()

	proj := t.TempDir()
	copyTree(t, filepath.Join("..", "examples", "uptime"), proj, func(rel string) bool {
		return !strings.HasSuffix(rel, ".kelp") && rel != "flake.nix"
	})
	write(t, filepath.Join(proj, "Main.kelp"), client)
	bin := filepath.Join(proj, "client")
	var out, errs strings.Builder
	if code := driver.Main([]string{"-C", proj, "build", "-o", bin, "Main.kelp"}, &out, &errs); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errs.String())
	}
	cmd := exec.Command(bin, "http://site.invalid/a?b=c", "http://near.invalid/")
	cmd.Env = append(os.Environ(), "HTTP_PROXY="+proxy.URL, "http_proxy="+proxy.URL,
		"NO_PROXY=near.invalid", "no_proxy=near.invalid")
	got, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 2 || lines[0] != "asked for http://site.invalid/a?b=c" ||
		!strings.HasPrefix(lines[1], "the server cannot be reached: ") {
		t.Errorf("got %q", lines)
	}
}
