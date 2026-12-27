package docker

import (
	"context"
	"errors"
	"fmt"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

const (
	LabelManaged  = "mc-panel.managed"
	LabelServerID = "mc-panel.server-id"

	managedLabelValue = "true"
)

// ErrNotOwned is returned when an operation targets a container without the
// panel ownership labels.
var ErrNotOwned = errors.New("container is not managed by mc-panel")

// ListOwnedContainers lists only containers carrying the panel ownership
// labels. Docker filters on the managed label; the server-id check runs here
// so malformed containers are ignored as well.
func (c *Client) ListOwnedContainers(ctx context.Context) ([]container.Summary, error) {
	filters := make(client.Filters).Add("label", LabelManaged+"="+managedLabelValue)
	result, err := c.api.ContainerList(ctx, client.ContainerListOptions{
		All:     true,
		Filters: filters,
	})
	if err != nil {
		return nil, fmt.Errorf("list owned containers: %w", err)
	}

	owned := make([]container.Summary, 0, len(result.Items))
	for _, item := range result.Items {
		if isOwned(item.Labels) {
			owned = append(owned, item)
		}
	}
	return owned, nil
}

// InspectOwnedContainer inspects a container only if it carries the panel
// ownership labels. Container actions must verify ownership through this
// method before changing a container.
func (c *Client) InspectOwnedContainer(ctx context.Context, id string) (container.InspectResponse, error) {
	result, err := c.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return container.InspectResponse{}, fmt.Errorf("inspect container %q: %w", id, err)
	}

	var labels map[string]string
	if result.Container.Config != nil {
		labels = result.Container.Config.Labels
	}
	if !isOwned(labels) {
		return container.InspectResponse{}, fmt.Errorf("%w: %s", ErrNotOwned, id)
	}
	return result.Container, nil
}

func isOwned(labels map[string]string) bool {
	return labels[LabelManaged] == managedLabelValue && labels[LabelServerID] != ""
}
