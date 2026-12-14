package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/sliplane/cli/internal/api"
	"github.com/spf13/cobra"
)

const (
	maxQuotaReasonLength = 1000
	diskQuotaStepGB      = 50
)

var quotaRegions = []string{"ger", "fin", "us-east", "us-west", "sin", "conf"}

var regionNames = map[string]string{
	"ger": "Germany", "fin": "Finland", "us-east": "US East (Ashburn, USA)", "us-west": "US West (Hillsboro, USA)",
	"sin": "Singapore", "conf": "Germany (Confidential)",
}

func regionName(region string) string {
	if name, ok := regionNames[region]; ok {
		return name
	}
	return region
}

// legacyLocations maps the deprecated location IDs that servers may still report to their region.
var legacyLocations = map[string]string{"fsn": "ger", "nbg": "ger", "hel": "fin", "ash": "us-east", "hil": "us-west"}

func regionOf(location string) string {
	if region, ok := legacyLocations[location]; ok {
		return region
	}
	return location
}

func (o *options) quotaCommand() *cobra.Command {
	command := &cobra.Command{Use: "quota", Aliases: []string{"quotas"}, Short: "View quotas and request increases"}
	request := &cobra.Command{Use: "request", Aliases: []string{"requests"}, Short: "List and create quota requests"}
	request.AddCommand(o.quotaRequestListCommand(), o.quotaRequestCreateCommand())
	command.AddCommand(o.quotaListCommand(), request)
	return command
}

func (o *options) quotaListCommand() *cobra.Command {
	return &cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List quotas and current usage", Args: validateArguments,
		RunE: func(command *cobra.Command, _ []string) error {
			client, _, err := o.client(command)
			if err != nil {
				return err
			}
			quotas, err := client.Quotas(command.Context())
			if err != nil {
				return err
			}
			rows := [][]string{{"RESOURCE", "TYPE", "REGION", "USED", "QUOTA"}}
			for _, quota := range quotas {
				rows = append(rows, []string{quota.Resource, valueOrDash(quota.InstanceType), quota.Region, quotaAmount(quota.Resource, quota.Used), quotaAmount(quota.Resource, quota.Quota)})
			}
			return o.print(command, quotas, rows)
		},
	}
}

func (o *options) quotaRequestListCommand() *cobra.Command {
	return &cobra.Command{Use: "list", Aliases: []string{"ls"}, Short: "List quota requests, newest first", Args: validateArguments,
		RunE: func(command *cobra.Command, _ []string) error {
			client, _, err := o.client(command)
			if err != nil {
				return err
			}
			requests, err := client.QuotaRequests(command.Context())
			if err != nil {
				return err
			}
			rows := [][]string{{"CREATED", "RESOURCE", "TYPE", "REGION", "QUOTA", "STATUS"}}
			for _, request := range requests {
				rows = append(rows, []string{formatTimestamp(request.CreatedAt), request.Resource, valueOrDash(request.InstanceType), request.Region, quotaAmount(request.Resource, request.Quantity), request.Status})
			}
			return o.print(command, requests, rows)
		},
	}
}

func (o *options) quotaRequestCreateCommand() *cobra.Command {
	input := api.CreateQuotaRequestInput{}
	command := &cobra.Command{
		Use: "create <resource> [instance-type]", Short: "Request a quota increase (requires a read-write token)", Args: validateArguments,
		Long: "Request a higher quota for servers or PostgreSQL databases of one instance type, or for server disk storage, in one region.\n" +
			"--quantity is the new quota: the total number of servers or databases, or the total disk storage in GB.\n" +
			"It defaults to one more than the current quota, or the next 50 GB step for disk. Disk quotas are multiples of 50 GB.\n" +
			"Sliplane reviews the request and emails you the result. In a terminal, a missing --reason is prompted.",
		Example: "  sliplane quota request create server dedicated-large --reason \"Production workers\"\n" +
			"  sliplane quota request create postgres medium --region fin --quantity 8 --reason \"One database per customer\"\n" +
			"  sliplane quota request create disk --quantity 2000 --reason \"Larger volumes\"\n" +
			"  sliplane quota request create disk --region fin --reason \"Larger volumes\"",
		RunE: func(command *cobra.Command, args []string) error {
			input.Resource = args[0]
			switch input.Resource {
			case "server", "postgres":
				if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
					return fmt.Errorf("%s quota requests need an instance type", input.Resource)
				}
				input.InstanceType = args[1]
			case "disk":
				if len(args) != 1 {
					return errors.New("disk quota requests do not take an instance type")
				}
			default:
				return errors.New("resource must be server, postgres, or disk")
			}
			if !slices.Contains(quotaRegions, input.Region) {
				return fmt.Errorf("--region must be one of %s", strings.Join(quotaRegions, ", "))
			}
			if command.Flags().Changed("quantity") && input.Quantity < 1 {
				return errors.New("--quantity must be at least 1")
			}
			if input.Resource == "disk" && command.Flags().Changed("quantity") && input.Quantity%diskQuotaStepGB != 0 {
				return fmt.Errorf("--quantity must be a multiple of %d GB for disk", diskQuotaStepGB)
			}
			if !command.Flags().Changed("reason") {
				if !o.canPrompt(command) {
					return errors.New("--reason is required outside a terminal")
				}
				reason, err := askReason(command, bufio.NewReader(command.InOrStdin()))
				if err != nil {
					return err
				}
				input.Reason = reason
			}
			if err := validateQuotaReason(input.Reason); err != nil {
				return err
			}
			client, _, err := o.client(command)
			if err != nil {
				return err
			}
			if !command.Flags().Changed("quantity") {
				if input.Quantity, err = nextQuota(command.Context(), client, input); err != nil {
					return err
				}
			}
			request, err := client.CreateQuotaRequest(command.Context(), input)
			if err != nil {
				return quotaRequestError(err)
			}
			return o.print(command, request, [][]string{{"Request", request.ID}, {"Quota", quotaDescription(request.Resource, request.InstanceType, request.Quantity) + " in " + regionName(request.Region)}, {"Status", request.Status}})
		},
	}
	command.Flags().StringVar(&input.Region, "region", "ger", "Region: "+strings.Join(quotaRegions, ", "))
	command.Flags().IntVar(&input.Quantity, "quantity", 0, "New quota: total servers or databases, or total disk storage in GB (default: next step above the current quota)")
	command.Flags().StringVar(&input.Reason, "reason", "", "Why you need it")
	return command
}

func nextQuota(ctx context.Context, client *api.Client, input api.CreateQuotaRequestInput) (int, error) {
	quotas, err := client.Quotas(ctx)
	if err != nil {
		return 0, err
	}
	for _, quota := range quotas {
		if quota.Resource == input.Resource && quota.InstanceType == input.InstanceType && quota.Region == input.Region {
			return quotaAbove(quota.Resource, max(quota.Quota, quota.Used)), nil
		}
	}
	return quotaAbove(input.Resource, 0), nil
}

// quotaAbove is the smallest valid quota greater than amount.
func quotaAbove(resource string, amount int) int {
	if resource == "disk" {
		return (amount/diskQuotaStepGB + 1) * diskQuotaStepGB
	}
	return amount + 1
}

// quotaTarget.additional is what the blocked command would add: instances, or disk storage in GB.
type quotaTarget struct {
	resource, instanceType, region string
	additional                     int
}

// handleQuotaError offers the first exhausted candidate quota as a request in a terminal, or prints the command elsewhere.
func (o *options) handleQuotaError(command *cobra.Command, client *api.Client, err error, blocked string, candidates func() []quotaTarget) error {
	var apiError *api.Error
	if !errors.As(err, &apiError) {
		return err
	}
	switch apiError.Code {
	case "quota_request_already_exists":
		return fmt.Errorf("%s: a quota increase for this is under review; you'll get an email once it's decided", blocked)
	case "quota_exceeded", "quota_request_required":
	default:
		return err
	}

	ctx := command.Context()
	target, quota, found := quotaTarget{}, api.Quota{}, false
	if quotas, listErr := client.Quotas(ctx); listErr == nil {
		target, quota, found = exhaustedQuota(quotas, candidates())
	}
	if !found {
		return fmt.Errorf("%s: quota reached; run sliplane quota list and sliplane quota request create --help", blocked)
	}
	request := api.CreateQuotaRequestInput{Resource: target.resource, InstanceType: target.instanceType, Region: target.region, Quantity: quotaAbove(target.resource, quota.Used+target.additional-1)}
	if !o.canPrompt(command) {
		return fmt.Errorf("%s: quota reached; request more with:\n  %s --reason \"<why you need it>\"", blocked, quotaRequestCommand(request))
	}

	output := command.ErrOrStderr()
	if quota.Quota == 0 {
		fmt.Fprintf(output, "You need a quota increase for %s in %s.\n", quotaNoun(target.resource, target.instanceType), regionName(target.region))
	} else {
		fmt.Fprintf(output, "Your quota is %s in %s.\n", quotaDescription(target.resource, target.instanceType, quota.Quota), regionName(target.region))
	}
	reader := bufio.NewReader(command.InOrStdin())
	approved, err := confirm(ctx, reader, output, "Request a quota of "+quotaDescription(target.resource, target.instanceType, request.Quantity)+"?")
	if err != nil {
		return err
	}
	if !approved {
		return fmt.Errorf("%s: quota reached", blocked)
	}
	if request.Reason, err = askReason(command, reader); err != nil {
		return err
	}
	if _, err := client.CreateQuotaRequest(ctx, request); err != nil {
		return quotaRequestError(err)
	}
	fmt.Fprintln(output, "Quota increase requested. You'll get an email once it's reviewed.")
	return fmt.Errorf("%s: run this command again once the quota increase is approved", blocked)
}

func exhaustedQuota(quotas []api.Quota, candidates []quotaTarget) (quotaTarget, api.Quota, bool) {
	for _, target := range candidates {
		for _, quota := range quotas {
			if quota.Resource == target.resource && quota.InstanceType == target.instanceType && quota.Region == target.region && quota.Used+target.additional > quota.Quota {
				return target, quota, true
			}
		}
	}
	return quotaTarget{}, api.Quota{}, false
}

func askReason(command *cobra.Command, reader *bufio.Reader) (string, error) {
	for {
		if _, err := fmt.Fprint(command.ErrOrStderr(), "Why do you need it? "); err != nil {
			return "", err
		}
		line, err := readPromptLine(command.Context(), reader)
		if errors.Is(err, io.EOF) {
			return "", errors.New("a reason is required")
		}
		if err != nil {
			return "", fmt.Errorf("read reason: %w", err)
		}
		reason := strings.TrimSpace(line)
		if err := validateQuotaReason(reason); err == nil {
			return reason, nil
		} else if reason != "" {
			fmt.Fprintln(command.ErrOrStderr(), err)
		}
	}
}

func validateQuotaReason(reason string) error {
	if strings.TrimSpace(reason) == "" {
		return errors.New("reason must not be empty")
	}
	if utf8.RuneCountInString(reason) > maxQuotaReasonLength {
		return fmt.Errorf("reason must be at most %d characters", maxQuotaReasonLength)
	}
	return nil
}

func quotaRequestError(err error) error {
	var apiError *api.Error
	if !errors.As(err, &apiError) {
		return err
	}
	switch {
	case apiError.Code == "quota_request_already_exists":
		return errors.New("a quota increase for this is already under review; you'll get an email once it's decided")
	case apiError.Code == "invalid_request" && apiError.Message != "":
		return errors.New(apiError.Message)
	}
	return err
}

func quotaRequestCommand(request api.CreateQuotaRequestInput) string {
	parts := []string{"sliplane quota request create", request.Resource}
	if request.InstanceType != "" {
		parts = append(parts, request.InstanceType)
	}
	parts = append(parts, "--region", request.Region, "--quantity", strconv.Itoa(request.Quantity))
	return strings.Join(parts, " ")
}

func quotaNoun(resource, instanceType string) string {
	switch resource {
	case "server":
		return instanceType + " servers"
	case "postgres":
		return instanceType + " databases"
	default:
		return "disk storage"
	}
}

func quotaDescription(resource, instanceType string, amount int) string {
	switch resource {
	case "server", "postgres":
		noun := quotaNoun(resource, instanceType)
		if amount == 1 {
			noun = strings.TrimSuffix(noun, "s")
		}
		return strconv.Itoa(amount) + " " + noun
	default:
		return strconv.Itoa(amount) + " GB of disk storage"
	}
}

func quotaAmount(resource string, amount int) string {
	if resource == "disk" {
		return strconv.Itoa(amount) + " GB"
	}
	return strconv.Itoa(amount)
}

func valueOrDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
