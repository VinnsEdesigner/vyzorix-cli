package deploy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The docker endpoints are a toggle plus a read. What the CLI must get right is the
// shape of the request (PUT, the device in the path, the boolean body) and that the
// server's state is passed through untouched — the server owns the state machine.

func TestSetDocker_SendsTheToggleAndReturnsTheState(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody map[string]bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)

		if r.Header.Get("X-API-Key") == "" {
			t.Error("no API key presented")
		}

		_ = json.NewEncoder(w).Encode(DockerState{
			DispatchID: "disp-1",
			Command:    "DOCKER_ENABLE",
			Enabled:    true,
			State:      "provisioning",
			Status:     "pending",
			Delivery:   "sent",
		})
	}))
	defer server.Close()

	client := NewClient(server.URL, "org_01H", Auth{APIKey: "vxyz_key"})

	state, err := client.SetDocker(context.Background(), "d_01H", true)
	if err != nil {
		t.Fatalf("SetDocker: %v", err)
	}

	if gotMethod != http.MethodPut {
		t.Errorf("method = %q, want PUT", gotMethod)
	}
	if gotPath != "/v1/device/d_01H/docker" {
		t.Errorf("path = %q", gotPath)
	}
	if !gotBody["enabled"] {
		t.Errorf("body = %v, want enabled=true", gotBody)
	}
	if state.State != "provisioning" || !state.Enabled {
		t.Errorf("state = %+v", state)
	}
}

func TestDockerStatus_ReadsTheState(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %q, want GET", r.Method)
		}
		if r.URL.Path != "/v1/device/d_01H/docker" {
			t.Errorf("path = %q", r.URL.Path)
		}

		_ = json.NewEncoder(w).Encode(DockerState{
			Enabled:       true,
			State:         "failed",
			FailureReason: "provisioning failed at 'docker': no space left on device",
		})
	}))
	defer server.Close()

	client := NewClient(server.URL, "org_01H", Auth{APIKey: "vxyz_key"})

	state, err := client.DockerStatus(context.Background(), "d_01H")
	if err != nil {
		t.Fatalf("DockerStatus: %v", err)
	}
	if state.State != "failed" {
		t.Errorf("state = %q", state.State)
	}
	if state.FailureReason == "" {
		t.Error("the failure reason must be carried to the operator")
	}
}
