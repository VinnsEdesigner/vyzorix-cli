package deploy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// ShellState is what the server knows about the wireless-debugging shell on one
// device. `pairing` means the device has the command and is pairing/connecting;
// only `ready` means a verified `adb shell` exists (tier 2).
type ShellState struct {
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

// SetShell toggles the wireless-debugging shell.
//
// `code` is the one-time pairing code from the device's Wireless debugging dialog.
// It is carried to the device and never stored server-side; a re-enable needs no
// code because the pairing key stays in the container.
func (c *Client) SetShell(
	ctx context.Context,
	deviceID string,
	enabled bool,
	code string,
	host string,
) (*ShellState, error) {
	body, err := json.Marshal(map[string]any{
		"enabled": enabled,
		"code":    code,
		"host":    host,
	})
	if err != nil {
		return nil, err
	}

	var out ShellState
	path := "/v1/device/" + url.PathEscape(deviceID) + "/shell"
	if err := c.do(ctx, http.MethodPut, path, body, "application/json", &out); err != nil {
		return nil, err
	}

	return &out, nil
}

// ShellStatus reads the latest shell state for a device.
func (c *Client) ShellStatus(ctx context.Context, deviceID string) (*ShellState, error) {
	var out ShellState
	path := "/v1/device/" + url.PathEscape(deviceID) + "/shell"
	if err := c.do(ctx, http.MethodGet, path, nil, "", &out); err != nil {
		return nil, err
	}

	return &out, nil
}
