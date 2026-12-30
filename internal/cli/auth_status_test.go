package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestAuthStatusShowsAPIKey(t *testing.T) {
	t.Setenv("SLIPLANE_TOKEN", "ci-token")
	t.Setenv("SLIPLANE_PROFILE", "")
	keyring.MockInit()
	for _, test := range []struct{ name, apiKey, want string }{
		{"expiring", `,"apiKey":{"id":"api_1","name":"github-actions","expiresAt":"2027-03-31T12:00:00Z"}`, "2027-03-31"},
		{"permanent", `,"apiKey":{"id":"api_1","name":"github-actions"}`, "never"},
		{"older API", "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintf(w, `{"authType":"apikey","organizationId":"org_1","tokenType":"rw","user":{}%s}`, test.apiKey)
			}))
			defer server.Close()
			path := filepath.Join(t.TempDir(), "config.json")
			text, _, err := runProfileCommand(t, server.URL, path, "auth", "status")
			if err != nil {
				t.Fatal(err)
			}
			if test.want == "" {
				if strings.Contains(text, "API key") || strings.Contains(text, "Expires") {
					t.Fatalf("unexpected key details: %s", text)
				}
				return
			}
			if !strings.Contains(text, "github-actions") || !strings.Contains(text, test.want) {
				t.Fatalf("status = %s, want key name and %s", text, test.want)
			}
			output, _, err := runProfileCommand(t, server.URL, path, "auth", "status", "-o", "json")
			if err != nil || !strings.Contains(output, `"apiKey":{"id":"api_1","name":"github-actions"`) {
				t.Fatalf("JSON status = %s, %v", output, err)
			}
		})
	}
}
