package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sliplane/cli/internal/api"
)

const quotasResponse = `[
	{"resource":"server","instanceType":"dedicated-large","region":"ger","used":0,"quota":0},
	{"resource":"server","instanceType":"base","region":"ger","used":2,"quota":10},
	{"resource":"disk","region":"ger","used":960,"quota":1000},
	{"resource":"postgres","instanceType":"medium","region":"fin","used":3,"quota":3}
]`

type quotaAPI struct {
	t        *testing.T
	failWith string
	requests []api.CreateQuotaRequestInput
}

func (q *quotaAPI) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/quotas":
		fmt.Fprint(w, quotasResponse)
	case r.Method == http.MethodGet && r.URL.Path == "/pricing":
		fmt.Fprint(w, `{"servers":{"compute":[{"instanceType":"base","region":"ger","includedDiskSizeGb":50}]}}`)
	case r.Method == http.MethodGet && r.URL.Path == "/servers":
		fmt.Fprint(w, `[{"id":"srv_1","name":"web","location":"fsn","instanceType":"base","diskSizeGb":50}]`)
	case r.Method == http.MethodGet && r.URL.Path == "/postgres":
		fmt.Fprint(w, `[{"id":"pg_1","name":"main","region":"fin","instanceType":"medium","diskSizeGb":10}]`)
	case r.Method == http.MethodGet && r.URL.Path == "/postgres/pg_1":
		fmt.Fprint(w, `{"id":"pg_1","name":"main","region":"fin","instanceType":"medium","diskSizeGb":10}`)
	case r.Method == http.MethodGet && r.URL.Path == "/postgres/pg_1/restore":
		fmt.Fprint(w, `{"min":"2026-12-01T00:00:00Z","max":"2026-12-14T00:00:00Z"}`)
	case r.Method == http.MethodPost && r.URL.Path == "/quotas/requests":
		var input api.CreateQuotaRequestInput
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			q.t.Error(err)
		}
		q.requests = append(q.requests, input)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"id":"quota_req_1","resource":%q,"instanceType":%q,"region":%q,"quantity":%d,"reason":%q,"status":"pending","createdAt":"2026-12-14T18:00:00Z"}`, input.Resource, input.InstanceType, input.Region, input.Quantity, input.Reason)
	case r.Method != http.MethodGet && q.failWith != "":
		status := http.StatusForbidden
		if q.failWith == "quota_request_already_exists" {
			status = http.StatusConflict
		}
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"code":%q,"message":"quota"}`, q.failWith)
	default:
		q.t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}
}

func newQuotaAPI(t *testing.T, failWith string) (*quotaAPI, string) {
	t.Helper()
	fake := &quotaAPI{t: t, failWith: failWith}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	return fake, server.URL
}

func TestQuotaErrorsSuggestRequestCommand(t *testing.T) {
	for _, tc := range []struct {
		name, code, want string
		args             []string
	}{
		{"server type", "quota_request_required", "server not created: quota reached; request more with:\n  sliplane quota request create server dedicated-large --region ger --quantity 1 --reason \"<why you need it>\"",
			[]string{"server", "create", "api", "--instance-type", "dedicated-large"}},
		{"disk of new server", "quota_exceeded", "sliplane quota request create disk --region ger --quantity 1050 --reason",
			[]string{"server", "create", "api", "--location", "fsn"}},
		{"disk resize", "quota_exceeded", "disk not resized: quota reached; request more with:\n  sliplane quota request create disk --region ger --quantity 1450",
			[]string{"server", "resize-disk", "web", "500"}},
		{"postgres update", "quota_exceeded", "database not updated: quota reached; request more with:\n  sliplane quota request create postgres medium --region fin --quantity 4",
			[]string{"postgres", "update", "main", "--instance-type", "medium"}},
		{"postgres restore", "quota_exceeded", "database not restored: quota reached; request more with:\n  sliplane quota request create postgres medium --region fin --quantity 4",
			[]string{"postgres", "restore", "main"}},
		{"pending", "quota_request_already_exists", "server not created: a quota increase for this is under review; you'll get an email once it's decided",
			[]string{"server", "create", "api", "--instance-type", "dedicated-large"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake, url := newQuotaAPI(t, tc.code)
			stdout, _, err := runCommand(t, url, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) || stdout != "" {
				t.Fatalf("got %q, %v; want %q", stdout, err, tc.want)
			}
			if len(fake.requests) != 0 {
				t.Fatalf("requested quota without a prompt: %+v", fake.requests)
			}
		})
	}
}

func TestQuotaRequestCreate(t *testing.T) {
	fake, url := newQuotaAPI(t, "")
	stdout, _, err := runCommand(t, url, "quota", "request", "create", "postgres", "medium", "--region", "fin", "--quantity", "5", "--reason", "One database per customer", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	want := api.CreateQuotaRequestInput{Resource: "postgres", InstanceType: "medium", Region: "fin", Quantity: 5, Reason: "One database per customer"}
	if len(fake.requests) != 1 || fake.requests[0] != want {
		t.Fatalf("requests = %+v", fake.requests)
	}
	var request api.QuotaRequest
	if err := json.Unmarshal([]byte(stdout), &request); err != nil || request.Status != "pending" {
		t.Fatalf("output %q: %v", stdout, err)
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"server", "--quantity", "2", "--reason", "x"}, "server quota requests need an instance type"},
		{[]string{"disk", "base", "--quantity", "2", "--reason", "x"}, "disk quota requests do not take an instance type"},
		{[]string{"gpu", "--quantity", "2", "--reason", "x"}, "resource must be server, postgres, or disk"},
		{[]string{"disk", "--region", "fsn", "--quantity", "2", "--reason", "x"}, "--region must be one of ger, fin, us-east, us-west, sin, conf"},
		{[]string{"disk", "--quantity", "1010", "--reason", "x"}, "--quantity must be a multiple of 50 GB for disk"},
		{[]string{"server", "base", "--quantity", "0", "--reason", "x"}, "--quantity must be at least 1"},
		{[]string{"disk", "--quantity", "2000"}, "--reason is required outside a terminal"},
		{[]string{"disk", "--quantity", "2000", "--reason", " "}, "reason must not be empty"},
	} {
		_, _, err := runCommand(t, url, append([]string{"quota", "request", "create"}, tc.args...)...)
		if err == nil || err.Error() != tc.want {
			t.Errorf("%v: got %v, want %q", tc.args, err, tc.want)
		}
	}
	if len(fake.requests) != 1 {
		t.Fatalf("invalid input reached the API: %+v", fake.requests)
	}

	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{"server", "dedicated-large"}, 1},
		{[]string{"postgres", "medium", "--region", "fin"}, 4},
		{[]string{"server", "base"}, 11},
		{[]string{"disk"}, 1050},
		{[]string{"disk", "--region", "sin"}, 50},
	} {
		fake.requests = nil
		if _, _, err := runCommand(t, url, append(append([]string{"quota", "request", "create"}, tc.args...), "--reason", "x")...); err != nil {
			t.Fatal(err)
		}
		if len(fake.requests) != 1 || fake.requests[0].Quantity != tc.want {
			t.Errorf("%v: requests = %+v, want quantity %d", tc.args, fake.requests, tc.want)
		}
	}
}

func TestQuotaList(t *testing.T) {
	_, url := newQuotaAPI(t, "")
	stdout, _, err := runCommand(t, url, "quota", "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"RESOURCE  TYPE             REGION  USED    QUOTA", "server    dedicated-large  ger     0       0", "disk      -                ger     960 GB  1000 GB"} {
		if !strings.Contains(stdout, line) {
			t.Errorf("missing %q in:\n%s", line, stdout)
		}
	}
}
