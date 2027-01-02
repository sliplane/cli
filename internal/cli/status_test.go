package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sliplane/cli/internal/status"
)

const incidentReport = `{
	"generatedAt": %q,
	"status": {"indicator": "partial_outage", "description": "Partial outage"},
	"components": [
		{"id": "remote-build-server", "name": "Builds", "status": "partial_outage", "uptime": "99.98%%", "issueDays": [{"date": "2026-12-07"}]},
		{"id": "gateway", "name": "Gateway", "status": "operational", "uptime": null}
	],
	"activeIncidents": [{
		"id": 32, "title": "Some builds\u001b[31m failing", "url": "https://status.sliplane.io/#incident-32",
		"impact": "partial_outage", "status": "identified", "affected": [{"id": "remote-build-server", "name": "Builds"}],
		"startedAt": "2026-12-07T20:14:00.000Z", "resolvedAt": null,
		"updates": [{"date": "2026-12-07T20:18:00.000Z", "status": "identified", "message": "Some builds are failing.\n\nWe are working on a fix."}, {"message": "Older update"}]
	}],
	"scheduledMaintenances": [{
		"id": 12, "title": "Gateway network maintenance", "url": "https://status.sliplane.io/#maintenance-12", "status": "scheduled",
		"affected": [{"id": "gateway", "name": "Gateway"}], "from": "2026-12-10T23:00:00.000Z", "to": "2026-12-10T23:28:00.000Z", "message": null, "updates": []
	}],
	"recentIncidents": [{"title": "Old incident"}]
}`

func runStatus(t *testing.T, output string, code int, body string) (string, string, error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("status request carries a credential")
		}
		w.WriteHeader(code)
		fmt.Fprint(w, body)
	}))
	defer server.Close()
	t.Setenv("SLIPLANE_TOKEN", "secret")
	command := (&options{output: output, token: "secret"}).statusCommand(server.URL)
	var stdout, stderr bytes.Buffer
	command.SetOut(&stdout)
	command.SetErr(&stderr)
	command.SetArgs([]string{})
	command.SilenceErrors, command.SilenceUsage = true, true
	err := command.Execute()
	return stdout.String(), stderr.String(), err
}

func TestStatusShowsOngoingEvents(t *testing.T) {
	stdout, stderr, err := runStatus(t, "text", http.StatusOK, fmt.Sprintf(incidentReport, time.Now().Format(time.RFC3339)))
	if err != nil || stderr != "" {
		t.Fatalf("stderr %q, error %v", stderr, err)
	}
	want := "Partial outage\n\n" +
		"Incident: Some builds [31m failing\n" +
		"  Partial outage, identified, since " + formatTimestamp("2026-12-07T20:14:00Z") + "\n" +
		"  Affects Builds\n" +
		"  Some builds are failing. We are working on a fix.\n" +
		"  https://status.sliplane.io/#incident-32\n\n" +
		"Scheduled maintenance: Gateway network maintenance\n" +
		"  From " + formatTimestamp("2026-12-10T23:00:00Z") + " to " + formatTimestamp("2026-12-10T23:28:00Z") + "\n" +
		"  Affects Gateway\n" +
		"  https://status.sliplane.io/#maintenance-12\n\n" +
		"COMPONENT  STATUS          UPTIME (90D)\n" +
		"Builds     Partial outage  99.98%\n" +
		"Gateway    Operational     -\n"
	if stdout != want {
		t.Fatalf("output:\n%s\nwant:\n%s", stdout, want)
	}
}

func TestStatusWarnsWhenStale(t *testing.T) {
	stdout, stderr, err := runStatus(t, "text", http.StatusOK, fmt.Sprintf(incidentReport, time.Now().Add(-11*time.Hour).Format(time.RFC3339)))
	if err != nil || !strings.Contains(stderr, "may be out of date") || strings.Contains(stdout, "Warning") {
		t.Fatalf("stdout %q, stderr %q, error %v", stdout, stderr, err)
	}
}

func TestStatusJSON(t *testing.T) {
	stdout, stderr, err := runStatus(t, "json", http.StatusOK, fmt.Sprintf(incidentReport, "2026-12-07T20:20:00.000Z"))
	if err != nil || stderr != "" {
		t.Fatalf("stderr %q, error %v", stderr, err)
	}
	var report status.Report
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.ActiveIncidents) != 1 || report.ActiveIncidents[0].Affected[0].ID != "remote-build-server" || report.GeneratedAt.IsZero() {
		t.Fatalf("unexpected report: %+v", report)
	}
	if !strings.Contains(stdout, `"activeMaintenances":[]`) || strings.Contains(stdout, "issueDays") || strings.Contains(stdout, "Old incident") {
		t.Fatalf("unexpected JSON: %s", stdout)
	}
}

func TestStatusErrors(t *testing.T) {
	for _, test := range []struct {
		name, body, want string
		code             int
	}{
		{"unavailable", "", "HTTP 503", http.StatusServiceUnavailable},
		{"not JSON", "<html>", "decode status", http.StatusOK},
		{"unrecognized", "{}", "status response is incomplete", http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			stdout, _, err := runStatus(t, "text", test.code, test.body)
			if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), status.PageURL) || stdout != "" {
				t.Fatalf("output %q, error %v; want %q", stdout, err, test.want)
			}
		})
	}
}
