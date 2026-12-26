package docker

import (
	"context"
	"fmt"

	"github.com/moby/moby/client"
)

type Client struct {
	api *client.Client
}

func New(userAgent string) (*Client, error) {
	if userAgent == "" {
		userAgent = "mc-panel"
	}
	api, err := client.New(client.FromEnv, client.WithUserAgent(userAgent))
	if err != nil {
		return nil, fmt.Errorf("create docker client: %w", err)
	}
	return &Client{api: api}, nil
}

func (c *Client) Ping(ctx context.Context) error {
	if _, err := c.api.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true}); err != nil {
		return fmt.Errorf("ping docker engine: %w", err)
	}
	return nil
}

func (c *Client) Close() error {
	return c.api.Close()
}
