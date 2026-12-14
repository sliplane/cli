//go:build !windows

package cli

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sliplane/cli/internal/api"
)

func TestQuotaErrorPrompt(t *testing.T) {
	for _, tc := range []struct {
		name, answer, wantErr string
		wantRequest           *api.CreateQuotaRequestInput
	}{
		{"approve", "y\n\nProduction API\n", "server not created: run this command again once the quota increase is approved",
			&api.CreateQuotaRequestInput{Resource: "server", InstanceType: "dedicated-large", Region: "ger", Quantity: 1, Reason: "Production API"}},
		{"decline", "\n", "server not created: quota reached", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake, url := newQuotaAPI(t, "quota_request_required")
			inputMaster, input := testTerminal(t)
			outputMaster, output := testTerminal(t)
			errorMaster, diagnostics := testTerminal(t)
			command := newCommand(url, url+"/presets")
			command.SetIn(input)
			command.SetOut(output)
			command.SetErr(diagnostics)
			command.SetArgs([]string{"--config", filepath.Join(t.TempDir(), "config.json"), "--token", "test-token", "server", "create", "api", "--instance-type", "dedicated-large"})
			if _, err := io.WriteString(inputMaster, tc.answer); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			err := command.ExecuteContext(ctx)
			stdout := readTerminal(t, outputMaster, output)
			stderr := readTerminal(t, errorMaster, diagnostics)
			if err == nil || err.Error() != tc.wantErr || stdout != "" {
				t.Fatalf("got %q, %v; want %q", stdout, err, tc.wantErr)
			}
			for _, prompt := range []string{"You need a quota increase for dedicated-large servers in Germany.", "Request a quota of 1 dedicated-large server? [y/N]"} {
				if !strings.Contains(stderr, prompt) {
					t.Errorf("missing %q in %q", prompt, stderr)
				}
			}
			if tc.wantRequest == nil {
				if len(fake.requests) != 0 {
					t.Fatalf("declined prompt requested quota: %+v", fake.requests)
				}
				return
			}
			if len(fake.requests) != 1 || fake.requests[0] != *tc.wantRequest {
				t.Fatalf("requests = %+v", fake.requests)
			}
			if !strings.Contains(stderr, "Why do you need it? ") || !strings.Contains(stderr, "Quota increase requested. You'll get an email once it's reviewed.") {
				t.Fatalf("stderr = %q", stderr)
			}
		})
	}
}
