// Package status reads the public Sliplane status page.
package status

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/sliplane/cli/internal/buildinfo"
)

const (
	PageURL = "https://status.sliplane.io"
	URL     = PageURL + "/status.json"
)

// Report is the current platform status. It omits the page's 90-day history.
type Report struct {
	GeneratedAt           time.Time     `json:"generatedAt"`
	Status                Overall       `json:"status"`
	Components            []Component   `json:"components"`
	ActiveIncidents       []Incident    `json:"activeIncidents"`
	ActiveMaintenances    []Maintenance `json:"activeMaintenances"`
	ScheduledMaintenances []Maintenance `json:"scheduledMaintenances"`
}

type Overall struct {
	Indicator   string `json:"indicator"`
	Description string `json:"description"`
}

type Component struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Uptime string `json:"uptime"`
}

type ComponentReference struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Incident struct {
	ID        int                  `json:"id"`
	Title     string               `json:"title"`
	URL       string               `json:"url"`
	Impact    string               `json:"impact"`
	Status    string               `json:"status"`
	Affected  []ComponentReference `json:"affected"`
	StartedAt string               `json:"startedAt"`
	Updates   []Update             `json:"updates"` // newest first
}

type Maintenance struct {
	ID       int                  `json:"id"`
	Title    string               `json:"title"`
	URL      string               `json:"url"`
	Status   string               `json:"status"`
	Affected []ComponentReference `json:"affected"`
	From     string               `json:"from"`
	To       string               `json:"to"`
	Message  string               `json:"message"`
}

type Update struct {
	Date    string `json:"date"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// Fetch reads the public status page without ever attaching an API credential.
func Fetch(ctx context.Context, endpoint string) (Report, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Report{}, fmt.Errorf("create status request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "sliplane-cli/"+buildinfo.Version)
	client := &http.Client{Timeout: 10 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return Report{}, fmt.Errorf("fetch status: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Report{}, fmt.Errorf("fetch status: HTTP %d", response.StatusCode)
	}
	// Bound a public response before parsing it; the current report is below 100 KiB.
	const maxReportBytes = 4 * 1024 * 1024
	data, err := io.ReadAll(io.LimitReader(response.Body, maxReportBytes+1))
	if err != nil {
		return Report{}, fmt.Errorf("read status: %w", err)
	}
	if len(data) > maxReportBytes {
		return Report{}, fmt.Errorf("status exceeds %d bytes", maxReportBytes)
	}
	// Empty lists stay [] in JSON output even if the page omits them.
	report := Report{Components: []Component{}, ActiveIncidents: []Incident{}, ActiveMaintenances: []Maintenance{}, ScheduledMaintenances: []Maintenance{}}
	if err := json.Unmarshal(data, &report); err != nil {
		return Report{}, fmt.Errorf("decode status: %w", err)
	}
	// An unrecognized response must not read as "no incidents".
	if report.Status.Indicator == "" || len(report.Components) == 0 {
		return Report{}, errors.New("status response is incomplete")
	}
	return report, nil
}
