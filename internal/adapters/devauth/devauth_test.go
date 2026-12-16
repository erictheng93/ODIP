package devauth

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"pltr/internal/ports"
)

func write(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tokens.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func request(header string) *http.Request {
	r, _ := http.NewRequest("GET", "/", nil)
	if header != "" {
		r.Header.Set("Authorization", header)
	}
	return r
}

const tenant = "fe01ce2a-7fba-c8fa-faed-7c982a04e229"

func TestAuthenticate(t *testing.T) {
	auth, err := Load(write(t, `{"tokens":[{"token":"token-one","tenant":"`+tenant+`","user":"M1"},{"token":"token-two","tenant":"`+tenant+`","user":"M2"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	id, err := auth.Authenticate(request("Bearer token-two"))
	if err != nil || id.User != "M2" || id.Tenant.String() != tenant {
		t.Fatal(id, err)
	}
	for _, h := range []string{"", "Bearer", "Bearer ", "Bearer nope", "Basic token-one", "token-one", "Bearer token-one-extra", "Bearer token-on"} {
		if _, err := auth.Authenticate(request(h)); err != ports.ErrUnauthenticated {
			t.Errorf("%q accepted (%v)", h, err)
		}
	}
}

func TestLoadRejectsBadFiles(t *testing.T) {
	for name, content := range map[string]string{
		"empty list":  `{"tokens":[]}`,
		"not json":    `nope`,
		"bad tenant":  `{"tokens":[{"token":"token-one","tenant":"x","user":"M1"}]}`,
		"nil tenant":  `{"tokens":[{"token":"token-one","tenant":"00000000-0000-0000-0000-000000000000","user":"M1"}]}`,
		"no user":     `{"tokens":[{"token":"token-one","tenant":"` + tenant + `","user":""}]}`,
		"short token": `{"tokens":[{"token":"x","tenant":"` + tenant + `","user":"M1"}]}`,
		"duplicate":   `{"tokens":[{"token":"token-one","tenant":"` + tenant + `","user":"M1"},{"token":"token-one","tenant":"` + tenant + `","user":"M2"}]}`,
	} {
		if _, err := Load(write(t, content)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Error("missing file accepted")
	}
}

func TestFixtureTokensLoad(t *testing.T) {
	auth, err := Load(filepath.Join("..", "..", "..", "tests", "fixtures", "dev-tokens.json"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := auth.Authenticate(request("Bearer dev-token-other-M1"))
	if err != nil || id.User != "other-M1" || id.Tenant.String() != "795f3202-b17c-b6bc-3d4b-771d8c6c9eaf" {
		t.Fatal(id, err)
	}
}
