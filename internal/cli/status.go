package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/sliplane/cli/internal/status"
	"github.com/spf13/cobra"
)

// staleStatusAge is well above the status page's refresh interval of about 15 minutes.
const staleStatusAge = time.Hour

func (o *options) statusCommand(endpoint string) *cobra.Command {
	return &cobra.Command{
		Use: "status", Short: "Show Sliplane platform status and incidents", Args: validateArguments,
		Long:              "Show the current status of the Sliplane platform, including active incidents and maintenance, from " + status.PageURL + ".\nWorks without logging in. For your own services, use 'sliplane service list'.",
		PersistentPreRunE: o.checkOutput,
		RunE: func(command *cobra.Command, _ []string) error {
			report, err := status.Fetch(command.Context(), endpoint)
			if err != nil {
				return fmt.Errorf("%w; see %s", err, status.PageURL)
			}
			if o.output == "json" {
				return writeJSON(command.OutOrStdout(), report)
			}
			if _, err := fmt.Fprintln(command.OutOrStdout(), statusSummary(report)); err != nil {
				return err
			}
			rows := [][]string{{"COMPONENT", "STATUS", "UPTIME (90D)"}}
			for _, component := range report.Components {
				rows = append(rows, []string{component.Name, statusLabel(component.Status), valueOrDash(component.Uptime)})
			}
			if err := o.print(command, report, rows); err != nil {
				return err
			}
			if age := time.Since(report.GeneratedAt); age > staleStatusAge {
				fmt.Fprintf(command.ErrOrStderr(), "\nWarning: this status is from %s and may be out of date\n", formatLocalTime(report.GeneratedAt))
			}
			return nil
		},
	}
}

// statusSummary describes the overall status and everything ongoing or planned, above the component table.
func statusSummary(report status.Report) string {
	var summary strings.Builder
	overall := singleLine(report.Status.Description)
	if overall == "" {
		overall = statusLabel(report.Status.Indicator)
	}
	summary.WriteString(overall + "\n")
	for _, incident := range report.ActiveIncidents {
		message := ""
		if len(incident.Updates) > 0 {
			message = incident.Updates[0].Message
		}
		writeStatusEvent(&summary, "Incident: "+incident.Title, []string{
			statusLabel(incident.Impact) + ", " + strings.ToLower(statusLabel(incident.Status)) + ", since " + formatTimestamp(incident.StartedAt),
			affectedComponents(incident.Affected), message, incident.URL,
		})
	}
	writeMaintenances(&summary, "Maintenance in progress: ", report.ActiveMaintenances)
	writeMaintenances(&summary, "Scheduled maintenance: ", report.ScheduledMaintenances)
	return summary.String()
}

func writeMaintenances(summary *strings.Builder, label string, maintenances []status.Maintenance) {
	for _, maintenance := range maintenances {
		window := "From " + formatTimestamp(maintenance.From)
		if maintenance.To != "" {
			window += " to " + formatTimestamp(maintenance.To)
		}
		writeStatusEvent(summary, label+maintenance.Title, []string{window, affectedComponents(maintenance.Affected), maintenance.Message, maintenance.URL})
	}
}

func writeStatusEvent(summary *strings.Builder, title string, details []string) {
	summary.WriteString("\n" + singleLine(title) + "\n")
	for _, detail := range details {
		if detail = singleLine(detail); detail != "" {
			summary.WriteString("  " + detail + "\n")
		}
	}
}

func affectedComponents(components []status.ComponentReference) string {
	if len(components) == 0 {
		return ""
	}
	names := make([]string, len(components))
	for index, component := range components {
		names[index] = component.Name
	}
	return "Affects " + strings.Join(names, ", ")
}

// statusLabel turns an identifier such as "partial_outage" into "Partial outage".
func statusLabel(value string) string {
	if value == "" {
		return "Unknown"
	}
	return strings.ToUpper(value[:1]) + strings.ReplaceAll(value[1:], "_", " ")
}

// singleLine makes remote text safe for the terminal and joins its paragraphs.
func singleLine(value string) string {
	return strings.Join(strings.Fields(terminalText(value)), " ")
}
