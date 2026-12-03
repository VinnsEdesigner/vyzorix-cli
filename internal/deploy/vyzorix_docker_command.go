package deploy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// DockerState is what the server knows about docker on one device.
//
// The state is the server's, not the CLI's: `provisioning` means the device has the
// command and is installing the assets, and only `ready` means the next terminal
// will have docker. A failure carries the step and the device's reason verbatim.
type DockerState struct {
	DispatchID    string `json:"dispatchId"`
	Command       string `json:"command"`
	Enabled       bool   `json:"enabled"`
	State         string `json:"state"`
	Status        string `json:"status"`
	Result        string `json:"result"`
	FailureReason string `json:"failureReason"`
	Delivery      string `json:"delivery"`
	CreatedAt     int64  `json:"createdAt"`
	CompletedAt   int64  `json:"completedAt"`
}

// SetDocker toggles docker on a device.
//
// The server dispatches DOCKER_ENABLE or DOCKER_DISABLE to the device and returns
// immediately; the device downloads the runtime assets (gVisor, the docker CLI and
// its engine) on demand and reports back. Poll [Client.DockerState] until the state
// leaves pending/provisioning.
func (c *Client) SetDocker(ctx context.Context, deviceID string, enabled bool) (*DockerState, error) {
	body, err := json.Marshal(map[string]bool{"enabled": enabled})
	if err != nil {
		return nil, err
	}

	var out DockerState
	path := "/v1/device/" + url.PathEscape(deviceID) + "/docker"
	if err := c.do(ctx, http.MethodPut, path, body, "application/json", &out); err != nil {
		return nil, err
	}

	return &out, nil
}

// DockerStatus reads the latest docker state for a device.
func (c *Client) DockerStatus(ctx context.Context, deviceID string) (*DockerState, error) {
	var out DockerState
	path := "/v1/device/" + url.PathEscape(deviceID) + "/docker"
	if err := c.do(ctx, http.MethodGet, path, nil, "", &out); err != nil {
		return nil, err
	}

	return &out, nil
}
