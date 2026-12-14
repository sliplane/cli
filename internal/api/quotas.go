package api

import (
	"context"
	"net/http"
)

type Quota struct {
	Resource     string `json:"resource"`
	InstanceType string `json:"instanceType,omitempty"`
	Region       string `json:"region"`
	Used         int    `json:"used"`
	Quota        int    `json:"quota"`
}

type QuotaRequest struct {
	ID           string `json:"id"`
	Resource     string `json:"resource"`
	InstanceType string `json:"instanceType,omitempty"`
	Region       string `json:"region"`
	Quantity     int    `json:"quantity"`
	Reason       string `json:"reason"`
	Status       string `json:"status"`
	CreatedAt    string `json:"createdAt"`
	ProcessedAt  string `json:"processedAt,omitempty"`
}

type CreateQuotaRequestInput struct {
	Resource     string `json:"resource"`
	InstanceType string `json:"instanceType,omitempty"`
	Region       string `json:"region"`
	Quantity     int    `json:"quantity"`
	Reason       string `json:"reason"`
}

type ComputePrice struct {
	InstanceType       string `json:"instanceType"`
	Region             string `json:"region"`
	IncludedDiskSizeGB int    `json:"includedDiskSizeGb"`
}

func (c *Client) Quotas(ctx context.Context) ([]Quota, error) {
	return list[Quota](ctx, c, "/quotas")
}

func (c *Client) QuotaRequests(ctx context.Context) ([]QuotaRequest, error) {
	return list[QuotaRequest](ctx, c, "/quotas/requests")
}

func (c *Client) CreateQuotaRequest(ctx context.Context, input CreateQuotaRequestInput) (QuotaRequest, error) {
	var request QuotaRequest
	err := c.request(ctx, http.MethodPost, "/quotas/requests", input, &request)
	return request, err
}

func (c *Client) ServerPrices(ctx context.Context) ([]ComputePrice, error) {
	var pricing struct {
		Servers struct {
			Compute []ComputePrice `json:"compute"`
		} `json:"servers"`
	}
	err := c.request(ctx, http.MethodGet, "/pricing", nil, &pricing)
	return pricing.Servers.Compute, err
}
